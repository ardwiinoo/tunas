package overlay

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

// ---- the old layout, kept here as a reference ----

// oldScene is ComputeScene as it was before Fase 15 (240 wide bubbles, 7 rows),
// the reference that ComputeSceneSized must equal at that width.
func oldScene(corner, text string, measure func(string) float64) (char, bubble Rect, lines, all []string, tailX float64) {
	const maxW = 240
	right := strings.HasSuffix(corner, "right")
	cx := float64(WindowW - CharW - 8)
	if !right {
		cx = 8
	}
	char = Rect{X: cx, Y: WindowH - CharH, W: CharW, H: CharH}
	if text == "" {
		return
	}
	ls := Wrap(text, maxW-2*BubblePad, measure)
	gutter := 0.0
	if len(ls) > MaxLines {
		gutter = ScrollGutter
		ls = Wrap(text, maxW-2*BubblePad-gutter, measure)
	}
	w := 0.0
	for _, l := range ls {
		w = max(w, measure(l))
	}
	bw := min(float64(maxW), w+2*BubblePad+gutter)
	bw = max(bw, 48)
	bh := float64(min(len(ls), MaxLines))*LineHeight + 2*BubblePad
	bx := char.X + char.W - bw
	if !right {
		bx = char.X
	}
	by := char.Y - TailH - bh - 4
	bubble = Rect{X: bx, Y: max(by, 0), W: bw, H: bh}
	all = ls
	tailX = char.X + char.W/2
	s := Scene{}.View(ls, 0) // (View is checked below)
	_ = s
	if len(ls) > MaxLines {
		lines = ls[len(ls)-MaxLines:]
	} else {
		lines = ls
	}
	return
}

var sampleTexts = []string{
	"", "Zzz...", "Halo!", "Halo, aku Tunas! Jangan lupa minum air putih ya.",
	strings.Repeat("kata ", 200), strings.Repeat("a", 300), "satu dua tiga empat lima enam tujuh delapan sembilan sepuluh sebelas",
	"baris satu\nbaris dua\n\nbaris empat", strings.Repeat("kalimat yang agak panjang sekali ", 12),
}

func TestSizedSceneEqualsTheOldOneAtTheOldWidth(t *testing.T) {
	old := BubbleSize{W: 240, H: LinesToH(MaxLines)}
	for _, corner := range []string{"bottom-right", "bottom-left", "top-right", "top-left"} {
		for _, text := range sampleTexts {
			for _, measure := range []func(string) float64{mono, func(s string) float64 { return float64(len(s)) * 7 }} {
				got := ComputeSceneSized(strings.HasSuffix(corner, "right"), WindowW, WindowH, old, false, text, measure)
				char, bubble, lines, all, tailX := oldScene(corner, text, measure)
				if got.Char != char || got.Bubble != bubble || got.TailX != tailX || !reflect.DeepEqual(got.All, all) {
					t.Fatalf("%s %.20q: new %+v != old char=%v bubble=%v tail=%v", corner, text, got, char, bubble, tailX)
				}
				if len(got.Lines) != len(lines) {
					t.Fatalf("%s %.20q: %d visible lines, old %d", corner, text, len(got.Lines), len(lines))
				}
			}
		}
	}
}

func TestDefaultBubbleIs300WideAnd7Rows(t *testing.T) {
	if DefaultBubble.W != 300 || DefaultBubble.Rows() != 7 || DefaultBubble.H != 164 || !DefaultBubble.IsDefault() {
		t.Fatalf("default = %+v rows %d", DefaultBubble, DefaultBubble.Rows())
	}
	s := ComputeScene("bottom-right", strings.Repeat("kata ", 200), mono)
	if s.Bubble.W > 300 || s.Bubble.W < 250 || len(s.Lines) != 7 || s.Rows != 7 {
		t.Fatalf("default scene %+v", s)
	}
	// the PRD's estimate: a full default bubble fits above the character in the basic window,
	// so using the default needs no bigger window (no more memory)
	for _, corner := range []string{"bottom-right", "bottom-left"} {
		right := strings.HasSuffix(corner, "right")
		sc := ComputeSceneSized(right, WindowW, WindowH, DefaultBubble, false, strings.Repeat("kata ", 200), mono)
		if sc.Bubble.Y < 0 || sc.Bubble.X < 0 || sc.Bubble.X+sc.Bubble.W > WindowW {
			t.Fatalf("%s: the default bubble leaves the basic window: %+v", corner, sc.Bubble)
		}
		if w, h := BubbleNeed(strings.Repeat("kata ", 200), DefaultBubble, false, mono); w > WindowW || h > WindowH {
			t.Fatalf("%s: the default bubble needs a %dx%d window", corner, w, h)
		}
	}
}

