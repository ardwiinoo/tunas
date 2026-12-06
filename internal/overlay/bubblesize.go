package overlay

import (
	"encoding/json"
	"math"
	"time"
)

// The size of the bubble and how the owner changes it (PRD Fase 15). Everything
// here is pure so that it can be tested without a window: the size and its
// limits, the drag, the hover, the double click and the saved form.

// Bubble size defaults and limits, in logical pixels.
const (
	DefaultBubbleW = 300
	DefaultLines   = 7
	MinBubbleW     = 200
	AbsMaxBubbleW  = 560
	AbsMaxLines    = 20
	MinLines       = 2 // two rows is the least that still reads as a bubble
	GripSize       = 14
	gripInset      = 5 // inside the bubble's rounded corner, where the pixels are opaque (and so take the mouse)
	dragThreshold  = 3.0
	// LayoutEvery is the shortest time between two layouts while dragging (at most about 30 per second).
	LayoutEvery = 33 * time.Millisecond
)

// BubbleSize is the size the owner chose: the width, and the height of the
// biggest bubble (it gives the number of rows; a bubble is never taller than
// its text needs).
type BubbleSize struct{ W, H int }

// DefaultBubble is the size without a choice: 300 wide and 7 rows.
var DefaultBubble = BubbleSize{W: DefaultBubbleW, H: LinesToH(DefaultLines)}

// LinesToH is the height of a bubble with n rows.
func LinesToH(n int) int { return n*LineHeight + 2*BubblePad }

// Rows is how many rows a bubble of this size shows before it scrolls.
func (s BubbleSize) Rows() int { return max((s.H-2*BubblePad)/LineHeight, 1) }

// IsDefault reports whether s is the default size.
func (s BubbleSize) IsDefault() bool { return s == DefaultBubble }

// Limits are the bounds of the bubble on a given screen and place.
type Limits struct {
	MinW, MaxW         int
	MinLines, MaxLines int
}

// LimitsFor gives the limits for a work area of workW x workH logical pixels
// and the room the bubble has: roomW across to the outer side of the character
// and roomUp above it (use Anchor.Room). Width: 200 to min(560, 80% of the
// work area, roomW). Rows: 2 to min(20, (80% of the work area height minus the
// character and the tail) / LineHeight, the rows that fit in roomUp).
func LimitsFor(workW, workH, roomW, roomUp int) Limits {
	l := Limits{MinW: MinBubbleW, MinLines: MinLines}
	l.MaxW = min(AbsMaxBubbleW, int(0.8*float64(workW)), roomW)
	l.MaxLines = min(AbsMaxLines, int((0.8*float64(workH)-CharH-TailH)/LineHeight), (roomUp-2*BubblePad)/LineHeight)
	l.MaxW = max(l.MaxW, l.MinW)
	l.MaxLines = max(l.MaxLines, l.MinLines)
	return l
}

// Clamp keeps a size inside the limits.
func (l Limits) Clamp(s BubbleSize) BubbleSize {
	w := min(max(s.W, l.MinW), l.MaxW)
	rows := min(max(s.Rows(), l.MinLines), l.MaxLines)
	return BubbleSize{W: w, H: LinesToH(rows)}
}

// sizeJSON is the saved form {"w":..,"h":..}.
type sizeJSON struct {
	W int `json:"w"`
	H int `json:"h"`
}

// ParseBubbleSize reads the saved size. A broken, zero, negative or absurd
// value gives ok=false (the caller uses the default); a size outside the
// limits is clamped by the caller with Limits.Clamp.
func ParseBubbleSize(s string) (BubbleSize, bool) {
	if s == "" || len(s) > 200 {
		return BubbleSize{}, false
	}
	var j sizeJSON
	if err := json.Unmarshal([]byte(s), &j); err != nil {
		return BubbleSize{}, false
	}
	if j.W <= 0 || j.H <= 0 || j.W > 100000 || j.H > 100000 {
		return BubbleSize{}, false
	}
	return BubbleSize{W: j.W, H: j.H}, true
}

// FormatBubbleSize is the saved form.
func FormatBubbleSize(s BubbleSize) string {
	b, _ := json.Marshal(sizeJSON{W: s.W, H: s.H})
	return string(b)
}

// Drag is the resizing of the bubble with the grip. The positions are in
// logical pixels on the SCREEN (not in the window: the window moves and grows
// while the bubble is dragged).
type Drag struct {
	Start      BubbleSize
	Cur        BubbleSize
	X0, Y0     float64 // the cursor when the button went down
	Right      bool    // the character is on the right: the grip is at the top left, the bubble grows to the left
	Below      bool    // the bubble is below the character: it grows downward
	Moved      bool    // the cursor went further than dragThreshold
	lastLayout time.Time
}

