//go:build windows

package overlay

import (
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The Windows side of the privacy curtain (PRD Fase 21): the desktop (WindowSystem) and the
// windows of the curtains (Painter). Only the position, the size, the class and the process
// name of other windows are read. Nothing here reads a window title or its content, and
// nothing hides a curtain from a screen capture: it is meant to be in the recording.
//
// Values checked on Microsoft Learn (see docs/DECISIONS.md): event numbers, GW_*, GA_ROOT,
// SWP_*, HWND_*, WS_EX_*, MA_NOACTIVATE, PROCESS_QUERY_LIMITED_INFORMATION. Not given on the
// pages and taken from the headers (and tried on this machine where possible):
// WINEVENT_OUTOFCONTEXT = 0, WINEVENT_SKIPOWNPROCESS = 2, OBJID_WINDOW = 0,
// DWMWA_EXTENDED_FRAME_BOUNDS = 9, DWMWA_CLOAKED = 14.

var (
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	pDwmGetWindowAttribute   = dwmapi.NewProc("DwmGetWindowAttribute")
	pEnumWindows             = user32.NewProc("EnumWindows")
	pGetWindowThreadProcID   = user32.NewProc("GetWindowThreadProcessId")
	pGetClassNameW           = user32.NewProc("GetClassNameW")
	pIsWindowVisible         = user32.NewProc("IsWindowVisible")
	pIsIconic                = user32.NewProc("IsIconic")
	pGetWindow               = user32.NewProc("GetWindow")
	pGetWindowLongW          = user32.NewProc("GetWindowLongW")
	pWindowFromPoint         = user32.NewProc("WindowFromPoint")
	pGetAncestor             = user32.NewProc("GetAncestor")
	pGetLastInputInfo        = user32.NewProc("GetLastInputInfo")
	pGetDpiForWindow         = user32.NewProc("GetDpiForWindow")
	pSetWinEventHook         = user32.NewProc("SetWinEventHook")
	pUnhookWinEvent          = user32.NewProc("UnhookWinEvent")
	pGetForegroundWindow     = user32.NewProc("GetForegroundWindow")
	pKillTimer               = user32.NewProc("KillTimer")
	pOpenProcess             = kernel32.NewProc("OpenProcess")
	pCloseHandle             = kernel32.NewProc("CloseHandle")
	pQueryFullProcessImageNW = kernel32.NewProc("QueryFullProcessImageNameW")
	pGetTickCount            = kernel32.NewProc("GetTickCount")
	pGetWindowRectW          = user32.NewProc("GetWindowRect")
	pIsZoomed                = user32.NewProc("IsZoomed")
	pMonitorFromWindow       = user32.NewProc("MonitorFromWindow")
)

const (
	gwHwndPrev = 3
	gwOwner    = 4
	gaRoot     = 2
	gwlExStyle = -20
	wsExNoAct  = 0x08000000

	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14

	processQueryLimited = 0x1000

	swpShowWindow = 0x0040
	swpNoZOrder   = 0x0004
	wmMouseActive = 0x0021

	eventSystemForeground  = 0x0003
	eventSystemMoveSizeEnd = 0x000B
	eventSystemMinimizeEnd = 0x0017
	eventObjectDestroy     = 0x8001
	eventObjectShow        = 0x8002
	eventObjectHide        = 0x8003
	eventObjectLocation    = 0x800B
	eventSystemMoveSizeBeg = 0x000A
	eventSystemMinimizeBeg = 0x0016
	winEventOutOfContext   = 0
	winEventSkipOwnProcess = 2
	objidWindow            = 0
	curtainClass           = "TunasCurtain"
	privTimerID            = 2
	privAddTimerID         = 3
	privHotkeyID           = 2
	privAddDelay           = 3000 // ms
	privEventMinGap        = 16 * time.Millisecond
)

// ---- the desktop ----

type winSys struct {
	self uint32
	exes map[uint32]string // process id -> file name, cleared at every scan
}

var (
	enumOut []WinInfo
	enumSys *winSys
	enumCB  = windows.NewCallback(func(h, _ uintptr) uintptr {
		if w, ok := enumSys.read(h); ok {
			enumOut = append(enumOut, w)
		}
		return 1
	})
)

func newWinSys() *winSys {
	return &winSys{self: windows.GetCurrentProcessId(), exes: map[uint32]string{}}
}

// Windows lists the top-level windows, the top of the Z order first.
func (s *winSys) Windows() []WinInfo {
	clear(s.exes)
	enumOut, enumSys = enumOut[:0], s
	pEnumWindows.Call(enumCB, 0) //nolint:errcheck
	out := append([]WinInfo(nil), enumOut...)
	enumSys = nil
	return out
}

func (s *winSys) Info(h uintptr) (WinInfo, bool) { return s.read(h) }

func (s *winSys) read(h uintptr) (WinInfo, bool) {
	var pid uint32
	if tid, _, _ := pGetWindowThreadProcID.Call(h, uintptr(unsafe.Pointer(&pid))); tid == 0 {
		return WinInfo{}, false
	}
	w := WinInfo{H: h, Pid: pid}
	var cls [128]uint16
	n, _, _ := pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls)))
	w.Class = windows.UTF16ToString(cls[:n])
	v, _, _ := pIsWindowVisible.Call(h)
	w.Visible = v != 0
	ic, _, _ := pIsIconic.Call(h)
	w.Iconic = ic != 0
	var cloaked int32
	pDwmGetWindowAttribute.Call(h, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4) //nolint:errcheck
	w.Cloaked = cloaked != 0
	o, _, _ := pGetWindow.Call(h, gwOwner)
	w.Owned = o != 0
	ex, _, _ := pGetWindowLongW.Call(h, ^uintptr(-gwlExStyle-1)) // GWL_EXSTYLE (-20), sign extended
	w.Tool, w.Topmost = ex&wsExToolWindow != 0, ex&wsExTopmost != 0
	var r rect32
	if hr, _, _ := pDwmGetWindowAttribute.Call(h, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr == 0 {
		w.Bounds = PxRect{int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top)}
	} else if ok, _, _ := pGetWindowRectW.Call(h, uintptr(unsafe.Pointer(&r))); ok != 0 {
		// DWM did not answer: the whole rectangle, a little larger than what is seen, and
		// the whole of it is covered (a curtain too big is better than a gap)
		w.Bounds = PxRect{int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top)}
		w.Fallback = true
	}
	z, _, _ := pIsZoomed.Call(h)
	w.Zoomed = z != 0
	if mon, _, _ := pMonitorFromWindow.Call(h, 2); mon != 0 { // MONITOR_DEFAULTTONEAREST
		mi := monitorInfoOf(mon)
		m := mi.Monitor
		if w.Zoomed {
			m = mi.Work
		}
		w.Clip = PxRect{int(m.Left), int(m.Top), int(m.Right - m.Left), int(m.Bottom - m.Top)}
	}
	if dpi, _, _ := pGetDpiForWindow.Call(h); dpi > 0 {
		w.DPIScale = float64(dpi) / 96
	}
	if pid != s.self {
		w.Exe = s.exeOf(pid)
	}
	return w, true
}

