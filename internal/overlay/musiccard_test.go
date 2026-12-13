package overlay

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/ardwiinoo/tunas/internal/music"
)

var muScales = []float64{1, 1.0 + 0.25, 1.5, 2}

// ---- defect 1: no character that the font of the bubble lacks (the empty box) ----

func TestEveryRuneOfTheMusicUIIsInTheFontOfTheBubble(t *testing.T) {
	face, err := NewFace(testFontPx)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	texts = append(texts, MusicCardStringsAll()...)
	// the texts the player gives to the bubble: the help, results, queue, the song, every command's refusal
	texts = append(texts, music.Help, music.QueueNote, music.FormatResults([]music.Track{{Title: "Satu", Artist: "A"}}),
		music.FormatQueue(&music.Track{Title: "T", Artist: "A"}, []music.Track{{Title: "Satu", Artist: "A"}, {Title: "Dua", Artist: "B"}}, music.QueueNote),
		music.FormatQueue(nil, nil, ""),
		music.NowPlaying{Title: "T", Artist: "A", Dur: 3 * time.Minute, Paused: true}.Format(time.Now()))
	for _, n := range music.SlashNames {
		for _, a := range []string{"", "x", "0", "101", "-1", "abc", "https://open.spotify.com/album/4uLU6hMCjMI75M1A2tKUQC"} {
			texts = append(texts, music.ParseSlash(n, a).Text)
		}
	}
	for _, st := range []music.State{music.Mati, music.Mulai, music.Siap, music.Memutar, music.Jeda, music.Galat} {
		texts = append(texts, music.ConnLine(music.Status{State: st, Code: music.ErrNetwork}).Text)
	}
	bad := map[rune]string{}
	for _, s := range texts {
		for _, r := range s {
			if r == '\n' || r == '\t' {
				continue
			}
			if _, ok := face.GlyphAdvance(r); !ok {
				bad[r] = s
			}
			if unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r) || r >= 0x1F000 || (r >= 0x2190 && r <= 0x2BFF) {
				bad[r] = s // a symbol or an emoji used as an icon, even if some font had it
			}
		}
	}
	for r, s := range bad {
		t.Errorf("U+%04X %q is not in the font (in %q): draw it with Path instead", r, string(r), s)
	}
}

// the rule must bite: the old texts of the card (the characters of the screenshot) are refused
func TestTheGlyphRuleCatchesTheOldIcons(t *testing.T) {
	face, _ := NewFace(testFontPx)
	for _, r := range []rune{'▶', '✓', '⚠', '🎵'} {
		if _, ok := face.GlyphAdvance(r); ok {
			t.Errorf("U+%04X is in the font: the test would not catch it", r)
		}
	}
}

// ---- icons: every one on every scale is inside its box and not empty ----

