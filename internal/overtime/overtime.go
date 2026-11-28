// Package overtime holds the pure rules of the overtime notes (PRD 6.12,
// Fase 10): reading a time range, durations, crossing midnight, overlaps and
// the month summary. No database and no Telegram, so the server and the
// laptop share it. Durations are always computed here, never by an LLM.
package overtime

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ardwiinoo/tunas/internal/logbatch"
)

// Limits (PRD 6.12).
const (
	MaxMinutes   = 16 * 60
	ShortMinutes = 5 // below this the owner confirms
	MaxNoteLen   = 1000
	DayMinutes   = 24 * 60
)

// Range is a start and end as minutes since midnight. End < Start means the
// overtime ends the next day.
type Range struct{ Start, End int }

var (
	// one clock token: 19:00, 19.00, 1900, 900, 19
	tok     = `\d{1,2}[:.]\d{2}|\d{1,4}`
	sep     = `(?:\s*(?:[-–—]|sampai|s/d|sd)\s*|\s+)`
	reRange = regexp.MustCompile(`(?is)^(` + tok + `)` + sep + `(` + tok + `)(?:\s+(.*))?$`)
	reLead  = regexp.MustCompile(`(?s)^(\d{1,2}[:.]\d{2}|\d{3,4})(?:\s+(.*))?$`)
)

// ErrNoRange means the text does not start with a time range.
var ErrNoRange = errors.New("jam tidak dikenali; pakai 19:00-22:30")

// ParseClock reads one clock token (see tok) as minutes since midnight.
func ParseClock(s string) (int, error) {
	var h, m int
	var err error
	switch {
	case strings.ContainsAny(s, ":."):
		hs, ms, _ := strings.Cut(strings.ReplaceAll(s, ".", ":"), ":")
		if len(ms) != 2 {
			return 0, fmt.Errorf("jam %q tidak valid", s)
		}
		h, err = strconv.Atoi(hs)
		if err == nil {
			m, err = strconv.Atoi(ms)
		}
	case len(s) <= 2:
		h, err = strconv.Atoi(s)
	case len(s) <= 4: // 900, 1900
		h, err = strconv.Atoi(s[:len(s)-2])
		if err == nil {
			m, err = strconv.Atoi(s[len(s)-2:])
		}
	default:
		err = errors.New("long")
	}
	if err != nil {
		return 0, fmt.Errorf("jam %q tidak valid", s)
	}
	if h < 0 || h > 23 {
		return 0, fmt.Errorf("jam %q tidak valid: jam harus 0-23", s)
	}
	if m < 0 || m > 59 {
		return 0, fmt.Errorf("jam %q tidak valid: menit harus 0-59", s)
	}
	return h*60 + m, nil
}

// ParseRange reads a range at the start of s and returns the rest (the note).
func ParseRange(s string) (Range, string, error) {
	m := reRange.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Range{}, "", ErrNoRange
	}
	a, err := ParseClock(m[1])
	if err != nil {
		return Range{}, "", err
	}
	b, err := ParseClock(m[2])
	if err != nil {
		return Range{}, "", err
	}
	return Range{Start: a, End: b}, m[3], nil
}

// ParseLeadingClock reads an optional clock at the start of s ("mulai
// 19:00 deploy"). Only forms that cannot be a plain number in a note count:
// with a colon or dot, or three to four digits. ok=false when there is none;
// a time-looking token that is invalid is an error.
func ParseLeadingClock(s string) (minutes int, rest string, ok bool, err error) {
	m := reLead.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, strings.TrimSpace(s), false, nil
	}
	minutes, err = ParseClock(m[1])
	if err != nil {
		return 0, "", false, err
	}
	return minutes, m[2], true, nil
}

// Request is "[date] range [note]" after /lembur.
type Request struct {
	Date      time.Time // midnight UTC of the local day
	DateGiven bool
	Range     Range
	Note      string
}

