//go:build windows

package overlay

import (
	"encoding/json"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/ardwiinoo/tunas/internal/config"
)

// ConfigurePrivacy sets the privacy curtain from the config (call before Run).
func (o *Overlay) ConfigurePrivacy(cfg config.AgentPrivacy) { o.privCfg = cfg }

// privStart creates the curtains' windows and hooks. It costs nothing while no window of a
// listed app is open: the hooks wake it only for the events that concern such a window, and
// the slow scan (3 s) is a backup for a missed event.
func (o *Overlay) privStart() {
	painter, err := newWinPainter(o.privCfg.Strength)
	if err != nil {
		o.log.Warn("privacy curtain unavailable", "err", err.Error())
		return
	}
	o.privPainter = painter
	o.priv = NewPrivacy(newWinSys(), painter, o.log, windows.GetCurrentProcessId())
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
	o.privHooks = installHooks()
	if len(o.privHooks) == 0 {
		o.log.Warn("privacy curtain: no window hooks, only the 3 s scan")
	}
	o.privSchedule(time.Now())
}

func (o *Overlay) animationsOn() bool { return !o.p.NoAnimations }

func (o *Overlay) privStop() {
	for _, h := range o.privHooks {
		pUnhookWinEvent.Call(h) //nolint:errcheck
	}
	o.privHooks = nil
	if o.privHotkeyOK {
		pUnregisterHotKey.Call(o.hwnd, privHotkeyID) //nolint:errcheck
	}
	pKillTimer.Call(o.hwnd, privTimerID) //nolint:errcheck
	if o.priv != nil {
		o.priv.Configure(o.privCfg, PrivacyPrefs{}, true, false, time.Now()) // removes every curtain
	}
	if o.privPainter != nil {
		o.privPainter.close()
	}
}

// privSchedule sets the timer to the rate the curtains want: 20 a second while a covered
// window is closed, less while it is open, the slow scan otherwise.
func (o *Overlay) privSchedule(now time.Time) {
	if o.priv == nil {
		return
	}
	next := o.priv.Tick(now)
	if o.privDirty {
		next = min(next, privEventMinGap)
	}
	if next != o.privEvery {
		o.privEvery = next
		pSetTimer.Call(o.hwnd, privTimerID, uintptr(next.Milliseconds()), 0) //nolint:errcheck
	}
}

// privTick runs on the timer.
func (o *Overlay) privTick(now time.Time) {
	if o.privDirty {
		o.privDirty = false
		o.priv.Event(EvForeground, 0, now) // lay every curtain out again
	}
	o.privSchedule(now)
}

// privEvent turns a window event into a curtain event. Position changes are at most one
// in 16 ms for a window (about 60 a second); the rest wait for the next timer tick.
func (o *Overlay) privEvent(event uint32, h uintptr, idObject int32) {
	now := time.Now()
	switch event {
	case eventSystemForeground:
		o.priv.Event(EvForeground, h, now)
	case eventObjectShow:
		if idObject == objidWindow && o.isRoot(h) {
			o.priv.Event(EvShow, h, now)
		}
	case eventObjectHide, eventObjectDestroy:
		if idObject == objidWindow {
			o.priv.Event(EvGone, h, now)
		}
	case eventObjectLocation, eventSystemMoveSizeBeg, eventSystemMoveSizeEnd, eventSystemMinimizeBeg, eventSystemMinimizeEnd:
		if event == eventObjectLocation && idObject != objidWindow {
			return // a caret or the mouse cursor moved
		}
		if !o.priv.Tracks(h) {
			return
		}
		if now.Sub(o.privLastMove) < privEventMinGap {
			o.privDirty = true
			return
		}
		o.privLastMove = now
		o.priv.Event(EvChange, h, now)
	}
	o.privSchedule(now)
}

func (o *Overlay) isRoot(h uintptr) bool {
	r, _, _ := pGetAncestor.Call(h, gaRoot)
	return r == h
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
	m := PrivacyMenu{Show: true, Enabled: eff.Enabled, Paused: o.priv.Paused(), Zone: eff.Zone, Reveal: eff.Reveal,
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
