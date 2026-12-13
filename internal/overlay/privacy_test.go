package overlay

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
)

// fakePainter records what the curtains were told, and puts them into the fake desktop
// like the real windows (so that At and Prev see them).
type fakePainter struct {
	ws      *fakeWS
	next    uintptr
	live    map[uintptr]bool
	updates int
	hides   int
	last    map[uintptr]PxRect
	opacity map[uintptr]float64
	zs      []ZOrder
	arts    []Art
	moved   map[uintptr]PxRect // rects that something else moved the curtain to
}

func newPainter(ws *fakeWS) *fakePainter {
	return &fakePainter{ws: ws, next: 1000, live: map[uintptr]bool{}, last: map[uintptr]PxRect{}, opacity: map[uintptr]float64{}}
}
func (f *fakePainter) Create() uintptr { f.next++; f.live[f.next] = true; return f.next }
func (f *fakePainter) Destroy(id uintptr) {
	delete(f.live, id)
	f.dropWin(id)
}
func (f *fakePainter) dropWin(id uintptr) {
	var out []WinInfo
	for _, w := range f.ws.wins {
		if w.H != id {
			out = append(out, w)
		}
	}
	f.ws.wins = out
}
func (f *fakePainter) Update(id uintptr, r PxRect, op float64, z ZOrder, art Art) {
	f.updates++
	f.arts = append(f.arts, art)
	f.last[id], f.opacity[id] = r, op
	f.zs = append(f.zs, z)
	if z.Skip && f.has(id) {
		return
	}
	f.dropWin(id)
	cw := WinInfo{H: id, Visible: true, Topmost: z.After == InsertTopmost, Bounds: r}
	if z.After == InsertTop || z.After == InsertTopmost {
		f.ws.wins = append([]WinInfo{cw}, f.ws.wins...)
		return
	}
	for i, w := range f.ws.wins {
		if w.H == z.After {
			f.ws.wins = append(f.ws.wins[:i+1], append([]WinInfo{cw}, f.ws.wins[i+1:]...)...)
			return
		}
	}
	f.ws.wins = append(f.ws.wins, cw)
}
func (f *fakePainter) Rect(id uintptr) PxRect {
	if r, ok := f.moved[id]; ok {
		return r
	}
	return f.last[id]
}
func (f *fakePainter) has(id uintptr) bool {
	for _, w := range f.ws.wins {
		if w.H == id {
			return true
		}
	}
	return false
}
func (f *fakePainter) Hide(id uintptr) { f.hides++; f.dropWin(id) }

func newPrivacy(t *testing.T, ws *fakeWS, reveal string) (*Privacy, *fakePainter, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	pt := newPainter(ws)
	p := NewPrivacy(ws, pt, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), 1)
	base := config.DefaultPrivacy()
	base.Reveal = reveal
	base.Zone = "all" // the tests of the list zone and of the strip set their own
	p.Configure(base, PrivacyPrefs{}, false, true, t0)
	return p, pt, &logs
}

func chrome() WinInfo {
	return WinInfo{H: 30, Pid: 700, Exe: "chrome.exe", Class: "Chrome_WidgetWin_1", Visible: true, Bounds: PxRect{0, 0, 1920, 1000}}
}

func TestPrivacyCoversWhatsAppFromTheStart(t *testing.T) {
	ws := z(wa(), chrome())
	p, pt, _ := newPrivacy(t, ws, "hover")
	if p.Count() != 1 {
		t.Fatalf("%d curtains, want 1 (chrome is not a target)", p.Count())
	}
	var curtain uintptr
	for id := range pt.live {
		curtain = id
	}
	r := pt.last[curtain]
	if r.Y != 100+titleLogical || r.X != 100 || r.W != 1200 || r.H != 800-titleLogical {
		t.Fatalf("curtain at %+v", r)
	}
	if pt.opacity[curtain] != 1 {
		t.Fatalf("it begins closed, opacity %v", pt.opacity[curtain])
	}
	// the curtain is right above WhatsApp, which is the top window
	if ws.wins[0].H != curtain || ws.wins[1].H != 10 {
		t.Fatalf("order: %+v", ws.wins)
	}
}

