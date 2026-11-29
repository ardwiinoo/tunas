// Package status builds the /status report (PRD Fase 8g, readable since Fase
// 13): laptop agent, Tunas server and VPS resource use, LLM use, search
// credits, backups. format.go holds the data and the small formatting helpers,
// problems.go decides what needs attention, view.go renders the pages (pure
// text, testable); service.go gathers the numbers.
package status

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ardwiinoo/tunas/internal/agentstats"
	"github.com/ardwiinoo/tunas/internal/llmstats"
	"github.com/ardwiinoo/tunas/internal/sysstats"
)

// Targets (PRD section 9) are the ideal; the alert thresholds below are the
// limits that count as a problem. The memory marks use the thresholds (twice
// the target for the agent), never the ideal.
const (
	TargetServerMB       = 60.0  // container RSS idle (ideal)
	TargetAgentMB        = 40.0  // agent without overlay (ideal)
	TargetOverlayExtraMB = 120.0 // extra while the overlay is visible
	TargetAgentCPU       = 1.0   // percent (ideal)
	WarnFactor           = 2.0   // the agent is a problem above this many times its target
	ServerMemPctMax      = 80.0  // of the container limit
	VPSRAMPctMax         = 85.0
	DiskPctMax           = 85
	LLMUsePctMax         = 80.0
	BackupHoursMax       = 36.0 // the newest database backup may not be older than this
	TokenWarnDays        = 14   // a device token that runs out within this many days is a problem
	// LineWidth is the longest line of the summary (it must not wrap on a phone).
	LineWidth = 36
)

// Views of the report.
const (
	ViewAll    = ""
	ViewAgent  = "agen"
	ViewServer = "server"
	ViewVPS    = "vps"
	ViewLLM    = "llm"
	View24h    = "24j"
)

// ValidView reports whether v is a known view.
func ValidView(v string) bool {
	switch v {
	case ViewAll, ViewAgent, ViewServer, ViewVPS, ViewLLM, View24h:
		return true
	}
	return false
}

// Laptop is one device as shown in the report.
type Laptop struct {
	Name         string
	Seen         *time.Time // last contact
	Online       bool
	Version      string
	Paused       bool
	Pending      int // events waiting on the server
	Stats        *agentstats.Stats
	StatsAt      time.Time  // when the server received Stats
	TokenExpires *time.Time // when the device token stops working (nil: never)
}

// Series is one metric's peak and average over the last 24 hours.
type Series struct {
	Label string
	Unit  string // "MB", "%"
	Max   float64
	Avg   float64
	N     int
}

// WorklogBackup is the state of the worklog backup to GitHub.
type WorklogBackup struct {
	Known bool       // the backup is set up and has a state
	Last  *time.Time // the last good sync
	Bad   string     // "2026-11 conflict" when a month is stuck
}

// Data is everything a report needs.
type Data struct {
	Now     time.Time
	Loc     *time.Location
	Version string
	Server  sysstats.Server
	Laptops []Laptop

	Host    *sysstats.Host
	HostErr error // ErrHostOff | ErrHostStale | ErrHostBad | ErrHostEmpty
	HostTS  int64 // when the stale snapshot was made (0 = unknown)

	LLMEnabled bool
	LLM        llmstats.Day
	Primary    string
	LLMUsed    int // requests counted against the daily cap
	LLMCap     int

	CreditsOn    bool // web search is configured
	CreditsMonth int
	CreditsDay   int
	CreditsLimit int

	WLBackup WorklogBackup
	Holidays string // "cache 2 hari" ... (detail page)

	Last24h []Series

	T Thresholds // zero = defaults
}

func (d Data) thr() Thresholds {
	if d.T == (Thresholds{}) {
		return DefaultThresholds()
	}
	return d.T
}

// Mark is ✅ when ok, else ⚠️.
func Mark(ok bool) string {
	if ok {
		return "✅"
	}
	return "⚠️"
}

// num formats with an Indonesian decimal comma; whole numbers have no fraction.
func num(f float64, digits int) string {
	s := fmt.Sprintf("%.*f", digits, f)
	if digits > 0 && strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return strings.Replace(s, ".", ",", 1)
}

// Rel writes a time span for people: "5 dtk", "12 mnt", "1 jam 12 mnt",
// "3 jam", "4 hari".
func Rel(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d dtk", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d mnt", int(d.Minutes()))
	case d < 48*time.Hour:
		h, m := int(d.Hours()), int(d.Minutes())%60
		if m == 0 {
			return fmt.Sprintf("%d jam", h)
		}
		return fmt.Sprintf("%d jam %d mnt", h, m)
	}
	return fmt.Sprintf("%d hari", int(d.Hours()/24))
}

