package overlay

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"golang.org/x/image/font"

	"github.com/ardwiinoo/tunas/internal/music"
)

// The texts the card draws itself. MusicCardStrings lists them all for the test of the glyphs:
// there are no Unicode icons, so every character here must be a letter, a digit or ordinary
// punctuation that the font of the bubble has.
const (
	muTxtPlaceholder = "Ketik judul atau artis, lalu Enter"
	muTxtSearching   = "Mencari…"
	muTxtFromSpotify = "dari Spotify"
	muTxtUndo        = "Dihapus · Urungkan"
	muTxtClear       = "Kosongkan"
	muTxtSure        = "Yakin?"
	muTxtTaken1      = music.TakenOverCard1
	muTxtTaken2      = music.TakenOverCard2
	muTxtReclaim     = "Ambil alih kembali"
	muTxtSilent      = "Senyap"
	muTxtTakenHead   = "Diambil alih"
	muTxtSilentHint  = "Cek perangkat keluaran dan mixer volume Windows."
	muTxtReconnect   = "Sambungkan ulang"
	muTxtBusy        = "…"
	muTxtQueue       = "Antrean"
	muTxtQueueEmpty  = "Antrean kosong"
	muTxtLogin       = "Masuk ke Spotify"
	muTxtConnect     = "Sambungkan"
	muTxtDisconnect  = "Putuskan"
	muTxtNothing     = "Belum ada lagu yang diputar"
	muTxtVolume      = "Volume"
	muTxtAdd         = "Tambah ke antrean"
	muMargin         = 8.0 // from the edge of the window to the card
)

// muTexts are the fixed texts, for the test of the glyphs.
var muTexts = []string{muTxtBusy, muTxtPlaceholder, muTxtSearching, muTxtQueue, muTxtQueueEmpty, muTxtLogin, muTxtConnect, muTxtDisconnect,
	muTxtNothing, muTxtVolume, muTxtAdd}

// MusicNeed is the size of the window the card needs, in logical px.
func MusicNeed() (w, h int) { return int(MuW + 2*muMargin), int(MuH + 2*muMargin) }

var (
	muMuted  = colCalMuted
	muSel    = colCalSel
	muInk    = ColBubbleInk
	muAccnt  = ColLine
	muTrack  = hexColor(0xE1DED2, 255)
	muDanger = hexColor(0xF2C7C0, 255) // the row that a drag to the left would remove
)

// fillRect fills a rectangle of device pixels with an opaque colour: no allocation. The progress and
// the volume are drawn with it, so a frame of the progress costs nothing but these writes.
func fillRect(img *image.RGBA, x0, y0, x1, y1 int, col color.RGBA) {
	b := img.Bounds()
	x0, y0, x1, y1 = max(x0, b.Min.X), max(y0, b.Min.Y), min(x1, b.Max.X), min(y1, b.Max.Y)
	for y := y0; y < y1; y++ {
		i := img.PixOffset(x0, y)
		for x := x0; x < x1; x++ {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = col.R, col.G, col.B, 255
			i += 4
		}
	}
}

// px turns a logical rectangle of the card into device pixels (the card is at the margin).
func (r Rect) px(s, ox, oy float64) (x0, y0, x1, y1 int) {
	return int(math.Round((r.X + ox) * s)), int(math.Round((r.Y + oy) * s)),
		int(math.Round((r.X + r.W + ox) * s)), int(math.Round((r.Y + r.H + oy) * s))
}

// DrawMusicBar draws the progress bar and the volume bar again: the part that moves. It allocates nothing.
func DrawMusicBar(img *image.RGBA, card *MusicCard, s float64, now time.Time) {
	l := card.Layout()
	bar := func(r Rect, frac float64) {
		x0, y0, x1, y1 := r.px(s, card.OX, card.OY)
		fillRect(img, x0, y0, x1, y1, muTrack)
		fillRect(img, x0, y0, x0+int(float64(x1-x0)*min(max(frac, 0), 1)), y1, muAccnt)
	}
	if !card.Snap.Taken && !card.Snap.Silent {
		bar(l.Bar, card.Snap.Fraction(now))
	}
	vol := float64(card.Snap.Volume) / 100
	if card.Snap.Volume < 0 {
		vol = 1
	}
	bar(l.VolBar, vol)
}

