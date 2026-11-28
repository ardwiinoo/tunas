package overtime

import (
	"strings"
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseRangeForms(t *testing.T) {
	ok := []struct {
		in         string
		start, end int
		rest       string
	}{
		{"19:00-22:30", 19 * 60, 22*60 + 30, ""},
		{"19.00-22.30", 19 * 60, 22*60 + 30, ""},
		{"1900-2230", 19 * 60, 22*60 + 30, ""},
		{"19:00 22:30", 19 * 60, 22*60 + 30, ""},
		{"19:00 sampai 22:30", 19 * 60, 22*60 + 30, ""},
		{"19:00 SAMPAI 22:30 deploy", 19 * 60, 22*60 + 30, "deploy"},
		{"19-22", 19 * 60, 22 * 60, ""},
		{"19:00–22:30", 19 * 60, 22*60 + 30, ""}, // en dash
		{"19:00—22:30", 19 * 60, 22*60 + 30, ""}, // em dash
		{"  19:00  -  22:30   deploy rilis  ", 19 * 60, 22*60 + 30, "deploy rilis"},
		{"900-1730", 9 * 60, 17*60 + 30, ""},
		{"19:00 s/d 22:30 x", 19 * 60, 22*60 + 30, "x"},
		{"22:00-01:00", 22 * 60, 60, ""},
		{"0:00-1:30", 0, 90, ""},
	}
	for _, c := range ok {
		r, rest, err := ParseRange(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if r.Start != c.start || r.End != c.end || rest != c.rest {
			t.Errorf("%q = %+v %q, want %d-%d %q", c.in, r, rest, c.start, c.end, c.rest)
		}
	}
	bad := map[string]string{
		"25:00-22:00":  "jam harus 0-23",
		"19:00-25:00":  "jam harus 0-23",
		"19:60-22:00":  "menit harus 0-59",
		"19:00-22:75":  "menit harus 0-59",
		"":             "tidak dikenali",
		"deploy":       "tidak dikenali",
		"19:00":        "tidak dikenali",
		"19:00-":       "tidak dikenali",
		"19:6-22:00":   "tidak dikenali",
		"19:00-22:30x": "tidak dikenali",
	}
	for in, want := range bad {
		_, _, err := ParseRange(in)
		if err == nil {
			t.Errorf("%q accepted", in)
		} else if !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

func TestMeasure(t *testing.T) {
	if s, err := Measure(Range{19 * 60, 22*60 + 30}); err != nil || s.Minutes != 210 || s.NextDay {
		t.Fatalf("%+v %v", s, err)
	}
	if s, err := Measure(Range{22 * 60, 60}); err != nil || s.Minutes != 180 || !s.NextDay {
		t.Fatalf("midnight: %+v %v", s, err)
	}
	if _, err := Measure(Range{540, 540}); err == nil || !strings.Contains(err.Error(), "sama") {
		t.Fatalf("equal: %v", err)
	}
	if s, err := Measure(Range{8 * 60, 24*60 - 1}); err != nil || s.Minutes != 15*60+59 {
		t.Fatalf("15h59: %+v %v", s, err)
	}
	if s, err := Measure(Range{8 * 60, 0}); err != nil || s.Minutes != 16*60 {
		t.Fatalf("exactly 16h is allowed: %+v %v", s, err)
	}
	if _, err := Measure(Range{8*60 - 1, 0}); err == nil || !strings.Contains(err.Error(), "melebihi") {
		t.Fatalf("16h01: %v", err)
	}
	if s, _ := Measure(Range{600, 603}); !s.Short() {
		t.Fatal("3 minutes is short")
	}
	if s, _ := Measure(Range{600, 605}); s.Short() {
		t.Fatal("5 minutes is not short")
	}
}

func TestFormat(t *testing.T) {
	for m, want := range map[int]string{210: "3j 30m", 300: "5j 00m", 45: "45m", 60: "1j 00m", 570: "9j 30m"} {
		if got := FormatDuration(m); got != want {
			t.Errorf("%d = %q, want %q", m, got, want)
		}
	}
	if got := (Range{22 * 60, 60}).Format(); got != "22:00–01:00 (+1)" {
		t.Fatal(got)
	}
}

func TestParseRequest(t *testing.T) {
	today := day("2026-11-27")
	r, err := ParseRequest("19:00-22:30 deploy rilis", today)
	if err != nil || !r.Date.Equal(today) || r.DateGiven || r.Note != "deploy rilis" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = ParseRequest("kemarin 19:00-22:30 x", today)
	if err != nil || !r.Date.Equal(day("2026-11-26")) || !r.DateGiven {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = ParseRequest("2026-11-20 18:00-21:00", today)
	if err != nil || !r.Date.Equal(day("2026-11-20")) || r.Note != "" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = ParseRequest("hari ini 19-22 x", today)
	if err != nil || !r.Date.Equal(today) {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := ParseRequest("2026-11-28 19:00-22:00", today); err == nil || !strings.Contains(err.Error(), "belum terjadi") {
		t.Fatalf("future date: %v", err)
	}
	if _, err := ParseRequest("deploy rilis", today); err == nil {
		t.Fatal("no range accepted")
	}
	r, err = ParseRequest("19:00-22:30 baris satu\nbaris dua", today)
	if err != nil || r.Note != "baris satu baris dua" {
		t.Fatalf("%+v %v", r, err)
	}
	long := strings.Repeat("a", MaxNoteLen+1)
	if _, err := ParseRequest("19:00-22:30 "+long, today); err == nil {
		t.Fatal("long note accepted")
	}
	if _, err := ParseRequest("19:00-22:30 "+long[:MaxNoteLen], today); err != nil {
		t.Fatalf("1000 chars is allowed: %v", err)
	}
}

func TestParseLeadingClock(t *testing.T) {
	cases := []struct {
		in   string
		min  int
		rest string
		ok   bool
	}{
		{"19:00 deploy", 19 * 60, "deploy", true},
		{"1900", 19 * 60, "", true},
		{"deploy rilis", 0, "deploy rilis", false},
		{"3 server baru", 0, "3 server baru", false}, // a plain number belongs to the note
		{"", 0, "", false},
	}
	for _, c := range cases {
		m, rest, ok, err := ParseLeadingClock(c.in)
		if err != nil || ok != c.ok || m != c.min || rest != c.rest {
			t.Errorf("%q = %d %q %v %v", c.in, m, rest, ok, err)
		}
	}
	if _, _, _, err := ParseLeadingClock("25:00 x"); err == nil {
		t.Fatal("invalid clock accepted")
	}
}

func TestOverlap(t *testing.T) {
	d := day("2026-11-27")
	a := At(d, Range{19 * 60, 22 * 60})
	if !a.Overlaps(At(d, Range{21 * 60, 23 * 60})) {
		t.Fatal("overlap missed")
	}
	if a.Overlaps(At(d, Range{22 * 60, 23 * 60})) {
		t.Fatal("touching ends overlap")
	}
	// yesterday's overtime running past midnight collides with early hours today
	night := At(day("2026-11-26"), Range{22 * 60, 2 * 60})
	if !night.Overlaps(At(d, Range{60, 3 * 60})) {
		t.Fatal("midnight overlap missed")
	}
	if night.Overlaps(At(d, Range{2 * 60, 3 * 60})) {
		t.Fatal("ends exactly at 02:00")
	}
}

func kindFor(off map[string]string) DayKind {
	return func(d time.Time) (bool, string) {
		if n, ok := off[d.Format(time.DateOnly)]; ok {
			return true, n
		}
		wd := d.Weekday()
		return wd == time.Saturday || wd == time.Sunday, ""
	}
}

func TestMonthText(t *testing.T) {
	kind := kindFor(map[string]string{"2026-11-25": "Hari Raya"})
	es := []Entry{
		{Date: day("2026-11-28"), Range: Range{9 * 60, 13*60 + 30}, Minutes: 270, Note: "perbaikan produksi"},
		{Date: day("2026-11-27"), Range: Range{19 * 60, 22*60 + 30}, Minutes: 210, Note: "deploy rilis"},
		{Date: day("2026-11-24"), Range: Range{18 * 60, 19*60 + 30}, Minutes: 90},
	}
	got := MonthText(day("2026-11-01"), es, kind)
	for _, want := range []string{
		"🕗 Lembur November 2026",
		"3 kali · total 9j 30m",
		"· hari kerja: 2 kali, 5j 00m",
		"· hari libur: 1 kali, 4j 30m",
		"Jum 27 Nov  19:00–22:30  3j 30m  deploy rilis",
		"Sab 28 Nov  09:00–13:30  4j 30m  📅 libur · perbaikan produksi",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if i, j := strings.Index(got, "Sel 24 Nov"), strings.Index(got, "Jum 27 Nov"); i < 0 || i > j {
		t.Errorf("rows are not in date order:\n%s", got)
	}
	// a national holiday on a weekday counts as a day off and shows its name
	hol := MonthText(day("2026-11-01"), []Entry{{Date: day("2026-11-25"), Range: Range{9 * 60, 10 * 60}, Minutes: 60}}, kind)
	if !strings.Contains(hol, "📅 libur Hari Raya") || !strings.Contains(hol, "hari libur: 1 kali, 1j 00m") {
		t.Errorf("holiday:\n%s", hol)
	}
	empty := MonthText(day("2026-10-01"), nil, kind)
	if !strings.Contains(empty, "Belum ada lembur") || !strings.Contains(empty, "Oktober 2026") {
		t.Errorf("empty month:\n%s", empty)
	}
}

func FuzzParseRequest(f *testing.F) {
	for _, s := range []string{"19:00-22:30 x", "kemarin 1900 2230", "", "\x00", "99:99-99:99", "–", "19-"} {
		f.Add(s)
	}
	today := day("2026-11-27")
	f.Fuzz(func(t *testing.T, s string) {
		r, err := ParseRequest(s, today)
		if err != nil {
			return
		}
		if r.Date.After(today) || r.Range.Start < 0 || r.Range.Start >= DayMinutes || r.Range.End < 0 || r.Range.End >= DayMinutes {
			t.Fatalf("accepted %q as %+v", s, r)
		}
	})
}

func TestIsView(t *testing.T) {
	for in, want := range map[string]bool{
		"": true, "  ": true, "2026-10": true, "bulan lalu": true, "Bulan Ini": true,
		"19:00-22:30": false, "mulai": false, "selesai 22:00": false, "batal": false,
		"2026-13": false, "ingatkan on": false, "laporan off": false, "kemarin 19-22": false,
	} {
		if got := IsView(in); got != want {
			t.Errorf("IsView(%q) = %v, want %v", in, got, want)
		}
	}
}
