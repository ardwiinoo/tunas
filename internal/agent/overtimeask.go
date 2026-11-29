package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/ardwiinoo/tunas/internal/overtime"
)

// The overtime question and the closing question (PRD 6.13). Everything
// here is local: the laptop decides from its own activity and the work hours
// and settings the server sent in GET /v1/agent/state. Nothing about when the
// owner was active leaves the laptop except the command the owner approved.

// OvertimeState is the "overtime" part of the server state.
type OvertimeState struct {
	WorkStart string `json:"work_start"`
	WorkEnd   string `json:"work_end"`
	Workday   bool   `json:"workday"`
	Remind    bool   `json:"remind"`
	RemindOff bool   `json:"remind_off"` // also ask on days off
	Grace     int    `json:"grace_minutes"`
	Open      *struct {
		Date  string `json:"date"`
		Start string `json:"start"`
	} `json:"open,omitempty"`
	Covered bool `json:"covered"` // a note already covers this moment
}

// Rules of the question (PRD 6.13); the grace comes from the server.
const (
	askWindow       = 15 * time.Minute // look back this far ...
	askMinActive    = 10               // ... and want this many active minutes
	askSnooze       = 30 * time.Minute
	askMaxSnoozes   = 2
	askOffAfterNos  = 3
	closeGap        = 15 * time.Minute // idle, locked or asleep this long
	kindAskOvertime = "lembur"
	kindAskOff      = "lembur_off"
	kindAskClose    = "lembur_tutup"
	kvAsk           = "lembur.ask"
)

// askState is what is remembered between samples (and restarts, via the buffer).
type askState struct {
	Day       string    `json:"day"`        // the local day of the fields below
	Shown     bool      `json:"shown"`      // the question was shown today
	Snoozes   int       `json:"snoozes"`    // "tanya lagi 30 menit" used today
	NextAt    time.Time `json:"next_at"`    // when a snoozed question comes back
	NoStreak  int       `json:"no_streak"`  // "bukan lembur" answers in a row
	Offered   bool      `json:"offered"`    // the offer to switch the question off was made
	CloseGap  string    `json:"close_gap"`  // the last-activity moment a closing question was asked for
	CloseHHMM string    `json:"close_hhmm"` // ... and the time it proposed
}

type overtimeAsker struct {
	mu         sync.Mutex
	st         OvertimeState
	known      bool
	ask        askState
	loaded     bool
	active     map[int64]bool // unix minute → there was activity in it
	lastActive time.Time
	// openUntil: the owner just started an overtime here; the server's state
	// may not show it yet (the command can still be queued).
	openUntil time.Time
}

// setOvertimeState applies the server's state (every refresh).
func (a *Agent) setOvertimeState(s *OvertimeState) {
	if s == nil {
		return
	}
	a.ovt.mu.Lock()
	a.ovt.st, a.ovt.known = *s, true
	if s.Open != nil {
		a.ovt.openUntil = time.Time{}
	}
	a.ovt.mu.Unlock()
}

func (o *overtimeAsker) record(now time.Time, idle bool) {
	if o.active == nil {
		o.active = map[int64]bool{}
	}
	m := now.Unix() / 60
	if !idle {
		o.active[m] = true
		o.lastActive = now
	}
	for k := range o.active { // keep only the window
		if k < m-int64(askWindow/time.Minute)-1 {
			delete(o.active, k)
		}
	}
}

// activeMinutes counts the minutes with activity in the last askWindow.
func (o *overtimeAsker) activeMinutes(now time.Time) int {
	n := 0
	m := now.Unix() / 60
	for k := range o.active {
		if k > m-int64(askWindow/time.Minute) && k <= m {
			n++
		}
	}
	return n
}

func (a *Agent) loadAsk(ctx context.Context) {
	if a.ovt.loaded || a.Buf == nil {
		return
	}
	a.ovt.loaded = true
	if v, err := a.Buf.GetKV(ctx, kvAsk); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &a.ovt.ask)
	}
}

