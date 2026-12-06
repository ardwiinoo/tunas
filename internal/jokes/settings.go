package jokes

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The timing settings of the daily joke (PRD Fase 16). They are numbers, times and
// choices only: never the text of a joke. Together with jokes.mode they are the
// ONLY things Tunas stores about jokes. Priority on the laptop is: database, then
// config.yaml, then the default; so a setting that was never set is not sent.

// Settings keys (the table of the PRD).
const (
	KeyShow    = "jokes.show"  // cepat | normal | lama
	KeyMorning = "jokes.pagi"  // nyala | mati
	KeyTimes   = "jokes.jam"   // up to 3 times "HH:MM"
	KeyClick   = "jokes.klik"  // one joke every N clicks, 0 = none
	KeyLimit   = "jokes.batas" // jokes per day
)

// Keys lists every setting key of the jokes (the mode and the five timing ones).
var Keys = []string{ModeKey, KeyShow, KeyMorning, KeyTimes, KeyClick, KeyLimit}

// Show speeds, Morning values and limits.
const (
	ShowFast   = "cepat"
	ShowNormal = "normal"
	ShowSlow   = "lama"

	MorningOn  = "nyala"
	MorningOff = "mati"

	MaxTimes     = 3
	MinTimeGap   = 30 // minutes between two scheduled times
	MaxClick     = 100
	MaxLimit     = 50
	DefaultClick = 4
	DefaultLimit = 8
)

// Shows lists the speeds in the order of the buttons.
var Shows = []string{ShowFast, ShowNormal, ShowSlow}

// ValidShow reports whether s is a speed.
func ValidShow(s string) bool {
	for _, x := range Shows {
		if x == s {
			return true
		}
	}
	return false
}

var reTime = regexp.MustCompile(`^([01]\d|2[0-3]):([0-5]\d)$`)

// ParseTimes reads the scheduled times. Each must be exactly HH:MM (24 hours, two
// digits); at most three, no duplicates, at least 30 minutes apart (also across
// midnight, so 23:50 and 00:10 do not go together). The result is sorted. No times
// at all is fine (an empty list).
func ParseTimes(fields []string) ([]string, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	if len(fields) > MaxTimes {
		return nil, fmt.Errorf("paling banyak %d jam", MaxTimes)
	}
	mins := make([]int, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		m := reTime.FindStringSubmatch(f)
		if m == nil {
			return nil, fmt.Errorf("jam %q tidak dikenali (pakai HH:MM, 24 jam, mis. 10:30)", f)
		}
		if seen[f] {
			return nil, fmt.Errorf("jam %s ditulis dua kali", f)
		}
		seen[f] = true
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		mins = append(mins, h*60+mi)
	}
	sort.Ints(mins)
	for i := range mins {
		next := mins[(i+1)%len(mins)]
		gap := next - mins[i]
		if i == len(mins)-1 {
			gap += 24 * 60
		}
		if len(mins) > 1 && gap < MinTimeGap {
			return nil, fmt.Errorf("jam harus berjarak paling sedikit %d menit satu sama lain", MinTimeGap)
		}
	}
	out := make([]string, len(mins))
	for i, m := range mins {
		out[i] = fmt.Sprintf("%02d:%02d", m/60, m%60)
	}
	return out, nil
}

// ParseClick reads "0".."100" (0 = no joke from clicks).
func ParseClick(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > MaxClick {
		return 0, fmt.Errorf("klik harus angka 0 sampai %d", MaxClick)
	}
	return n, nil
}

// ParseLimit reads "1".."50".
func ParseLimit(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > MaxLimit {
		return 0, fmt.Errorf("batas harus angka 1 sampai %d", MaxLimit)
	}
	return n, nil
}

// State is the part of the settings the laptop is told. Everything but Mode
// is left out when it was never set in the database (the laptop then uses its
// config.yaml, then the default).
type State struct {
	Mode    string   `json:"mode"`
	Show    string   `json:"show,omitempty"`
	Morning *bool    `json:"morning,omitempty"`
	Times   []string `json:"times,omitempty"`
	Click   *int     `json:"click,omitempty"`
	Limit   *int     `json:"limit,omitempty"`
}

