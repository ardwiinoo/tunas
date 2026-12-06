package kb

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ardwiinoo/tunas/internal/store"
)

// Errors of the service.
var (
	ErrNotFound = errors.New("catatan tidak ditemukan")
	ErrFull     = fmt.Errorf("sudah ada %d catatan (batas); arsipkan atau hapus yang tidak terpakai", EntriesMax)
)

// Entry is a saved note.
type Entry struct {
	ID           int64
	Title        string
	Signature    string
	ErrorExcerpt string
	Cause        string
	Solution     string
	Tags         []string
	Project      string
	Uses, Fails  int
	LastUsedAt   *time.Time
	Archived     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Content is the part the owner can change.
func (e Entry) Content() Content {
	return Content{Title: e.Title, Error: e.ErrorExcerpt, Cause: e.Cause, Solution: e.Solution, Project: e.Project, Tags: e.Tags}
}

// Service keeps the entries. It logs counts and durations only: never the text of
// an entry, of a search, or an error that may quote them.
type Service struct {
	DB  *store.DB
	Log *slog.Logger
	Now func() time.Time // nil = time.Now
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) logf(op string, n int, started time.Time) {
	if s.Log != nil {
		s.Log.Info("kb", "op", op, "n", n, "ms", s.now().Sub(started).Milliseconds())
	}
}

const entryCols = `id, title, signature, error_excerpt, cause, solution, tags, project, uses, fails, last_used_at, archived, created_at, updated_at`

func scanEntry(row pgx.Row) (Entry, error) {
	var e Entry
	err := row.Scan(&e.ID, &e.Title, &e.Signature, &e.ErrorExcerpt, &e.Cause, &e.Solution, &e.Tags, &e.Project, &e.Uses, &e.Fails, &e.LastUsedAt, &e.Archived, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

// Counts is how many entries are live and archived.
func (s *Service) Counts(ctx context.Context) (live, archived int, err error) {
	err = s.DB.Pool.QueryRow(ctx, `select count(*) filter (where not archived), count(*) filter (where archived) from kb_entries`).Scan(&live, &archived)
	return
}

// Create saves a checked and redacted entry (its signature is made from the error
// text). It refuses past 2000 entries.
func (s *Service) Create(ctx context.Context, c Content) (Entry, error) {
	started := s.now()
	live, archived, err := s.Counts(ctx)
	if err != nil {
		return Entry{}, err
	}
	if live+archived >= EntriesMax {
		return Entry{}, ErrFull
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	e, err := scanEntry(s.DB.Pool.QueryRow(ctx, `insert into kb_entries (title, signature, error_excerpt, cause, solution, tags, project)
		values ($1,$2,$3,$4,$5,$6,$7) returning `+entryCols, c.Title, Signature(c.Error), c.Error, c.Cause, c.Solution, c.Tags, c.Project))
	s.logf("create", 1, started)
	return e, err
}

// Update replaces the content of an entry (the counts and the archive state stay).
func (s *Service) Update(ctx context.Context, id int64, c Content) (Entry, error) {
	started := s.now()
	if c.Tags == nil {
		c.Tags = []string{}
	}
	e, err := scanEntry(s.DB.Pool.QueryRow(ctx, `update kb_entries set title=$2, signature=$3, error_excerpt=$4, cause=$5, solution=$6, tags=$7, project=$8, updated_at=now()
		where id=$1 returning `+entryCols, id, c.Title, Signature(c.Error), c.Error, c.Cause, c.Solution, c.Tags, c.Project))
	s.logf("update", 1, started)
	return e, err
}

// Get returns one entry, archived or not.
func (s *Service) Get(ctx context.Context, id int64) (Entry, error) {
	return scanEntry(s.DB.Pool.QueryRow(ctx, `select `+entryCols+` from kb_entries where id=$1`, id))
}

// Recent lists the newest live entries.
func (s *Service) Recent(ctx context.Context, n int) ([]Entry, error) {
	rows, err := s.DB.Pool.Query(ctx, `select `+entryCols+` from kb_entries where not archived order by updated_at desc, id desc limit $1`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Mark records that a solution worked (ok) or did not: it raises uses or fails and
// the last use. It changes the ranking, and removes nothing.
func (s *Service) Mark(ctx context.Context, id int64, ok bool) (Entry, error) {
	col := "fails"
	if ok {
		col = "uses"
	}
	return scanEntry(s.DB.Pool.QueryRow(ctx, `update kb_entries set `+col+` = `+col+` + 1, last_used_at = now() where id=$1 returning `+entryCols, id))
}

// SetArchived hides an entry from the search (or brings it back); it deletes nothing.
func (s *Service) SetArchived(ctx context.Context, id int64, archived bool) (Entry, error) {
	return scanEntry(s.DB.Pool.QueryRow(ctx, `update kb_entries set archived=$2, updated_at=now() where id=$1 returning `+entryCols, id, archived))
}

// Delete removes an entry for good: the only operation that deletes a row.
func (s *Service) Delete(ctx context.Context, id int64) error {
	tag, err := s.DB.Pool.Exec(ctx, `delete from kb_entries where id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