func (a *Agent) saveAsk(ctx context.Context) {
	if a.Buf == nil {
		return
	}
	b, _ := json.Marshal(a.ovt.ask)
	if err := a.Buf.SetKV(ctx, kvAsk, string(b)); err != nil {
		a.Log.Debug("overtime question state not saved", "err", err)
	}
}

// askDue decides whether the overtime question may be shown now. cat is the
// category of the active app. The second value says why not (for tests and logs).
func (a *Agent) askDue(now time.Time, cat string) (bool, string) {
	o := &a.ovt
	if !o.known {
		return false, "no server state yet"
	}
	s := o.st
	day := now.Format(time.DateOnly)
	switch {
	case !s.Remind:
		return false, "switched off"
	case !s.Workday && !s.RemindOff:
		return false, "day off"
	case s.Open != nil || now.Before(o.openUntil):
		return false, "an overtime is running"
	case s.Covered:
		return false, "a note covers now"
	}
	end, err := overtime.ParseHM(s.WorkEnd)
	if err != nil {
		return false, "no work hours"
	}
	grace := time.Duration(s.Grace) * time.Minute
	endAt := time.Date(now.Year(), now.Month(), now.Day(), end/60, end%60, 0, 0, now.Location()).Add(grace)
	switch {
	case now.Before(endAt):
		return false, "before work end + grace"
	case cat != "work":
		return false, "not a work app"
	case o.activeMinutes(now) < askMinActive:
		return false, "not active enough"
	case !a.ambientOK(kindAskOvertime, now):
		return false, "bubble budget, quiet hours or do-not-disturb"
	}
	if o.ask.Day == day && o.ask.Shown {
		if o.ask.NextAt.IsZero() || now.Before(o.ask.NextAt) {
			return false, "already asked today"
		}
	}
	return true, ""
}

// ambientOK asks the bubble budget, quiet hours and do-not-disturb (ambient.go).
func (a *Agent) ambientOK(kind string, now time.Time) bool {
	ok, _ := a.AmbientCheck(kind, now)
	return ok
}

func (a *Agent) overtimeQuestion(workEnd string, canSnooze bool) ChoiceAsk {
	c := []Choice{
		{Key: 'y', Label: "Ya, mulai dari " + workEnd, ID: "start_end", Default: true},
		{Key: 's', Label: "Ya, mulai sekarang", ID: "start_now"},
		{Key: 'n', Label: "Bukan lembur", ID: "no"},
	}
	if canSnooze {
		c = append(c, Choice{Key: 't', Label: "Tanya lagi 30 menit", ID: "later"})
	}
	return ChoiceAsk{Kind: kindAskOvertime, Choices: c,
		Text: fmt.Sprintf("Udah lewat jam pulang (%s) dan kamu masih kerja. Mulai catat lembur?", workEnd)}
}

// stepOvertime feeds one sample: it keeps the activity window, asks the
// overtime question when its conditions hold, and asks about closing a
// running overtime when the owner comes back after a long absence.
func (a *Agent) stepOvertime(ctx context.Context, now time.Time, idle bool, cat string) {
	o := &a.ovt
	o.mu.Lock()
	a.loadAsk(ctx)
	prevActive := o.lastActive
	o.record(now, idle)
	day := now.Format(time.DateOnly)
	if o.ask.Day != day {
		o.ask.Day, o.ask.Shown, o.ask.Snoozes, o.ask.NextAt = day, false, 0, time.Time{}
	}
	var out *ChoiceAsk
	if !idle {
		out = a.closeQuestion(now, prevActive)
		if out != nil && !a.AmbientTake(ctx, kindAskClose, now) {
			out = nil
		}
	}
	if out == nil && !idle {
		if ok, _ := a.askDue(now, cat); ok && a.AmbientTake(ctx, kindAskOvertime, now) {
			q := a.overtimeQuestion(o.st.WorkEnd, o.ask.Snoozes < askMaxSnoozes)
			out = &q
			o.ask.Shown, o.ask.NextAt = true, time.Time{}
			a.saveAsk(ctx)
		}
	}
	o.mu.Unlock()
	if out != nil && a.OnAsk != nil {
		a.Log.Info("overtime question", "kind", out.Kind)
		a.OnAsk(*out)
	}
}

