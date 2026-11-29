package agent

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"context"

	"github.com/ardwiinoo/tunas/modes"
)

type fakePower struct {
	st    PowerStatus
	err   error
	calls int
}

func (f *fakePower) PowerStatus() (PowerStatus, error) { f.calls++; return f.st, f.err }

type batteryRig struct {
	a     *Agent
	power *fakePower
	now   time.Time
	said  []string
}

// Monday 2026-11-30 10:00: no quiet hours, no do-not-disturb.
func newBatteryRig(t *testing.T) *batteryRig {
	t.Helper()
	r := &batteryRig{power: &fakePower{st: PowerStatus{HasBattery: true, Percent: 80}}, now: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	r.a = &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler), Power: r.power}
	r.a.init()
	r.a.Now = func() time.Time { return r.now }
	r.a.OnSay = func(text string, d time.Duration) {
		if d != batteryShowFor {
			t.Errorf("shown for %v", d)
		}
		r.said = append(r.said, text)
	}
	r.a.SetBatteryLines(map[string][]string{"warn": {"Baterainya tinggal {n}%, colok dong."}, "kritis": {"Baterai {n}%! Colok sekarang ya."}})
	return r
}

// look advances 30 s (one look at the battery) with the given reading.
func (r *batteryRig) look(st PowerStatus) {
	r.power.st = st
	r.now = r.now.Add(batteryCheckEvery)
	r.a.stepBattery(context.Background(), r.now, false)
}

func onBattery(pct int) PowerStatus { return PowerStatus{HasBattery: true, Percent: pct} }

func TestBatteryWarnsAtTwentyAndAgainAtTenAfterThePause(t *testing.T) {
	r := newBatteryRig(t)
	r.look(onBattery(21))
	if len(r.said) != 0 {
		t.Fatal("warned at 21%")
	}
	r.look(onBattery(20))
	if len(r.said) != 1 || r.said[0] != "Baterainya tinggal 20%, colok dong." {
		t.Fatalf("at 20%%: %q", r.said)
	}
	// slowly down: nothing more until 10%
	for pct := 19; pct >= 11; pct-- {
		r.now = r.now.Add(4 * time.Minute)
		r.look(onBattery(pct))
	}
	if len(r.said) != 1 {
		t.Fatalf("repeated before 10%%: %q", r.said)
	}
	r.look(onBattery(10)) // well over 30 minutes since the first
	if len(r.said) != 2 || r.said[1] != "Baterai 10%! Colok sekarang ya." {
		t.Fatalf("at 10%%: %q", r.said)
	}
	// and no third one while it keeps falling
	for pct := 9; pct >= 1; pct-- {
		r.now = r.now.Add(40 * time.Minute)
		r.look(onBattery(pct))
	}
	if len(r.said) != 2 {
		t.Fatalf("a third warning: %q", r.said)
	}
}

func TestBatteryPauseBetweenWarnings(t *testing.T) {
	r := newBatteryRig(t)
	r.look(onBattery(20))
	r.look(onBattery(9)) // 30 s later: too soon for the second
	if len(r.said) != 1 {
		t.Fatalf("a second warning inside the pause: %q", r.said)
	}
	r.now = r.now.Add(28 * time.Minute)
	r.look(onBattery(9)) // 29 minutes after the first warning
	if len(r.said) != 1 {
		t.Fatal("the pause is 30 minutes")
	}
	r.now = r.now.Add(30 * time.Second)
	r.look(onBattery(8)) // exactly 30 minutes
	if len(r.said) != 2 || !strings.Contains(r.said[1], "8%") {
		t.Fatalf("after the pause: %q", r.said)
	}
	// the pause is configurable
	r2 := newBatteryRig(t)
	r2.a.Cfg.Battery.GapMinutes = 5
	r2.look(onBattery(20))
	r2.now = r2.now.Add(5 * time.Minute)
	r2.look(onBattery(10))
	if len(r2.said) != 2 {
		t.Fatalf("with a 5-minute pause: %q", r2.said)
	}
}

func TestBatteryStartsLowAndSkipsTheFirstWarning(t *testing.T) {
	r := newBatteryRig(t)
	r.look(onBattery(8)) // the agent starts, or the owner unplugs, already at 8%
	if len(r.said) != 1 || !strings.Contains(r.said[0], "8%") || !strings.Contains(r.said[0], "Colok sekarang") {
		t.Fatalf("said %q", r.said)
	}
	r.now = r.now.Add(time.Hour)
	r.look(onBattery(7))
	if len(r.said) != 1 {
		t.Fatal("the 20% warning came after the 10% one")
	}
}

