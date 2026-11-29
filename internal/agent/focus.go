package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// The focus timer (PRD Fase 12d). The laptop keeps the time, so a session
// survives the server being away; the server only keeps the record. While a
// session runs the character shows the "fokus" form with a progress bar and no
// bubble that nobody asked for appears (see AmbientCheck).

// Focus limits (the same numbers as the server's).
const (
	FocusDefault   = 25
	FocusMin       = 5
	FocusMax       = 120
	focusKV        = "focus.running"
	focusSampleGap = 2 * time.Minute // a longer gap between two ticks means the laptop slept
)

// FocusSession is a running (or just finished) session.
type FocusSession struct {
	ClientID  string    `json:"client_id"`
	StartedAt time.Time `json:"started_at"`
	Minutes   int       `json:"minutes"`
}

// End is when the session is due to end.
func (f FocusSession) End() time.Time { return f.StartedAt.Add(time.Duration(f.Minutes) * time.Minute) }

// FocusReport is what the server is told: POST /v1/agent/focus.
type FocusReport struct {
	ClientID  string     `json:"client_id"`
	StartedAt time.Time  `json:"started_at"`
	Minutes   int        `json:"minutes"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Completed bool       `json:"completed"`
}

// PostFocus sends a focus report (idempotent on ClientID).
func (c *Client) PostFocus(ctx context.Context, r FocusReport) error {
	return c.do(ctx, http.MethodPost, "/v1/agent/focus", r, nil)
}

// FocusAPI is the part of the client the focus timer needs.
type FocusAPI interface {
	PostFocus(ctx context.Context, r FocusReport) error
}

type focusState struct {
	mu       sync.Mutex
	loaded   bool
	cur      *FocusSession
	lastTick time.Time
}

// QueueFocus keeps a report until the server has it; a later report of the
// same session replaces the earlier one.
func (b *Buffer) QueueFocus(ctx context.Context, r FocusReport) error {
	var ended any
	if r.EndedAt != nil {
		ended = r.EndedAt.Unix()
	}
	done := 0
	if r.Completed {
		done = 1
	}
	_, err := b.db.ExecContext(ctx, `insert into focus_queue(client_id, started_at, minutes, ended_at, completed) values(?, ?, ?, ?, ?)
		on conflict(client_id) do update set ended_at = excluded.ended_at, completed = excluded.completed`,
		r.ClientID, r.StartedAt.Unix(), r.Minutes, ended, done)
	return err
}

// PendingFocus lists the queued reports, oldest first.
func (b *Buffer) PendingFocus(ctx context.Context) ([]FocusReport, error) {
	rows, err := b.db.QueryContext(ctx, `select client_id, started_at, minutes, ended_at, completed from focus_queue order by started_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FocusReport
	for rows.Next() {
		var r FocusReport
		var st int64
		var ended *int64
		var done int
		if err := rows.Scan(&r.ClientID, &st, &r.Minutes, &ended, &done); err != nil {
			return nil, err
		}
		r.StartedAt, r.Completed = time.Unix(st, 0), done == 1
		if ended != nil {
			t := time.Unix(*ended, 0)
			r.EndedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DoneFocus removes a report the server confirmed (or rejected for good).
func (b *Buffer) DoneFocus(ctx context.Context, r FocusReport) error {
	// only the version that was sent: a newer report of the session stays queued
	var ended any
	if r.EndedAt != nil {
		ended = r.EndedAt.Unix()
	}
	_, err := b.db.ExecContext(ctx, `delete from focus_queue where client_id = ? and ended_at is ? and completed = ?`,
		r.ClientID, ended, map[bool]int{true: 1, false: 0}[r.Completed])
	return err
}

func (a *Agent) report(ctx context.Context, r FocusReport) {
	if a.Buf == nil {
		return
	}
	if err := a.Buf.QueueFocus(ctx, r); err != nil {
		a.Log.Warn("focus report not kept", "err", err)
		return
	}
	a.queueChanged(ctx)
	a.kickWorklog() // the resend loop sends it (and keeps trying while offline)
}

// sendFocus posts one queued report and removes it once the server has it
// (or has rejected it for good: a 400 will never succeed).
func (a *Agent) sendFocus(ctx context.Context, r FocusReport) error {
	api, ok := a.API.(FocusAPI)
	if !ok {
		return errors.New("focus not supported by this API")
	}
	err := api.PostFocus(ctx, r)
	var se *StatusError
	if errors.As(err, &se) && se.Code == http.StatusBadRequest {
		a.Log.Warn("focus report rejected by the server", "reason", se.Reason)
		err = nil
	}
	if err != nil {
		return err
	}
	if err := a.Buf.DoneFocus(ctx, r); err != nil {
		return err
	}
	a.queueChanged(ctx)
	return nil
}

// flushFocus sends every queued report; it stops at the first failure.
func (a *Agent) flushFocus(ctx context.Context) (int, error) {
	items, err := a.Buf.PendingFocus(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range items {
		if err := a.sendFocus(ctx, r); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (a *Agent) queuedFocus(ctx context.Context) int {
	items, err := a.Buf.PendingFocus(ctx)
	if err != nil {
		return 0
	}
	return len(items)
}

// loadFocus restores a session after a restart (f.mu held).
func (a *Agent) loadFocus(ctx context.Context) {
	f := &a.focus
	if f.loaded || a.Buf == nil {
		return
	}
	f.loaded = true
	v, err := a.Buf.GetKV(ctx, focusKV)
	if err != nil || v == "" {
		return
	}
	var s FocusSession
	if json.Unmarshal([]byte(v), &s) == nil && s.ClientID != "" && s.Minutes > 0 {
		f.cur = &s
	}
}

func (a *Agent) saveFocus(ctx context.Context) {
	if a.Buf == nil {
		return
	}
	v := ""
	if a.focus.cur != nil {
		b, _ := json.Marshal(a.focus.cur)
		v = string(b)
	}
	if err := a.Buf.SetKV(ctx, focusKV, v); err != nil {
		a.Log.Debug("focus session not saved", "err", err)
	}
}

// ErrFocusRunning means a session is already going.
var ErrFocusRunning = errors.New("sesi fokus masih berjalan")

// ParseFocusMinutes reads the minutes of "fokus [menit]" ("" = the default).
func ParseFocusMinutes(s string) (int, error) {
	var n int
	if s == "" {
		return FocusDefault, nil
	}
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil || fmt.Sprint(n) != s {
		return 0, errors.New("menitnya harus angka, mis. fokus 25")
	}
	if n < FocusMin || n > FocusMax {
		return 0, fmt.Errorf("lama sesi %d sampai %d menit", FocusMin, FocusMax)
	}
	return n, nil
}

// StartFocus begins a session of the given minutes now. clientID "" makes a new
// one (a session started on the laptop); the server passes its own when the
// owner started it from Telegram, with the time it started there.
func (a *Agent) StartFocus(ctx context.Context, minutes int, clientID string, startedAt time.Time) (FocusSession, error) {
	a.init()
	if minutes < FocusMin || minutes > FocusMax {
		return FocusSession{}, fmt.Errorf("lama sesi %d sampai %d menit", FocusMin, FocusMax)
	}
	now := a.Now()
	f := &a.focus
	f.mu.Lock()
	a.loadFocus(ctx)
	if f.cur != nil {
		running := *f.cur
		f.mu.Unlock()
		return running, ErrFocusRunning
	}
	if clientID == "" {
		clientID = newClientID()
	}
	if startedAt.IsZero() {
		startedAt = now
	}
	s := FocusSession{ClientID: clientID, StartedAt: startedAt, Minutes: minutes}
	if !s.End().After(now) { // asked for long ago (the laptop was off): close the record, show nothing
		f.mu.Unlock()
		t := startedAt
		a.report(ctx, FocusReport{ClientID: clientID, StartedAt: startedAt, Minutes: minutes, EndedAt: &t})
		return s, errors.New("sesi itu sudah lewat")
	}
	f.cur, f.lastTick = &s, now
	a.saveFocus(ctx)
	f.mu.Unlock()
	a.report(ctx, FocusReport{ClientID: clientID, StartedAt: startedAt, Minutes: minutes})
	a.Log.Info("focus session started", "minutes", minutes)
	return s, nil
}

// CancelFocus ends the running session early. clientID "" cancels whatever
// runs; otherwise only that session (the server cancelled it). reported=false
// skips telling the server (it already knows).
func (a *Agent) CancelFocus(ctx context.Context, clientID string, reported bool) bool {
	a.init()
	now := a.Now()
	f := &a.focus
	f.mu.Lock()
	a.loadFocus(ctx)
	s := f.cur
	if s == nil || (clientID != "" && s.ClientID != clientID) {
		f.mu.Unlock()
		return false
	}
	f.cur = nil
	a.saveFocus(ctx)
	f.mu.Unlock()
	if reported {
		t := now
		a.report(ctx, FocusReport{ClientID: s.ClientID, StartedAt: s.StartedAt, Minutes: s.Minutes, EndedAt: &t})
	}
	a.Log.Info("focus session cancelled")
	if a.OnFocusEnd != nil {
		a.OnFocusEnd(FocusEnd{Minutes: s.Minutes})
	}
	return true
}

// FocusEnd tells the overlay a session ended.
type FocusEnd struct {
	Minutes   int
	Completed bool
}

// FocusRunning reports whether a session is going at now.
func (a *Agent) FocusRunning(now time.Time) bool {
	_, ok := a.FocusProgress(now)
	return ok
}

// FocusProgress is how far a running session is, in (0, 1].
func (a *Agent) FocusProgress(now time.Time) (float64, bool) {
	f := &a.focus
	f.mu.Lock()
	defer f.mu.Unlock()
	a.loadFocus(context.Background())
	if f.cur == nil {
		return 0, false
	}
	frac := float64(now.Sub(f.cur.StartedAt)) / float64(time.Duration(f.cur.Minutes)*time.Minute)
	return min(max(frac, 0.01), 1), true
}

// stepFocus feeds one sample: it ends a session whose time is up. A session
// counts as completed only when the agent watched it run to the end; one that
// ran out while the laptop slept or the agent was not running does not.
func (a *Agent) stepFocus(ctx context.Context, now time.Time) {
	f := &a.focus
	f.mu.Lock()
	a.loadFocus(ctx)
	s := f.cur
	if s == nil {
		f.mu.Unlock()
		return
	}
	watched := !f.lastTick.IsZero() && now.Sub(f.lastTick) <= focusSampleGap
	f.lastTick = now
	if now.Before(s.End()) {
		f.mu.Unlock()
		return
	}
	f.cur = nil
	a.saveFocus(ctx)
	f.mu.Unlock()
	end := s.End()
	if !watched {
		a.report(ctx, FocusReport{ClientID: s.ClientID, StartedAt: s.StartedAt, Minutes: s.Minutes, EndedAt: &end})
		a.Log.Info("focus session ran out unwatched")
		if a.OnFocusEnd != nil {
			a.OnFocusEnd(FocusEnd{Minutes: s.Minutes})
		}
		return
	}
	a.report(ctx, FocusReport{ClientID: s.ClientID, StartedAt: s.StartedAt, Minutes: s.Minutes, EndedAt: &end, Completed: true})
	a.Log.Info("focus session completed", "minutes", s.Minutes)
	a.cheer()
	a.coffeeBreak()
	if a.OnFocusEnd != nil {
		a.OnFocusEnd(FocusEnd{Minutes: s.Minutes, Completed: true})
	}
}

// focusEvent applies focus.start / focus.cancel from the server (a.mu is held:
// no waiting in here).
func (a *Agent) focusEvent(typ string, payload []byte) {
	var p struct {
		ClientID  string    `json:"client_id"`
		Minutes   int       `json:"minutes"`
		StartedAt time.Time `json:"started_at"`
	}
	if json.Unmarshal(payload, &p) != nil || p.ClientID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		switch typ {
		case "focus.start":
			if _, err := a.StartFocus(ctx, p.Minutes, p.ClientID, p.StartedAt); err != nil {
				a.Log.Info("focus.start not applied", "err", err)
			}
		case "focus.cancel":
			a.CancelFocus(ctx, p.ClientID, false)
		}
	}()
}
