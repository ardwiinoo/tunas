package overlay

import (
	"encoding/json"
	"math"
	"strings"
	"time"
)

// Moving the character (PRD Fase 19). Without a saved position everything is as it
// always was (the corner of overlay.corner). With one, the character is where the
// owner put it. All of this is pure: the position, the geometry, the magnet, the
// drag and the keyboard mode, so that it can be tested without a window.

// CharPos is where the owner put the character: the middle of its box as a
// FRACTION of the work area of a monitor (so it survives a change of resolution or
// DPI), and the name of the monitor (the device name, not its index).
type CharPos struct {
	Monitor string  `json:"m"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
}

type posJSON struct {
	M *string  `json:"m"`
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}

// ParseCharPos reads the saved position. Broken JSON, a missing field, a number that
// is not finite or lies far outside the screen, or an over long monitor name gives
// ok=false (the character goes to the default corner). A position slightly outside is
// kept: Box clamps it into the work area.
func ParseCharPos(s string) (CharPos, bool) {
	if s == "" || len(s) > 400 {
		return CharPos{}, false
	}
	var j posJSON
	if err := json.Unmarshal([]byte(s), &j); err != nil || j.M == nil || j.X == nil || j.Y == nil {
		return CharPos{}, false
	}
	p := CharPos{Monitor: *j.M, X: *j.X, Y: *j.Y}
	for _, v := range []float64{p.X, p.Y} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -1 || v > 2 {
			return CharPos{}, false
		}
	}
	if len(p.Monitor) > 128 || strings.ContainsRune(p.Monitor, 0) {
		return CharPos{}, false
	}
	return p, true
}

// FormatCharPos is the saved form.
func FormatCharPos(p CharPos) string {
	b, _ := json.Marshal(p)
	return string(b)
}

// ClampBox keeps a character box inside the work area (a work area smaller than the box
// puts the box at its top left).
func ClampBox(r Rect, workW, workH int) Rect {
	r.X = math.Max(0, math.Min(r.X, float64(workW)-r.W))
	r.Y = math.Max(0, math.Min(r.Y, float64(workH)-r.H))
	return r
}

// Box is the character box of a position on a work area of workW x workH logical px,
// inside the work area.
func (p CharPos) Box(workW, workH int) Rect {
	return ClampBox(Rect{X: p.X*float64(workW) - CharW/2, Y: p.Y*float64(workH) - CharH/2, W: CharW, H: CharH}, workW, workH)
}

// PosOf is the position of a box (the fractions of the middle of the box).
func PosOf(box Rect, workW, workH int, monitor string) CharPos {
	if workW <= 0 || workH <= 0 {
		return CharPos{Monitor: monitor, X: 0.5, Y: 0.5}
	}
	return CharPos{Monitor: monitor, X: (box.X + box.W/2) / float64(workW), Y: (box.Y + box.H/2) / float64(workH)}
}

// Corner presets of the tray menu.
const (
	PosBottomRight  = "bottom-right"
	PosBottomLeft   = "bottom-left"
	PosTopRight     = "top-right"
	PosTopLeft      = "top-left"
	PosBottomCenter = "bottom-center"
)

// CornerBox is the box the character has in a corner (or at the bottom in the
// middle) with the margins of the configuration: the same place as without a saved
// position.
func CornerBox(corner string, workW, workH, marginX, marginY int) Rect {
	if corner == PosBottomCenter {
		b := Anchor{Corner: PosBottomRight, MarginX: marginX, MarginY: marginY}.CharRect(workW, workH)
		b.X = math.Round((float64(workW) - b.W) / 2)
		return b
	}
	return Anchor{Corner: corner, MarginX: marginX, MarginY: marginY}.CharRect(workW, workH)
}

// MagnetDist is how close (logical px) a box must come to an edge to stick to it.
const MagnetDist = 24

// Magnet pulls a box to the edges of the work area when it is within MagnetDist of
// them. There are two lines on each side: the border of the work area itself, and the
// place the default corner uses (insetX and insetY inside the border), so the four
// default corners are also places it sticks to. The nearest line within the distance
// wins (the default place when two are as near).
func Magnet(r Rect, workW, workH int, insetX, insetY float64) Rect {
	r.X = snap(r.X, []float64{insetX, 0, float64(workW) - r.W - insetX, float64(workW) - r.W})
	r.Y = snap(r.Y, []float64{insetY, 0, float64(workH) - r.H - insetY, float64(workH) - r.H})
	return ClampBox(r, workW, workH)
}

// snap moves v to the nearest of lines when it is within MagnetDist of it.
func snap(v float64, lines []float64) float64 {
	best, dist := v, float64(MagnetDist)+1
	for _, l := range lines {
		if d := math.Abs(v - l); d <= MagnetDist && d < dist {
			best, dist = l, d
		}
	}
	return best
}

// ---- the drag with the mouse ----

// Drag modes: only one is on at a time (the grip of the bubble, Fase 15, or the character).
type DragMode int

// Modes.
const (
	DragNone   DragMode = iota
	DragResize          // the grip of the bubble
	DragMove            // the character
)

// Gate lets one kind of drag run at a time.
type Gate struct{ mode DragMode }

// Mode is the drag that is on.
func (g *Gate) Mode() DragMode { return g.mode }

// Begin starts a drag; it fails when another one is on.
func (g *Gate) Begin(m DragMode) bool {
	if g.mode != DragNone || m == DragNone {
		return false
	}
	g.mode = m
	return true
}

// End ends the drag of mode m (a drag that is not on is left alone).
func (g *Gate) End(m DragMode) {
	if g.mode == m {
		g.mode = DragNone
	}
}

const (
	// MoveThreshold is how far (logical px) the cursor goes before a press on the
	// character becomes a drag: less is a click.
	MoveThreshold = 5.0
	// MoveEvery is the shortest time between two updates of the position while
	// dragging (at most 60 a second).
	MoveEvery = 17 * time.Millisecond
)

// CharDrag is the dragging of the character. The positions are logical px on the
// SCREEN (the window moves with the character).
type CharDrag struct {
	Start      Rect // the box when the button went down
	Cur        Rect
	grabX      float64 // the cursor's distance from the box's top left at the start
	grabY      float64
	X0, Y0     float64
	Moved      bool
	lastUpdate time.Time
}

// NewCharDrag starts a drag with the button down at the screen point (x, y), where
// box is the character box on the same screen coordinates.
func NewCharDrag(box Rect, x, y float64) *CharDrag {
	return &CharDrag{Start: box, Cur: box, grabX: x - box.X, grabY: y - box.Y, X0: x, Y0: y}
}

// Move follows the cursor. It returns the new box and whether it changed. Nothing
// moves until the cursor has gone more than 5 px (less is a click), and the box is
// updated at most every 17 ms. origin is the top left of the work area on the screen;
// the box is kept inside it and pulled to the edges by the magnet.
func (d *CharDrag) Move(x, y float64, workW, workH int, originX, originY, insetX, insetY float64, now time.Time) (Rect, bool) {
	if !d.Moved {
		if math.Hypot(x-d.X0, y-d.Y0) <= MoveThreshold {
			return d.Cur, false
		}
		d.Moved = true
	}
	if !d.lastUpdate.IsZero() && now.Sub(d.lastUpdate) < MoveEvery {
		return d.Cur, false
	}
	d.lastUpdate = now
	box := Rect{X: x - d.grabX - originX, Y: y - d.grabY - originY, W: d.Start.W, H: d.Start.H}
	box = Magnet(ClampBox(box, workW, workH), workW, workH, insetX, insetY)
	if box == d.Cur {
		return d.Cur, false
	}
	d.Cur = box
	return box, true
}

// Flush applies the last cursor position whatever the pace says.
func (d *CharDrag) Flush(x, y float64, workW, workH int, originX, originY, insetX, insetY float64, now time.Time) Rect {
	d.lastUpdate = time.Time{}
	d.Move(x, y, workW, workH, originX, originY, insetX, insetY, now)
	return d.Cur
}

// Cancel gives back the box from before the drag.
func (d *CharDrag) Cancel() Rect {
	d.Cur = d.Start
	return d.Start
}

// ---- moving with the keyboard ----

// Steps of the arrow keys, in logical px.
const (
	StepNormal = 20
	StepShift  = 100
	StepCtrl   = 4
	// KeyMoveIdle is how long the keyboard mode waits for a key.
	KeyMoveIdle = 30 * time.Second
)

// MoveKey is a key of the keyboard mode.
type MoveKey int

// Keys.
const (
	MvNone MoveKey = iota
	MvLeft
	MvRight
	MvUp
	MvDown
	MvEnter
	MvEsc
	MvHome
)

// KeyAction is what the keyboard mode asks the window to do.
type KeyAction int

// Actions.
const (
	KaNothing KeyAction = iota
	KaMoved             // the box changed: show it
	KaSave              // Enter: keep the position
	KaCancel            // Esc or the time ran out: back to where it was
	KaReset             // Home: the default position
)

// KeyMove is the keyboard mode.
type KeyMove struct {
	Start Rect
	Cur   Rect
	last  time.Time
}

// NewKeyMove starts the mode with the box where it is.
func NewKeyMove(box Rect, now time.Time) *KeyMove {
	return &KeyMove{Start: box, Cur: box, last: now}
}

// Step is how far an arrow moves with these modifiers: Shift 100, Ctrl 4, else 20
// (with both, Shift: the bigger step).
func Step(shift, ctrl bool) float64 {
	switch {
	case shift:
		return StepShift
	case ctrl:
		return StepCtrl
	}
	return StepNormal
}

// Key handles a key. The box is kept inside the work area.
func (k *KeyMove) Key(key MoveKey, shift, ctrl bool, workW, workH int, now time.Time) KeyAction {
	k.last = now
	st := Step(shift, ctrl)
	b := k.Cur
	switch key {
	case MvLeft:
		b.X -= st
	case MvRight:
		b.X += st
	case MvUp:
		b.Y -= st
	case MvDown:
		b.Y += st
	case MvEnter:
		return KaSave
	case MvEsc:
		return KaCancel
	case MvHome:
		return KaReset
	default:
		return KaNothing
	}
	b = ClampBox(b, workW, workH)
	if b == k.Cur {
		return KaNothing
	}
	k.Cur = b
	return KaMoved
}

// Expired reports whether 30 seconds went by without a key (the mode then ends like Esc).
func (k *KeyMove) Expired(now time.Time) bool { return now.Sub(k.last) >= KeyMoveIdle }

// KeyHint is the little text shown while the keyboard mode is on.
const KeyHint = "Panah geser · Enter simpan · Esc batal · Home bawaan"

// FindMonitor is the index of the monitor with the device name want, or -1 when it is
// not there any more (a laptop taken off its dock): the character then goes back to
// the default corner (the saved position stays and applies again when the monitor returns).
func FindMonitor(names []string, want string) int {
	for i, n := range names {
		if n == want {
			return i
		}
	}
	return -1
}
