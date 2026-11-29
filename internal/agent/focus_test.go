package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/api"
	"github.com/ardwiinoo/tunas/internal/focus"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

type focusRig struct {
	a    *Agent
	now  time.Time
	ends []FocusEnd
}

func newFocusRig(t *testing.T) *focusRig {
	t.Helper()
	r := &focusRig{now: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	r.a = &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler)}
	r.a.init()
	r.a.Now = func() time.Time { return r.now }
	r.a.OnFocusEnd = func(e FocusEnd) { r.ends = append(r.ends, e) }
	return r
}

// tick runs samples every 10 s for d.
func (r *focusRig) tick(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(10 * time.Second)
		r.a.stepFocus(context.Background(), r.now)
	}
}

func (r *focusRig) reports(t *testing.T) []FocusReport {
	t.Helper()
	rs, err := r.a.Buf.PendingFocus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestFocusSessionRunsToTheEnd(t *testing.T) {
	r := newFocusRig(t)
	ctx := context.Background()
	if _, ok := r.a.FocusProgress(r.now); ok || r.a.FocusRunning(r.now) {
		t.Fatal("running before it started")
	}
	s, err := r.a.StartFocus(ctx, 25, "", time.Time{})
	if err != nil || s.Minutes != 25 || s.ClientID == "" {
		t.Fatalf("start = %+v %v", s, err)
	}
	if rs := r.reports(t); len(rs) != 1 || rs[0].EndedAt != nil || rs[0].Minutes != 25 || rs[0].ClientID != s.ClientID {
		t.Fatalf("start report = %+v", rs)
	}
	if _, err := r.a.StartFocus(ctx, 10, "", time.Time{}); err != ErrFocusRunning {
		t.Fatalf("a second start = %v", err)
	}
	r.tick(12*time.Minute + 30*time.Second)
	frac, ok := r.a.FocusProgress(r.now)
	if !ok || frac < 0.49 || frac > 0.51 {
		t.Fatalf("progress at half time = %v %v", frac, ok)
	}
	r.tick(12*time.Minute + 20*time.Second)
	if !r.a.FocusRunning(r.now) || len(r.ends) != 0 {
		t.Fatal("ended early")
	}
	r.tick(20 * time.Second)
	if r.a.FocusRunning(r.now) {
		t.Fatal("still running after its time")
	}
	if len(r.ends) != 1 || !r.ends[0].Completed || r.ends[0].Minutes != 25 {
		t.Fatalf("ends = %+v", r.ends)
	}
	rs := r.reports(t) // the end report replaced the start report: one row per session
	if len(rs) != 1 || rs[0].EndedAt == nil || !rs[0].Completed || !rs[0].EndedAt.Equal(s.StartedAt.Add(25*time.Minute)) {
		t.Fatalf("end report = %+v", rs)
	}
	// and nothing more happens
	r.tick(5 * time.Minute)
	if len(r.ends) != 1 {
		t.Fatal("ended twice")
	}
}

func TestFocusCancel(t *testing.T) {
	r := newFocusRig(t)
	ctx := context.Background()
	if r.a.CancelFocus(ctx, "", true) {
		t.Fatal("cancelled nothing")
	}
	s, _ := r.a.StartFocus(ctx, 25, "", time.Time{})
	r.tick(5 * time.Minute)
	if !r.a.CancelFocus(ctx, "", true) || r.a.FocusRunning(r.now) {
		t.Fatal("not cancelled")
	}
	if len(r.ends) != 1 || r.ends[0].Completed {
		t.Fatalf("ends = %+v", r.ends)
	}
	rs := r.reports(t)
	if len(rs) != 1 || rs[0].Completed || rs[0].EndedAt == nil || !rs[0].EndedAt.Equal(r.now) || rs[0].ClientID != s.ClientID {
		t.Fatalf("cancel report = %+v", rs)
	}
	r.tick(30 * time.Minute)
	if len(r.ends) != 1 {
		t.Fatal("a cancelled session ended again")
	}
	// a new one can start
	if _, err := r.a.StartFocus(ctx, 5, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	// the server cancelling (/fokus batal): only that session, and no report back
	id := r.a.focus.cur.ClientID
	if r.a.CancelFocus(ctx, "someone-else", false) {
		t.Fatal("cancelled another session")
	}
	if !r.a.CancelFocus(ctx, id, false) {
		t.Fatal("the server's cancel was ignored")
	}
	for _, x := range r.reports(t) {
		if x.ClientID == id && x.EndedAt != nil {
			t.Fatalf("reported back a cancel the server made: %+v", x)
		}
	}
}

func TestFocusSurvivesARestartInTheMiddle(t *testing.T) {
	r := newFocusRig(t)
	ctx := context.Background()
	s, _ := r.a.StartFocus(ctx, 25, "", time.Time{})
	r.tick(10 * time.Minute)
	b := &Agent{Cfg: testCfg(), Buf: r.a.Buf, Log: slog.New(slog.DiscardHandler)} // the agent restarts
	b.init()
	b.Now = func() time.Time { return r.now }
	b.OnFocusEnd = r.a.OnFocusEnd
	if !b.FocusRunning(r.now) {
		t.Fatal("the session was lost in the restart")
	}
	if frac, _ := b.FocusProgress(r.now); frac < 0.39 || frac > 0.41 {
		t.Fatalf("progress after the restart = %v", frac)
	}
	for end := r.now.Add(16 * time.Minute); r.now.Before(end); {
		r.now = r.now.Add(10 * time.Second)
		b.stepFocus(ctx, r.now)
	}
	if len(r.ends) != 1 || !r.ends[0].Completed {
		t.Fatalf("ends = %+v (the restarted agent watched the rest)", r.ends)
	}
	if rs := r.reports(t); len(rs) != 1 || !rs[0].Completed || rs[0].ClientID != s.ClientID {
		t.Fatalf("reports = %+v", rs)
	}
}

func TestFocusThatRanOutUnwatchedIsNotCompleted(t *testing.T) {
	// the agent was not running when the time was up
	r := newFocusRig(t)
	ctx := context.Background()
	s, _ := r.a.StartFocus(ctx, 25, "", time.Time{})
	r.tick(5 * time.Minute)
	r.now = r.now.Add(time.Hour)
	b := &Agent{Cfg: testCfg(), Buf: r.a.Buf, Log: slog.New(slog.DiscardHandler)}
	b.init()
	b.Now = func() time.Time { return r.now }
	b.OnFocusEnd = r.a.OnFocusEnd
	b.stepFocus(ctx, r.now)
	if b.FocusRunning(r.now) || len(r.ends) != 1 || r.ends[0].Completed {
		t.Fatalf("after the restart: ends %+v", r.ends)
	}
	rs := r.reports(t)
	if len(rs) != 1 || rs[0].Completed || rs[0].EndedAt == nil || !rs[0].EndedAt.Equal(s.StartedAt.Add(25*time.Minute)) {
		t.Fatalf("report = %+v", rs)
	}
	// the laptop slept through the end
	r2 := newFocusRig(t)
	r2.a.StartFocus(ctx, 25, "", time.Time{}) //nolint:errcheck
	r2.tick(10 * time.Minute)
	r2.now = r2.now.Add(30 * time.Minute) // asleep
	r2.a.stepFocus(ctx, r2.now)
	if len(r2.ends) != 1 || r2.ends[0].Completed {
		t.Fatalf("a session slept through counted as completed: %+v", r2.ends)
	}
}

func TestFocusFromTelegramEvents(t *testing.T) {
	r := newFocusRig(t)
	ctx := context.Background()
	id := focus.NewID()
	payload := func(id string, minutes int, at time.Time) []byte {
		b, _ := json.Marshal(map[string]any{"client_id": id, "minutes": minutes, "started_at": at.UTC().Format(time.RFC3339)})
		return b
	}
	wait := func() {
		for i := 0; i < 100; i++ {
			time.Sleep(10 * time.Millisecond)
			r.a.focus.mu.Lock()
			done := r.a.focus.cur != nil
			r.a.focus.mu.Unlock()
			if done {
				return
			}
		}
	}
	r.a.focusEvent("focus.start", payload(id, 25, r.now.Add(-30*time.Second)))
	wait()
	if !r.a.FocusRunning(r.now) || r.a.focus.cur.ClientID != id {
		t.Fatal("the server's start was not applied")
	}
	// the same event delivered again, or another start while it runs: ignored
	r.a.focusEvent("focus.start", payload(focus.NewID(), 50, r.now))
	time.Sleep(50 * time.Millisecond)
	if r.a.focus.cur.ClientID != id || r.a.focus.cur.Minutes != 25 {
		t.Fatalf("a second start replaced the first: %+v", r.a.focus.cur)
	}
	r.a.focusEvent("focus.cancel", payload("another-session", 0, r.now))
	time.Sleep(50 * time.Millisecond)
	if !r.a.FocusRunning(r.now) {
		t.Fatal("a cancel for another session stopped this one")
	}
	r.a.focusEvent("focus.cancel", payload(id, 0, r.now))
	for i := 0; i < 100 && r.a.FocusRunning(r.now); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if r.a.FocusRunning(r.now) {
		t.Fatal("the server's cancel did not stop it")
	}
	// a start that was waiting while the laptop was off: its time is gone, only the record is closed
	old := focus.NewID()
	r.a.focusEvent("focus.start", payload(old, 25, r.now.Add(-time.Hour)))
	time.Sleep(100 * time.Millisecond)
	if r.a.FocusRunning(r.now) {
		t.Fatal("a session from an hour ago started")
	}
	found := false
	for _, x := range r.reports(t) {
		if x.ClientID == old && x.EndedAt != nil && !x.Completed {
			found = true
		}
	}
	if !found {
		t.Fatalf("the stale session was not closed on the server: %+v", r.reports(t))
	}
	_ = ctx
}

func TestFocusHoldsBackAmbientBubblesButNotReminders(t *testing.T) {
	r := newFocusRig(t)
	ctx := context.Background()
	noon := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.now = noon
	if ok, _ := r.a.AmbientCheck("baterai", noon); !ok {
		t.Fatal("held back with no session")
	}
	r.a.StartFocus(ctx, 25, "", time.Time{}) //nolint:errcheck
	if ok, why := r.a.AmbientCheck("baterai", noon.Add(time.Minute)); ok || why != "focus" {
		t.Fatalf("during a session: %v %q", ok, why)
	}
	if r.a.DNDReason(noon.Add(time.Minute)) != "" {
		t.Fatal("a focus session counts as do-not-disturb: due reminders would be held")
	}
	// a due reminder still shows during the session
	r.a.mu.Lock()
	r.a.queueReminder(1, "minum obat", 0, noon.Add(time.Minute))
	got := r.a.reminder
	r.a.mu.Unlock()
	if got != "minum obat" {
		t.Fatalf("reminder during focus = %q", got)
	}
	r.tick(26 * time.Minute)
	if ok, _ := r.a.AmbientCheck("baterai", r.now); !ok {
		t.Fatal("held back after the session")
	}
}

func TestFocusReportQueueKeepsTheLatestPerSession(t *testing.T) {
	b := openBuf(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	r := FocusReport{ClientID: "a", StartedAt: start, Minutes: 25}
	if err := b.QueueFocus(ctx, r); err != nil {
		t.Fatal(err)
	}
	pending, _ := b.PendingFocus(ctx)
	sent := pending[0] // the start report is on its way ...
	end := start.Add(25 * time.Minute)
	r.EndedAt, r.Completed = &end, true
	if err := b.QueueFocus(ctx, r); err != nil { // ... when the end report is queued
		t.Fatal(err)
	}
	if err := b.DoneFocus(ctx, sent); err != nil { // the confirmation of the start must not drop the end
		t.Fatal(err)
	}
	pending, _ = b.PendingFocus(ctx)
	if len(pending) != 1 || pending[0].EndedAt == nil || !pending[0].Completed {
		t.Fatalf("pending = %+v", pending)
	}
	if err := b.DoneFocus(ctx, pending[0]); err != nil {
		t.Fatal(err)
	}
	if pending, _ = b.PendingFocus(ctx); len(pending) != 0 {
		t.Fatalf("not removed: %+v", pending)
	}
}

func TestParseFocusMinutes(t *testing.T) {
	for in, want := range map[string]int{"": 25, "5": 5, "25": 25, "120": 120} {
		if got, err := ParseFocusMinutes(in); err != nil || got != want {
			t.Errorf("%q = %d %v", in, got, err)
		}
	}
	for _, in := range []string{"4", "121", "0", "-5", "abc", "25x", "1.5", "999999999999"} {
		if _, err := ParseFocusMinutes(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

// With the real server: offline, the session's reports wait; online they arrive
// once and count in the server's totals.
func TestFocusReportsReachTheServerOnceAfterBeingOffline(t *testing.T) {
	db := storetest.New(t)
	ctx := context.Background()
	_, token, _ := db.CreateDevice(ctx, "laptop")
	fs := &focus.Service{DB: db, Now: time.Now, Loc: time.UTC}
	srv := httptest.NewServer(api.New(slog.New(slog.DiscardHandler), api.Options{DB: db,
		Focus: func(ctx context.Context, r api.FocusReport) error {
			err := fs.Apply(ctx, focus.Report{ClientID: r.ClientID, StartedAt: r.StartedAt, Minutes: r.Minutes, EndedAt: r.EndedAt, Completed: r.Completed})
			if bad, ok := err.(*focus.BadReport); ok {
				return &api.WorklogInputError{Reason: bad.Reason}
			}
			return err
		}}))
	t.Cleanup(srv.Close)
	sw := &switchAPI{Client: NewClient(srv.URL, token)}
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), API: &focusSwitch{switchAPI: sw}, Log: slog.New(slog.DiscardHandler)}
	a.init()
	start := time.Now().Add(-26 * time.Minute)
	a.Now = func() time.Time { return start }
	sw.offline.Store(true)
	s, err := a.StartFocus(ctx, 25, "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for at := start; at.Before(start.Add(26 * time.Minute)); {
		at = at.Add(10 * time.Second)
		a.Now = func() time.Time { return at }
		a.stepFocus(ctx, at)
	}
	if a.QueuedWorklog(ctx) != 1 {
		t.Fatalf("queued = %d (one row per session)", a.QueuedWorklog(ctx))
	}
	if n, err := a.FlushWorklog(ctx); n != 0 || err == nil {
		t.Fatalf("flush offline = %d %v", n, err)
	}
	sw.offline.Store(false)
	if n, err := a.FlushWorklog(ctx); n != 1 || err != nil {
		t.Fatalf("flush = %d %v", n, err)
	}
	f, err := db.FocusByClientID(ctx, s.ClientID)
	if err != nil || !f.Completed || f.EndedAt == nil || f.PlannedMinutes != 25 {
		t.Fatalf("stored = %+v %v", f, err)
	}
	// a resend (the confirmation was lost) changes nothing
	if err := a.Buf.QueueFocus(ctx, FocusReport{ClientID: s.ClientID, StartedAt: s.StartedAt, Minutes: 25}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.FlushWorklog(ctx); err != nil {
		t.Fatal(err)
	}
	tot, _ := db.FocusTotalsBetween(ctx, start.Add(-time.Hour), time.Now().Add(time.Hour))
	if tot != (store.FocusTotal{Done: 1, Minutes: 25}) {
		t.Fatalf("totals = %+v", tot)
	}
}

// focusSwitch adds PostFocus to the switchable test client.
type focusSwitch struct{ *switchAPI }

func (f *focusSwitch) PostFocus(ctx context.Context, r FocusReport) error {
	if f.offline.Load() {
		return errNoNetwork
	}
	return f.Client.PostFocus(ctx, r)
}

func (f *focusSwitch) PostWorklog(ctx context.Context, it WorklogItem) (WorklogSaved, error) {
	return f.switchAPI.PostWorklog(ctx, it)
}

func (f *focusSwitch) PostOvertime(ctx context.Context, it OvertimeItem) (OvertimeSaved, error) {
	return f.switchAPI.PostOvertime(ctx, it)
}
