//go:build windows

package overlay

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/ardwiinoo/tunas/internal/config"
)

// privHost is the Windows side of the curtains that needs a window of its own to get its
// timer and hotkey messages: the hooks, the timer, the throttle of the position events. It
// does not depend on the Overlay, so a test can run it against a window it makes itself.
type privHost struct {
	hwnd     uintptr // the window that gets the timer (the overlay window)
	log      *slog.Logger
	priv     *Privacy
	painter  *winPainter
	hooks    []uintptr
	dirty    bool          // a window moved faster than it was followed: lay out at the next tick
	every    time.Duration // the timer period now
	lastMove time.Time
	skipOwn  bool // WINEVENT_SKIPOWNPROCESS (a test lets its own window be a target)
}

var theHost *privHost // the hook and the curtain windows' procedure need a global

// start installs the hooks and sets the timer.
func (h *privHost) start() {
	theHost = h
	h.hooks = installHooks(h.skipOwn)
	if len(h.hooks) == 0 {
		h.log.Warn("privacy curtain: no window hooks, only the 3 s scan")
	}
	h.schedule(time.Now())
}

func (h *privHost) stop() {
	for _, k := range h.hooks {
		pUnhookWinEvent.Call(k) //nolint:errcheck
	}
	h.hooks = nil
	pKillTimer.Call(h.hwnd, privTimerID) //nolint:errcheck
	if theHost == h {
		theHost = nil
	}
}

// schedule sets the timer to the rate the curtains want: 20 a second while a covered
// window is closed, less while it is open, the slow scan otherwise.
func (h *privHost) schedule(now time.Time) {
	next := h.priv.Tick(now)
	if h.dirty {
		next = min(next, privEventMinGap)
	}
	if next != h.every {
		h.every = next
		pSetTimer.Call(h.hwnd, privTimerID, uintptr(next.Milliseconds()), 0) //nolint:errcheck
	}
}

// tick runs on the timer.
func (h *privHost) tick(now time.Time) {
	if h.dirty {
		h.dirty = false
		h.priv.Event(EvForeground, 0, now) // lay every curtain out again
	}
	h.schedule(now)
}

// event turns a window event into a curtain event. Position changes are at most one in 16
// ms for a window (about 60 a second); the rest wait for the next timer tick.
func (h *privHost) event(event uint32, w uintptr, idObject int32) {
	now := time.Now()
	switch event {
	case eventSystemForeground:
		h.priv.Event(EvForeground, w, now)
	case eventObjectShow:
		if idObject == objidWindow && isRoot(w) {
			h.priv.Event(EvShow, w, now)
		}
	case eventObjectHide, eventObjectDestroy:
		if idObject == objidWindow {
			h.priv.Event(EvGone, w, now)
		}
	case eventSystemMoveSizeBeg, eventSystemMoveSizeEnd:
		ev := EvMoveStart
		if event == eventSystemMoveSizeEnd {
			ev = EvMoveEnd
		}
		if h.priv.Tracks(w) {
			h.priv.Event(ev, w, now)
		}
	case eventObjectLocation, eventSystemMinimizeBeg, eventSystemMinimizeEnd:
		if event == eventObjectLocation && idObject != objidWindow {
			return // a caret or the mouse cursor moved
		}
		if !h.priv.Tracks(w) {
			return
		}
		if now.Sub(h.lastMove) < privEventMinGap {
			h.dirty = true // the timer lays it out in 16 ms: schedule below makes sure it is set
		} else {
			h.lastMove = now
			h.priv.Event(EvChange, w, now)
		}
	}
	h.schedule(now)
}

func isRoot(h uintptr) bool {
	r, _, _ := pGetAncestor.Call(h, gaRoot)
	return r == h
}

// ConfigurePrivacy sets the privacy curtain from the config (call before Run).
func (o *Overlay) ConfigurePrivacy(cfg config.AgentPrivacy) { o.privCfg = cfg }

