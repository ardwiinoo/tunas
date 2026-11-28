package agent

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Friday 2026-11-27, work ends 17:00, grace 15 minutes: asking starts at 17:15.
func askRig(t *testing.T) (*Agent, *[]ChoiceAsk, *time.Time) {
	t.Helper()
	now := time.Date(2026, 11, 27, 17, 0, 0, 0, time.UTC)
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler)}
	a.init()
	a.Now = func() time.Time { return now }
	var asks []ChoiceAsk
	a.OnAsk = func(q ChoiceAsk) { asks = append(asks, q) }
	a.setOvertimeState(&OvertimeState{WorkStart: "08:00", WorkEnd: "17:00", Workday: true, Remind: true, Grace: 15})
	return a, &asks, &now
}

// work simulates `minutes` of active samples every 10 s, ending at *now+minutes.
func work(a *Agent, now *time.Time, minutes int, cat string) {
	end := now.Add(time.Duration(minutes) * time.Minute)
	for now.Before(end) {
		*now = now.Add(10 * time.Second)
		a.stepOvertime(context.Background(), *now, false, cat)
	}
}

func queued(t *testing.T, a *Agent) []string {
	t.Helper()
	items, err := a.Buf.PendingOvertime(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		out = append(out, it.Text)
	}
	return out
}

func TestOvertimeQuestionIsAskedOncePerDayWhenAllConditionsHold(t *testing.T) {
	a, asks, now := askRig(t)
	work(a, now, 14, "work") // 17:14: still inside the grace
	if len(*asks) != 0 {
		t.Fatalf("asked before work end + grace: %d", len(*asks))
	}
	work(a, now, 30, "work")
	if len(*asks) != 1 {
		t.Fatalf("asked %d times in 30 active minutes, want once", len(*asks))
	}
	q := (*asks)[0]
	if q.Kind != "lembur" || !strings.Contains(q.Text, "(17:00)") || len(q.Choices) != 4 {
		t.Fatalf("question = %+v", q)
	}
	for _, want := range []string{"Enter = Ya, mulai dari 17:00", "S = Ya, mulai sekarang", "N = Bukan lembur", "T = Tanya lagi 30 menit"} {
		if !strings.Contains(q.Hint(), want) {
			t.Errorf("hint %q lacks %q", q.Hint(), want)
		}
	}
	// the next day it is asked again
	*now = now.AddDate(0, 0, 3).Add(-8 * time.Hour) // Monday 2026-11-30 ~09:00
	a.setOvertimeState(&OvertimeState{WorkEnd: "17:00", Workday: true, Remind: true, Grace: 15})
	*now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	work(a, now, 20, "work")
	if len(*asks) != 2 {
		t.Fatalf("asks = %d, want one more on the next day", len(*asks))
	}
}

func TestOvertimeQuestionConditions(t *testing.T) {
	cases := []struct {
		name  string
		setup func(a *Agent)
		cat   string
		idle  bool // every other minute is idle: fewer than 10 active of 15
		hold  bool // the question may still be asked
	}{
		{name: "all conditions hold", hold: true},
		{name: "switched off", setup: func(a *Agent) { a.ovt.st.Remind = false }},
		{name: "a day off", setup: func(a *Agent) { a.ovt.st.Workday = false }},
		{name: "a day off but asking there is on", setup: func(a *Agent) { a.ovt.st.Workday, a.ovt.st.RemindOff = false, true }, hold: true},
		{name: "an overtime is already running", setup: func(a *Agent) {
			a.ovt.st.Open = &struct {
				Date  string `json:"date"`
				Start string `json:"start"`
			}{"2026-11-27", "17:00"}
		}},
		{name: "a note already covers now", setup: func(a *Agent) { a.ovt.st.Covered = true }},
		{name: "entertainment, not work", cat: "distract"},
		{name: "browsing is not work", cat: "browse"},
		{name: "do not disturb", setup: func(a *Agent) { a.SetServerDND(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) }},
		{name: "mostly idle", idle: true},
		{name: "no server state yet", setup: func(a *Agent) { a.ovt.known = false }},
	}
	for _, c := range cases {
		a, asks, now := askRig(t)
		if c.setup != nil {
			c.setup(a)
		}
		cat := c.cat
		if cat == "" {
			cat = "work"
		}
		*now = time.Date(2026, 11, 27, 17, 20, 0, 0, time.UTC)
		for i := 0; i < 30; i++ { // 30 minutes, one sample a minute
			*now = now.Add(time.Minute)
			idle := c.idle && i%2 == 0
			a.stepOvertime(context.Background(), *now, idle, cat)
			if c.idle && i%2 == 0 {
				continue
			}
		}
		if got := len(*asks) > 0; got != c.hold {
			t.Errorf("%s: asked=%v, want %v", c.name, got, c.hold)
		}
	}
}

