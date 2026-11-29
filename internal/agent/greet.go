package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ardwiinoo/tunas/internal/overtime"
)

// The morning and end-of-day greetings (PRD Fase 12b). The numbers come from
// the server (GET /v1/agent/day, counts only); the wording is a fixed template
// with an opening line picked from modes/sapa.yaml.

// DayInfo is the reply of GET /v1/agent/day.
type DayInfo struct {
	Date            string `json:"date"`
	Workday         bool   `json:"workday"`
	Tasks           int    `json:"tasks"`
	Reminders       int    `json:"reminders"`
	ActiveMinutes   int    `json:"active_minutes"`
	Worklog         int    `json:"worklog"`
	TomorrowHoliday string `json:"tomorrow_holiday"`
	ClosingPending  bool   `json:"closing_pending"`
}

// Day asks the server for today's numbers.
func (c *Client) Day(ctx context.Context) (DayInfo, error) {
	var out DayInfo
	err := c.do(ctx, http.MethodGet, "/v1/agent/day", nil, &out)
	return out, err
}

// DayAPI is the part of the client the greetings need.
type DayAPI interface {
	Day(ctx context.Context) (DayInfo, error)
}

// Greeting rules.
const (
	MorningShowFor   = 8 * time.Second
	morningWait      = 5 * time.Minute  // wait this long for the server's numbers, then greet without them
	eveningWindow    = 10 * time.Minute // "still active at work end": greet within this time after it
	dayInfoMaxAge    = 5 * time.Minute
	kindFarewell     = "sapaan_pulang"
	kvGreet          = "greet.day"
	linesMorning     = "pagi"
	linesNoon        = "siang"
	linesAfternoon   = "sore"
	linesFarewell    = "pulang"
	defaultMorning   = "Pagi!"
	defaultNoon      = "Halo!"
	defaultAfternoon = "Sore!"
	defaultFarewell  = "Udah jam pulang."
)

// LinePicker picks a line at random without repeating one of the last three.
type LinePicker struct {
	mu     sync.Mutex
	recent []string
	Rand   func(n int) int // nil = math/rand
}

// Pick returns a line (fallback when there are none).
func (p *LinePicker) Pick(lines []string, fallback string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var pool []string
	for _, l := range lines {
		seen := false
		for _, r := range p.recent {
			seen = seen || r == l
		}
		if !seen {
			pool = append(pool, l)
		}
	}
	if len(pool) == 0 { // fewer lines than the memory: any of them
		pool = lines
	}
	if len(pool) == 0 {
		return fallback
	}
	rnd := p.Rand
	if rnd == nil {
		rnd = rand.IntN
	}
	l := pool[rnd(len(pool))]
	p.recent = append(p.recent, l)
	if len(p.recent) > 3 {
		p.recent = p.recent[len(p.recent)-3:]
	}
	return l
}

// MorningText is the opening line plus today's counts ("Pagi! Hari ini: 2 tugas, 1 pengingat");
// when tomorrow is a national holiday a second line says so. The font has no
// emoji, so the party popper of the PRD is a "!".
func MorningText(opener string, d DayInfo) string {
	var parts []string
	if d.Tasks > 0 {
		parts = append(parts, fmt.Sprintf("%d tugas", d.Tasks))
	}
	if d.Reminders > 0 {
		parts = append(parts, fmt.Sprintf("%d pengingat", d.Reminders))
	}
	text := opener
	switch {
	case len(parts) > 0:
		text += " Hari ini: " + strings.Join(parts, ", ")
	case d.Date != "":
		text += " Hari ini belum ada tugas atau pengingat."
	}
	if d.TomorrowHoliday != "" {
		text += "\nBesok libur " + d.TomorrowHoliday + "!"
	}
	return strings.TrimSpace(text)
}

// EveningText is the end-of-day line ("Hari ini aktif 7j 20m, worklog 1 poin").
func EveningText(opener string, d DayInfo) string {
	wl := "belum ada worklog"
	if d.Worklog > 0 {
		wl = fmt.Sprintf("worklog %d poin", d.Worklog)
	}
	return strings.TrimSpace(fmt.Sprintf("%s Hari ini aktif %s, %s", opener, overtime.FormatDuration(d.ActiveMinutes), wl))
}

type greetState struct {
	mu          sync.Mutex
	loaded      bool
	MorningDay  string `json:"morning_day"`
	EveningDay  string `json:"evening_day"`
	lines       map[string][]string
	picker      LinePicker
	firstSeen   time.Time
	info        *DayInfo
	infoAt      time.Time
	fetching    bool
	farewell    string // the greeting waiting to join the worklog bubble
	farewellDay string
}

// SetGreetingLines gives the opening lines (modes/sapa.yaml, with overrides).
func (a *Agent) SetGreetingLines(lines map[string][]string) {
	a.greet.mu.Lock()
	a.greet.lines = lines
	a.greet.mu.Unlock()
}

func (a *Agent) loadGreet(ctx context.Context) {
	if a.greet.loaded || a.Buf == nil {
		return
	}
	a.greet.loaded = true
	if v, err := a.Buf.GetKV(ctx, kvGreet); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &a.greet)
	}
}

