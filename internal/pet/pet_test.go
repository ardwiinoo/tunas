package pet

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/focus"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

var jkt, _ = time.LoadLocation("Asia/Jakarta")

type rig struct {
	t   *testing.T
	s   *Service
	db  *store.DB
	now *time.Time
	dev int64
}

// Monday 2026-11-30 09:00 Jakarta; the game starts switched on unless off is set.
func newRig(t *testing.T, on bool) *rig {
	db := storetest.New(t)
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, jkt)
	wl := &worklog.Service{DB: db, Loc: jkt, Now: func() time.Time { return now }, Log: slog.New(slog.DiscardHandler), ChatID: 1}
	d, _, err := db.CreateDevice(context.Background(), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, s: &Service{DB: db, WL: wl, Now: func() time.Time { return now }, Loc: jkt}, db: db, now: &now, dev: d.ID}
	if on {
		if err := db.SetPetGame(context.Background(), true, now); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *rig) at(day string, hh int) { // moves the clock
	d, err := time.ParseInLocation(time.DateOnly, day, jkt)
	if err != nil {
		r.t.Fatal(err)
	}
	*r.now = d.Add(time.Duration(hh) * time.Hour)
}

func (r *rig) water() WaterResult {
	r.t.Helper()
	res, err := r.s.Water(context.Background(), focus.NewID())
	if err != nil {
		r.t.Fatal(err)
	}
	return res
}

