package agent

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

// fakeNotify is the Windows notification state, set by the test.
type fakeNotify struct {
	st  NotifState
	err error
}

func (f *fakeNotify) NotifyState() (NotifState, error) { return f.st, f.err }

func ambientRig(t *testing.T) (*Agent, *fakeNotify) {
	t.Helper()
	fn := &fakeNotify{st: NotifAccepts}
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler), Notify: fn}
	a.init()
	return a, fn
}

var noon = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

func takeAll(a *Agent, kind string, now time.Time) int {
	n := 0
	for a.AmbientTake(context.Background(), kind, now) {
		n++
		if n > 100 {
			break
		}
	}
	return n
}

func TestBudgetLevels(t *testing.T) {
	for level, want := range map[string]int{"rendah": 3, "sedang": 8, "tinggi": 15, "": 8, "aneh": 8} {
		a, _ := ambientRig(t)
		a.SetAmbientLevel(level)
		if got := takeAll(a, "baterai", noon); got != want {
			t.Errorf("level %q: %d bubbles, want %d", level, got, want)
		}
		if ok, why := a.AmbientCheck("baterai", noon); ok || why != "budget" {
			t.Errorf("level %q: after the budget: %v %q", level, ok, why)
		}
		if a.AmbientUsed(noon) != want {
			t.Errorf("level %q: used = %d", level, a.AmbientUsed(noon))
		}
	}
	// the numbers come from config.yaml
	a, _ := ambientRig(t)
	a.Cfg.Ambient.BudgetMid = 2
	if got := takeAll(a, "baterai", noon); got != 2 {
		t.Fatalf("configured budget: %d", got)
	}
}

func TestLowPriorityGivesWayFirst(t *testing.T) {
	a, _ := ambientRig(t) // sedang = 8: a greeting (priority 1) may use the first 5, a battery warning all 8
	if got := takeAll(a, "sapaan", noon); got != 5 {
		t.Fatalf("greetings used %d of 8", got)
	}
	if got := takeAll(a, "baterai", noon); got != 3 {
		t.Fatalf("the battery warning got %d of the 3 left", got)
	}
	if got := takeAll(a, "baterai", noon); got != 0 {
		t.Fatal("over budget")
	}
	// priorities between: nudge (3) stops at 7, thirst (2) at 6, overtime question (4) at 8
	for kind, want := range map[string]int{"lembur": 8, "tegur": 7, "haus": 6, "istirahat": 6, "sapaan": 5, "baterai": 8, "lembur_tutup": 8} {
		a, _ := ambientRig(t)
		if got := takeAll(a, kind, noon); got != want {
			t.Errorf("%s: %d, want %d", kind, got, want)
		}
	}
	// low budget: the greeting loses out the most (3 per day: 2 greetings, 3 important)
	a, _ = ambientRig(t)
	a.SetAmbientLevel("rendah")
	if got := takeAll(a, "sapaan", noon); got != 2 {
		t.Fatalf("rendah: greetings %d", got)
	}
}

func TestBudgetResetsEachDayAndSurvivesARestart(t *testing.T) {
	a, _ := ambientRig(t)
	takeAll(a, "baterai", noon)
	if ok, _ := a.AmbientCheck("baterai", noon.Add(time.Hour)); ok {
		t.Fatal("budget is back within the day")
	}
	b := &Agent{Cfg: testCfg(), Buf: a.Buf, Log: slog.New(slog.DiscardHandler)} // restarted
	b.init()
	if ok, why := b.AmbientCheck("baterai", noon.Add(time.Hour)); ok || why != "budget" {
		t.Fatalf("a restart gave the budget back: %v %q", ok, why)
	}
	if ok, _ := b.AmbientCheck("baterai", noon.AddDate(0, 0, 1)); !ok {
		t.Fatal("the next day has no budget")
	}
	if b.AmbientUsed(noon.AddDate(0, 0, 1)) != 0 {
		t.Fatal("used is not reset on a new day")
	}
}