// Ago is Rel followed by "lalu".
func Ago(d time.Duration) string { return Rel(d) + " lalu" }

// Bar is a 5-segment bar for a percentage: ceil(pct / 20) segments are full
// (0% is empty, 1% to 20% is one segment, 100% is all five).
func Bar(pct float64) string {
	n := int(math.Ceil(pct / 20))
	n = min(max(n, 0), 5)
	return strings.Repeat("▰", n) + strings.Repeat("▱", 5-n)
}

// Size writes bytes as "512 KB", "24 MB" or "1,9 GB".
func Size(b int64) string {
	switch {
	case b >= 1<<30:
		return num(float64(b)/(1<<30), 1) + " GB"
	case b >= 1<<20:
		return num(float64(b)/(1<<20), 0) + " MB"
	case b >= 1<<10:
		return num(float64(b)/(1<<10), 0) + " KB"
	}
	return fmt.Sprintf("%d B", b)
}

func gb(mb int64) string { return num(float64(mb)/1024, 1) }

// fit cuts a line to the summary width with an ellipsis.
func fit(s string) string {
	if utf8.RuneCountInString(s) <= LineWidth {
		return s
	}
	r := []rune(s)
	return string(r[:LineWidth-1]) + "…"
}

var shortMonths = [...]string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// clock renders t as "03:15", "kemarin 03:15" or "27 Nov 03:15".
func clock(t, now time.Time, loc *time.Location) string {
	t, now = t.In(loc), now.In(loc)
	switch dayDiff(t, now) {
	case 0:
		return t.Format("15:04")
	case 1:
		return "kemarin " + t.Format("15:04")
	}
	return fmt.Sprintf("%d %s %s", t.Day(), shortMonths[t.Month()-1], t.Format("15:04"))
}

// dayText renders the date of t as "hari ini", "kemarin" or "27 Nov".
func dayText(t, now time.Time, loc *time.Location) string {
	t, now = t.In(loc), now.In(loc)
	switch dayDiff(t, now) {
	case 0:
		return "hari ini"
	case 1:
		return "kemarin"
	}
	return fmt.Sprintf("%d %s", t.Day(), shortMonths[t.Month()-1])
}

// dayDiff is the number of calendar days from t to now (0 = the same day).
func dayDiff(t, now time.Time) int {
	a := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a).Hours() / 24)
}

// AgentMemTarget is the ideal memory of an agent in a given overlay state.
func AgentMemTarget(overlay string) float64 {
	if overlay == "visible" {
		return TargetAgentMB + TargetOverlayExtraMB
	}
	return TargetAgentMB
}

// AgentMemWarn is the memory above which an agent counts as a problem.
func AgentMemWarn(overlay string) float64 { return WarnFactor * AgentMemTarget(overlay) }

// LLMUsePct is today's use of the daily cap (0 without a cap).
func (d Data) LLMUsePct() float64 {
	if d.LLMCap <= 0 {
		return 0
	}
	return 100 * float64(d.LLMUsed) / float64(d.LLMCap)
}

// HostProblems lists what is wrong on the VPS (empty = fine). Used by the
// report and by the alerts.
func HostProblems(h sysstats.Host, t Thresholds) []string {
	var p []string
	if h.MemPct() > t.VPSRAM {
		p = append(p, fmt.Sprintf("RAM %s%%", num(h.MemPct(), 0)))
	}
	for _, dk := range h.Disks {
		if float64(dk.UsedPct) > t.Disk {
			p = append(p, fmt.Sprintf("disk %s %d%%", dk.Mount, dk.UsedPct))
		}
	}
	for _, c := range h.Containers {
		if c.Health == "unhealthy" || (c.Status != "" && c.Status != "running") {
			p = append(p, fmt.Sprintf("kontainer %s %s", c.Name, firstNonEmpty(c.Health, c.Status)))
		}
	}
	return p
}

func firstNonEmpty(a, b string) string {
	if a == "unhealthy" || b == "" {
		return a
	}
	return b
}

// fitBullet cuts a problem line so that it still fits after its "• ".
func fitBullet(s string) string {
	if utf8.RuneCountInString(s) <= LineWidth-2 {
		return s
	}
	r := []rune(s)
	return string(r[:LineWidth-3]) + "…"
}