// State reads the settings. A stored value that is not valid counts as not set.
func (s *Service) State(ctx context.Context) State {
	st := State{Mode: s.Mode(ctx)}
	var show string
	if ok, err := s.Settings.GetSetting(ctx, KeyShow, &show); err == nil && ok && ValidShow(show) {
		st.Show = show
	}
	var pagi string
	if ok, err := s.Settings.GetSetting(ctx, KeyMorning, &pagi); err == nil && ok && (pagi == MorningOn || pagi == MorningOff) {
		on := pagi == MorningOn
		st.Morning = &on
	}
	var times []string
	if ok, err := s.Settings.GetSetting(ctx, KeyTimes, &times); err == nil && ok {
		if t, err := ParseTimes(times); err == nil {
			st.Times = t
		}
	}
	var click int
	if ok, err := s.Settings.GetSetting(ctx, KeyClick, &click); err == nil && ok && click >= 0 && click <= MaxClick {
		st.Click = &click
	}
	var limit int
	if ok, err := s.Settings.GetSetting(ctx, KeyLimit, &limit); err == nil && ok && limit >= 1 && limit <= MaxLimit {
		st.Limit = &limit
	}
	return st
}

var errInvalidSetting = errors.New("invalid joke setting")

// SetShow stores the speed.
func (s *Service) SetShow(ctx context.Context, show string) error {
	if !ValidShow(show) {
		return errInvalidSetting
	}
	return s.Settings.SetSetting(ctx, KeyShow, show)
}

// SetMorning stores whether a joke follows the morning greeting.
func (s *Service) SetMorning(ctx context.Context, on bool) error {
	v := MorningOff
	if on {
		v = MorningOn
	}
	return s.Settings.SetSetting(ctx, KeyMorning, v)
}

// SetTimes stores the scheduled times (an empty list switches them off); the
// list must pass ParseTimes.
func (s *Service) SetTimes(ctx context.Context, times []string) error {
	t, err := ParseTimes(times)
	if err != nil {
		return err
	}
	if t == nil {
		t = []string{}
	}
	return s.Settings.SetSetting(ctx, KeyTimes, t)
}

// SetClick stores the click chance.
func (s *Service) SetClick(ctx context.Context, n int) error {
	if n < 0 || n > MaxClick {
		return errInvalidSetting
	}
	return s.Settings.SetSetting(ctx, KeyClick, n)
}

// SetLimit stores the daily limit.
func (s *Service) SetLimit(ctx context.Context, n int) error {
	if n < 1 || n > MaxLimit {
		return errInvalidSetting
	}
	return s.Settings.SetSetting(ctx, KeyLimit, n)
}

// How long a joke stays up for each speed (PRD Fase 16): a text takes 5 s plus
// 70 ms a character times the factor, kept between min and max; a picture has a
// fixed time.
var showTable = map[string]struct {
	factor   float64
	min, max time.Duration
	image    time.Duration
}{
	ShowFast:   {0.7, 5 * time.Second, 11 * time.Second, 7 * time.Second},
	ShowNormal: {1.0, 7 * time.Second, 15 * time.Second, 10 * time.Second},
	ShowSlow:   {1.8, 12 * time.Second, 27 * time.Second, 18 * time.Second},
}

func showRow(show string) struct {
	factor   float64
	min, max time.Duration
	image    time.Duration
} {
	if r, ok := showTable[show]; ok {
		return r
	}
	return showTable[ShowNormal]
}

// TextShowFor is how long a text joke stays up at the given speed (an unknown
// speed is normal).
func TextShowFor(text string, show string) time.Duration {
	r := showRow(show)
	d := 5*time.Second + time.Duration(float64(utf8.RuneCountInString(text))*70*r.factor*float64(time.Millisecond))
	return min(max(d, r.min), r.max)
}

// ImageShowFor is how long a picture stays up at the given speed.
func ImageShowFor(show string) time.Duration { return showRow(show).image }
