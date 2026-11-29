// Package focus is the server side of the focus timer (PRD Fase 12d): /fokus
// on Telegram, the reports from the laptop, and the line in /today and the
// end-of-day report. The laptop keeps the time; the server keeps the record.
// No LLM.
package focus

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/store"
)

// Limits (PRD 12d).
const (
	DefaultMinutes = 25
	MinMinutes     = 5
	MaxMinutes     = 120
	// MinXPMinutes is the least a full session must be to count for XP (12f).
	MinXPMinutes = 15
	// BreakMinutes is the break suggested when a session ends.
	BreakMinutes = 5
)

// Event types sent to the laptop.
const (
	EventStart  = "focus.start"
	EventCancel = "focus.cancel"
)

var reUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ParseMinutes reads the optional minutes ("", "25", "25 menit", "25m").
func ParseMinutes(s string) (int, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return DefaultMinutes, nil
	}
	s = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s, "menit"), "mnt"), "m")
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, errors.New("menitnya harus angka, mis. 25")
	}
	if n < MinMinutes || n > MaxMinutes {
		return 0, fmt.Errorf("lama sesi %d sampai %d menit", MinMinutes, MaxMinutes)
	}
	return n, nil
}

// NewID makes a client id (UUID v4).
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Service is /fokus and the laptop reports.
type Service struct {
	DB  *store.DB
	Now func() time.Time
	Loc *time.Location
	// OnCompleted is called once when a session ran its full time (minutes planned). Optional.
	OnCompleted func(ctx context.Context, minutes int)
}

const trouble = "Maaf, ada gangguan di server. Coba lagi sebentar."

// Command is /fokus [menit] | /fokus batal.
func (s *Service) Command(ctx context.Context, args string) string {
	arg := strings.ToLower(strings.TrimSpace(args))
	if arg == "batal" || arg == "stop" {
		return s.cancel(ctx)
	}
	n, err := ParseMinutes(arg)
	if err != nil {
		return "❌ " + err.Error() + "\nPakai: /fokus [menit] · /fokus batal"
	}
	now := s.Now()
	run, ok, err := s.DB.RunningFocus(ctx, now)
	if err != nil {
		return trouble
	}
	if ok {
		left := run.StartedAt.Add(time.Duration(run.PlannedMinutes) * time.Minute).Sub(now)
		return fmt.Sprintf("🎯 Sesi fokus masih berjalan, sisa %d menit. Batalkan dengan /fokus batal.", int(math.Ceil(left.Minutes())))
	}
	id := NewID()
	if _, _, err := s.DB.StartFocus(ctx, id, now, n); err != nil {
		return trouble
	}
	if err := s.DB.CreateEvent(ctx, EventStart, map[string]any{"client_id": id, "minutes": n, "started_at": now.UTC().Format(time.RFC3339)}); err != nil {
		return trouble
	}
	return fmt.Sprintf("🎯 Sesi fokus %d menit dimulai. Laptop mengikutinya dalam beberapa detik: bubble ditahan sampai selesai. Batalkan dengan /fokus batal.", n)
}

func (s *Service) cancel(ctx context.Context) string {
	run, ok, err := s.DB.RunningFocus(ctx, s.Now())
	if err != nil {
		return trouble
	}
	if !ok {
		return "Tidak ada sesi fokus yang berjalan."
	}
	if _, err := s.DB.EndFocus(ctx, run.ClientID, s.Now(), false); err != nil {
		return trouble
	}
	if err := s.DB.CreateEvent(ctx, EventCancel, map[string]any{"client_id": run.ClientID}); err != nil {
		return trouble
	}
	return "🛑 Sesi fokus dibatalkan."
}

// Report is what the laptop sends: a session that started, or one that ended
// (EndedAt set).
type Report struct {
	ClientID  string
	StartedAt time.Time
	Minutes   int
	EndedAt   *time.Time
	Completed bool
}

// BadReport is a rejected report (400 with the reason).
type BadReport struct{ Reason string }

func (e *BadReport) Error() string { return e.Reason }

// Apply stores a report from the laptop; a resend changes nothing.
func (s *Service) Apply(ctx context.Context, r Report) error {
	now := s.Now()
	switch {
	case !reUUID.MatchString(r.ClientID):
		return &BadReport{"client_id harus UUID"}
	case r.Minutes < MinMinutes || r.Minutes > MaxMinutes:
		return &BadReport{fmt.Sprintf("lama sesi %d sampai %d menit", MinMinutes, MaxMinutes)}
	case r.StartedAt.IsZero() || r.StartedAt.After(now.Add(5*time.Minute)) || r.StartedAt.Before(now.Add(-48*time.Hour)):
		return &BadReport{"started_at di luar rentang"}
	case r.EndedAt != nil && (r.EndedAt.Before(r.StartedAt) || r.EndedAt.After(now.Add(5*time.Minute))):
		return &BadReport{"ended_at di luar rentang"}
	case r.Completed && r.EndedAt == nil:
		return &BadReport{"completed butuh ended_at"}
	case r.Completed && r.EndedAt.Sub(r.StartedAt) < time.Duration(r.Minutes)*time.Minute-time.Minute:
		return &BadReport{"sesi selesai penuh tidak mungkin lebih pendek dari rencananya"}
	}
	if _, _, err := s.DB.StartFocus(ctx, r.ClientID, r.StartedAt, r.Minutes); err != nil {
		return err
	}
	if r.EndedAt == nil {
		return nil
	}
	before, err := s.DB.FocusByClientID(ctx, r.ClientID)
	if err != nil {
		return err
	}
	if _, err := s.DB.EndFocus(ctx, r.ClientID, *r.EndedAt, r.Completed); err != nil {
		return err
	}
	if r.Completed && before.EndedAt == nil && s.OnCompleted != nil { // the first time only: a resend does not count again
		s.OnCompleted(ctx, r.Minutes)
	}
	return nil
}

// Line is the focus line of /today and the end-of-day report ("" when there
// was none).
func Line(t store.FocusTotal) string {
	if t.Done == 0 && t.Cancelled == 0 {
		return ""
	}
	s := fmt.Sprintf("🎯 Timer fokus: %d sesi selesai, %d menit", t.Done, t.Minutes)
	if t.Cancelled > 0 {
		s += fmt.Sprintf(" (%d dibatalkan)", t.Cancelled)
	}
	return s
}