func TestIconsAreInTheirBoxOnEveryScale(t *testing.T) {
	type icon struct {
		name string
		draw func(*Canvas, float32, float32, float32, float32, float64, [4]uint8)
	}
	col := ColBubbleInk
	draws := map[string]func(c *Canvas, x, y, w, h float32, s float64){
		"play":   func(c *Canvas, x, y, w, h float32, s float64) { iconPlay(c, x, y, w, h, s, col) },
		"pause":  func(c *Canvas, x, y, w, h float32, s float64) { iconPause(c, x, y, w, h, s, col) },
		"next":   func(c *Canvas, x, y, w, h float32, s float64) { iconNext(c, x, y, w, h, s, col) },
		"prev":   func(c *Canvas, x, y, w, h float32, s float64) { iconPrev(c, x, y, w, h, s, col) },
		"volume": func(c *Canvas, x, y, w, h float32, s float64) { iconVolume(c, x, y, w, h, s, col) },
		"search": func(c *Canvas, x, y, w, h float32, s float64) { iconSearch(c, x, y, w, h, s, col) },
		"close":  func(c *Canvas, x, y, w, h float32, s float64) { iconClose(c, x, y, w, h, s, col) },
		"plus":   func(c *Canvas, x, y, w, h float32, s float64) { iconPlus(c, x, y, w, h, s, col) },
		"note":   func(c *Canvas, x, y, w, h float32, s float64) { iconNote(c, x, y, w, h, s, col) },
	}
	for k := music.ConnOff; k <= music.ConnError; k++ {
		k := k
		draws["conn"+string(rune('0'+int(k)))] = func(c *Canvas, x, y, w, h float32, s float64) { connShape(c, k, x, y, w, h, s) }
	}
	for name, d := range draws {
		for _, s := range muScales {
			const box = 24.0
			pad := 12.0 * s
			side := box * s
			cv := NewCanvas(int(side+2*pad), int(side+2*pad))
			d(cv, float32(pad), float32(pad), float32(side), float32(side), s)
			minX, minY, maxX, maxY, n := 1<<30, 1<<30, -1, -1, 0
			b := cv.Img.Bounds()
			for y := 0; y < b.Dy(); y++ {
				for x := 0; x < b.Dx(); x++ {
					if cv.Img.Pix[cv.Img.PixOffset(x, y)+3] != 0 {
						n++
						minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
					}
				}
			}
			if n < int(8*s) {
				t.Errorf("%s at %v: nearly empty (%d pixels)", name, s, n)
				continue
			}
			slack := int(2*s) + 1 // the width of a stroke may pass the box by a little
			if float64(minX) < pad-float64(slack) || float64(minY) < pad-float64(slack) ||
				float64(maxX) > pad+side+float64(slack) || float64(maxY) > pad+side+float64(slack) {
				t.Errorf("%s at %v: outside its box: x %d..%d y %d..%d, box %.0f..%.0f", name, s, minX, maxX, minY, maxY, pad, pad+side)
			}
		}
	}
}

// ---- the keyboard ----

func rows(n int) []MusicRow {
	var r []MusicRow
	for i := 0; i < n; i++ {
		r = append(r, MusicRow{Title: "T" + string(rune('A'+i)), Artist: "X", URI: "spotify:track:" + string(rune('a'+i))})
	}
	return r
}

