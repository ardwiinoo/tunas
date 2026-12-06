// Package timepick is the time picker of Telegram (PRD Fase 18): for a reminder, do
// not disturb, a focus session, overtime or a joke time the owner can choose with
// buttons instead of typing. The picker is only a shortcut: its result goes to the
// same parser and the same services as the typed command (reminders.Parse for a
// reminder, the /dnd, /fokus and /lembur handlers for the others), so there is no
// second logic for time. The model here is pure: a State, the operations on it, and
// its form in the data of a button (at most 64 bytes, so no storage is needed for a
// tap). The text of a reminder, which does not fit there, waits in a short-lived draft.
package timepick

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Kind is what is being chosen.
type Kind string

// Kinds (three letters, they are part of the button data).
const (
	KindRemind  Kind = "rem" // /remind: a day and a time
	KindDND     Kind = "dnd" // /dnd: how long
	KindFocus   Kind = "fok" // /fokus: how long
	KindOTStart Kind = "lms" // /lembur mulai: a time
	KindOTEnd   Kind = "lsl" // /lembur selesai: a time
	KindOTRange Kind = "lbr" // /lembur: a range of two times, then the day
	KindJoke    Kind = "jjm" // /jokes jam: a time
)

// Mode says what kind of value a Kind chooses.
type Mode int

// Modes.
const (
	ModeDuration Mode = iota // minutes
	ModeClock                // a time of day (wraps around midnight)
	ModeDayClock             // a day and a time (never in the past)
	ModeRange                // two times of day, then the day
)

// ModeOf is the mode of a kind (-1 for an unknown kind).
func ModeOf(k Kind) Mode {
	switch k {
	case KindDND, KindFocus:
		return ModeDuration
	case KindOTStart, KindOTEnd, KindJoke:
		return ModeClock
	case KindRemind:
		return ModeDayClock
	case KindOTRange:
		return ModeRange
	}
	return -1
}

// Limits of a duration, in minutes.
const (
	FocusMin = 5
	FocusMax = 120
	DNDMin   = 5
	DNDMax   = 12 * 60
	// DNDTomorrow is the duration value that means "until tomorrow morning".
	DNDTomorrow = -1
	// GridDays is how many days the day grid shows.
	GridDays = 7
	// MaxDay is the largest day offset a picker holds.
	MaxDay        = GridDays - 1
	minutesPerDay = 24 * 60
)

// State is what the picker holds between two taps.
type State struct {
	Kind  Kind
	PID   string // the session (a draft id, 8 hexadecimal characters)
	Dur   int    // minutes (ModeDuration); DNDTomorrow for "until tomorrow"
	Day   int    // days after today (ModeDayClock); ModeRange: 0 today, 1 yesterday
	Min   int    // minute of the day (ModeClock, ModeDayClock, the start of ModeRange)
	End   int    // the end of ModeRange, minute of the day
	Phase int    // ModeRange: 0 the start, 1 the end, 2 the day
	Grid  bool   // ModeDayClock: the day grid is open
}

// Op is an operation on a state (the last field of the button data).
type Op string

// Operations.
const (
	OpSet      Op = "ok" // set it
	OpCancel   Op = "x"  // cancel the choice
	OpDay      Op = "dy" // change the day (ModeDayClock: today, tomorrow, the day after, the grid)
	OpNext     Op = "nx" // ModeRange: the next step
	OpBack     Op = "bk" // ModeRange: the step before
	OpRDay     Op = "rd" // ModeRange: today / yesterday
	OpOff      Op = "off"
	OpUndo     Op = "u"
	OpGo       Op = "go" // the first view, from a button of another message
	opPlus        = "p"  // p5: add 5 minutes
	opMinus       = "n"  // n15: take away 15 minutes
	opPreset      = "t"  // t30, t-1, t810, t1.570: set a preset value
	opGridPick    = "g"  // g3: the day of the grid
)

// Plus and Minus build the operations that move by n minutes.
func Plus(n int) Op  { return Op(opPlus + strconv.Itoa(n)) }
func Minus(n int) Op { return Op(opMinus + strconv.Itoa(n)) }

// Preset sets a preset: minutes (a duration), a minute of the day (a time), or
// "day.minute" for a reminder (use PresetDay).
func Preset(v int) Op { return Op(opPreset + strconv.Itoa(v)) }

