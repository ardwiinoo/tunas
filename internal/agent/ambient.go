package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// Bubbles nobody asked for ("ambient": greetings, thirst, battery, nudges,
// breaks, the overtime question) are limited by a daily budget, quiet hours and
// do-not-disturb (PRD Fase 12a). A due reminder and the answer to something the
// owner typed are not ambient; a due reminder is only held back during
// do-not-disturb, for at most reminder_hold_minutes.

// NotifState mirrors QUERY_USER_NOTIFICATION_STATE of SHQueryUserNotificationState
// (shellapi.h; values checked against the Microsoft documentation).
type NotifState int

// The enumerators and their documented values.
const (
	NotifUnknown      NotifState = 0
	NotifNotPresent   NotifState = 1 // QUNS_NOT_PRESENT: screen saver, locked, or a non-active fast-user-switching session
	NotifBusy         NotifState = 2 // QUNS_BUSY: a full-screen application is running or Presentation Settings are applied
	NotifD3DFullScr   NotifState = 3 // QUNS_RUNNING_D3D_FULL_SCREEN: a full-screen (exclusive mode) Direct3D application
	NotifPresentation NotifState = 4 // QUNS_PRESENTATION_MODE: presentation settings block notifications
	NotifAccepts      NotifState = 5 // QUNS_ACCEPTS_NOTIFICATIONS: none of the other states
	NotifQuietTime    NotifState = 6 // QUNS_QUIET_TIME: the first hour after a new user's first logon (not Focus Assist)
	NotifApp          NotifState = 7 // QUNS_APP: a Windows Store app is running
)

// Blocks reports whether the state means "a full screen or a presentation".
func (s NotifState) Blocks() bool { return s >= NotifBusy && s <= NotifPresentation }

// NotifyStateSource reads the Windows notification state (faked in tests;
// nil on other systems means "accepts notifications").
type NotifyStateSource interface {
	NotifyState() (NotifState, error)
}

// ambientPriority: a higher number is dropped later when the budget runs low.
var ambientPriority = map[string]int{
	"baterai": 5, "lembur_tutup": 5, "lembur": 4, "tegur": 3, "haus": 2, "istirahat": 2, "sapaan": 1,
}

const (
	maxPriority = 5
	kvAmbient   = "ambient.day"
	kvDND       = "dnd.until"
)

type ambientState struct {
	mu          sync.Mutex
	level       string // rendah | sedang | tinggi (from /cerewet)
	serverUntil time.Time
	localUntil  time.Time
	loaded      bool
	app         string         // the active app, lower case
	Day         string         `json:"day"`
	Used        int            `json:"used"`
	ByKind      map[string]int `json:"by_kind"`
}

// SetAmbientLevel applies the server's /cerewet.
func (a *Agent) SetAmbientLevel(level string) {
	a.amb.mu.Lock()
	a.amb.level = level
	a.amb.mu.Unlock()
}

// SetServerDND applies the server's /dnd (zero = none).
func (a *Agent) SetServerDND(until time.Time) {
	a.amb.mu.Lock()
	a.amb.serverUntil = until
	a.amb.mu.Unlock()
}

// SetDND is the tray's manual do-not-disturb until the given time; the zero
// time switches it off. It survives a restart.
func (a *Agent) SetDND(ctx context.Context, until time.Time) {
	a.amb.mu.Lock()
	a.amb.localUntil = until
	a.amb.mu.Unlock()
	if a.Buf == nil {
		return
	}
	v := ""
	if !until.IsZero() {
		v = until.Format(time.RFC3339)
	}
	if err := a.Buf.SetKV(ctx, kvDND, v); err != nil {
		a.Log.Debug("do-not-disturb not saved", "err", err)
	}
}

// DNDUntil is when a manual or server do-not-disturb ends (zero when none).
func (a *Agent) DNDUntil(now time.Time) time.Time {
	a.amb.mu.Lock()
	defer a.amb.mu.Unlock()
	a.loadAmbient(context.Background())
	var u time.Time
	for _, t := range []time.Time{a.amb.localUntil, a.amb.serverUntil} {
		if t.After(now) && t.After(u) {
			u = t
		}
	}
	return u
}

