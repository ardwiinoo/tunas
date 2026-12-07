package overlay

import (
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
)

// ---- a fake desktop ----

type fakeWS struct {
	wins   []WinInfo          // top of the Z order first
	titles map[uintptr]string // the titles exist in the fake desktop only to prove that nothing reads them
	cx, cy int
	idle   time.Duration
}

func (f *fakeWS) Windows() []WinInfo { return f.wins }
func (f *fakeWS) Info(h uintptr) (WinInfo, bool) {
	for _, w := range f.wins {
		if w.H == h {
			return w, true
		}
	}
	return WinInfo{}, false
}
func (f *fakeWS) Prev(h uintptr) uintptr {
	for i, w := range f.wins {
		if w.H == h && i > 0 {
			return f.wins[i-1].H
		}
	}
	return 0
}
func (f *fakeWS) At(x, y int) uintptr {
	for _, w := range f.wins {
		if w.Visible && !w.Iconic && w.Bounds.Contains(x, y) {
			return w.H
		}
	}
	return 0
}
func (f *fakeWS) Cursor() (int, int)  { return f.cx, f.cy }
func (f *fakeWS) Idle() time.Duration { return f.idle }

var waApps = config.DefaultPrivacy().Apps

func wa() WinInfo {
	return WinInfo{H: 10, Pid: 500, Exe: "WhatsApp.Root.exe", Class: "WinUIDesktopWin32WindowClass", Visible: true, Bounds: PxRect{100, 100, 1200, 800}}
}

// ---- matching ----

func TestMatchApp(t *testing.T) {
	ok := func(w WinInfo, self uint32) bool { _, m := MatchApp(waApps, w, self); return m }
	if !ok(wa(), 1) {
		t.Fatal("WhatsApp does not match")
	}
	w := wa()
	w.Exe = "whatsapp.exe"
	if !ok(w, 1) {
		t.Fatal("the name of the process is not case sensitive")
	}
	w = wa()
	w.Class = "winuidesktopwin32windowclass"
	if !ok(w, 1) {
		t.Fatal("the class is not case sensitive")
	}
	w = wa()
	w.Class = "Chrome_WidgetWin_1"
	if ok(w, 1) {
		t.Fatal("another class of the same process matched")
	}
	w = wa()
	w.Exe = "chrome.exe"
	if ok(w, 1) {
		t.Fatal("another process matched")
	}
	if ok(wa(), 500) {
		t.Fatal("a window of the agent's own process is never a target")
	}
	for name, mod := range map[string]func(*WinInfo){
		"owned":  func(w *WinInfo) { w.Owned = true },
		"tool":   func(w *WinInfo) { w.Tool = true },
		"tiny":   func(w *WinInfo) { w.Bounds = PxRect{0, 0, 50, 40} },
		"no exe": func(w *WinInfo) { w.Exe = "" },
	} {
		w = wa()
		mod(&w)
		if ok(w, 1) {
			t.Errorf("%s: matched", name)
		}
	}
	// no class given: any window of the process
	apps := []config.PrivacyApp{{Name: "Telegram", Exe: []string{"Telegram.exe"}}}
	if _, m := MatchApp(apps, WinInfo{Exe: "Telegram.exe", Class: "Qt", Visible: true, Bounds: PxRect{0, 0, 500, 500}}, 1); !m {
		t.Fatal("an app without a class matches by process")
	}
	// an empty entry matches nothing
	empty := []config.PrivacyApp{{Name: "", Exe: []string{""}}, {Name: "x"}}
	if _, m := MatchApp(empty, wa(), 1); m {
		t.Fatal("an empty entry matched")
	}
	if i, m := MatchApp(append([]config.PrivacyApp{{Name: "A", Exe: []string{"a.exe"}}}, waApps...), wa(), 1); !m || i != 1 {
		t.Fatalf("index of the app: %d %v", i, m)
	}
}

