//go:build windows

package overlay

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/ardwiinoo/tunas/internal/config"
)

// These tests read the real desktop of the machine (position, size, process name and class
// only: there is no title in WinInfo). They do not create a window.

func TestRealDesktopScanCost(t *testing.T) {
	ws := newWinSys()
	ws.Windows() // warm up
	const n = 20
	start := time.Now()
	var count int
	for i := 0; i < n; i++ {
		count = len(ws.Windows())
	}
	per := time.Since(start) / n
	t.Logf("scan of %d top-level windows: %v each; at one scan every 3 s that is %.4f%% of one core", count, per, 100*float64(per)/float64(3*time.Second))
	if count == 0 {
		t.Skip("no windows (service session?)")
	}
	if per > 50*time.Millisecond {
		t.Errorf("a scan takes %v: too slow for every 3 seconds", per)
	}
}

func TestRealDesktopDefaultsFindWhatsAppWhenItRuns(t *testing.T) {
	ws := newWinSys()
	apps := config.DefaultPrivacy().Apps
	var found []WinInfo
	for _, w := range ws.Windows() {
		if _, ok := MatchApp(apps, w, ws.self); ok {
			found = append(found, w)
		}
	}
	// the process may be absent: then there is nothing to prove
	var running bool
	for _, w := range ws.Windows() {
		if (w.Exe == "WhatsApp.Root.exe" || w.Exe == "WhatsApp.exe") && w.Visible && !w.Iconic && !w.Cloaked && !w.Owned && !w.Tool {
			running = true // a minimized window is 160x28 px: it is not a target and proves nothing
		}
	}
	if !running {
		t.Skip("WhatsApp Desktop has no open window here")
	}
	if len(found) == 0 {
		t.Fatal("WhatsApp is running but the default settings match none of its windows")
	}
	for _, w := range found {
		t.Logf("matched: exe=%s class=%s bounds=%+v visible=%v dpi=%v", w.Exe, w.Class, w.Bounds, w.Visible, w.DPIScale)
		if w.Bounds.Empty() || w.DPIScale <= 0 {
			t.Errorf("no bounds or dpi for %+v", w)
		}
	}
}

func TestRealIdleIsSane(t *testing.T) {
	d := newWinSys().Idle()
	if d < 0 || d > 400*24*time.Hour {
		t.Fatalf("idle %v", d)
	}
}

// TestRealCurtainWindow makes one small real curtain for a moment (a frosted rectangle of
// 160x90 px near the top left of the screen, about 0.3 s) and checks that Windows accepted
// everything: the window shows, has the size asked for, never takes the focus, and the
// layered update worked at several opacities.
func TestRealCurtainWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	p, err := newWinPainter()
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	id := p.Create()
	if id == 0 {
		t.Fatal("no window")
	}
	fg, _, _ := pGetForegroundWindow.Call()
	r := PxRect{X: 40, Y: 40, W: 160, H: 90}
	for _, op := range []float64{1, 0.5, 0} {
		p.Update(id, r, op, ZOrder{After: InsertTop}, testArt)
	}
	p.Update(id, r, 1, ZOrder{Skip: true}, testArt)
	if p.failed != 0 {
		t.Fatalf("UpdateLayeredWindow failed %d times", p.failed)
	}
	if v, _, _ := pIsWindowVisible.Call(id); v == 0 {
		t.Fatal("the curtain is not shown")
	}
	var rc rect32
	user32.NewProc("GetWindowRect").Call(id, uintptr(unsafe.Pointer(&rc))) //nolint:errcheck
	if int(rc.Left) != r.X || int(rc.Top) != r.Y || int(rc.Right-rc.Left) != r.W || int(rc.Bottom-rc.Top) != r.H {
		t.Fatalf("window at %+v", rc)
	}
	ex, _, _ := pGetWindowLongW.Call(id, ^uintptr(19))
	if ex&wsExLayered == 0 || ex&wsExNoAct == 0 || ex&wsExToolWindow == 0 || ex&wsExTopmost != 0 {
		t.Fatalf("extended style %#x: needs layered, no-activate, tool window, and not topmost", ex)
	}
	if now, _, _ := pGetForegroundWindow.Call(); now != fg {
		t.Fatal("the curtain took the focus")
	}
	// the Windows desktop sees it as a top-level window of this process, on top of the normal ones
	ws := newWinSys()
	w, ok := ws.Info(id)
	if !ok || w.Pid != ws.self || w.Class != curtainClass || !w.Visible {
		t.Fatalf("seen as %+v", w)
	}
	p.Hide(id)
	if v, _, _ := pIsWindowVisible.Call(id); v != 0 {
		t.Fatal("Hide left it shown")
	}
	time.Sleep(50 * time.Millisecond)
}

var testArt = Art{Look: "aurora", Strength: 0.97, Scale: 1}
