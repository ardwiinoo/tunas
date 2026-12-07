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

	wins      map[uintptr]*curtainWin // by target window
	byCurt    map[uintptr]*curtainWin // by curtain window
	lastScan  time.Time
	lastCover time.Time
}

// Painter draws the curtain windows (the Windows one is in curtain_windows.go).
type Painter interface {
	// Create makes a curtain window (hidden) and returns its handle.
	Create() uintptr
	Destroy(id uintptr)
	// Update puts the curtain at r (device px), draws it (again when the size or the art
	// changed) at the opacity 0..1, sets its place in the Z order unless z.Skip, and shows it.
	Update(id uintptr, r PxRect, opacity float64, z ZOrder, art Art)
	Hide(id uintptr)
	// Rect is where the curtain window really is now (not where it was asked to be).
	Rect(id uintptr) PxRect
}

// Art is how the curtain looks. It can be compared: the painter draws again when it changes.
type Art struct {
	Look     string
	Strength float64
	Scale    float64 // device px per logical px
	Plain    bool    // one flat colour, drawn fast, while the window is being resized
	Round    [4]bool // corners to round: top left, top right, bottom left, bottom right
	Band     BandArt
}

// BandArt is the strip that is open in the curtain (rows of the curtain, top inclusive).
type BandArt struct {
	Top, Bottom, Feather int
	Depth                float64 // 0 = closed, 1 = fully open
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
	zone   PxRect // where the window says the curtain belongs
	lastR  PxRect // what was drawn last
	lastOp float64
	lastA  Art
	lastAt time.Time // when it was drawn

	moving    bool      // between MOVESIZESTART and MOVESIZEEND
	changedAt time.Time // when the zone last changed
	fast      bool      // wants to be called at the screen rate
	force     bool      // draw again whatever was drawn
	band      Band
}

// Event is what the desktop reported about a window.
type Event int