func TestPrivacyDoesNotCoverItself(t *testing.T) {
	self := wa()
	self.Pid = 1 // the agent's own pid
	p, _, _ := newPrivacy(t, z(self), "hover")
	if p.Count() != 0 {
		t.Fatal("a window of the agent got a curtain")
	}
}

func TestPrivacyAnotherAppStaysInFront(t *testing.T) {
	ws := z(chrome(), wa())
	_, pt, _ := newPrivacy(t, ws, "hover")
	var curtain uintptr
	for id := range pt.live {
		curtain = id
	}
	got := []uintptr{ws.wins[0].H, ws.wins[1].H, ws.wins[2].H}
	if got[0] != 30 || got[1] != curtain || got[2] != 10 {
		t.Fatalf("chrome must stay in front of the curtain, the curtain right above WhatsApp: %v", got)
	}
}

func TestPrivacyZOrderFollowsTheForeground(t *testing.T) {
	ws := z(chrome(), wa())
	p, pt, _ := newPrivacy(t, ws, "hover")
	var curtain uintptr
	for id := range pt.live {
		curtain = id
	}
	// the owner clicks WhatsApp: it comes to the front, over its curtain
	ws.wins = []WinInfo{wa(), {H: curtain, Visible: true, Bounds: PxRect{100, 132, 1200, 768}}, chrome()}
	p.Event(EvForeground, 10, t0.Add(time.Second))
	if ws.wins[0].H != curtain || ws.wins[1].H != 10 {
		t.Fatalf("the curtain did not go back over WhatsApp: %+v", ws.wins)
	}
	// and nothing is done when it is where it should be
	n := pt.updates
	p.Event(EvForeground, 10, t0.Add(2*time.Second))
	if pt.updates != n {
		t.Fatal("redrew a curtain that was in place")
	}
}

func TestPrivacyHoverFlowAndHidesWhenLifted(t *testing.T) {
	ws := z(wa(), chrome())
	p, pt, _ := newPrivacy(t, ws, "hover")
	ws.cx, ws.cy = 600, 500 // over the chat
	now := t0
	for ; now.Sub(t0) < 200*time.Millisecond; now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	if pt.hides != 0 {
		t.Fatal("lifted before the delay")
	}
	for ; now.Sub(t0) < 700*time.Millisecond; now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	if pt.hides != 1 {
		t.Fatalf("the curtain was not taken away after the fade (hides %d)", pt.hides)
	}
	// the cursor leaves: the curtain comes back
	ws.cx, ws.cy = 1800, 900
	for end := now.Add(time.Second); now.Before(end); now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	var shown bool
	for id := range pt.live {
		shown = pt.opacity[id] == 1
	}
	if !shown {
		t.Fatalf("the curtain did not come back: %+v", pt.opacity)
	}
}

func TestPrivacyCursorOverAnotherWindowDoesNotLift(t *testing.T) {
	ws := z(chrome(), wa()) // chrome covers all of WhatsApp
	p, _, _ := newPrivacy(t, ws, "hover")
	ws.cx, ws.cy = 600, 500
	for now := t0; now.Sub(t0) < 3*time.Second; now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	for _, c := range p.wins {
		if c.m.IsOpen() {
			t.Fatal("the cursor was over Chrome, not WhatsApp")
		}
	}
}

func TestPrivacyHidesWithItsWindow(t *testing.T) {
	ws := z(wa())
	p, pt, _ := newPrivacy(t, ws, "hover")
	w := wa()
	w.Iconic = true
	ws.wins = []WinInfo{w}
	p.Event(EvChange, 10, t0.Add(time.Second))
	if pt.hides != 1 {
		t.Fatal("the curtain stayed over a minimized window")
	}
	w.Iconic = false
	ws.wins = []WinInfo{w}
	p.Event(EvChange, 10, t0.Add(2*time.Second))
	if pt.updates < 2 {
		t.Fatal("the curtain did not come back with its window")
	}
	// the window closes
	ws.wins = nil
	p.Event(EvGone, 10, t0.Add(3*time.Second))
	if p.Count() != 0 || len(pt.live) != 0 {
		t.Fatal("the curtain outlived its window")
	}
}