func TestQuietHours(t *testing.T) {
	a, _ := ambientRig(t)
	at := func(h, m int) time.Time { return time.Date(2026, 11, 27, h, m, 0, 0, time.UTC) }
	for _, c := range []struct {
		t     time.Time
		quiet bool
	}{
		{at(21, 59), false}, {at(22, 0), true}, {at(23, 59), true}, {at(0, 0), true}, {at(5, 59), true}, {at(6, 0), false}, {at(12, 0), false},
	} {
		ok, why := a.AmbientCheck("baterai", c.t)
		if ok == c.quiet || (c.quiet && why != "quiet") {
			t.Errorf("%s: ok=%v why=%q, want quiet=%v", c.t.Format("15:04"), ok, why, c.quiet)
		}
	}
	// a window that does not cross midnight
	a.Cfg.Ambient.QuietStart, a.Cfg.Ambient.QuietEnd = "13:00", "14:00"
	if ok, _ := a.AmbientCheck("baterai", at(13, 30)); ok {
		t.Fatal("13:30 is quiet")
	}
	if ok, _ := a.AmbientCheck("baterai", at(23, 0)); !ok {
		t.Fatal("23:00 is not quiet with a 13:00-14:00 window")
	}
	if got := takeAll(a, "baterai", at(13, 30)); got != 0 {
		t.Fatal("quiet hours used the budget")
	}
}

func TestWindowsNotificationState(t *testing.T) {
	a, fn := ambientRig(t)
	cases := []struct {
		st   NotifState
		why  string // "" = bubbles may show
		name string
	}{
		{NotifBusy, "dnd:windows", "busy / full screen / presentation settings"},
		{NotifD3DFullScr, "dnd:windows", "Direct3D full screen"},
		{NotifPresentation, "dnd:windows", "presentation mode"},
		{NotifNotPresent, "dnd:away", "locked or screen saver"},
		{NotifAccepts, "", "normal"},
		{NotifQuietTime, "", "first hour after a first logon is not do-not-disturb"},
		{NotifApp, "", "a Store app"},
		{NotifUnknown, "", "unknown"},
	}
	for _, c := range cases {
		fn.st = c.st
		ok, why := a.AmbientCheck("baterai", noon)
		if (c.why == "") != ok || why != c.why {
			t.Errorf("%s (%d): ok=%v why=%q, want %q", c.name, c.st, ok, why, c.why)
		}
	}
	fn.st, fn.err = NotifBusy, errors.New("shell32 failed")
	if ok, _ := a.AmbientCheck("baterai", noon); !ok {
		t.Fatal("a failing query must not silence the character for good")
	}
	a.Notify = nil // other systems
	if ok, _ := a.AmbientCheck("baterai", noon); !ok {
		t.Fatal("no source = normal")
	}
	if NotifBusy != 2 || NotifD3DFullScr != 3 || NotifPresentation != 4 || NotifAccepts != 5 || NotifQuietTime != 6 || NotifNotPresent != 1 || NotifApp != 7 {
		t.Fatal("enumerator values differ from the Microsoft documentation")
	}
}

func TestDNDApps(t *testing.T) {
	a, fn := ambientRig(t)
	for _, app := range []string{"Zoom.exe", "zoom.exe", "ms-teams.exe", "Teams.exe", "Webex.exe", "obs64.exe"} {
		a.noteForeground(app)
		if ok, why := a.AmbientCheck("baterai", noon); ok || why != "dnd:app" {
			t.Errorf("%s: ok=%v why=%q", app, ok, why)
		}
	}
	for _, app := range []string{"Code.exe", "chrome.exe", ""} {
		a.noteForeground(app)
		if ok, _ := a.AmbientCheck("baterai", noon); !ok {
			t.Errorf("%s held the bubbles back", app)
		}
	}
	// PowerPoint only counts during a slideshow, which Windows reports as a full screen
	a.noteForeground("POWERPNT.EXE")
	if ok, _ := a.AmbientCheck("baterai", noon); !ok {
		t.Fatal("PowerPoint in normal editing held the bubbles back")
	}
	fn.st = NotifBusy
	if ok, why := a.AmbientCheck("baterai", noon); ok || why == "" {
		t.Fatal("a slideshow must hold the bubbles back")
	}
	// the list is configurable
	fn.st = NotifAccepts
	a.Cfg.Ambient.DNDApps = []string{"Discord.exe"}
	a.noteForeground("discord.exe")
	if ok, _ := a.AmbientCheck("baterai", noon); ok {
		t.Fatal("a configured app did not count")
	}
	a.noteForeground("zoom.exe")
	if ok, _ := a.AmbientCheck("baterai", noon); !ok {
		t.Fatal("an app that left the list still counts")
	}
}

