package overlay

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
)

// "Gerbang ukuran" (PRD Fase 21): the curtain follows the size and place of its window
// without a gap, with events that come late, in the wrong order or not at all.

// rig is WhatsApp on a fake desktop with one curtain and a clock of its own.
type rig struct {
	t    *testing.T
	ws   *fakeWS
	pt   *fakePainter
	p    *Privacy
	logs *bytes.Buffer
	now  time.Time
	cur  uintptr
}

func newRig(t *testing.T, mod func(*config.AgentPrivacy), anim bool) *rig {
	t.Helper()
	w := wa()
	w.Clip = PxRect{0, 0, 1920, 1080}
	w.DPIScale = 1
	ws := z(w)
	ws.titles = map[uintptr]string{10: "Budi Santoso - gitlab.example/secret"}
	var logs bytes.Buffer
	pt := newPainter(ws)
	p := NewPrivacy(ws, pt, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), 1)
	base := config.DefaultPrivacy()
	base.Zone, base.Reveal = "all", "hotkey" // the cursor of the test does not lift anything
	if mod != nil {
		mod(&base)
	}
	p.Configure(base, PrivacyPrefs{}, false, anim, t0)
	r := &rig{t: t, ws: ws, pt: pt, p: p, logs: &logs, now: t0}
	for id := range pt.live {
		r.cur = id
	}
	return r
}

// win changes the window of WhatsApp in the fake desktop (no event is sent).
func (r *rig) win(mod func(*WinInfo)) {
	for i := range r.ws.wins {
		if r.ws.wins[i].H == 10 {
			mod(&r.ws.wins[i])
		}
	}
}

func (r *rig) zone() PxRect {
	w, _ := r.ws.Info(10)
	eff := r.p.Settings()
	return ZoneRect(w, eff.Zone, geoOf(eff))
}

// run lets time pass, calling Tick when it asked to be called (and every `step` at most).
func (r *rig) run(d, step time.Duration) {
	end := r.now.Add(d)
	for r.now.Before(end) {
		next := r.p.Tick(r.now)
		r.now = r.now.Add(min(next, step))
	}
}

func (r *rig) shown() PxRect { return r.pt.last[r.cur] }
func (r *rig) art() Art      { return r.pt.arts[len(r.pt.arts)-1] }

func (r *rig) covers() bool {
	z, s := r.zone(), r.shown()
	return s.X <= z.X && s.Y <= z.Y && s.X+s.W >= z.X+z.W && s.Y+s.H >= z.Y+z.H
}

func (r *rig) settled() {
	r.t.Helper()
	if r.shown() != r.zone() || r.art().Plain {
		r.t.Fatalf("not settled: curtain %+v (plain %v), zone %+v", r.shown(), r.art().Plain, r.zone())
	}
}

func TestFollowDragWithAllTheEvents(t *testing.T) {
	r := newRig(t, nil, true)
	r.p.Event(EvMoveStart, 10, r.now)
	for i := 0; i < 100; i++ {
		r.win(func(w *WinInfo) { w.Bounds.W += 7; w.Bounds.H += 3 })
		r.now = r.now.Add(8 * time.Millisecond)
		r.p.Event(EvChange, 10, r.now)
		if !r.covers() && i > 0 {
			// a drawing may be held back to 60 a second; the next tick catches up within 16 ms
			r.p.Tick(r.now.Add(frameEvery))
		}
		if !r.art().Plain {
			t.Fatalf("step %d: the full frost is drawn while the window is being dragged", i)
		}
	}
	r.p.Event(EvMoveEnd, 10, r.now)
	r.run(100*time.Millisecond, 10*time.Millisecond)
	if !r.art().Plain {
		t.Fatal("the full frost came before 150 ms")
	}
	r.run(100*time.Millisecond, 10*time.Millisecond)
	r.settled()
}