func TestCovered(t *testing.T) {
	if !Covered(wa()) {
		t.Fatal("a visible window is covered")
	}
	for name, mod := range map[string]func(*WinInfo){
		"hidden":    func(w *WinInfo) { w.Visible = false },
		"minimized": func(w *WinInfo) { w.Iconic = true },
		"cloaked":   func(w *WinInfo) { w.Cloaked = true },
		"empty":     func(w *WinInfo) { w.Bounds.W = 0 },
	} {
		w := wa()
		mod(&w)
		if Covered(w) {
			t.Errorf("%s: covered", name)
		}
	}
}

// ---- the zones ----

func zw(b PxRect, scale float64) WinInfo { return WinInfo{Bounds: b, DPIScale: scale} }

var geo = ListGeo{Left: 68, Width: 380}

func TestZoneRect(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		for _, b := range []PxRect{{100, 100, 1200, 800}, {-1920, 40, 1920, 1032}, {0, 0, 300, 200}, {5, 5, 100, 100}, {0, 0, 100, 20}, {0, 0, 400, 600}} {
			title := int(titleLogical*scale + 0.5)
			w := zw(b, scale)
			for _, zone := range []string{"all", "list", "chat"} {
				r := ZoneRect(w, zone, geo)
				if r.X < b.X || r.Y < b.Y || r.X+r.W > b.X+b.W || r.Y+r.H > b.Y+b.H || r.W < 0 || r.H < 0 {
					t.Fatalf("%v %s scale %v: %+v leaves %+v", b, zone, scale, r, b)
				}
				if b.H > title && r.Y != b.Y+min(title, b.H) {
					t.Fatalf("the title bar is covered: %+v of %+v", r, b)
				}
			}
			all, list, chat := ZoneRect(w, "all", geo), ZoneRect(w, "list", geo), ZoneRect(w, "chat", geo)
			if list.Y != all.Y || chat.H != all.H || list.X < all.X || list.X+list.W > all.X+all.W {
				t.Fatalf("zones disagree: %+v %+v %+v", list, chat, all)
			}
		}
	}
}

// The list is at an absolute place: 68 px from the left, 380 wide, times the scale of the
// window, however wide the window is.
func TestListZoneIsAbsolute(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		for _, width := range []int{900, 1400, 2400} {
			b := PxRect{50, 20, width, 900}
			r := ZoneRect(zw(b, scale), "list", geo)
			wantL, wantW := int(68*scale+0.5), int(380*scale+0.5)
			if r.X != b.X+wantL || r.W != wantW {
				t.Fatalf("scale %v width %d: list at %d width %d, want %d and %d", scale, width, r.X-b.X, r.W, wantL, wantW)
			}
			chat := ZoneRect(zw(b, scale), "chat", geo)
			if chat.X != r.X+r.W || chat.X+chat.W != b.X+b.W {
				t.Fatalf("chat does not follow the list: %+v after %+v", chat, r)
			}
		}
	}
}

func TestListZoneInANarrowWindow(t *testing.T) {
	// a window narrower than the end of the list: the list reaches the edge of the window
	r := ZoneRect(zw(PxRect{0, 0, 300, 800}, 1), "list", geo)
	if r.X != 68 || r.X+r.W != 300 {
		t.Fatalf("%+v", r)
	}
	// narrower than the rail: nothing of a list is there, so the whole window is covered
	r = ZoneRect(zw(PxRect{0, 0, 60, 800}, 1), "list", geo)
	if r.X != 0 || r.W != 60 {
		t.Fatalf("%+v", r)
	}
}