// ClearLocalDND ends only the tray's do-not-disturb; reports whether the
// server's /dnd is still on.
func (a *Agent) ClearLocalDND(ctx context.Context, now time.Time) (serverStill bool) {
	a.SetDND(ctx, time.Time{})
	a.amb.mu.Lock()
	defer a.amb.mu.Unlock()
	return a.amb.serverUntil.After(now)
}

func (a *Agent) noteForeground(app string) {
	a.amb.mu.Lock()
	a.amb.app = strings.ToLower(app)
	a.amb.mu.Unlock()
}

// loadAmbient reads the saved day count and the tray's do-not-disturb (a.amb.mu held).
func (a *Agent) loadAmbient(ctx context.Context) {
	if a.amb.loaded || a.Buf == nil {
		return
	}
	a.amb.loaded = true
	if v, err := a.Buf.GetKV(ctx, kvAmbient); err == nil && v != "" {
		var s struct {
			Day    string         `json:"day"`
			Used   int            `json:"used"`
			ByKind map[string]int `json:"by_kind"`
		}
		if json.Unmarshal([]byte(v), &s) == nil {
			a.amb.Day, a.amb.Used, a.amb.ByKind = s.Day, s.Used, s.ByKind
		}
	}
	if v, err := a.Buf.GetKV(ctx, kvDND); err == nil && v != "" {
		if t, perr := time.Parse(time.RFC3339, v); perr == nil {
			a.amb.localUntil = t
		}
	}
}

func (a *Agent) saveAmbient(ctx context.Context) {
	if a.Buf == nil {
		return
	}
	b, _ := json.Marshal(struct {
		Day    string         `json:"day"`
		Used   int            `json:"used"`
		ByKind map[string]int `json:"by_kind"`
	}{a.amb.Day, a.amb.Used, a.amb.ByKind})
	if err := a.Buf.SetKV(ctx, kvAmbient, string(b)); err != nil {
		a.Log.Debug("bubble budget not saved", "err", err)
	}
}

// budget is the number of ambient bubbles per day for the current level.
func (a *Agent) budget() int {
	c := a.Cfg.Ambient
	switch a.amb.level {
	case "rendah":
		return c.BudgetLow
	case "tinggi":
		return c.BudgetHigh
	}
	return c.BudgetMid
}

// quietNow reports whether now is inside the quiet hours (which may cross midnight).
func (a *Agent) quietNow(now time.Time) bool {
	s, err1 := time.Parse("15:04", a.Cfg.Ambient.QuietStart)
	e, err2 := time.Parse("15:04", a.Cfg.Ambient.QuietEnd)
	if err1 != nil || err2 != nil {
		return false
	}
	t := now.Hour()*60 + now.Minute()
	st, en := s.Hour()*60+s.Minute(), e.Hour()*60+e.Minute()
	if st < en {
		return t >= st && t < en
	}
	return t >= st || t < en
}

// notifState reads the Windows state; an error or no source counts as normal.
func (a *Agent) notifState() NotifState {
	if a.Notify == nil {
		return NotifAccepts
	}
	st, err := a.Notify.NotifyState()
	if err != nil {
		return NotifAccepts
	}
	return st
}

// EcoMode says that the character should rest its animations: a full screen
// or presentation, a locked screen or screen saver, or Windows battery saver
// (Fase 14a). It reads local state only.
func (a *Agent) EcoMode() bool {
	if st := a.notifState(); st.Blocks() || st == NotifNotPresent {
		return true
	}
	if a.Power != nil {
		if ps, err := a.Power.PowerStatus(); err == nil && ps.BatterySaver {
			return true
		}
	}
	return false
}