func TestFollowWithTheMoveEndMissing(t *testing.T) {
	r := newRig(t, nil, true)
	r.p.Event(EvMoveStart, 10, r.now)
	for i := 0; i < 20; i++ {
		r.win(func(w *WinInfo) { w.Bounds.W += 11 })
		r.now = r.now.Add(16 * time.Millisecond)
		r.p.Event(EvChange, 10, r.now)
	}
	// MOVESIZEEND never comes. The curtain is plain (and wide), never short, and the frost
	// comes in the end
	r.run(time.Second, 16*time.Millisecond)
	if !r.covers() {
		t.Fatal("a gap while waiting for the end")
	}
	r.run(moveStuck+time.Second, 50*time.Millisecond)
	r.settled()
}

func TestFollowWithTheMoveStartMissing(t *testing.T) {
	r := newRig(t, nil, true)
	for i := 0; i < 30; i++ {
		r.win(func(w *WinInfo) { w.Bounds.X += 9; w.Bounds.W -= 4 })
		r.now = r.now.Add(10 * time.Millisecond)
		r.p.Event(EvChange, 10, r.now)
		if !r.covers() {
			t.Fatalf("step %d: gap", i)
		}
	}
	r.p.Event(EvMoveEnd, 10, r.now) // an end without a start
	r.run(300*time.Millisecond, 10*time.Millisecond)
	r.settled()
}

func TestFollowWithNoEventAtAll(t *testing.T) {
	r := newRig(t, nil, true)
	r.win(func(w *WinInfo) { w.Bounds = PxRect{300, 200, 900, 700} })
	// nothing told the curtain: the timer alone puts it right, within one scan of the polling
	r.run(500*time.Millisecond, 10*time.Millisecond)
	if !r.covers() {
		t.Fatal("the curtain never followed")
	}
	r.run(300*time.Millisecond, 10*time.Millisecond)
	r.settled()
}

func TestFollowAtMostSixtyDrawingsASecond(t *testing.T) {
	r := newRig(t, nil, true)
	r.p.Event(EvMoveStart, 10, r.now)
	before := r.pt.updates
	for i := 0; i < 1000; i++ { // an event every millisecond, a mouse that is far too fast
		r.win(func(w *WinInfo) { w.Bounds.W++ })
		r.now = r.now.Add(time.Millisecond)
		r.p.Event(EvChange, 10, r.now)
		if i%16 == 0 {
			r.p.Tick(r.now)
		}
	}
	if n := r.pt.updates - before; n > 64 {
		t.Fatalf("%d drawings in one second", n)
	}
	r.p.Event(EvMoveEnd, 10, r.now)
	r.run(400*time.Millisecond, 10*time.Millisecond)
	r.settled()
}

func TestFollowTwoHundredQuickResizesEndAtTheFinalSize(t *testing.T) {
	r := newRig(t, nil, true)
	r.p.Event(EvMoveStart, 10, r.now)
	for i := 0; i < 200; i++ {
		r.win(func(w *WinInfo) { w.Bounds.W = 400 + (i*37)%900; w.Bounds.H = 300 + (i*53)%600 })
		r.now = r.now.Add(time.Duration(1+i%7) * time.Millisecond)
		if i%3 != 0 { // some events are lost
			r.p.Event(EvChange, 10, r.now)
		}
	}
	r.p.Event(EvMoveEnd, 10, r.now)
	r.run(500*time.Millisecond, 10*time.Millisecond)
	r.settled()
}

func TestFollowPlainIsWiderThanTheZoneByAtMostTwelve(t *testing.T) {
	r := newRig(t, nil, true)
	r.win(func(w *WinInfo) { w.Bounds.W += 40 })
	r.p.Event(EvChange, 10, r.now)
	z, s := r.zone(), r.shown()
	if !r.art().Plain || !r.covers() {
		t.Fatalf("plain %v, covers %v", r.art().Plain, r.covers())
	}
	if z.X-s.X > widenBy || z.Y-s.Y > widenBy || s.X+s.W-z.X-z.W > widenBy || s.Y+s.H-z.Y-z.H > widenBy {
		t.Fatalf("%+v is wider than %+v by more than %d", s, z, widenBy)
	}
	if r.art().Round != [4]bool{} {
		t.Fatal("rounded corners on a plain curtain")
	}
}