func TestBatteryQuietWhenThereIsNothingToWarnAbout(t *testing.T) {
	cases := map[string]PowerStatus{
		"a desktop without a battery": {HasBattery: false, OnAC: true, Percent: -1},
		"a desktop that reports 5%":   {HasBattery: false, Percent: 5},
		"charging at 15%":             {HasBattery: true, OnAC: true, Charging: true, Percent: 15},
		"on the charger at 5%":        {HasBattery: true, OnAC: true, Percent: 5},
		"charging flag without AC":    {HasBattery: true, Charging: true, Percent: 5},
		"unknown percentage":          {HasBattery: true, Percent: -1},
		"nonsense percentage":         {HasBattery: true, Percent: 140},
		"21%":                         onBattery(21),
		"full":                        onBattery(100),
	}
	for name, st := range cases {
		r := newBatteryRig(t)
		for i := 0; i < 5; i++ {
			r.look(st)
		}
		if len(r.said) != 0 {
			t.Errorf("%s: %q", name, r.said)
		}
	}
	// a failing read says nothing and does not break the next one
	r := newBatteryRig(t)
	r.power.err = errors.New("no")
	r.look(onBattery(5))
	r.power.err = nil
	r.look(onBattery(5))
	if len(r.said) != 1 {
		t.Fatalf("after a failed read: %q", r.said)
	}
	// no source on this system, or switched off in config.yaml
	r = newBatteryRig(t)
	r.a.Power = nil
	r.a.stepBattery(context.Background(), r.now, false)
	r.a.Power = r.power
	r.a.Cfg.Battery.Enabled = false
	r.look(onBattery(5))
	if len(r.said) != 0 {
		t.Fatalf("disabled: %q", r.said)
	}
}

func TestBatteryWarnsAgainAfterACharge(t *testing.T) {
	r := newBatteryRig(t)
	r.look(onBattery(20))
	r.look(PowerStatus{HasBattery: true, OnAC: true, Charging: true, Percent: 25}) // plugged in
	r.now = r.now.Add(time.Hour)
	r.look(onBattery(60))
	r.now = r.now.Add(time.Hour)
	r.look(onBattery(19)) // the next discharge
	if len(r.said) != 2 || !strings.Contains(r.said[1], "19%") {
		t.Fatalf("said %q", r.said)
	}
	// unplugged again right away at 15% after a plug that did not get above 20%: charging resets too
	r2 := newBatteryRig(t)
	r2.look(onBattery(18))
	r2.look(PowerStatus{HasBattery: true, OnAC: true, Percent: 18})
	r2.now = r2.now.Add(31 * time.Minute)
	r2.look(onBattery(17))
	if len(r2.said) != 2 {
		t.Fatalf("after replugging: %q", r2.said)
	}
}

func TestBatteryWaitsForTheAmbientGate(t *testing.T) {
	r := newBatteryRig(t)
	r.a.SetServerDND(r.now.Add(10 * time.Minute))
	r.look(onBattery(20))
	if len(r.said) != 0 || r.a.AmbientUsed(r.now) != 0 {
		t.Fatalf("shown during do-not-disturb: %q", r.said)
	}
	// still held, and the level falls: when the gate opens the 10% text is used
	r.now = r.now.Add(11 * time.Minute)
	r.a.SetServerDND(time.Time{})
	r.look(onBattery(9))
	if len(r.said) != 1 || !strings.Contains(r.said[0], "9%") || !strings.Contains(r.said[0], "Colok sekarang") {
		t.Fatalf("after do-not-disturb: %q", r.said)
	}
	if r.a.AmbientUsed(r.now) != 1 {
		t.Fatalf("a warning must use one bubble of the budget, used %d", r.a.AmbientUsed(r.now))
	}
	// a focus session and quiet hours hold it back too
	r2 := newBatteryRig(t)
	r2.a.StartFocus(context.Background(), 25, "", time.Time{}) //nolint:errcheck
	r2.look(onBattery(15))
	if len(r2.said) != 0 {
		t.Fatal("warned during a focus session")
	}
	r3 := newBatteryRig(t)
	r3.now = time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	r3.look(onBattery(15))
	if len(r3.said) != 0 {
		t.Fatal("warned in quiet hours")
	}
	// an exhausted budget: the battery warning is the last to give way, but it does
	r4 := newBatteryRig(t)
	for r4.a.AmbientTake(context.Background(), "sapaan", r4.now) {
	}
	r4.look(onBattery(15))
	if len(r4.said) != 1 {
		t.Fatalf("with the greetings' share used up: %q", r4.said)
	}
}

