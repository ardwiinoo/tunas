package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Pet is the one row of the watering game (PRD 5.6).
type Pet struct {
	XP             int
	Streak         int
	BestStreak     int
	StreakDay      *time.Time // the last working day that counted (midnight UTC)
	LastWateredAt  *time.Time
	GameOn         bool
	TotalWaterings int
}

const petCols = `xp, streak, best_streak, streak_day, last_watered_at, game_on, total_waterings`

// Pet reads the game row, making it on first use.
func (db *DB) Pet(ctx context.Context) (Pet, error) {
	if _, err := db.Pool.Exec(ctx, `insert into pet_state(id) values (1) on conflict do nothing`); err != nil {
		return Pet{}, err
	}
	var p Pet
	err := db.Pool.QueryRow(ctx, `select `+petCols+` from pet_state where id = 1`).
		Scan(&p.XP, &p.Streak, &p.BestStreak, &p.StreakDay, &p.LastWateredAt, &p.GameOn, &p.TotalWaterings)
	return p, err
}

// SetPetGame switches the game on or off. Switching it on starts the water
// clock when there is none yet, so Tunas is not thirsty on the first day.
func (db *DB) SetPetGame(ctx context.Context, on bool, now time.Time) error {
	if _, err := db.Pet(ctx); err != nil {
		return err
	}
	_, err := db.Pool.Exec(ctx, `update pet_state set game_on = $1,
		last_watered_at = case when $1 and last_watered_at is null then $2 else last_watered_at end,
		updated_at = $2 where id = 1`, on, now)
	return err
}

// PetEventCount is how many XP events of a kind a day has had.
func (db *DB) PetEventCount(ctx context.Context, day time.Time, kind string) (int, error) {
	var n int
	err := db.Pool.QueryRow(ctx, `select count(*) from pet_events where day = $1 and kind = $2`, day, kind).Scan(&n)
	return n, err
}

// AddPetXP records an XP event and adds it to the total (XP never decreases);
// it returns the new total. A client_id seen before changes nothing (dup=true).
func (db *DB) AddPetXP(ctx context.Context, day time.Time, kind string, xp int, clientID string, now time.Time) (total int, dup bool, err error) {
	if xp <= 0 {
		return 0, false, errors.New("xp must be positive")
	}
	if _, err = db.Pet(ctx); err != nil {
		return 0, false, err
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var cid any
	if clientID != "" {
		cid = clientID
	}
	tag, err := tx.Exec(ctx, `insert into pet_events(day, kind, xp, client_id) values ($1, $2, $3, $4::uuid)
		on conflict (client_id) do nothing`, day, kind, xp, cid)
	if err != nil {
		return 0, false, err
	}
	if tag.RowsAffected() == 0 {
		dup = true
	} else if _, err = tx.Exec(ctx, `update pet_state set xp = xp + $1, updated_at = $2 where id = 1`, xp, now); err != nil {
		return 0, false, err
	}
	if err = tx.QueryRow(ctx, `select xp from pet_state where id = 1`).Scan(&total); err != nil {
		return 0, false, err
	}
	return total, dup, tx.Commit(ctx)
}

// RecordWatering stores a watering once (a resend returns dup=true), moves the
// water clock and the counter, and updates the streak fields.
func (db *DB) RecordWatering(ctx context.Context, clientID string, at time.Time, day time.Time, streak, best int, streakDay *time.Time) (dup bool, err error) {
	if _, err = db.Pet(ctx); err != nil {
		return false, err
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	tag, err := tx.Exec(ctx, `insert into pet_waterings(client_id, watered_at, day) values ($1::uuid, $2, $3) on conflict do nothing`, clientID, at, day)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return true, nil
	}
	_, err = tx.Exec(ctx, `update pet_state set last_watered_at = greatest(coalesce(last_watered_at, $1), $1),
		total_waterings = total_waterings + 1, streak = $2, best_streak = $3, streak_day = $4, updated_at = $1 where id = 1`,
		at, streak, best, streakDay)
	if err != nil {
		return false, err
	}
	return false, tx.Commit(ctx)
}

// ActiveSecondsSince sums the laptop's active seconds from a moment on.
func (db *DB) ActiveSecondsSince(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := db.Pool.QueryRow(ctx, `select coalesce(sum(active_seconds), 0) from activity_buckets where bucket_start >= $1`, since).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// WateringsOn counts the waterings of a local day.
func (db *DB) WateringsOn(ctx context.Context, day time.Time) (int, error) {
	var n int
	err := db.Pool.QueryRow(ctx, `select count(*) from pet_waterings where day = $1`, day).Scan(&n)
	return n, err
}