// NewDrag starts a drag from size at cursor (x, y).
func NewDrag(size BubbleSize, x, y float64, right bool) *Drag {
	return &Drag{Start: size, Cur: size, X0: x, Y0: y, Right: right}
}

// Move follows the cursor to (x, y). It returns the new size and whether it
// changed. Nothing happens until the cursor has gone more than 3 px, and the
// size is changed at most every LayoutEvery (about 30 times a second).
func (d *Drag) Move(x, y float64, lim Limits, now time.Time) (BubbleSize, bool) {
	dx, dy := x-d.X0, y-d.Y0
	if !d.Moved {
		if math.Hypot(dx, dy) <= dragThreshold {
			return d.Cur, false
		}
		d.Moved = true
	}
	if !d.lastLayout.IsZero() && now.Sub(d.lastLayout) < LayoutEvery {
		return d.Cur, false
	}
	w := float64(d.Start.W) + dx
	if d.Right {
		w = float64(d.Start.W) - dx // the grip is on the left: going left makes it wider
	}
	h := float64(d.Start.H) - dy // going up makes it taller
	if d.Below {
		h = float64(d.Start.H) + dy // a bubble below the character grows downward
	}
	next := lim.Clamp(BubbleSize{W: int(math.Round(w)), H: int(math.Round(h))})
	d.lastLayout = now
	if next == d.Cur {
		return d.Cur, false
	}
	d.Cur = next
	return next, true
}

// Flush applies the cursor position (x, y) at once, whatever the pace limit says
// (the last move before the button goes up must not be lost).
func (d *Drag) Flush(x, y float64, lim Limits, now time.Time) BubbleSize {
	d.lastLayout = time.Time{}
	d.Move(x, y, lim, now)
	return d.Cur
}

// Cancel gives back the size before the drag.
func (d *Drag) Cancel() BubbleSize {
	d.Cur = d.Start
	return d.Start
}

// IsDoubleClick reports whether a click at now follows one at prev closely
// enough (within window, the system's double click time).
func IsDoubleClick(prev, now time.Time, window time.Duration) bool {
	return !prev.IsZero() && now.After(prev) && now.Sub(prev) <= window
}

// Hover follows the mouse over the overlay: what it is over, and whether the
// system was asked to say when it leaves (TrackMouseEvent is one-shot). Fase 16
// uses it too (the timer of a joke stops while the cursor is on it).
type Hover struct {
	Hit      Hit
	tracking bool
}

// Move notes that the cursor is over hit. changed says whether the hit differs
// from before; track says that TrackMouseEvent(TME_LEAVE) must be called now.
func (h *Hover) Move(hit Hit) (changed, track bool) {
	changed = hit != h.Hit
	h.Hit = hit
	track = !h.tracking
	h.tracking = true
	return changed, track
}

// Leave notes WM_MOUSELEAVE; it reports whether anything was hovered.
func (h *Hover) Leave() bool {
	changed := h.Hit != HitNone
	h.Hit, h.tracking = HitNone, false
	return changed
}

// OnBubble reports whether the cursor is on the bubble or its grip.
func (h *Hover) OnBubble() bool { return h.Hit == HitBubble || h.Hit == HitGrip }

// DrawGrip draws the resize grip: three short diagonal strokes in the corner,
// faint (40%) and in full while the cursor is on it or it is dragged. right says the
// character is on the right (the grip is at the left side of the bubble); below says the
// bubble is below the character (the grip is at the bottom corner).
func DrawGrip(c *Canvas, g Rect, right, below, hot bool, s float64) {
	col := hexColor(0x3B6D11, 102)
	if hot {
		col = ColLine
	}
	x0, y0, w := float32(g.X*s), float32(g.Y*s), float32(g.W*s)
	fy := func(y float32) float32 { // a corner at the bottom: the same strokes upside down
		if below {
			return y0 + w - (y - y0)
		}
		return y
	}
	var p Path
	for i := 1; i <= 3; i++ {
		k := w * float32(i) / 4
		if right { // a corner at the left
			p.MoveTo(x0+k, fy(y0+w*0.15))
			p.LineTo(x0+w*0.15, fy(y0+k))
		} else { // a corner at the right
			p.MoveTo(x0+w-k, fy(y0+w*0.15))
			p.LineTo(x0+w*0.85, fy(y0+k))
		}
	}
	c.Stroke(&p, float32(1.5*s), col)
}