// DrawMusic draws the whole card at device scale s. cover is the small picture (nil: a note).
func DrawMusic(c *Canvas, card *MusicCard, cover *ImageCard, face font.Face, measure func(string) float64, s float64, now time.Time) {
	c.Clear()
	l := card.Layout()
	ox, oy := card.OX, card.OY
	f := func(v float64) float32 { return float32(v * s) }
	bg := roundRectPath(f(ox), f(oy), f(MuW), f(MuH), f(BubbleRadius))
	c.Fill(bg, ColBubble)
	c.Stroke(bg, f(1.5), muInk)
	put := func(str string, x, y float64, col color.RGBA) { text(c, face, s, str, x+ox, y+oy, col) }
	at := func(r Rect) (float32, float32, float32, float32) { return f(r.X + ox), f(r.Y + oy), f(r.W), f(r.H) }
	rr := func(r Rect, rad float64) *Path {
		x, y, w, h := at(r)
		return roundRectPath(x, y, w, h, f(rad))
	}
	snap := card.Snap

	// head: the state as a shape, then its text, then Connect or Disconnect, then close
	x, y, w, h := at(l.ConnIcon)
	connShape(c, snap.Conn.Kind, x, y, w, h, s)
	put(clip(snap.Conn.Text, measure, l.ConnText.W), l.ConnText.X, l.ConnText.Y, muInk)
	btnText := muTxtConnect
	switch {
	case snap.Conn.Kind == music.ConnLogin:
		btnText = muTxtLogin
	}
	if snap.Conn.Kind != music.ConnOn && snap.Conn.Kind != music.ConnConnecting { // connected: no button, the head is only the state
		button(c, face, measure, s, l.ConnectBtn.shift(ox, oy), btnText)
	}
	x, y, w, h = at(l.CloseBtn)
	iconClose(c, x, y, w, h, s, muInk)

	// the search box and its button
	box := rr(l.SearchBox, 6)
	c.Fill(box, hexColor(0xFFFFFF, 255))
	edge := muTrack
	if card.Focus == MuFocusSearch {
		edge = muAccnt
	}
	c.Stroke(box, f(1.5), edge)
	draft := card.Draft
	room := l.SearchBox.W - 16
	switch {
	case draft == "" && card.State == MuSearching:
		put(muTxtSearching, l.SearchBox.X+8, l.SearchBox.Y+3, muMuted)
	case draft == "":
		put(clip(muTxtPlaceholder, measure, room), l.SearchBox.X+8, l.SearchBox.Y+3, muMuted)
	default:
		tail := []rune(draft)
		for len(tail) > 1 && measure(string(tail)) > room-6 {
			tail = tail[1:]
		}
		put(string(tail), l.SearchBox.X+8, l.SearchBox.Y+3, muInk)
		if card.Focus == MuFocusSearch { // the caret
			cx := l.SearchBox.X + 8 + measure(string(tail)) + 1
			var p Path
			p.MoveTo(f(cx+ox), f(l.SearchBox.Y+oy+5))
			p.LineTo(f(cx+ox), f(l.SearchBox.Y+oy+l.SearchBox.H-5))
			c.Stroke(&p, f(1.2), muInk)
		}
	}
	sb := rr(l.SearchBtn, 6)
	c.Fill(sb, muAccnt)
	x, y, w, h = at(l.SearchBtn)
	iconSearch(c, x, y, w, h, s, ColBubble)

	// the results: a row of title and artist, and a button to add to the queue
	for i := 0; i < muResults; i++ {
		if i >= len(card.Results) {
			if i == 0 && (card.State == MuError && card.Msg != "") {
				put(clip(card.Msg, measure, l.Rows[0].W), l.Rows[0].X+4, l.Rows[0].Y, muInk)
			}
			continue
		}
		row, r := card.Results[i], l.Rows[i]
		if i == card.Sel && card.Focus == MuFocusList {
			c.Fill(rr(r, 4), muSel)
		}
		titleW := math.Min(measure(row.Title), r.W*0.6)
		put(clip(row.Title, measure, titleW), r.X+4, r.Y, muInk)
		put(clip(row.Artist, measure, r.W-titleW-14), r.X+4+titleW+8, r.Y, muMuted)
		x, y, w, h = at(l.AddBtns[i])
		if card.Busy(MuAdd, row.URI) {
			put(muTxtBusy, l.AddBtns[i].X+4, l.AddBtns[i].Y, muMuted) // the request is out: a second click does nothing
		} else {
			iconPlus(c, x, y, w, h, s, muAccnt)
		}
	}

	// the song: cover, title once, artist once, the bar, its times
	notice := snap.Taken || snap.Silent
	cx, cy, cw, chh := at(l.Cover)
	switch {
	case notice: // a box instead of the cover: nothing is cut with "…", the words are wrapped
	case cover != nil && cover.Pix != nil && cover.Scale == s:
		blit(c.Img, cover.Pix, int(math.Round(float64(cx))), int(math.Round(float64(cy))))
	default:
		sq := roundRectPath(cx, cy, cw, chh, f(8))
		c.Fill(sq, muTrack)
		iconNote(c, cx, cy, cw, chh, s, muAccnt)
	}
	switch {
	case notice:
		ax, ay, aw, ah := at(l.Alert)
		box := roundRectPath(ax, ay, aw, ah, f(8))
		c.Fill(box, muSel)
		c.Stroke(box, f(1.5), muAccnt)
		head, body, btn := muTxtSilent, muTxtSilentHint, ""
		if snap.Taken {
			head, body, btn = muTxtTakenHead, muTxtTaken1+" "+muTxtTaken2, muTxtReclaim
		} else if snap.GaveUp {
			btn = muTxtReconnect
		}
		x, y, w, h = at(Rect{X: l.Alert.X + 10, Y: l.Alert.Y + 8, W: 18, H: 18})
		if snap.Taken {
			iconOtherDevice(c, x, y, w, h, s, muAccnt)
		} else {
			iconSilent(c, x, y, w, h, s, muAccnt)
		}
		put(head, l.Alert.X+34, l.Alert.Y+6, muInk)
		put(head, l.Alert.X+34.7, l.Alert.Y+6, muInk)
		for i, ln := range Wrap(body, l.Alert.W-24, measure) {
			if i < 2 {
				put(ln, l.Alert.X+12, l.Alert.Y+28+float64(i)*20, muInk)
			}
		}
		if btn != "" {
			button(c, face, measure, s, l.NoticeBtn, btn)
		}
	case snap.HasTrack:
		title := clip(snap.Title, measure, l.Title.W-1)
		put(title, l.Title.X, l.Title.Y, muInk)
		put(title, l.Title.X+0.7, l.Title.Y, muInk) // the font has no bold: the line is drawn twice, a little apart
		put(clip(snap.Artist, measure, l.Artist.W), l.Artist.X, l.Artist.Y, muMuted)
		put(muClock(snap.Position(now)), l.TimeL.X, l.TimeL.Y, muMuted)
		put(muClock(snap.Dur), l.TimeR.X+l.TimeR.W-measure(muClock(snap.Dur)), l.TimeR.Y, muMuted)
	default:
		put(clip(muTxtNothing, measure, l.Title.W), l.Title.X, l.Title.Y, muMuted)
	}
	DrawMusicBar(c.Img, card, s, now)

	// the buttons and the volume; faint while another device plays (they do nothing then, and the notice says why)
	ink := muInk
	if snap.Taken {
		ink = muMuted
	}
	for _, b := range []struct {
		r    Rect
		draw func(*Canvas, float32, float32, float32, float32, float64, color.RGBA)
	}{{l.Prev, iconPrev}, {l.Next, iconNext}} {
		x, y, w, h = at(b.r)
		b.draw(c, x, y, w, h, s, ink)
	}
	x, y, w, h = at(l.Toggle)
	if snap.HasTrack && !snap.Paused {
		iconPause(c, x, y, w, h, s, ink)
	} else {
		iconPlay(c, x, y, w, h, s, ink)
	}
	if snap.Modes { // repeat and shuffle show the real state of the player: a shape each, and two words
		x, y, w, h = at(l.Shuffle)
		iconShuffle(c, x, y, w, h, s, modeColour(snap.Shuffle))
		x, y, w, h = at(l.Repeat)
		iconRepeat(c, x, y, w, h, s, snap.Repeat)
		words := music.ShuffleText(snap.Shuffle) + " · " + music.RepeatText(snap.Repeat)
		put(clip(words, measure, l.ModeText.W), l.ModeText.X+l.ModeText.W-math.Min(measure(words), l.ModeText.W), l.ModeText.Y, muMuted)
	}
	x, y, w, h = at(l.VolIcon)
	iconVolume(c, x, y, w, h, s, muInk)

	// the queue: first the songs of Tunas, then the ones that come from Spotify; never the song that plays
	put(muTxtQueue, l.QueueLabel.X, l.QueueLabel.Y, muInk)
	if snap.QueueNote != "" {
		room := l.QueueLabel.W - measure(muTxtQueue) - 8
		if snap.Modes {
			room -= l.ModeText.W + 8 // the words of repeat and shuffle have the right end of the line
		}
		put(clip(snap.QueueNote, measure, room), l.QueueLabel.X+measure(muTxtQueue)+8, l.QueueLabel.Y, muMuted)
	}
	swRow, swDx := card.SwipeOffset()
	switch {
	case len(snap.Queue) == 0:
		put(muTxtQueueEmpty, l.QueueRows[0].X+4, l.QueueRows[0].Y, muMuted)
	default:
		for i, q := range snap.Queue {
			if i >= muQueue {
				break
			}
			r := l.QueueRows[i]
			dx := card.ShakeOffset(i)
			if i == swRow {
				dx = swDx
				// the row turns "red" as it is dragged: the more, the more it shows that letting go removes it
				frac := min(-swDx/math.Max(swipeAbs, r.W*swipeFrac), 1)
				c.Fill(rr(r, 4), blend(muSel, muDanger, frac))
			} else if i == card.HoverRow() || (i == card.SelRow() && card.Focus == MuFocusQueue) {
				c.Fill(rr(r, 4), muSel)
			}
			rowColour := muInk
			if q.FromSpotify {
				rowColour = muMuted
			}
			right := r.W - 22
			if q.FromSpotify {
				right -= measure(muTxtFromSpotify) + 8
			}
			tw := math.Min(measure(q.Title), right*0.6)
			put(clip(q.Title, measure, tw), r.X+4+dx, r.Y, rowColour)
			put(clip(q.Artist, measure, right-tw-14), r.X+4+tw+8+dx, r.Y, muMuted)
			switch {
			case q.FromSpotify:
				put(muTxtFromSpotify, r.X+r.W-measure(muTxtFromSpotify)-4, r.Y, muMuted)
			case q.Locked: // handed to Spotify: a padlock, and the sentence is said when it is tried
				x, y, w, h = at(Rect{X: r.X + r.W - 16, Y: r.Y + 2, W: 12, H: 14})
				iconLock(c, x, y, w, h, s, muMuted)
			case i == card.HoverRow() || (i == card.SelRow() && card.Focus == MuFocusQueue):
				x, y, w, h = at(l.QueueDel(i))
				iconClose(c, x, y, w, h, s, muInk)
			}
		}
		if len(snap.Queue) > muQueue && !card.UndoShowing() {
			put(fmt.Sprintf("dan %d lagi", len(snap.Queue)-muQueue), l.QueueMore.X+4, l.QueueMore.Y, muMuted)
		}
	}
	if card.UndoShowing() {
		put(muTxtUndo, l.UndoBtn().X+4, l.UndoBtn().Y, muAccnt)
	}
	if card.hasRemovable() {
		label := muTxtClear
		if card.ClearAsking() {
			label = muTxtSure
		}
		cb := l.ClearBtn()
		put(label, cb.X+cb.W-measure(label)-2, cb.Y, muAccnt)
	}
}

