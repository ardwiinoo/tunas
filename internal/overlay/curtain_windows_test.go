//go:build windows

package overlay

import (
	"testing"
	"time"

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
		if w.Exe == "WhatsApp.Root.exe" || w.Exe == "WhatsApp.exe" {
			running = true
		}
	}
	if !running {
		t.Skip("WhatsApp Desktop is not running here")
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
