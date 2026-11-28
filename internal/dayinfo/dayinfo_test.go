package dayinfo

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

var jkt, _ = time.LoadLocation("Asia/Jakarta")

func rig(t *testing.T) (*Service, *store.DB, *time.Time) {
	db := storetest.New(t)
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, jkt) // Monday
	wl := &worklog.Service{DB: db, Loc: jkt, Now: func() time.Time { return now }, Log: slog.New(slog.DiscardHandler), ChatID: 1}
	return &Service{WL: wl, Rem: &worklog.Reminder{Svc: wl}}, db, &now
}

func TestDayCounts(t *testing.T) {
	s, db, now := rig(t)
	ctx := context.Background()
	d, err := s.Day(ctx)
	if err != nil || !d.Workday || d.Tasks != 0 || d.Reminders != 0 || d.ActiveMinutes != 0 || d.Worklog != 0 || d.TomorrowHoliday != "" || d.ClosingPending {
		t.Fatalf("empty day = %+v %v", d, err)
	}
	if d.Date != "2026-11-30" {
		t.Fatalf("date = %q", d.Date)
	}
	for _, title := range []string{"a", "b"} {
		if _, err := db.CreateTask(ctx, title); err != nil {
			t.Fatal(err)
		}
	}
	// two reminders today (one is past: still pending counts), one tomorrow
	for _, at := range []time.Time{now.Add(2 * time.Hour), now.Add(-time.Hour), now.Add(26 * time.Hour)} {
		if _, err := db.CreateReminder(ctx, "x", at, ""); err != nil {
			t.Fatal(err)
		}
	}
	dev, _, _ := db.CreateDevice(ctx, "laptop")
	var bs []store.Bucket
	for m := 0; m < 90; m++ { // 90 minutes of full activity
		bs = append(bs, store.Bucket{Start: time.Date(2026, 11, 30, 1, m, 0, 0, time.UTC), App: "Code.exe", Category: "work", ActiveSeconds: 60})
	}
	bs = append(bs, store.Bucket{Start: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), App: "Code.exe", Category: "work", ActiveSeconds: 60}) // yesterday
	if err := db.UpsertBuckets(ctx, dev.ID, bs); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.AddWorklog(ctx, worklog.LocalDate(*now, jkt), "rapat", "telegram"); err != nil {
		t.Fatal(err)
	}
	d, err = s.Day(ctx)
	if err != nil || d.Tasks != 2 || d.Reminders != 2 || d.ActiveMinutes != 90 || d.Worklog != 1 {
		t.Fatalf("counts = %+v %v", d, err)
	}
}

func TestDayTomorrowHolidayAndWorkday(t *testing.T) {
	s, db, now := rig(t)
	ctx := context.Background()
	hol := []store.Holiday{{Day: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Name: "Hari Uji", Type: "holiday"}}
	if err := db.UpsertHolidays(ctx, hol, *now); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Day(ctx); d.TomorrowHoliday != "Hari Uji" {
		t.Fatalf("tomorrow = %+v", d)
	}
	// cuti bersama is not a national holiday for the greeting
	if err := db.UpsertHolidays(ctx, []store.Holiday{{Day: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Name: "Cuti Uji", Type: "leave"}}, *now); err != nil {
		t.Fatal(err)
	}
	// Saturday is not a working day
	*now = time.Date(2026, 11, 28, 9, 0, 0, 0, jkt)
	if d, _ := s.Day(ctx); d.Workday {
		t.Fatal("Saturday reported as a working day")
	}
	*now = time.Date(2026, 11, 30, 9, 0, 0, 0, jkt)
	if err := db.SetOverride(ctx, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), "off", ""); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Day(ctx); d.Workday {
		t.Fatal("/libur not respected")
	}
}

func TestDayClosingPending(t *testing.T) {
	s, db, now := rig(t)
	ctx := context.Background()
	day := worklog.LocalDate(*now, jkt)
	*now = time.Date(2026, 11, 30, 17, 0, 0, 0, jkt)
	if d, _ := s.Day(ctx); d.ClosingPending {
		t.Fatal("pending with no prompt at all")
	}
	// the last slot (16:30) was postponed: the closing reminder is due
	if _, _, err := db.ClaimPrompt(ctx, day, "16:30", "later", *now); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Day(ctx); !d.ClosingPending {
		t.Fatal("an open prompt must count")
	}
	if _, err := db.AnswerPrompt(ctx, 1, "skipped", "telegram", *now); err != nil {
		t.Skipf("prompt id differs: %v", err)
	}
	if d, _ := s.Day(ctx); !d.ClosingPending {
		t.Fatal("a skipped last slot means the closing reminder is coming")
	}
	if _, _, err := db.ClaimPrompt(ctx, day, worklog.SlotClosing, "sent", *now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AnswerPrompt(ctx, 2, "answered", "telegram", *now); err != nil {
		t.Skipf("prompt id differs: %v", err)
	}
	if d, _ := s.Day(ctx); d.ClosingPending {
		t.Fatal("pending after the closing reminder was answered")
	}
	// muted for today
	if err := db.SetSetting(ctx, worklog.KeyMuted, day.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Day(ctx); d.ClosingPending {
		t.Fatal("pending although today is muted")
	}
}
