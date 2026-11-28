package agent

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type dayFake struct {
	API  // the rest of the API is never called
	mu   sync.Mutex
	info DayInfo
	err  error
	n    int
}

func (d *dayFake) PostActivity(context.Context, []Bucket) error { return nil }

func (d *dayFake) Day(context.Context) (DayInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.n++
	return d.info, d.err
}

type greetRig struct {
	a     *Agent
	api   *dayFake
	now   time.Time
	said  []string
	asks  []ChoiceAsk
	shown []time.Duration
}

// Monday 2026-11-30, working hours 08:00-17:00.
func newGreetRig(t *testing.T) *greetRig {
	t.Helper()
	g := &greetRig{api: &dayFake{info: DayInfo{Date: "2026-11-30", Workday: true, Tasks: 2, Reminders: 1, ActiveMinutes: 440, Worklog: 1}},
		now: time.Date(2026, 11, 30, 8, 30, 0, 0, time.UTC)}
	g.a = &Agent{Cfg: testCfg(), Buf: openBuf(t), API: g.api, Log: slog.New(slog.DiscardHandler)}
	g.a.init()
	g.a.Now = func() time.Time { return g.now }
	g.a.OnSay = func(text string, d time.Duration) { g.said = append(g.said, text); g.shown = append(g.shown, d) }
	g.a.OnAsk = func(q ChoiceAsk) { g.asks = append(g.asks, q) }
	g.a.setOvertimeState(&OvertimeState{WorkStart: "08:00", WorkEnd: "17:00", Workday: true})
	g.a.SetGreetingLines(map[string][]string{
		"pagi": {"Pagi!"}, "siang": {"Halo!"}, "sore": {"Sore!"}, "pulang": {"Udah jam pulang."},
	})
	return g
}