// exeOf is the file name of a process ("" when it cannot be read).
func (s *winSys) exeOf(pid uint32) string {
	if e, ok := s.exes[pid]; ok {
		return e
	}
	e := ""
	if ph, _, _ := pOpenProcess.Call(processQueryLimited, 0, uintptr(pid)); ph != 0 {
		var buf [520]uint16
		size := uint32(len(buf))
		if r, _, _ := pQueryFullProcessImageNW.Call(ph, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r != 0 {
			e = filepath.Base(windows.UTF16ToString(buf[:size]))
		}
		pCloseHandle.Call(ph) //nolint:errcheck
	}
	s.exes[pid] = e
	return e
}

func (s *winSys) Prev(h uintptr) uintptr {
	p, _, _ := pGetWindow.Call(h, gwHwndPrev)
	return p
}

func (s *winSys) At(x, y int) uintptr {
	pt := uintptr(uint64(uint32(int32(y)))<<32 | uint64(uint32(int32(x)))) // a POINT is passed as one 64-bit value
	h, _, _ := pWindowFromPoint.Call(pt)
	if h == 0 {
		return 0
	}
	root, _, _ := pGetAncestor.Call(h, gaRoot)
	return root
}

func (s *winSys) Cursor() (int, int) {
	var pt point32
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))) //nolint:errcheck
	return int(pt.X), int(pt.Y)
}

// Idle is the time since the last key or mouse input of the user (GetLastInputInfo; the
// difference of two 32-bit tick counts stays right when the counter wraps).
func (s *winSys) Idle() time.Duration {
	li := struct{ Size, Time uint32 }{Size: 8}
	if r, _, _ := pGetLastInputInfo.Call(uintptr(unsafe.Pointer(&li))); r == 0 {
		return 0
	}
	now, _, _ := pGetTickCount.Call()
	return time.Duration(uint32(now)-li.Time) * time.Millisecond
}