func TestKeyboardMapInEveryState(t *testing.T) {
	// Esc closes in every state
	for _, st := range []MuState{MuOpen, MuSearching, MuResults, MuError, MuLogin} {
		c := NewMusicCard()
		c.State = st
		if c.Key(MuEsc).Kind != MuClose {
			t.Errorf("Esc in state %d", st)
		}
	}
	// typing then Enter searches; an empty box with no results does nothing
	c := NewMusicCard()
	if c.Key(MuEnter).Kind != MuNone {
		t.Error("Enter on an empty box")
	}
	c.Type([]rune("kopi senja"))
	if c.Draft != "kopi senja" || !c.Typing() {
		t.Fatal("typing")
	}
	// Space while writing is a space of the text, not pause
	if r := c.Key(MuSpace); r.Kind != MuNone || c.Draft != "kopi senja " {
		t.Fatalf("Space while typing: %+v %q", r, c.Draft)
	}
	c.Draft = "kopi senja"
	r := c.Key(MuEnter)
	if r.Kind != MuSearch || r.Text != "kopi senja" || c.State != MuSearching {
		t.Fatalf("%+v", r)
	}
	c.SetResults(rows(7), "") // at most five
	if len(c.Results) != 5 || c.State != MuResults {
		t.Fatalf("results %d state %d", len(c.Results), c.State)
	}
	// Down moves into the list, then down the rows, never past the last
	c.Key(MuDown)
	if c.Focus != MuFocusList || c.Sel != 0 {
		t.Fatal("Down from the box")
	}
	for i := 0; i < 9; i++ {
		c.Key(MuDown)
	}
	if c.Sel != 4 {
		t.Fatalf("sel %d", c.Sel)
	}
	if r := c.Key(MuEnter); r.Kind != MuPlay || r.Row.Title != "TE" {
		t.Fatalf("Enter in the list: %+v", r)
	}
	for i := 0; i < 9; i++ {
		c.Key(MuUp)
	}
	if c.Focus != MuFocusSearch {
		t.Error("Up from the first row goes back to the box")
	}
	// Space with the box empty, or from the list, is pause/resume
	c.Draft = ""
	if c.Key(MuSpace).Kind != MuToggle {
		t.Error("Space with an empty box")
	}
	c.Focus = MuFocusList
	if c.Key(MuSpace).Kind != MuToggle {
		t.Error("Space in the list")
	}
	// Tab moves between the box and the list
	c.Focus = MuFocusSearch
	c.Key(MuTab)
	if c.Focus != MuFocusList {
		t.Error("Tab to the list")
	}
	c.Key(MuTab)
	if c.Focus != MuFocusSearch {
		t.Error("Tab back to the box")
	}
	// Tab with no results stays in the box
	e := NewMusicCard()
	e.Key(MuTab)
	if e.Focus != MuFocusSearch {
		t.Error("Tab with no results")
	}
	// Backspace; a character typed in the list goes to the box
	c.Draft, c.Focus = "ab", MuFocusList
	c.Type([]rune("c"))
	if c.Draft != "abc" || c.Focus != MuFocusSearch {
		t.Error("typing from the list")
	}
	c.Key(MuBackspace)
	c.Key(MuBackspace)
	if c.Draft != "a" {
		t.Errorf("backspace: %q", c.Draft)
	}
	// control characters never enter the box; the draft is bounded
	c.Draft = ""
	c.Type([]rune("a\x00\x07b\n"))
	if c.Draft != "ab" {
		t.Errorf("control characters: %q", c.Draft)
	}
	c.Type([]rune(strings.Repeat("x", 500)))
	if len([]rune(c.Draft)) != muMaxDraft {
		t.Errorf("draft length %d", len([]rune(c.Draft)))
	}
	c.Paste("  dua   baris \n tiga ")
	if !strings.HasSuffix(c.Draft, "x") { // the box was full: nothing was added
		t.Error("paste into a full box")
	}
	p := NewMusicCard()
	p.Paste("  dua   baris \n tiga ")
	if p.Draft != "dua baris tiga" {
		t.Errorf("paste: %q", p.Draft)
	}
	// the wheel marks rows
	w := NewMusicCard()
	w.SetResults(rows(3), "")
	w.Wheel(-1)
	w.Wheel(-1)
	w.Wheel(-1)
	if w.Sel != 2 {
		t.Errorf("wheel down: %d", w.Sel)
	}
	w.Wheel(1)
	if w.Sel != 1 {
		t.Errorf("wheel up: %d", w.Sel)
	}
}

func TestCardStatesFromTheAnswers(t *testing.T) {
	c := NewMusicCard()
	c.SetResults(nil, "")
	if c.State != MuError || c.Msg != "Tidak ada hasil." {
		t.Fatalf("no results: %d %q", c.State, c.Msg)
	}
	c.SetResults(nil, "Jaringan putus.")
	if c.State != MuError || c.Msg != "Jaringan putus." {
		t.Fatal("an error")
	}
	c.Type([]rune("a")) // writing clears the message
	if c.State != MuOpen || c.Msg != "" {
		t.Fatalf("after typing: %d %q", c.State, c.Msg)
	}
	c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Galat, NeedLogin: true})})
	if c.State != MuLogin {
		t.Fatal("login state")
	}
	c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Siap})})
	if c.State != MuOpen {
		t.Fatal("login state must end when connected")
	}
	c.Say("Lagu gagal diputar.")
	if c.State != MuError || c.Msg == "" {
		t.Fatal("Say")
	}
}

// ---- the clicks, on four scales ----

// deviceClick is a click as the window gets it: device pixels from the corner of the window, with the
// margin of the card; the glue divides by the scale and takes the margin off before Click.
func centre(r Rect) (float64, float64) { return r.X + r.W/2, r.Y + r.H/2 }