// privStart creates the curtains' windows and hooks. It costs nothing while no window of a
// listed app is open: the hooks wake it only for the events that concern such a window, and
// the slow scan (3 s) is a backup for a missed event.
func (o *Overlay) privStart() {
	painter, err := newWinPainter()
	if err != nil {
		o.log.Warn("privacy curtain unavailable", "err", err.Error())
		return
	}
	o.priv = NewPrivacy(newWinSys(), painter, o.log, windows.GetCurrentProcessId())
	o.ph = &privHost{hwnd: o.hwnd, log: o.log, priv: o.priv, painter: painter, skipOwn: true}
	if o.LoadPrivacyPrefs != nil {
		if s := o.LoadPrivacyPrefs(); s != "" {
			if json.Unmarshal([]byte(s), &o.privPrefs) != nil {
				o.privPrefs = PrivacyPrefs{} // unreadable: the file's settings apply
			}
		}
	}
	paused := o.LoadPrivacyPaused != nil && o.LoadPrivacyPaused()
	if mods, vk, err := config.ParseHotkey(o.privCfg.Hotkey); o.privCfg.Hotkey != "" && err == nil {
		if r, _, e := pRegisterHotKey.Call(o.hwnd, privHotkeyID, uintptr(mods)|modNoRepeat, uintptr(vk)); r == 0 {
			o.log.Warn("privacy hotkey unavailable (used by another app?)", "hotkey", o.privCfg.Hotkey, "err", e.Error())
		} else {
			o.privHotkeyOK = true
		}
	}
	o.priv.Configure(o.privCfg, o.privPrefs, paused, o.animationsOn(), time.Now())
	o.ph.start()
}

func (o *Overlay) animationsOn() bool { return !o.p.NoAnimations }

func (o *Overlay) privStop() {
	if o.ph == nil {
		return
	}
	o.ph.stop()
	if o.privHotkeyOK {
		pUnregisterHotKey.Call(o.hwnd, privHotkeyID) //nolint:errcheck
	}
	o.priv.Configure(o.privCfg, PrivacyPrefs{}, true, false, time.Now()) // removes every curtain
	o.ph.painter.close()
}

func (o *Overlay) privSchedule(now time.Time) {
	if o.ph != nil {
		o.ph.schedule(now)
	}
}

func (o *Overlay) privTick(now time.Time) {
	if o.ph != nil {
		o.ph.tick(now)
	}
}

// ---- the hotkey, the tray menu, what the owner chose ----

// privHotkey is the hotkey: pause the curtains or end the pause (lift or close them in the
// mode hotkey).
func (o *Overlay) privHotkey(now time.Time) {
	if o.priv == nil {
		return
	}
	if o.priv.Hotkey(now) {
		o.privSavePaused()
		o.privNote(now)
	}
	o.privSchedule(now)
}

func (o *Overlay) privNote(now time.Time) {
	if o.priv.Paused() {
		o.p.Note("Tirai privasi dimatikan sementara.", now)
	} else {
		o.p.Note("Tirai privasi menyala lagi.", now)
	}
	o.sync(now)
	o.trayUpdate(nimModify)
}

func (o *Overlay) privSavePaused() {
	if o.SavePrivacyPaused != nil {
		o.SavePrivacyPaused(o.priv.Paused())
	}
}

func (o *Overlay) privSavePrefs() {
	if o.SavePrivacyPrefs == nil {
		return
	}
	b, err := json.Marshal(o.privPrefs)
	if err != nil {
		return
	}
	o.SavePrivacyPrefs(string(b))
}

// privApply puts the choices of the owner into effect and keeps them.
func (o *Overlay) privApply(now time.Time) {
	o.privSavePrefs()
	o.priv.Configure(o.privCfg, o.privPrefs, o.priv.Paused(), o.animationsOn(), now)
	o.privSchedule(now)
}

