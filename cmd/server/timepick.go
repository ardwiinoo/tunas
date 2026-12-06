package main

import (
	"context"
	"time"

	"github.com/ardwiinoo/tunas/internal/jokes"
	"github.com/ardwiinoo/tunas/internal/reminders"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

// reminderStore lets the time picker make and cancel reminders in the same store, and
// with the same words, as the typed /remind.
type reminderStore struct {
	db  *store.DB
	loc *time.Location
}

func (r reminderStore) Add(ctx context.Context, p reminders.Parsed) (int64, string, error) {
	rem, err := r.db.CreateReminder(ctx, p.Text, p.At, p.Recurrence)
	if err != nil {
		return 0, "", err
	}
	return rem.ID, reminders.FormatTime(rem.RemindAt, time.Now(), r.loc), nil
}

func (r reminderStore) Cancel(ctx context.Context, id int64) error {
	_, err := r.db.CancelReminder(ctx, id)
	return err
}

// jokeTimes is the setting jokes.jam for the time picker.
type jokeTimes struct{ svc *jokes.Service }

func (j jokeTimes) Times(ctx context.Context) []string { return j.svc.State(ctx).Times }
func (j jokeTimes) SetTimes(ctx context.Context, t []string) error {
	return j.svc.SetTimes(ctx, t)
}

// pickerHints are the shortcuts Tunas already knows: the worklog slots and the work hours.
func pickerHints(wl *worklog.Service, rem *worklog.Reminder) func(ctx context.Context) (slots []string, start, end string) {
	return func(ctx context.Context) ([]string, string, string) {
		var slots []string
		if st, err := rem.LoadSettings(ctx); err == nil && st.Enabled {
			slots = st.Times
		}
		wh, err := wl.WorkHours(ctx)
		if err != nil {
			return slots, "", ""
		}
		return slots, wh.Start, wh.End
	}
}
