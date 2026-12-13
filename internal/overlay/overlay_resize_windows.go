//go:build windows

package overlay

import (
	"time"
	"unsafe"
)

// The Windows side of resizing the bubble (PRD Fase 15). The logic that can be
// tested without a window is in bubblesize.go and anchor.go; this file only
// connects it to mouse messages. Notes from the Microsoft documentation:
//   - SetCapture sends the mouse input to the window while the button is down;
//     ReleaseCapture ends it, and the window gets WM_CAPTURECHANGED even when it
//     calls ReleaseCapture itself (so endDrag clears o.drag before releasing).
//   - GetCursorPos gives screen coordinates in the logical space of the thread's
//     DPI awareness (the process is per-monitor aware v2, so device pixels):
//     the drag is measured on the screen, because the window moves and grows
//     while it is dragged and client coordinates would shift under the cursor.
//   - TrackMouseEvent(TME_LEAVE) is one-shot: WM_MOUSELEAVE cancels it, so it is
//     asked again at the next move (Hover.Move says when).
//   - Hit testing of a layered window lets a click through where the alpha is
//     zero: the grip is drawn on the bubble, whose pixels are opaque.

type trackMouseEventT struct {
	Size      uint32
	Flags     uint32
	Track     uintptr
	HoverTime uint32
}

// cursorLogical is the cursor on the screen in logical px.
func (o *Overlay) cursorLogical() (x, y float64) {
	var pt point32
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))) //nolint:errcheck
	return float64(pt.X) / o.scale, float64(pt.Y) / o.scale
}

// gripUnderCursor says whether the cursor is on the grip (or a drag is on), reading
// the cursor now: WM_SETCURSOR may come before the WM_MOUSEMOVE of the same move.
func (o *Overlay) gripUnderCursor() bool {
	if o.drag != nil {
		return true
	}
	if o.cal != nil || o.mc != nil || o.jokeImg.Active() || o.scale <= 0 {
		return false
	}
	var pt point32
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))           //nolint:errcheck
	pScreenToClient.Call(o.hwnd, uintptr(unsafe.Pointer(&pt))) //nolint:errcheck
	return o.scene.HitTest(float64(pt.X)/o.scale, float64(pt.Y)/o.scale) == HitGrip
}

// mouseMove follows the mouse: the drag, or what it hovers over.
func (o *Overlay) mouseMove(lp uintptr, now time.Time) {
	if o.mdrag != nil { // the character is being carried
		o.moveDrag(now)
		return
	}
	if o.drag != nil {
		x, y := o.cursorLogical()
		if _, changed := o.drag.Move(x, y, o.limits(), now); changed {
			o.sceneText = "\x00"
			o.sync(now)
		}
		return
	}
	hit := HitNone
	switch {
	case o.cal != nil, o.mc != nil:
	case o.jokeImg.Active(): // the cursor is over the picture or not (it counts like the bubble)
		x, y := float64(int16(lp&0xFFFF))/o.scale, float64(int16(lp>>16))/o.scale
		if o.jokeImg.Card().PlaceIn(float64(o.winW), float64(o.winH)).Contains(x, y) {
			hit = HitBubble
		}
	default:
		hit = o.clickHit(lp)
	}
	changed, track := o.hover.Move(hit)
	if track {
		tme := trackMouseEventT{Flags: tmeLeave, Track: o.hwnd}
		tme.Size = uint32(unsafe.Sizeof(tme))
		pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme))) //nolint:errcheck
	}
	if changed {
		o.sync(now)
	}
}

// beginDrag takes the mouse and starts a drag that becomes a resize once the cursor
// has gone more than 3 px.
func (o *Overlay) beginDrag(now time.Time) {
	if !o.gate.Begin(DragResize) { // another drag is on
		return
	}
	x, y := o.cursorLogical()
	o.drag = NewDrag(o.bsize, x, y, o.anchor.Right())
	o.drag.Below = o.below
	o.p.SetDragging(true, now)
	pSetCapture.Call(o.hwnd) //nolint:errcheck
}

// endDrag ends the drag where it is: a resize is kept and saved; a click without
// a drag does nothing, except that a second click on the grip within the
// double-click time goes back to the default size. buttonUp is false when the
// capture was taken away.
func (o *Overlay) endDrag(now time.Time, buttonUp bool) {
	d := o.drag
	if d == nil {
		return
	}
	if d.Moved {
		x, y := o.cursorLogical()
		d.Flush(x, y, o.limits(), now)
	}
	o.drag = nil           // before ReleaseCapture: it sends WM_CAPTURECHANGED to this window
	pReleaseCapture.Call() //nolint:errcheck
	o.p.SetDragging(false, now)
	switch {
	case d.Moved:
		o.bsize = d.Cur
		o.persistSize()
		o.lastGripClick = time.Time{}
	case buttonUp:
		ms, _, _ := pGetDoubleClickTime.Call()
		if IsDoubleClick(o.lastGripClick, now, time.Duration(ms)*time.Millisecond) {
			o.resetSize(now)
			o.lastGripClick = time.Time{}
		} else {
			o.lastGripClick = now
		}
	}
	o.sceneText = "\x00"
	o.sync(now)
}

// cancelDrag ends the drag and gives back the size from before it (Esc, or another monitor).
func (o *Overlay) cancelDrag(now time.Time) {
	d := o.drag
	if d == nil {
		return
	}
	o.drag = nil
	o.gate.End(DragResize)
	pReleaseCapture.Call() //nolint:errcheck
	o.p.SetDragging(false, now)
	o.bsize = d.Cancel()
	o.sceneText = "\x00"
	o.sync(now)
}

// tickDrag cancels the drag when Esc is pressed. The state of the Esc key is read
// (GetAsyncKeyState) only while a drag is on: the window has no focus, so it
// does not receive the key itself.
func (o *Overlay) tickDrag(now time.Time) {
	if o.drag == nil {
		return
	}
	if esc, _, _ := pGetAsyncKeyState.Call(vkEscape); esc&0x8000 != 0 {
		o.cancelDrag(now)
	}
}

// resetSize goes back to the default size and saves that.
func (o *Overlay) resetSize(now time.Time) {
	o.bsize = DefaultBubble
	o.persistSize()
	o.sceneText = "\x00"
	o.sync(now)
}

func (o *Overlay) persistSize() {
	if o.SaveBubbleSize != nil {
		o.SaveBubbleSize(FormatBubbleSize(o.bsize))
	}
}

// settleWindow lets a window that is big and hidden fall back to the basic size.
func (o *Overlay) settleWindow(now time.Time) {
	if o.shown || o.workW == 0 || (o.plan.W == WindowW && o.plan.H == WindowH && o.winW == WindowW) {
		return
	}
	maxW, maxH := o.anchor.MaxWindow(o.workW, o.workH)
	if w, h := o.plan.Plan(now, 0, 0, false, maxW, maxH); w != o.winW || h != o.winH {
		o.applyWindow(w, h)
	}
}