// ---- the curtain windows ----

// surfKey is everything that makes the picture of a curtain: when it changes, it is drawn again.
type surfKey struct {
	w, h int
	dark bool
	art  Art // without the strip
}

type curtainSurf struct {
	w, h     int
	memDC    uintptr
	dib      uintptr
	bits     []byte
	base     []byte // the curtain as drawn, without the strip (only kept once a strip is wanted)
	haveB    bool
	key      surfKey
	drawn    bool
	holeY0   int // the rows the strip touched last (to restore them)
	holeY1   int
	holeOpen bool
}

type winPainter struct {
	inst   uintptr
	surfs  map[uintptr]*curtainSurf
	dark   bool
	stamps map[float64]*Stamp
	failed int // calls of UpdateLayeredWindow that did not work
}

func newWinPainter() (*winPainter, error) {
	inst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := windows.UTF16PtrFromString(curtainClass)
	wc := wndClassEx{WndProc: windows.NewCallback(curtainProc), Instance: inst, ClassName: cls}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && err != windows.ERROR_CLASS_ALREADY_EXISTS {
		return nil, err // (a second painter in the same process finds the class registered)
	}
	return &winPainter{inst: inst, surfs: map[uintptr]*curtainSurf{}, dark: darkTheme(), stamps: map[float64]*Stamp{}}, nil
}

// darkTheme reads whether Windows uses the dark theme for apps.
func darkTheme() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return true // a dark curtain is the safe guess: it is the less bright one
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err != nil || v == 0
}

func (p *winPainter) Create() uintptr {
	cls, _ := windows.UTF16PtrFromString(curtainClass)
	h, _, _ := pCreateWindowExW.Call(wsExLayered|wsExToolWindow|wsExNoAct,
		uintptr(unsafe.Pointer(cls)), 0, wsPopup, 0, 0, 1, 1, 0, 0, p.inst, 0)
	if h == 0 {
		return 0
	}
	p.surfs[h] = &curtainSurf{}
	return h
}

func (p *winPainter) Destroy(id uintptr) {
	if s, ok := p.surfs[id]; ok {
		s.free()
		delete(p.surfs, id)
	}
	pDestroyWindow.Call(id) //nolint:errcheck
}

func (s *curtainSurf) free() {
	if s.dib != 0 {
		pDeleteObject.Call(s.dib) //nolint:errcheck
		s.dib = 0
	}
	if s.memDC != 0 {
		pDeleteDC.Call(s.memDC) //nolint:errcheck
		s.memDC = 0
	}
	s.bits, s.base, s.haveB, s.w, s.h, s.drawn = nil, nil, false, 0, 0, false
}

// stampFor is the label for a scale, made once.
func (p *winPainter) stampFor(scale float64) *Stamp {
	if st, ok := p.stamps[scale]; ok {
		return st
	}
	var st *Stamp
	if face, err := NewFace(14 * scale); err == nil {
		st = MakeStamp(face, scale)
	}
	p.stamps[scale] = st
	return st
}