func TestPrivacyNewWindowIsCoveredAtOnce(t *testing.T) {
	ws := z(chrome())
	p, pt, _ := newPrivacy(t, ws, "hover")
	if p.Count() != 0 {
		t.Fatal("no WhatsApp yet")
	}
	ws.wins = append([]WinInfo{wa()}, ws.wins...)
	p.Event(EvShow, 10, t0.Add(time.Second))
	if p.Count() != 1 || len(pt.live) != 1 {
		t.Fatal("a new window was not covered")
	}
	// a second window of the same app (a call) gets its own curtain
	call := wa()
	call.H, call.Bounds = 11, PxRect{300, 300, 400, 600}
	ws.wins = append([]WinInfo{call}, ws.wins...)
	p.Event(EvShow, 11, t0.Add(2*time.Second))
	if p.Count() != 2 {
		t.Fatalf("a call window: %d curtains", p.Count())
	}
}

func TestPrivacyScanCatchesAMissedEvent(t *testing.T) {
	ws := z(chrome())
	p, _, _ := newPrivacy(t, ws, "hover")
	ws.wins = append([]WinInfo{wa()}, ws.wins...) // no event arrived
	p.Tick(t0.Add(time.Second))
	if p.Count() != 0 {
		t.Fatal("scanned too early")
	}
	p.Tick(t0.Add(4 * time.Second))
	if p.Count() != 1 {
		t.Fatal("the slow scan did not find the window")
	}
	var rest []WinInfo
	for _, w := range ws.wins {
		if w.H != 10 {
			rest = append(rest, w)
		}
	}
	ws.wins = rest
	p.Tick(t0.Add(8 * time.Second))
	if p.Count() != 0 {
		t.Fatal("the slow scan did not drop a window that is gone")
	}
}

func TestPrivacyPauseAndHotkey(t *testing.T) {
	ws := z(wa())
	p, pt, _ := newPrivacy(t, ws, "hover")
	if !p.Hotkey(t0) || !p.Paused() || p.Count() != 0 || len(pt.live) != 0 || p.Status() != "Tirai: dijeda" {
		t.Fatal("the hotkey did not pause (hover mode)")
	}
	p.Event(EvShow, 10, t0)
	p.Tick(t0.Add(time.Hour))
	if p.Count() != 0 {
		t.Fatal("a paused feature covered a window")
	}
	if !p.Hotkey(t0.Add(time.Second)) || p.Paused() || p.Count() != 1 || p.Status() != "Tirai: aktif, 1 jendela" {
		t.Fatalf("the hotkey did not end the pause: %q", p.Status())
	}
	// switched off in the tray
	off := false
	p.Configure(config.DefaultPrivacy(), PrivacyPrefs{Enabled: &off}, false, true, t0)
	if p.Count() != 0 || p.Status() != "Tirai: mati" {
		t.Fatal("a disabled feature covered a window")
	}
}

func TestPrivacyHotkeyModeLiftsAndCloses(t *testing.T) {
	ws := z(wa())
	p, pt, _ := newPrivacy(t, ws, "hotkey")
	if p.Hotkey(t0) {
		t.Fatal("in the mode hotkey the hotkey does not pause")
	}
	for now := t0; now.Sub(t0) < 300*time.Millisecond; now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	if pt.hides != 1 {
		t.Fatal("the hotkey did not lift the curtain")
	}
	p.Hotkey(t0.Add(time.Second))
	for _, c := range p.wins {
		if c.m.IsOpen() {
			t.Fatal("the hotkey did not close it again")
		}
	}
}