func TestZoneIsCutToTheMonitor(t *testing.T) {
	// a maximized window reaches over the border of the monitor: the curtain does not
	w := WinInfo{Bounds: PxRect{-8, -8, 1936, 1048}, DPIScale: 1, Zoomed: true, Clip: PxRect{0, 0, 1920, 1032}}
	r := ZoneRect(w, "all", geo)
	if r.X != 0 || r.X+r.W != 1920 || r.Y+r.H != 1032 {
		t.Fatalf("%+v", r)
	}
	if r := ZoneRect(WinInfo{Bounds: PxRect{3000, 0, 500, 500}, DPIScale: 1, Clip: PxRect{0, 0, 1920, 1080}}, "all", geo); !r.Empty() {
		t.Fatalf("a window off the monitor: %+v", r)
	}
}

func TestZoneOfAWindowDwmDidNotMeasure(t *testing.T) {
	w := WinInfo{Bounds: PxRect{100, 100, 1200, 800}, DPIScale: 1.5, Fallback: true}
	for _, zone := range []string{"all", "list", "chat"} {
		if r := ZoneRect(w, zone, geo); r != w.Bounds {
			t.Fatalf("%s: the whole rectangle is covered, title bar included: %+v", zone, r)
		}
	}
}

// ---- the Z order ----

func z(windows ...WinInfo) *fakeWS { return &fakeWS{wins: windows} }

func TestInsertAfter(t *testing.T) {
	win := func(h uintptr, top bool) WinInfo {
		return WinInfo{H: h, Visible: true, Topmost: top, Bounds: PxRect{0, 0, 500, 500}}
	}
	const target, curtain = 10, 99
	cases := []struct {
		name   string
		ws     *fakeWS
		after  uintptr
		noop   bool
		reason string
	}{
		{"the target is the top window", z(win(target, false), win(20, false)), InsertTop, false, "nothing in front"},
		{"another app in front", z(win(30, false), win(target, false)), 30, false, "right under that app"},
		{"two apps in front", z(win(31, false), win(30, false), win(target, false)), 30, false, "right above the target"},
		{"the curtain is there", z(win(30, false), win(curtain, false), win(target, false)), 0, true, "nothing to do"},
		{"a topmost window in front only", z(win(40, true), win(target, false)), InsertTop, false, "the top of the normal windows, under the topmost one"},
		{"topmost and normal in front", z(win(40, true), win(30, false), win(target, false)), 30, false, "under the normal window"},
		{"a topmost target", z(win(target, true), win(20, false)), InsertTopmost, false, "the curtain is topmost too"},
		{"a topmost target under another", z(win(41, true), win(target, true)), 41, false, "under that one"},
		{"the target is gone", z(win(30, false)), InsertTop, false, "nothing to follow"},
	}
	for _, c := range cases {
		after, noop := InsertAfter(c.ws, target, curtain)
		if after != c.after || noop != c.noop {
			t.Errorf("%s: after %d noop %v, want %d %v (%s)", c.name, after, noop, c.after, c.noop, c.reason)
		}
	}
	// the invariant: a window in front of the target is never put behind the curtain
	ws := z(win(30, false), win(target, false))
	after, _ := InsertAfter(ws, target, curtain)
	if after == InsertTop || after == InsertTopmost {
		t.Fatal("the curtain would go over the window in front of the target")
	}
}

// ---- the machine ----

func opts(reveal string) CurtainOpts {
	return CurtainOpts{Reveal: reveal, RevealDelay: 250 * time.Millisecond, ReblurAfter: 8 * time.Second, ReblurOnLeave: 400 * time.Millisecond, Fade: FadeFor}
}

// run feeds the machine every 50 ms: inside(t) says where the cursor is, idle(t) is the time
// since the last input.
func run(c *Curtain, from, to time.Duration, inside func(time.Duration) bool, idle func(time.Duration) time.Duration) {
	for d := from; d <= to; d += 50 * time.Millisecond {
		c.Update(t0.Add(d), inside(d), idle(d))
	}
}

func always(b bool) func(time.Duration) bool { return func(time.Duration) bool { return b } }
func fresh(time.Duration) time.Duration      { return 0 }
func sinceInput(at time.Duration) func(time.Duration) time.Duration {
	return func(d time.Duration) time.Duration { return max(d-at, 0) }
}

