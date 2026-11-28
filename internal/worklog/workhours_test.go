package worklog

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestJamKerjaValidationAndDisplay(t *testing.T) {
	s, _, _ := newService(t)
	r := cmd(t, s, "jamkerja", "")
	if !strings.Contains(r.Text, "Jam kerja: 08:00–17:00") || !strings.Contains(r.Text, "Penutup worklog: 17:30") {
		t.Fatalf("default = %q", r.Text)
	}
	for in, want := range map[string]string{
		"17:00-08:00":   "lebih awal",
		"08:00-08:30":   "minimal 1 jam",
		"25:00-17:00":   "jam harus 0-23",
		"08:00":         "tidak dikenali",
		"08:00-17:00 x": "pakai: /jamkerja",
		"22:00-01:00":   "lebih awal",
	} {
		if got := cmd(t, s, "jamkerja", in); !strings.HasPrefix(got.Text, "❌") || !strings.Contains(got.Text, want) {
			t.Errorf("%q = %q, want %q", in, got.Text, want)
		}
	}
	if got := cmd(t, s, "jamkerja", "08.30–18.00"); !strings.Contains(got.Text, "Jam kerja: 08:30–18:00") {
		t.Fatalf("set = %q", got.Text)
	}
	w, err := s.WorkHours(context.Background())
	if err != nil || w.Start != "08:30" || w.End != "18:00" || w.EndMinutes() != 18*60 {
		t.Fatalf("stored = %+v %v", w, err)
	}
}

func TestClosingReminderFollowsWorkEnd(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	r := &Reminder{Svc: s}
	st, err := r.LoadSettings(ctx)
	if err != nil || st.Closing != "17:30" {
		t.Fatalf("default closing = %q %v", st.Closing, err)
	}
	cmd(t, s, "jamkerja", "08:00-18:00")
	if st, _ = r.LoadSettings(ctx); st.Closing != "18:30" {
		t.Fatalf("closing after /jamkerja = %q, want work.end + 30 min", st.Closing)
	}
	// a more specific setting wins
	r.Command(ctx, "penutup 19:15")
	if st, _ = r.LoadSettings(ctx); st.Closing != "19:15" {
		t.Fatalf("closing with /worklog penutup = %q", st.Closing)
	}
	if got := cmd(t, s, "jamkerja", ""); !strings.Contains(got.Text, "19:15 (diatur lewat /worklog penutup)") {
		t.Fatalf("display = %q", got.Text)
	}
	// a late end of day does not roll past midnight
	if got := closingFromEnd("23:50"); got != "23:59" {
		t.Fatalf("closingFromEnd(23:50) = %q", got)
	}
}

func TestRekapGetsTheOvertimeLine(t *testing.T) {
	s, _, now := newService(t)
	s.ExtraRekap = func(_ context.Context, m time.Time) string {
		if m.Month() == time.November {
			return "Lembur: 2 kali, 3j 00m"
		}
		return ""
	}
	if got := cmd(t, s, "rekap", ""); !strings.Contains(got.Text, "Lembur: 2 kali, 3j 00m") {
		t.Fatalf("rekap = %q", got.Text)
	}
	*now = time.Date(2026, 12, 3, 9, 0, 0, 0, jkt)
	if got := cmd(t, s, "rekap", ""); strings.Contains(got.Text, "Lembur:") {
		t.Fatalf("a month without overtime got a line: %q", got.Text)
	}
}