func TestClicksOnEveryButtonOnEveryScale(t *testing.T) {
	for _, s := range muScales {
		c := NewMusicCard()
		c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Siap}), Volume: 50})
		c.SetResults(rows(5), "")
		l := c.Layout()
		click := func(r Rect) MuReq {
			x, y := centre(r)
			dx, dy := (x+muMargin)*s, (y+muMargin)*s // the device pixel the owner pressed
			px, py := c.PointerAt(dx, dy, s)
			if r := c.Click(px, py); r.Kind == MuVolume {
				return r // the volume bar acts on the press and follows the pointer
			} else if r.Kind != MuNone {
				t.Errorf("scale %v: a button acted on the press: %+v", s, r)
			}
			return c.ClickUp(px, py)
		}
		for name, tc := range map[string]struct {
			r    Rect
			want MuReqKind
		}{
			"close": {l.CloseBtn, MuClose}, "disconnect": {l.ConnectBtn, MuDisconnect},
			"prev": {l.Prev, MuPrev}, "toggle": {l.Toggle, MuToggle}, "next": {l.Next, MuNext},
			"volume": {l.VolBar, MuVolume}, "row1": {l.Rows[0], MuPlay}, "row5": {l.Rows[4], MuPlay},
			"add3": {l.AddBtns[2], MuAdd},
		} {
			if got := click(tc.r); got.Kind != tc.want {
				t.Errorf("scale %v: %s gave %+v", s, name, got)
			}
			c.Release()
		}
		// the row that was clicked is the row that is played
		if got := click(l.Rows[3]); got.Row.Title != "TD" {
			t.Errorf("scale %v: row 4 played %q", s, got.Row.Title)
		}
		if got := click(l.AddBtns[1]); got.Row.Title != "TB" {
			t.Errorf("scale %v: add on row 2 gave %q", s, got.Row.Title)
		}
		// the search box takes the focus; the button searches when there is text
		c.Focus = MuFocusList
		if click(l.SearchBox).Kind != MuNone || c.Focus != MuFocusSearch {
			t.Errorf("scale %v: the box did not take the focus", s)
		}
		if click(l.SearchBtn).Kind != MuNone {
			t.Errorf("scale %v: search with an empty box", s)
		}
		c.Draft = "jazz"
		if r := click(l.SearchBtn); r.Kind != MuSearch || r.Text != "jazz" {
			t.Errorf("scale %v: search button %+v", s, r)
		}
		// nothing happens outside the buttons
		if r := c.Click(-5, -5); r.Kind != MuNone {
			t.Errorf("outside: %+v", r)
		}
		// the volume bar: left end 0, right end 100, middle 50; a drag follows the pointer
		x0, y0 := l.VolBar.X, l.VolBar.Y+l.VolBar.H/2
		if r := c.Click(x0, y0); r.Pct != 0 {
			t.Errorf("volume at the left: %d", r.Pct)
		}
		if r := c.Click(x0+l.VolBar.W-0.01, y0); r.Pct != 100 {
			t.Errorf("volume at the right: %d", r.Pct)
		}
		if r := c.Click(x0+l.VolBar.W/2, y0); r.Pct < 49 || r.Pct > 51 {
			t.Errorf("volume in the middle: %d", r.Pct)
		}
		if !c.Dragging() || c.Drag(x0+l.VolBar.W*0.25, y0).Pct != 25 {
			t.Error("volume drag")
		}
		c.Release()
		if c.Drag(x0, 0).Kind != MuNone {
			t.Error("a drag after the release")
		}
	}
}

func TestConnectButtonMeansWhatTheStateSays(t *testing.T) {
	for kind, want := range map[music.ConnKind]MuReqKind{music.ConnOff: MuConnect, music.ConnConnecting: MuDisconnect, music.ConnOn: MuDisconnect,
		music.ConnLogin: MuConnect, music.ConnError: MuConnect} {
		c := NewMusicCard()
		c.Update(MusicSnap{Conn: music.Conn{Kind: kind, Login: kind == music.ConnLogin}})
		x, y := centre(c.Layout().ConnectBtn)
		c.Click(x, y)
		if got := c.ClickUp(x, y); got.Kind != want {
			t.Errorf("kind %d: %+v, want %d", kind, got, want)
		}
	}
}