// privMenu is what the Privasi submenu shows.
func (o *Overlay) privMenu() PrivacyMenu {
	if o.priv == nil {
		return PrivacyMenu{}
	}
	eff := o.priv.Settings()
	m := PrivacyMenu{Show: true, Enabled: eff.Enabled, Paused: o.priv.Paused(), Zone: eff.Zone, Look: eff.Look, Reveal: eff.Reveal,
		HotkeyBroken: o.privCfg.Hotkey != "" && !o.privHotkeyOK, Status: o.priv.Status()}
	for _, a := range o.privPrefs.Effective(o.privCfg).Apps {
		m.Apps = append(m.Apps, PrivacyAppItem{Name: a.Name, On: o.privPrefs.AppOn(a.Name)})
	}
	return m
}

// privCommand runs a command of the Privasi submenu. It reports whether it was one.
func (o *Overlay) privCommand(cmd int, now time.Time) bool {
	if o.priv == nil {
		return false
	}
	switch {
	case cmd == CmdPrivEnabled:
		on := !o.priv.Settings().Enabled
		o.privPrefs.Enabled = &on
		o.privApply(now)
	case cmd == CmdPrivPause:
		o.priv.SetPaused(!o.priv.Paused(), now)
		o.privSavePaused()
		o.privNote(now)
		o.privSchedule(now)
	case cmd >= CmdPrivZoneAll && cmd <= CmdPrivZoneChat:
		o.privPrefs.Zone = [...]string{"all", "list", "chat"}[cmd-CmdPrivZoneAll]
		o.privApply(now)
	case cmd >= CmdPrivLookAurora && cmd <= CmdPrivLookNoir:
		o.privPrefs.Look = [...]string{"aurora", "mono", "noir"}[cmd-CmdPrivLookAurora]
		o.privApply(now)
	case cmd == CmdPrivStyleFrost: // the only style until 21b
	case cmd == CmdPrivCalibrate:
		o.lcalBegin(now)
	case cmd >= CmdPrivRevealHover && cmd <= CmdPrivRevealHotkey:
		o.privPrefs.Reveal = [...]string{"hover", "click", "hotkey"}[cmd-CmdPrivRevealHover]
		o.privApply(now)
	case cmd == CmdPrivAdd:
		pSetTimer.Call(o.hwnd, privAddTimerID, privAddDelay, 0) //nolint:errcheck
		o.p.Note("Klik aplikasi yang mau ditutup tirai. Dibaca dalam 3 detik.", now)
		o.sync(now)
	case cmd >= CmdPrivApp0 && cmd < CmdPrivApp0+100:
		apps := o.privPrefs.Effective(o.privCfg).Apps
		if i := cmd - CmdPrivApp0; i < len(apps) {
			o.privPrefs.SetApp(apps[i].Name, !o.privPrefs.AppOn(apps[i].Name))
			o.privApply(now)
		}
	default:
		return false
	}
	return true
}

// privLearn reads the process and the class of the window in front (not its title) and
// keeps them as a new app.
func (o *Overlay) privLearn(now time.Time) {
	pKillTimer.Call(o.hwnd, privAddTimerID) //nolint:errcheck
	h, _, _ := pGetForegroundWindow.Call()
	ws := newWinSys()
	w, ok := ws.read(h)
	switch {
	case !ok || w.Exe == "":
		o.p.Note("Tidak bisa membaca jendela di depan.", now)
	case w.Pid == ws.self:
		o.p.Note("Yang di depan Tunas sendiri. Coba lagi dan klik aplikasinya dalam 3 detik.", now)
	default:
		name := strings.TrimSuffix(w.Exe, filepathExt(w.Exe))
		app := config.PrivacyApp{Name: name, Exe: []string{w.Exe}, Class: w.Class}
		if o.privPrefs.AddApp(o.privCfg.Apps, app) {
			o.log.Info("privacy app added", "app", name, "exe", w.Exe, "class", w.Class) // never the title
			o.privApply(now)
			o.p.Note("Tirai dipasang untuk "+name+".", now)
		} else {
			o.p.Note(name+" sudah ada di daftar tirai.", now)
		}
	}
	o.sync(now)
}

func filepathExt(s string) string {
	if i := strings.LastIndexByte(s, '.'); i > 0 {
		return s[i:]
	}
	return ""
}