func (r *rig) state() State {
	r.t.Helper()
	st, err := r.s.State(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

// active adds n minutes of laptop activity starting at from.
func (r *rig) active(from time.Time, n int) {
	r.t.Helper()
	var bs []store.Bucket
	for i := 0; i < n; i++ {
		bs = append(bs, store.Bucket{Start: from.Add(time.Duration(i) * time.Minute).UTC(), App: "Code.exe", Category: "work", ActiveSeconds: 60})
	}
	if err := r.db.UpsertBuckets(context.Background(), r.dev, bs); err != nil {
		r.t.Fatal(err)
	}
}

func TestStagesFromXP(t *testing.T) {
	th := DefaultConfig().Thresholds
	for xp, want := range map[int]int{0: 1, 29: 1, 30: 2, 99: 2, 100: 3, 249: 3, 250: 4, 499: 4, 500: 5, 899: 5, 900: 6, 100000: 6} {
		if got := Stage(xp, th); got != want {
			t.Errorf("Stage(%d) = %d, want %d", xp, got, want)
		}
	}
	for xp, want := range map[int]int{0: 30, 30: 100, 99: 100, 100: 250, 500: 900, 900: 0, 5000: 0} {
		if got := NextStageXP(xp, th); got != want {
			t.Errorf("NextStageXP(%d) = %d, want %d", xp, got, want)
		}
	}
	if len(StageNames) != 6 || StageNames[2] != "Tunas" || StageNames[5] != "Berbunga" {
		t.Fatalf("stage names = %v", StageNames)
	}
}

func TestGameOffChangesNothing(t *testing.T) {
	r := newRig(t, false)
	ctx := context.Background()
	if _, err := r.s.Water(ctx, focus.NewID()); err != ErrGameOff {
		t.Fatalf("water with the game off = %v", err)
	}
	r.active(r.now.Add(-time.Hour*8), 400)
	st := r.state()
	if st.On || st.Thirsty || st.Water != 100 {
		t.Fatalf("state with the game off = %+v", st)
	}
	_ = r.s.AfterTask(ctx)
	_ = r.s.AfterFocus(ctx, 25)
	if _, _, err := r.db.AddWorklog(ctx, worklog.LocalDate(*r.now, jkt), "x", "telegram"); err != nil {
		t.Fatal(err)
	}
	_ = r.s.AfterWorklog(ctx, worklog.LocalDate(*r.now, jkt))
	if r.state().XP != 0 {
		t.Fatal("XP given while the game is off")
	}
	if r.s.Line(ctx) != "" {
		t.Fatal("a report line while the game is off")
	}
	reply := r.s.Command(ctx, "tunas", "")
	if !strings.Contains(reply.Text, "mati") || len(reply.Rows) != 0 {
		t.Fatalf("/tunas off = %+v", reply)
	}
}

func TestWaterFallsWithActiveMinutesOnly(t *testing.T) {
	r := newRig(t, true)
	if st := r.state(); st.Water != 100 || st.Thirsty || st.Stage != 1 {
		t.Fatalf("fresh = %+v", st)
	}
	start := *r.now
	r.active(start.Add(time.Minute), 60) // 60 active minutes x 0.25 = 15
	r.at("2026-11-30", 12)
	if st := r.state(); st.Water != 85 {
		t.Fatalf("after 60 active minutes: %d", st.Water)
	}
	r.active(start.Add(2*time.Hour), 220) // 280 in all: 100 - 70 = 30: not below 30 yet
	if st := r.state(); st.Water != 30 || st.Thirsty {
		t.Fatalf("at 280 minutes: %+v", st)
	}
	r.active(start.Add(6*time.Hour), 1)
	if st := r.state(); st.Water != 30 { // 281 x 0.25 = 70.25 -> 29.75 rounds to 30
		t.Fatalf("at 281 minutes: %d", st.Water)
	}
	r.active(start.Add(7*time.Hour), 4)
	if st := r.state(); st.Water >= 30 || !st.Thirsty {
		t.Fatalf("at 285 minutes: %+v", st)
	}
	// idle time does not count: only active seconds do
	if err := r.db.UpsertBuckets(context.Background(), r.dev, []store.Bucket{{Start: start.Add(9 * time.Hour).UTC(), App: "x", Category: "other", IdleSeconds: 60}}); err != nil {
		t.Fatal(err)
	}
	*r.now = start.Add(10 * time.Hour) // after all the activity above
	w := r.state().Water
	r.water()
	if st := r.state(); st.Water != 100 || st.Thirsty {
		t.Fatalf("after watering: %+v (was %d)", st, w)
	}
	// activity from before the watering does not count
	r.at("2026-11-30", 18)
	if st := r.state(); st.Water != 100 {
		t.Fatalf("old activity counted: %d", st.Water)
	}
}

func TestWateringXPCapAndIdempotency(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	id := focus.NewID()
	first, err := r.s.Water(ctx, id)
	if err != nil || first.XP != 5 || first.Duplicate {
		t.Fatalf("first = %+v %v", first, err)
	}
	again, err := r.s.Water(ctx, id) // a resend from the offline queue
	if err != nil || !again.Duplicate || again.XP != 0 {
		t.Fatalf("resend = %+v %v", again, err)
	}
	if st := r.state(); st.XP != 5 || st.TotalWaterings != 1 {
		t.Fatalf("after a resend: %+v", st)
	}
	for i := 0; i < 2; i++ {
		if res := r.water(); res.XP != 5 {
			t.Fatalf("watering %d gave %d XP", i+2, res.XP)
		}
	}
	if res := r.water(); res.XP != 0 || res.Duplicate { // a 4th: allowed, no XP
		t.Fatalf("a fourth watering = %+v", res)
	}
	st := r.state()
	if st.XP != 15 || st.TotalWaterings != 4 {
		t.Fatalf("totals = %+v", st)
	}
	// the next day the cap is fresh
	r.at("2026-12-01", 9)
	if res := r.water(); res.XP != 5 {
		t.Fatalf("next day = %+v", res)
	}
}

func TestOtherXPSourcesAndTheirDailyCaps(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	today := worklog.LocalDate(*r.now, jkt)
	// worklog: +10 once a day, for today, on a working day
	if _, _, err := r.db.AddWorklog(ctx, today, "rapat", "telegram"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := r.s.AfterWorklog(ctx, today); err != nil {
			t.Fatal(err)
		}
	}
	if st := r.state(); st.XP != 10 {
		t.Fatalf("worklog xp = %d", st.XP)
	}
	_ = r.s.AfterWorklog(ctx, today.AddDate(0, 0, -1)) // a back-filled day does not count
	if st := r.state(); st.XP != 10 {
		t.Fatalf("a past day gave XP: %d", st.XP)
	}
	// tasks: +3, at most 5 a day
	for i := 0; i < 8; i++ {
		if err := r.s.AfterTask(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if st := r.state(); st.XP != 10+15 {
		t.Fatalf("task xp = %d", st.XP)
	}
	// focus: +5 for >= 15 minutes, at most 4 a day
	_ = r.s.AfterFocus(ctx, 14)
	for i := 0; i < 6; i++ {
		_ = r.s.AfterFocus(ctx, 25)
	}
	if st := r.state(); st.XP != 25+20 {
		t.Fatalf("focus xp = %d", st.XP)
	}
	// a day off: no worklog XP
	r.at("2026-12-05", 10) // Saturday
	sat := worklog.LocalDate(*r.now, jkt)
	if _, _, err := r.db.AddWorklog(ctx, sat, "lembur", "telegram"); err != nil {
		t.Fatal(err)
	}
	before := r.state().XP
	_ = r.s.AfterWorklog(ctx, sat)
	if r.state().XP != before {
		t.Fatal("worklog XP on a Saturday")
	}
}

func TestStreakCountsWorkingDaysAndSurvivesWeekendsAndHolidays(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	if err := r.db.UpsertHolidays(ctx, []store.Holiday{{Day: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), Name: "Hari Uji", Type: "holiday"}}, *r.now); err != nil {
		t.Fatal(err)
	}
	xpAfter := map[string]int{}
	for i, day := range []string{"2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"} {
		r.at(day, 9)
		res := r.water()
		if res.Streak != i+1 {
			t.Fatalf("%s: streak %d, want %d", day, res.Streak, i+1)
		}
		xpAfter[day] = res.State.XP
	}
	// the 5th day gives the +20 bonus on top of the +5
	if xpAfter["2026-12-04"]-xpAfter["2026-12-03"] != 25 {
		t.Fatalf("the fifth day gave %d XP, want 5 + 20", xpAfter["2026-12-04"]-xpAfter["2026-12-03"])
	}
	// the weekend does not break it, and watering on a Saturday does not count
	r.at("2026-12-05", 10)
	if res := r.water(); res.Streak != 5 {
		t.Fatalf("Saturday: streak %d", res.Streak)
	}
	r.at("2026-12-07", 9) // Monday
	if st := r.state(); st.Streak != 5 {
		t.Fatalf("Monday morning: the streak shows %d", st.Streak)
	}
	if res := r.water(); res.Streak != 6 || res.State.BestStreak != 6 {
		t.Fatalf("Monday: %+v", res)
	}
}

func TestMissedWorkingDayEndsTheStreakButNeverTakesXP(t *testing.T) {
	r := newRig(t, true)
	r.water() // Mon: 1
	r.at("2026-12-01", 9)
	r.water() // Tue: 2
	xp := r.state().XP
	r.at("2026-12-03", 9) // Wednesday was missed
	if st := r.state(); st.Streak != 0 || st.BestStreak != 2 || st.XP != xp {
		t.Fatalf("after a missed day: %+v (xp was %d)", st, xp)
	}
	res := r.water()
	if res.Streak != 1 || res.State.BestStreak != 2 || res.State.XP < xp {
		t.Fatalf("restart: %+v", res)
	}
	// a holiday in the middle is not a missed day
	r2 := newRig(t, true)
	ctx := context.Background()
	if err := r2.db.UpsertHolidays(ctx, []store.Holiday{{Day: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Name: "Hari Uji", Type: "holiday"}}, *r2.now); err != nil {
		t.Fatal(err)
	}
	r2.water() // Mon
	r2.at("2026-12-02", 9)
	if res := r2.water(); res.Streak != 2 { // Wednesday, the holiday Tuesday skipped
		t.Fatalf("across a holiday: streak %d", res.Streak)
	}
	// and /libur on a working day is respected too
	r3 := newRig(t, true)
	if err := r3.db.SetOverride(ctx, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "off", ""); err != nil {
		t.Fatal(err)
	}
	r3.water()
	r3.at("2026-12-02", 9)
	if res := r3.water(); res.Streak != 2 {
		t.Fatalf("across a /libur day: streak %d", res.Streak)
	}
	// a second watering on the same day does not add a day
	if res := r3.water(); res.Streak != 2 {
		t.Fatalf("two waterings in a day: streak %d", res.Streak)
	}
}

func TestXPNeverGoesDownAndLevelUpIsAnnouncedOnce(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	last := 0
	for day := 0; day < 20; day++ {
		r.at(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, day).Format(time.DateOnly), 9)
		if day%3 != 2 { // some days are missed
			r.water()
		}
		_ = r.s.AfterTask(ctx)
		if xp := r.state().XP; xp < last {
			t.Fatalf("XP went down: %d -> %d", last, xp)
		} else {
			last = xp
		}
	}
	d, _, _ := r.db.CreateDevice(ctx, "other")
	evs, err := r.db.EventsAfter(ctx, d.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var stages []int
	for _, e := range evs {
		if e.Type == EventLevelUp {
			var p struct {
				Stage int    `json:"stage"`
				Name  string `json:"name"`
			}
			_ = json.Unmarshal(e.Payload, &p)
			stages = append(stages, p.Stage)
			if p.Name != StageNames[p.Stage-1] {
				t.Errorf("event %+v", p)
			}
		}
	}
	want := Stage(last, DefaultConfig().Thresholds)
	if len(stages) != want-1 {
		t.Fatalf("level-up events %v for a final stage %d (xp %d)", stages, want, last)
	}
	for i, s := range stages {
		if s != i+2 {
			t.Fatalf("stages announced %v", stages)
		}
	}
}

func TestLevelUpAtTheThreshold(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	tasks := func(n int) {
		for i := 0; i < n; i++ {
			if err := r.s.AfterTask(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	tasks(5) // 15 XP: the daily cap
	r.at("2026-12-01", 9)
	tasks(4) // 27
	if st := r.state(); st.XP != 27 || st.Stage != 1 {
		t.Fatalf("below the threshold: %+v", st)
	}
	tasks(1) // 30
	if st := r.state(); st.XP != 30 || st.Stage != 2 || st.StageName != "Kecambah" {
		t.Fatalf("at the threshold: %+v", st)
	}
}

func TestConfigOverridesFromSettings(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	if err := r.db.SetSetting(ctx, SettingsKey, map[string]any{"thirst_below": 50, "xp_siram": 9, "water_decay_per_active_minute": 1.0}); err != nil {
		t.Fatal(err)
	}
	c := r.s.Config(ctx)
	if c.ThirstBelow != 50 || c.XPSiram != 9 || c.DecayPerActiveMinute != 1.0 || c.XPWorklog != 10 || len(c.Thresholds) != 6 {
		t.Fatalf("config = %+v", c)
	}
	if res := r.water(); res.XP != 9 {
		t.Fatalf("the override was not used: %+v", res)
	}
	r.active(r.now.Add(time.Minute), 60)
	r.at("2026-11-30", 12)
	if st := r.state(); st.Water != 40 || !st.Thirsty {
		t.Fatalf("with decay 1.0 and threshold 50: %+v", st)
	}
	// a nonsense override is ignored
	if err := r.db.SetSetting(ctx, SettingsKey, map[string]any{"stage_xp": []int{1, 2}, "thirst_below": -5}); err != nil {
		t.Fatal(err)
	}
	if c := r.s.Config(ctx); c.ThirstBelow != 30 || len(c.Thresholds) != 6 {
		t.Fatalf("nonsense accepted: %+v", c)
	}
}

func TestTunasCommandAndButton(t *testing.T) {
	r := newRig(t, false)
	ctx := context.Background()
	if got := r.s.Command(ctx, "tunas", "game on"); !strings.Contains(got.Text, "dinyalakan") || !strings.Contains(got.Text, "Tunas: Biji") {
		t.Fatalf("game on = %q", got.Text)
	}
	st := r.s.Command(ctx, "tunas", "")
	for _, want := range []string{"Tunas: Biji (tahap 1 dari 6)", "XP 0, 30 lagi menuju Kecambah", "Air 100% (segar)", "Streak 0 hari kerja (terbaik 0)"} {
		if !strings.Contains(st.Text, want) {
			t.Errorf("missing %q in\n%s", want, st.Text)
		}
	}
	if len(st.Rows) != 1 || st.Rows[0][0].Text != "💧 Siram" || len(st.Rows[0][0].Data) > 64 {
		t.Fatalf("buttons = %+v", st.Rows)
	}
	rep, ok := r.s.Callback(ctx, st.Rows[0][0].Data)
	if !ok || !strings.Contains(rep.Text, "Disiram") || !strings.Contains(rep.Text, "+5 XP") || !strings.Contains(rep.Text, "XP 5") {
		t.Fatalf("button = %v %q", ok, rep.Text)
	}
	if _, ok := r.s.Callback(ctx, "pt:zzz"); ok {
		t.Fatal("an unknown callback was taken")
	}
	if got := r.s.Command(ctx, "siram", ""); !strings.Contains(got.Text, "+5 XP") {
		t.Fatalf("/siram = %q", got.Text)
	}
	r.water()
	if got := r.s.Command(ctx, "siram", ""); !strings.Contains(got.Text, "sudah penuh") {
		t.Fatalf("/siram past the cap = %q", got.Text)
	}
	if got := r.s.Command(ctx, "tunas", "game maybe"); !strings.HasPrefix(got.Text, "Pakai") {
		t.Fatalf("bad args = %q", got.Text)
	}
	if got := r.s.Command(ctx, "tunas", "game off"); !strings.Contains(got.Text, "dimatikan") {
		t.Fatalf("game off = %q", got.Text)
	}
	if after := r.s.Command(ctx, "tunas", ""); !strings.Contains(after.Text, "mati") {
		t.Fatalf("after off = %q", after.Text)
	}
	// switching it on again keeps what was earned
	r.s.Command(ctx, "tunas", "game on")
	if st := r.state(); st.XP != 15 || !st.On {
		t.Fatalf("after on again: %+v", st)
	}
	if line := r.s.Line(ctx); line != "🌱 Tunas: Biji · streak 1" {
		t.Fatalf("report line = %q", line)
	}
}

func TestTaskAndFocusHooksGiveXPOnce(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	r.db.AfterTaskDone = func(ctx context.Context) { _ = r.s.AfterTask(ctx) }
	task, err := r.db.CreateTask(ctx, "kirim laporan")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.CompleteTask(ctx, task.ID, *r.now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.CompleteTask(ctx, task.ID, *r.now); err == nil { // already done: no second award
		t.Fatal("a task completed twice")
	}
	if st := r.state(); st.XP != 3 {
		t.Fatalf("xp after one task = %d", st.XP)
	}
	fs := &focus.Service{DB: r.db, Now: func() time.Time { return *r.now }, Loc: jkt}
	fs.OnCompleted = func(ctx context.Context, m int) { _ = r.s.AfterFocus(ctx, m) }
	id := focus.NewID()
	end := *r.now
	rep := focus.Report{ClientID: id, StartedAt: end.Add(-25 * time.Minute), Minutes: 25, EndedAt: &end, Completed: true}
	for i := 0; i < 2; i++ {
		if err := fs.Apply(ctx, rep); err != nil {
			t.Fatal(err)
		}
	}
	if st := r.state(); st.XP != 3+5 {
		t.Fatalf("xp after a focus session = %d", st.XP)
	}
}