func TestOvertimeNeedsTenActiveMinutesOfFifteen(t *testing.T) {
	a, asks, now := askRig(t)
	*now = time.Date(2026, 11, 27, 17, 30, 0, 0, time.UTC)
	ctx := context.Background()
	for i := 0; i < 9; i++ { // 9 active minutes, then nothing
		*now = now.Add(time.Minute)
		a.stepOvertime(ctx, *now, false, "work")
	}
	if len(*asks) != 0 {
		t.Fatal("asked with 9 active minutes")
	}
	*now = now.Add(time.Minute)
	a.stepOvertime(ctx, *now, false, "work") // the tenth
	if len(*asks) != 1 {
		t.Fatalf("asks = %d with 10 active minutes", len(*asks))
	}
}

func TestOvertimeAnswers(t *testing.T) {
	ctx := context.Background()
	for id, want := range map[string]string{"start_end": "mulai 17:00", "start_now": "mulai"} {
		a, asks, now := askRig(t)
		work(a, now, 30, "work")
		if len(*asks) != 1 {
			t.Fatal("not asked")
		}
		a.AnswerChoice(ctx, "lembur", id)
		if got := queued(t, a); len(got) != 1 || got[0] != want {
			t.Errorf("%s queued %v, want %q", id, got, want)
		}
		work(a, now, 30, "work")
		if len(*asks) != 1 {
			t.Errorf("%s: asked again after the answer", id)
		}
	}
}

func TestOvertimeSnoozeIsLimitedToTwo(t *testing.T) {
	a, asks, now := askRig(t)
	ctx := context.Background()
	work(a, now, 30, "work")
	a.AnswerChoice(ctx, "lembur", "later")
	work(a, now, 29, "work")
	if len(*asks) != 1 {
		t.Fatal("asked again before 30 minutes")
	}
	work(a, now, 2, "work")
	if len(*asks) != 2 || len((*asks)[1].Choices) != 4 {
		t.Fatalf("after the first snooze: %d asks", len(*asks))
	}
	a.AnswerChoice(ctx, "lembur", "later") // the second snooze
	work(a, now, 32, "work")
	if len(*asks) != 3 {
		t.Fatalf("asks = %d, want a third", len(*asks))
	}
	for _, c := range (*asks)[2].Choices {
		if c.ID == "later" {
			t.Fatal("a third snooze was offered")
		}
	}
	work(a, now, 120, "work")
	if len(*asks) != 3 {
		t.Fatal("asked past the third time")
	}
}

func TestThreeNoAnswersOfferToSwitchItOffOnce(t *testing.T) {
	a, asks, now := askRig(t)
	ctx := context.Background()
	for day := 0; day < 3; day++ {
		*now = time.Date(2026, 11, 23+day, 17, 0, 0, 0, time.UTC) // Mon-Wed
		work(a, now, 20, "work")
		a.AnswerChoice(ctx, "lembur", "no")
	}
	last := (*asks)[len(*asks)-1]
	if last.Kind != "lembur_off" || !strings.Contains(last.Text, "3 kali") {
		t.Fatalf("after three noes: %+v", last)
	}
	a.AnswerChoice(ctx, "lembur_off", "off")
	if got := queued(t, a); len(got) != 1 || got[0] != "ingatkan off" {
		t.Fatalf("queued %v", got)
	}
	// declining is final: the offer is not repeated, and a yes resets the streak
	a2, asks2, now2 := askRig(t)
	for day := 0; day < 6; day++ {
		*now2 = time.Date(2026, 11, 23+day, 17, 0, 0, 0, time.UTC)
		work(a2, now2, 20, "work")
		a2.AnswerChoice(ctx, "lembur", "no")
		if len(*asks2) > 0 && (*asks2)[len(*asks2)-1].Kind == "lembur_off" {
			a2.AnswerChoice(ctx, "lembur_off", "keep")
		}
	}
	offers := 0
	for _, q := range *asks2 {
		if q.Kind == "lembur_off" {
			offers++
		}
	}
	if offers != 1 {
		t.Fatalf("the offer was made %d times", offers)
	}
}

func TestAskedTodayIsRememberedAcrossARestart(t *testing.T) {
	a, asks, now := askRig(t)
	work(a, now, 30, "work")
	if len(*asks) != 1 {
		t.Fatal("not asked")
	}
	b := &Agent{Cfg: testCfg(), Buf: a.Buf, Log: slog.New(slog.DiscardHandler)} // the agent restarts
	b.init()
	b.OnAsk = func(q ChoiceAsk) { *asks = append(*asks, q) }
	b.setOvertimeState(&OvertimeState{WorkEnd: "17:00", Workday: true, Remind: true, Grace: 15})
	work(b, now, 30, "work")
	if len(*asks) != 1 {
		t.Fatalf("asked again after a restart: %d", len(*asks))
	}
}