func TestCurtainStartsClosed(t *testing.T) {
	c := NewCurtain(opts("hover"), t0)
	if c.IsOpen() || c.Opacity(t0) != 1 || c.Fading(t0) {
		t.Fatal("a new curtain is closed from the first moment, with no fade")
	}
	c.Update(t0, false, 0)
	if c.IsOpen() {
		t.Fatal("opened with the cursor away")
	}
}

func TestHoverOpensAfterTheDelay(t *testing.T) {
	c := NewCurtain(opts("hover"), t0)
	run(c, 0, 200*time.Millisecond, always(true), fresh)
	if c.IsOpen() {
		t.Fatal("opened before reveal_delay_ms: a glance would show the chat")
	}
	run(c, 250*time.Millisecond, 300*time.Millisecond, always(true), fresh)
	if !c.IsOpen() {
		t.Fatal("did not open after the delay")
	}
}

func TestHoverGlanceStaysClosed(t *testing.T) {
	c := NewCurtain(opts("hover"), t0)
	for i := 0; i < 20; i++ { // in for 200 ms, out for 100 ms, again and again
		base := time.Duration(i) * 300 * time.Millisecond
		run(c, base, base+200*time.Millisecond, always(true), fresh)
		run(c, base+250*time.Millisecond, base+300*time.Millisecond, always(false), fresh)
		if c.IsOpen() {
			t.Fatalf("a cursor passing by opened the curtain at round %d", i)
		}
	}
}

func TestHoverClosesAfterLeaving(t *testing.T) {
	c := NewCurtain(opts("hover"), t0)
	run(c, 0, 400*time.Millisecond, always(true), fresh)
	if !c.IsOpen() {
		t.Fatal("not open")
	}
	c.Update(t0.Add(450*time.Millisecond), false, 0)
	c.Update(t0.Add(800*time.Millisecond), false, 0) // 350 ms outside
	if !c.IsOpen() {
		t.Fatal("closed before reblur_on_leave_ms")
	}
	c.Update(t0.Add(850*time.Millisecond), false, 0) // 400 ms
	if c.IsOpen() {
		t.Fatal("still open 400 ms after the cursor left")
	}
	// back in before the time ran out: stays open
	c = NewCurtain(opts("hover"), t0)
	run(c, 0, 400*time.Millisecond, always(true), fresh)
	c.Update(t0.Add(500*time.Millisecond), false, 0)
	c.Update(t0.Add(700*time.Millisecond), true, 0)
	c.Update(t0.Add(1500*time.Millisecond), true, 0)
	if !c.IsOpen() {
		t.Fatal("a cursor that came back closed the curtain")
	}
}

func TestHoverClosesWithoutInputAndNeedsInputToOpenAgain(t *testing.T) {
	c := NewCurtain(opts("hover"), t0)
	run(c, 0, 400*time.Millisecond, always(true), sinceInput(300*time.Millisecond))
	if !c.IsOpen() {
		t.Fatal("not open")
	}
	// the cursor stays, no input for 8 s
	run(c, 450*time.Millisecond, 8400*time.Millisecond, always(true), sinceInput(300*time.Millisecond))
	if c.IsOpen() {
		t.Fatal("still open after reblur_after_s without input")
	}
	// it does not open again by itself while the cursor sits there
	run(c, 8450*time.Millisecond, 20*time.Second, always(true), sinceInput(300*time.Millisecond))
	if c.IsOpen() {
		t.Fatal("it opened again with no new input")
	}
	// a move of the mouse (input) opens it after the delay
	run(c, 20050*time.Millisecond, 20500*time.Millisecond, always(true), sinceInput(20050*time.Millisecond))
	if !c.IsOpen() {
		t.Fatal("new input did not open it")
	}
}

