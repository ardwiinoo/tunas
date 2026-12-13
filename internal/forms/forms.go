// Package forms is Tunas's state machine: signals in, form (mood/shape) out.
// It is pure (no I/O, injected clock and randomness) and shared by agent and server.
package forms

import (
	"math/rand/v2"
	"time"
)

// Form identifies Tunas's current form.
type Form string

// Forms in the PRD.
const (
	Biasa  Form = "biasa"
	Fokus  Form = "fokus"
	Tidur  Form = "tidur"
	Senang Form = "senang"
	Ingat  Form = "ingat"
	Tegur  Form = "tegur"
	Haus   Form = "haus" // thirsty: the leaf wilts (the watering game, Fase 12f)

	// Fase 14a: ambient expressions (no bubble of their own).
	Ngantuk  Form = "ngantuk"  // drowsy: late at night or a few minutes idle; yawns now and then
	Semangat Form = "semangat" // cheerful: a new stage, a streak of 5 days, a finished focus session
	Kaget    Form = "kaget"    // startled: beside a critical battery warning
	Ngopi    Form = "ngopi"    // a coffee break after a finished focus session
)

// All lists every form.
var All = []Form{Biasa, Fokus, Tidur, Senang, Ingat, Tegur, Haus, Ngantuk, Semangat, Kaget, Ngopi}

// Display-only forms: the overlay shows them around a chat (waiting for an
// answer, a failed request). The state machine never outputs them and they
// cannot be set with /form, so they are not in All and not Valid.
const (
	Mikir      Form = "mikir"
	Sedih      Form = "sedih"
	Bicara     Form = "bicara"      // talking: shown while an answer is typed out
	BicaraCari Form = "bicara_cari" // talking with a magnifier: the answer came from a web search
	Menari     Form = "menari"      // swaying to the music (Fase 22, while Spotify plays; not set with /form)
	Diangkat   Form = "diangkat"    // being carried: the feet dangle, the eyes are wide (Fase 19, while the owner drags the character)
)

// Valid reports whether f is a known form.
func Valid(f Form) bool {
	for _, x := range All {
		if x == f {
			return true
		}
	}
	return false
}

// Config holds thresholds (from the agent YAML).
type Config struct {
	TidurAfterIdle time.Duration // idle before tidur (10m)
	SenangFor      time.Duration // how long senang is shown (5s)
	ReminderFor    time.Duration // how long ingat is shown
	IdleMotionMin  time.Duration // random idle motion interval on biasa (3m..7m)
	IdleMotionMax  time.Duration
	// Fase 14a (zero = the default below)
	NgantukAfterIdle time.Duration // idle before ngantuk (5m)
	NightFrom        int           // local hour the night starts (22)
	NightTo          int           // local hour the night ends (5)
	SemangatFor      time.Duration // how long semangat is shown (5s)
	KagetFor         time.Duration // how long kaget is shown (4s)
	NgopiFor         time.Duration // the coffee break (5m)
}

// Defaults of the Fase 14a settings.
const (
	DefaultNgantukAfterIdle = 5 * time.Minute
	DefaultNightFrom        = 22
	DefaultNightTo          = 5
	DefaultSemangatFor      = 5 * time.Second
	DefaultKagetFor         = 4 * time.Second
	DefaultNgopiFor         = 5 * time.Minute
	// NgopiGrace: input right after the session ended (the finishing bubble,
	// a mouse nudge) does not end the break; later input does.
	NgopiGrace = 15 * time.Second
)

func (c Config) ngantukAfter() time.Duration {
	if c.NgantukAfterIdle > 0 {
		return c.NgantukAfterIdle
	}
	return DefaultNgantukAfterIdle
}

func (c Config) night() (from, to int) {
	from, to = c.NightFrom, c.NightTo
	if from == 0 && to == 0 {
		return DefaultNightFrom, DefaultNightTo
	}
	return from, to
}