// step runs one active sample and waits for the background fetch that it may have started.
func (g *greetRig) step(idle bool) {
	g.a.stepGreetings(context.Background(), g.now, idle)
	for i := 0; i < 200; i++ {
		g.a.greet.mu.Lock()
		busy := g.a.greet.fetching
		g.a.greet.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestMorningGreetingOncePerWorkday(t *testing.T) {
	g := newGreetRig(t)
	g.step(false) // the first activity asks the server; the greeting follows once the numbers are in
	g.step(false)
	if len(g.said) != 1 || g.said[0] != "Pagi! Hari ini: 2 tugas, 1 pengingat" || g.shown[0] != 8*time.Second {
		t.Fatalf("said %q for %v", g.said, g.shown)
	}
	for i := 0; i < 5; i++ {
		g.now = g.now.Add(time.Minute)
		g.step(false)
	}
	if len(g.said) != 1 {
		t.Fatalf("greeted %d times in a day", len(g.said))
	}
	// the next working day greets again
	g.now = time.Date(2026, 12, 1, 8, 40, 0, 0, time.UTC)
	g.api.mu.Lock()
	g.api.info = DayInfo{Date: "2026-12-01", Workday: true, Tasks: 0, Reminders: 0}
	g.api.mu.Unlock()
	g.step(false)
	g.step(false)
	if len(g.said) != 2 || g.said[1] != "Pagi! Hari ini belum ada tugas atau pengingat." {
		t.Fatalf("next day: %q", g.said)
	}
}

func TestMorningGreetingRules(t *testing.T) {
	// not on a day off
	g := newGreetRig(t)
	g.a.setOvertimeState(&OvertimeState{WorkEnd: "17:00", Workday: false})
	g.step(false)
	g.step(false)
	if len(g.said) != 0 || g.api.n != 0 {
		t.Fatalf("greeted on a day off: %q (%d requests)", g.said, g.api.n)
	}
	// not while idle: the first non-idle sample counts
	g = newGreetRig(t)
	g.step(true)
	g.step(true)
	if len(g.said) != 0 {
		t.Fatal("greeted an idle owner")
	}
	g.step(false)
	g.step(false)
	if len(g.said) != 1 {
		t.Fatalf("not greeted after the first activity: %q", g.said)
	}
	// not before the server state is known
	g = newGreetRig(t)
	g.a.ovt.known = false
	g.step(false)
	g.step(false)
	if len(g.said) != 0 {
		t.Fatal("greeted without knowing the work hours")
	}
	// the opener follows the time of the first activity
	for h, want := range map[int]string{9: "Pagi!", 12: "Halo!", 16: "Sore!"} {
		g = newGreetRig(t)
		g.now = time.Date(2026, 11, 30, h, 0, 0, 0, time.UTC)
		g.step(false)
		g.step(false)
		if len(g.said) != 1 || !strings.HasPrefix(g.said[0], want) {
			t.Errorf("at %02d:00 said %q, want it to start with %q", h, g.said, want)
		}
	}
	// not once the working day is over
	g = newGreetRig(t)
	g.now = time.Date(2026, 11, 30, 17, 1, 0, 0, time.UTC)
	g.step(false)
	g.step(false)
	if len(g.said) != 0 {
		t.Fatalf("a morning greeting after work: %q", g.said)
	}
}

func TestMorningGreetingTomorrowHolidayAndFallback(t *testing.T) {
	g := newGreetRig(t)
	g.api.info.TomorrowHoliday = "Hari Natal"
	g.step(false)
	g.step(false)
	if len(g.said) != 1 || g.said[0] != "Pagi! Hari ini: 2 tugas, 1 pengingat\nBesok libur Hari Natal!" {
		t.Fatalf("said %q", g.said)
	}
	// the server does not answer: wait a few minutes, then greet without numbers
	g = newGreetRig(t)
	g.api.err = errors.New("offline")
	g.step(false)
	g.step(false)
	if len(g.said) != 0 {
		t.Fatalf("greeted at once without numbers: %q", g.said)
	}
	g.now = g.now.Add(5 * time.Minute)
	g.step(false)
	if len(g.said) != 1 || g.said[0] != "Pagi!" {
		t.Fatalf("after the wait: %q", g.said)
	}
}

func TestMorningGreetingUsesTheAmbientGate(t *testing.T) {
	g := newGreetRig(t)
	g.a.SetServerDND(g.now.Add(20 * time.Minute)) // do not disturb until 08:50
	g.step(false)
	g.step(false)
	if len(g.said) != 0 || g.a.AmbientUsed(g.now) != 0 {
		t.Fatalf("greeted during do-not-disturb: %q", g.said)
	}
	g.now = g.now.Add(21 * time.Minute)
	g.a.SetServerDND(time.Time{})
	g.step(false)
	g.step(false)
	if len(g.said) != 1 || g.a.AmbientUsed(g.now) != 1 {
		t.Fatalf("after do-not-disturb: %q, used %d", g.said, g.a.AmbientUsed(g.now))
	}
	// an exhausted budget means no greeting
	g = newGreetRig(t)
	g.a.Cfg.Ambient.BudgetLow, g.a.Cfg.Ambient.BudgetMid, g.a.Cfg.Ambient.BudgetHigh = 1, 1, 1
	g.a.AmbientTake(context.Background(), "baterai", g.now)
	g.step(false)
	g.step(false)
	if len(g.said) != 0 {
		t.Fatal("greeted with no budget left")
	}
}

func TestGreetingSurvivesARestart(t *testing.T) {
	g := newGreetRig(t)
	g.step(false)
	g.step(false)
	if len(g.said) != 1 {
		t.Fatal("not greeted")
	}
	b := &Agent{Cfg: testCfg(), Buf: g.a.Buf, API: g.api, Log: slog.New(slog.DiscardHandler)}
	b.init()
	b.Now = func() time.Time { return g.now }
	b.OnSay = func(text string, _ time.Duration) { g.said = append(g.said, text) }
	b.setOvertimeState(&OvertimeState{WorkEnd: "17:00", Workday: true})
	for i := 0; i < 3; i++ {
		b.stepGreetings(context.Background(), g.now, false)
		time.Sleep(20 * time.Millisecond)
	}
	if len(g.said) != 1 {
		t.Fatalf("greeted again after a restart: %q", g.said)
	}
}

func TestEveningGreetingWhenStillActiveAtWorkEnd(t *testing.T) {
	g := newGreetRig(t)
	g.now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	g.a.greet.MorningDay = "2026-11-30"
	g.step(false) // asks the server
	g.step(false)
	if len(g.asks) != 1 {
		t.Fatalf("asks = %+v", g.asks)
	}
	q := g.asks[0]
	if q.Kind != "sapaan_pulang" || q.Text != "Udah jam pulang. Hari ini aktif 7j 20m, worklog 1 poin" || len(q.Choices) != 2 || q.Choices[0].Label != "Tulis worklog" || !q.Choices[0].Default {
		t.Fatalf("question = %+v", q)
	}
	g.now = g.now.Add(time.Minute)
	g.step(false)
	if len(g.asks) != 1 {
		t.Fatal("two end-of-day greetings")
	}
	// no worklog yet reads as such
	g2 := newGreetRig(t)
	g2.api.info.Worklog = 0
	g2.now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	g2.step(false)
	g2.step(false)
	if len(g2.asks) != 1 || !strings.HasSuffix(g2.asks[0].Text, "aktif 7j 20m, belum ada worklog") {
		t.Fatalf("no worklog: %+v", g2.asks)
	}
}

func TestEveningGreetingRules(t *testing.T) {
	// not when the owner is away at work end
	g := newGreetRig(t)
	g.now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	g.step(true)
	g.step(true)
	if len(g.asks) != 0 {
		t.Fatal("greeted an idle owner at work end")
	}
	// not long after work end (the owner came back late)
	g.now = time.Date(2026, 11, 30, 17, 11, 0, 0, time.UTC)
	g.step(false)
	g.step(false)
	if len(g.asks) != 0 {
		t.Fatal("an end-of-day greeting 11 minutes after work end")
	}
	// not on a day off
	g = newGreetRig(t)
	g.a.setOvertimeState(&OvertimeState{WorkEnd: "17:00", Workday: false})
	g.now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	g.step(false)
	g.step(false)
	if len(g.asks) != 0 {
		t.Fatal("greeted on a day off")
	}
	// the work end follows /jamkerja
	g = newGreetRig(t)
	g.a.setOvertimeState(&OvertimeState{WorkEnd: "18:30", Workday: true})
	g.now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	g.a.greet.MorningDay = "2026-11-30"
	g.step(false)
	g.step(false)
	if len(g.asks) != 0 {
		t.Fatal("greeted at 17:00 with work ending 18:30")
	}
	g.now = time.Date(2026, 11, 30, 18, 30, 0, 0, time.UTC)
	g.step(false)
	g.step(false)
	if len(g.asks) != 1 {
		t.Fatalf("no greeting at the configured work end: %+v", g.asks)
	}
}

// One closing bubble: when the worklog closing reminder will come, the
// greeting is not a bubble of its own but joins it.
func TestEveningGreetingJoinsTheWorklogBubble(t *testing.T) {
	g := newGreetRig(t)
	g.api.info.ClosingPending = true
	g.now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	g.a.greet.MorningDay = "2026-11-30"
	g.step(false)
	g.step(false)
	if len(g.asks) != 0 || len(g.said) != 0 {
		t.Fatalf("a second bubble: asks %v said %v", g.asks, g.said)
	}
	g.now = g.now.Add(30 * time.Minute)
	if got := g.a.greetingFor(g.now); got != "Udah jam pulang. Hari ini aktif 7j 20m, worklog 1 poin" {
		t.Fatalf("greeting for the worklog bubble = %q", got)
	}
	if got := g.a.greetingFor(g.now); got != "" {
		t.Fatalf("the greeting joined two bubbles: %q", got)
	}
	g.step(false)
	if len(g.asks) != 0 {
		t.Fatal("a standalone greeting after it joined the worklog bubble")
	}
}

func TestWorklogBubbleBeforeTheGreetingWasMade(t *testing.T) {
	g := newGreetRig(t)
	g.now = time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC)
	g.step(false) // first sample after work end + window: nothing to ask, but numbers get fetched
	// a closing reminder arrives; the numbers are at hand
	g.a.greet.mu.Lock()
	g.a.greet.info, g.a.greet.infoAt = &g.api.info, g.now
	g.a.greet.mu.Unlock()
	if got := g.a.greetingFor(g.now); !strings.Contains(got, "aktif 7j 20m") {
		t.Fatalf("greeting = %q", got)
	}
	// without numbers there is nothing to add, and no standalone greeting follows either
	h := newGreetRig(t)
	h.now = time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC)
	if got := h.a.greetingFor(h.now); got != "" {
		t.Fatalf("greeting without numbers = %q", got)
	}
	// before work end a worklog reminder carries no greeting
	h.now = time.Date(2026, 11, 30, 10, 30, 0, 0, time.UTC)
	if got := h.a.greetingFor(h.now); got != "" {
		t.Fatalf("a mid-day reminder got a greeting: %q", got)
	}
}

