package main

import (
	"context"
	"errors"
	"time"

	"github.com/ardwiinoo/tunas/internal/api"
	"github.com/ardwiinoo/tunas/internal/apps"
	"github.com/ardwiinoo/tunas/internal/assist"
	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/dayinfo"
	"github.com/ardwiinoo/tunas/internal/domaincmd"
	"github.com/ardwiinoo/tunas/internal/focus"
	"github.com/ardwiinoo/tunas/internal/forms"
	"github.com/ardwiinoo/tunas/internal/jokecmd"
	"github.com/ardwiinoo/tunas/internal/jokes"
	"github.com/ardwiinoo/tunas/internal/lembur"
	"github.com/ardwiinoo/tunas/internal/llm"
	"github.com/ardwiinoo/tunas/internal/pet"
	"github.com/ardwiinoo/tunas/internal/quiet"
	"github.com/ardwiinoo/tunas/internal/status"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

// apiDeps are the services the HTTP API of the laptop is built from. serve builds them; a test builds
// the same Options from them to check that no endpoint of the agent is left unwired.
type apiDeps struct {
	DB          *store.DB
	Status      *status.Service
	WL          *worklog.Service
	Rem         *worklog.Reminder
	Lembur      *lembur.Service
	Quiet       *quiet.Service
	Pet         *pet.Service
	JokeCmd     *jokecmd.Service
	Jokes       *jokes.Service
	Day         *dayinfo.Service
	Focus       *focus.Service
	Asst        *assist.Assistant
	Cmds        *bot.Commands
	Apps        *apps.Service
	Domain      *domaincmd.Service
	Loc         *time.Location
	NotifyOwner func(ctx context.Context, text string) error
}

// focusApply stores a focus report from the laptop. A rejected report is a 400 (the agent must not resend it).
func (d apiDeps) focusApply() func(ctx context.Context, r api.FocusReport) error {
	return func(ctx context.Context, r api.FocusReport) error {
		err := d.Focus.Apply(ctx, focus.Report{ClientID: r.ClientID, StartedAt: r.StartedAt, Minutes: r.Minutes, EndedAt: r.EndedAt, Completed: r.Completed})
		var bad *focus.BadReport
		if errors.As(err, &bad) {
			return &api.WorklogInputError{Reason: bad.Reason}
		}
		return err
	}
}

// apiOptions wires the API of the laptop. Every optional part is set here: a part that is not set is a
// route that answers 404 (apioptions_test.go fails when one is missing).
func apiOptions(d apiDeps) api.Options {
	return api.Options{DB: d.DB, StatusSummary: d.Status.Summary,
		Calendar: calendarAPI{d.WL},
		Notify:   func(ctx context.Context, text string) error { return d.NotifyOwner(ctx, text) },
		Command: func(ctx context.Context, cmd, args string) (string, bool) {
			return laptopCommand(ctx, cmd, args, d.Cmds, d.Status, d.Apps, d.Domain, d.WL, d.Lembur, d.Quiet, d.Pet, d.JokeCmd, d.Loc)
		},
		// the bubble uses the same pipeline as Telegram (intent, fixed
		// queries, confirmation), plus "cari ..." for web search
		Chat: func(ctx context.Context, form, text string, history []api.ChatTurn) (api.ChatResult, error) {
			// /cari from the bubble (the allowed command; "cari ..." works too)
			if q, ok := searchQuery(text); ok {
				r := d.Asst.Search(ctx, q)
				res := api.ChatResult{Reply: r.Text, Search: r.Searched}
				for _, s := range r.Sources {
					res.Sources = append(res.Sources, api.ChatSource{Title: s.Title, URL: s.URL})
				}
				return res, nil
			}
			f := forms.Form(form)
			if !forms.Valid(f) {
				f = d.Asst.ActiveForm(ctx)
			}
			hist := make([]llm.Message, len(history))
			for i, t := range history {
				hist[i] = llm.Message{Role: t.Role, Content: t.Text}
			}
			r, err := d.Asst.Handle(ctx, f, text, hist)
			return api.ChatResult{Reply: r.Text, ConfirmID: assist.ConfirmID(r)}, err
		},
		Confirm:  d.Asst.Confirm,
		Worklog:  worklogAPI{svc: d.WL, rem: d.Rem},
		Overtime: overtimeAPI{d.Lembur},
		Pet:      petAPI{d.Pet},
		Jokes:    d.Jokes,
		Focus:    d.focusApply(),
		Day:      func(ctx context.Context) (any, error) { return d.Day.Day(ctx) },
		Ambient: func(ctx context.Context) (*time.Time, string, error) {
			u, err := d.Quiet.Until(ctx)
			if err != nil {
				return nil, "", err
			}
			lv, err := d.Quiet.Level(ctx)
			if u.IsZero() {
				return nil, lv, err
			}
			return &u, lv, err
		},
	}
}
