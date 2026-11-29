// Package pet is the server side of "Tunas tumbuh", the opt-in watering game
// (PRD Fase 12f). The server is the source of truth: it computes the water
// from the laptop's active minutes, awards XP when something happens (a
// watering, a worklog, a finished task or focus session), keeps the streak and
// the stage. Nothing here is ever taken away: XP does not go down, Tunas does
// not die, low water only makes the leaf wilt. No LLM.
package pet

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

// Config holds every number of the game (PRD pet.*); defaults below, and a JSON
// object in the setting "pet.config" overrides single fields.
type Config struct {
	DecayPerActiveMinute float64 `json:"water_decay_per_active_minute"`
	ThirstBelow          int     `json:"thirst_below"`
	ThirstMaxPerDay      int     `json:"thirst_max_per_day"`
	Thresholds           []int   `json:"stage_xp"` // XP at which each stage starts
	XPSiram              int     `json:"xp_siram"`
	XPSiramMax           int     `json:"xp_siram_max_per_day"`
	XPWorklog            int     `json:"xp_worklog"`
	XPTugas              int     `json:"xp_tugas"`
	XPTugasMax           int     `json:"xp_tugas_max_per_day"`
	XPFokus              int     `json:"xp_fokus"`
	XPFokusMax           int     `json:"xp_fokus_max_per_day"`
	FokusMinMinutes      int     `json:"fokus_min_minutes"`
	StreakBonus          int     `json:"xp_streak_bonus"`
	StreakEvery          int     `json:"streak_bonus_every"`
}

// SettingsKey is where the owner's overrides live.
const SettingsKey = "pet.config"

// DefaultConfig is the PRD's numbers.
func DefaultConfig() Config {
	return Config{
		DecayPerActiveMinute: 0.25, ThirstBelow: 30, ThirstMaxPerDay: 3,
		Thresholds: []int{0, 30, 100, 250, 500, 900},
		XPSiram:    5, XPSiramMax: 3, XPWorklog: 10, XPTugas: 3, XPTugasMax: 5, XPFokus: 5, XPFokusMax: 4,
		FokusMinMinutes: 15, StreakBonus: 20, StreakEvery: 5,
	}
}

// StageNames are the six stages, from the seed to the flowering plant.
var StageNames = []string{"Biji", "Kecambah", "Tunas", "Semai", "Pohon kecil", "Berbunga"}

// Event types for the laptop.
const EventLevelUp = "pet.level_up"

// Stage is the stage (1..6) of an XP total.
func Stage(xp int, thresholds []int) int {
	st := 1
	for i, t := range thresholds {
		if xp >= t {
			st = i + 1
		}
	}
	return min(st, len(StageNames))
}

// NextStageXP is the XP at which the next stage starts (0 at the last stage).
func NextStageXP(xp int, thresholds []int) int {
	st := Stage(xp, thresholds)
	if st >= len(thresholds) {
		return 0
	}
	return thresholds[st]
}

// Service is the game.
type Service struct {
	DB  *store.DB
	WL  *worklog.Service // the working-day calendar
	Now func() time.Time
	Loc *time.Location
}

func (s *Service) today() time.Time { return worklog.LocalDate(s.Now(), s.Loc) }

// Config reads the defaults with the owner's overrides.
func (s *Service) Config(ctx context.Context) Config {
	c := DefaultConfig()
	var over Config
	if found, err := s.DB.GetSetting(ctx, SettingsKey, &over); err != nil || !found {
		return c
	}
	pick := func(dst *int, v int) {
		if v > 0 {
			*dst = v
		}
	}
	if over.DecayPerActiveMinute > 0 {
		c.DecayPerActiveMinute = over.DecayPerActiveMinute
	}
	pick(&c.ThirstBelow, over.ThirstBelow)
	pick(&c.ThirstMaxPerDay, over.ThirstMaxPerDay)
	if len(over.Thresholds) == len(c.Thresholds) {
		c.Thresholds = over.Thresholds
	}
	pick(&c.XPSiram, over.XPSiram)
	pick(&c.XPSiramMax, over.XPSiramMax)
	pick(&c.XPWorklog, over.XPWorklog)
	pick(&c.XPTugas, over.XPTugas)
	pick(&c.XPTugasMax, over.XPTugasMax)
	pick(&c.XPFokus, over.XPFokus)
	pick(&c.XPFokusMax, over.XPFokusMax)
	pick(&c.FokusMinMinutes, over.FokusMinMinutes)
	pick(&c.StreakBonus, over.StreakBonus)
	pick(&c.StreakEvery, over.StreakEvery)
	return c
}