// PresetDay is the preset of a reminder: a day and a minute of that day.
func PresetDay(day, min int) Op { return Op(fmt.Sprintf("%s%d.%d", opPreset, day, min)) }

// GridPick chooses the i-th day of the grid.
func GridPick(i int) Op { return Op(opGridPick + strconv.Itoa(i)) }

const prefix = "tp:"

// Encode writes a state and an operation as button data: tp:<kind>:<pid>:<state>:<op>.
// It is never longer than 64 bytes for a valid state.
func Encode(s State, op Op) string {
	return prefix + string(s.Kind) + ":" + s.PID + ":" + encodeState(s) + ":" + string(op)
}

// EncodeBare writes button data without a state (go, undo).
func EncodeBare(k Kind, pid string, op Op) string {
	return prefix + string(k) + ":" + pid + "::" + string(op)
}

func encodeState(s State) string {
	var b strings.Builder
	switch ModeOf(s.Kind) {
	case ModeDuration:
		b.WriteString("d" + strconv.Itoa(s.Dur))
	case ModeClock:
		b.WriteString("m" + strconv.Itoa(s.Min))
	case ModeDayClock:
		b.WriteString("h" + strconv.Itoa(s.Day) + "." + strconv.Itoa(s.Min))
		if s.Grid {
			b.WriteString("g")
		}
	case ModeRange:
		fmt.Fprintf(&b, "r%d%d.%d.%d", s.Phase, s.Day, s.Min, s.End)
	}
	return b.String()
}

