package music

import (
	"sync"
	"time"
)

// The player lives in an Edge window that nobody should ever see (PRD 22e). The window is made
// off the screen, and within milliseconds it is changed into a tool window and hidden: a window that
// is not visible, or that is a tool window without WS_EX_APPWINDOW, is not in Alt+Tab and has no
// button on the taskbar. Nothing here activates a window: the interface has no call for it.

// Window styles (the values of winuser.h).
const (
	WSExToolWindow uint32 = 0x00000080
	WSExAppWindow  uint32 = 0x00040000
)

// WinInfo is what the quiet-down needs of a top-level window.
type WinInfo struct {
	H       uintptr
	Class   string
	PID     uint32 // the process that owns the window
	Visible bool
	Ex      uint32 // the extended style
	Owner   uintptr
}

// WindowSystem is the window system. The real one is Windows only; tests use a fake.
type WindowSystem interface {
	Windows() []WinInfo
	// Family is the process root and every process that came from it (Edge starts helper
	// processes). A title is never read: windows are found by their process.
	Family(root uint32) map[uint32]bool
	SetExStyle(h uintptr, ex uint32)
	Hide(h uintptr) // hides without activating (SetWindowPos with SWP_HIDEWINDOW | SWP_NOACTIVATE)
}

// IsHostWindow tells the window of the player from every other window: a top-level Chromium window
// that belongs to the processes the player started.
func IsHostWindow(w WinInfo, family map[uint32]bool) bool {
	return w.Class == "Chrome_WidgetWin_1" && family[w.PID]
}

// InAltTab reports whether Windows would list the window in Alt+Tab and on the taskbar.
func InAltTab(w WinInfo) bool {
	if !w.Visible || w.Owner != 0 && w.Ex&WSExAppWindow == 0 {
		return false
	}
	return w.Ex&WSExToolWindow == 0 || w.Ex&WSExAppWindow != 0
}

// QuietOnce changes every window of the player into a hidden tool window; it returns how many it
// changed. A window of another program is never touched.
func QuietOnce(ws WindowSystem, root uint32) int {
	n := 0
	family := ws.Family(root)
	if len(family) == 0 {
		return 0
	}
	for _, w := range ws.Windows() {
		if !IsHostWindow(w, family) {
			continue
		}
		if w.Ex&WSExToolWindow == 0 || w.Ex&WSExAppWindow != 0 {
			ws.SetExStyle(w.H, (w.Ex|WSExToolWindow)&^WSExAppWindow)
		}
		if w.Visible {
			ws.Hide(w.H)
			n++
		}
	}
	return n
}

// quiet runs QuietOnce often for a while after the window was started (the window appears a
// moment after the process), then stops: it costs nothing while the music plays.
type quiet struct {
	mu   sync.Mutex
	stop chan struct{}
}

func (q *quiet) start(ws WindowSystem, root uint32, every, forHow time.Duration) {
	q.mu.Lock()
	if q.stop != nil {
		close(q.stop)
	}
	stop := make(chan struct{})
	q.stop = stop
	q.mu.Unlock()
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		end := time.After(forHow)
		for {
			QuietOnce(ws, root)
			select {
			case <-t.C:
			case <-end:
				return
			case <-stop:
				return
			}
		}
	}()
}

func (q *quiet) halt() {
	q.mu.Lock()
	if q.stop != nil {
		close(q.stop)
		q.stop = nil
	}
	q.mu.Unlock()
}