// State is what the laptop and /tunas need.
type State struct {
	On              bool    `json:"on"`
	Stage           int     `json:"stage"`
	StageName       string  `json:"stage_name"`
	XP              int     `json:"xp"`
	NextXP          int     `json:"next_xp"` // 0 at the last stage
	Water           int     `json:"water"`   // 0..100
	Thirsty         bool    `json:"thirsty"`
	Streak          int     `json:"streak"`
	BestStreak      int     `json:"best_streak"`
	TotalWaterings  int     `json:"total_waterings"`
	ThirstBelow     int     `json:"thirst_below"`
	ThirstMaxPerDay int     `json:"thirst_max_per_day"`
	Thresholds      []int   `json:"stage_xp"`
	Decay           float64 `json:"decay_per_active_minute"`
}

func (s *Service) workdays(ctx context.Context, from, to time.Time) (worklog.Rules, error) {
	return s.WL.Rules(ctx, from, to)
}

// prevWorkday is the working day before d (zero when none within a month).
func prevWorkday(r worklog.Rules, d time.Time) time.Time {
	for i := 1; i <= 31; i++ {
		x := d.AddDate(0, 0, -i)
		if r.IsWorkday(x) {
			return x
		}
	}
	return time.Time{}
}

// effectiveStreak is the streak as it stands today: it is alive if the last
// counted day is today or the working day before today; otherwise it is over
// (it restarts at 1 with the next watering). XP is not touched.
func effectiveStreak(p store.Pet, today time.Time, r worklog.Rules) int {
	if p.StreakDay == nil || p.Streak == 0 {
		return 0
	}
	d := *p.StreakDay
	if d.Equal(today) {
		return p.Streak
	}
	if prev := prevWorkday(r, today); !prev.IsZero() && d.Equal(prev) && d.Before(today) {
		return p.Streak
	}
	return 0
}

// State computes the game state now.
func (s *Service) State(ctx context.Context) (State, error) {
	cfg := s.Config(ctx)
	p, err := s.DB.Pet(ctx)
	if err != nil {
		return State{}, err
	}
	today := s.today()
	r, err := s.workdays(ctx, today.AddDate(0, 0, -45), today.AddDate(0, 0, 1))
	if err != nil {
		return State{}, err
	}
	st := State{On: p.GameOn, XP: p.XP, Stage: Stage(p.XP, cfg.Thresholds), NextXP: NextStageXP(p.XP, cfg.Thresholds),
		BestStreak: p.BestStreak, TotalWaterings: p.TotalWaterings, ThirstBelow: cfg.ThirstBelow, ThirstMaxPerDay: cfg.ThirstMaxPerDay,
		Thresholds: cfg.Thresholds, Decay: cfg.DecayPerActiveMinute, Water: 100}
	st.StageName = StageNames[st.Stage-1]
	st.Streak = effectiveStreak(p, today, r)
	if p.GameOn && p.LastWateredAt != nil {
		secs, err := s.DB.ActiveSecondsSince(ctx, *p.LastWateredAt)
		if err != nil {
			return st, err
		}
		st.Water = int(math.Round(math.Max(0, 100-float64(secs)/60*cfg.DecayPerActiveMinute)))
	}
	st.Thirsty = p.GameOn && st.Water < cfg.ThirstBelow
	return st, nil
}

// award adds XP of a kind, at most maxPerDay times a day (0 = unlimited), and
// raises pet.level_up when a stage was reached.
func (s *Service) award(ctx context.Context, cfg Config, kind string, xp, maxPerDay int, clientID string) (gained int, err error) {
	day := s.today()
	if maxPerDay > 0 {
		n, err := s.DB.PetEventCount(ctx, day, kind)
		if err != nil || n >= maxPerDay {
			return 0, err
		}
	}
	p, err := s.DB.Pet(ctx)
	if err != nil {
		return 0, err
	}
	before := Stage(p.XP, cfg.Thresholds)
	total, dup, err := s.DB.AddPetXP(ctx, day, kind, xp, clientID, s.Now())
	if err != nil || dup {
		return 0, err
	}
	if after := Stage(total, cfg.Thresholds); after > before {
		if err := s.DB.CreateEvent(ctx, EventLevelUp, map[string]any{"stage": after, "name": StageNames[after-1], "xp": total}); err != nil {
			return xp, err
		}
	}
	return xp, nil
}

