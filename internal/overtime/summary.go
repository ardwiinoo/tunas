package overtime

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

var (
	dayShort   = [...]string{"Min", "Sen", "Sel", "Rab", "Kam", "Jum", "Sab"}
	monthNames = [...]string{"Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli",
		"Agustus", "September", "Oktober", "November", "Desember"}
)

// DayKind says what a date is on the calendar: off=true for weekends and
// holidays, name the holiday ("" for a plain weekend).
type DayKind func(d time.Time) (off bool, name string)

// Entry is what the summary needs of a stored note.
type Entry struct {
	ID      int64
	Date    time.Time
	Range   Range
	Minutes int
	Note    string
}

// MonthTitle is "November 2026".
func MonthTitle(m time.Time) string { return fmt.Sprintf("%s %d", monthNames[m.Month()-1], m.Year()) }

// DayLabel is "Jum 27 Nov".
func DayLabel(d time.Time) string {
	return fmt.Sprintf("%s %d %s", dayShort[d.Weekday()], d.Day(), monthNames[d.Month()-1][:3])
}

// Totals are the counts of a month, split by day kind.
type Totals struct {
	Count, Minutes         int
	WorkCount, WorkMinutes int
	OffCount, OffMinutes   int
}

// Sum splits entries into working days and days off (weekends, holidays).
func Sum(es []Entry, kind DayKind) Totals {
	var t Totals
	for _, e := range es {
		t.Count++
		t.Minutes += e.Minutes
		if off, _ := kind(e.Date); off {
			t.OffCount++
			t.OffMinutes += e.Minutes
		} else {
			t.WorkCount++
			t.WorkMinutes += e.Minutes
		}
	}
	return t
}

// Line is one entry as a row: "Sab 28 Nov  09:00–13:30  4j 30m  📅 libur · note".
func Line(e Entry, kind DayKind) string {
	var parts []string
	if off, name := kind(e.Date); off {
		label := "📅 libur"
		if name != "" {
			label += " " + name
		}
		parts = append(parts, label)
	}
	if e.Note != "" {
		parts = append(parts, e.Note)
	}
	s := fmt.Sprintf("%s  %s  %s", DayLabel(e.Date), e.Range.Format(), FormatDuration(e.Minutes))
	if len(parts) > 0 {
		s += "  " + strings.Join(parts, " · ")
	}
	return s
}

// MonthText is the /lembur summary of a month (PRD 6.12).
func MonthText(month time.Time, es []Entry, kind DayKind) string {
	sorted := append([]Entry(nil), es...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].Date.Equal(sorted[j].Date) {
			return sorted[i].Date.Before(sorted[j].Date)
		}
		return sorted[i].Range.Start < sorted[j].Range.Start
	})
	var b strings.Builder
	fmt.Fprintf(&b, "🕗 Lembur %s\n", MonthTitle(month))
	if len(sorted) == 0 {
		b.WriteString("Belum ada lembur tercatat bulan ini.\nCatat: /lembur 19:00-22:30 catatan")
		return b.String()
	}
	t := Sum(sorted, kind)
	fmt.Fprintf(&b, "%d kali · total %s\n", t.Count, FormatDuration(t.Minutes))
	fmt.Fprintf(&b, "· hari kerja: %d kali, %s\n", t.WorkCount, FormatDuration(t.WorkMinutes))
	fmt.Fprintf(&b, "· hari libur: %d kali, %s\n\n", t.OffCount, FormatDuration(t.OffMinutes))
	for _, e := range sorted {
		b.WriteString(Line(e, kind))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}