// closeQuestion asks about ending a running overtime when the owner is back
// after closeGap of idle, locked screen or sleep. Called with o.mu held, on
// the first active sample after the gap; prevActive is the last activity before it.
func (a *Agent) closeQuestion(now, prevActive time.Time) *ChoiceAsk {
	o := &a.ovt
	if !o.known || o.st.Open == nil || prevActive.IsZero() || now.Sub(prevActive) < closeGap || !a.ambientOK(kindAskClose, now) {
		return nil
	}
	started, err := time.ParseInLocation("2006-01-02 15:04", o.st.Open.Date+" "+o.st.Open.Start, now.Location())
	if err != nil || !prevActive.After(started) {
		return nil // the absence began before the overtime did
	}
	stamp := prevActive.Format(time.RFC3339)
	if o.ask.CloseGap == stamp {
		return nil // already asked about this absence
	}
	hhmm := prevActive.Format("15:04")
	o.ask.CloseGap, o.ask.CloseHHMM = stamp, hhmm
	return &ChoiceAsk{Kind: kindAskClose,
		Text: fmt.Sprintf("Aktivitas terakhir %s, tutup lembur di jam itu?", hhmm),
		Choices: []Choice{
			{Key: 'y', Label: "Ya", ID: "close", Default: true},
			{Key: 'u', Label: "Ubah jam", ID: "change"},
			{Key: 'l', Label: "Masih lanjut", ID: "continue"},
		}}
}

// AnswerChoice handles the owner's answer to one of the questions above.
// id "" means the bubble was closed without an answer.
func (a *Agent) AnswerChoice(ctx context.Context, kind, id string) {
	a.init()
	now := a.Now()
	o := &a.ovt
	o.mu.Lock()
	a.loadAsk(ctx)
	var cmd string
	var next *ChoiceAsk
	switch kind {
	case kindAskOvertime:
		switch id {
		case "start_end":
			cmd, o.ask.NoStreak = "mulai "+o.st.WorkEnd, 0
		case "start_now":
			cmd, o.ask.NoStreak = "mulai", 0
		case "no":
			o.ask.NoStreak++
			if o.ask.NoStreak >= askOffAfterNos && !o.ask.Offered {
				o.ask.Offered = true
				next = &ChoiceAsk{Kind: kindAskOff,
					Text: "Sudah 3 kali kamu jawab bukan lembur. Matikan pertanyaan ini?",
					Choices: []Choice{
						{Key: 'y', Label: "Ya, matikan", ID: "off", Default: true},
						{Key: 'n', Label: "Tetap tanya", ID: "keep"},
					}}
			}
		case "later":
			o.ask.Snoozes++
			o.ask.NextAt = now.Add(askSnooze)
		}
	case kindAskOff:
		if id == "off" {
			cmd, o.ask.NoStreak = "ingatkan off", 0
		}
	case kindAskHaus:
		if id == "water" {
			o.mu.Unlock()
			if err := a.Water(ctx); err != nil {
				a.Log.Info("thirst bubble answer", "err", err)
			}
			return
		}
	case kindAskClose:
		switch id {
		case "close":
			cmd = "selesai " + o.ask.CloseHHMM
		case "change":
			if a.OnOpenChat != nil {
				defer a.OnOpenChat("/lembur selesai ")
			}
		}
	}
	if cmd != "" && len(cmd) >= 5 && cmd[:5] == "mulai" {
		o.openUntil = now.Add(3 * time.Minute)
	}
	a.saveAsk(ctx)
	o.mu.Unlock()
	if cmd != "" {
		res, err := a.WriteOvertime(ctx, cmd)
		if err != nil {
			a.Log.Warn("overtime answer not saved", "err", err)
		} else if res.Reject != "" && a.OnNote != nil {
			a.OnNote(res.Show())
		}
	}
	if next != nil && a.OnAsk != nil {
		a.OnAsk(*next)
	}
}
