package overlay

import (
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
)

// Privacy runs the curtains (PRD Fase 21): it finds the windows to cover, keeps one curtain
// for each and tells the Painter where to put it. It knows nothing of Win32: the windows of
// other apps come through WindowSystem and the curtains are drawn by a Painter, so the
// whole flow is tested with fakes. It is used from one thread (the one of the overlay).
type Privacy struct {
	WS   WindowSystem
	P    Painter
	Log  *slog.Logger
	Self uint32 // the process id of the agent: its own windows are never covered

	base       config.AgentPrivacy
	prefs      PrivacyPrefs
	animations bool
	paused     bool
	apps       []config.PrivacyApp
	opts       CurtainOpts

	wins     map[uintptr]*curtainWin // by target window
	byCurt   map[uintptr]*curtainWin // by curtain window
	lastScan time.Time
}

// Painter draws the curtain windows (the Windows one is in curtain_windows.go).
type Painter interface {
	// Create makes a curtain window (hidden) and returns its handle.
	Create() uintptr
	Destroy(id uintptr)
	// Update puts the curtain at r (device px), draws it (again when the size changed)
	// at the opacity 0..1, sets its place in the Z order unless z.Skip, and shows it.
	Update(id uintptr, r PxRect, opacity float64, z ZOrder)
	Hide(id uintptr)
}

// ZOrder is where to put a curtain: after the window After (see InsertAfter), or leave it.
type ZOrder struct {
	After uintptr
	Skip  bool
}

type curtainWin struct {
	target uintptr
	id     uintptr
	app    config.PrivacyApp
	m      *Curtain
	shown  bool
	zone   PxRect
	lastZ  PxRect // what was drawn last
	lastOp float64
}

// Event is what the desktop reported about a window.
type Event int

// The events the curtains care about.
const (
	EvShow       Event = iota // a window was shown or created
	EvGone                    // a window was hidden or destroyed
	EvChange                  // moved, resized, minimized, restored
	EvForeground              // another window came to the front: the Z order changed
)

// NewPrivacy makes the curtains; call Configure before use.
func NewPrivacy(ws WindowSystem, p Painter, log *slog.Logger, self uint32) *Privacy {
	return &Privacy{WS: ws, P: p, Log: log, Self: self, wins: map[uintptr]*curtainWin{}, byCurt: map[uintptr]*curtainWin{}}
}

// Configure takes the settings (the file, the owner's choices, the pause) and starts over
// with every curtain closed. Curtains that no longer belong are removed.
func (p *Privacy) Configure(base config.AgentPrivacy, prefs PrivacyPrefs, paused, animations bool, now time.Time) {
	p.base, p.prefs, p.paused, p.animations = base, prefs, paused, animations
	eff := prefs.Effective(base)
	p.apps = prefs.ActiveApps(base)
	p.opts = OptsFrom(eff, animations)
	p.opts.Reveal = eff.Reveal
	for _, w := range p.wins {
		p.remove(w)
	}
	p.lastScan = time.Time{}
	if p.Active() {
		p.Scan(now)
	}
}

// Settings are the effective ones (the file with the choices of the owner on top).
func (p *Privacy) Settings() config.AgentPrivacy { return p.prefs.Effective(p.base) }

// Active says that curtains are being kept: switched on and not paused.
func (p *Privacy) Active() bool { return p.Settings().Enabled && !p.paused }

// Tracks says whether a window has a curtain.
func (p *Privacy) Tracks(h uintptr) bool { _, ok := p.wins[h]; return ok }

// Count is the number of windows that have a curtain.
func (p *Privacy) Count() int { return len(p.wins) }

// Paused reports the pause.
func (p *Privacy) Paused() bool { return p.paused }

func (p *Privacy) remove(w *curtainWin) {
	p.P.Destroy(w.id)
	delete(p.wins, w.target)
	delete(p.byCurt, w.id)
}

// Scan looks at every window and gives a curtain to those that match and takes it from
// those that no longer do. It runs at the start, now and then (a hook can be missed) and
// when the settings change.
func (p *Privacy) Scan(now time.Time) {
	p.lastScan = now
	if !p.Active() {
		return
	}
	seen := map[uintptr]bool{}
	for _, w := range p.WS.Windows() {
		if app, ok := MatchApp(p.apps, w, p.Self); ok {
			seen[w.H] = true
			p.ensure(w, p.apps[app], now)
		}
	}
	for t, c := range p.wins {
		if !seen[t] {
			p.remove(c)
		}
	}
	p.layoutAll(now)
}

func (p *Privacy) ensure(w WinInfo, app config.PrivacyApp, now time.Time) {
	if _, ok := p.wins[w.H]; ok {
		return
	}
	id := p.P.Create()
	if id == 0 {
		return
	}
	c := &curtainWin{target: w.H, id: id, app: app, m: NewCurtain(p.opts, now)}
	p.wins[w.H], p.byCurt[id] = c, c
	if p.Log != nil { // the process and the class only: a window title holds the name of a contact
		p.Log.Info("privacy curtain on", "app", app.Name, "exe", w.Exe, "class", w.Class)
	}
}