func orDur(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// IsNight reports whether the local hour of t is in the night window (from..to
// across midnight, to exclusive).
func (c Config) IsNight(t time.Time) bool {
	from, to := c.night()
	h := t.Hour()
	if from > to {
		return h >= from || h < to
	}
	return h >= from && h < to
}

// Signals are the inputs at one instant.
type Signals struct {
	Now          time.Time
	Category     string        // category of the foreground app
	Idle         time.Duration // time since last input
	ReminderText string        // latest due reminder text
	ReminderAt   time.Time     // when the reminder was received (zero = none)
	TaskDoneAt   time.Time     // when a task was last completed (zero = none)
	Override     Form          // manual override ("" = auto)
	Focusing     bool          // a focus timer session is running (Fase 12d)
	Thirsty      bool          // the watering game is on and Tunas needs water (Fase 12f)
	SemangatAt   time.Time     // a new stage, a 5-day streak or a finished focus session (zero = none)
	KagetAt      time.Time     // a critical battery warning (zero = none)
	CoffeeAt     time.Time     // a focus session was completed (zero = none): the coffee break follows
}

// Output is what Tunas should show.
type Output struct {
	Form     Form
	Speech   string        // bubble text ("" = none)
	Duration time.Duration // how long to show the bubble/form (0 = while condition holds)
	Motion   bool          // trigger a random idle motion now (biasa only)
}

// Machine holds the little state the rules need (the idle motion timer). The
// distraction nudge (form tegur) is not a rule here: see Nudge.
type Machine struct {
	cfg        Config
	rng        *rand.Rand
	nextMotion time.Time
}

// New creates a machine. rng may be nil (seeded randomly).
func New(cfg Config, rng *rand.Rand) *Machine {
	if rng == nil {
		rng = rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	}
	return &Machine{cfg: cfg, rng: rng}
}

// Step evaluates the rules in priority order.
func (m *Machine) Step(s Signals) Output {
	now := s.Now
	if s.Override != "" && Valid(s.Override) {
		return Output{Form: s.Override}
	}
	if !s.ReminderAt.IsZero() && within(now, s.ReminderAt, m.cfg.ReminderFor) {
		return Output{Form: Ingat, Speech: s.ReminderText, Duration: remaining(now, s.ReminderAt, m.cfg.ReminderFor)}
	}
	if !s.KagetAt.IsZero() && within(now, s.KagetAt, orDur(m.cfg.KagetFor, DefaultKagetFor)) {
		return Output{Form: Kaget, Duration: remaining(now, s.KagetAt, orDur(m.cfg.KagetFor, DefaultKagetFor))}
	}
	if !s.SemangatAt.IsZero() && within(now, s.SemangatAt, orDur(m.cfg.SemangatFor, DefaultSemangatFor)) {
		return Output{Form: Semangat, Duration: remaining(now, s.SemangatAt, orDur(m.cfg.SemangatFor, DefaultSemangatFor))}
	}
	if !s.TaskDoneAt.IsZero() && within(now, s.TaskDoneAt, m.cfg.SenangFor) {
		return Output{Form: Senang, Speech: "Yeay, satu tugas beres! 🎉", Duration: remaining(now, s.TaskDoneAt, m.cfg.SenangFor)}
	}
	if s.Thirsty {
		return Output{Form: Haus}
	}
	if m.coffeeBreak(s) {
		return Output{Form: Ngopi}
	}
	if m.drowsy(s) {
		return Output{Form: Ngantuk}
	}
	if s.Idle >= m.cfg.TidurAfterIdle {
		return Output{Form: Tidur, Speech: "Zzz..."}
	}
	if s.Category == "work" || s.Focusing {
		return Output{Form: Fokus}
	}
	out := Output{Form: Biasa}
	if m.nextMotion.IsZero() {
		m.scheduleMotion(now)
	} else if !now.Before(m.nextMotion) {
		out.Motion = true
		m.scheduleMotion(now)
	}
	return out
}

// coffeeBreak: the break after a completed focus session runs for NgopiFor,
// and ends when a new session starts or the owner is active again (input later
// than NgopiGrace after the session ended).
func (m *Machine) coffeeBreak(s Signals) bool {
	if s.CoffeeAt.IsZero() || s.Focusing {
		return false
	}
	d := orDur(m.cfg.NgopiFor, DefaultNgopiFor)
	if !within(s.Now, s.CoffeeAt, d) {
		return false
	}
	since := s.Now.Sub(s.CoffeeAt)
	return !(since > NgopiGrace && s.Idle < since-NgopiGrace)
}

// drowsy: late at night while the laptop is in use, or idle for a few minutes
// (before tidur takes over).
func (m *Machine) drowsy(s Signals) bool {
	if s.Idle >= m.cfg.TidurAfterIdle {
		return false
	}
	if !s.Now.IsZero() && m.cfg.IsNight(s.Now) {
		return true
	}
	return s.Idle >= m.cfg.ngantukAfter()
}

func (m *Machine) scheduleMotion(now time.Time) {
	span := m.cfg.IdleMotionMax - m.cfg.IdleMotionMin
	d := m.cfg.IdleMotionMin
	if span > 0 {
		d += time.Duration(m.rng.Int64N(int64(span) + 1))
	}
	m.nextMotion = now.Add(d)
}

func within(now, at time.Time, d time.Duration) bool {
	return !now.Before(at) && now.Sub(at) < d
}

func remaining(now, at time.Time, d time.Duration) time.Duration { return at.Add(d).Sub(now) }
