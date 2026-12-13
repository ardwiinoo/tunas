package music

import (
	"strings"
	"testing"
)

type fakeWS struct {
	wins   []WinInfo
	family map[uint32]bool
	exSet  map[uintptr]uint32
	hidden []uintptr
	calls  []string
}

func (f *fakeWS) Windows() []WinInfo            { return append([]WinInfo(nil), f.wins...) }
func (f *fakeWS) Family(uint32) map[uint32]bool { return f.family }
func (f *fakeWS) SetExStyle(h uintptr, ex uint32) {
	f.calls = append(f.calls, "style")
	f.exSet[h] = ex
}
func (f *fakeWS) Hide(h uintptr) { f.calls = append(f.calls, "hide"); f.hidden = append(f.hidden, h) }

// Regression of defect 4 (PRD 22e): the window of the player was visible, not a tool window and in
// Alt+Tab. After QuietOnce it is hidden, a tool window and not an app window; a window of the owner's own Edge,
// or of any other program, is not touched; and nothing activates a window (the interface has no such call).
func TestQuietOnceHidesOnlyTheHostWindow(t *testing.T) {
	host := WinInfo{H: 1, Class: "Chrome_WidgetWin_1", PID: 100, Visible: true, Ex: 0x00200100 | WSExAppWindow}
	helper := WinInfo{H: 2, Class: "Chrome_WidgetWin_1", PID: 101, Visible: true, Ex: 0x100}
	ownerEdge := WinInfo{H: 3, Class: "Chrome_WidgetWin_1", PID: 555, Visible: true, Ex: 0x100} // the owner's Edge
	notepad := WinInfo{H: 4, Class: "Notepad", PID: 100, Visible: true, Ex: 0x100}              // same PID, not a Chromium window
	f := &fakeWS{wins: []WinInfo{host, helper, ownerEdge, notepad}, family: map[uint32]bool{100: true, 101: true}, exSet: map[uintptr]uint32{}}
	if !InAltTab(host) {
		t.Fatal("the window before the fix must be in Alt+Tab (the defect)")
	}
	if n := QuietOnce(f, 100); n != 2 {
		t.Fatalf("hid %d windows", n)
	}
	for _, h := range []uintptr{1, 2} {
		ex, ok := f.exSet[h]
		if !ok || ex&WSExToolWindow == 0 || ex&WSExAppWindow != 0 {
			t.Errorf("window %d: style %#x", h, ex)
		}
	}
	if _, ok := f.exSet[3]; ok {
		t.Error("the owner's Edge window was changed")
	}
	if _, ok := f.exSet[4]; ok {
		t.Error("a window of another class was changed")
	}
	for _, h := range f.hidden {
		if h == 3 || h == 4 {
			t.Errorf("window %d was hidden", h)
		}
	}
	// what the system now shows: hidden, a tool window: not in Alt+Tab and not on the taskbar
	h := host
	h.Visible, h.Ex = false, f.exSet[1]
	if InAltTab(h) {
		t.Error("still in Alt+Tab")
	}
	// the style comes before the hide, so there is no moment with a visible app window
	if strings.Join(f.calls[:2], ",") != "style,hide" {
		t.Errorf("calls: %v", f.calls)
	}
	// a window that is already hidden and a tool window is left alone (no calls on every pass)
	f2 := &fakeWS{wins: []WinInfo{{H: 9, Class: "Chrome_WidgetWin_1", PID: 100, Visible: false, Ex: WSExToolWindow}}, family: map[uint32]bool{100: true}, exSet: map[uintptr]uint32{}}
	if QuietOnce(f2, 100) != 0 || len(f2.calls) != 0 {
		t.Errorf("an already quiet window was touched: %v", f2.calls)
	}
	// no family yet (the process list has nothing): nothing is touched
	f3 := &fakeWS{wins: []WinInfo{host}, exSet: map[uintptr]uint32{}}
	if QuietOnce(f3, 100) != 0 || len(f3.calls) != 0 {
		t.Error("a window was touched without a family")
	}
}

func TestInAltTabRules(t *testing.T) {
	for _, tc := range []struct {
		name string
		w    WinInfo
		want bool
	}{
		{"normal window", WinInfo{Visible: true}, true},
		{"hidden", WinInfo{Visible: false}, false},
		{"tool window", WinInfo{Visible: true, Ex: WSExToolWindow}, false},
		{"tool window forced as app window", WinInfo{Visible: true, Ex: WSExToolWindow | WSExAppWindow}, true},
		{"owned window", WinInfo{Visible: true, Owner: 7}, false},
	} {
		if InAltTab(tc.w) != tc.want {
			t.Errorf("%s", tc.name)
		}
	}
}

// The player uses a profile of its own and never the owner's (PRD 22e): the command line holds
// --user-data-dir with it, in the app mode, off the screen, with the flags that keep the page running.
func TestEdgeArgsUseTheOwnProfile(t *testing.T) {
	t.Setenv("LOCALAPPDATA", `C:\Users\x\AppData\Local`)
	prof := ProfileDir()
	if !strings.HasSuffix(strings.ReplaceAll(prof, "/", `\`), `tunas\music-profile`) {
		t.Fatalf("profile %q", prof)
	}
	args := edgeArgs("http://127.0.0.1:8888/player", prof, false)
	joined := strings.Join(args, " ")
	for _, want := range []string{"--app=http://127.0.0.1:8888/player", "--user-data-dir=" + prof, "--window-position=-32000,-32000",
		"--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows", "--disable-background-timer-throttling", "--autoplay-policy=no-user-gesture-required"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %v", want, args)
		}
	}
	for _, want := range []string{"--disable-extensions", "--disable-sync", "--renderer-process-limit=1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("memory flag %q missing", want)
		}
	}
	if strings.Contains(joined, "--disable-component-update") {
		t.Error("--disable-component-update stops the Widevine module")
	}
	if strings.Contains(joined, `\Microsoft\Edge\User Data`) {
		t.Error("the profile of the owner's Edge")
	}
	if shown := strings.Join(edgeArgs("x", prof, true), " "); strings.Contains(shown, "-32000") {
		t.Error("a window meant to show was put off the screen")
	}
}

// The login is shown in the app window of the player's profile, not in a tab of the owner's browser
// (second source of the window the owner saw in the screenshot: the login used to be opened with the default browser).
func TestLoginOpensTheAppWindowNotTheDefaultBrowser(t *testing.T) {
	s, _, fh, _ := newSvc(t)
	s.openLogin()
	if fh.started != 1 || !s.showing {
		t.Fatalf("the login window was not started through the host (%d)", fh.started)
	}
}