func openOvertime(a *Agent, date, start string) {
	a.ovt.mu.Lock()
	defer a.ovt.mu.Unlock()
	a.ovt.st.Open = &struct {
		Date  string `json:"date"`
		Start string `json:"start"`
	}{date, start}
}

func TestClosingQuestionAfterAnAbsence(t *testing.T) {
	ctx := context.Background()
	a, asks, now := askRig(t)
	a.ovt.st.Remind = false // only the closing question is under test
	openOvertime(a, "2026-11-27", "18:00")
	*now = time.Date(2026, 11, 27, 18, 30, 0, 0, time.UTC)
	work(a, now, 15, "work") // active until 18:45
	last := now.Format("15:04")
	for i := 0; i < 16; i++ { // away: idle samples for 16 minutes
		*now = now.Add(time.Minute)
		a.stepOvertime(ctx, *now, true, "work")
	}
	if len(*asks) != 0 {
		t.Fatal("asked while the owner was away")
	}
	*now = now.Add(10 * time.Second)
	a.stepOvertime(ctx, *now, false, "work") // back
	if len(*asks) != 1 || (*asks)[0].Kind != "lembur_tutup" || !strings.Contains((*asks)[0].Text, "Aktivitas terakhir "+last) {
		t.Fatalf("asks = %+v, want the closing question for %s", *asks, last)
	}
	work(a, now, 5, "work")
	if len(*asks) != 1 {
		t.Fatal("asked twice about one absence")
	}
	a.AnswerChoice(ctx, "lembur_tutup", "close")
	if got := queued(t, a); len(got) != 1 || got[0] != "selesai "+last {
		t.Fatalf("queued %v, want selesai %s", got, last)
	}
}

func TestClosingQuestionRules(t *testing.T) {
	ctx := context.Background()
	gap := func(a *Agent, now *time.Time, minutes int) {
		for i := 0; i < minutes; i++ {
			*now = now.Add(time.Minute)
			a.stepOvertime(ctx, *now, true, "work")
		}
		*now = now.Add(10 * time.Second)
		a.stepOvertime(ctx, *now, false, "work")
	}
	// a 10-minute break is not an absence
	a, asks, now := askRig(t)
	a.ovt.st.Remind = false
	openOvertime(a, "2026-11-27", "18:00")
	*now = time.Date(2026, 11, 27, 18, 30, 0, 0, time.UTC)
	work(a, now, 3, "work")
	gap(a, now, 10)
	if len(*asks) != 0 {
		t.Fatal("asked after a 10-minute break")
	}
	// nothing is running: no question
	a, asks, now = askRig(t)
	a.ovt.st.Remind = false
	*now = time.Date(2026, 11, 27, 18, 30, 0, 0, time.UTC)
	work(a, now, 3, "work")
	gap(a, now, 20)
	if len(*asks) != 0 {
		t.Fatal("asked with no overtime running")
	}
	// the absence began before the overtime started
	a, asks, now = askRig(t)
	a.ovt.st.Remind = false
	openOvertime(a, "2026-11-27", "19:00")
	*now = time.Date(2026, 11, 27, 18, 30, 0, 0, time.UTC)
	work(a, now, 3, "work")
	gap(a, now, 60)
	if len(*asks) != 0 {
		t.Fatalf("asked about an absence from before the overtime: %+v", *asks)
	}
	// do not disturb holds it back
	a, asks, now = askRig(t)
	a.ovt.st.Remind = false
	a.SetServerDND(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	openOvertime(a, "2026-11-27", "18:00")
	*now = time.Date(2026, 11, 27, 18, 30, 0, 0, time.UTC)
	work(a, now, 3, "work")
	gap(a, now, 20)
	if len(*asks) != 0 {
		t.Fatal("asked during do not disturb")
	}
}

func TestClosingChangeTimeOpensTheChatBox(t *testing.T) {
	a, _, _ := askRig(t)
	var opened string
	a.OnOpenChat = func(s string) { opened = s }
	a.AnswerChoice(context.Background(), "lembur_tutup", "change")
	if opened != "/lembur selesai " {
		t.Fatalf("chat opened with %q", opened)
	}
	a.AnswerChoice(context.Background(), "lembur_tutup", "continue")
	if got := queued(t, a); len(got) != 0 {
		t.Fatalf("\"masih lanjut\" queued %v", got)
	}
}
