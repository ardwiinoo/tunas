//go:build windows

package overlay

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ardwiinoo/tunas/internal/config"
)

// A real-window test of how the curtain follows its window (PRD Fase 21, "tanpa celah"):
// the test makes a top-level window of its own as the target, the real hooks, timer and
// painter, and then resizes, maximizes and moves that window the way a user does. After
// every step it pumps messages and measures how far the curtain is from where it should be.
// It touches no window of another app.

var (
	pPeekMessageW   = user32.NewProc("PeekMessageW")
	pGetWindowRect2 = user32.NewProc("GetWindowRect")
)

const targetClass = "TunasTestTarget"

func targetProc(hwnd, msg, wp, lp uintptr) uintptr {
	if msg == wmTimer && wp == privTimerID {
		if h := theHost; h != nil {
			h.tick(time.Now())
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

type follow struct {
	t      *testing.T
	target uintptr
	host   *privHost
	ws     *winSys
	zone   string
}

func newFollow(t *testing.T, zone string) *follow {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	inst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := windows.UTF16PtrFromString(targetClass)
	wc := wndClassEx{WndProc: windows.NewCallback(targetProc), Instance: inst, ClassName: cls}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))) //nolint:errcheck
	const wsOverlapped = 0x00CF0000
	h, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), 0, wsOverlapped|0x10000000, 200, 150, 900, 600, 0, 0, inst, 0)
	if h == 0 {
		t.Fatal("no target window")
	}
	t.Cleanup(func() { pDestroyWindow.Call(h) }) //nolint:errcheck
	ws := newWinSys()
	ws.self = 0 // the target is a window of this very process: let its name be read
	painter, err := newWinPainter()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(painter.close)
	exe := filepath.Base(os.Args[0])
	cfg := config.DefaultPrivacy()
	cfg.Zone = zone
	cfg.Apps = []config.PrivacyApp{{Name: "test", Exe: []string{exe}, Class: targetClass}}
	cfg.Reveal = "hotkey" // the cursor of the person running the test must not lift the curtain
	priv := NewPrivacy(ws, painter, slog.New(slog.NewTextHandler(io.Discard, nil)), 0)
	priv.Configure(cfg, PrivacyPrefs{}, false, true, time.Now())
	host := &privHost{hwnd: h, log: slog.New(slog.NewTextHandler(io.Discard, nil)), priv: priv, painter: painter}
	host.start()
	t.Cleanup(host.stop)
	f := &follow{t: t, target: h, host: host, ws: ws, zone: zone}
	f.pump(300 * time.Millisecond)
	return f
}

// pump runs the message loop for d, and returns the largest gap seen (the curtain smaller
// than the window it should cover, in px on any side) and for how long a gap over 2 px lasted.
func (f *follow) pump(d time.Duration) (worst int, gapFor time.Duration) {
	end := time.Now().Add(d)
	var m winMsg
	var lastBad time.Time
	for time.Now().Before(end) {
		for {
			r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
			if r == 0 {
				break
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&m))) //nolint:errcheck
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m))) //nolint:errcheck
		}
		if g := f.gap(); g > worst {
			worst = g
		}
		if f.gap() > 2 {
			if lastBad.IsZero() {
				lastBad = time.Now()
			}
			gapFor = time.Since(lastBad)
		} else {
			lastBad = time.Time{}
		}
		time.Sleep(4 * time.Millisecond)
	}
	return worst, gapFor
}

// gap is how far the curtain falls short of the window (0 when it covers it exactly or more).
func (f *follow) gap() int {
	w, ok := f.ws.Info(f.target)
	if !ok || !Covered(w) {
		return 0
	}
	want := ZoneRect(w, f.zone, ListGeo{Left: 68, Width: 380})
	var cid uintptr
	for _, c := range f.host.priv.wins {
		cid = c.id
	}
	if cid == 0 {
		return 9999
	}
	var rc rect32
	pGetWindowRect2.Call(cid, uintptr(unsafe.Pointer(&rc))) //nolint:errcheck
	if v, _, _ := pIsWindowVisible.Call(cid); v == 0 {
		return 9999
	}
	gap := 0
	gap = max(gap, int(rc.Left)-want.X, int(rc.Top)-want.Y, want.X+want.W-int(rc.Right), want.Y+want.H-int(rc.Bottom))
	return gap
}

func (f *follow) setPos(x, y, w, h int) {
	pSetWindowPos.Call(f.target, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoActivate|0x0004) //nolint:errcheck
}

func (f *follow) show(cmd uintptr) { pShowWindow.Call(f.target, cmd) } //nolint:errcheck

func TestRealCurtainFollowsItsWindow(t *testing.T) {
	f := newFollow(t, "all")
	if g := f.gap(); g > 2 {
		t.Fatalf("at the start the curtain is %d px short", g)
	}
	type step struct {
		name string
		do   func()
	}
	steps := []step{
		{"move", func() { f.setPos(300, 200, 900, 600) }},
		{"grow slowly (40 steps of 5 px)", func() {
			for i := 1; i <= 40; i++ {
				f.setPos(300, 200, 900+5*i, 600+4*i)
				f.pump(16 * time.Millisecond)
			}
		}},
		{"grow fast (one jump)", func() { f.setPos(300, 200, 1400, 900) }},
		{"shrink fast", func() { f.setPos(300, 200, 700, 400) }},
		{"200 quick resizes", func() {
			for i := 0; i < 200; i++ {
				f.setPos(300, 200, 700+i*3, 400+i*2)
			}
		}},
		{"maximize", func() { f.show(3) }},
		{"restore", func() { f.show(9) }},
		{"maximize again", func() { f.show(3) }},
		{"minimize", func() { f.show(6) }},
		{"restore from minimize", func() { f.show(9) }},
	}
	for _, s := range steps {
		s.do()
		worst, gapFor := f.pump(700 * time.Millisecond)
		final := f.gap()
		t.Logf("%-34s final gap %4d px, worst %4d px, a gap over 2 px lasted %v", s.name, final, worst, gapFor.Round(time.Millisecond))
		if final > 2 {
			t.Errorf("%s: the curtain is still %d px short 700 ms later", s.name, final)
		}
	}
}