func (a *Agent) saveGreet(ctx context.Context) {
	if a.Buf == nil {
		return
	}
	b, _ := json.Marshal(struct {
		MorningDay string `json:"morning_day"`
		EveningDay string `json:"evening_day"`
	}{a.greet.MorningDay, a.greet.EveningDay})
	if err := a.Buf.SetKV(ctx, kvGreet, string(b)); err != nil {
		a.Log.Debug("greeting state not saved", "err", err)
	}
}

// fetchDay refreshes the numbers in the background (one request at a time).
func (a *Agent) fetchDay() {
	api, ok := a.API.(DayAPI)
	if !ok || a.greet.fetching {
		return
	}
	a.greet.fetching = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		d, err := api.Day(ctx)
		a.greet.mu.Lock()
		a.greet.fetching = false
		if err == nil {
			a.greet.info, a.greet.infoAt = &d, a.Now()
		} else {
			a.Log.Debug("day numbers not available", "err", err)
		}
		a.greet.mu.Unlock()
	}()
}

func (g *greetState) fresh(now time.Time) *DayInfo {
	if g.info != nil && now.Sub(g.infoAt) < dayInfoMaxAge && now.Sub(g.infoAt) >= 0 {
		return g.info
	}
	return nil
}

func (a *Agent) opener(group, fallback string) string {
	return a.greet.picker.Pick(a.greet.lines[group], fallback)
}

// stepGreetings feeds one sample. It greets once in the morning (the first
// activity of a working day) and once at the end of the working day.
func (a *Agent) stepGreetings(ctx context.Context, now time.Time, idle bool) {
	a.ovt.mu.Lock()
	st, known := a.ovt.st, a.ovt.known
	a.ovt.mu.Unlock()
	end, err := overtime.ParseHM(st.WorkEnd)
	if !known || !st.Workday || err != nil || idle {
		return
	}
	endAt := time.Date(now.Year(), now.Month(), now.Day(), end/60, end%60, 0, 0, now.Location())
	day := now.Format(time.DateOnly)
	g := &a.greet
	g.mu.Lock()
	a.loadGreet(ctx)
	var say string
	var ask *ChoiceAsk
	switch {
	case now.Before(endAt) && g.MorningDay != day:
		if g.firstSeen.IsZero() || g.firstSeen.Format(time.DateOnly) != day {
			g.firstSeen = now
		}
		if g.fresh(now) == nil {
			a.fetchDay()
		}
		info := g.fresh(now)
		if info == nil && now.Sub(g.firstSeen) < morningWait {
			break
		}
		group, fb := linesMorning, defaultMorning
		switch h := now.Hour(); {
		case h >= 15:
			group, fb = linesAfternoon, defaultAfternoon
		case h >= 11:
			group, fb = linesNoon, defaultNoon
		}
		d := DayInfo{}
		if info != nil {
			d = *info
		}
		if !a.AmbientTake(ctx, "sapaan", now) {
			break
		}
		g.MorningDay = day
		a.saveGreet(ctx)
		say = MorningText(a.opener(group, fb), d)
	case !now.Before(endAt) && now.Before(endAt.Add(eveningWindow)) && g.EveningDay != day:
		info := g.fresh(now)
		if info == nil || info.Date != day {
			a.fetchDay()
			break
		}
		text := EveningText(a.opener(linesFarewell, defaultFarewell), *info)
		g.EveningDay = day
		a.saveGreet(ctx)
		if info.ClosingPending {
			g.farewell, g.farewellDay = text, day // joins the worklog bubble when it comes
			break
		}
		if a.AmbientTake(ctx, "sapaan", now) {
			ask = &ChoiceAsk{Kind: kindFarewell, Text: text, Choices: []Choice{
				{Key: 'w', Label: "Tulis worklog", ID: "write", Default: true},
				{Key: 'n', Label: "Nanti", ID: "later"},
			}}
		}
	}
	g.mu.Unlock()
	if say != "" && a.OnSay != nil {
		a.Log.Info("morning greeting")
		a.OnSay(PlainText(say), MorningShowFor)
		a.morningJoke(now)
	}
	if ask != nil && a.OnAsk != nil {
		a.Log.Info("end of day greeting")
		a.OnAsk(*ask)
	}
}

// greetingFor is the greeting that joins a worklog reminder bubble: the one
// prepared at the end of the day, or - when the reminder comes before the
// greeting was made - one from the numbers at hand. "" = nothing to add. It
// marks the day's end-of-day greeting as done, so there is only one bubble.
func (a *Agent) greetingFor(now time.Time) string {
	a.ovt.mu.Lock()
	st, known := a.ovt.st, a.ovt.known
	a.ovt.mu.Unlock()
	end, err := overtime.ParseHM(st.WorkEnd)
	if !known || err != nil {
		return ""
	}
	day := now.Format(time.DateOnly)
	endAt := time.Date(now.Year(), now.Month(), now.Day(), end/60, end%60, 0, 0, now.Location())
	g := &a.greet
	g.mu.Lock()
	defer g.mu.Unlock()
	a.loadGreet(context.Background())
	if now.Before(endAt) {
		return ""
	}
	if g.farewell != "" && g.farewellDay == day {
		t := g.farewell
		g.farewell = ""
		return PlainText(t)
	}
	if g.EveningDay == day {
		return ""
	}
	g.EveningDay = day
	a.saveGreet(context.Background())
	if info := g.info; info != nil && info.Date == day {
		return PlainText(EveningText(a.opener(linesFarewell, defaultFarewell), *info))
	}
	return ""
}