// DNDReason says why bubbles must wait right now ("" = they need not): the
// owner's do-not-disturb ("manual"), a full screen or presentation ("windows"),
// a locked screen or screen saver ("away") or an app on the list ("app").
func (a *Agent) DNDReason(now time.Time) string {
	if !a.DNDUntil(now).IsZero() {
		return "manual"
	}
	st := a.notifState()
	if st.Blocks() {
		return "windows"
	}
	if st == NotifNotPresent {
		return "away"
	}
	a.amb.mu.Lock()
	app := a.amb.app
	a.amb.mu.Unlock()
	for _, entry := range a.Cfg.Ambient.DNDApps {
		name, mode, _ := strings.Cut(strings.ToLower(strings.TrimSpace(entry)), ":")
		if name == "" || name != app {
			continue
		}
		if mode == "slideshow" && !st.Blocks() {
			continue // PowerPoint only counts while Windows sees a full screen
		}
		return "app"
	}
	return ""
}

// AmbientCheck says whether an ambient bubble of this kind may show now,
// without using the budget. why is "quiet", "dnd:<reason>" or "budget".
func (a *Agent) AmbientCheck(kind string, now time.Time) (ok bool, why string) {
	if a.quietNow(now) {
		return false, "quiet"
	}
	if r := a.DNDReason(now); r != "" {
		return false, "dnd:" + r
	}
	if a.FocusRunning(now) { // a focus session holds back every bubble nobody asked for
		return false, "focus"
	}
	a.amb.mu.Lock()
	defer a.amb.mu.Unlock()
	return a.budgetAllows(kind, now)
}

// budgetAllows: a bubble of priority p may use the budget only while
// used < budget - reserve(p), so the low priorities give way first and the
// top priority can use all of it (a.amb.mu held).
func (a *Agent) budgetAllows(kind string, now time.Time) (bool, string) {
	a.loadAmbient(context.Background())
	if day := now.Format(time.DateOnly); a.amb.Day != day {
		a.amb.Day, a.amb.Used, a.amb.ByKind = day, 0, nil
	}
	p, ok := ambientPriority[kind]
	if !ok {
		p = 3
	}
	b := a.budget()
	reserve := (maxPriority - p) * b / 10
	if a.amb.Used >= b-reserve {
		return false, "budget"
	}
	return true, ""
}

// AmbientTake checks like AmbientCheck and, when the bubble may show, counts it.
func (a *Agent) AmbientTake(ctx context.Context, kind string, now time.Time) bool {
	if ok, why := a.AmbientCheck(kind, now); !ok {
		a.Log.Debug("ambient bubble held back", "kind", kind, "why", why)
		return false
	}
	a.amb.mu.Lock()
	a.amb.Used++
	if a.amb.ByKind == nil {
		a.amb.ByKind = map[string]int{}
	}
	a.amb.ByKind[kind]++
	a.saveAmbient(ctx)
	a.amb.mu.Unlock()
	return true
}

// AmbientUsed is how many ambient bubbles were shown today (status, tests).
func (a *Agent) AmbientUsed(now time.Time) int {
	a.amb.mu.Lock()
	defer a.amb.mu.Unlock()
	a.loadAmbient(context.Background())
	if a.amb.Day != now.Format(time.DateOnly) {
		return 0
	}
	return a.amb.Used
}

// setAmbient applies /dnd and /cerewet from the server state.
func (a *Agent) setAmbient(until *time.Time, level string) {
	var u time.Time
	if until != nil {
		u = *until
	}
	a.SetServerDND(u)
	if level != "" {
		a.SetAmbientLevel(level)
	}
}

// StartDND turns the tray's do-not-disturb on: kind is "30m", "1h" or
// "tomorrow" (the next morning at the work start the server sent, 08:00
// before it is known). It returns the time it ends.
func (a *Agent) StartDND(ctx context.Context, kind string, now time.Time) time.Time {
	var until time.Time
	switch kind {
	case "30m":
		until = now.Add(30 * time.Minute)
	case "1h":
		until = now.Add(time.Hour)
	default:
		start := "08:00"
		a.ovt.mu.Lock()
		if a.ovt.st.WorkStart != "" {
			start = a.ovt.st.WorkStart
		}
		a.ovt.mu.Unlock()
		t, err := time.Parse("15:04", start)
		if err != nil {
			t, _ = time.Parse("15:04", "08:00")
		}
		n := now.AddDate(0, 0, 1)
		until = time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	}
	a.SetDND(ctx, until)
	return until
}
