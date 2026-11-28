package worklog

import (
	"context"
	"fmt"
	"strings"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/overtime"
)

// Work hours are the single source of the owner's working time (PRD 6.13):
// the closing reminder, the end-of-day report, greetings, the overtime
// question and quiet hours all read them instead of keeping their own.
const (
	KeyWorkStart     = "work.start"
	KeyWorkEnd       = "work.end"
	DefaultWorkStart = "08:00"
	DefaultWorkEnd   = "17:00"
	// ClosingAfterEnd is how long after work.end the closing reminder comes
	// when the owner has not set /worklog penutup.
	ClosingAfterEnd = 30
)

// WorkHours are "HH:MM" strings.
type WorkHours struct{ Start, End string }

// StartMinutes and EndMinutes are minutes since midnight.
func (w WorkHours) StartMinutes() int { m, _ := overtime.ParseHM(w.Start); return m }
func (w WorkHours) EndMinutes() int   { m, _ := overtime.ParseHM(w.End); return m }

// WorkHours reads work.start and work.end with their defaults.
func (s *Service) WorkHours(ctx context.Context) (WorkHours, error) {
	w := WorkHours{Start: DefaultWorkStart, End: DefaultWorkEnd}
	if _, err := s.DB.GetSetting(ctx, KeyWorkStart, &w.Start); err != nil {
		return w, err
	}
	if _, err := s.DB.GetSetting(ctx, KeyWorkEnd, &w.End); err != nil {
		return w, err
	}
	return w, nil
}

// ParseWorkRange reads "08:00-17:30": start before end, at least an hour.
func ParseWorkRange(args string) (WorkHours, error) {
	rg, rest, err := overtime.ParseRange(args)
	if err != nil {
		return WorkHours{}, err
	}
	switch {
	case strings.TrimSpace(rest) != "":
		return WorkHours{}, fmt.Errorf("pakai: /jamkerja 08:00-17:30")
	case rg.Start >= rg.End:
		return WorkHours{}, fmt.Errorf("jam mulai harus lebih awal dari jam selesai (jam kerja tidak melewati tengah malam)")
	case rg.End-rg.Start < 60:
		return WorkHours{}, fmt.Errorf("jam kerja minimal 1 jam")
	}
	return WorkHours{Start: overtime.FormatClock(rg.Start), End: overtime.FormatClock(rg.End)}, nil
}

// closingFromEnd is work.end + ClosingAfterEnd minutes as HH:MM (capped at 23:59).
func closingFromEnd(endClock string) string {
	m, err := overtime.ParseHM(endClock)
	if err != nil {
		return DefaultSettings().Closing
	}
	if m += ClosingAfterEnd; m > 23*60+59 {
		m = 23*60 + 59
	}
	return overtime.FormatClock(m)
}

// cmdJamKerja is /jamkerja [08:00-17:30].
func (s *Service) cmdJamKerja(ctx context.Context, args string) bot.Reply {
	if strings.TrimSpace(args) != "" {
		w, err := ParseWorkRange(args)
		if err != nil {
			return bot.Reply{Text: "❌ " + err.Error()}
		}
		if err := s.DB.SetSetting(ctx, KeyWorkStart, w.Start); err != nil {
			return errReply(s, "jamkerja", err)
		}
		if err := s.DB.SetSetting(ctx, KeyWorkEnd, w.End); err != nil {
			return errReply(s, "jamkerja", err)
		}
		return s.jamKerjaText(ctx, "✅ Tersimpan.\n")
	}
	return s.jamKerjaText(ctx, "")
}

func (s *Service) jamKerjaText(ctx context.Context, prefix string) bot.Reply {
	w, err := s.WorkHours(ctx)
	if err != nil {
		return errReply(s, "jamkerja", err)
	}
	var custom string
	found, _ := s.DB.GetSetting(ctx, KeyClosing, &custom)
	closing := closingFromEnd(w.End)
	if found {
		closing = custom + " (diatur lewat /worklog penutup)"
	}
	return bot.Reply{Text: fmt.Sprintf("%s🕘 Jam kerja: %s–%s\nHari kerja mengikuti kalender worklog (akhir pekan dan libur tidak dihitung; /libur dan /kerja dihormati).\n"+
		"Penutup worklog: %s.\nUbah: /jamkerja 08:00-17:30", prefix, w.Start, w.End, closing)}
}

// JamKerja is /jamkerja as plain text (the laptop's bubble).
func (s *Service) JamKerja(ctx context.Context, args string) string {
	return s.cmdJamKerja(ctx, args).Text
}
