package agent

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// queueAPI answers each endpoint as the test says and records the order of the calls.
type queueAPI struct {
	*Client
	mu    sync.Mutex
	calls []string
	focus error // what PostFocus answers
	water error
}

func (q *queueAPI) note(s string) { q.mu.Lock(); q.calls = append(q.calls, s); q.mu.Unlock() }

func (q *queueAPI) PostWorklog(ctx context.Context, it WorklogItem) (WorklogSaved, error) {
	q.note("worklog")
	return WorklogSaved{}, nil
}
func (q *queueAPI) PostOvertime(ctx context.Context, it OvertimeItem) (OvertimeSaved, error) {
	q.note("lembur")
	return OvertimeSaved{}, nil
}
func (q *queueAPI) PostFocus(ctx context.Context, r FocusReport) error {
	q.note("fokus")
	return q.focus
}
func (q *queueAPI) PostPetWater(ctx context.Context, r PetWaterReport) error {
	q.note("siram")
	return q.water
}

func queueRig(t *testing.T, focusErr error) (*Agent, *queueAPI, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	api := &queueAPI{Client: NewClient("http://127.0.0.1:1", "t"), focus: focusErr}
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), API: api, Log: slog.New(slog.NewTextHandler(&logs, nil)), Now: time.Now}
	a.init()
	ctx := context.Background()
	now := time.Now()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(a.Buf.QueueWorklog(ctx, WorklogItem{ClientID: "11111111-1111-4111-8111-111111111111", Date: "2026-12-13", Text: "RAHASIA isi worklog", CreatedAt: now}))
	must(a.Buf.QueueOvertime(ctx, OvertimeItem{ClientID: "22222222-2222-4222-8222-222222222222", Text: "RAHASIA lembur", Date: "2026-12-13", At: now}))
	must(a.Buf.QueueFocus(ctx, FocusReport{ClientID: "33333333-3333-4333-8333-333333333333", StartedAt: now, Minutes: 25}))
	must(a.Buf.QueuePetWater(ctx, "44444444-4444-4444-8444-444444444444", now))
	return a, api, &logs
}

// A stuck focus queue must not hold back the watering (the owner's log: focus 404, the pet never flushed).
func TestAFailingQueueDoesNotStopTheOthers(t *testing.T) {
	a, api, _ := queueRig(t, &StatusError{Code: 404})
	n, err := a.FlushWorklog(context.Background())
	if n != 3 {
		t.Fatalf("sent %d, want worklog+lembur+siram = 3", n)
	}
	if got := strings.Join(api.calls, ","); got != "worklog,lembur,fokus,siram" {
		t.Fatalf("order %s", got)
	}
	var qe *QueueError
	if !errors.As(err, &qe) || qe.Queue != "fokus" || qe.Endpoint != "POST /v1/agent/focus" {
		t.Fatalf("error %v", err)
	}
	if a.queuedFocus(context.Background()) != 1 {
		t.Fatal("the focus report was thrown away: a 404 must keep it")
	}
	if a.queuedPet(context.Background()) != 0 {
		t.Fatal("the watering was not sent")
	}
}

func TestQueueErrorNamesTheQueueAndEndpointButNotTheContent(t *testing.T) {
	a, _, _ := queueRig(t, &StatusError{Code: 500, Reason: "RAHASIA isi worklog"})
	_, err := a.FlushWorklog(context.Background())
	msg := err.Error()
	if !strings.Contains(msg, "fokus (POST /v1/agent/focus): status 500") || strings.Contains(msg, "RAHASIA") {
		t.Fatalf("%q", msg)
	}
}

func TestSeveralQueuesFailingAreAllReported(t *testing.T) {
	a, api, _ := queueRig(t, errNoNetwork)
	api.water = &StatusError{Code: 502}
	n, err := a.FlushWorklog(context.Background())
	if n != 2 || err == nil || !strings.Contains(err.Error(), "fokus") || !strings.Contains(err.Error(), "siram") {
		t.Fatalf("%d %v", n, err)
	}
}

// A 404 is not thrown away and not silent: /status says which queues the server does not know, until a send works.
func TestStatusSaysWhichQueueTheServerDoesNotKnow(t *testing.T) {
	a, api, _ := queueRig(t, &StatusError{Code: 404})
	ctx := context.Background()
	a.FlushWorklog(ctx)
	note := a.QueueNotes(ctx)
	if !strings.Contains(note, "fokus") || !strings.Contains(note, "404") || strings.Contains(note, "siram") {
		t.Fatalf("note %q", note)
	}
	api.focus = nil // the server was updated
	if n, err := a.FlushWorklog(ctx); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if note := a.QueueNotes(ctx); note != "" {
		t.Fatalf("still %q", note)
	}
}
