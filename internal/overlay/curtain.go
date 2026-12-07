package overlay

import (
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
)

// The privacy curtain (PRD Fase 21): the pure part. The windows of other apps are found
// and measured through the WindowSystem interface (the Windows one is in
// curtain_windows.go), so the decisions here (which window is a target, what part of it is
// covered, when the curtain lifts, where it goes in the Z order) are tested with a fake.
//
// Privacy of the feature itself: only the position, the size, the class and the process
// name of a window are read. WinInfo has no title field on purpose.

// PxRect is a rectangle in physical (device) pixels.
type PxRect struct{ X, Y, W, H int }

// Empty says that the rectangle covers nothing.
func (r PxRect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Contains reports whether the point is inside.
func (r PxRect) Contains(x, y int) bool { return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H }

// WinInfo is what is known of a top-level window of another app.
type WinInfo struct {
	H        uintptr
	Pid      uint32
	Exe      string // the file name of the process ("WhatsApp.Root.exe"), "" when it cannot be read
	Class    string
	Visible  bool
	Iconic   bool    // minimized
	Cloaked  bool    // on another virtual desktop or hidden by the shell
	Owned    bool    // has an owner window (a dialog, a popup)
	Tool     bool    // WS_EX_TOOLWINDOW
	Topmost  bool    // WS_EX_TOPMOST
	Bounds   PxRect  // the visible frame (DWMWA_EXTENDED_FRAME_BOUNDS), or the whole GetWindowRect when Fallback
	DPIScale float64 // device pixels per logical pixel (1 at 96 dpi); 0 = 1
	Zoomed   bool    // maximized
	Fallback bool    // DWM did not answer: Bounds is GetWindowRect, a little larger than what is seen
	Clip     PxRect  // the area of the monitor the curtain may use (the work area when maximized, the monitor when full screen); empty = no limit
}

// WindowSystem is everything the curtain asks of the desktop.
type WindowSystem interface {
	Windows() []WinInfo // the top-level windows now (the agent's own ones are included: MatchApp leaves them out)
	Info(h uintptr) (WinInfo, bool)
	Prev(h uintptr) uintptr // the window directly above h in the Z order, 0 when none
	At(x, y int) uintptr    // the top-level window under the point, 0 when none
	Cursor() (x, y int)
	Idle() time.Duration // since the last input of the user (any key or mouse movement)
}

// minTarget is the smallest window that gets a curtain (tiny helper windows do not).
const minTarget = 100

// MatchApp says which app of the list a window belongs to: the process file name (any of
// the app's Exe, not case sensitive) and, when the app gives one, the window class. A
// window of the agent itself is never a target, nor a dialog or tool window of an app.
func MatchApp(apps []config.PrivacyApp, w WinInfo, selfPid uint32) (int, bool) {
	if w.Exe == "" || w.Pid == selfPid || w.Owned || w.Tool || w.Bounds.W < minTarget || w.Bounds.H < minTarget {
		return 0, false
	}
	for i, a := range apps {
		if a.Class != "" && !strings.EqualFold(a.Class, w.Class) {
			continue
		}
		for _, e := range a.Exe {
			if e != "" && strings.EqualFold(e, w.Exe) {
				return i, true
			}
		}
	}
	return 0, false
}

// Covered says that the window needs a curtain now: it can be seen.
func Covered(w WinInfo) bool { return w.Visible && !w.Iconic && !w.Cloaked && !w.Bounds.Empty() }

// titleLogical is the height of the title bar that is left uncovered, in logical px (the
// close and minimize buttons stay usable). WhatsApp draws its own title bar inside the
// window; 32 px is the height of a WinUI title bar.
const titleLogical = 32

// ListGeo is where the list of chats is inside the window, in logical px from its left
// edge: the icon rail on the left is not part of it. The numbers come from the owner's
// computer (the tray item "Atur daftar chat…" measures them).
type ListGeo struct{ Left, Width int }

// ZoneRect is the part of a window the curtain covers: the whole window under its title
// bar (zone all), the list of chats (list) or the chat on the right of it (chat). The list
// is at an absolute place (ListGeo x the scale of the window), not a share of the width.
// The result is inside the window and inside w.Clip. When DWM gave no frame (Fallback) the
// whole rectangle is covered, title bar included: a curtain too big is better than a gap.
func ZoneRect(w WinInfo, zone string, g ListGeo) PxRect {
	b := w.Bounds
	scale := w.DPIScale
	if scale <= 0 {
		scale = 1
	}
	var r PxRect
	if w.Fallback {
		r = b
	} else {
		title := min(int(titleLogical*scale+0.5), b.H)
		r = PxRect{X: b.X, Y: b.Y + title, W: b.W, H: b.H - title}
		left := min(max(int(float64(g.Left)*scale+0.5), 0), b.W)
		right := min(left+max(int(float64(g.Width)*scale+0.5), 0), b.W)
		switch zone {
		case "list":
			if right-left <= 0 {
				break // no list to speak of in so narrow a window: cover it all
			}
			r.X, r.W = b.X+left, right-left
		case "chat":
			r.X, r.W = b.X+right, b.W-right
		}
	}
	return clipRect(r, w.Clip)
}

// clipRect is r inside c; an empty c is no limit.
func clipRect(r, c PxRect) PxRect {
	if c.Empty() || r.Empty() {
		return r
	}
	x0, y0 := max(r.X, c.X), max(r.Y, c.Y)
	x1, y1 := min(r.X+r.W, c.X+c.W), min(r.Y+r.H, c.Y+c.H)
	if x1 <= x0 || y1 <= y0 {
		return PxRect{}
	}
	return PxRect{x0, y0, x1 - x0, y1 - y0}
}

// inflate widens r by n px on every side (inside clip).
func inflate(r PxRect, n int, clip PxRect) PxRect {
	return clipRect(PxRect{r.X - n, r.Y - n, r.W + 2*n, r.H + 2*n}, clip)
}

// ---- where the curtain goes in the Z order ----

// SetWindowPos' hWndInsertAfter values.
const (
	InsertTop     uintptr = 0           // HWND_TOP
	InsertTopmost uintptr = ^uintptr(0) // HWND_TOPMOST (-1)
)

// InsertAfter says where to put the curtain so that it lies directly above its target and
// below everything that is in front of the target: the window to insert it after. noop is
// true when it is there already. The curtain is not a topmost window, unless its target is
// one: then a topmost window of another app (a call, a pinned note) in front of the target
// stays in front of the curtain too, and so does every normal window in front of a normal
// target. The curtain never takes the focus (the caller passes SWP_NOACTIVATE).
func InsertAfter(ws WindowSystem, target, curtain uintptr) (after uintptr, noop bool) {
	t, ok := ws.Info(target)
	if !ok {
		return InsertTop, false
	}
	q := ws.Prev(target)
	switch {
	case q == curtain && q != 0:
		return 0, true
	case q == 0:
		if t.Topmost {
			return InsertTopmost, false
		}
		return InsertTop, false
	}
	if qi, ok := ws.Info(q); !t.Topmost && ok && qi.Topmost {
		return InsertTop, false // the target is the first normal window: the top of the normal ones
	}
	return q, false
}

// ---- the open/closed machine ----

// CurtainOpts are the settings of the machine.
type CurtainOpts struct {
	Reveal        string // hover | click | hotkey
	RevealDelay   time.Duration
	ReblurAfter   time.Duration
	ReblurOnLeave time.Duration
	Fade          time.Duration // 0 = no fade (animations off, eco mode)
}

// OptsFrom takes the machine's settings from the config (and the fade from animations).
func OptsFrom(p config.AgentPrivacy, animations bool) CurtainOpts {
	o := CurtainOpts{Reveal: p.Reveal,
		RevealDelay:   time.Duration(p.RevealDelayMs) * time.Millisecond,
		ReblurAfter:   time.Duration(p.ReblurAfterS) * time.Second,
		ReblurOnLeave: time.Duration(p.ReblurOnLeaveMs) * time.Millisecond}
	if animations {
		o.Fade = FadeFor
	}
	return o
}

// FadeFor is how long the curtain takes to lift and to come back.
const FadeFor = 120 * time.Millisecond

// Curtain is the state of one curtain: closed (hiding the window) or open. It begins
// closed. It holds no clock: every call gets the time and what the world looks like.
type Curtain struct {
	O CurtainOpts

	open        bool
	inside      bool
	insideSince time.Time
	leftAt      time.Time
	closedAt    time.Time
	needInput   bool // closed for lack of input: opens again only after new input
	fadeFrom    float64
	fadeTo      float64
	fadeStart   time.Time
}

// NewCurtain is a closed curtain.
func NewCurtain(o CurtainOpts, now time.Time) *Curtain {
	return &Curtain{O: o, closedAt: now, fadeFrom: 1, fadeTo: 1, fadeStart: now}
}

// IsOpen says whether the curtain is lifted (or lifting).
func (c *Curtain) IsOpen() bool { return c.open }

// Opacity is how much of the curtain shows, 1 (closed) to 0 (open), at the time now.
func (c *Curtain) Opacity(now time.Time) float64 {
	if c.O.Fade <= 0 || c.fadeFrom == c.fadeTo {
		return c.fadeTo
	}
	f := float64(now.Sub(c.fadeStart)) / float64(c.O.Fade)
	if f >= 1 {
		return c.fadeTo
	}
	if f <= 0 {
		return c.fadeFrom
	}
	return c.fadeFrom + (c.fadeTo-c.fadeFrom)*f
}

// Fading says that the opacity is still changing.
func (c *Curtain) Fading(now time.Time) bool {
	return c.O.Fade > 0 && c.fadeFrom != c.fadeTo && now.Sub(c.fadeStart) < c.O.Fade
}

func (c *Curtain) setOpen(open bool, now time.Time) {
	if c.open == open {
		return
	}
	c.fadeFrom, c.open = c.Opacity(now), open
	c.fadeTo, c.fadeStart = 1, now
	if open {
		c.fadeTo = 0
	} else {
		c.closedAt = now
	}
}

// Close shuts the curtain at once (a new window, the feature switched back on).
func (c *Curtain) Close(now time.Time) {
	c.setOpen(false, now)
	c.inside, c.needInput = false, false
}

// Update moves the machine on. inside says that the cursor is over the part that is
// covered (and over this window, not one in front of it); idle is the time since the last
// input of the user.
func (c *Curtain) Update(now time.Time, inside bool, idle time.Duration) {
	if inside && !c.inside {
		c.insideSince = now
	}
	if !inside && c.inside {
		c.leftAt = now
	}
	c.inside = inside
	idleLong := idle >= c.O.ReblurAfter
	if c.open {
		leftLong := c.O.Reveal != "hotkey" && !inside && now.Sub(c.leftAt) >= c.O.ReblurOnLeave
		if idleLong {
			c.needInput = true
		}
		if idleLong || leftLong {
			c.setOpen(false, now)
		}
		return
	}
	if c.needInput && idle < now.Sub(c.closedAt) { // the user did something after it closed
		c.needInput = false
	}
	if c.O.Reveal == "hover" && inside && !c.needInput && !idleLong && now.Sub(c.insideSince) >= c.O.RevealDelay {
		c.setOpen(true, now)
	}
}

// Click is a click on the curtain: it lifts it in the mode click (and does nothing else:
// the click is not passed on). It reports whether it did something.
func (c *Curtain) Click(now time.Time) bool {
	if c.O.Reveal != "click" || c.open {
		return false
	}
	c.needInput = false
	c.setOpen(true, now)
	return true
}

// Toggle is the hotkey or the menu in the mode hotkey: it lifts the curtain or puts it back.
func (c *Curtain) Toggle(now time.Time) {
	if c.O.Reveal != "hotkey" {
		return
	}
	c.needInput = false
	c.setOpen(!c.open, now)
}

// ---- what the owner chose in the tray, over the file ----

// PrivacyPrefs are the choices made in the tray menu. They are kept in the agent's buffer
// (not in config.yaml, which the agent never writes) and win over the file.
type PrivacyPrefs struct {
	Enabled   *bool               `json:"enabled,omitempty"`
	Zone      string              `json:"zone,omitempty"`
	Look      string              `json:"look,omitempty"`
	ListLeft  int                 `json:"list_left_px,omitempty"` // from "Atur daftar chat…"; 0 = the file's
	ListWidth int                 `json:"list_width_px,omitempty"`
	Reveal    string              `json:"reveal,omitempty"`
	Disabled  []string            `json:"disabled,omitempty"` // names of apps switched off
	Extra     []config.PrivacyApp `json:"extra,omitempty"`    // apps added with "Tambahkan aplikasi di depan"
}

// Effective is the config with the choices of the owner on top.
func (p PrivacyPrefs) Effective(c config.AgentPrivacy) config.AgentPrivacy {
	if p.Enabled != nil {
		c.Enabled = *p.Enabled
	}
	switch p.Zone {
	case "all", "list", "chat":
		c.Zone = p.Zone
	}
	switch p.Look {
	case config.LookAurora, config.LookMono, config.LookNoir:
		c.Look = p.Look
	}
	if p.ListLeft > 0 && p.ListWidth > 0 {
		if l, w := p.ListLeft, p.ListWidth; l > config.ListLeftMin && l <= config.ListLeftMax && w >= config.ListWidthMin && w <= config.ListWidthMax {
			c.ListLeftPx, c.ListWidthPx = l, w
		}
	}
	switch p.Reveal {
	case "hover", "click", "hotkey":
		c.Reveal = p.Reveal
	}
	apps := append([]config.PrivacyApp(nil), c.Apps...)
	for _, e := range p.Extra {
		if e.Validate() == nil && !hasApp(apps, e) {
			apps = append(apps, e)
		}
	}
	c.Apps = apps
	return c
}

func hasApp(apps []config.PrivacyApp, a config.PrivacyApp) bool {
	for _, b := range apps {
		if strings.EqualFold(b.Name, a.Name) {
			return true
		}
	}
	return false
}

// AppOn says whether an app is switched on (not in the disabled list).
func (p PrivacyPrefs) AppOn(name string) bool {
	for _, d := range p.Disabled {
		if strings.EqualFold(d, name) {
			return false
		}
	}
	return true
}

// SetApp switches an app on or off.
func (p *PrivacyPrefs) SetApp(name string, on bool) {
	var out []string
	for _, d := range p.Disabled {
		if !strings.EqualFold(d, name) {
			out = append(out, d)
		}
	}
	if !on {
		out = append(out, name)
	}
	p.Disabled = out
}

// AddApp adds an app learned from the window in front. It returns false when an app of
// that name exists already, or the entry is not valid.
func (p *PrivacyPrefs) AddApp(base []config.PrivacyApp, a config.PrivacyApp) bool {
	if a.Validate() != nil || hasApp(base, a) || hasApp(p.Extra, a) {
		return false
	}
	p.Extra = append(p.Extra, a)
	return true
}

// ActiveApps are the apps to cover: the effective list without the ones switched off.
func (p PrivacyPrefs) ActiveApps(c config.AgentPrivacy) []config.PrivacyApp {
	var out []config.PrivacyApp
	for _, a := range p.Effective(c).Apps {
		if p.AppOn(a.Name) {
			out = append(out, a)
		}
	}
	return out
}
