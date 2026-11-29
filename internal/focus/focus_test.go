package focus

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

func rig(t *testing.T) (*Service, *store.DB, *time.Time) {
	db := storetest.New(t)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	return &Service{DB: db, Now: func() time.Time { return now }, Loc: time.UTC}, db, &now
}

func TestParseMinutes(t *testing.T) {
	for in, want := range map[string]int{"": 25, "25": 25, "50": 50, " 5 ": 5, "120": 120, "25 menit": 25, "40m": 40, "45mnt": 45} {
		if got, err := ParseMinutes(in); err != nil || got != want {
			t.Errorf("%q = %d %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"4", "121", "0", "-5", "abc", "1j", "25.5", "999999999999999999999"} {
		if _, err := ParseMinutes(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func events(t *testing.T, db *store.DB) []store.Event {
	t.Helper()
	d, _, err := db.CreateDevice(context.Background(), "x"+NewID()[:6])
	if err != nil {
		t.Fatal(err)
	}
	es, err := db.EventsAfter(context.Background(), d.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestTelegramStartRunningAndCancel(t *testing.T) {
	s, db, now := rig(t)
	ctx := context.Background()
	if got := s.Command(ctx, "batal"); got != "Tidak ada sesi fokus yang berjalan." {
		t.Fatalf("cancel with nothing = %q", got)
	}
	if got := s.Command(ctx, "3"); !strings.HasPrefix(got, "❌") {
		t.Fatalf("too short = %q", got)
	}
	if got := s.Command(ctx, ""); !strings.Contains(got, "Sesi fokus 25 menit dimulai") {
		t.Fatalf("start = %q", got)
	}
	run, ok, err := db.RunningFocus(ctx, *now)
	if err != nil || !ok || run.PlannedMinutes != 25 || run.Completed || run.EndedAt != nil {
		t.Fatalf("running = %+v %v %v", run, ok, err)
	}
	es := events(t, db)
	if len(es) != 1 || es[0].Type != EventStart {
		t.Fatalf("events = %+v", es)
	}
	var p struct {
		ClientID string `json:"client_id"`
		Minutes  int    `json:"minutes"`
	}
	_ = json.Unmarshal(es[0].Payload, &p)
	if p.ClientID != run.ClientID || p.Minutes != 25 {
		t.Fatalf("payload = %+v", p)
	}
	// a second one is refused while it runs, with the time left
	*now = now.Add(10 * time.Minute)
	if got := s.Command(ctx, "50"); !strings.Contains(got, "masih berjalan, sisa 15 menit") {
		t.Fatalf("second start = %q", got)
	}
	if got := s.Command(ctx, "batal"); got != "🛑 Sesi fokus dibatalkan." {
		t.Fatalf("cancel = %q", got)
	}
	if _, ok, _ := db.RunningFocus(ctx, *now); ok {
		t.Fatal("still running after the cancel")
	}
	if es := events(t, db); len(es) != 2 || es[1].Type != EventCancel {
		t.Fatalf("events after cancel = %+v", es)
	}
	f, _ := db.FocusByClientID(ctx, run.ClientID)
	if f.Completed || f.EndedAt == nil {
		t.Fatalf("cancelled session = %+v", f)
	}
	// a new one can start now
	if got := s.Command(ctx, "50"); !strings.Contains(got, "50 menit dimulai") {
		t.Fatalf("restart = %q", got)
	}
}

func TestLaptopReportsAreIdempotent(t *testing.T) {
	s, db, now := rig(t)
	ctx := context.Background()
	id := NewID()
	start := now.Add(-25 * time.Minute)
	end := *now
	if err := s.Apply(ctx, Report{ClientID: id, StartedAt: start, Minutes: 25}); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(ctx, Report{ClientID: id, StartedAt: start, Minutes: 25}); err != nil { // a resend
		t.Fatal(err)
	}
	if err := s.Apply(ctx, Report{ClientID: id, StartedAt: start, Minutes: 25, EndedAt: &end, Completed: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(ctx, Report{ClientID: id, StartedAt: start, Minutes: 25, EndedAt: &end, Completed: true}); err != nil {
		t.Fatal(err)
	}
	// a late "cancelled" for the same session does not undo a completed one
	early := start.Add(3 * time.Minute)
	if err := s.Apply(ctx, Report{ClientID: id, StartedAt: start, Minutes: 25, EndedAt: &early}); err != nil {
		t.Fatal(err)
	}
	from, to := start.Add(-time.Hour), now.Add(time.Hour)
	tot, err := db.FocusTotalsBetween(ctx, from, to)
	if err != nil || tot.Done != 1 || tot.Minutes != 25 || tot.Cancelled != 0 {
		t.Fatalf("totals = %+v %v", tot, err)
	}
	// one that ended before the end report arrived, reported in one go
	id2 := NewID()
	s2 := start.Add(-time.Hour)
	e2 := s2.Add(10 * time.Minute)
	if err := s.Apply(ctx, Report{ClientID: id2, StartedAt: s2, Minutes: 30, EndedAt: &e2}); err != nil {
		t.Fatal(err)
	}
	tot, _ = db.FocusTotalsBetween(ctx, from.Add(-2*time.Hour), to)
	if tot.Done != 1 || tot.Cancelled != 1 {
		t.Fatalf("totals with a cancelled one = %+v", tot)
	}
}

func TestLaptopReportValidation(t *testing.T) {
	s, _, now := rig(t)
	ctx := context.Background()
	id := NewID()
	end := *now
	short := now.Add(-3 * time.Minute)
	future := now.Add(time.Hour)
	before := now.Add(-time.Hour)
	for name, r := range map[string]Report{
		"bad id":              {ClientID: "x", StartedAt: *now, Minutes: 25},
		"too short":           {ClientID: id, StartedAt: *now, Minutes: 4},
		"too long":            {ClientID: id, StartedAt: *now, Minutes: 121},
		"future start":        {ClientID: id, StartedAt: future, Minutes: 25},
		"two days old":        {ClientID: id, StartedAt: now.Add(-49 * time.Hour), Minutes: 25},
		"zero start":          {ClientID: id, Minutes: 25},
		"end before start":    {ClientID: id, StartedAt: *now, Minutes: 25, EndedAt: &before},
		"completed no end":    {ClientID: id, StartedAt: *now, Minutes: 25, Completed: true},
		"completed too early": {ClientID: id, StartedAt: now.Add(-10 * time.Minute), Minutes: 25, EndedAt: &short, Completed: true},
	} {
		if err := s.Apply(ctx, r); err == nil {
			t.Errorf("%s accepted", name)
		} else if _, ok := err.(*BadReport); !ok {
			t.Errorf("%s: %T %v", name, err, err)
		}
	}
	if err := s.Apply(ctx, Report{ClientID: id, StartedAt: now.Add(-25 * time.Minute), Minutes: 25, EndedAt: &end, Completed: true}); err != nil {
		t.Fatalf("a valid one: %v", err)
	}
}

func TestLineForTodayAndTheReport(t *testing.T) {
	for tot, want := range map[store.FocusTotal]string{
		{}:                                   "",
		{Done: 2, Minutes: 50}:               "🎯 Timer fokus: 2 sesi selesai, 50 menit",
		{Done: 1, Minutes: 25, Cancelled: 1}: "🎯 Timer fokus: 1 sesi selesai, 25 menit (1 dibatalkan)",
		{Cancelled: 2}:                       "🎯 Timer fokus: 0 sesi selesai, 0 menit (2 dibatalkan)",
	} {
		if got := Line(tot); got != want {
			t.Errorf("%+v = %q, want %q", tot, got, want)
		}
	}
}

func TestTotalsCountByDay(t *testing.T) {
	s, db, now := rig(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	*now = day.Add(20 * time.Hour)
	for i, m := range []int{25, 50} {
		start := day.Add(time.Duration(9+i*2) * time.Hour)
		end := start.Add(time.Duration(m) * time.Minute)
		if err := s.Apply(ctx, Report{ClientID: NewID(), StartedAt: start, Minutes: m, EndedAt: &end, Completed: true}); err != nil {
			t.Fatal(err)
		}
	}
	y := day.Add(-2 * time.Hour) // yesterday evening
	ye := y.Add(25 * time.Minute)

	if err := s.Apply(ctx, Report{ClientID: NewID(), StartedAt: y, Minutes: 25, EndedAt: &ye, Completed: true}); err != nil {
		t.Fatal(err)
	}
	tot, _ := db.FocusTotalsBetween(ctx, day, day.AddDate(0, 0, 1))
	if tot.Done != 2 || tot.Minutes != 75 {
		t.Fatalf("today = %+v", tot)
	}
}

func TestOnCompletedFiresOnceForAFullSession(t *testing.T) {
	s, _, now := rig(t)
	ctx := context.Background()
	var got []int
	s.OnCompleted = func(_ context.Context, minutes int) { got = append(got, minutes) }
	id := NewID()
	start := now.Add(-25 * time.Minute)
	end := *now
	full := Report{ClientID: id, StartedAt: start, Minutes: 25, EndedAt: &end, Completed: true}
	for i := 0; i < 3; i++ { // the laptop resends until it hears back
		if err := s.Apply(ctx, full); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 1 || got[0] != 25 {
		t.Fatalf("OnCompleted calls = %v", got)
	}
	// a cancelled session and a start report do not fire it
	id2 := NewID()
	e2 := start.Add(5 * time.Minute)
	if err := s.Apply(ctx, Report{ClientID: id2, StartedAt: start, Minutes: 25}); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(ctx, Report{ClientID: id2, StartedAt: start, Minutes: 25, EndedAt: &e2}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("OnCompleted calls = %v", got)
	}
}
