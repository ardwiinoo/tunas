//go:build windows

package overlay

import (
	"fmt"
	"image/color"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// "Atur daftar chat…": two guides drawn over the window of the app (a tint where the list
// is, a bright line on each edge) and the keys of the overlay window to move them. The
// curtains are put away while it is on, so that the list can be seen; nothing of the list
// is read, the owner lines the guides up by eye.

type lcalState struct {
	bits   []byte
	c      *ListCalib
	target uintptr
	guide  uintptr // the window of the guides
	memDC  uintptr
	dib    uintptr
	w, h   int
	resume bool // the curtains were on: put them back
}

const (
	vkTab           = 0x09
	wsExTransparent = 0x00000020
)

func (o *Overlay) lcalBegin(now time.Time) {
	if o.priv == nil || o.lcal != nil || o.keyMove != nil {
		return
	}
	ts := o.priv.Targets()
	if len(ts) == 0 {
		o.p.Note("Buka WhatsApp dulu (jangan diperkecil), lalu pilih menu ini lagi.", now)
		o.sync(now)
		return
	}
	eff := o.priv.Settings()
	def := ListGeo{o.privCfg.ListLeftPx, o.privCfg.ListWidthPx}
	st := &lcalState{c: NewListCalib(geoOf(eff), def, now), target: ts[0].H, resume: !o.priv.Paused()}
	cls, _ := windows.UTF16PtrFromString(curtainClass)
	inst, _, _ := pGetModuleHandleW.Call(0)
	st.guide, _, _ = pCreateWindowExW.Call(wsExLayered|wsExToolWindow|wsExNoAct|wsExTopmost|wsExTransparent,
		uintptr(unsafe.Pointer(cls)), 0, wsPopup, 0, 0, 1, 1, 0, 0, inst, 0)
	if st.guide == 0 {
		o.p.Note("Tidak bisa membuat garis bantu.", now)
		o.sync(now)
		return
	}
	o.lcal = st
	if st.resume {
		o.priv.SetPaused(true, now) // the list must be visible; not kept (the pause is not saved)
	}
	o.lcalDraw()
	o.p.Say(CalibHint, CalibIdle, now)
	pSetForegroundWindow.Call(o.hwnd) //nolint:errcheck
	o.sync(now)
}

// lcalDraw puts the guides over the window of the app.
func (o *Overlay) lcalDraw() {
	st := o.lcal
	w, ok := newWinSys().read(st.target)
	if !ok || !Covered(w) {
		return
	}
	b := w.Bounds
	scale := max(w.DPIScale, 1)
	if st.w != b.W || st.h != b.H {
		st.freeBitmap()
		screen, _, _ := pGetDC.Call(0)
		st.memDC, _, _ = pCreateCompatibleDC.Call(screen)
		bi := bitmapInfoHeader{Width: int32(b.W), Height: -int32(b.H), Planes: 1, BitCount: 32}
		bi.Size = uint32(unsafe.Sizeof(bi))
		var bits unsafe.Pointer
		st.dib, _, _ = pCreateDIBSection.Call(st.memDC, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		pReleaseDC.Call(0, screen) //nolint:errcheck
		if st.dib == 0 {
			return
		}
		pSelectObject.Call(st.memDC, st.dib) //nolint:errcheck
		st.w, st.h = b.W, b.H
		st.bits = unsafe.Slice((*byte)(bits), b.W*b.H*4)
	}
	img := NewCanvas(b.W, b.H)
	title := int(titleLogical*scale + 0.5)
	g := st.c.Geo()
	left, right := int(float64(g.Left)*scale+0.5), int(float64(g.Left+g.Width)*scale+0.5)
	rect := func(x0, y0, x1, y1 int, col color.RGBA) {
		var p Path
		p.MoveTo(float32(x0), float32(y0))
		p.LineTo(float32(x1), float32(y0))
		p.LineTo(float32(x1), float32(y1))
		p.LineTo(float32(x0), float32(y1))
		p.Close()
		img.Fill(&p, col)
	}
	rect(left, title, right, b.H, color.RGBA{0, 35, 32, 60}) // a tint over the list (premultiplied)
	line := int(3*scale + 0.5)
	idle, active := color.RGBA{230, 230, 230, 230}, color.RGBA{255, 170, 0, 255}
	l, r := idle, idle
	if st.c.Right {
		r = active
	} else {
		l = active
	}
	rect(left-line/2, title, left-line/2+line, b.H, l)
	rect(right-line/2, title, right-line/2+line, b.H, r)
	if face, err := NewFace(15 * scale); err == nil {
		img.Text(face, fmt.Sprintf("kiri %d · lebar %d", g.Left, g.Width), float64(left)+10*scale, float64(title)+10*scale, color.RGBA{255, 255, 255, 255})
	}
	for i := 0; i+3 < len(st.bits); i += 4 { // RGBA to BGRA
		st.bits[i], st.bits[i+1], st.bits[i+2], st.bits[i+3] = img.Img.Pix[i+2], img.Img.Pix[i+1], img.Img.Pix[i], img.Img.Pix[i+3]
	}
	pSetWindowPos.Call(st.guide, InsertTopmost, uintptr(b.X), uintptr(b.Y), uintptr(b.W), uintptr(b.H), swpNoActivate|swpShowWindow) //nolint:errcheck
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen) //nolint:errcheck
	pos, sz, src := point32{int32(b.X), int32(b.Y)}, size32{int32(b.W), int32(b.H)}, point32{}
	blend := [4]byte{0, 0, 255, acSrcAlpha}
	pUpdateLayeredWindow.Call(st.guide, screen, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&sz)), //nolint:errcheck
		st.memDC, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
}