func TestLinePickerNeverRepeatsTheLastThree(t *testing.T) {
	lines := []string{"a", "b", "c", "d", "e"}
	p := &LinePicker{}
	var got []string
	for i := 0; i < 300; i++ {
		l := p.Pick(lines, "x")
		for _, prev := range got[max(0, len(got)-3):] {
			if prev == l {
				t.Fatalf("%q repeats one of the last three: %v", l, got[max(0, len(got)-3):])
			}
		}
		got = append(got, l)
	}
	seen := map[string]bool{}
	for _, l := range got {
		seen[l] = true
	}
	if len(seen) != 5 {
		t.Fatalf("only %d of 5 lines ever picked", len(seen))
	}
	// fewer lines than the memory: still answers; none: the fallback
	q := &LinePicker{}
	for i := 0; i < 10; i++ {
		if l := q.Pick([]string{"saja"}, "x"); l != "saja" {
			t.Fatal(l)
		}
	}
	if (&LinePicker{}).Pick(nil, "cadangan") != "cadangan" {
		t.Fatal("no fallback")
	}
}

func TestGreetingTexts(t *testing.T) {
	cases := []struct {
		d    DayInfo
		want string
	}{
		{DayInfo{Date: "x", Tasks: 1}, "Pagi! Hari ini: 1 tugas"},
		{DayInfo{Date: "x", Reminders: 3}, "Pagi! Hari ini: 3 pengingat"},
		{DayInfo{Date: "x", Tasks: 2, Reminders: 1}, "Pagi! Hari ini: 2 tugas, 1 pengingat"},
		{DayInfo{Date: "x"}, "Pagi! Hari ini belum ada tugas atau pengingat."},
		{DayInfo{}, "Pagi!"},
		{DayInfo{Date: "x", Tasks: 1, TomorrowHoliday: "Natal"}, "Pagi! Hari ini: 1 tugas\nBesok libur Natal!"},
	}
	for _, c := range cases {
		if got := MorningText("Pagi!", c.d); got != c.want {
			t.Errorf("%+v = %q, want %q", c.d, got, c.want)
		}
	}
	for d, want := range map[DayInfo]string{
		{ActiveMinutes: 440, Worklog: 1}: "Selesai. Hari ini aktif 7j 20m, worklog 1 poin",
		{ActiveMinutes: 45}:              "Selesai. Hari ini aktif 45m, belum ada worklog",
		{ActiveMinutes: 480, Worklog: 4}: "Selesai. Hari ini aktif 8j 00m, worklog 4 poin",
	} {
		if got := EveningText("Selesai.", d); got != want {
			t.Errorf("%+v = %q, want %q", d, got, want)
		}
	}
}