func TestFollowMaximizeAndRestore(t *testing.T) {
	r := newRig(t, nil, true)
	orig := r.ws.wins[0].Bounds
	r.win(func(w *WinInfo) {
		w.Zoomed, w.Bounds, w.Clip = true, PxRect{-8, -8, 1936, 1048}, PxRect{0, 0, 1920, 1032}
	})
	r.p.Event(EvChange, 10, r.now)
	r.run(400*time.Millisecond, 10*time.Millisecond)
	r.settled()
	if s := r.shown(); s.X < 0 || s.Y < 0 || s.X+s.W > 1920 || s.Y+s.H > 1032 {
		t.Fatalf("the curtain reaches over the edge of the monitor: %+v", s)
	}
	if r.art().Round != [4]bool{} {
		t.Fatal("rounded corners on a maximized window")
	}
	r.win(func(w *WinInfo) { w.Zoomed, w.Bounds, w.Clip = false, orig, PxRect{0, 0, 1920, 1080} })
	r.p.Event(EvChange, 10, r.now)
	r.run(400*time.Millisecond, 10*time.Millisecond)
	r.settled()
}

func TestFollowSnapAndFullScreen(t *testing.T) {
	r := newRig(t, nil, true)
	for _, b := range []PxRect{{0, 0, 960, 1032}, {960, 0, 960, 1032}, {0, 0, 1920, 1080}, {0, 0, 640, 520}} {
		r.win(func(w *WinInfo) { w.Bounds = b })
		r.p.Event(EvChange, 10, r.now) // a snap sends one event, a full-screen window a few
		r.run(400*time.Millisecond, 10*time.Millisecond)
		r.settled()
		if !(PxRect{0, 0, 1920, 1080}).Contains(r.shown().X+r.shown().W-1, r.shown().Y+r.shown().H-1) {
			t.Fatalf("%+v is off the monitor", r.shown())
		}
	}
}

func TestFollowMovesToAnotherMonitorWithAnotherScale(t *testing.T) {
	r := newRig(t, func(c *config.AgentPrivacy) { c.Zone = "list" }, true)
	left := r.zone()
	r.win(func(w *WinInfo) {
		w.Bounds = PxRect{2000, 100, 1800, 1200}
		w.DPIScale = 1.5
		w.Clip = PxRect{1920, 0, 2880, 1620}
	})
	r.p.Event(EvChange, 10, r.now)
	r.run(400*time.Millisecond, 10*time.Millisecond)
	r.settled()
	if r.shown().W != 570 || r.shown().X != 2000+102 {
		t.Fatalf("the list at 150%%: %+v (was %+v at 100%%)", r.shown(), left)
	}
}

func TestFollowLostEventsAreRescuedByTheCheck(t *testing.T) {
	r := newRig(t, nil, true)
	r.run(time.Second, 50*time.Millisecond)
	// something else moves the curtain window: no event of the target says so
	r.pt.moved = map[uintptr]PxRect{r.cur: {r.shown().X + 40, r.shown().Y + 10, r.shown().W - 30, r.shown().H}}
	before := r.pt.updates
	r.run(coverEvery+100*time.Millisecond, 50*time.Millisecond)
	if r.pt.updates == before {
		t.Fatal("the curtain was not drawn again")
	}
	delete(r.pt.moved, r.cur)
	out := r.logs.String()
	if !strings.Contains(out, "curtain drift corrected") || !strings.Contains(out, "dw=-30") {
		t.Fatalf("no line about the drift: %s", out)
	}
	if strings.Contains(out, "Budi") || strings.Contains(out, "gitlab") {
		t.Fatalf("a title is in the log: %s", out)
	}
}

func TestFollowTheCheckLeavesAGoodCurtainAlone(t *testing.T) {
	r := newRig(t, nil, true)
	r.run(time.Second, 50*time.Millisecond)
	before := r.pt.updates
	r.run(5*time.Second, 50*time.Millisecond)
	if r.pt.updates != before {
		t.Fatalf("%d drawings while nothing changed", r.pt.updates-before)
	}
	if strings.Contains(r.logs.String(), "drift") {
		t.Fatal("a drift where there was none")
	}
}