// blend mixes two colours: f = 0 is a, f = 1 is b.
func blend(a, b color.RGBA, f float64) color.RGBA {
	f = min(max(f, 0), 1)
	m := func(x, y uint8) uint8 { return uint8(float64(x)*(1-f) + float64(y)*f + 0.5) }
	return color.RGBA{m(a.R, b.R), m(a.G, b.G), m(a.B, b.B), 255}
}

// iconLock is a small padlock: a body and a shackle.
func iconLock(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var body Path
	body.MoveTo(x+w*0.1, y+h*0.45)
	body.LineTo(x+w*0.9, y+h*0.45)
	body.LineTo(x+w*0.9, y+h*0.95)
	body.LineTo(x+w*0.1, y+h*0.95)
	body.Close()
	c.Fill(&body, col)
	var sh Path
	sh.MoveTo(x+w*0.28, y+h*0.45)
	sh.LineTo(x+w*0.28, y+h*0.3)
	sh.QuadTo(x+w*0.5, y+h*0.02, x+w*0.72, y+h*0.3)
	sh.LineTo(x+w*0.72, y+h*0.45)
	c.Stroke(&sh, float32(1.4*s), col)
}

func (r Rect) shift(dx, dy float64) Rect { return Rect{X: r.X + dx, Y: r.Y + dy, W: r.W, H: r.H} }