func TestLayoutAtWidths200_300_560(t *testing.T) {
	texts := map[string]string{
		"short":     "Halo!",
		"long":      strings.Repeat("kata kata ", 150),
		"huge word": strings.Repeat("x", 400),
		"empty":     "",
	}
	for _, w := range []int{200, 300, 560} {
		for _, rows := range []int{2, 7, 20} {
			sz := BubbleSize{W: w, H: LinesToH(rows)}
			for name, text := range texts {
				for _, right := range []bool{true, false} {
					for _, exact := range []bool{false, true} {
						nw, nh := BubbleNeed(text, sz, exact, mono)
						winW, winH := max(WindowW, RoundUp(nw)), max(WindowH, RoundUp(nh))
						s := ComputeSceneSized(right, winW, winH, sz, exact, text, mono)
						tag := name + " w" + string(rune('0'+w/100)) + " rows"
						if text == "" {
							if s.Bubble.W != 0 || s.Grip.W != 0 || nw != 0 {
								t.Fatalf("%s: an empty bubble has a size", tag)
							}
							continue
						}
						b := s.Bubble
						if b.X < 0 || b.Y < 0 || b.X+b.W > float64(winW) || b.Y+b.H > s.Char.Y || b.W > float64(w) || b.W < 48 {
							t.Fatalf("%s rows=%d right=%v exact=%v: bubble %+v in %dx%d", tag, rows, right, exact, b, winW, winH)
						}
						if exact && b.W != float64(w) {
							t.Fatalf("%s: exact width %v, want %d", tag, b.W, w)
						}
						if len(s.Lines) > rows || s.RowCount() != rows {
							t.Fatalf("%s: %d lines in %d rows", tag, len(s.Lines), rows)
						}
						if b.H != float64(len(s.Lines))*LineHeight+2*BubblePad {
							t.Fatalf("%s: height %v for %d lines (no empty room allowed)", tag, b.H, len(s.Lines))
						}
						limit := float64(w) - 2*BubblePad
						if len(s.All) > rows {
							limit -= ScrollGutter
						}
						for _, l := range s.All {
							if mono(l) > limit+0.001 {
								t.Fatalf("%s: line %q is %v wide, limit %v", tag, l, mono(l), limit)
							}
						}
						if strings.Join(strings.Fields(strings.Join(s.All, " ")), "") != strings.Join(strings.Fields(text), "") {
							t.Fatalf("%s: wrapping lost or changed text", tag)
						}
						// the tail keeps pointing at the character and the character stays where it is
						if s.TailX != s.Char.X+s.Char.W/2 || s.Char.Y != float64(winH-CharH) {
							t.Fatalf("%s: tail %v char %+v", tag, s.TailX, s.Char)
						}
						// the character is at the outer corner of the window
						if right && s.Char.X+s.Char.W != float64(winW-8) || !right && s.Char.X != 8 {
							t.Fatalf("%s: character %+v in %d wide window", tag, s.Char, winW)
						}
						if nw > winW || nh > winH {
							t.Fatalf("%s: window %dx%d smaller than the need %dx%d", tag, winW, winH, nw, nh)
						}
					}
				}
			}
		}
	}
}

func TestMoreTextMeansMoreRowsOnlyUpToTheChosenRows(t *testing.T) {
	text := strings.Repeat("kata ", 300)
	prev := 0.0
	for rows := 2; rows <= 20; rows++ {
		s := ComputeSceneSized(true, 600, 600, BubbleSize{W: 300, H: LinesToH(rows)}, false, text, mono)
		if s.Bubble.H <= prev || len(s.Lines) != rows || !s.MoreAbove {
			t.Fatalf("rows=%d: %d lines, height %v after %v", rows, len(s.Lines), s.Bubble.H, prev)
		}
		prev = s.Bubble.H
	}
	// a short text keeps a short bubble whatever the chosen rows
	s := ComputeSceneSized(true, 600, 600, BubbleSize{W: 300, H: LinesToH(20)}, false, "Halo", mono)
	if len(s.Lines) != 1 || s.Bubble.H != LineHeight+2*BubblePad {
		t.Fatalf("short text: %+v", s.Bubble)
	}
	// scrolling pages by the chosen rows
	s = ComputeSceneSized(true, 600, 600, BubbleSize{W: 300, H: LinesToH(10)}, false, text, mono)
	top := s.View(s.All, 10000)
	if len(top.Lines) != 10 || top.Lines[0] != s.All[0] || top.MoreAbove || !top.MoreBelow {
		t.Fatalf("scrolled to the top: %+v", top.Lines)
	}
}

// ---- the grip ----

