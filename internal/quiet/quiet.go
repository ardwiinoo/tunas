// Package quiet is the server side of /dnd and /cerewet (PRD Fase 12a): a
// do-not-disturb window and how many bubbles the character may show on its
// own per day. The laptop applies both; this package only keeps the settings
// and answers the owner.
package quiet

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

// Settings keys.
const (
	KeyDNDUntil  = "dnd.until"     // RFC 3339 time
	KeyLevel     = "ambient.level" // rendah | sedang | tinggi
	DefaultLevel = "sedang"
)

// Limits of a manual do-not-disturb.
const (
	MinDND = 5 * time.Minute
	MaxDND = 12 * time.Hour
)

// Levels are the /cerewet choices; the laptop turns them into bubbles per day
// (3, 8 and 15 by default).
var Levels = []string{"rendah", "sedang", "tinggi"}

var reDur = regexp.MustCompile(`^(\d+(?:[.,]\d+)?)\s*(m|mnt|menit|j|jam|h)$`)

// ParseDuration reads "30m", "30 menit", "1j", "1,5 jam".
func ParseDuration(s string) (time.Duration, error) {
	m := reDur.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if m == nil {
		return 0, fmt.Errorf("durasi %q tidak dikenali; contoh: 30m, 1j, 90m", s)
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
	if err != nil {
		return 0, fmt.Errorf("durasi %q tidak dikenali", s)
	}
	unit := time.Minute
	if m[2] == "j" || m[2] == "jam" || m[2] == "h" {
		unit = time.Hour
	}
	d := time.Duration(n * float64(unit))
	switch {
	case d < MinDND:
		return 0, fmt.Errorf("minimal %d menit", int(MinDND/time.Minute))
	case d > MaxDND:
		return 0, fmt.Errorf("maksimal %d jam; untuk lebih lama pakai besok", int(MaxDND/time.Hour))
	}
	return d, nil
}

// Service reads and writes the settings.
type Service struct {
	DB  *store.DB
	Loc *time.Location
	Now func() time.Time
}

// Until is the end of the do-not-disturb window (zero when none or over).
func (s *Service) Until(ctx context.Context) (time.Time, error) {
	var raw string
	found, err := s.DB.GetSetting(ctx, KeyDNDUntil, &raw)
	if err != nil || !found {
		return time.Time{}, err
	}
	t, perr := time.Parse(time.RFC3339, raw)
	if perr != nil || !t.After(s.Now()) {
		return time.Time{}, nil
	}
	return t, nil
}

// Level is the /cerewet level.
func (s *Service) Level(ctx context.Context) (string, error) {
	lv := DefaultLevel
	if _, err := s.DB.GetSetting(ctx, KeyLevel, &lv); err != nil {
		return lv, err
	}
	for _, ok := range Levels {
		if lv == ok {
			return lv, nil
		}
	}
	return DefaultLevel, nil
}

func (s *Service) tomorrowMorning(ctx context.Context) time.Time {
	start := worklog.DefaultWorkStart
	_, _ = s.DB.GetSetting(ctx, worklog.KeyWorkStart, &start)
	t, err := time.Parse("15:04", start)
	if err != nil {
		t, _ = time.Parse("15:04", worklog.DefaultWorkStart)
	}
	n := s.Now().In(s.Loc).AddDate(0, 0, 1)
	return time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), 0, 0, s.Loc)
}

const trouble = "Maaf, ada gangguan di server. Coba lagi sebentar."

// DND is /dnd [30m|1j|besok|off].
func (s *Service) DND(ctx context.Context, args string) string {
	arg := strings.ToLower(strings.TrimSpace(args))
	switch arg {
	case "":
		return s.dndStatus(ctx, "")
	case "off", "mati", "selesai", "batal":
		if err := s.DB.DeleteSetting(ctx, KeyDNDUntil); err != nil {
			return trouble
		}
		return "🔔 Jangan ganggu dimatikan. (Bila kamu menyalakannya dari ikon tray, matikan di sana.)"
	}
	var until time.Time
	if arg == "besok" {
		until = s.tomorrowMorning(ctx)
	} else {
		d, err := ParseDuration(arg)
		if err != nil {
			return "❌ " + err.Error() + "\nPakai: /dnd 30m · /dnd 1j · /dnd besok · /dnd off"
		}
		until = s.Now().Add(d)
	}
	if err := s.DB.SetSetting(ctx, KeyDNDUntil, until.UTC().Format(time.RFC3339)); err != nil {
		return trouble
	}
	return s.dndStatus(ctx, "✅ ")
}

func (s *Service) dndStatus(ctx context.Context, prefix string) string {
	until, err := s.Until(ctx)
	if err != nil {
		return trouble
	}
	if until.IsZero() {
		return "🔔 Jangan ganggu mati. Pakai: /dnd 30m · /dnd 1j · /dnd besok · /dnd off"
	}
	return fmt.Sprintf("%s🔕 Jangan ganggu sampai %s. Karakter tidak memunculkan bubble sendiri; pengingat ditahan paling lama 30 menit. Laptop mengikuti ≤ 2 menit.",
		prefix, until.In(s.Loc).Format("15:04, 2 Jan"))
}

// Cerewet is /cerewet [rendah|sedang|tinggi].
func (s *Service) Cerewet(ctx context.Context, args string) string {
	arg := strings.ToLower(strings.TrimSpace(args))
	if arg != "" {
		ok := false
		for _, l := range Levels {
			ok = ok || l == arg
		}
		if !ok {
			return "Pakai: /cerewet rendah|sedang|tinggi"
		}
		if err := s.DB.SetSetting(ctx, KeyLevel, arg); err != nil {
			return trouble
		}
	}
	lv, err := s.Level(ctx)
	if err != nil {
		return trouble
	}
	prefix := ""
	if arg != "" {
		prefix = "✅ "
	}
	return fmt.Sprintf("%sTingkat cerewet: %s (rendah 3 · sedang 8 · tinggi 15 bubble per hari, bawaan). "+
		"Hanya bubble yang muncul sendiri yang dihitung; pengingat dan jawaban atas perintahmu tidak. Laptop mengikuti ≤ 2 menit.", prefix, lv)
}