// Decode reads button data. ok is false for anything that is not valid: a wrong
// prefix, kind, session id, state or operation. The state is checked against its
// ranges, so a state that was invented by hand cannot make the picker misbehave.
func Decode(data string) (s State, op Op, ok bool) {
	rest, found := strings.CutPrefix(data, prefix)
	if !found || len(data) > 64 {
		return State{}, "", false
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 4 {
		return State{}, "", false
	}
	s.Kind, s.PID, op = Kind(parts[0]), parts[1], Op(parts[3])
	if ModeOf(s.Kind) < 0 || !validPID(s.PID) || !validOp(op) {
		return State{}, "", false
	}
	if parts[2] == "" { // no state: a button of another message (go), or the undo of a confirmation
		return s, op, op == OpGo || op == OpUndo
	}
	if !decodeState(&s, parts[2]) {
		return State{}, "", false
	}
	return s, op, true
}

// validPID accepts "" (a button of another message that opens a picker) and 8 hexadecimal characters.
func validPID(p string) bool {
	if p == "" {
		return true
	}
	if len(p) != 8 {
		return false
	}
	for _, c := range p {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func validOp(op Op) bool {
	switch op {
	case OpSet, OpCancel, OpDay, OpNext, OpBack, OpRDay, OpOff, OpUndo, OpGo:
		return true
	}
	s := string(op)
	if len(s) < 2 || len(s) > 12 {
		return false
	}
	body := s[1:]
	switch s[:1] {
	case opPlus, opMinus, opGridPick:
		n, err := strconv.Atoi(body)
		return err == nil && n >= 0 && n <= minutesPerDay
	case opPreset:
		if d, m, ok := strings.Cut(body, "."); ok {
			dn, e1 := strconv.Atoi(d)
			mn, e2 := strconv.Atoi(m)
			return e1 == nil && e2 == nil && dn >= 0 && dn <= MaxDay && mn >= 0 && mn < minutesPerDay
		}
		n, err := strconv.Atoi(body)
		return err == nil && n >= DNDTomorrow && n <= minutesPerDay
	}
	return false
}

func decodeState(s *State, str string) bool {
	atoi := func(x string) (int, bool) {
		n, err := strconv.Atoi(x)
		return n, err == nil && strconv.Itoa(n) == x
	}
	mode := ModeOf(s.Kind)
	switch {
	case mode == ModeDuration && strings.HasPrefix(str, "d"):
		n, ok := atoi(str[1:])
		if !ok || (n != DNDTomorrow && (n < 1 || n > DNDMax)) {
			return false
		}
		if n == DNDTomorrow && s.Kind != KindDND {
			return false
		}
		s.Dur = n
		return true
	case mode == ModeClock && strings.HasPrefix(str, "m"):
		n, ok := atoi(str[1:])
		s.Min = n
		return ok && n >= 0 && n < minutesPerDay
	case mode == ModeDayClock && strings.HasPrefix(str, "h"):
		body := str[1:]
		if strings.HasSuffix(body, "g") {
			s.Grid, body = true, body[:len(body)-1]
		}
		d, m, cut := strings.Cut(body, ".")
		day, ok1 := atoi(d)
		min, ok2 := atoi(m)
		s.Day, s.Min = day, min
		return cut && ok1 && ok2 && day >= 0 && day <= MaxDay && min >= 0 && min < minutesPerDay
	case mode == ModeRange && strings.HasPrefix(str, "r") && len(str) >= 5:
		if str[1] < '0' || str[1] > '2' || (str[2] != '0' && str[2] != '1') {
			return false
		}
		s.Phase, s.Day = int(str[1]-'0'), int(str[2]-'0')
		a, b, cut := strings.Cut(str[3:], ".")
		_ = a
		if !strings.HasPrefix(str[3:], ".") || !cut {
			return false
		}
		a2, b2, cut2 := strings.Cut(b, ".")
		start, ok1 := atoi(a2)
		end, ok2 := atoi(b2)
		s.Min, s.End = start, end
		return cut2 && ok1 && ok2 && start >= 0 && start < minutesPerDay && end >= 0 && end < minutesPerDay
	}
	return false
}

// ---- time ----

// RoundUp5 is the first multiple of 5 minutes after t (a time that is exactly on a
// multiple gives the next one).
func RoundUp5(t time.Time) time.Time {
	t = t.Truncate(time.Minute)
	return t.Add(time.Duration(5-t.Minute()%5) * time.Minute)
}

// MinuteOfDay is the minutes since local midnight.
func MinuteOfDay(t time.Time) int { return t.Hour()*60 + t.Minute() }

// dayStart is local midnight of the day that is n days after now's day.
func dayStart(now time.Time, loc *time.Location, n int) time.Time {
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d+n, 0, 0, 0, 0, loc)
}

// At is the instant a day and a minute of that day mean (daylight saving aware: the
// clock reading of that day is what counts).
func At(now time.Time, loc *time.Location, day, min int) time.Time {
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d+day, min/60, min%60, 0, 0, loc)
}

// Time is the instant a ModeDayClock state stands for.
func (s State) Time(now time.Time, loc *time.Location) time.Time {
	return At(now, loc, s.Day, s.Min)
}

// ClampDur keeps a duration inside the range of its kind.
func ClampDur(k Kind, n int) int {
	if k == KindDND && n == DNDTomorrow {
		return n
	}
	lo, hi := FocusMin, FocusMax
	if k == KindDND {
		lo, hi = DNDMin, DNDMax
	}
	return min(max(n, lo), hi)
}

func wrap(n int) int { return ((n % minutesPerDay) + minutesPerDay) % minutesPerDay }

// Initial is the state a picker starts in.
func Initial(k Kind, pid string, now time.Time, loc *time.Location, h Hints) State {
	s := State{Kind: k, PID: pid}
	r := RoundUp5(now.In(loc))
	switch ModeOf(k) {
	case ModeDuration:
		s.Dur = 25
		if k == KindDND {
			s.Dur = 30
		}
	case ModeClock:
		s.Min = MinuteOfDay(r)
	case ModeDayClock:
		s.Day, s.Min = daysFrom(now, loc, r), MinuteOfDay(r)
	case ModeRange:
		s.Min = MinuteOfDay(r)
		s.End = wrap(s.Min + 60)
	}
	return s
}

// daysFrom is the number of calendar days from now's day to t's day.
func daysFrom(now time.Time, loc *time.Location, t time.Time) int {
	a, b := dayStart(now, loc, 0), dayStart(t, loc, 0)
	return int(b.Sub(a).Hours()/24 + 0.5)
}

// Next applies an operation to a state. warn is true when a time in the past was
// asked for and the state stopped at the first minute after now. It does not handle
// OpSet, OpCancel, OpOff, OpUndo or OpGo (the service does).
func Next(s State, op Op, now time.Time, loc *time.Location) (State, bool) {
	now = now.In(loc)
	str := string(op)
	switch op {
	case OpDay:
		if s.Kind == KindRemind {
			switch {
			case s.Grid:
				s.Grid = false
			case s.Day == 0:
				s.Day = 1
			case s.Day == 1:
				s.Day = 2
			default:
				s.Grid = true
			}
			return clampPast(s, now, loc)
		}
	case OpRDay:
		if s.Kind == KindOTRange {
			s.Day = 1 - s.Day
		}
		return s, false
	case OpNext:
		if s.Kind == KindOTRange && s.Phase < 2 {
			if s.Phase == 0 {
				s.End = wrap(s.Min + 60) // the end starts an hour after the start
			}
			s.Phase++
		}
		return s, false
	case OpBack:
		if s.Kind == KindOTRange && s.Phase > 0 {
			s.Phase--
		}
		return s, false
	}
	if len(str) < 2 {
		return s, false
	}
	body := str[1:]
	switch str[:1] {
	case opPlus, opMinus:
		n, err := strconv.Atoi(body)
		if err != nil {
			return s, false
		}
		if str[:1] == opMinus {
			n = -n
		}
		return step(s, n, now, loc)
	case opPreset:
		return preset(s, body, now, loc)
	case opGridPick:
		i, err := strconv.Atoi(body)
		if err != nil || s.Kind != KindRemind || i < 0 || i >= GridDays {
			return s, false
		}
		s.Day, s.Grid = i, false
		return clampPast(s, now, loc)
	}
	return s, false
}

func step(s State, n int, now time.Time, loc *time.Location) (State, bool) {
	switch ModeOf(s.Kind) {
	case ModeDuration:
		if s.Dur == DNDTomorrow {
			s.Dur = DNDMin
		}
		s.Dur = ClampDur(s.Kind, s.Dur+n)
		return s, false
	case ModeClock:
		s.Min = wrap(s.Min + n)
		return s, false
	case ModeDayClock:
		total := s.Day*minutesPerDay + s.Min + n
		day := floorDiv(total, minutesPerDay)
		s.Day, s.Min = day, total-day*minutesPerDay
		return clampPast(s, now, loc)
	case ModeRange:
		switch s.Phase {
		case 0:
			s.Min = wrap(s.Min + n)
		case 1:
			s.End = wrap(s.End + n)
		}
		return s, false
	}
	return s, false
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func preset(s State, body string, now time.Time, loc *time.Location) (State, bool) {
	switch ModeOf(s.Kind) {
	case ModeDuration:
		n, err := strconv.Atoi(body)
		if err != nil {
			return s, false
		}
		s.Dur = ClampDur(s.Kind, n)
	case ModeClock:
		n, err := strconv.Atoi(body)
		if err != nil || n < 0 || n >= minutesPerDay {
			return s, false
		}
		s.Min = n
	case ModeDayClock:
		d, m, ok := strings.Cut(body, ".")
		if !ok {
			return s, false
		}
		day, e1 := strconv.Atoi(d)
		min, e2 := strconv.Atoi(m)
		if e1 != nil || e2 != nil || day < 0 || day > MaxDay || min < 0 || min >= minutesPerDay {
			return s, false
		}
		s.Day, s.Min, s.Grid = day, min, false
		return clampPast(s, now, loc)
	case ModeRange:
		n, err := strconv.Atoi(body)
		if err != nil || n < 0 || n >= minutesPerDay {
			return s, false
		}
		if s.Phase == 0 {
			s.Min = n
		} else {
			s.End = n
		}
	}
	return s, false
}

// clampPast keeps a reminder out of the past: when the chosen time is not after now it
// becomes the first minute after now, and warn says so.
func clampPast(s State, now time.Time, loc *time.Location) (State, bool) {
	if s.Kind != KindRemind {
		return s, false
	}
	if s.Time(now, loc).After(now) {
		return s, false
	}
	first := now.Truncate(time.Minute).Add(time.Minute)
	s.Day, s.Min = daysFrom(now, loc, first), MinuteOfDay(first)
	return s, true
}

// RangeSpan is the length of a range, in minutes (an end at or before the start is
// the next day, as the overtime rules have it).
func (s State) RangeSpan() int {
	d := s.End - s.Min
	if d <= 0 {
		d += minutesPerDay
	}
	return d
}

// DurationUntil is when a duration ends, counted from now.
func DurationEnd(now time.Time, dur int) time.Time {
	return now.Add(time.Duration(dur) * time.Minute)
}