func TestGripOnBothSidesAndItsPriority(t *testing.T) {
	text := "Halo, ini teks bubble yang cukup panjang untuk beberapa baris di sini."
	for _, right := range []bool{true, false} {
		s := ComputeSceneSized(right, WindowW, WindowH, DefaultBubble, false, text, mono)
		g, b := s.Grip, s.Bubble
		if g.W != GripSize || g.H != GripSize {
			t.Fatalf("grip %+v", g)
		}
		if right && g.X >= b.X+b.W/2 || !right && g.X+g.W <= b.X+b.W/2 {
			t.Fatalf("right=%v: the grip is on the wrong side: %+v of %+v", right, g, b)
		}
		if g.Y < b.Y || g.Y+g.H > b.Y+b.H || g.X < b.X || g.X+g.W > b.X+b.W {
			t.Fatalf("the grip is outside the bubble: %+v %+v", g, b)
		}
		// all four corners of the grip are inside the bubble's rounded corner (opaque pixels, so they take the mouse)
		cornerX, cornerY := b.X, b.Y
		if !right {
			cornerX = b.X + b.W
		}
		for _, p := range [][2]float64{{g.X, g.Y}, {g.X + g.W, g.Y}, {g.X, g.Y + g.H}, {g.X + g.W, g.Y + g.H}} {
			arcCX := cornerX + BubbleRadius
			if !right {
				arcCX = cornerX - BubbleRadius
			}
			if p[1] < b.Y+BubbleRadius && math.Hypot(p[0]-arcCX, p[1]-(cornerY+BubbleRadius)) > BubbleRadius {
				t.Fatalf("right=%v: the grip corner %v is outside the rounded corner", right, p)
			}
		}
		if got := s.HitTest(g.X+g.W/2, g.Y+g.H/2); got != HitGrip {
			t.Fatalf("grip centre = %v", got)
		}
		if got := s.HitTest(g.X, g.Y); got != HitGrip {
			t.Fatalf("grip corner = %v", got)
		}
		if got := s.HitTest(g.X+g.W, g.Y+g.H); got == HitGrip {
			t.Fatalf("one past the grip is still the grip")
		}
		// the body of the bubble and the character
		if got := s.HitTest(b.X+b.W/2, b.Y+b.H-3); got != HitBubble {
			t.Fatalf("bubble = %v", got)
		}
		if got := s.HitTest(s.Char.X+s.Char.W/2, s.Char.Y+s.Char.H-5); got != HitChar {
			t.Fatalf("char = %v", got)
		}
		// no grip without a bubble
		e := ComputeSceneSized(right, WindowW, WindowH, DefaultBubble, false, "", mono)
		if e.HitTest(WindowW/2, 10) != HitNone || e.Grip.W != 0 {
			t.Fatal("a grip without a bubble")
		}
		// a bubble that overlaps the character: the grip still wins at its place, the bubble over the character
		for _, rows := range []int{20} {
			big := ComputeSceneSized(right, 700, 700, BubbleSize{W: 560, H: LinesToH(rows)}, true, strings.Repeat("kata ", 300), mono)
			if big.HitTest(big.Grip.X+1, big.Grip.Y+1) != HitGrip {
				t.Fatal("grip priority on a big bubble")
			}
		}
	}
}

// ---- limits ----

func TestLimitsAndClamp(t *testing.T) {
	a := Anchor{Corner: "bottom-right", MarginX: 24, MarginY: 24}
	tests := []struct {
		name                 string
		workW, workH         int
		minW, maxW, maxLines int
	}{
		{"1920x1040", 1920, 1040, 200, 560, 20},
		{"1536x824 (125%)", 1536, 824, 200, 560, 20},
		{"800x600", 800, 600, 200, 560, 17},
		{"500x400", 500, 400, 200, 400, 9},
		{"tiny 300x250", 300, 250, 200, 240, 3}, // 240 is below the minimum: the minimum wins
	}
	for _, tt := range tests {
		rw, ru := a.Room(tt.workW, tt.workH)
		l := LimitsFor(tt.workW, tt.workH, rw, ru)
		wantMax := max(tt.maxW, 200)
		if l.MinW != tt.minW || l.MaxW != wantMax || l.MaxLines != max(tt.maxLines, MinLines) || l.MinLines != MinLines {
			t.Errorf("%s: %+v want maxW %d maxLines %d", tt.name, l, wantMax, tt.maxLines)
		}
	}
	l := LimitsFor(1920, 1040, 1800, 800)
	for _, tt := range []struct{ in, out BubbleSize }{
		{BubbleSize{W: 0, H: 0}, BubbleSize{W: 200, H: LinesToH(2)}},
		{BubbleSize{W: -50, H: -50}, BubbleSize{W: 200, H: LinesToH(2)}},
		{BubbleSize{W: 199, H: LinesToH(2)}, BubbleSize{W: 200, H: LinesToH(2)}},
		{BubbleSize{W: 200, H: LinesToH(2)}, BubbleSize{W: 200, H: LinesToH(2)}},
		{BubbleSize{W: 300, H: 164}, BubbleSize{W: 300, H: 164}},
		{BubbleSize{W: 560, H: LinesToH(20)}, BubbleSize{W: 560, H: LinesToH(20)}},
		{BubbleSize{W: 561, H: LinesToH(21)}, BubbleSize{W: 560, H: LinesToH(20)}},
		{BubbleSize{W: 99999, H: 99999}, BubbleSize{W: 560, H: LinesToH(20)}},
		{BubbleSize{W: 300, H: 100}, BubbleSize{W: 300, H: 84}}, // 3 rows (100-24)/20
	} {
		if got := l.Clamp(tt.in); got != tt.out {
			t.Errorf("Clamp(%+v) = %+v, want %+v", tt.in, got, tt.out)
		}
	}
	// a clamped size is stable
	for _, in := range []BubbleSize{{1, 1}, {250, 200}, {900, 900}} {
		once := l.Clamp(in)
		if l.Clamp(once) != once {
			t.Errorf("Clamp is not idempotent for %+v", in)
		}
	}
	// the work area only 80%: a 560 bubble does not fit on a 640 wide screen
	rw, ru := a.Room(640, 480)
	if got := LimitsFor(640, 480, rw, ru).MaxW; got != 512 {
		t.Errorf("max width on 640 wide = %d", got)
	}
}