func TestManualAndServerDoNotDisturb(t *testing.T) {
	ctx := context.Background()
	a, _ := ambientRig(t)
	a.SetDND(ctx, noon.Add(30*time.Minute))
	if ok, why := a.AmbientCheck("baterai", noon); ok || why != "dnd:manual" {
		t.Fatalf("manual: %v %q", ok, why)
	}
	if ok, _ := a.AmbientCheck("baterai", noon.Add(31*time.Minute)); !ok {
		t.Fatal("still silent after the window")
	}
	// it survives a restart
	b := &Agent{Cfg: testCfg(), Buf: a.Buf, Log: slog.New(slog.DiscardHandler)}
	b.init()
	if u := b.DNDUntil(noon); !u.Equal(noon.Add(30 * time.Minute)) {
		t.Fatalf("after a restart: %v", u)
	}
	// the server's /dnd and the tray's together: the later end counts
	b.SetServerDND(noon.Add(2 * time.Hour))
	if u := b.DNDUntil(noon); !u.Equal(noon.Add(2 * time.Hour)) {
		t.Fatalf("until = %v", u)
	}
	if still := b.ClearLocalDND(ctx, noon); !still {
		t.Fatal("the server's /dnd is still on and the tray must say so")
	}
	if u := b.DNDUntil(noon); !u.Equal(noon.Add(2 * time.Hour)) {
		t.Fatal("clearing the tray's window removed the server's")
	}
	b.SetServerDND(time.Time{}) // /dnd off
	if !b.DNDUntil(noon).IsZero() {
		t.Fatal("still on after /dnd off")
	}
	if ok, _ := b.AmbientCheck("baterai", noon); !ok {
		t.Fatal("still silent")
	}
	// /dnd from the server arrives through the state
	b.setAmbient(&[]time.Time{noon.Add(time.Hour)}[0], "tinggi")
	if ok, why := b.AmbientCheck("baterai", noon); ok || why != "dnd:manual" {
		t.Fatalf("server dnd: %v %q", ok, why)
	}
	b.setAmbient(nil, "")
	if ok, _ := b.AmbientCheck("baterai", noon); !ok {
		t.Fatal("setAmbient(nil) did not end it")
	}
}

func TestStartDNDKinds(t *testing.T) {
	ctx := context.Background()
	a, _ := ambientRig(t)
	if u := a.StartDND(ctx, "30m", noon); !u.Equal(noon.Add(30 * time.Minute)) {
		t.Fatalf("30m = %v", u)
	}
	if u := a.StartDND(ctx, "1h", noon); !u.Equal(noon.Add(time.Hour)) {
		t.Fatalf("1h = %v", u)
	}
	if u := a.StartDND(ctx, "tomorrow", noon); u.Format("2006-01-02 15:04") != "2026-11-28 08:00" {
		t.Fatalf("tomorrow = %v", u)
	}
	a.setOvertimeState(&OvertimeState{WorkStart: "09:30", WorkEnd: "17:00"})
	if u := a.StartDND(ctx, "tomorrow", noon); u.Format("15:04") != "09:30" {
		t.Fatalf("tomorrow follows the work start: %v", u)
	}
}

