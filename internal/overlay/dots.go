package overlay

import (
	"image/color"
	"math"
	"strings"
	"time"
)

// The waiting indicator (PRD Fase 20): three circles that move in a wave while Tunas
// waits for an answer, instead of the random sentences. The geometry is a pure function
// of the time; nothing is a picture.

// LoadingStyle is the setting loading.style.
type LoadingStyle string

// The styles. The zero value is Text: a Presenter nobody configured behaves as before.
const (
	StyleText LoadingStyle = "text" // the sentences with their animated dots, exactly as before Fase 20
	StyleDots LoadingStyle = "dots" // only the circles (and the Esc hint when it is very slow)
	StyleBoth LoadingStyle = "both" // the sentences without text dots, with the circles under them
)

// ParseLoadingStyle reads the setting ("" is not a style).
func ParseLoadingStyle(s string) (LoadingStyle, bool) {
	switch LoadingStyle(s) {
	case StyleText, StyleDots, StyleBoth:
		return LoadingStyle(s), true
	}
	return StyleText, false
}

// Geometry of the indicator, in logical px at scale 1.
const (
	DotDiameter = 6.0
	DotGap      = 8.0 // between two circles (the centres are DotDiameter+DotGap apart)
	DotBounce   = 3.0 // each circle moves up and down by this much
	DotMinAlpha = 0.45
	DotPeriod   = 1100 * time.Millisecond // one wave
	// CompactW and CompactH are the size of the bubble that holds only the circles.
	CompactW = 56.0
	CompactH = 32.0
	// compactHintTop is where the hint line starts below the circles.
	compactHintTop = 30.0
)

// Dot is one circle: its offset from the centre of the row, its radius and opacity.
type Dot struct {
	X, Y, R float32 // pixels (already multiplied by the scale); Y grows downwards
	A       float32 // 0.45 .. 1.0
}

// Dots are the three circles of one frame.
type Dots [3]Dot

// DotsFrame is where the circles are after elapsed time, at the given scale. Each moves
// as a sine with the same period, shifted by a third of a cycle from its neighbour (the
// wave): up and down by DotBounce, and between DotMinAlpha and 1 in opacity, brightest at
// the top. It does not allocate.
func DotsFrame(elapsed time.Duration, scale float64) Dots {
	var d Dots
	pitch := (DotDiameter + DotGap) * scale
	phase := math.Mod(float64(elapsed)/float64(DotPeriod), 1)
	for i := range d {
		s := math.Sin(2 * math.Pi * (phase - float64(i)/3))
		d[i] = Dot{
			X: float32(float64(i-1) * pitch),
			Y: float32(-DotBounce * s * scale),
			R: float32(DotDiameter / 2 * scale),
			A: float32(DotMinAlpha + (1-DotMinAlpha)*(0.5+0.5*s)),
		}
	}
	return d
}

// DotsStill is the one frame shown when nothing may move (animations off, eco mode):
// the three circles level and fully opaque.
func DotsStill(scale float64) Dots {
	d := DotsFrame(0, scale)
	for i := range d {
		d[i].Y, d[i].A = 0, 1
	}
	return d
}

// DotsRow says where the circles go in a scene and what frame they are in.
type DotsRow struct {
	On     bool
	CX, CY float64 // the centre of the row, logical px in the window
	Still  bool
	T      time.Duration // since the wait began
}

// DrawDots paints the circles in the ink colour of the bubble. It reuses a small
// stack buffer for the path (the Canvas allocates one colour per fill).
func DrawDots(c *Canvas, r DotsRow, scale float64) {
	if !r.On {
		return
	}
	d := DotsFrame(r.T, scale)
	if r.Still {
		d = DotsStill(scale)
	}
	var buf [8]seg
	cx, cy := float32(r.CX*scale), float32(r.CY*scale)
	for _, dot := range d {
		p := Path{segs: buf[:0]}
		p.Ellipse(cx+dot.X, cy+dot.Y, dot.R, dot.R)
		c.Fill(&p, withAlpha(ColBubbleInk, dot.A))
	}
}