// ParseRequest reads "[kemarin|hari ini|YYYY-MM-DD] <range> [note]".
func ParseRequest(args string, today time.Time) (Request, error) {
	r := Request{Date: today}
	rest := strings.TrimSpace(args)
	if d, after, ok := logbatch.InlineMarker(rest, today); ok {
		r.Date, r.DateGiven, rest = d, true, after
	}
	if r.Date.After(today) {
		return Request{}, errors.New("tanggal belum terjadi; lembur hanya untuk hari ini atau yang sudah lewat")
	}
	rg, note, err := ParseRange(rest)
	if err != nil {
		return Request{}, err
	}
	r.Range = rg
	if r.Note, err = CleanNote(note); err != nil {
		return Request{}, err
	}
	return r, nil
}

// CleanNote joins lines into spaces and checks the length.
func CleanNote(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if n := utf8.RuneCountInString(s); n > MaxNoteLen {
		return "", fmt.Errorf("catatan terlalu panjang (%d karakter, maks %d)", n, MaxNoteLen)
	}
	return s, nil
}

// Span is the measured length of a range.
type Span struct {
	Minutes int
	NextDay bool // the end is on the day after the start
}

// Measure checks a range and computes its length.
func Measure(r Range) (Span, error) {
	if r.Start == r.End {
		return Span{}, errors.New("jam mulai dan selesai sama; lembur butuh durasi")
	}
	s := Span{Minutes: r.End - r.Start}
	if r.End < r.Start {
		s.Minutes += DayMinutes
		s.NextDay = true
	}
	if s.Minutes > MaxMinutes {
		return Span{}, fmt.Errorf("durasi %s melebihi batas %s", FormatDuration(s.Minutes), FormatDuration(MaxMinutes))
	}
	return s, nil
}

// Short reports whether the span needs the "too short" confirmation.
func (s Span) Short() bool { return s.Minutes < ShortMinutes }

// FormatClock writes minutes since midnight as HH:MM.
func FormatClock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// FormatDuration writes "3j 30m" (and "45m" under an hour).
func FormatDuration(m int) string {
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dj %02dm", m/60, m%60)
}

// Interval is a stretch of time on the local wall clock (as UTC values).
type Interval struct{ From, To time.Time }

// At places a range on a date (midnight UTC of the local day).
func At(date time.Time, r Range) Interval {
	from := date.Add(time.Duration(r.Start) * time.Minute)
	end := r.End
	if r.End < r.Start {
		end += DayMinutes
	}
	return Interval{From: from, To: date.Add(time.Duration(end) * time.Minute)}
}

// Overlaps reports whether two intervals share time (touching ends do not).
func (a Interval) Overlaps(b Interval) bool { return a.From.Before(b.To) && b.From.Before(a.To) }

// Format writes "19:00–22:30" (with " (+1)" when it ends the next day).
func (r Range) Format() string {
	s := FormatClock(r.Start) + "–" + FormatClock(r.End)
	if r.End < r.Start {
		s += " (+1)"
	}
	return s
}

// ParseHM reads a stored "HH:MM".
func ParseHM(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, err
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Open is the overtime that is running ("/lembur mulai"); only one at a time.
type Open struct {
	Date     string `json:"date"`  // YYYY-MM-DD it started
	Start    string `json:"start"` // HH:MM
	Note     string `json:"note,omitempty"`
	Reminded bool   `json:"reminded,omitempty"` // the "still running" nudge was sent
	ClientID string `json:"client_id,omitempty"`
	// Asked is the date the 06:00 fallback question was sent; Proposed is
	// the "YYYY-MM-DD HH:MM" of the last activity it offered as the end.
	Asked    string `json:"asked,omitempty"`
	Proposed string `json:"proposed,omitempty"`
}

// StartedAt is the start as a time in loc.
func (o Open) StartedAt(loc *time.Location) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04", o.Date+" "+o.Start, loc)
}

var reViewMonth = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// IsView reports whether /lembur arguments only read (the month summary);
// everything else writes and goes through the laptop's offline queue.
func IsView(args string) bool {
	f := strings.Fields(strings.ToLower(args))
	switch {
	case len(f) == 0:
		return true
	case len(f) == 1:
		return reViewMonth.MatchString(f[0])
	case len(f) == 2:
		return f[0] == "bulan" && (f[1] == "lalu" || f[1] == "ini")
	}
	return false
}