func button(c *Canvas, face font.Face, measure func(string) float64, s float64, r Rect, label string) {
	p := roundRectPath(float32(r.X*s), float32(r.Y*s), float32(r.W*s), float32(r.H*s), float32(6*s))
	c.Fill(p, hexColor(0xFFFFFF, 255))
	c.Stroke(p, float32(1.5*s), muAccnt)
	label = clip(label, measure, r.W-10)
	text(c, face, s, label, r.X+(r.W-measure(label))/2, r.Y+2, muInk)
}

func muClock(d time.Duration) string {
	sec := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// ---- icons: all drawn with Path inside the box (x, y, w, h) in device px ----

func iconPlay(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x+w*0.32, y+h*0.2)
	p.LineTo(x+w*0.32, y+h*0.8)
	p.LineTo(x+w*0.72, y+h*0.5)
	p.Close()
	c.Fill(&p, col)
}

func iconPause(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	for _, dx := range []float32{0.3, 0.55} {
		var p Path
		p.MoveTo(x+w*dx, y+h*0.2)
		p.LineTo(x+w*(dx+0.15), y+h*0.2)
		p.LineTo(x+w*(dx+0.15), y+h*0.8)
		p.LineTo(x+w*dx, y+h*0.8)
		p.Close()
		c.Fill(&p, col)
	}
}