// withAlpha is col at the opacity a (premultiplied, as the canvas wants it).
func withAlpha(col color.RGBA, a float32) color.RGBA {
	f := float32(col.A) / 255 * a
	return color.RGBA{R: uint8(float32(col.R) * a), G: uint8(float32(col.G) * a), B: uint8(float32(col.B) * a), A: uint8(255 * f)}
}

// ---- what is shown while waiting ----

// Compact reports whether the bubble is only the circles: the style is dots and a
// request is pending. It has its own small size (not bubble.size, Fase 15) and no grip.
func (p *Presenter) Compact() bool { return p.Style == StyleDots && p.Waiting() }

// Circles reports whether the circles are drawn (style dots or both, waiting).
func (p *Presenter) Circles() bool {
	return (p.Style == StyleDots || p.Style == StyleBoth) && p.Waiting()
}

// WaitLayout is the text to lay out and whether the bubble is the compact one. For the
// style text (and whenever nothing is pending) it is BubbleText, as before. For dots it is
// only the hint line ("" until it is very slow). For both it is the sentence of the phase
// without its dots, the hint when very slow, and an empty row for the circles.
func (p *Presenter) WaitLayout() (text string, compact bool) {
	if !p.Circles() {
		return p.BubbleText(), false
	}
	hint := ""
	if p.State == VerySlow {
		hint = CancelHint
	}
	if p.Style == StyleDots {
		return hint, true
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(p.phaseLine, ".…"))
	if hint != "" {
		b.WriteString("\n" + hint)
	}
	b.WriteString("\n")
	return b.String(), false
}

// TextDots is the number of dots the renderer puts at the end of the sentence: the
// animated text dots of the style text, none when the circles are used.
func (p *Presenter) TextDots(now time.Time) int {
	if p.Circles() {
		return 0
	}
	return p.Dots(now)
}

// WaitFrameSkipped says that a waiting frame need not be drawn: nothing moves (animations
// off, eco mode), the phase is the one drawn last, and the last frame is recent.
func (p *Presenter) WaitFrameSkipped(now, lastDraw time.Time, lastState State, still bool) bool {
	return p.Circles() && still && p.State == lastState && now.Sub(lastDraw) < stillFrameInterval
}

// ---- the compact bubble ----

// CompactSize is the compact bubble: just the circles, wider and taller when the hint
// line is shown. It does not depend on the size the owner chose.
func CompactSize(hint string, measure func(string) float64) (w, h float64) {
	w, h = CompactW, CompactH
	if hint != "" {
		w = max(w, measure(hint)+2*BubblePad)
		h = compactHintTop + LineHeight
	}
	return w, h
}

// CompactNeed is the window the compact bubble needs (as BubbleNeed).
func CompactNeed(hint string, measure func(string) float64) (w, h int) {
	bw, bh := CompactSize(hint, measure)
	return int(bw+0.999) + 8, int(CharH + TailH + 4 + bh + 0.999)
}

// ComputeSceneCompact is the scene of the compact bubble: placed like any bubble, with
// the circles in the middle of its top part and the hint (if any) under them. No grip.
func ComputeSceneCompact(l Layout, hint string, measure func(string) float64) Scene {
	s := Scene{Right: l.Right, Below: l.Below, Rows: 1, Char: l.Char}
	bw, bh := CompactSize(hint, measure)
	s.Bubble = placeBubble(l, s.Char, bw, bh)
	s.TailX = s.Char.X + s.Char.W/2
	s.Dots = DotsRow{On: true, CX: s.Bubble.X + bw/2, CY: s.Bubble.Y + CompactH/2}
	if hint != "" {
		s.Lines, s.All = []string{hint}, []string{hint}
		s.TextTop = compactHintTop - BubblePad
	}
	return s
}

// WithCirclesRow puts the circles on the last visible row of a sentence bubble (style both).
func (s Scene) WithCirclesRow() Scene {
	if s.Bubble.W == 0 {
		return s
	}
	row := max(len(s.Lines)-1, 0)
	s.Dots = DotsRow{On: true, CX: s.Bubble.X + s.Bubble.W/2, CY: s.Bubble.Y + BubblePad + float64(row)*LineHeight + LineHeight/2}
	return s
}