func TestFadeTimes(t *testing.T) {
	c := NewCurtain(opts("hover"), t0)
	run(c, 0, 250*time.Millisecond, always(true), fresh)
	if !c.IsOpen() {
		t.Fatal("not open")
	}
	at := t0.Add(250 * time.Millisecond)
	if c.Opacity(at) != 1 || !c.Fading(at) {
		t.Fatalf("a fade begins at 1: %v", c.Opacity(at))
	}
	if o := c.Opacity(at.Add(60 * time.Millisecond)); o < 0.45 || o > 0.55 {
		t.Fatalf("half way: %v", o)
	}
	if c.Opacity(at.Add(120*time.Millisecond)) != 0 || c.Fading(at.Add(120*time.Millisecond)) {
		t.Fatal("the fade ends at 120 ms")
	}
	// a fade can turn around half way without a jump
	c.Update(at.Add(1*time.Hour), false, 0)
	c = NewCurtain(opts("hover"), t0)
	run(c, 0, 250*time.Millisecond, always(true), fresh)
	mid := at.Add(60 * time.Millisecond)
	before := c.Opacity(mid)
	c.Close(mid)
	if after := c.Opacity(mid); after != before {
		t.Fatalf("the opacity jumped from %v to %v", before, after)
	}
	// no animations: no fade at all
	o := opts("hover")
	o.Fade = 0
	c = NewCurtain(o, t0)
	run(c, 0, 250*time.Millisecond, always(true), fresh)
	if c.Opacity(at) != 0 || c.Fading(at) {
		t.Fatal("without animations the curtain lifts at once")
	}
}

func TestClickMode(t *testing.T) {
	c := NewCurtain(opts("click"), t0)
	run(c, 0, 3*time.Second, always(true), fresh)
	if c.IsOpen() {
		t.Fatal("click mode opened by hovering")
	}
	if !c.Click(t0.Add(3*time.Second)) || !c.IsOpen() {
		t.Fatal("a click did not open it")
	}
	if c.Click(t0.Add(4 * time.Second)) {
		t.Fatal("a click on an open curtain is not handled")
	}
	// same closing rules: out for 400 ms
	c.Update(t0.Add(5*time.Second), false, 0)
	c.Update(t0.Add(5500*time.Millisecond), false, 0)
	if c.IsOpen() {
		t.Fatal("did not close after the cursor left")
	}
	// no input for 8 s
	c.Click(t0.Add(6 * time.Second))
	c.Update(t0.Add(15*time.Second), true, 9*time.Second)
	if c.IsOpen() {
		t.Fatal("did not close without input")
	}
	// the click only counts in this mode
	h := NewCurtain(opts("hover"), t0)
	if h.Click(t0) {
		t.Fatal("hover mode handles a click")
	}
}

func TestHotkeyMode(t *testing.T) {
	c := NewCurtain(opts("hotkey"), t0)
	run(c, 0, 5*time.Second, always(true), fresh)
	if c.IsOpen() || c.Click(t0.Add(time.Second)) {
		t.Fatal("hotkey mode opens only with the hotkey")
	}
	c.Toggle(t0.Add(6 * time.Second))
	if !c.IsOpen() {
		t.Fatal("the hotkey did not open it")
	}
	// leaving the window does not close it
	c.Update(t0.Add(7*time.Second), false, 0)
	c.Update(t0.Add(9*time.Second), false, 0)
	if !c.IsOpen() {
		t.Fatal("the cursor leaving closed it")
	}
	c.Toggle(t0.Add(10 * time.Second))
	if c.IsOpen() {
		t.Fatal("the hotkey did not close it")
	}
	c.Toggle(t0.Add(11 * time.Second))
	c.Update(t0.Add(20*time.Second), true, 9*time.Second) // idle: closes
	if c.IsOpen() {
		t.Fatal("no input for reblur_after_s did not close it")
	}
	// the hotkey is for the mode hotkey only
	h := NewCurtain(opts("hover"), t0)
	h.Toggle(t0)
	if h.IsOpen() {
		t.Fatal("Toggle opened a hover curtain")
	}
}