func TestFollowWhenDwmDoesNotAnswer(t *testing.T) {
	r := newRig(t, func(c *config.AgentPrivacy) { c.Zone = "list" }, true)
	r.win(func(w *WinInfo) { w.Fallback = true; w.Bounds = PxRect{92, 100, 1216, 808} })
	r.p.Event(EvChange, 10, r.now)
	r.run(400*time.Millisecond, 10*time.Millisecond)
	if s := r.shown(); s != (PxRect{92, 100, 1216, 808}) {
		t.Fatalf("without a frame from DWM the whole rectangle is covered, got %+v", s)
	}
}

func TestFollowHidesWhileMinimizedAndComesBack(t *testing.T) {
	r := newRig(t, nil, true)
	r.win(func(w *WinInfo) { w.Iconic = true })
	r.p.Event(EvChange, 10, r.now)
	if r.pt.hides == 0 {
		t.Fatal("not hidden")
	}
	r.win(func(w *WinInfo) { w.Iconic = false; w.Bounds.W = 1000 })
	r.p.Event(EvChange, 10, r.now)
	r.run(400*time.Millisecond, 10*time.Millisecond)
	r.settled()
}

// ---- the strip ----

func bandRig(t *testing.T, anim bool) *rig {
	return newRig(t, func(c *config.AgentPrivacy) { c.Zone, c.Reveal = "list", "hover" }, anim)
}

// hover puts the cursor at y in the list and waits for the strip to open.
func (r *rig) hover(y int) {
	r.ws.cx, r.ws.cy = 300, y
	r.run(600*time.Millisecond, 10*time.Millisecond)
}

func TestBandOpensUnderTheCursorAndTheCurtainStays(t *testing.T) {
	r := bandRig(t, true)
	r.hover(400)
	a := r.art()
	zone := r.zone()
	if r.pt.opacity[r.cur] != 1 {
		t.Fatal("the curtain lifted: it should stay, with a strip opened in it")
	}
	if a.Band.Depth != 1 || a.Band.Bottom-a.Band.Top != 76 {
		t.Fatalf("%+v", a.Band)
	}
	if mid := zone.Y + (a.Band.Top+a.Band.Bottom)/2; mid != 400 {
		t.Fatalf("the strip is centred at %d, the cursor is at 400", mid)
	}
	if a.Band.Feather != 10 {
		t.Fatalf("feather %d", a.Band.Feather)
	}
}

func TestBandScalesWithTheScreen(t *testing.T) {
	r := bandRig(t, true)
	r.win(func(w *WinInfo) { w.DPIScale = 2 })
	r.hover(600)
	if a := r.art(); a.Band.Bottom-a.Band.Top != 152 || a.Band.Feather != 20 {
		t.Fatalf("%+v", a.Band)
	}
}

func TestBandStopsAtTheEdgesOfTheList(t *testing.T) {
	r := bandRig(t, true)
	zone := r.zone()
	r.hover(zone.Y + 5)
	if a := r.art(); a.Band.Top != 0 || a.Band.Bottom != 76 {
		t.Fatalf("at the top: %+v", a.Band)
	}
	r.hover(zone.Y + zone.H - 3)
	if a := r.art(); a.Band.Bottom != zone.H || a.Band.Top != zone.H-76 {
		t.Fatalf("at the bottom: %+v (list %d tall)", a.Band, zone.H)
	}
}

func TestBandSlidesAtMostThirtyTimesASecondAndStops(t *testing.T) {
	r := bandRig(t, true)
	r.hover(300)
	zone := r.zone()
	r.ws.cy = 700
	before := r.pt.updates
	var tops []int
	for i := 0; i < 100; i++ { // one second at 10 ms
		r.run(10*time.Millisecond, 10*time.Millisecond)
		tops = append(tops, r.art().Band.Top)
	}
	if n := r.pt.updates - before; n > 31 {
		t.Fatalf("%d drawings in one second", n)
	}
	for i := 1; i < len(tops); i++ {
		if tops[i] < tops[i-1] {
			t.Fatal("the strip went back")
		}
	}
	if want := 700 - zone.Y - 38; tops[len(tops)-1] != want {
		t.Fatalf("arrived at %d, want %d", tops[len(tops)-1], want)
	}
	if tops[0] == tops[len(tops)-1] || tops[1]-tops[0] > 400 {
		t.Fatalf("it did not slide: %v", tops[:5])
	}
	// arrived: nothing is drawn any more
	before = r.pt.updates
	r.run(2*time.Second, 10*time.Millisecond)
	if r.pt.updates != before {
		t.Fatalf("%d drawings after it arrived", r.pt.updates-before)
	}
}

