//go:build windows

package overlay

import (
	"time"

	"golang.org/x/sys/windows"
)

// The Windows side of moving the character (PRD Fase 19). The logic that needs no
// window (the position, the geometry, the magnet, the drag, the keys) is in
// charpos.go and anchor.go. Notes:
//   - The press on the character does not react at once: it is a click or a drag, and
//     which one is known when the button goes up (or the cursor has gone 5 px). The
//     reaction (watering, a hop, a line, a joke) therefore comes on the release.
//   - The drag takes the mouse with SetCapture like the grip of the bubble (Fase 15) and
//     measures on the screen (GetCursorPos). The two drags exclude each other (Gate), and
//     the grip has priority because HitTest looks at it first.
//   - The keyboard mode needs the focus: the window is activated like for the worklog
//     bubble. There is no new global hotkey.

// monitorName is the device name of a monitor ("\\.\DISPLAY1").
func monitorName(h uintptr) string {
	mi := monitorInfoOf(h)
	return windows.UTF16ToString(mi.Device[:])
}

// loadPos reads the saved position once.
func (o *Overlay) loadPos() {
	if o.posLoaded {
		return
	}
	o.posLoaded = true
	if o.LoadCharPos == nil {
		return
	}
	if p, ok := ParseCharPos(o.LoadCharPos()); ok {
		o.charPos = &p
	}
}

// setAnchor makes the anchor: the position of the owner when its monitor is there,
// else the corner of overlay.corner (as it always was).
func (o *Overlay) setAnchor() {
	mx, my := o.cfg.MarginX, o.cfg.MarginY
	if o.usePos && o.charPos != nil {
		o.anchor = FreeAnchor(o.charPos.Box(o.workW, o.workH), o.workW, o.workH, mx, my)
		return
	}
	o.anchor = Anchor{Corner: o.cfg.Corner, MarginX: mx, MarginY: my}
}

// persistPos keeps the position (or clears it) in the agent's buffer.
func (o *Overlay) persistPos() {
	if o.SaveCharPos == nil {
		return
	}
	if o.charPos == nil {
		o.SaveCharPos("")
		return
	}
	o.SaveCharPos(FormatCharPos(*o.charPos))
}

func copyPos(p *CharPos) *CharPos {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}

// setCharBox puts the character at box (on the work area) and moves the window with it.
func (o *Overlay) setCharBox(box Rect, now time.Time) {
	p := PosOf(ClampBox(box, o.workW, o.workH), o.workW, o.workH, o.monName)
	o.charPos, o.usePos = &p, true
	o.setAnchor()
	o.applyWindow(o.winW, o.winH)
	o.sync(now)
}

// restorePos goes back to a position (nil: the default corner) and places the window again.
func (o *Overlay) restorePos(p *CharPos, now time.Time) {
	o.charPos = copyPos(p)
	o.place()
	o.sceneText = "\x00"
	o.sync(now)
}

// canDragChar says whether a press on the character may become a drag: not while a
// card is up or the text box is open (a choice bubble moves along with the character).
func (o *Overlay) canDragChar() bool {
	return o.cal == nil && o.mc == nil && !o.jokeImg.Active() && !o.p.Typing() && o.keyMove == nil && o.gate.Mode() == DragNone
}

// insets are the places the magnet pulls to: where the default corner puts the box.
func (o *Overlay) insets() (float64, float64) {
	return float64(o.cfg.MarginX + 8), float64(o.cfg.MarginY)
}

// beginMove takes the mouse for a press on the character. taken says that the press
// also answered a choice bubble (it is no click on release then).
func (o *Overlay) beginMove(now time.Time, taken bool) {
	x, y := o.cursorLogical()
	ox, oy := float64(o.workL)/o.scale, float64(o.workT)/o.scale
	b := o.anchor.CharRect(o.workW, o.workH)
	o.mdrag = NewCharDrag(Rect{X: b.X + ox, Y: b.Y + oy, W: b.W, H: b.H}, x, y)
	o.posBefore = copyPos(o.charPos)
	o.pressTaken = taken
	pSetCapture.Call(o.hwnd) //nolint:errcheck
}

// moveDrag follows the cursor with the character.
func (o *Overlay) moveDrag(now time.Time) {
	d := o.mdrag
	x, y := o.cursorLogical()
	ox, oy := float64(o.workL)/o.scale, float64(o.workT)/o.scale
	ix, iy := o.insets()
	box, changed := d.Move(x, y, o.workW, o.workH, ox, oy, ix, iy, now)
	if d.Moved && !o.p.Lifted() {
		o.p.Lift(now)              // carried: the feet dangle
		o.p.SetDragging(true, now) // and the bubble that is open does not expire (as with the grip)
		changed = true
	}
	if changed {
		o.setCharBox(box, now)
	}
}

