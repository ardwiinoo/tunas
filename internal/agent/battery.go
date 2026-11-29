package agent

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The battery warning (PRD Fase 12e). It only looks at this laptop's own power
// state; nothing about the battery is ever sent to the server.

// PowerStatus is the laptop's power state.
type PowerStatus struct {
	HasBattery bool // false on a desktop (or when Windows cannot tell)
	OnAC       bool // the charger is plugged in
	Charging   bool
	Percent    int // 0..100, -1 when unknown
	// BatterySaver: Windows battery saver is on ("save resources where
	// possible"); the character then rests its animations (Fase 14a).
	BatterySaver bool
}

// PowerSource reads the power state (GetSystemPowerStatus on Windows; faked in tests).
type PowerSource interface {
	PowerStatus() (PowerStatus, error)
}

// Battery warning defaults (config.yaml battery.*).
const (
	batteryCheckEvery = 30 * time.Second
	batteryShowFor    = 8 * time.Second
	linesBatteryWarn  = "warn"
	linesBatteryLow   = "kritis"
)

type batteryState struct {
	mu       sync.Mutex
	lines    map[string][]string
	picker   LinePicker
	checked  time.Time
	warned   bool      // the first warning of this discharge was shown
	critical bool      // the second one was shown
	lastAt   time.Time // when the last warning was shown
}

// SetBatteryLines gives the sentences of the warnings (modes/baterai.yaml);
// "{n}" in a line is replaced by the percentage.
func (a *Agent) SetBatteryLines(lines map[string][]string) {
	a.battery.mu.Lock()
	a.battery.lines = lines
	a.battery.mu.Unlock()
}

// batteryWarning decides, from one reading, which warning (if any) is due: 0
// none, otherwise the threshold that was crossed (warn_percent, critical_percent).
// It does not change state; markBatteryShown does that once the bubble was allowed.
func (a *Agent) batteryWarning(st PowerStatus, now time.Time) int {
	c := a.Cfg.Battery
	b := &a.battery
	if !c.Enabled || !st.HasBattery || st.OnAC || st.Charging || st.Percent < 0 || st.Percent > 100 {
		return 0
	}
	switch {
	case st.Percent <= c.CriticalPercent && !b.critical:
	case st.Percent <= c.WarnPercent && !b.warned:
	default:
		return 0
	}
	if !b.lastAt.IsZero() && now.Sub(b.lastAt) < time.Duration(c.GapMinutes)*time.Minute {
		return 0
	}
	if st.Percent <= c.CriticalPercent {
		return c.CriticalPercent
	}
	return c.WarnPercent
}

// BatteryText is the warning for a reading: a line from modes/baterai.yaml
// with the percentage filled in.
func (a *Agent) batteryText(level, percent int) string {
	group, fb := linesBatteryWarn, "Baterainya tinggal {n}%, colok dong."
	if level <= a.Cfg.Battery.CriticalPercent {
		group, fb = linesBatteryLow, "Baterai {n}%! Colok sekarang ya."
	}
	return strings.ReplaceAll(a.battery.picker.Pick(a.battery.lines[group], fb), "{n}", strconv.Itoa(percent))
}

// stepBattery looks at the power state every 30 seconds and shows a warning
// through the ambient gate when one is due. A warning the gate holds back is
// tried again at the next look (the percentage may have fallen further).
func (a *Agent) stepBattery(ctx context.Context, now time.Time, idle bool) {
	if a.Power == nil || idle {
		return
	}
	b := &a.battery
	b.mu.Lock()
	if !b.checked.IsZero() && now.Sub(b.checked) < batteryCheckEvery {
		b.mu.Unlock()
		return
	}
	b.checked = now
	st, err := a.Power.PowerStatus()
	if err != nil {
		b.mu.Unlock()
		return
	}
	if st.OnAC || st.Charging || (st.HasBattery && st.Percent > a.Cfg.Battery.WarnPercent) {
		b.warned, b.critical = false, false // the next discharge warns again
	}
	level := a.batteryWarning(st, now)
	if level == 0 || !a.AmbientTake(ctx, "baterai", now) {
		b.mu.Unlock()
		return
	}
	b.warned, b.lastAt = true, now
	if level <= a.Cfg.Battery.CriticalPercent {
		b.critical = true
		a.startle()
	}
	text := a.batteryText(level, st.Percent)
	b.mu.Unlock()
	a.Log.Info("battery warning", "level", level)
	if a.OnSay != nil {
		a.OnSay(text, batteryShowFor)
	}
}

// interpretPower turns the three bytes of SYSTEM_POWER_STATUS into a PowerStatus
// (values from the Microsoft documentation: ACLineStatus 1 = online, 255 = unknown;
// BatteryFlag 8 = charging, 128 = no system battery, 255 = unknown; BatteryLifePercent
// 0..100, 255 = unknown).
func interpretPower(acLine, batteryFlag, percent byte) PowerStatus {
	p := PowerStatus{Percent: -1}
	p.HasBattery = batteryFlag != 255 && batteryFlag&128 == 0
	p.OnAC = acLine == 1
	p.Charging = batteryFlag != 255 && batteryFlag&8 != 0
	if percent <= 100 {
		p.Percent = int(percent)
	}
	return p
}
