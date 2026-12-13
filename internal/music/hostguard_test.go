package music

import (
	"sync"
	"testing"
	"time"
)

// syncWS is a window system that the guard goroutine and the test can use together.
type syncWS struct {
	mu   sync.Mutex
	wins []WinInfo
	hid  int
}

func (f *syncWS) Windows() []WinInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]WinInfo(nil), f.wins...)
}
func (f *syncWS) Family(uint32) map[uint32]bool { return nil }
func (f *syncWS) SetExStyle(h uintptr, ex uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.wins {
		if f.wins[i].H == h {
			f.wins[i].Ex = ex
		}
	}
}
func (f *syncWS) Hide(h uintptr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hid++
	for i := range f.wins {
		if f.wins[i].H == h {
			f.wins[i].Visible = false
		}
	}
}
func (f *syncWS) add(w WinInfo) { f.mu.Lock(); f.wins = append(f.wins, w); f.mu.Unlock() }
func (f *syncWS) inTaskbar() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, w := range f.wins {
		if InAltTab(w) {
			n++
		}
	}
	return
}

// Regression of defect 2 (PRD 22f): the guard stopped after 20 s, so a window that Edge opened later
// (reload, restart, a second window of the profile) got a button in the taskbar and a thumbnail in
// Alt+Tab. Reproduced on the real Edge: second window visible=true taskbar=true 300 ms after it opened.
func TestGuardHidesAWindowThatComesAfterTheFastPhase(t *testing.T) {
	if GuardEvery > 200*time.Millisecond {
		t.Fatalf("the guard looks every %v; the PRD asks a new window to be hidden within 200 ms", GuardEvery)
	}
	f := &syncWS{}
	var logged sync.WaitGroup
	logged.Add(1)
	var once sync.Once
	var q quiet
	family := func() map[uint32]bool { return map[uint32]bool{100: true, 101: true} }
	q.start(f, family, time.Millisecond, 20*time.Millisecond, 10*time.Millisecond, func() { once.Do(logged.Done) })
	defer q.halt()

	time.Sleep(60 * time.Millisecond)                                          // well past the fast phase: this is "30 s later" on the real system
	f.add(WinInfo{H: 7, Class: "Chrome_WidgetWin_1", PID: 101, Visible: true}) // a new window of the player
	f.add(WinInfo{H: 8, Class: "Chrome_WidgetWin_1", PID: 999, Visible: true}) // the owner's own Edge
	if f.inTaskbar() != 2 {
		t.Fatal("setup: both windows should be in the taskbar before the guard looks")
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		hid := f.hid
		f.mu.Unlock()
		if hid > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	logged.Wait() // the log hook was called
	if n := f.inTaskbar(); n != 1 {
		t.Fatalf("windows in the taskbar after the guard: %d, want only the owner's Edge", n)
	}
	for _, w := range f.Windows() {
		if w.PID == 999 && (!w.Visible || w.Ex != 0) {
			t.Fatal("a window of another program was touched")
		}
	}
}

func TestGuardStopsWhenHalted(t *testing.T) {
	f := &syncWS{}
	var q quiet
	q.start(f, func() map[uint32]bool { return map[uint32]bool{1: true} }, time.Millisecond, time.Millisecond, time.Millisecond, nil)
	q.halt()
	time.Sleep(20 * time.Millisecond)
	f.add(WinInfo{H: 1, Class: "Chrome_WidgetWin_1", PID: 1, Visible: true})
	time.Sleep(30 * time.Millisecond)
	if f.inTaskbar() != 1 {
		t.Fatal("the guard kept running after halt")
	}
}