// endMove ends the press: a drag keeps its place (and is saved), a click without a
// drag does what a click does. buttonUp is false when the capture was taken away.
func (o *Overlay) endMove(now time.Time, buttonUp bool) {
	d := o.mdrag
	if d == nil {
		return
	}
	if d.Moved {
		x, y := o.cursorLogical()
		ox, oy := float64(o.workL)/o.scale, float64(o.workT)/o.scale
		ix, iy := o.insets()
		o.setCharBox(d.Flush(x, y, o.workW, o.workH, ox, oy, ix, iy, now), now)
	}
	o.mdrag = nil // before ReleaseCapture: it sends WM_CAPTURECHANGED to this window
	o.gate.End(DragMove)
	pReleaseCapture.Call() //nolint:errcheck
	if d.Moved {
		o.p.SetDragging(false, now) // the timers of the bubble start again with their full length
	}
	switch {
	case d.Moved:
		o.p.Drop(now) // put down: a small bounce
		o.persistPos()
	case buttonUp && !o.pressTaken:
		if o.p.CanReact() {
			o.charClick(now)
		} else {
			o.p.Dismiss(now)
		}
	}
	o.sync(now)
}

// charClick is what a click on the character does: water it while the game is on, else a reaction.
func (o *Overlay) charClick(now time.Time) {
	if o.petOn.Load() && o.WaterFn != nil {
		o.WaterFn()
		return
	}
	o.reactToClick(now)
}

// cancelMove ends the drag and puts the character back (Esc, another monitor or DPI).
func (o *Overlay) cancelMove(now time.Time) {
	if o.mdrag == nil {
		return
	}
	o.mdrag = nil
	o.gate.End(DragMove)
	pReleaseCapture.Call() //nolint:errcheck
	o.p.SetDragging(false, now)
	o.p.Drop(now)
	o.restorePos(o.posBefore, now)
}

// tickMove cancels the drag on Esc (the window has no focus, so the state of the key is
// read, only while a drag is on) and ends the keyboard mode after 30 s without a key.
func (o *Overlay) tickMove(now time.Time) {
	o.tickLcal(now)
	if o.mdrag != nil {
		if esc, _, _ := pGetAsyncKeyState.Call(vkEscape); esc&0x8000 != 0 {
			o.cancelMove(now)
		}
	}
	if o.keyMove != nil && o.keyMove.Expired(now) {
		o.endKeyMove(now, KaCancel)
	}
}

// ---- the keyboard mode ----

// beginKeyMove starts moving with the arrow keys (from the tray menu or the quick menu).
func (o *Overlay) beginKeyMove(now time.Time) {
	if o.CharacterOff || !o.gate.Begin(DragMove) {
		return
	}
	o.keyMove = NewKeyMove(o.anchor.CharRect(o.workW, o.workH), now)
	o.posBefore = copyPos(o.charPos)
	o.p.Say(KeyHint, KeyMoveIdle, now)
	pSetForegroundWindow.Call(o.hwnd) //nolint:errcheck
	o.sync(now)
}

func (o *Overlay) keyDown(vk uintptr) MoveKey {
	switch vk {
	case vkLeft:
		return MvLeft
	case vkRight:
		return MvRight
	case vkUp:
		return MvUp
	case vkDown:
		return MvDown
	case vkReturn:
		return MvEnter
	case vkEscape:
		return MvEsc
	case vkHome:
		return MvHome
	}
	return MvNone
}

func (o *Overlay) moveKeyDown(vk uintptr, now time.Time) {
	shift, _, _ := pGetKeyState.Call(vkShift)
	ctrl, _, _ := pGetKeyState.Call(vkControl)
	switch act := o.keyMove.Key(o.keyDown(vk), shift&0x8000 != 0, ctrl&0x8000 != 0, o.workW, o.workH, now); act {
	case KaMoved:
		o.setCharBox(o.keyMove.Cur, now)
	case KaSave, KaCancel, KaReset:
		o.endKeyMove(now, act)
	}
}

// endKeyMove ends the keyboard mode: Enter keeps the place, Esc (and the time running
// out) puts the character back, Home goes to the default.
func (o *Overlay) endKeyMove(now time.Time, act KeyAction) {
	if o.keyMove == nil {
		return
	}
	o.keyMove = nil
	o.gate.End(DragMove)
	o.p.Dismiss(now) // the hint
	switch act {
	case KaSave:
		o.persistPos()
		o.sync(now)
	case KaReset:
		o.charPos = nil
		o.persistPos()
		o.restorePos(nil, now)
	default:
		o.restorePos(o.posBefore, now)
	}
}

// ---- the tray menu ----

func (o *Overlay) setCorner(corner string, now time.Time) {
	box := CornerBox(corner, o.workW, o.workH, o.cfg.MarginX, o.cfg.MarginY)
	p := PosOf(box, o.workW, o.workH, o.monName)
	o.charPos = &p
	o.persistPos()
	o.restorePos(o.charPos, now)
}

// nextMonitor moves the character to the next monitor, at the same place of its work area.
func (o *Overlay) nextMonitor(now time.Time) {
	ms := monitors()
	if len(ms) < 2 {
		return
	}
	cur := 0
	for i, m := range ms {
		if monitorName(m) == o.monName {
			cur = i
		}
	}
	box := o.anchor.CharRect(o.workW, o.workH)
	p := PosOf(box, o.workW, o.workH, monitorName(ms[(cur+1)%len(ms)]))
	o.charPos = &p
	o.persistPos()
	o.restorePos(o.charPos, now)
}

func (o *Overlay) resetPos(now time.Time) {
	o.charPos = nil
	o.persistPos()
	o.restorePos(nil, now)
}