func iconNext(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x+w*0.28, y+h*0.22)
	p.LineTo(x+w*0.28, y+h*0.78)
	p.LineTo(x+w*0.62, y+h*0.5)
	p.Close()
	p.MoveTo(x+w*0.66, y+h*0.22)
	p.LineTo(x+w*0.76, y+h*0.22)
	p.LineTo(x+w*0.76, y+h*0.78)
	p.LineTo(x+w*0.66, y+h*0.78)
	p.Close()
	c.Fill(&p, col)
}

func iconPrev(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x+w*0.72, y+h*0.22)
	p.LineTo(x+w*0.72, y+h*0.78)
	p.LineTo(x+w*0.38, y+h*0.5)
	p.Close()
	p.MoveTo(x+w*0.34, y+h*0.22)
	p.LineTo(x+w*0.24, y+h*0.22)
	p.LineTo(x+w*0.24, y+h*0.78)
	p.LineTo(x+w*0.34, y+h*0.78)
	p.Close()
	c.Fill(&p, col)
}

// modeColour is the ink of a mode button: strong when the mode is on, faint when it is off.
func modeColour(on bool) color.RGBA {
	if on {
		return muAccnt
	}
	return muMuted
}

// iconShuffle is two arrows that cross.
func iconShuffle(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var a Path
	a.MoveTo(x+w*0.2, y+h*0.32)
	a.LineTo(x+w*0.42, y+h*0.32)
	a.LineTo(x+w*0.58, y+h*0.68)
	a.LineTo(x+w*0.76, y+h*0.68)
	a.MoveTo(x+w*0.2, y+h*0.68)
	a.LineTo(x+w*0.42, y+h*0.68)
	a.LineTo(x+w*0.58, y+h*0.32)
	a.LineTo(x+w*0.76, y+h*0.32)
	c.Stroke(&a, float32(1.6*s), col)
	for _, yy := range []float32{0.32, 0.68} { // the two heads
		var t Path
		t.MoveTo(x+w*0.74, y+h*(yy-0.12))
		t.LineTo(x+w*0.88, y+h*yy)
		t.LineTo(x+w*0.74, y+h*(yy+0.12))
		t.Close()
		c.Fill(&t, col)
	}
}