func (s *lcalState) freeBitmap() {
	if s.dib != 0 {
		pDeleteObject.Call(s.dib) //nolint:errcheck
		s.dib = 0
	}
	if s.memDC != 0 {
		pDeleteDC.Call(s.memDC) //nolint:errcheck
		s.memDC = 0
	}
	s.bits, s.w, s.h = nil, 0, 0
}

func (o *Overlay) lcalKeyDown(vk uintptr, now time.Time) {
	key := CkNone
	switch vk {
	case vkLeft:
		key = CkLeft
	case vkRight:
		key = CkRight
	case vkTab:
		key = CkTab
	case vkReturn:
		key = CkEnter
	case vkEscape:
		key = CkEsc
	case vkHome:
		key = CkHome
	}
	shift, _, _ := pGetKeyState.Call(vkShift)
	ctrl, _, _ := pGetKeyState.Call(vkControl)
	switch o.lcal.c.Key(key, shift&0x8000 != 0, ctrl&0x8000 != 0, now) {
	case CaMoved:
		o.lcalDraw()
		o.p.Say(CalibHint, CalibIdle, now)
		o.sync(now)
	case CaSave:
		o.lcalEnd(true, now)
	case CaCancel:
		o.lcalEnd(false, now)
	}
}

func (o *Overlay) tickLcal(now time.Time) {
	if o.lcal != nil && o.lcal.c.Expired(now) {
		o.lcalEnd(false, now)
	}
}

// lcalEnd takes the guides away and puts the curtains back; Enter keeps the numbers.
func (o *Overlay) lcalEnd(save bool, now time.Time) {
	st := o.lcal
	if st == nil {
		return
	}
	o.lcal = nil
	pDestroyWindow.Call(st.guide) //nolint:errcheck
	st.freeBitmap()
	o.p.Dismiss(now)
	if st.resume {
		o.priv.SetPaused(false, now)
	}
	if save {
		g := st.c.Geo()
		o.privPrefs.ListLeft, o.privPrefs.ListWidth = g.Left, g.Width
		o.log.Info("privacy list set", "list_left_px", g.Left, "list_width_px", g.Width)
		o.privApply(now)
		o.p.Note(fmt.Sprintf("Daftar chat disimpan: kiri %d, lebar %d.", g.Left, g.Width), now)
	}
	o.sync(now)
}