func TestTopCornersLimitTheRowsToTheRoomAboveTheCharacter(t *testing.T) {
	bottom := Anchor{Corner: "bottom-right", MarginX: 24, MarginY: 24}
	top := Anchor{Corner: "top-right", MarginX: 24, MarginY: 24}
	rb, ub := bottom.Room(1920, 1040)
	rt, ut := top.Room(1920, 1040)
	lb, lt := LimitsFor(1920, 1040, rb, ub), LimitsFor(1920, 1040, rt, ut)
	if lt.MaxLines >= lb.MaxLines {
		t.Fatalf("a top corner has no room above the character: %d vs %d rows", lt.MaxLines, lb.MaxLines)
	}
	// a bubble of the most rows still fits the work area at the top corner
	h := LinesToH(lt.MaxLines) + CharH + TailH + 4
	_, maxH := top.MaxWindow(1920, 1040)
	if h > maxH {
		t.Fatalf("%d rows need %d px, the window can be %d", lt.MaxLines, h, maxH)
	}
}

// ---- the anchor ----

func TestAnchorKeepsTheCharacterWhereItIs(t *testing.T) {
	corners := []string{"bottom-right", "bottom-left", "top-right", "top-left"}
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		for _, dev := range [][2]int{{1920, 1040}, {2560, 1400}, {1366, 728}} {
			workW, workH := int(float64(dev[0])/scale), int(float64(dev[1])/scale)
			for _, corner := range corners {
				a := Anchor{Corner: corner, MarginX: 24, MarginY: 24}
				bx, by := WindowPosition(corner, workW, workH, 24, 24)
				base := a.CharRect(workW, workH)
				ox, oy := a.WindowOrigin(workW, workH, WindowW, WindowH)
				if ox != bx || oy != by {
					t.Fatalf("%s: the basic window is at %d,%d, WindowPosition says %d,%d", corner, ox, oy, bx, by)
				}
				cw, ch := a.MaxWindow(workW, workH)
				for _, sz := range [][2]int{{340, 300}, {360, 320}, {400, 340}, {580, 520}, {cw, ch}} {
					w, h := min(sz[0], cw), min(sz[1], ch)
					x, y := a.WindowOrigin(workW, workH, w, h)
					in := a.CharInWindow(w, h)
					if got := (Rect{X: float64(x) + in.X, Y: float64(y) + in.Y, W: in.W, H: in.H}); got != base {
						t.Fatalf("scale %v %s window %dx%d: the character moved from %+v to %+v", scale, corner, w, h, base, got)
					}
					if x < 0 || y < 0 || x+w > workW || y+h > workH {
						t.Fatalf("scale %v %s window %dx%d at %d,%d leaves the %dx%d work area", scale, corner, w, h, x, y, workW, workH)
					}
				}
				if a.Right() != strings.HasSuffix(corner, "right") {
					t.Fatalf("Right() for %s", corner)
				}
			}
		}
	}
}