func TestPrivacyClickMode(t *testing.T) {
	ws := z(wa())
	p, pt, _ := newPrivacy(t, ws, "click")
	var id uintptr
	for k := range pt.live {
		id = k
	}
	ws.cx, ws.cy = 600, 500
	for now := t0; now.Sub(t0) < time.Second; now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	if pt.hides != 0 {
		t.Fatal("hovering lifted a click curtain")
	}
	p.Click(id, t0.Add(time.Second))
	for now := t0.Add(time.Second); now.Sub(t0) < 1300*time.Millisecond; now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	if pt.hides != 1 {
		t.Fatal("a click did not lift the curtain")
	}
}

func TestPrivacyTickRateAndQuietScreen(t *testing.T) {
	ws := z(chrome())
	p, _, _ := newPrivacy(t, ws, "hover")
	if d := p.Tick(t0); d != scanEvery {
		t.Fatalf("with nothing covered the next call is the slow scan, not %v", d)
	}
	ws = z(wa())
	p, pt, _ := newPrivacy(t, ws, "hover")
	if d := p.Tick(t0.Add(time.Millisecond)); d != pollEvery {
		t.Fatalf("a closed curtain watches the cursor every %v, not %v", pollEvery, d)
	}
	u := pt.updates
	for now := t0.Add(50 * time.Millisecond); now.Sub(t0) < 5*time.Second; now = now.Add(50 * time.Millisecond) {
		p.Tick(now)
	}
	if pt.updates != u {
		t.Fatalf("a still, closed curtain was drawn %d more times", pt.updates-u)
	}
}

// ---- privacy of the feature itself ----

func TestPrivacyLogNeverHoldsATitle(t *testing.T) {
	const title = "Ibu Sari - Pesan"
	ws := z(wa())
	ws.titles = map[uintptr]string{10: title}
	p, _, logs := newPrivacy(t, ws, "hover")
	p.Event(EvChange, 10, t0.Add(time.Second))
	p.SetPaused(true, t0.Add(2*time.Second))
	p.SetPaused(false, t0.Add(3*time.Second))
	if logs.Len() == 0 {
		t.Fatal("nothing was logged: the test proves nothing")
	}
	if strings.Contains(logs.String(), title) || strings.Contains(strings.ToLower(logs.String()), "title") {
		t.Fatalf("the log holds a window title: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "WhatsApp.Root.exe") || !strings.Contains(logs.String(), "WinUIDesktopWin32WindowClass") {
		t.Fatalf("the log should name the process and class: %s", logs.String())
	}
}

func TestSourceNeverReadsTitlesNorHidesFromCapture(t *testing.T) {
	// The curtain must show on a shared screen, so the agent never sets the display affinity
	// of a window, and it never reads a window title (it holds the name of a contact).
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no source files found")
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"SetWindowDisplayAffinity", "GetWindowText", "InternalGetWindowText", "DefWindowProcW\").Call(h, WM_GETTEXT", "WM_GETTEXT"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s uses %s", f, bad)
			}
		}
	}
}

// ---- the tray menu ----