func TestLayoutIsInsideTheCardAndTheButtonsDoNotOverlap(t *testing.T) {
	l := NewMusicCard().Layout()
	all := map[string]Rect{"conn": l.ConnectBtn, "close": l.CloseBtn, "box": l.SearchBox, "sbtn": l.SearchBtn, "cover": l.Cover,
		"bar": l.Bar, "prev": l.Prev, "toggle": l.Toggle, "next": l.Next, "vol": l.VolBar, "qlabel": l.QueueLabel, "more": l.QueueMore}
	for i := range l.Rows {
		all["row"+string(rune('0'+i))], all["add"+string(rune('0'+i))], all["q"+string(rune('0'+i))] = l.Rows[i], l.AddBtns[i], l.QueueRows[i]
	}
	for n, r := range all {
		if r.X < 0 || r.Y < 0 || r.X+r.W > MuW || r.Y+r.H > MuH {
			t.Errorf("%s is outside the card: %+v", n, r)
		}
	}
	for _, p := range [][2]string{{"conn", "close"}, {"box", "sbtn"}, {"prev", "toggle"}, {"toggle", "next"}, {"row0", "add0"}, {"next", "vol"}} {
		a, b := all[p[0]], all[p[1]]
		if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
			t.Errorf("%s overlaps %s", p[0], p[1])
		}
	}
}

// ---- the drawing: the song once, a long title cut, no allocation for the bar ----

func drawnWith(snap MusicSnap, card *MusicCard, seen map[string]int) {
	face, _ := NewFace(testFontPx)
	m1 := Measurer(face)
	measure := func(s string) float64 {
		if seen != nil {
			seen[s]++
		}
		return m1(s)
	}
	cv := NewCanvas(int((MuW+2*muMargin)*1), int((MuH+2*muMargin)*1))
	card.Update(snap)
	DrawMusic(cv, card, nil, face, measure, 1, time.Unix(100, 0))
}

func TestTheSongShowsOnceAndTheQueueDoesNotRepeatIt(t *testing.T) {
	seen := map[string]int{}
	card := NewMusicCard()
	snap := MusicSnap{Conn: music.ConnLine(music.Status{State: music.Memutar}), HasTrack: true, Title: "Judul Unik", Artist: "Artis Unik",
		Dur: 200 * time.Second, Volume: 40, Queue: []MusicRow{{Title: "Berikut Satu", Artist: "B"}, {Title: "Berikut Dua", Artist: "C"}}}
	drawnWith(snap, card, seen)
	if seen["Judul Unik"] != 1 || seen["Artis Unik"] != 1 {
		t.Errorf("the title was drawn %d times and the artist %d times; once each", seen["Judul Unik"], seen["Artis Unik"])
	}
	// the queue rows come from the player and never hold the song that plays: the player's QueueRows
	// takes the songs after it (checked in the music package); here the card draws exactly what it is given

}

func TestLongTitleIsCutWithDots(t *testing.T) {
	face, _ := NewFace(testFontPx)
	measure := Measurer(face)
	long := strings.Repeat("Judul yang sangat panjang sekali ", 6)
	l := NewMusicCard().Layout()
	got := clip(long, measure, l.Title.W)
	if !strings.HasSuffix(got, "…") || measure(got) > l.Title.W || strings.Contains(got, "\n") {
		t.Errorf("%q (%.0f of %.0f)", got, measure(got), l.Title.W)
	}
	if short := clip("Pendek", measure, l.Title.W); short != "Pendek" {
		t.Errorf("a short title changed: %q", short)
	}
}

func TestProgressBarFrameAllocatesNothingAndMoves(t *testing.T) {
	card := NewMusicCard()
	card.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Memutar}), HasTrack: true, Dur: 100 * time.Second, Volume: 30,
		At: time.Unix(0, 0)})
	for _, s := range muScales {
		w, h := MusicNeed()
		cv := NewCanvas(int(float64(w)*s), int(float64(h)*s))
		t0 := time.Unix(0, 0)
		DrawMusicBar(cv.Img, card, s, t0)
		before := append([]byte(nil), cv.Img.Pix...)
		n := 0
		allocs := testing.AllocsPerRun(50, func() { n++; DrawMusicBar(cv.Img, card, s, t0.Add(time.Duration(n)*250*time.Millisecond)) })
		if allocs != 0 {
			t.Errorf("scale %v: %v allocations a frame", s, allocs)
		}
		DrawMusicBar(cv.Img, card, s, t0.Add(50*time.Second))
		if string(before) == string(cv.Img.Pix) {
			t.Errorf("scale %v: the bar did not move", s)
		}
	}
	if f := (MusicSnap{Pos: 10 * time.Second, Dur: 100 * time.Second, At: time.Unix(0, 0), Paused: true}).Fraction(time.Unix(50, 0)); f < 0.099 || f > 0.101 {
		t.Errorf("a paused song moved: %v", f)
	}
	if f := (MusicSnap{Dur: 0}).Fraction(time.Now()); f != 0 {
		t.Errorf("no duration: %v", f)
	}
}

