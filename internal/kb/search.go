package kb

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// The search: a keyword match on the text (tsvector, words OR-ed together) and a
// trigram match on the signature (tolerant of typos), added with fixed weights, plus
// a small bonus from how often the solution worked. The numbers were set by the
// corpus test (search_test.go) and are constants, not settings.
const (
	WeightText  = 0.55
	WeightTrig  = 0.35
	WeightUsage = 0.10
	// MatchMin is the least score of the match itself (text + signature, without the
	// bonus) that counts as a hit. Below it the answer is "no note matches".
	MatchMin = 0.30
	// MaxHits is how many notes a search gives.
	MaxHits = 5
	// the SQL pre-filter on the trigram side, before scoring
	trigSimilarityMin     = 0.25
	trigWordSimilarityMin = 0.40
	candidateLimit        = 50
)

// Hit is one note of a search.
type Hit struct {
	Entry Entry
	Score float64 // the match, plus the bonus
	Match float64 // text and signature only
}

// Bonus is the small gain from the use of a note: -1 to 1 for (uses - fails) of
// -5 to 5.
func Bonus(uses, fails int) float64 {
	d := min(max(uses-fails, -5), 5)
	return float64(d) / 5
}

// TextScore is the text part of a score, 0..1: half of the rank of the match
// (ts_rank_cd, already scaled to 0..1) and half of the share of the search words
// that the note has. The rank alone is too low for a search of one rare word and
// too high for a common one; the share tells a note that has all the words from a
// note that has one of many.
func TextScore(rank, cover float64) float64 { return 0.5*rank + 0.5*cover }

// Score combines a text score (0..1, see TextScore), a trigram similarity (0..1) and
// the use of the note.
func Score(text, trig float64, uses, fails int) (match, total float64) {
	match = WeightText*text + WeightTrig*trig
	return match, match + WeightUsage*Bonus(uses, fails)
}

// Search finds notes for a pasted error or some words. The text is cut to 2000
// characters, prepared like a signature and NEVER stored or logged; only the
// number of hits and the time are logged. Archived notes do not appear. The words
// reach the database only as parameters of plainto_tsquery, so no character of the
// text can change the query.
func (s *Service) Search(ctx context.Context, q string) ([]Hit, error) {
	started := s.now()
	q = strings.ToValidUTF8(strings.ReplaceAll(q, "\x00", ""), "") // the database refuses NUL and broken UTF-8
	norm := QueryText(q)
	terms := Terms(q)
	if norm == "" && len(terms) == 0 {
		s.logf("search", 0, started)
		return nil, nil
	}
	args := []any{norm}
	tsExpr, tsRank, tsWhere, tsCover := "''::tsquery", "0::float8", "false", "0::float8"
	if len(terms) > 0 {
		parts := make([]string, len(terms))
		covers := make([]string, len(terms))
		for i, t := range terms {
			args = append(args, t)
			parts[i] = fmt.Sprintf("plainto_tsquery('simple', $%d)", i+2)
			covers[i] = fmt.Sprintf("(tsv @@ %s)::int", parts[i])
		}
		tsCover = "((" + strings.Join(covers, " + ") + ")::float8 / " + fmt.Sprint(len(terms)) + ")"
		tsExpr = strings.Join(parts, " || ")
		tsRank = "ts_rank_cd(tsv, q.q, 32)::float8"
		tsWhere = "tsv @@ q.q"
	}
	sql := fmt.Sprintf(`select kb_entries.id, %s as ts, %s as cover,
			greatest(similarity(signature, $1), word_similarity(signature, $1))::float8 as trig
		from kb_entries, (select %s as q) q
		where not archived and (%s or similarity(signature, $1) >= %v or word_similarity(signature, $1) >= %v)
		limit %d`, tsRank, tsCover, tsExpr, tsWhere, trigSimilarityMin, trigWordSimilarityMin, candidateLimit)
	rows, err := s.DB.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	type cand struct {
		id                int64
		text, cover, trig float64
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.id, &c.text, &c.cover, &c.trig); err != nil {
			rows.Close()
			return nil, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var hits []Hit
	for _, c := range cands {
		e, err := s.Get(ctx, c.id)
		if err != nil {
			continue
		}
		if debugScores != nil {
			debugScores(e.Title, c.text, c.cover, c.trig)
		}
		match, total := Score(TextScore(c.text, c.cover), c.trig, e.Uses, e.Fails)
		if match < MatchMin {
			continue
		}
		hits = append(hits, Hit{Entry: e, Score: total, Match: match})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Entry.Uses != hits[j].Entry.Uses {
			return hits[i].Entry.Uses > hits[j].Entry.Uses
		}
		return hits[i].Entry.ID > hits[j].Entry.ID
	})
	if len(hits) > MaxHits {
		hits = hits[:MaxHits]
	}
	s.logf("search", len(hits), started)
	return hits, nil
}

// debugScores is set by tests that print the parts of a score.
var debugScores func(title string, text, cover, trig float64)