func TestCloseAndInputRulesWithRandomWalk(t *testing.T) {
	// whatever the cursor does, the curtain is never open while the cursor has been out for
	// more than reblur_on_leave_ms or the user has been idle for reblur_after_s
	for _, reveal := range []string{"hover", "click"} {
		c := NewCurtain(opts(reveal), t0)
		inside, lastIn, outSince := false, time.Duration(0), time.Duration(0)
		seed := uint32(7)
		next := func() uint32 { seed = seed*1664525 + 1013904223; return seed >> 8 }
		for d := time.Duration(0); d < 10*time.Minute; d += 50 * time.Millisecond {
			if next()%40 == 0 {
				inside = !inside
				if !inside {
					outSince = d
				}
			}
			if inside && next()%10 == 0 {
				lastIn = d
			}
			now := t0.Add(d)
			c.Update(now, inside, d-lastIn)
			if reveal == "click" && inside && next()%60 == 0 {
				lastIn = d // a click is input
				c.Click(now)
			}
			if c.IsOpen() {
				if !inside && d-outSince > 500*time.Millisecond {
					t.Fatalf("%s: open %v after the cursor left", reveal, d-outSince)
				}
				if d-lastIn > 8*time.Second+50*time.Millisecond {
					t.Fatalf("%s: open %v without input", reveal, d-lastIn)
				}
			}
		}
	}
}

// ---- the choices of the owner ----

func TestPrefsEffective(t *testing.T) {
	base := config.DefaultPrivacy()
	var p PrivacyPrefs
	if e := p.Effective(base); e.Zone != "list" || e.Reveal != "hover" || !e.Enabled || len(e.Apps) != 1 {
		t.Fatalf("no choices: %+v", e)
	}
	off := false
	p = PrivacyPrefs{Enabled: &off, Zone: "chat", Reveal: "click"}
	e := p.Effective(base)
	if e.Enabled || e.Zone != "chat" || e.Reveal != "click" {
		t.Fatalf("%+v", e)
	}
	p = PrivacyPrefs{Zone: "diagonal", Reveal: "never"}
	if e := p.Effective(base); e.Zone != "list" || e.Reveal != "hover" {
		t.Fatalf("a bad stored value must not win: %+v", e)
	}
}

func TestPrefsApps(t *testing.T) {
	base := config.DefaultPrivacy()
	var p PrivacyPrefs
	tg := config.PrivacyApp{Name: "Telegram", Exe: []string{"Telegram.exe"}, Class: "Qt51518QWindowIcon"}
	if !p.AddApp(base.Apps, tg) {
		t.Fatal("not added")
	}
	if p.AddApp(base.Apps, tg) || p.AddApp(base.Apps, config.PrivacyApp{Name: "whatsapp", Exe: []string{"x.exe"}}) {
		t.Fatal("added a name twice")
	}
	if p.AddApp(base.Apps, config.PrivacyApp{Name: "Bad"}) {
		t.Fatal("added an entry without a process")
	}
	if got := p.ActiveApps(base); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	p.SetApp("WhatsApp", false)
	got := p.ActiveApps(base)
	if len(got) != 1 || got[0].Name != "Telegram" || p.AppOn("whatsapp") {
		t.Fatalf("switched off: %+v", got)
	}
	p.SetApp("whatsapp", true)
	if len(p.ActiveApps(base)) != 2 || len(p.Disabled) != 0 {
		t.Fatal("switched on again")
	}
	// a stored entry that is not valid is ignored
	p.Extra = append(p.Extra, config.PrivacyApp{Name: "Empty"})
	if len(p.ActiveApps(base)) != 2 {
		t.Fatal("an invalid stored entry counted")
	}
}

