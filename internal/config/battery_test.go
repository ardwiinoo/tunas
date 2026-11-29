package config

import (
	"strings"
	"testing"
)

func TestBatteryDefaultsAndValidation(t *testing.T) {
	c, err := ParseAgent([]byte("server_url: https://tunas.example\n"))
	if err != nil {
		t.Fatal(err)
	}
	if b := c.Battery; !b.Enabled || b.WarnPercent != 20 || b.CriticalPercent != 10 || b.GapMinutes != 30 {
		t.Fatalf("defaults = %+v", b)
	}
	c, err = ParseAgent([]byte("server_url: https://tunas.example\nbattery:\n  warn_percent: 25\n  enabled: false\n"))
	if err != nil || c.Battery.WarnPercent != 25 || c.Battery.Enabled || c.Battery.CriticalPercent != 10 {
		t.Fatalf("override = %+v %v", c.Battery, err)
	}
	for yaml, want := range map[string]string{
		"battery: {warn_percent: 10}":     "critical_percent < warn_percent",
		"battery: {critical_percent: 20}": "critical_percent < warn_percent",
		"battery: {critical_percent: 1}":  "2 <= critical_percent",
		"battery: {warn_percent: 80}":     "warn_percent <= 50",
		"battery: {gap_minutes: 0}":       "gap_minutes",
		"battery: {gap_minutes: 1000}":    "gap_minutes",
	} {
		_, err := ParseAgent([]byte("server_url: https://tunas.example\n" + yaml + "\n"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", yaml, err, want)
		}
	}
}