// The card is drawn on every scale without a window or a panic, with every state.
func TestCardDrawsInEveryState(t *testing.T) {
	face, _ := NewFace(testFontPx)
	measure := Measurer(face)
	for _, s := range muScales {
		f, _ := NewFace(testFontPx * s)
		w, h := MusicNeed()
		cv := NewCanvas(int(float64(w)*s), int(float64(h)*s))
		for _, st := range []music.Status{{State: music.Mati}, {State: music.Mulai}, {State: music.Siap}, {State: music.Memutar}, {State: music.Jeda},
			{State: music.Galat, NeedLogin: true}, {State: music.Galat, Code: music.ErrQuota}} {
			card := NewMusicCard()
			card.Update(MusicSnap{Conn: music.ConnLine(st), HasTrack: st.State == music.Memutar, Title: "T", Artist: "A", Dur: time.Minute, Volume: -1,
				Queue: rows(9), QueueNote: music.QueueNote})
			card.SetResults(rows(5), "")
			DrawMusic(cv, card, nil, f, measure, s, time.Unix(5, 0))
			nonEmpty := 0
			for i := 3; i < len(cv.Img.Pix); i += 4 * 97 {
				if cv.Img.Pix[i] != 0 {
					nonEmpty++
				}
			}
			if nonEmpty == 0 {
				t.Errorf("scale %v state %v: nothing was drawn", s, st.State)
			}
		}
	}
}

var _ = context.Background

// Defect 3 (PRD 22f): one click on "tambah ke antrean" must be one action. The agent log of the owner
// showed one POST per click, so the card itself is held to the same rule: a button acts when the mouse
// goes up over it, once, and a second request of the same row within 400 ms is ignored.
func TestOneClickOneAction(t *testing.T) {
	c := NewMusicCard()
	c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Siap}), Volume: 50})
	c.SetResults(rows(5), "")
	x, y := centre(c.Layout().AddBtns[2])
	if r := c.Click(x, y); r.Kind != MuNone {
		t.Fatalf("the press acted: %+v", r)
	}
	if c.Pressed().Kind != MuAdd {
		t.Fatal("the pressed button is not remembered")
	}
	if r := c.ClickUp(x, y); r.Kind != MuAdd || r.Row.URI != rows(5)[2].URI {
		t.Fatalf("release: %+v", r)
	}
	if r := c.ClickUp(x, y); r.Kind != MuNone {
		t.Fatalf("a second release acted: %+v", r)
	}
	// pressed on one button, released on another: nothing happens
	c.Click(x, y)
	x2, y2 := centre(c.Layout().AddBtns[3])
	if r := c.ClickUp(x2, y2); r.Kind != MuNone {
		t.Fatalf("moved away before the release: %+v", r)
	}
	// pressed, released outside the card: nothing
	c.Click(x, y)
	if r := c.ClickUp(-50, -50); r.Kind != MuNone {
		t.Fatalf("released outside: %+v", r)
	}
}