func (s *Service) on(ctx context.Context) (bool, error) {
	p, err := s.DB.Pet(ctx)
	return p.GameOn, err
}

// AfterWorklog gives +10 once for a working day with at least one worklog
// entry. Only entries for today count (a back-filled old day does not).
func (s *Service) AfterWorklog(ctx context.Context, day time.Time) error {
	on, err := s.on(ctx)
	if err != nil || !on || !day.Equal(s.today()) {
		return err
	}
	r, err := s.workdays(ctx, day, day.AddDate(0, 0, 1))
	if err != nil || !r.IsWorkday(day) {
		return err
	}
	cfg := s.Config(ctx)
	_, err = s.award(ctx, cfg, "worklog", cfg.XPWorklog, 1, "")
	return err
}

// AfterTask gives +3 for a finished task (at most 5 a day).
func (s *Service) AfterTask(ctx context.Context) error {
	on, err := s.on(ctx)
	if err != nil || !on {
		return err
	}
	cfg := s.Config(ctx)
	_, err = s.award(ctx, cfg, "tugas", cfg.XPTugas, cfg.XPTugasMax, "")
	return err
}

// AfterFocus gives +5 for a focus session that ran its full time and lasted at
// least 15 minutes (at most 4 a day).
func (s *Service) AfterFocus(ctx context.Context, minutes int) error {
	on, err := s.on(ctx)
	cfg := s.Config(ctx)
	if err != nil || !on || minutes < cfg.FokusMinMinutes {
		return err
	}
	_, err = s.award(ctx, cfg, "fokus", cfg.XPFokus, cfg.XPFokusMax, "")
	return err
}

// WaterResult is the outcome of a watering.
type WaterResult struct {
	Duplicate bool  `json:"duplicate"`
	XP        int   `json:"xp"`     // XP this watering gave (0 past the daily cap)
	Streak    int   `json:"streak"` // after it
	State     State `json:"state"`
}

// ErrGameOff means the game is not switched on.
var ErrGameOff = fmt.Errorf("permainan mati")

// Water waters Tunas (a resend with the same client id is a no-op). It gives
// XP up to the daily cap, moves the water clock, and counts the day towards
// the streak when it is a working day.
func (s *Service) Water(ctx context.Context, clientID string) (WaterResult, error) {
	cfg := s.Config(ctx)
	p, err := s.DB.Pet(ctx)
	if err != nil {
		return WaterResult{}, err
	}
	if !p.GameOn {
		return WaterResult{}, ErrGameOff
	}
	now, day := s.Now(), s.today()
	r, err := s.workdays(ctx, day.AddDate(0, 0, -45), day.AddDate(0, 0, 1))
	if err != nil {
		return WaterResult{}, err
	}
	streak, best, sd := p.Streak, p.BestStreak, p.StreakDay
	bonus := false
	if r.IsWorkday(day) && !(sd != nil && sd.Equal(day)) {
		if sd != nil && !prevWorkday(r, day).IsZero() && sd.Equal(prevWorkday(r, day)) {
			streak++
		} else {
			streak = 1
		}
		best = max(best, streak)
		d := day
		sd = &d
		bonus = cfg.StreakEvery > 0 && streak%cfg.StreakEvery == 0
	}
	dup, err := s.DB.RecordWatering(ctx, clientID, now, day, streak, best, sd)
	if err != nil {
		return WaterResult{}, err
	}
	res := WaterResult{Duplicate: dup}
	if !dup {
		if res.XP, err = s.award(ctx, cfg, "siram", cfg.XPSiram, cfg.XPSiramMax, clientID); err != nil {
			return res, err
		}
		if bonus {
			n, err := s.award(ctx, cfg, "streak", cfg.StreakBonus, 0, "")
			if err != nil {
				return res, err
			}
			res.XP += n
		}
	}
	if res.State, err = s.State(ctx); err != nil {
		return res, err
	}
	res.Streak = res.State.Streak
	return res, nil
}

// Line is the one line of the end-of-day report ("" when the game is off).
func (s *Service) Line(ctx context.Context) string {
	st, err := s.State(ctx)
	if err != nil || !st.On {
		return ""
	}
	return fmt.Sprintf("🌱 Tunas: %s · streak %d", st.StageName, st.Streak)
}