// Event handles what the desktop reported about the window h.
func (p *Privacy) Event(ev Event, h uintptr, now time.Time) {
	if !p.Active() {
		return
	}
	switch ev {
	case EvShow:
		if _, tracked := p.wins[h]; tracked {
			p.layout(p.wins[h], now)
			return
		}
		if w, ok := p.WS.Info(h); ok {
			if app, ok := MatchApp(p.apps, w, p.Self); ok {
				p.ensure(w, p.apps[app], now)
				p.layout(p.wins[h], now)
			}
		}
	case EvGone:
		if c, ok := p.wins[h]; ok {
			if w, alive := p.WS.Info(h); alive && Covered(w) {
				p.layout(c, now) // hidden helper of the same window: it is still there
				return
			}
			p.remove(c)
		}
	case EvChange:
		if c, ok := p.wins[h]; ok {
			p.layout(c, now)
		}
	case EvForeground:
		p.layoutAll(now) // the Z order changed: every curtain must stay directly above its window
	}
}

// layoutAll places the curtains in a steady order (the same every time).
func (p *Privacy) layoutAll(now time.Time) {
	ts := make([]uintptr, 0, len(p.wins))
	for t := range p.wins {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	for _, t := range ts {
		p.layout(p.wins[t], now)
	}
}

// layout puts one curtain where its window is: hidden when the window cannot be seen.
func (p *Privacy) layout(c *curtainWin, now time.Time) {
	w, ok := p.WS.Info(c.target)
	if !ok || !Covered(w) {
		if c.shown {
			p.P.Hide(c.id)
			c.shown = false
		}
		c.m.Close(now) // when the window comes back it is covered again
		return
	}
	eff := p.Settings()
	c.zone = ZoneRect(w.Bounds, eff.Zone, eff.ListWidthFrac, w.DPIScale)
	op := c.m.Opacity(now)
	if op <= 0 && !c.m.Fading(now) {
		if c.shown { // lifted: out of the way, so that clicks reach the window
			p.P.Hide(c.id)
			c.shown = false
		}
		return
	}
	after, noop := InsertAfter(p.WS, c.target, c.id)
	if c.shown && noop && c.zone == c.lastZ && op == c.lastOp {
		return // nothing changed: the screen is not touched
	}
	p.P.Update(c.id, c.zone, op, ZOrder{After: after, Skip: noop})
	c.shown, c.lastZ, c.lastOp = true, c.zone, op
}

// Tick moves the machines on: the cursor, the idle time. It also scans now and then.
// It returns when it wants to be called again.
func (p *Privacy) Tick(now time.Time) time.Duration {
	if !p.Active() {
		return scanEvery
	}
	if now.Sub(p.lastScan) >= scanEvery {
		p.Scan(now)
	}
	cx, cy := p.WS.Cursor()
	idle := p.WS.Idle()
	next := scanEvery
	for _, c := range p.wins {
		w, ok := p.WS.Info(c.target)
		if !ok || !Covered(w) {
			continue
		}
		at := p.WS.At(cx, cy)
		inside := c.zone.Contains(cx, cy) && (at == c.target || at == c.id)
		c.m.Update(now, inside, idle)
		p.layout(c, now)
		if c.m.Fading(now) || !c.m.IsOpen() {
			next = min(next, pollEvery)
		} else {
			next = min(next, openEvery)
		}
	}
	return next
}

// Polling rates: 20 a second while a covered window is closed (the cursor is watched), less
// while one is open, and the slow scan when no window is covered.
const (
	pollEvery = 50 * time.Millisecond
	openEvery = 250 * time.Millisecond
	scanEvery = 3 * time.Second
)

// Click is a click on a curtain window (the mode click lifts the curtain).
func (p *Privacy) Click(curtain uintptr, now time.Time) {
	if c, ok := p.byCurt[curtain]; ok && c.m.Click(now) {
		p.layout(c, now)
	}
}

// Hotkey is the hotkey. In the mode hotkey it lifts the curtains or puts them back; in the
// others it pauses the feature or ends the pause. It says whether the pause changed.
func (p *Privacy) Hotkey(now time.Time) (pauseChanged bool) {
	if p.Settings().Reveal != "hotkey" {
		p.SetPaused(!p.paused, now)
		return true
	}
	open := false
	for _, c := range p.wins {
		open = open || c.m.IsOpen()
	}
	for _, c := range p.wins {
		if open == c.m.IsOpen() {
			c.m.Toggle(now)
		}
		p.layout(c, now)
	}
	return false
}

// SetPaused pauses the curtains (every window shows) or ends the pause (every window is
// covered again, closed).
func (p *Privacy) SetPaused(paused bool, now time.Time) {
	p.paused = paused
	for _, w := range p.wins {
		p.remove(w)
	}
	if !paused && p.Active() {
		p.Scan(now)
	}
}

// Status is the line for /status and the tray.
func (p *Privacy) Status() string {
	switch {
	case !p.Settings().Enabled:
		return "Tirai: mati"
	case p.paused:
		return "Tirai: dijeda"
	}
	return fmt.Sprintf("Tirai: aktif, %d jendela", p.Count())
}