// The events the curtains care about.
const (
	EvShow       Event = iota // a window was shown or created
	EvGone                    // a window was hidden or destroyed
	EvChange                  // moved, resized, minimized, restored
	EvForeground              // another window came to the front: the Z order changed
	EvMoveStart               // the user began to drag or resize the window
	EvMoveEnd                 // the user let go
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

// Targets are the windows that have a curtain and can be seen, in a steady order.
func (p *Privacy) Targets() []WinInfo {
	ts := make([]uintptr, 0, len(p.wins))
	for t := range p.wins {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	var out []WinInfo
	for _, t := range ts {
		if w, ok := p.WS.Info(t); ok && Covered(w) {
			out = append(out, w)
		}
	}
	return out
}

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
	case EvMoveStart, EvMoveEnd:
		if c, ok := p.wins[h]; ok {
			c.moving = ev == EvMoveStart
			c.changedAt = now // the full picture comes 150 ms after the last change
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

// What follows a window that is being moved or resized (PRD Fase 21, "gagal tertutup"): a
// plain curtain drawn at the screen rate, a little wider than the zone, then the full frost
// once the size has not changed for settleFor. A gap would show the chat; a curtain a few px
// too big does no harm.
const (
	settleFor  = 150 * time.Millisecond
	widenBy    = 12                     // px, at most
	frameEvery = 16 * time.Millisecond  // 60 drawings a second at most
	coverEvery = 500 * time.Millisecond // how often the curtain is compared with its window
	driftMax   = 2                      // px: more than this is corrected
	moveStuck  = 3 * time.Second        // a MOVESIZEEND that never came: stop waiting for it
)

func geoOf(eff config.AgentPrivacy) ListGeo { return ListGeo{eff.ListLeftPx, eff.ListWidthPx} }

// inMotion says that the window is being moved or resized, or was a moment ago.
func (c *curtainWin) inMotion(now time.Time) bool {
	if c.moving && now.Sub(c.changedAt) > moveStuck {
		c.moving = false
	}
	return c.moving || (!c.changedAt.IsZero() && now.Sub(c.changedAt) < settleFor)
}

// bandMode says that the strip opens in the list instead of the whole curtain lifting.
func bandMode(eff config.AgentPrivacy) bool { return eff.Reveal == "hover" && eff.Zone == "list" }

// corners says which corners of the curtain are the rounded corners of the window: only
// where the zone reaches a corner of the window, and not when it is maximized or sits
// against the edge of the monitor (snapped), where Windows draws square corners.
func corners(w WinInfo, zone PxRect) (r [4]bool) {
	b := w.Bounds
	if w.Zoomed || w.Fallback || zone.Empty() {
		return r
	}
	m := w.Clip
	atEdge := func(x, y int) bool { // the window corner touches the border of the monitor
		return !m.Empty() && (x <= m.X || x >= m.X+m.W || y <= m.Y || y >= m.Y+m.H)
	}
	for i, pt := range [4][2]int{{b.X, b.Y}, {b.X + b.W, b.Y}, {b.X, b.Y + b.H}, {b.X + b.W, b.Y + b.H}} {
		zx, zy := zone.X, zone.Y
		if i%2 == 1 {
			zx += zone.W
		}
		if i >= 2 {
			zy += zone.H
		}
		r[i] = zx == pt[0] && zy == pt[1] && !atEdge(pt[0], pt[1])
	}
	return r
}

// layout puts one curtain where its window is: hidden when the window cannot be seen.
func (p *Privacy) layout(c *curtainWin, now time.Time) {
	c.fast = false
	w, ok := p.WS.Info(c.target)
	if !ok || !Covered(w) {
		if c.shown {
			p.P.Hide(c.id)
			c.shown = false
		}
		c.m.Close(now) // when the window comes back it is covered again
		c.band.Reset()
		return
	}
	eff := p.Settings()
	zone := ZoneRect(w, eff.Zone, geoOf(eff))
	if zone != c.zone {
		if !c.zone.Empty() { // the first time is no change
			c.changedAt = now
		}
		c.zone = zone
	}
	motion := c.inMotion(now)
	if zone.Empty() {
		if c.shown {
			p.P.Hide(c.id)
			c.shown = false
		}
		return
	}
	op, depth := c.m.Opacity(now), 0.0
	if bandMode(eff) { // the curtain stays; a strip opens in it
		op, depth = 1, 1-op
	}
	if depth <= 0 && !c.m.Fading(now) && !bandMode(eff) && op <= 0 {
		if c.shown { // lifted: out of the way, so that clicks reach the window
			p.P.Hide(c.id)
			c.shown = false
		}
		return
	}
	art := Art{Look: eff.Look, Strength: eff.Strength, Scale: max(w.DPIScale, 1), Plain: motion}
	r := zone
	if motion { // plain and a little wide: the window may have moved again before the next drawing
		r = inflate(zone, widenBy, w.Clip)
		c.fast = true
	} else {
		art.Round = corners(w, zone)
		if depth > 0 || c.band.has {
			p.layoutBand(c, &art, zone, depth, eff, now, w.DPIScale)
		}
	}
	after, noop := InsertAfter(p.WS, c.target, c.id)
	if c.shown && noop && r == c.lastR && art == c.lastA && op == c.lastOp && !c.force {
		return // nothing changed: the screen is not touched
	}
	if motion && c.shown && c.lastA.Plain && now.Sub(c.lastAt) < frameEvery && !c.force {
		return // at most 60 drawings a second; the next call is 16 ms away. The first drawing of a
		// movement is never held back, and the widening carries the curtain over the 16 ms
	}
	p.P.Update(c.id, r, op, ZOrder{After: after, Skip: noop}, art)
	c.shown, c.lastR, c.lastOp, c.lastA, c.lastAt, c.force = true, r, op, art, now, false
}

// layoutBand puts the strip into art: where the cursor is in the list, slid to with damping.
func (p *Privacy) layoutBand(c *curtainWin, art *Art, zone PxRect, depth float64, eff config.AgentPrivacy, now time.Time, scale float64) {
	if scale <= 0 {
		scale = 1
	}
	if depth <= 0 && !c.m.Fading(now) { // closed again: the next opening starts at the cursor
		c.band.Reset()
		return
	}
	_, cy := p.WS.Cursor()
	c.band.Aim(float64(cy))
	if c.band.Step(now, p.animations) || !c.band.Arrived() {
		c.fast = c.fast || !c.band.Arrived()
	}
	rowH := int(float64(eff.RowHeightPx)*scale + 0.5)
	top, bottom := c.band.Rows(zone.Y, zone.H, rowH)
	art.Band = BandArt{Top: top, Bottom: bottom, Feather: int(10*scale + 0.5), Depth: depth}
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
	if now.Sub(p.lastCover) >= coverEvery {
		p.coverCheck(now)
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
		switch {
		case c.fast:
			next = min(next, frameEvery)
		case c.m.Fading(now) || !c.m.IsOpen() || bandMode(p.Settings()):
			next = min(next, pollEvery)
		default:
			next = min(next, openEvery)
		}
	}
	return next
}

// coverCheck compares each curtain with its window every 500 ms, whatever the events said:
// an event that never came, or a curtain that was moved by something else, would leave a
// gap. A difference of more than 2 px is put right and logged (the size, never a title).
func (p *Privacy) coverCheck(now time.Time) {
	p.lastCover = now
	eff := p.Settings()
	for _, c := range p.wins {
		w, ok := p.WS.Info(c.target)
		if !ok || !Covered(w) || !c.shown || c.inMotion(now) {
			continue
		}
		want := ZoneRect(w, eff.Zone, geoOf(eff))
		got := p.P.Rect(c.id)
		d := max(abs(got.X-want.X), abs(got.Y-want.Y), abs(got.W-want.W), abs(got.H-want.H))
		if d <= driftMax {
			continue
		}
		if p.Log != nil {
			p.Log.Warn("curtain drift corrected", "app", c.app.Name, "dx", got.X-want.X, "dy", got.Y-want.Y, "dw", got.W-want.W, "dh", got.H-want.H)
		}
		c.force = true
		p.layout(c, now)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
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
