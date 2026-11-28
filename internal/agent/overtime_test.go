package agent

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/api"
	"github.com/ardwiinoo/tunas/internal/lembur"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

func (s *switchAPI) PostOvertime(ctx context.Context, it OvertimeItem) (OvertimeSaved, error) {
	if s.offline.Load() {
		return OvertimeSaved{}, errNoNetwork
	}
	return s.Client.PostOvertime(ctx, it)
}

// overtimeAPI adapts the real service for the test server (as cmd/server does).
type overtimeAPI struct{ svc *lembur.Service }

func (o overtimeAPI) Do(ctx context.Context, clientID, text, date string, at time.Time) (api.OvertimeSaved, error) {
	r, err := o.svc.AgentDo(ctx, lembur.AgentReq{ClientID: clientID, Text: text, Date: date, At: at})
	var bad *worklog.InputError
	if errors.As(err, &bad) {
		return api.OvertimeSaved{}, &api.WorklogInputError{Reason: bad.Reason}
	}
	return api.OvertimeSaved{ID: r.ID, Text: r.Text, Duplicate: r.Duplicate}, err
}
func (o overtimeAPI) Month(context.Context, string) (any, error)          { return nil, nil }
func (o overtimeAPI) Edit(context.Context, int64, string) (string, error) { return "", nil }
func (o overtimeAPI) Delete(context.Context, int64) error                 { return nil }
func (o overtimeAPI) State(context.Context) (any, error)                  { return map[string]any{}, nil }

func overtimeRig(t *testing.T) (*Agent, *switchAPI, *store.DB) {
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	jkt, _ := time.LoadLocation("Asia/Jakarta")
	wl := &worklog.Service{DB: db, Loc: jkt, Now: time.Now, Log: slog.New(slog.DiscardHandler), ChatID: 1}
	srv := httptest.NewServer(api.New(slog.New(slog.DiscardHandler), api.Options{DB: db, Overtime: overtimeAPI{&lembur.Service{WL: wl}}}))
	t.Cleanup(srv.Close)
	sw := &switchAPI{Client: NewClient(srv.URL, token)}
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), API: sw, Log: slog.New(slog.DiscardHandler)}
	// the agent's "today" must be the server's (Jakarta): on a UTC runner the dates differ from 17:00 UTC on
	a.Now = func() time.Time { return time.Now().In(jkt) }
	a.init()
	return a, sw, db
}

func overtimeRows(t *testing.T, db *store.DB) []store.OvertimeEntry {
	t.Helper()
	es, err := db.OvertimeBetween(context.Background(), time.Now().AddDate(0, 0, -2), time.Now().AddDate(0, 0, 3))
	if err != nil {
		t.Fatal(err)
	}
	return es
}

// The acceptance test of PRD Fase 10: with the server off, a note from the
// laptop waits ("menunggu sinkron") and arrives exactly once afterwards.
func TestOvertimeOfflineThenSentExactlyOnce(t *testing.T) {
	a, sw, db := overtimeRig(t)
	ctx := context.Background()

	sw.offline.Store(true)
	res, err := a.WriteOvertime(ctx, "01:00-02:30 deploy malam")
	if err != nil || !res.Queued || res.Synced || res.Show() != "Tersimpan ✓ (menunggu sinkron)" {
		t.Fatalf("offline = %+v %v", res, err)
	}
	if a.QueuedWorklog(ctx) != 1 || len(overtimeRows(t, db)) != 0 {
		t.Fatal("kept locally only")
	}
	if n, err := a.FlushWorklog(ctx); n != 0 || err == nil {
		t.Fatalf("flush while offline = %d %v", n, err)
	}
	sw.offline.Store(false)
	if n, err := a.FlushWorklog(ctx); n != 1 || err != nil {
		t.Fatalf("flush = %d %v", n, err)
	}
	rows := overtimeRows(t, db)
	if len(rows) != 1 || rows[0].Minutes != 90 || rows[0].Note != "deploy malam" || rows[0].Source != "agent" {
		t.Fatalf("rows = %+v", rows)
	}
	if a.QueuedWorklog(ctx) != 0 {
		t.Fatal("queue not emptied")
	}
	// the same command resent (the confirmation was lost on the way) saves nothing more
	items, _ := a.Buf.PendingOvertime(ctx)
	if len(items) != 0 {
		t.Fatalf("queue = %+v", items)
	}
	it := OvertimeItem{ClientID: rows[0].ClientID, Text: "01:00-02:30 deploy malam", Date: time.Now().Format(time.DateOnly), At: time.Now()}
	if err := a.Buf.QueueOvertime(ctx, it); err != nil {
		t.Fatal(err)
	}
	if _, err := a.FlushWorklog(ctx); err != nil {
		t.Fatal(err)
	}
	if rows = overtimeRows(t, db); len(rows) != 1 {
		t.Fatalf("a resend saved %d rows", len(rows))
	}
}

func TestOvertimeRejectionIsNotKept(t *testing.T) {
	a, _, db := overtimeRig(t)
	ctx := context.Background()
	res, err := a.WriteOvertime(ctx, "25:00-26:00 x")
	if err != nil || res.Reject == "" || res.Queued || !strings.HasPrefix(res.Show(), "❌ ") {
		t.Fatalf("rejected = %+v %v", res, err)
	}
	if a.QueuedWorklog(ctx) != 0 || len(overtimeRows(t, db)) != 0 {
		t.Fatal("a rejected command was kept")
	}
	if res, _ := a.WriteOvertime(ctx, "03:00-04:00 ok"); !res.Synced || !strings.HasPrefix(res.Show(), "✅ Lembur tersimpan") {
		t.Fatalf("saved = %+v", res)
	}
}

func TestOvertimeStartAndFinishFromTheLaptopOffline(t *testing.T) {
	a, sw, db := overtimeRig(t)
	ctx := context.Background()
	t0 := time.Now().Add(-90 * time.Minute)
	a.Now = func() time.Time { return t0 }
	sw.offline.Store(true)
	if res, _ := a.WriteOvertime(ctx, "mulai"); !res.Queued {
		t.Fatalf("mulai = %+v", res)
	}
	a.Now = func() time.Time { return t0.Add(75 * time.Minute) }
	if res, _ := a.WriteOvertime(ctx, "selesai"); !res.Queued {
		t.Fatalf("selesai = %+v", res)
	}
	sw.offline.Store(false)
	a.Now = time.Now
	if n, err := a.FlushWorklog(ctx); n != 2 || err != nil {
		t.Fatalf("flush = %d %v", n, err)
	}
	rows := overtimeRows(t, db)
	if len(rows) != 1 || rows[0].Minutes != 75 {
		t.Fatalf("rows = %+v (the times are the ones typed, not the ones sent)", rows)
	}
}
