package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// FocusSession is one run of the focus timer (PRD 5.6).
type FocusSession struct {
	ID             int64
	StartedAt      time.Time
	PlannedMinutes int
	EndedAt        *time.Time
	Completed      bool
	ClientID       string
}

const focusCols = `id, started_at, planned_minutes, ended_at, completed, coalesce(client_id::text, '')`

func scanFocus(r pgx.Row, f *FocusSession) error {
	return r.Scan(&f.ID, &f.StartedAt, &f.PlannedMinutes, &f.EndedAt, &f.Completed, &f.ClientID)
}

// StartFocus records a session that began. A resend with the same client_id
// returns the stored one (created=false) and changes nothing.
func (db *DB) StartFocus(ctx context.Context, clientID string, started time.Time, planned int) (FocusSession, bool, error) {
	var f FocusSession
	err := scanFocus(db.Pool.QueryRow(ctx, `insert into focus_sessions(client_id, started_at, planned_minutes)
		values ($1::uuid, $2, $3) on conflict (client_id) do nothing returning `+focusCols, clientID, started, planned), &f)
	if errors.Is(err, pgx.ErrNoRows) { // seen before
		f, err = db.FocusByClientID(ctx, clientID)
		return f, false, err
	}
	return f, err == nil, err
}

// FocusByClientID finds a session.
func (db *DB) FocusByClientID(ctx context.Context, clientID string) (FocusSession, error) {
	var f FocusSession
	err := scanFocus(db.Pool.QueryRow(ctx, `select `+focusCols+` from focus_sessions where client_id = $1::uuid`, clientID), &f)
	return f, notFound(err)
}

// EndFocus closes a session. Only a running one is changed: a resend, or a
// late cancel after it completed, leaves the stored result alone.
func (db *DB) EndFocus(ctx context.Context, clientID string, ended time.Time, completed bool) (FocusSession, error) {
	var f FocusSession
	err := scanFocus(db.Pool.QueryRow(ctx, `update focus_sessions set ended_at = $2, completed = $3
		where client_id = $1::uuid and ended_at is null returning `+focusCols, clientID, ended, completed), &f)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.FocusByClientID(ctx, clientID)
	}
	return f, err
}

// RunningFocus is the session that is still running at now (started, not
// ended, and its planned time not over), if any.
func (db *DB) RunningFocus(ctx context.Context, now time.Time) (FocusSession, bool, error) {
	var f FocusSession
	err := scanFocus(db.Pool.QueryRow(ctx, `select `+focusCols+` from focus_sessions
		where ended_at is null and started_at + planned_minutes * interval '1 minute' > $1
		order by started_at desc limit 1`, now), &f)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, false, nil
	}
	return f, err == nil, err
}

// FocusTotal sums the sessions that started in a range.
type FocusTotal struct {
	Done      int // ran to their full time
	Minutes   int // minutes of those
	Cancelled int // ended early
}

// FocusTotalsBetween counts sessions by start time in [from, to).
func (db *DB) FocusTotalsBetween(ctx context.Context, from, to time.Time) (FocusTotal, error) {
	var t FocusTotal
	err := db.Pool.QueryRow(ctx, `select
		count(*) filter (where completed),
		coalesce(sum(planned_minutes) filter (where completed), 0),
		count(*) filter (where not completed and ended_at is not null)
		from focus_sessions where started_at >= $1 and started_at < $2`, from, to).Scan(&t.Done, &t.Minutes, &t.Cancelled)
	return t, err
}
