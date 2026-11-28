package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// OvertimeEntry is one overtime note (PRD 5.5).
type OvertimeEntry struct {
	ID        int64
	Date      time.Time // the local date it started, as midnight UTC
	Start     string    // "HH:MM"
	End       string    // "HH:MM"; earlier than Start = ends the next day
	Minutes   int
	Note      string
	Source    string // telegram | agent
	ClientID  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

const overtimeCols = `id, work_date, to_char(start_time,'HH24:MI'), to_char(end_time,'HH24:MI'), minutes, note, source,
	coalesce(client_id::text,''), created_at, updated_at`

func scanOvertime(r pgx.Row, e *OvertimeEntry) error {
	return r.Scan(&e.ID, &e.Date, &e.Start, &e.End, &e.Minutes, &e.Note, &e.Source, &e.ClientID, &e.CreatedAt, &e.UpdatedAt)
}

func collectOvertime(rows pgx.Rows, err error) ([]OvertimeEntry, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (OvertimeEntry, error) {
		var e OvertimeEntry
		return e, scanOvertime(r, &e)
	})
}

// AddOvertime stores an entry. With a client_id a resend returns the stored
// entry and duplicate=true instead of saving twice.
func (db *DB) AddOvertime(ctx context.Context, e OvertimeEntry) (OvertimeEntry, bool, error) {
	var cid any
	if e.ClientID != "" {
		cid = e.ClientID
	}
	err := scanOvertime(db.Pool.QueryRow(ctx, `insert into overtime_entries(work_date, start_time, end_time, minutes, note, source, client_id)
		values ($1, $2::time, $3::time, $4, $5, $6, $7::uuid) returning `+overtimeCols,
		e.Date, e.Start, e.End, e.Minutes, e.Note, e.Source, cid), &e)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && e.ClientID != "" { // client_id seen before
		got, gerr := db.OvertimeByClientID(ctx, e.ClientID)
		return got, true, gerr
	}
	return e, false, err
}

// OvertimeByClientID finds the entry a laptop resend refers to.
func (db *DB) OvertimeByClientID(ctx context.Context, clientID string) (OvertimeEntry, error) {
	var e OvertimeEntry
	err := scanOvertime(db.Pool.QueryRow(ctx, `select `+overtimeCols+` from overtime_entries where client_id = $1::uuid`, clientID), &e)
	return e, notFound(err)
}

// OvertimeByID reads one entry.
func (db *DB) OvertimeByID(ctx context.Context, id int64) (OvertimeEntry, error) {
	var e OvertimeEntry
	err := scanOvertime(db.Pool.QueryRow(ctx, `select `+overtimeCols+` from overtime_entries where id = $1`, id), &e)
	return e, notFound(err)
}

// OvertimeBetween lists entries that started in [from, to), oldest first.
func (db *DB) OvertimeBetween(ctx context.Context, from, to time.Time) ([]OvertimeEntry, error) {
	return collectOvertime(db.Pool.Query(ctx, `select `+overtimeCols+` from overtime_entries
		where work_date >= $1 and work_date < $2 order by work_date, start_time, id`, from, to))
}

// OvertimeNear lists entries that started within a day of d (the ones that
// can overlap an interval on d, including one running past midnight).
func (db *DB) OvertimeNear(ctx context.Context, d time.Time) ([]OvertimeEntry, error) {
	return db.OvertimeBetween(ctx, d.AddDate(0, 0, -1), d.AddDate(0, 0, 2))
}

// UpdateOvertime rewrites the time range and note of an entry.
func (db *DB) UpdateOvertime(ctx context.Context, e OvertimeEntry, now time.Time) (OvertimeEntry, error) {
	err := scanOvertime(db.Pool.QueryRow(ctx, `update overtime_entries set work_date=$2, start_time=$3::time, end_time=$4::time,
		minutes=$5, note=$6, updated_at=$7 where id=$1 returning `+overtimeCols,
		e.ID, e.Date, e.Start, e.End, e.Minutes, e.Note, now), &e)
	return e, notFound(err)
}

// DeleteOvertime removes an entry.
func (db *DB) DeleteOvertime(ctx context.Context, id int64) (OvertimeEntry, error) {
	var e OvertimeEntry
	err := scanOvertime(db.Pool.QueryRow(ctx, `delete from overtime_entries where id=$1 returning `+overtimeCols, id), &e)
	return e, notFound(err)
}
