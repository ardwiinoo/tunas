package overlay

import (
	"math"
	"strings"
	"time"
)

// Where the window sticks and in which direction it grows (PRD Fase 15). This
// file is the ONE place for that logic. The rule is: the CHARACTER stays where
// it is on the screen; the window around it grows upward and to the outer side
// (to the left of a character on the right, to the right of one on the left),
// so the bubble has room. Fase 19 lets the owner move the character: it will
// only change how an Anchor finds the character's place (a point instead of a
// corner); everything else - the window, the room, the growth - follows from it.

// Anchor says where the character sits on the screen.
type Anchor struct {
	Corner           string // bottom-right | bottom-left | top-right | top-left
	MarginX, MarginY int    // distance from the edge of the work area, logical px

	// Free: the owner put the character somewhere (Fase 19). Box is its place on the work
	// area (logical px) and right is the side of the screen it is on; Corner is then only
	// the default it goes back to.
	Free  bool
	Box   Rect
	right bool
}

// FreeAnchor is the anchor of a character put at box (on the work area of workW x
// workH): the side of the screen with more room decides on which side the bubble
// reaches out.
func FreeAnchor(box Rect, workW, workH, marginX, marginY int) Anchor {
	box = ClampBox(box, workW, workH)
	return Anchor{Corner: "bottom-right", MarginX: marginX, MarginY: marginY, Free: true, Box: box, right: box.X+box.W/2 > float64(workW)/2}
}

// Right reports whether the character is on the right side of the screen (the
// bubble then grows to the left, and the grip is at its top left).
func (a Anchor) Right() bool {
	if a.Free {
		return a.right
	}
	return strings.HasSuffix(a.Corner, "right")
}

// base is the top-left of the basic window (WindowW x WindowH) on a work area
// of workW x workH logical px.
func (a Anchor) base(workW, workH int) (int, int) {
	return WindowPosition(a.Corner, workW, workH, a.MarginX, a.MarginY)
}

// CharRect is the character's box on the work area.
func (a Anchor) CharRect(workW, workH int) Rect {
	if a.Free {
		return ClampBox(a.Box, workW, workH)
	}
	bx, by := a.base(workW, workH)
	cx := float64(bx + WindowW - CharW - 8)
	if !a.Right() {
		cx = float64(bx + 8)
	}
	return Rect{X: cx, Y: float64(by + WindowH - CharH), W: CharW, H: CharH}
}

// Room is how far the bubble can reach: roomW across to the outer side of the
// character (from its outer edge to the edge of the work area) and roomUp above
// it (from the foot of the tail to the top of the work area).
func (a Anchor) Room(workW, workH int) (roomW, roomUp int) {
	c := a.CharRect(workW, workH)
	if a.Right() {
		roomW = int(c.X + c.W)
	} else {
		roomW = workW - int(c.X)
	}
	roomUp = int(c.Y) - TailH - 4
	return max(roomW, 0), max(roomUp, 0)
}

// MaxWindow is the biggest window the anchor allows: it must stay inside the work area.
func (a Anchor) MaxWindow(workW, workH int) (w, h int) {
	if a.Free {
		return max(workW, WindowW), max(workH, WindowH)
	}
	bx, by := a.base(workW, workH)
	if a.Right() {
		w = bx + WindowW
	} else {
		w = workW - bx
	}
	return max(w, WindowW), max(by+WindowH, WindowH)
}

// RoomFor is Room for a bubble above the character (below=false) or below it: the
// room across to the outer side, and the room in the direction of the bubble.
func (a Anchor) RoomFor(workW, workH int, below bool) (roomW, roomVert int) {
	roomW, roomVert = a.Room(workW, workH)
	if below {
		c := a.CharRect(workW, workH)
		roomVert = max(workH-int(c.Y+c.H)-TailH-4, 0)
	}
	return roomW, roomVert
}