// iconRepeat is a loop with a head. Off: faint, with a slash across. All: strong. One song: strong, and a
// short bar of a "1" in the middle of the loop, so that the three modes are three shapes.
func iconRepeat(c *Canvas, x, y, w, h float32, s float64, mode string) {
	col := modeColour(mode != music.RepeatOff)
	var l Path
	l.MoveTo(x+w*0.3, y+h*0.3)
	l.LineTo(x+w*0.74, y+h*0.3)
	l.LineTo(x+w*0.74, y+h*0.5)
	l.MoveTo(x+w*0.7, y+h*0.7)
	l.LineTo(x+w*0.26, y+h*0.7)
	l.LineTo(x+w*0.26, y+h*0.5)
	c.Stroke(&l, float32(1.6*s), col)
	var head Path
	head.MoveTo(x+w*0.62, y+h*0.18)
	head.LineTo(x+w*0.78, y+h*0.3)
	head.LineTo(x+w*0.62, y+h*0.42)
	head.Close()
	head.MoveTo(x+w*0.38, y+h*0.58)
	head.LineTo(x+w*0.22, y+h*0.7)
	head.LineTo(x+w*0.38, y+h*0.82)
	head.Close()
	c.Fill(&head, col)
	switch mode {
	case music.RepeatTrack:
		var one Path
		one.MoveTo(x+w*0.46, y+h*0.4)
		one.LineTo(x+w*0.52, y+h*0.36)
		one.LineTo(x+w*0.52, y+h*0.64)
		c.Stroke(&one, float32(1.6*s), col)
	case music.RepeatOff:
		var cut Path
		cut.MoveTo(x+w*0.18, y+h*0.84)
		cut.LineTo(x+w*0.82, y+h*0.16)
		c.Stroke(&cut, float32(1.6*s), col)
	}
}

// iconOtherDevice is a screen with a small arrow leaving it: the music plays somewhere else.
func iconOtherDevice(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x+w*0.1, y+h*0.2)
	p.LineTo(x+w*0.9, y+h*0.2)
	p.LineTo(x+w*0.9, y+h*0.66)
	p.LineTo(x+w*0.1, y+h*0.66)
	p.Close()
	p.MoveTo(x+w*0.35, y+h*0.84)
	p.LineTo(x+w*0.65, y+h*0.84)
	c.Stroke(&p, float32(1.5*s), col)
	var a Path
	a.MoveTo(x+w*0.3, y+h*0.43)
	a.LineTo(x+w*0.7, y+h*0.43)
	c.Stroke(&a, float32(1.5*s), col)
	var t Path
	t.MoveTo(x+w*0.6, y+h*0.32)
	t.LineTo(x+w*0.76, y+h*0.43)
	t.LineTo(x+w*0.6, y+h*0.54)
	t.Close()
	c.Fill(&t, col)
}

// iconSilent is the speaker with a slash: the song runs and nothing comes out.
func iconSilent(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x+w*0.05, y+h*0.38)
	p.LineTo(x+w*0.3, y+h*0.38)
	p.LineTo(x+w*0.55, y+h*0.14)
	p.LineTo(x+w*0.55, y+h*0.86)
	p.LineTo(x+w*0.3, y+h*0.62)
	p.LineTo(x+w*0.05, y+h*0.62)
	p.Close()
	c.Fill(&p, col)
	var cut Path
	cut.MoveTo(x+w*0.68, y+h*0.3)
	cut.LineTo(x+w*0.95, y+h*0.7)
	cut.MoveTo(x+w*0.95, y+h*0.3)
	cut.LineTo(x+w*0.68, y+h*0.7)
	c.Stroke(&cut, float32(1.6*s), col)
}