func TestActionGateIgnoresTheSameActionWithin400ms(t *testing.T) {
	var g ActionGate
	t0 := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	add := MuReq{Kind: MuAdd, Row: MusicRow{URI: "spotify:track:1"}}
	other := MuReq{Kind: MuAdd, Row: MusicRow{URI: "spotify:track:2"}}
	if !g.Allow(add, t0) {
		t.Fatal("the first action must run")
	}
	for _, d := range []time.Duration{time.Millisecond, 50 * time.Millisecond, 399 * time.Millisecond} {
		if g.Allow(add, t0.Add(d)) {
			t.Fatalf("the same action after %v ran again", d)
		}
	}
	if !g.Allow(other, t0.Add(100*time.Millisecond)) {
		t.Fatal("another row is another action")
	}
	if !g.Allow(add, t0.Add(900*time.Millisecond)) {
		t.Fatal("after 400 ms the owner may add the same song again")
	}
	if g.Allow(MuReq{}, t0) {
		t.Fatal("an empty request ran")
	}
	// the volume follows the pointer: every step runs
	v := MuReq{Kind: MuVolume, Pct: 40}
	if !g.Allow(v, t0) || !g.Allow(v, t0.Add(time.Millisecond)) {
		t.Fatal("the volume must not be gated")
	}
}

func TestBusyRowIgnoresASecondRequestUntilTheAnswer(t *testing.T) {
	c := NewMusicCard()
	if c.Busy(MuAdd, "u1") {
		t.Fatal("busy at the start")
	}
	c.SetBusy(MuAdd, "u1")
	if !c.Busy(MuAdd, "u1") || c.Busy(MuAdd, "u2") || c.Busy(MuPlay, "u1") {
		t.Fatal("busy must be exactly that request")
	}
	c.ClearBusy()
	if c.Busy(MuAdd, "u1") {
		t.Fatal("busy after the answer")
	}
}

// ---- 22f: repeat and shuffle on the card ----

func TestRepeatAndShuffleButtonsActOnReleaseAndHideWhenSpotifyRefuses(t *testing.T) {
	for _, s := range muScales {
		c := NewMusicCard()
		snap := MusicSnap{Conn: music.ConnLine(music.Status{State: music.Siap}), Volume: 50, Modes: true}
		c.Update(snap)
		l := c.Layout()
		for name, tc := range map[string]struct {
			r    Rect
			want MuReqKind
		}{"shuffle": {l.Shuffle, MuShuffle}, "repeat": {l.Repeat, MuRepeat}} {
			x, y := centre(tc.r)
			px, py := c.PointerAt((x+muMargin)*s, (y+muMargin)*s, s)
			if r := c.Click(px, py); r.Kind != MuNone {
				t.Errorf("scale %v: %s acted on the press", s, name)
			}
			if r := c.ClickUp(px, py); r.Kind != tc.want {
				t.Errorf("scale %v: %s gave %+v", s, name, r)
			}
		}
		snap.Modes = false // Spotify said no: nothing is there to click
		c.Update(snap)
		x, y := centre(l.Repeat)
		c.Click(x, y)
		if r := c.ClickUp(x, y); r.Kind != MuNone {
			t.Errorf("scale %v: a hidden button acted: %+v", s, r)
		}
	}
}

func TestModeButtonsDoNotOverlapTheirNeighbours(t *testing.T) {
	l := NewMusicCard().Layout()
	rs := []Rect{l.Prev, l.Toggle, l.Next, l.Shuffle, l.Repeat, l.VolIcon, l.VolBar}
	for i := range rs {
		for j := i + 1; j < len(rs); j++ {
			a, b := rs[i], rs[j]
			if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
				t.Errorf("controls %d and %d overlap: %+v %+v", i, j, a, b)
			}
		}
	}
	if l.VolBar.W < 60 {
		t.Errorf("the volume bar is only %v wide", l.VolBar.W)
	}
	if l.ModeText.X+l.ModeText.W > MuW {
		t.Error("the mode words leave the card")
	}
}

