package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/api"
	"github.com/ardwiinoo/tunas/internal/apps"
	"github.com/ardwiinoo/tunas/internal/assist"
	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/dayinfo"
	"github.com/ardwiinoo/tunas/internal/domaincmd"
	"github.com/ardwiinoo/tunas/internal/focus"
	"github.com/ardwiinoo/tunas/internal/jokecmd"
	"github.com/ardwiinoo/tunas/internal/jokes"
	"github.com/ardwiinoo/tunas/internal/lembur"
	"github.com/ardwiinoo/tunas/internal/pet"
	"github.com/ardwiinoo/tunas/internal/quiet"
	"github.com/ardwiinoo/tunas/internal/status"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

func testDeps(db *store.DB) apiDeps {
	return apiDeps{DB: db, Status: &status.Service{}, WL: &worklog.Service{}, Rem: &worklog.Reminder{}, Lembur: &lembur.Service{},
		Quiet: &quiet.Service{}, Pet: &pet.Service{}, JokeCmd: &jokecmd.Service{}, Jokes: &jokes.Service{}, Day: &dayinfo.Service{},
		Focus: &focus.Service{}, Asst: &assist.Assistant{}, Cmds: &bot.Commands{}, Apps: &apps.Service{}, Domain: &domaincmd.Service{},
		Loc: time.UTC, NotifyOwner: func(context.Context, string) error { return nil }}
}

// Every field of api.Options that serve could leave out is a route that answers 404 on the real server
// (the focus report did exactly that). Only the fields that have a default may stay empty.
func TestEveryAPIOptionIsWired(t *testing.T) {
	o := apiOptions(testDeps(&store.DB{}))
	optional := map[string]bool{"Now": true, "RatePerMinute": true, "RateBurst": true}
	v, ty := reflect.ValueOf(o), reflect.TypeOf(o)
	for i := 0; i < ty.NumField(); i++ {
		if f := ty.Field(i); !optional[f.Name] && v.Field(i).IsZero() {
			t.Errorf("api.Options.%s is not wired in apiOptions: its endpoint answers 404", f.Name)
		}
	}
}

// The endpoints the laptop agent calls must exist on the server built from apiOptions: without a token they
// answer 401, never 404 (a missing route) or 405.
func TestServerAnswersEveryEndpointTheAgentCalls(t *testing.T) {
	db := storetest.New(t)
	srv := httptest.NewServer(api.New(slog.New(slog.NewTextHandler(io.Discard, nil)), apiOptions(testDeps(db))))
	defer srv.Close()
	for _, e := range []string{
		"POST /v1/agent/activity", "POST /v1/agent/heartbeat", "GET /v1/agent/events", "POST /v1/agent/events/ack",
		"GET /v1/agent/state", "POST /v1/agent/focus", "POST /v1/agent/pet/water", "GET /v1/agent/day", "GET /v1/agent/joke",
		"POST /v1/agent/worklog", "GET /v1/agent/worklog/today", "GET /v1/agent/worklog/day", "GET /v1/agent/worklog/month",
		"POST /v1/agent/worklog/mute", "PATCH /v1/agent/worklog/entries/1", "DELETE /v1/agent/worklog/entries/1",
		"POST /v1/agent/worklog/prompts/1/answer", "POST /v1/agent/overtime", "GET /v1/agent/overtime/month",
		"PATCH /v1/agent/overtime/1", "DELETE /v1/agent/overtime/1", "POST /v1/agent/categories/seed", "POST /v1/agent/projects",
		"POST /v1/agent/domains", "GET /v1/agent/status/summary", "POST /v1/agent/chat", "POST /v1/agent/chat/confirm",
		"POST /v1/agent/command",
	} {
		method, path, _ := strings.Cut(e, " ")
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader("{}"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
			t.Errorf("%s answers %d: the endpoint is not wired on the server", e, resp.StatusCode)
		}
	}
}

// A rejected focus report is the owner's data problem, not a server error: 400, so the agent does not resend it forever.
func TestFocusReportRejectedIsABadRequestNotAnInternalError(t *testing.T) {
	d := testDeps(nil)
	d.Focus = &focus.Service{Now: time.Now, Loc: time.UTC}
	err := d.focusApply()(context.Background(), api.FocusReport{ClientID: "bukan-uuid", Minutes: 25})
	var bad *api.WorklogInputError
	if !errors.As(err, &bad) {
		t.Fatalf("got %v, want an input error (400)", err)
	}
}