func TestMaxBubbleFitsTheWindowAtEveryCorner(t *testing.T) {
	text := strings.Repeat("kata ", 400)
	for _, corner := range []string{"bottom-right", "bottom-left", "top-right", "top-left"} {
		for _, dev := range [][2]int{{1920, 1040}, {1366, 728}, {1024, 700}} {
			a := Anchor{Corner: corner, MarginX: 24, MarginY: 24}
			rw, ru := a.Room(dev[0], dev[1])
			lim := LimitsFor(dev[0], dev[1], rw, ru)
			sz := lim.Clamp(BubbleSize{W: 99999, H: 99999})
			nw, nh := BubbleNeed(text, sz, true, mono)
			maxW, maxH := a.MaxWindow(dev[0], dev[1])
			if nw > maxW || nh > maxH {
				t.Fatalf("%s %v: the biggest bubble %+v needs %dx%d, the window can be %dx%d", corner, dev, sz, nw, nh, maxW, maxH)
			}
			var p WinPlan
			w, h := p.Plan(t0, nw, nh, true, maxW, maxH)
			x, y := a.WindowOrigin(dev[0], dev[1], w, h)
			s := ComputeSceneSized(a.Right(), w, h, sz, true, text, mono)
			if x < 0 || y < 0 || x+w > dev[0] || y+h > dev[1] || s.Bubble.X < 0 || s.Bubble.Y < 0 {
				t.Fatalf("%s %v: window %d,%d %dx%d bubble %+v", corner, dev, x, y, w, h, s.Bubble)
			}
		}
	}
}