func iconVolume(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x, y+h*0.36)
	p.LineTo(x+w*0.28, y+h*0.36)
	p.LineTo(x+w*0.55, y+h*0.12)
	p.LineTo(x+w*0.55, y+h*0.88)
	p.LineTo(x+w*0.28, y+h*0.64)
	p.LineTo(x, y+h*0.64)
	p.Close()
	c.Fill(&p, col)
	var a Path
	a.MoveTo(x+w*0.72, y+h*0.32)
	a.QuadTo(x+w*0.92, y+h*0.5, x+w*0.72, y+h*0.68)
	c.Stroke(&a, float32(1.4*s), col)
}

func iconSearch(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.Ellipse(x+w*0.44, y+h*0.44, w*0.2, h*0.2)
	c.Stroke(&p, float32(1.8*s), col)
	var l Path
	l.MoveTo(x+w*0.58, y+h*0.58)
	l.LineTo(x+w*0.78, y+h*0.78)
	c.Stroke(&l, float32(2.2*s), col)
}

func iconClose(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x+w*0.3, y+h*0.3)
	p.LineTo(x+w*0.7, y+h*0.7)
	p.MoveTo(x+w*0.7, y+h*0.3)
	p.LineTo(x+w*0.3, y+h*0.7)
	c.Stroke(&p, float32(1.8*s), col)
}

func iconPlus(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var p Path
	p.MoveTo(x+w*0.5, y+h*0.25)
	p.LineTo(x+w*0.5, y+h*0.75)
	p.MoveTo(x+w*0.25, y+h*0.5)
	p.LineTo(x+w*0.75, y+h*0.5)
	c.Stroke(&p, float32(1.8*s), col)
}

func iconNote(c *Canvas, x, y, w, h float32, s float64, col color.RGBA) {
	var head Path
	head.Ellipse(x+w*0.4, y+h*0.7, w*0.13, h*0.1)
	c.Fill(&head, col)
	var stem Path
	stem.MoveTo(x+w*0.52, y+h*0.68)
	stem.LineTo(x+w*0.52, y+h*0.25)
	stem.LineTo(x+w*0.72, y+h*0.36)
	c.Stroke(&stem, float32(2*s), col)
}

// connShape is the state of the connection as a shape: filled dot (connected), ring (not),
// three dots (connecting), a square with a dot (login needed), a triangle with a mark (error).
func connShape(c *Canvas, k music.ConnKind, x, y, w, h float32, s float64) {
	cx, cy := x+w/2, y+h/2
	switch k {
	case music.ConnOn:
		var p Path
		p.Ellipse(cx, cy, w*0.32, h*0.32)
		c.Fill(&p, muAccnt)
	case music.ConnConnecting:
		for i := -1; i <= 1; i++ {
			var p Path
			p.Ellipse(cx+float32(i)*w*0.3, cy, w*0.1, h*0.1)
			c.Fill(&p, muMuted)
		}
	case music.ConnLogin:
		sq := roundRectPath(x+w*0.15, y+h*0.15, w*0.7, h*0.7, w*0.12)
		c.Stroke(sq, float32(1.6*s), muInk)
		var d Path
		d.Ellipse(cx, cy, w*0.1, h*0.1)
		c.Fill(&d, muInk)
	case music.ConnError:
		var t Path
		t.MoveTo(cx, y+h*0.1)
		t.LineTo(x+w*0.92, y+h*0.88)
		t.LineTo(x+w*0.08, y+h*0.88)
		t.Close()
		c.Stroke(&t, float32(1.6*s), muInk)
		var m Path
		m.MoveTo(cx, y+h*0.38)
		m.LineTo(cx, y+h*0.62)
		c.Stroke(&m, float32(1.6*s), muInk)
		var d Path
		d.Ellipse(cx, y+h*0.75, w*0.05, h*0.05)
		c.Fill(&d, muInk)
	default:
		var p Path
		p.Ellipse(cx, cy, w*0.3, h*0.3)
		c.Stroke(&p, float32(1.6*s), muMuted)
	}
}

// MusicCardStringsAll is every text of the card: the fixed ones and the lines of the player.
func MusicCardStringsAll() []string {
	return append(MusicCardStrings(), muTexts...)
}