func TestPrefsLookAndListGeometry(t *testing.T) {
	base := config.DefaultPrivacy()
	e := PrivacyPrefs{Look: "noir", ListLeft: 80, ListWidth: 420}.Effective(base)
	if e.Look != "noir" || e.ListLeftPx != 80 || e.ListWidthPx != 420 {
		t.Fatalf("%+v", e)
	}
	// a look that does not exist, a list out of range, or one side only: the file's apply
	for _, p := range []PrivacyPrefs{{Look: "neon"}, {ListLeft: 900, ListWidth: 420}, {ListLeft: 80, ListWidth: 5000}, {ListLeft: 80}} {
		e := p.Effective(base)
		if e.Look != "aurora" || e.ListLeftPx != 68 || e.ListWidthPx != 380 {
			t.Fatalf("%+v gave %+v", p, e)
		}
	}
}

// ---- "Atur daftar chat…" ----

func TestListCalib(t *testing.T) {
	def := ListGeo{68, 380}
	c := NewListCalib(def, def, t0)
	if a := c.Key(CkRight, false, false, t0); a != CaMoved || c.Left != 72 || c.Width != 376 {
		t.Fatalf("left edge right: %+v (%v): the right edge must stay put", c.Geo(), a)
	}
	c.Key(CkLeft, true, false, t0)
	if c.Left != 52 || c.Left+c.Width != 448 {
		t.Fatalf("shift: %+v", c.Geo())
	}
	c.Key(CkTab, false, false, t0)
	c.Key(CkRight, false, true, t0)
	if c.Width != 397 || c.Left != 52 {
		t.Fatalf("right edge, ctrl: %+v", c.Geo())
	}
	if a := c.Key(CkHome, false, false, t0); a != CaMoved || c.Geo() != def {
		t.Fatalf("home: %+v", c.Geo())
	}
	if c.Key(CkEnter, false, false, t0) != CaSave || c.Key(CkEsc, false, false, t0) != CaCancel {
		t.Fatal("enter and escape")
	}
}

func TestListCalibStaysInRange(t *testing.T) {
	c := NewListCalib(ListGeo{68, 380}, ListGeo{68, 380}, t0)
	for i := 0; i < 200; i++ {
		c.Key(CkLeft, true, false, t0)
	}
	if c.Left < 1 || c.Left+c.Width != 448 {
		t.Fatalf("pushed to the left: %+v", c.Geo())
	}
	for i := 0; i < 200; i++ {
		c.Key(CkRight, true, false, t0)
	}
	if c.Width < config.ListWidthMin || c.Left > config.ListLeftMax || c.Left+c.Width != 448 {
		t.Fatalf("pushed to the right: %+v", c.Geo())
	}
	c.Key(CkTab, false, false, t0)
	for i := 0; i < 200; i++ {
		c.Key(CkRight, true, false, t0)
	}
	if c.Width != config.ListWidthMax {
		t.Fatalf("widest: %+v", c.Geo())
	}
	for i := 0; i < 200; i++ {
		c.Key(CkLeft, true, false, t0)
	}
	if c.Width != config.ListWidthMin {
		t.Fatalf("narrowest: %+v", c.Geo())
	}
	// whatever was set is a value the settings accept
	if e := (PrivacyPrefs{ListLeft: c.Left, ListWidth: c.Width}).Effective(config.DefaultPrivacy()); e.ListLeftPx != c.Left || e.ListWidthPx != c.Width {
		t.Fatalf("%+v refused", c.Geo())
	}
}

func TestListCalibGivesUpAfterAMinute(t *testing.T) {
	c := NewListCalib(ListGeo{68, 380}, ListGeo{68, 380}, t0)
	if c.Expired(t0.Add(59 * time.Second)) {
		t.Fatal("too soon")
	}
	c.Key(CkTab, false, false, t0.Add(50*time.Second))
	if c.Expired(t0.Add(100 * time.Second)) {
		t.Fatal("a key restarts the wait")
	}
	if !c.Expired(t0.Add(111 * time.Second)) {
		t.Fatal("never expires")
	}
}