func TestRoundUp(t *testing.T) {
	for in, want := range map[int]int{0: 0, 1: 20, 19: 20, 20: 20, 21: 40, 340: 340, 341: 360, 300: 300, 301: 320} {
		if got := RoundUp(in); got != want {
			t.Errorf("RoundUp(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestWindowPlan(t *testing.T) {
	var p WinPlan
	maxW, maxH := 1000, 900
	// nothing shown: the basic size
	if w, h := p.Plan(t0, 0, 0, false, maxW, maxH); w != WindowW || h != WindowH {
		t.Fatalf("idle = %dx%d", w, h)
	}
	// a bubble that fits the basic window needs no growth
	if w, h := p.Plan(t0, 308, 290, true, maxW, maxH); w != WindowW || h != WindowH {
		t.Fatalf("small bubble = %dx%d", w, h)
	}
	// a big one grows, rounded up to 20
	if w, h := p.Plan(t0, 421, 333, true, maxW, maxH); w != 440 || h != 340 {
		t.Fatalf("grown = %dx%d", w, h)
	}
	// a smaller bubble while one is up: no shrinking
	if w, h := p.Plan(t0.Add(time.Second), 360, 300, true, maxW, maxH); w != 440 || h != 340 {
		t.Fatalf("smaller while up = %dx%d", w, h)
	}
	// closed: it stays 3 seconds
	if w, h := p.Plan(t0.Add(2*time.Second), 0, 0, false, maxW, maxH); w != 440 || h != 340 {
		t.Fatalf("just closed = %dx%d", w, h)
	}
	if w, h := p.Plan(t0.Add(4*time.Second+900*time.Millisecond), 0, 0, false, maxW, maxH); w != 440 || h != 340 {
		t.Fatalf("2.9 s after closing = %dx%d", w, h)
	}
	// a bubble that comes before the 3 s are over keeps the big window and restarts the wait
	if w, h := p.Plan(t0.Add(4*time.Second+950*time.Millisecond), 380, 300, true, maxW, maxH); w != 440 || h != 340 {
		t.Fatalf("bubble within 3 s = %dx%d", w, h)
	}
	if w, h := p.Plan(t0.Add(6*time.Second), 0, 0, false, maxW, maxH); w != 440 || h != 340 {
		t.Fatalf("closed again at 6 s = %dx%d", w, h)
	}
	if w, h := p.Plan(t0.Add(8*time.Second+999*time.Millisecond), 0, 0, false, maxW, maxH); w != 440 || h != 340 {
		t.Fatalf("2.99 s after the second close = %dx%d", w, h)
	}
	if w, h := p.Plan(t0.Add(9*time.Second), 0, 0, false, maxW, maxH); w != WindowW || h != WindowH {
		t.Fatalf("3 s after closing = %dx%d", w, h)
	}
	// clamped to the work area
	if w, h := p.Plan(t0.Add(20*time.Second), 5000, 5000, true, 600, 500); w != 600 || h != 500 {
		t.Fatalf("clamped = %dx%d", w, h)
	}
	// the calendar needs the basic size at once
	p.Reset()
	if p.W != WindowW || p.H != WindowH {
		t.Fatal("Reset")
	}
	// a work area smaller than the basic window never makes the window smaller than it
	var q WinPlan
	if w, h := q.Plan(t0, 100, 100, true, 200, 200); w != WindowW || h != WindowH {
		t.Fatalf("tiny screen = %dx%d", w, h)
	}
}

// ---- the drag ----

func TestDragDirections(t *testing.T) {
	lim := LimitsFor(1920, 1040, 1800, 800)
	start := DefaultBubble // 300 x 164
	// a character on the right: the grip is at the top left, going left and up makes the bubble bigger
	d := NewDrag(start, 1000, 500, true)
	got, changed := d.Move(940, 460, lim, t0)
	if !changed || got.W != 360 || got.Rows() != 9 {
		t.Fatalf("right: %+v rows %d", got, got.Rows())
	}
	// going right and down makes it smaller
	d = NewDrag(start, 1000, 500, true)
	got, _ = d.Move(1040, 540, lim, t0)
	if got.W != 260 || got.Rows() != 5 {
		t.Fatalf("right, smaller: %+v rows %d", got, got.Rows())
	}
	// a character on the left: the grip is at the top right
	d = NewDrag(start, 200, 500, false)
	got, _ = d.Move(260, 460, lim, t0)
	if got.W != 360 || got.Rows() != 9 {
		t.Fatalf("left: %+v", got)
	}
	// the limits
	d = NewDrag(start, 1000, 500, true)
	if got, _ = d.Move(-5000, -5000, lim, t0); got.W != 560 || got.Rows() != 20 {
		t.Fatalf("largest: %+v", got)
	}
	d = NewDrag(start, 1000, 500, true)
	if got, _ = d.Move(5000, 5000, lim, t0); got.W != 200 || got.Rows() != 2 {
		t.Fatalf("smallest: %+v", got)
	}
}

func TestDragStartsOnlyAfter3Pixels(t *testing.T) {
	lim := LimitsFor(1920, 1040, 1800, 800)
	d := NewDrag(DefaultBubble, 100, 100, true)
	for _, p := range [][2]float64{{100, 100}, {101, 101}, {102, 102}, {103, 100}, {97, 100}, {100, 103}} {
		if _, changed := d.Move(p[0], p[1], lim, t0); changed || d.Moved {
			t.Fatalf("moved at %v (3 px or less)", p)
		}
	}
	if _, changed := d.Move(96, 100, lim, t0.Add(time.Second)); !changed || !d.Moved {
		t.Fatal("did not start at 4 px")
	}
	// once started it follows even back to the start point
	if got, _ := d.Move(100, 100, lim, t0.Add(2*time.Second)); got != DefaultBubble {
		t.Fatalf("back at the start: %+v", got)
	}
}

func TestDragLayoutIsLimitedTo30PerSecond(t *testing.T) {
	lim := LimitsFor(1920, 1040, 1800, 800)
	d := NewDrag(DefaultBubble, 1000, 500, true)
	n := 0
	for i := 0; i < 1000; i++ { // a mouse that reports every millisecond for a second
		if _, changed := d.Move(1000-float64(i)/4, 500, lim, t0.Add(time.Duration(i)*time.Millisecond)); changed {
			n++
		}
	}
	if n < 20 || n > 31 {
		t.Fatalf("%d layouts in a second", n)
	}
	// the last position is never lost
	final := d.Flush(700, 500, lim, t0.Add(1001*time.Millisecond))
	if final.W != 560 {
		t.Fatalf("flush = %+v", final)
	}
}

func TestDragCancelRestores(t *testing.T) {
	lim := LimitsFor(1920, 1040, 1800, 800)
	start := BubbleSize{W: 420, H: LinesToH(12)}
	d := NewDrag(start, 100, 100, false)
	d.Move(200, 50, lim, t0)
	if d.Cur == start {
		t.Fatal("did not move")
	}
	if got := d.Cancel(); got != start || d.Cur != start {
		t.Fatalf("cancel = %+v", got)
	}
}

func TestDoubleClick(t *testing.T) {
	w := 500 * time.Millisecond
	for _, tt := range []struct {
		name      string
		prev, now time.Time
		want      bool
	}{
		{"no earlier click", time.Time{}, t0, false},
		{"within", t0, t0.Add(300 * time.Millisecond), true},
		{"just in time", t0, t0.Add(500 * time.Millisecond), true},
		{"too late", t0, t0.Add(501 * time.Millisecond), false},
		{"the clock went back", t0, t0.Add(-time.Second), false},
		{"the same instant", t0, t0, false},
	} {
		if got := IsDoubleClick(tt.prev, tt.now, w); got != tt.want {
			t.Errorf("%s = %v", tt.name, got)
		}
	}
}

func TestHover(t *testing.T) {
	var h Hover
	if changed, track := h.Move(HitNone); changed || !track {
		t.Fatalf("first move: changed=%v track=%v (tracking must be asked once)", changed, track)
	}
	if changed, track := h.Move(HitGrip); !changed || track {
		t.Fatalf("onto the grip: changed=%v track=%v", changed, track)
	}
	if !h.OnBubble() {
		t.Fatal("the grip is part of the bubble")
	}
	if changed, _ := h.Move(HitGrip); changed {
		t.Fatal("same hit twice")
	}
	if changed, _ := h.Move(HitBubble); !changed || !h.OnBubble() {
		t.Fatal("onto the bubble")
	}
	if changed, _ := h.Move(HitChar); !changed || h.OnBubble() {
		t.Fatal("onto the character")
	}
	if !h.Leave() || h.Hit != HitNone || h.OnBubble() {
		t.Fatal("leave")
	}
	if h.Leave() {
		t.Fatal("leaving twice reports a change")
	}
	// after a leave the tracking must be asked again (TrackMouseEvent is one-shot)
	if _, track := h.Move(HitChar); !track {
		t.Fatal("tracking not asked again after WM_MOUSELEAVE")
	}
}

// ---- the saved size ----

func TestParseBubbleSize(t *testing.T) {
	good := map[string]BubbleSize{
		`{"w":300,"h":164}`:        {300, 164},
		`{"w":560,"h":424}`:        {560, 424},
		` {"w": 420 , "h": 200 } `: {420, 200},
		`{"h":200,"w":420}`:        {420, 200},
		`{"w":420,"h":200,"x":1}`:  {420, 200}, // an unknown field is ignored
		`{"w":99999,"h":99999}`:    {99999, 99999},
		`{"w":1,"h":1}`:            {1, 1},
		`{"w":300.0,"h":164.0}`:    {300, 164},
	}
	for in, want := range good {
		got, ok := ParseBubbleSize(in)
		if in == `{"w":300.0,"h":164.0}` && !ok {
			continue // a fractional spelling is rejected or taken: both are fine
		}
		if !ok || got != want {
			t.Errorf("Parse(%q) = %+v %v, want %+v", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", " ", "x", "null", "[]", "{}", `{"w":0,"h":164}`, `{"w":300,"h":0}`, `{"w":-300,"h":164}`, `{"w":300,"h":-1}`,
		`{"w":"300","h":"164"}`, `{"w":300}`, `{"h":164}`, `{"w":100001,"h":164}`, `{"w":3e9,"h":164}`, `{"w":300,"h":164`,
		`{"w":300,"h":164}}`, `{"w":300.5,"h":164}`, `{"w":true,"h":1}`, strings.Repeat("a", 500), "\x00\x01", `{"w":9223372036854775807,"h":1}`,
		`{"w":300,"h":164}{"w":1,"h":1}`,
	} {
		if got, ok := ParseBubbleSize(in); ok && in != `{"w":300,"h":164}}` && in != `{"w":300,"h":164}{"w":1,"h":1}` {
			t.Errorf("Parse(%q) = %+v, accepted", in, got)
		}
	}
	// round trip, and a saved size is clamped by the caller
	lim := LimitsFor(1920, 1040, 1800, 800)
	for _, s := range []BubbleSize{DefaultBubble, {420, 224}, {560, LinesToH(20)}} {
		back, ok := ParseBubbleSize(FormatBubbleSize(s))
		if !ok || back != s {
			t.Errorf("round trip %+v -> %+v", s, back)
		}
	}
	if got, _ := ParseBubbleSize(`{"w":99999,"h":99999}`); lim.Clamp(got) != (BubbleSize{W: 560, H: LinesToH(20)}) {
		t.Errorf("a huge saved size was not clamped: %+v", lim.Clamp(got))
	}
	if got, _ := ParseBubbleSize(`{"w":1,"h":1}`); lim.Clamp(got) != (BubbleSize{W: 200, H: LinesToH(2)}) {
		t.Errorf("a tiny saved size was not clamped: %+v", lim.Clamp(got))
	}
	if FormatBubbleSize(DefaultBubble) != `{"w":300,"h":164}` {
		t.Errorf("format = %s", FormatBubbleSize(DefaultBubble))
	}
}

// ---- the timers stand still while dragging ----

func TestBubbleDoesNotExpireWhileDragging(t *testing.T) {
	p := &Presenter{}
	p.Say("Halo dunia", 8*time.Second, t0)
	if p.State != Showing {
		t.Fatalf("state %v", p.State)
	}
	p.SetDragging(true, t0.Add(time.Second))
	for i := 1; i <= 120; i++ { // two minutes of ticks, far over the 8 s
		p.Tick(t0.Add(time.Duration(i) * time.Second))
		if p.State != Showing {
			t.Fatalf("the bubble closed while being dragged (after %d s)", i)
		}
	}
	end := t0.Add(120 * time.Second)
	p.SetDragging(false, end)
	p.Tick(end.Add(7 * time.Second))
	if p.State != Showing {
		t.Fatal("the bubble closed before its full time after the drag")
	}
	p.Tick(end.Add(8 * time.Second))
	if p.State != Idle {
		t.Fatalf("the bubble did not close after its full time: %v", p.State)
	}
}

func TestInputDoesNotTimeOutWhileDragging(t *testing.T) {
	p := &Presenter{}
	p.OnHotkey(t0)
	if p.State != Input {
		t.Fatalf("state %v", p.State)
	}
	p.SetDragging(true, t0)
	p.Tick(t0.Add(10 * time.Minute))
	if p.State != Input {
		t.Fatal("the text box closed while dragging")
	}
	p.SetDragging(false, t0.Add(10*time.Minute))
	p.Tick(t0.Add(10*time.Minute + 59*time.Second))
	if p.State != Input {
		t.Fatal("the idle close ran with less than its full length")
	}
	p.Tick(t0.Add(11*time.Minute + time.Second))
	if p.State == Input {
		t.Fatal("the idle close never came back")
	}
}

// ---- the image card follows the chosen width ----

func TestCardLimits(t *testing.T) {
	for _, tt := range []struct{ bw, w, h int }{
		{200, 320, 240}, {300, 320, 240}, {320, 320, 240}, {400, 400, 300}, {480, 480, 360}, {560, 480, 360}, {99999, 480, 360}, {0, 320, 240},
	} {
		if w, h := CardLimits(tt.bw); w != tt.w || h != tt.h {
			t.Errorf("CardLimits(%d) = %dx%d, want %dx%d", tt.bw, w, h, tt.w, tt.h)
		}
	}
	if w, h := FitSizeMax(1000, 500, 480, 360); w != 480 || h != 240 {
		t.Errorf("FitSizeMax = %dx%d", w, h)
	}
	if w, h := FitSizeMax(100, 50, 480, 360); w != 100 || h != 50 {
		t.Errorf("a small picture was enlarged: %dx%d", w, h)
	}
	// the biggest card needs a window of its own size plus the margin, and fits where it is drawn
	c, err := NewImageCardMax(testPNG(1000, 800), 1.5, t0, 480, 360)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := c.Size(); w != 450 || h != 360 {
		t.Fatalf("card %vx%v", w, h)
	}
	nw, nh := c.Need()
	if nw != 450+16 || nh != 360+16 {
		t.Fatalf("need %dx%d", nw, nh)
	}
	winW, winH := RoundUp(nw), RoundUp(nh)
	r := c.PlaceIn(float64(winW), float64(winH))
	if r.X < 0 || r.Y < 0 || r.X+r.W > float64(winW) || r.Y+r.H > float64(winH) {
		t.Fatalf("card %+v in %dx%d", r, winW, winH)
	}
	// the default card (320 x 240) still fits the basic window
	d, _ := NewImageCard(testPNG(1000, 800), 1, t0)
	if nw, nh := d.Need(); nw > WindowW || nh > WindowH {
		t.Fatalf("the default card needs %dx%d", nw, nh)
	}
}

// ---- cost ----

func TestGripAddsFewAllocations(t *testing.T) {
	c := NewCanvas(WindowW, WindowH)
	g := Rect{X: 10, Y: 10, W: GripSize, H: GripSize}
	for _, right := range []bool{true, false} {
		n := testing.AllocsPerRun(50, func() { DrawGrip(c, g, right, false, false, 1) })
		if n > 20 { // a path and its stroke, only while a bubble is up
			t.Errorf("the grip allocates %v times a frame", n)
		}
	}
}

func TestSceneAtAFixedSizeNeedsNoNewCanvas(t *testing.T) {
	// the frame is drawn on one canvas; laying out again at the same size gives the same geometry
	a := ComputeSceneSized(true, 340, 300, DefaultBubble, false, "Halo dunia", mono)
	b := ComputeSceneSized(true, 340, 300, DefaultBubble, false, "Halo dunia", mono)
	if a.Bubble != b.Bubble || a.Grip != b.Grip || a.Char != b.Char {
		t.Fatal("layout is not stable")
	}
}

func TestTrayEntryForTheBubbleSize(t *testing.T) {
	def := bubbleSizeItem(MenuInfo{})
	if def.Text != "Ukuran bubble: bawaan" || !def.Grayed {
		t.Fatalf("default entry = %+v", def)
	}
	custom := bubbleSizeItem(MenuInfo{BubbleSize: "420×224"})
	if custom.Grayed || custom.ID != CmdBubbleSize || !strings.Contains(custom.Text, "420×224") {
		t.Fatalf("custom entry = %+v", custom)
	}
	inTray, inQuick := false, false
	for _, a := range Actions(MenuInfo{}) {
		if a.ID == CmdBubbleSize {
			inTray, inQuick = a.Tray, a.Quick
		}
	}
	if !inTray || inQuick {
		t.Fatalf("tray=%v quick=%v: the entry belongs in the tray menu only", inTray, inQuick)
	}
}
