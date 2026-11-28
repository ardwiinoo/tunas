package quiet

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

func TestParseDuration(t *testing.T) {
	ok := map[string]time.Duration{
		"30m": 30 * time.Minute, "30 menit": 30 * time.Minute, "1j": time.Hour, "1 jam": time.Hour,
		"90m": 90 * time.Minute, "1,5 jam": 90 * time.Minute, "1.5j": 90 * time.Minute, " 2J ": 2 * time.Hour,
		"5m": 5 * time.Minute, "12j": 12 * time.Hour,
	}
	for in, want := range ok {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("%q = %v %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "30", "m30", "4m", "13j", "-1j", "satu jam", "1 hari", "1j30m"} {
		if _, err := ParseDuration(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func newSvc(t *testing.T) (*Service, *time.Time) {
	jkt, _ := time.LoadLocation("Asia/Jakarta")
	now := time.Date(2026, 11, 27, 14, 0, 0, 0, jkt)
	return &Service{DB: storetest.New(t), Loc: jkt, Now: func() time.Time { return now }}, &now
}

func TestDNDCommand(t *testing.T) {
	s, now := newSvc(t)
	ctx := context.Background()
	if got := s.DND(ctx, ""); !strings.Contains(got, "mati") {
		t.Fatalf("default = %q", got)
	}
	if got := s.DND(ctx, "1j"); !strings.Contains(got, "sampai 15:00") {
		t.Fatalf("1j = %q", got)
	}
	if u, _ := s.Until(ctx); !u.Equal(now.Add(time.Hour)) {
		t.Fatalf("until = %v", u)
	}
	*now = now.Add(61 * time.Minute)
	if u, _ := s.Until(ctx); !u.IsZero() {
		t.Fatal("an expired window still counts")
	}
	*now = now.Add(-61 * time.Minute)
	if got := s.DND(ctx, "besok"); !strings.Contains(got, "08:00") {
		t.Fatalf("besok = %q", got)
	}
	if u, _ := s.Until(ctx); u.In(s.Loc).Format("2006-01-02 15:04") != "2026-11-28 08:00" {
		t.Fatalf("besok until = %v", u)
	}
	if err := s.DB.SetSetting(ctx, "work.start", "09:30"); err != nil {
		t.Fatal(err)
	}
	s.DND(ctx, "besok")
	if u, _ := s.Until(ctx); u.In(s.Loc).Format("15:04") != "09:30" {
		t.Fatalf("besok follows work.start: %v", u)
	}
	if got := s.DND(ctx, "off"); !strings.Contains(got, "dimatikan") {
		t.Fatal(got)
	}
	if u, _ := s.Until(ctx); !u.IsZero() {
		t.Fatal("off did not clear")
	}
	for _, bad := range []string{"13j", "banyak", "2"} {
		if got := s.DND(ctx, bad); !strings.HasPrefix(got, "❌") {
			t.Errorf("%q = %q", bad, got)
		}
	}
	if u, _ := s.Until(ctx); !u.IsZero() {
		t.Fatal("a bad argument changed the setting")
	}
}

func TestCerewetCommand(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	if lv, _ := s.Level(ctx); lv != "sedang" {
		t.Fatalf("default level = %q", lv)
	}
	if got := s.Cerewet(ctx, "tinggi"); !strings.Contains(got, "tinggi") || !strings.HasPrefix(got, "✅") {
		t.Fatalf("set = %q", got)
	}
	if lv, _ := s.Level(ctx); lv != "tinggi" {
		t.Fatalf("level = %q", lv)
	}
	if got := s.Cerewet(ctx, "ramai"); !strings.HasPrefix(got, "Pakai") {
		t.Fatalf("bad level = %q", got)
	}
	if lv, _ := s.Level(ctx); lv != "tinggi" {
		t.Fatal("a bad level changed the setting")
	}
	if got := s.Cerewet(ctx, ""); !strings.Contains(got, "tinggi") || strings.HasPrefix(got, "✅") {
		t.Fatalf("status = %q", got)
	}
}
