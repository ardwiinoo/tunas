package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/agentstats"
)

func TestLocalStatusTextMarksOnlyProblems(t *testing.T) {
	s := agentstats.Stats{TS: 1, Version: "main-86a5e8c", PrivateMB: 58, CPUPct: 0.4, QueueAct: 1, QueueWL: 2, SyncAgeS: 8, Overlay: "hidden"}
	if out := LocalStatusText(s); out != "Laptop: RAM 58 MB · CPU 0,4% · antrean 3" {
		t.Fatalf("58 MB is above the ideal of 40 but within the limit of 80: no mark.\n%s", out)
	}
	s.PrivateMB = 80
	if out := LocalStatusText(s); strings.Contains(out, "!") {
		t.Fatalf("80 MB is the limit, not over it:\n%s", out)
	}
	s.PrivateMB, s.CPUPct = 90, 2
	if out := LocalStatusText(s); out != "Laptop: RAM 90 MB ! · CPU 2% ! · antrean 3" {
		t.Fatalf("over the limits:\n%s", out)
	}
	// the overlay visible allows far more memory
	s.Overlay, s.PrivateMB, s.CPUPct, s.Paused = "visible", 300, 0.2, true
	if out := LocalStatusText(s); out != "Laptop: RAM 300 MB · CPU 0,2% · antrean 3 · pelacakan dijeda" {
		t.Fatalf("overlay visible:\n%s", out)
	}
	// the bubble font cannot draw emoji or a check mark
	for _, r := range LocalStatusText(s) + LocalStatusText(agentstats.Stats{PrivateMB: 99, CPUPct: 9}) {
		if r > 0x2000 && r != '√' && r != '·' {
			t.Errorf("rune %q (%U) is not drawable in the bubble", r, r)
		}
	}
}

type fakeSummary struct {
	text string
	err  error
}

func (f fakeSummary) StatusSummary(context.Context) (string, error) { return f.text, f.err }

func TestStatusReportPutsTheLaptopRightAfterTheConclusion(t *testing.T) {
	ctx := context.Background()
	fp := &fakeProc{s: ProcSample{PrivateBytes: 30 << 20, WorkingSet: 20 << 20}}
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler), Version: "v", Proc: fp}
	a.init()
	server := "Tunas: semua normal √\nServer: RAM 8% · CPU 0,4%\nVPS: RAM 40% · disk 12%\nLLM: 0 / 30 hari ini\nBackup: DB 03:15 √"
	out := a.StatusReport(ctx, fakeSummary{text: server})
	want := "Tunas: semua normal √\nLaptop: RAM 30 MB · CPU 0% · antrean 0\nServer: RAM 8% · CPU 0,4%\nVPS: RAM 40% · disk 12%\nLLM: 0 / 30 hari ini\nBackup: DB 03:15 √"
	if out != want {
		t.Fatalf("report:\n%s\nwant:\n%s", out, want)
	}
	if n := len(strings.Split(out, "\n")); n != 6 {
		t.Fatalf("the bubble report has %d lines, want 6 (conclusion, laptop, server, VPS, LLM, backup)", n)
	}
	// a server answer of one line still gets the laptop under it
	if out := a.StatusReport(ctx, fakeSummary{text: "Tunas: semua normal √"}); out != "Tunas: semua normal √\nLaptop: RAM 30 MB · CPU 0% · antrean 0" {
		t.Fatalf("short answer:\n%s", out)
	}
	out = a.StatusReport(ctx, fakeSummary{err: errors.New("dial tcp 10.0.0.1: refused")})
	if out != "Server tidak terjangkau.\nLaptop: RAM 30 MB · CPU 0% · antrean 0" || strings.Contains(out, "10.0.0.1") {
		t.Fatalf("offline report (no error text may leak):\n%s", out)
	}
	if out := a.StatusReport(ctx, nil); out != "Laptop: RAM 30 MB · CPU 0% · antrean 0" {
		t.Fatalf("without a server: %q", out)
	}
}

func TestStatsFileForStatusFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	if _, err := ReadStatsFile(path, now); err == nil || !strings.Contains(err.Error(), "belum berjalan") {
		t.Fatalf("missing file: %v", err)
	}
	s := agentstats.Stats{TS: now.Unix() - 30, Version: "main-x", PrivateMB: 41, Overlay: "off", SyncAgeS: 3}
	if err := WriteStatsFile(path, s); err != nil {
		t.Fatal(err)
	}
	out, err := ReadStatsFile(path, now)
	if err != nil || !strings.Contains(string(out), `"priv_mb": 41`) {
		t.Fatalf("%s %v", out, err)
	}
	// nothing but the fixed numbers: no token, no config
	for _, banned := range []string{"token", "tnd_", "server_url", "http"} {
		if strings.Contains(strings.ToLower(string(out)), banned) {
			t.Errorf("--status output has %q", banned)
		}
	}
	if _, err := ReadStatsFile(path, now.Add(10*time.Minute)); err == nil || !strings.Contains(err.Error(), "tidak berjalan") {
		t.Fatalf("a stale file means the agent is not running: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"ts":1,"title":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStatsFile(path, now); err == nil {
		t.Fatal("a file with extra fields must be refused")
	}
}

func TestSampleWritesTheStatsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler), Version: "v", StatsFile: path,
		Proc: &fakeProc{s: ProcSample{PrivateBytes: 10 << 20}}}
	a.init()
	a.SampleStats(context.Background())
	if _, err := ReadStatsFile(path, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Fatal("the temporary file is renamed away")
	}
}