// the three repeat modes and the two shuffle states are different pictures at every scale, and every
// picture draws something
func TestRepeatAndShuffleIconsDifferAtEveryScale(t *testing.T) {
	for _, s := range muScales {
		size := int(32 * s)
		pic := func(draw func(c *Canvas, x, y, w, h float32)) string {
			c := NewCanvas(size, size)
			draw(c, 0, 0, float32(size), float32(size))
			ink := 0
			for _, p := range c.Img.Pix {
				if p != 0 {
					ink++
				}
			}
			if ink == 0 {
				t.Fatalf("scale %v: an icon drew nothing", s)
			}
			return string(c.Img.Pix)
		}
		seen := map[string]string{}
		for _, m := range []string{music.RepeatOff, music.RepeatContext, music.RepeatTrack} {
			m := m
			p := pic(func(c *Canvas, x, y, w, h float32) { iconRepeat(c, x, y, w, h, s, m) })
			if other, dup := seen[p]; dup {
				t.Errorf("scale %v: repeat %q looks like %q", s, m, other)
			}
			seen[p] = m
		}
		on := pic(func(c *Canvas, x, y, w, h float32) { iconShuffle(c, x, y, w, h, s, modeColour(true)) })
		off := pic(func(c *Canvas, x, y, w, h float32) { iconShuffle(c, x, y, w, h, s, modeColour(false)) })
		if on == off {
			t.Errorf("scale %v: shuffle on and off look the same", s)
		}
	}
}

func TestModeWordsAreFourDifferentTexts(t *testing.T) {
	words := map[string]bool{music.RepeatText(music.RepeatOff): true, music.RepeatText(music.RepeatContext): true, music.RepeatText(music.RepeatTrack): true}
	if len(words) != 3 || music.ShuffleText(true) == music.ShuffleText(false) {
		t.Fatalf("%v", words)
	}
}

// ---- 22g: the notices of the card ----

func TestWhileAnotherDevicePlaysTheControlsDoNothingAndTheButtonReclaims(t *testing.T) {
	for _, s := range muScales {
		c := NewMusicCard()
		c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.DiambilAlih}), Volume: 50, Modes: true, Taken: true})
		l := c.Layout()
		press := func(r Rect) MuReq {
			x, y := centre(r)
			px, py := c.PointerAt((x+muMargin)*s, (y+muMargin)*s, s)
			c.Click(px, py)
			return c.ClickUp(px, py)
		}
		for name, r := range map[string]Rect{"toggle": l.Toggle, "prev": l.Prev, "next": l.Next, "shuffle": l.Shuffle, "repeat": l.Repeat} {
			if got := press(r); got.Kind != MuNone {
				t.Errorf("scale %v: %s acted while another device plays: %+v", s, name, got)
			}
		}
		if got := press(l.NoticeBtn); got.Kind != MuReclaim {
			t.Errorf("scale %v: the button gave %+v", s, got)
		}
		if got := press(l.CloseBtn); got.Kind != MuClose {
			t.Errorf("scale %v: close gave %+v", s, got)
		}
	}
}

func TestSilentNoticeOffersReconnectOnlyWhenTheRepairsFailed(t *testing.T) {
	c := NewMusicCard()
	c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Memutar}), Silent: true})
	x, y := centre(c.Layout().NoticeBtn)
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuNone {
		t.Fatalf("a button before the repairs failed: %+v", r)
	}
	c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Memutar}), Silent: true, GaveUp: true})
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuConnect {
		t.Fatalf("reconnect: %+v", r)
	}
}

func TestNoticesDrawAndTheBarDoesNotOverwriteThem(t *testing.T) {
	f, _ := NewFace(testFontPx)
	w, h := MusicNeed()
	for _, snap := range []MusicSnap{{Taken: true}, {Silent: true, GaveUp: true}, {Silent: true}} {
		cv := NewCanvas(w, h)
		card := NewMusicCard()
		snap.Conn = music.ConnLine(music.Status{State: music.Memutar})
		snap.Volume = 50
		card.Update(snap)
		DrawMusic(cv, card, nil, f, Measurer(f), 1, time.Unix(100, 0))
		before := append([]byte(nil), cv.Img.Pix...)
		DrawMusicBar(cv.Img, card, 1, time.Unix(101, 0))
		l := card.Layout()
		x0, y0, x1, y1 := l.NoticeBtn.px(1, card.OX, card.OY)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				i := cv.Img.PixOffset(x, y)
				if string(before[i:i+4]) != string(cv.Img.Pix[i:i+4]) {
					t.Fatalf("the bar wrote over the notice at %d,%d", x, y)
				}
			}
		}
	}
}