func TestPrivacySubmenu(t *testing.T) {
	m := PrivacyMenu{Show: true, Enabled: true, Zone: "list", Reveal: "click", Status: "Tirai: aktif, 1 jendela",
		Apps: []PrivacyAppItem{{Name: "WhatsApp", On: true}, {Name: "Telegram", On: false}}}
	info := MenuInfo{CharacterShown: true, Privacy: m}
	var sub []MenuItem
	for _, it := range TrayMenu(info) {
		if it.Text == "Privasi" {
			sub = it.Sub
		}
	}
	if len(sub) == 0 {
		t.Fatal("no Privasi submenu in the tray menu")
	}
	for _, it := range QuickMenu(info) {
		if it.Text == "Privasi" {
			t.Fatal("the quick menu of the character holds the privacy submenu")
		}
	}
	flat := map[string]MenuItem{}
	var walk func([]MenuItem)
	walk = func(items []MenuItem) {
		for _, it := range items {
			flat[it.Text] = it
			walk(it.Sub)
		}
	}
	walk(sub)
	for _, want := range []string{"Tirai aktif", "Matikan tirai sampai saya nyalakan lagi", "Tambahkan aplikasi di depan (3 detik)", "Atur daftar chat…", "Gaya", "Tampilan", "Aurora", "Mono", "Noir", "Frost (kaca buram)", "Zona", "Cara membuka", "Aplikasi"} {
		if _, ok := flat[want]; !ok {
			t.Errorf("missing %q", want)
		}
	}
	if !flat["Tirai aktif"].Checked || !flat["Daftar chat saja"].Checked || flat["Seluruh jendela"].Checked || !flat["Klik tirai"].Checked {
		t.Fatal("the checks do not show the settings")
	}
	if !flat["WhatsApp"].Checked || flat["Telegram"].Checked || flat["WhatsApp"].ID != CmdPrivApp0 || flat["Telegram"].ID != CmdPrivApp0+1 {
		t.Fatalf("apps: %+v %+v", flat["WhatsApp"], flat["Telegram"])
	}
	if flat["Tirai: aktif, 1 jendela"].ID != 0 || !flat["Tirai: aktif, 1 jendela"].Grayed {
		t.Fatal("the status line is not a command")
	}
	if (MenuInfo{CharacterShown: true}).Privacy.Show {
		t.Fatal("shown without the curtain")
	}
	for _, it := range TrayMenu(MenuInfo{CharacterShown: true}) {
		if it.Text == "Privasi" {
			t.Fatal("the submenu appears while there is no curtain")
		}
	}
	// a broken hotkey is said, an empty list too
	b := privacyItems(PrivacyMenu{Show: true, HotkeyBroken: true})
	last := b[len(b)-1]
	if !last.Grayed || last.ID != 0 {
		t.Fatalf("the broken hotkey is not told: %+v", last)
	}
}

func TestPrivacyCommandIDsAreUnique(t *testing.T) {
	seen := map[int]string{}
	var walk func([]MenuItem)
	walk = func(items []MenuItem) {
		for _, it := range items {
			if it.ID != 0 {
				if prev, dup := seen[it.ID]; dup {
					t.Errorf("id %d is %q and %q", it.ID, prev, it.Text)
				}
				seen[it.ID] = it.Text
			}
			walk(it.Sub)
		}
	}
	walk(TrayMenu(MenuInfo{CharacterShown: true, FocusRunning: true, GameOn: true, DNDUntil: "10:00", AutostartAvail: true,
		Privacy: PrivacyMenu{Show: true, Apps: []PrivacyAppItem{{Name: "a"}, {Name: "b"}}}}))
	if CmdPrivApp0 <= CmdQuit {
		t.Fatal("the app commands run into the fixed ones")
	}
}

func TestMusicSubmenu(t *testing.T) {
	has := func(items []MenuItem, id int) MenuItem {
		for _, it := range items {
			if it.ID == id {
				return it
			}
		}
		t.Fatalf("no item %d", id)
		return MenuItem{}
	}
	closed := musicItems(MusicMenu{Show: true, Status: "Musik: mati"})
	if has(closed, CmdMusicConnect).Grayed || !has(closed, CmdMusicToggle).Grayed || !has(closed, CmdMusicClose).Grayed {
		t.Fatal("closed: connect on, controls off")
	}
	ready := musicItems(MusicMenu{Show: true, Running: true, Ready: true})
	if !has(ready, CmdMusicConnect).Grayed || has(ready, CmdMusicToggle).Grayed || has(ready, CmdMusicContinue).Grayed {
		t.Fatal("ready: controls on")
	}
	login := musicItems(MusicMenu{Show: true, Running: true, NeedLogin: true})
	if it := has(login, CmdMusicConnect); it.Grayed || it.Text != "Masuk Spotify…" {
		t.Fatalf("%+v", it)
	}
	var in []MenuItem
	for _, it := range TrayMenu(MenuInfo{CharacterShown: true, Music: MusicMenu{Show: true}}) {
		if it.Text == "Musik" {
			in = it.Sub
		}
	}
	if len(in) == 0 {
		t.Fatal("no Musik submenu")
	}
	for _, it := range TrayMenu(MenuInfo{CharacterShown: true}) {
		if it.Text == "Musik" {
			t.Fatal("Musik shown without a player")
		}
	}
}
