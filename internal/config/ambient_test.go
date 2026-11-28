package config

import (
	"strings"
	"testing"
)

func TestAmbientDefaultsAndOverrides(t *testing.T) {
	c, err := ParseAgent([]byte("server_url: https://tunas.example\n"))
	if err != nil {
		t.Fatal(err)
	}
	a := c.Ambient
	if a.QuietStart != "22:00" || a.QuietEnd != "06:00" || a.BudgetLow != 3 || a.BudgetMid != 8 || a.BudgetHigh != 15 || a.ReminderHoldMinutes != 30 {
		t.Fatalf("defaults = %+v", a)
	}
	for _, want := range []string{"Zoom.exe", "Teams.exe", "Webex.exe", "obs64.exe", "POWERPNT.EXE:slideshow"} {
		found := false
		for _, app := range a.DNDApps {
			found = found || app == want
		}
		if !found {
			t.Errorf("dnd_apps lacks %s", want)
		}
	}
	c, err = ParseAgent([]byte("server_url: https://tunas.example\nambient:\n  quiet_start: \"23:30\"\n  budget_mid: 10\n  budget_high: 20\n  dnd_apps: [Discord.exe]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Ambient.QuietStart != "23:30" || c.Ambient.QuietEnd != "06:00" || c.Ambient.BudgetMid != 10 || len(c.Ambient.DNDApps) != 1 {
		t.Fatalf("overrides = %+v", c.Ambient)
	}
}

func TestAmbientValidation(t *testing.T) {
	for yaml, want := range map[string]string{
		"ambient: {quiet_start: \"25:00\"}":                       "quiet_start must be HH:MM",
		"ambient: {quiet_end: soon}":                              "quiet_end must be HH:MM",
		"ambient: {quiet_start: \"06:00\", quiet_end: \"06:00\"}": "must differ",
		"ambient: {budget_low: 9}":                                "budget_low <= budget_mid",
		"ambient: {budget_high: 99}":                              "<= 50",
		"ambient: {budget_low: 0}":                                "budget_low",
		"ambient: {reminder_hold_minutes: 0}":                     "reminder_hold_minutes",
		"ambient: {reminder_hold_minutes: 500}":                   "reminder_hold_minutes",
	} {
		_, err := ParseAgent([]byte("server_url: https://tunas.example\n" + yaml + "\n"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", yaml, err, want)
		}
	}
}