// Below says whether a bubble that needs needH (its height plus the tail and the gap,
// without the character) goes BELOW the character: only for a character that was put
// somewhere, and only when there is not enough room above it. A corner keeps the bubble above.
func (a Anchor) Below(workW, workH, needH int) bool {
	if !a.Free {
		return false
	}
	c := a.CharRect(workW, workH)
	up := int(c.Y) - TailH - 4
	if up >= needH {
		return false
	}
	down := workH - int(c.Y+c.H) - TailH - 4
	return down >= needH || down > up
}

// Place is the window of winW x winH that holds the character at its place (and the
// bubble above it or below it): the top left of the window on the work area, and the box
// of the character in the window. For a corner this is WindowOrigin and the corner of
// the window. For a character that was put somewhere the window is moved as far as it
// takes to lie inside the work area, and the character is drawn where that leaves it.
func (a Anchor) Place(workW, workH, winW, winH int, below bool) (x, y int, char Rect) {
	if !a.Free {
		x, y = a.WindowOrigin(workW, workH, winW, winH)
		return x, y, a.CharInWindow(winW, winH)
	}
	c := a.CharRect(workW, workH)
	offX := 8.0
	if a.right {
		offX = float64(winW - CharW - 8)
	}
	offY := float64(winH - CharH)
	if below {
		offY = 0
	}
	x = int(math.Round(c.X - offX))
	y = int(math.Round(c.Y - offY))
	x = max(min(x, workW-winW), 0)
	y = max(min(y, workH-winH), 0)
	return x, y, Rect{X: c.X - float64(x), Y: c.Y - float64(y), W: c.W, H: c.H}
}

// WindowOrigin is the top-left of a window of winW x winH that holds the
// character at its place: the bottom edge is the basic window's bottom edge,
// and the outer side (right for a character on the right) is its outer side.
func (a Anchor) WindowOrigin(workW, workH, winW, winH int) (int, int) {
	bx, by := a.base(workW, workH)
	x := bx
	if a.Right() {
		x = bx + WindowW - winW
	}
	return x, by + WindowH - winH
}

// CharInWindow is the character's box inside a window of winW x winH.
func (a Anchor) CharInWindow(winW, winH int) Rect {
	return charInWindow(a.Right(), winW, winH)
}

func charInWindow(right bool, winW, winH int) Rect {
	cx := 8.0
	if right {
		cx = float64(winW - CharW - 8)
	}
	return Rect{X: cx, Y: float64(winH - CharH), W: CharW, H: CharH}
}

// RoundUp rounds a window size up to a multiple of 20 px, so that small changes
// do not allocate a new canvas.
func RoundUp(n int) int { return (n + 19) / 20 * 20 }

// WinShrinkAfter is how long a window stays big after the bubble has closed
// (so that it does not flip back and forth between two bubbles).
const WinShrinkAfter = 3 * time.Second

// WinPlan decides the window size from what is needed now. The zero value is
// the basic size.
type WinPlan struct {
	W, H     int
	closedAt time.Time
}

// Plan returns the window size for a bubble (or card) that needs needW x needH
// (up: one is on the screen), within maxW x maxH. It grows at once, rounded up
// to 20 px, and goes back to WindowW x WindowH only WinShrinkAfter after the
// bubble closed.
func (p *WinPlan) Plan(now time.Time, needW, needH int, up bool, maxW, maxH int) (int, int) {
	if p.W == 0 {
		p.W, p.H = WindowW, WindowH
	}
	if up {
		p.closedAt = time.Time{}
		w, h := min(RoundUp(max(needW, WindowW)), max(maxW, WindowW)), min(RoundUp(max(needH, WindowH)), max(maxH, WindowH))
		p.W, p.H = max(p.W, w), max(p.H, h)
		return p.W, p.H
	}
	if (p.W != WindowW || p.H != WindowH) && p.closedAt.IsZero() {
		p.closedAt = now
	}
	if !p.closedAt.IsZero() && now.Sub(p.closedAt) >= WinShrinkAfter {
		p.Reset()
	}
	return p.W, p.H
}

// Reset goes back to the basic size at once (the calendar card needs it).
func (p *WinPlan) Reset() {
	p.W, p.H = WindowW, WindowH
	p.closedAt = time.Time{}
}