func TestDueReminderIsHeldDuringDNDForAtMostTheHoldTime(t *testing.T) {
	ctx := context.Background()
	a, _ := ambientRig(t)
	show := func(now time.Time) string {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.nextReminder(now)
		return a.reminder
	}
	a.SetDND(ctx, noon.Add(3*time.Hour))
	a.mu.Lock()
	a.queueReminder(1, "minum obat", 0, noon)
	a.mu.Unlock()
	for _, m := range []int{0, 1, 10, 29} {
		if got := show(noon.Add(time.Duration(m) * time.Minute)); got != "" {
			t.Fatalf("shown %d minutes into do-not-disturb: %q", m, got)
		}
	}
	if got := show(noon.Add(30 * time.Minute)); got != "minum obat" {
		t.Fatalf("not shown after the 30-minute hold: %q", got)
	}

	// do-not-disturb that ends earlier releases it at once
	a2, _ := ambientRig(t)
	a2.SetDND(ctx, noon.Add(10*time.Minute))
	a2.mu.Lock()
	a2.queueReminder(2, "rapat", 0, noon)
	a2.mu.Unlock()
	show2 := func(now time.Time) string {
		a2.mu.Lock()
		defer a2.mu.Unlock()
		a2.nextReminder(now)
		return a2.reminder
	}
	if show2(noon.Add(9*time.Minute)) != "" {
		t.Fatal("shown during do-not-disturb")
	}
	if got := show2(noon.Add(11 * time.Minute)); got != "rapat" {
		t.Fatalf("not released when do-not-disturb ended: %q", got)
	}

	// without do-not-disturb a reminder shows at once, also in quiet hours (it is not ambient)
	a3, _ := ambientRig(t)
	night := time.Date(2026, 11, 27, 23, 30, 0, 0, time.UTC)
	a3.mu.Lock()
	a3.queueReminder(3, "tidur", 0, night)
	got := a3.reminder
	a3.mu.Unlock()
	if got != "tidur" {
		t.Fatalf("a reminder in quiet hours was held: %q", got)
	}
	// the hold time is configurable
	a4, _ := ambientRig(t)
	a4.Cfg.Ambient.ReminderHoldMinutes = 5
	a4.SetDND(ctx, noon.Add(3*time.Hour))
	a4.mu.Lock()
	a4.queueReminder(4, "x", 0, noon)
	a4.mu.Unlock()
	a4.mu.Lock()
	a4.nextReminder(noon.Add(5 * time.Minute))
	got = a4.reminder
	a4.mu.Unlock()
	if got != "x" {
		t.Fatal("the configured hold was not used")
	}
}

func TestNudgeObeysTheAmbientRules(t *testing.T) {
	e := newDomEnv(t)
	fn := &fakeNotify{st: NotifAccepts}
	e.a.Notify = fn
	e.a.SetDomains(true)
	e.a.setDomainRules(nil, map[string]string{"youtube.com": "distract"})
	e.a.OnTab("youtube.com", e.now)

	// a full screen holds it back: the budget is not used either
	fn.st = NotifD3DFullScr
	e.tick(t, 31*time.Minute)
	if len(e.nudges) != 0 || e.a.AmbientUsed(e.now) != 0 {
		t.Fatalf("nudged in a full screen game: %v (used %d)", e.nudges, e.a.AmbientUsed(e.now))
	}
	// back to normal, and past the cooldown: it fires once and uses the budget
	fn.st = NotifAccepts
	e.tick(t, 50*time.Minute)
	if len(e.nudges) != 1 || e.a.AmbientUsed(e.now) != 1 {
		t.Fatalf("nudges %v, used %d", e.nudges, e.a.AmbientUsed(e.now))
	}
}

func TestNoAmbientBubbleBypassesTheGate(t *testing.T) {
	// Every place that shows a bubble nobody asked for must go through AmbientTake
	// (the overtime question, its closing question and the distraction nudge do).
	// This guards the list: adding a kind without a priority is a mistake.
	for _, kind := range []string{"tegur", "lembur", "lembur_tutup"} {
		if _, ok := ambientPriority[kind]; !ok {
			t.Errorf("%q has no priority", kind)
		}
	}
	for kind, p := range ambientPriority {
		if p < 1 || p > maxPriority {
			t.Errorf("%q priority %d out of range", kind, p)
		}
	}
}
