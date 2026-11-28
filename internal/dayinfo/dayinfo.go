// Package dayinfo answers GET /v1/agent/day: the few numbers behind the
// morning greeting and the end-of-day greeting (PRD Fase 12b). Counts only;
// no text from tasks, reminders or worklog leaves the server here.
package dayinfo

import (
	"context"
	"time"

	"github.com/ardwiinoo/tunas/internal/activity"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

// Day is the reply.
type Day struct {
	Date            string `json:"date"`
	Workday         bool   `json:"workday"`
	Tasks           int    `json:"tasks"`            // open tasks
	Reminders       int    `json:"reminders"`        // pending reminders due today
	ActiveMinutes   int    `json:"active_minutes"`   // laptop activity today
	Worklog         int    `json:"worklog"`          // worklog points written today
	TomorrowHoliday string `json:"tomorrow_holiday"` // national holiday name, "" if none
	ClosingPending  bool   `json:"closing_pending"`  // a worklog prompt will still come tonight
}

// Service reads the numbers.
type Service struct {
	WL  *worklog.Service
	Rem *worklog.Reminder
}

// Day collects today's numbers.
func (s *Service) Day(ctx context.Context) (Day, error) {
	now := s.WL.Now()
	loc := s.WL.Loc
	today := worklog.LocalDate(now, loc)
	tomorrow := today.AddDate(0, 0, 1)
	d := Day{Date: today.Format(time.DateOnly)}
	rules, err := s.WL.Rules(ctx, today, tomorrow.AddDate(0, 0, 1))
	if err != nil {
		return d, err
	}
	d.Workday = rules.IsWorkday(today)
	for _, h := range rules.Holidays[tomorrow.Format(time.DateOnly)] {
		if h.Type == "holiday" {
			d.TomorrowHoliday = h.Name
			break
		}
	}
	tasks, err := s.WL.DB.OpenTasks(ctx, 1000)
	if err != nil {
		return d, err
	}
	d.Tasks = len(tasks)
	from, to := activity.DayRange(now, loc)
	rems, err := s.WL.DB.PendingReminders(ctx, 500)
	if err != nil {
		return d, err
	}
	for _, r := range rems {
		if !r.RemindAt.Before(from) && r.RemindAt.Before(to) {
			d.Reminders++
		}
	}
	bs, err := s.WL.DB.BucketsBetween(ctx, from, to)
	if err != nil {
		return d, err
	}
	secs := 0
	for _, b := range bs {
		secs += b.ActiveSeconds
	}
	d.ActiveMinutes = (secs + 30) / 60
	es, err := s.WL.DB.WorklogByDate(ctx, today)
	if err != nil {
		return d, err
	}
	d.Worklog = len(es)
	if s.Rem != nil {
		if d.ClosingPending, err = s.Rem.ClosingPending(ctx); err != nil {
			return d, err
		}
	}
	return d, nil
}