// ensure makes the bitmap of the size w x h and draws the curtain into it: once per size and
// look (a plain curtain is a flat colour: cheap enough to draw at every step of a resize).
func (p *winPainter) ensure(s *curtainSurf, w, h int, art Art) bool {
	art.Band = BandArt{}
	key := surfKey{w, h, p.dark, art}
	if s.dib != 0 && s.drawn && s.key == key {
		return true
	}
	if s.dib == 0 || s.w != w || s.h != h {
		s.free()
		screen, _, _ := pGetDC.Call(0)
		defer pReleaseDC.Call(0, screen) //nolint:errcheck
		s.memDC, _, _ = pCreateCompatibleDC.Call(screen)
		bi := bitmapInfoHeader{Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
		bi.Size = uint32(unsafe.Sizeof(bi))
		var bits unsafe.Pointer
		s.dib, _, _ = pCreateDIBSection.Call(s.memDC, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if s.dib == 0 || bits == nil {
			s.free()
			return false
		}
		pSelectObject.Call(s.memDC, s.dib) //nolint:errcheck
		s.bits, s.w, s.h = unsafe.Slice((*byte)(bits), w*h*4), w, h
	}
	spec := FrostSpec{W: w, H: h, Scale: art.Scale, Dark: p.dark, Look: art.Look, Strength: art.Strength, Plain: art.Plain, Round: art.Round}
	if !art.Plain {
		spec.Stamp = p.stampFor(art.Scale)
	}
	RenderCurtain(s.bits, spec)
	s.key, s.drawn, s.haveB, s.holeOpen = key, true, false, false
	return true
}

// applyBand opens or closes the strip in the bitmap (the rows it touches only).
func (s *curtainSurf) applyBand(b BandArt) {
	if b.Depth <= 0 || b.Bottom <= b.Top {
		if s.holeOpen { // put the curtain back
			ApplyHole(s.bits, s.base, s.w, s.h, s.holeY0, s.holeY1, 0, 0, 0, 0)
			s.holeOpen = false
		}
		return
	}
	if !s.haveB { // the bitmap is as drawn: that is the one to cut from
		if len(s.base) != len(s.bits) {
			s.base = make([]byte, len(s.bits))
		}
		copy(s.base, s.bits)
		s.haveB = true
	}
	y0, y1 := HoleRows(b.Top, b.Bottom, b.Feather, s.h)
	if s.holeOpen {
		y0, y1 = min(y0, s.holeY0), max(y1, s.holeY1)
	}
	ApplyHole(s.bits, s.base, s.w, s.h, y0, y1, b.Top, b.Bottom, b.Feather, b.Depth)
	HoleY0, HoleY1 := HoleRows(b.Top, b.Bottom, b.Feather, s.h)
	s.holeY0, s.holeY1, s.holeOpen = HoleY0, HoleY1, true
}

func (p *winPainter) Update(id uintptr, r PxRect, opacity float64, z ZOrder, art Art) {
	s, ok := p.surfs[id]
	if !ok || r.Empty() || !p.ensure(s, r.W, r.H, art) {
		return
	}
	s.applyBand(art.Band)
	flags := uintptr(swpNoActivate | swpShowWindow)
	if z.Skip {
		flags |= swpNoZOrder
	}
	pSetWindowPos.Call(id, z.After, uintptr(r.X), uintptr(r.Y), uintptr(r.W), uintptr(r.H), flags) //nolint:errcheck
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen) //nolint:errcheck
	pos, sz, src := point32{int32(r.X), int32(r.Y)}, size32{int32(r.W), int32(r.H)}, point32{}
	blend := [4]byte{0, 0, byte(opacity*255 + 0.5), acSrcAlpha} // AC_SRC_OVER, 0, SourceConstantAlpha, AC_SRC_ALPHA
	if r, _, _ := pUpdateLayeredWindow.Call(id, screen, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&sz)),
		s.memDC, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha); r == 0 {
		p.failed++
	}
}

// Rect is where the curtain window is now.
func (p *winPainter) Rect(id uintptr) PxRect {
	var r rect32
	if ok, _, _ := pGetWindowRectW.Call(id, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return PxRect{}
	}
	return PxRect{int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top)}
}

func (p *winPainter) Hide(id uintptr) { pShowWindow.Call(id, swHide) } //nolint:errcheck

func (p *winPainter) close() {
	for id := range p.surfs {
		p.Destroy(id)
	}
}

// curtainProc is the window procedure of the curtains: they never take the focus, and a
// click on one is for the mode click (it is not passed to the window below).
func curtainProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmMouseActive:
		return maNoActivate
	case wmLButtonDown:
		if h := theHost; h != nil {
			h.priv.Click(hwnd, time.Now())
			h.schedule(time.Now())
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// ---- the hooks ----

// winEventCB receives the events (WINEVENT_OUTOFCONTEXT: on the thread that installed the
// hooks, through its message loop, so it runs on the UI thread).
var winEventCB = windows.NewCallback(func(hook, event, hwnd, idObject, idChild, thread, ms uintptr) uintptr {
	if h := theHost; h != nil && hwnd != 0 {
		h.event(uint32(event), hwnd, int32(idObject))
	}
	return 0
})

func installHooks(skipOwn bool) (hooks []uintptr) {
	flags := uintptr(winEventOutOfContext)
	if skipOwn {
		flags |= winEventSkipOwnProcess
	}
	for _, r := range [][2]uintptr{
		{eventSystemForeground, eventSystemForeground},
		{eventSystemMoveSizeBeg, eventSystemMoveSizeEnd},
		{eventSystemMinimizeBeg, eventSystemMinimizeEnd},
		{eventObjectDestroy, eventObjectHide},
		{eventObjectLocation, eventObjectLocation},
	} {
		h, _, _ := pSetWinEventHook.Call(r[0], r[1], 0, winEventCB, 0, 0, flags)
		if h != 0 {
			hooks = append(hooks, h)
		}
	}
	return hooks
}