func TestBatteryOnlyLooksWhenTheOwnerIsThereAndNotTooOften(t *testing.T) {
	r := newBatteryRig(t)
	r.power.st = onBattery(15)
	r.a.stepBattery(context.Background(), r.now, true) // idle
	if r.power.calls != 0 || len(r.said) != 0 {
		t.Fatal("looked while the owner was away")
	}
	for i := 0; i < 10; i++ { // samples every 10 s for 100 s
		r.now = r.now.Add(10 * time.Second)
		r.a.stepBattery(context.Background(), r.now, false)
	}
	if r.power.calls != 4 { // at 10 s, 40 s, 70 s, 100 s
		t.Fatalf("read the battery %d times in 100 s", r.power.calls)
	}
}

func TestInterpretPowerStatus(t *testing.T) {
	// the byte values are the ones in the Microsoft documentation of SYSTEM_POWER_STATUS
	for name, c := range map[string]struct {
		ac, flag, pct byte
		want          PowerStatus
	}{
		"on AC, charging":      {1, 8, 50, PowerStatus{HasBattery: true, OnAC: true, Charging: true, Percent: 50}},
		"on battery, low":      {0, 2, 25, PowerStatus{HasBattery: true, Percent: 25}},
		"on battery, critical": {0, 4, 4, PowerStatus{HasBattery: true, Percent: 4}},
		"high":                 {0, 1, 90, PowerStatus{HasBattery: true, Percent: 90}},
		"balanced (flag 0)":    {0, 0, 50, PowerStatus{HasBattery: true, Percent: 50}},
		"no system battery":    {1, 128, 255, PowerStatus{OnAC: true, Percent: -1}},
		"unknown battery flag": {255, 255, 255, PowerStatus{Percent: -1}},
		"unknown percentage":   {0, 1, 255, PowerStatus{HasBattery: true, Percent: -1}},
		"charging and low":     {1, 10, 15, PowerStatus{HasBattery: true, OnAC: true, Charging: true, Percent: 15}},
	} {
		if got := interpretPower(c.ac, c.flag, c.pct); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestBatteryLinesAreValidAndKeepTheirPlaceholder(t *testing.T) {
	ms, err := modes.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"warn", "kritis"} {
		lines := ms["baterai"].Lines[group]
		if len(lines) < 4 {
			t.Fatalf("lines.%s has %d lines: the last-three rule needs room", group, len(lines))
		}
		for _, l := range lines {
			if !strings.Contains(l, "{n}") {
				t.Errorf("%q has no {n}", l)
			}
		}
	}
	r := newBatteryRig(t)
	r.a.SetBatteryLines(ms["baterai"].Lines)
	for i, pct := range []int{20, 9} {
		r.now = r.now.Add(time.Hour)
		r.look(onBattery(pct))
		if len(r.said) != i+1 || strings.Contains(r.said[i], "{n}") || !strings.Contains(r.said[i], "%") {
			t.Fatalf("said %q", r.said)
		}
	}
}

// Battery data stays on the laptop (PRD 12): nothing of it may be in what the
// agent sends, and the server has no place to keep it.
func TestBatteryNeverLeavesTheLaptop(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal/api", "internal/agentstats", "internal/store", "internal/status", "internal/ops", "migrations", "cmd/server"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			low := strings.ToLower(string(b))
			for _, bad := range []string{"battery", "baterai", "powerstatus", "getsystempowerstatus"} {
				if strings.Contains(low, bad) {
					t.Errorf("%s mentions %q: battery data must stay on the laptop", filepath.ToSlash(path), bad)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// and the agent's own upload code (client.go, status.go: heartbeat, activity, stats) does not touch it
	for _, f := range []string{"client.go", "buffer.go", "procstats.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(b)), "battery") {
			t.Errorf("%s mentions the battery", f)
		}
	}
}
