package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/agentstats"
)

// Memory and CPU targets of PRD section 9 (the server's /status uses the
// same numbers; the agent cannot import that package, which needs Postgres).
const (
	targetMemMB        = 40.0
	targetMemOverlayMB = 160.0
	targetCPUPct       = 1.0
)

func num1(f float64, digits int) string {
	s := fmt.Sprintf("%.*f", digits, f)
	if digits > 0 {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return strings.Replace(s, ".", ",", 1)
}

func ok(b bool) string {
	if b {
		return "√" // the bubble font has no emoji or check mark
	}
	return "!"
}

var overlayWords = map[string]string{"off": "mati", "hidden": "tersembunyi", "visible": "terlihat", "": "?"}

// LocalStatusText is the agent's own line of /status in the bubble and the
// tray's status card: plain text, no emoji. Memory is judged against the
// warning limit (twice the target), not the ideal, and only a problem gets a
// mark (PRD Fase 13).
func LocalStatusText(s agentstats.Stats) string {
	target := targetMemMB
	if s.Overlay == "visible" {
		target = targetMemOverlayMB
	}
	ram := fmt.Sprintf("RAM %s MB", num1(s.PrivateMB, 0))
	if s.PrivateMB > 2*target {
		ram += " !"
	}
	cpu := fmt.Sprintf("CPU %s%%", num1(s.CPUPct, 1))
	if s.CPUPct >= 2*targetCPUPct {
		cpu += " !"
	}
	line := fmt.Sprintf("Laptop: %s · %s · antrean %d", ram, cpu, s.QueueAct+s.QueueWL)
	if s.Paused {
		line += " · pelacakan dijeda"
	}
	return line
}

// StatusSummary fetches the server, VPS and LLM part of /status.
func (c *Client) StatusSummary(ctx context.Context) (string, error) {
	var out struct {
		Text string `json:"text"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/agent/status/summary", nil, &out); err != nil {
		return "", err
	}
	return out.Text, nil
}

// StatusReport is the card of the tray's "Status…" and "/status" in the
// bubble: the server's short report (conclusion first) with the laptop's own
// live line right after the conclusion; or, when the server cannot be reached,
// that said plainly and only the laptop line.
func (a *Agent) StatusReport(ctx context.Context, api interface {
	StatusSummary(context.Context) (string, error)
}) string {
	a.SampleStats(ctx)
	local := "Statistik laptop belum tersedia."
	if s, ok := a.Stats(); ok {
		local = LocalStatusText(s)
	}
	if note := a.QueueNotes(ctx); note != "" {
		local += "\n" + note
	}
	if api == nil {
		return local
	}
	text, err := api.StatusSummary(ctx)
	if err != nil || text == "" {
		return "Server tidak terjangkau.\n" + local
	}
	head, rest, _ := strings.Cut(text, "\n")
	if rest == "" {
		return head + "\n" + local
	}
	return head + "\n" + local + "\n" + rest
}

// StatsFileMaxAge is how old the local statistics file may be before the
// agent counts as not running.
const StatsFileMaxAge = 3 * time.Minute

// WriteStatsFile stores the latest sample next to the other local data (an
// atomic write), so `tunas-agent.exe --status` can show the numbers of the
// running agent without any network call or token.
func WriteStatsFile(path string, s agentstats.Stats) error {
	raw, err := s.Marshal()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadStatsFile is what `--status` prints: the running agent's last sample
// as JSON, or an error when the file is missing or too old.
func ReadStatsFile(path string, now time.Time) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("agen belum berjalan (belum ada %s)", filepath.Base(path))
	}
	s, err := agentstats.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("berkas statistik rusak: %w", err)
	}
	if age := now.Sub(time.Unix(s.TS, 0)); age > StatsFileMaxAge {
		return nil, fmt.Errorf("agen tampaknya tidak berjalan (data terakhir %d menit lalu)", int(age.Minutes()))
	}
	return json.MarshalIndent(s, "", "  ")
}