func TestBandJumpsWhenAnimationsAreOff(t *testing.T) {
	r := bandRig(t, false)
	r.hover(300)
	r.ws.cy = 700
	before := r.pt.updates
	r.run(300*time.Millisecond, 10*time.Millisecond)
	if n := r.pt.updates - before; n != 1 {
		t.Fatalf("%d drawings, want 1", n)
	}
	if mid := r.zone().Y + (r.art().Band.Top+r.art().Band.Bottom)/2; mid != 700 {
		t.Fatalf("at %d", mid)
	}
}

func TestBandClosesWhenTheCursorLeaves(t *testing.T) {
	r := bandRig(t, true)
	r.hover(300)
	r.ws.cx = 1250 // out of the list, in the chat
	r.run(time.Second, 10*time.Millisecond)
	if a := r.art(); a.Band != (BandArt{}) {
		t.Fatalf("the strip is still there: %+v", a.Band)
	}
	if r.pt.opacity[r.cur] != 1 {
		t.Fatal("the curtain is not whole")
	}
	// it opens again where the cursor is, not where it was
	r.ws.cx, r.ws.cy = 300, 800
	r.run(700*time.Millisecond, 10*time.Millisecond)
	if mid := r.zone().Y + (r.art().Band.Top+r.art().Band.Bottom)/2; mid != 800 {
		t.Fatalf("at %d", mid)
	}
}

func TestBandStepDoesNotAllocate(t *testing.T) {
	var b Band
	b.Aim(100)
	now := t0
	n := testing.AllocsPerRun(100, func() {
		now = now.Add(40 * time.Millisecond)
		b.Aim(float64(int(now.UnixMilli()) % 700))
		b.Step(now, true)
		b.Rows(100, 800, 76)
	})
	if n != 0 {
		t.Fatalf("%v allocations", n)
	}
}

func TestBandOnlyInTheListZoneAndTheHoverMode(t *testing.T) {
	for _, c := range []struct{ zone, reveal string }{{"all", "hover"}, {"chat", "hover"}, {"list", "click"}, {"list", "hotkey"}} {
		if bandMode(config.AgentPrivacy{Zone: c.zone, Reveal: c.reveal}) {
			t.Errorf("%s/%s has a strip", c.zone, c.reveal)
		}
	}
	if !bandMode(config.AgentPrivacy{Zone: "list", Reveal: "hover"}) {
		t.Error("list/hover has none")
	}
}

func TestBandRowsStayInsideTheList(t *testing.T) {
	var b Band
	for _, y := range []float64{-500, 0, 99, 100, 450, 899, 900, 5000} {
		b.Aim(y)
		b.Step(t0.Add(time.Hour*time.Duration(y+1000)), false)
		top, bottom := b.Rows(100, 800, 76)
		if top < 0 || bottom > 800 || bottom-top != 76 {
			t.Fatalf("y=%v: %d..%d", y, top, bottom)
		}
	}
	if top, bottom := b.Rows(0, 50, 76); top != 0 || bottom != 50 {
		t.Fatalf("a list shorter than the strip: %d..%d", top, bottom)
	}
}

// ---- what the feature must never do ----

func TestPrivacyLogsNeverHoldATitle(t *testing.T) {
	r := bandRig(t, true)
	r.hover(300)
	r.win(func(w *WinInfo) { w.Bounds.W += 30 })
	r.run(time.Second, 20*time.Millisecond)
	out := r.logs.String()
	for _, bad := range []string{"Budi", "gitlab", "secret", "title"} {
		if strings.Contains(out, bad) {
			t.Fatalf("the log has %q: %s", bad, out)
		}
	}
	if !strings.Contains(out, "WhatsApp.Root.exe") || !strings.Contains(out, "WinUIDesktopWin32WindowClass") {
		t.Fatalf("the log should name the process and the class: %s", out)
	}
}
