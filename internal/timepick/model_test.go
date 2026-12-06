package timepick

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/reminders"
)

var allKinds = []Kind{KindRemind, KindDND, KindFocus, KindOTStart, KindOTEnd, KindOTRange, KindJoke}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("no tzdata for %s: %v", name, err)
	}
	return loc
}

// ---- the state in the data of a button ----

func randState(r *rand.Rand, k Kind) State {
	s := State{Kind: k, PID: fmt.Sprintf("%08x", r.Uint32())}
	switch ModeOf(k) {
	case ModeDuration:
		s.Dur = 1 + r.IntN(DNDMax)
		if k == KindFocus {
			s.Dur = FocusMin + r.IntN(FocusMax-FocusMin+1)
		}
		if k == KindDND && r.IntN(5) == 0 {
			s.Dur = DNDTomorrow
		}
	case ModeClock:
		s.Min = r.IntN(minutesPerDay)
	case ModeDayClock:
		s.Day, s.Min, s.Grid = r.IntN(GridDays), r.IntN(minutesPerDay), r.IntN(2) == 0
	case ModeRange:
		s.Phase, s.Day, s.Min, s.End = r.IntN(3), r.IntN(2), r.IntN(minutesPerDay), r.IntN(minutesPerDay)
	}
	return s
}

func allOps() []Op {
	ops := []Op{OpSet, OpCancel, OpDay, OpNext, OpBack, OpRDay, OpOff, Plus(1), Plus(5), Plus(15), Plus(60), Minus(1), Minus(5), Minus(15), Minus(60),
		Preset(5), Preset(120), Preset(720), Preset(DNDTomorrow), Preset(1439), PresetDay(0, 0), PresetDay(6, 1439), GridPick(0), GridPick(6)}
	return ops
}

func TestStateRoundTripsInAtMost64Bytes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 20000; i++ {
		k := allKinds[r.IntN(len(allKinds))]
		s := randState(r, k)
		for _, op := range allOps() {
			data := Encode(s, op)
			if len(data) > 64 {
				t.Fatalf("%q is %d bytes", data, len(data))
			}
			got, gotOp, ok := Decode(data)
			if !ok || got != s || gotOp != op {
				t.Fatalf("%+v %s -> %q -> %+v %s %v", s, op, data, got, gotOp, ok)
			}
		}
	}
	// the longest cases
	worst := State{Kind: KindOTRange, PID: "abcdef12", Phase: 2, Day: 1, Min: 1439, End: 1439}
	if d := Encode(worst, PresetDay(6, 1439)); len(d) > 64 {
		t.Fatalf("%q is %d bytes", d, len(d))
	}
	// bare buttons
	if s, op, ok := Decode("tp:lbr:::go"); !ok || s.Kind != KindOTRange || op != OpGo {
		t.Fatalf("the button of the overtime summary: %v %v %v", s, op, ok)
	}
	if s, op, ok := Decode(EncodeBare(KindFocus, "abcdef12", OpUndo)); !ok || s.PID != "abcdef12" || op != OpUndo {
		t.Fatalf("undo: %+v %v %v", s, op, ok)
	}
}

func TestDecodeRejectsWhatIsNotAState(t *testing.T) {
	for _, bad := range []string{
		"", "tp", "tp:", "xx:rem:abcdef12:h0.0:ok", "tp:rem", "tp:rem:abcdef12:h0.0", "tp:rem:abcdef12:h0.0:ok:extra",
		"tp:zzz:abcdef12:h0.0:ok", "tp:rem:ABCDEF12:h0.0:ok", "tp:rem:abcdef1:h0.0:ok", "tp:rem:abcdef123:h0.0:ok", "tp:rem:abcdefgh:h0.0:ok",
		"tp:rem:abcdef12:h7.0:ok", "tp:rem:abcdef12:h-1.0:ok", "tp:rem:abcdef12:h0.1440:ok", "tp:rem:abcdef12:h0.-5:ok", "tp:rem:abcdef12:h0:ok",
		"tp:rem:abcdef12:h0.0x:ok", "tp:rem:abcdef12:h00.0:ok", "tp:rem:abcdef12:h0.00:ok", "tp:rem:abcdef12:m5:ok", "tp:rem:abcdef12:d5:ok",
		"tp:fok:abcdef12:d0:ok", "tp:fok:abcdef12:d721:ok", "tp:fok:abcdef12:d-1:ok", "tp:dnd:abcdef12:d-2:ok", "tp:dnd:abcdef12:d1.5:ok",
		"tp:lms:abcdef12:m1440:ok", "tp:lms:abcdef12:m-1:ok", "tp:lms:abcdef12:m01:ok", "tp:lms:abcdef12:h0.0:ok",
		"tp:lbr:abcdef12:r301.0.0:ok", "tp:lbr:abcdef12:r0x.0.0:ok", "tp:lbr:abcdef12:r00.1440.0:ok", "tp:lbr:abcdef12:r00.0:ok", "tp:lbr:abcdef12:r30.0.0:ok",
		"tp:rem:abcdef12:h0.0:zz", "tp:rem:abcdef12:h0.0:p", "tp:rem:abcdef12:h0.0:p-5", "tp:rem:abcdef12:h0.0:p99999", "tp:rem:abcdef12:h0.0:t7.0",
		"tp:rem:abcdef12:h0.0:t0.1440", "tp:rem:abcdef12:h0.0:g", "tp:rem:abcdef12:h0.0:" + strings.Repeat("9", 30), "tp:rem:abcdef12:h0.0:OK",
		"tp:rem:abcdef12::ok", // no state is only for go and undo
		"tp:rem:" + strings.Repeat("a", 80) + ":h0.0:ok",
	} {
		if s, op, ok := Decode(bad); ok {
			t.Errorf("Decode(%q) = %+v %s, accepted", bad, s, op)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range []string{"", "tp:rem:abcdef12:h0.0:ok", "tp:lbr:::go", "tp:", "tp:::::", "tp:dnd:abcdef12:d-1:t-1", "\x00", "tp:lbr:abcdef12:r301.1.2:ok"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data string) {
		s, op, ok := Decode(data)
		if !ok {
			return
		}
		// whatever is accepted is valid: it encodes back to the same state and fits
		if s.Kind == "" || ModeOf(s.Kind) < 0 {
			t.Fatalf("a kind that does not exist: %q", data)
		}
		if again := Encode(s, op); len(again) > 64 {
			t.Fatalf("%q encodes to %d bytes", data, len(again))
		}
		now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
		Next(s, op, now, time.UTC) // must not panic
	})
}

// ---- the operations ----

var base = time.Date(2026, 12, 6, 10, 0, 30, 0, time.UTC) // a Sunday, 10:00:30

func TestClockWrapsAroundMidnight(t *testing.T) {
	s := State{Kind: KindOTStart, Min: 23*60 + 55}
	n, _ := Next(s, Plus(5), base, time.UTC)
	if n.Min != 0 {
		t.Fatalf("23:55 + 5 = %d", n.Min)
	}
	n, _ = Next(State{Kind: KindOTStart, Min: 0}, Minus(5), base, time.UTC)
	if n.Min != 23*60+55 {
		t.Fatalf("00:00 - 5 = %d", n.Min)
	}
	n, _ = Next(State{Kind: KindJoke, Min: 30}, Minus(60), base, time.UTC)
	if n.Min != 23*60+30 {
		t.Fatalf("00:30 - 1 h = %d", n.Min)
	}
	n, _ = Next(State{Kind: KindJoke, Min: 23*60 + 30}, Plus(60), base, time.UTC)
	if n.Min != 30 {
		t.Fatalf("23:30 + 1 h = %d", n.Min)
	}
}

func TestDurationLimits(t *testing.T) {
	for _, tt := range []struct {
		k    Kind
		from int
		op   Op
		want int
	}{
		{KindFocus, 5, Minus(1), 5}, {KindFocus, 5, Minus(15), 5}, {KindFocus, 120, Plus(1), 120}, {KindFocus, 118, Plus(15), 120},
		{KindFocus, 25, Plus(5), 30}, {KindFocus, 25, Minus(15), 10}, {KindFocus, 25, Preset(1000), 120}, {KindFocus, 25, Preset(1), 5},
		{KindDND, 5, Minus(5), 5}, {KindDND, 720, Plus(1), 720}, {KindDND, 710, Plus(15), 720}, {KindDND, 30, Preset(DNDTomorrow), DNDTomorrow},
		{KindDND, DNDTomorrow, Plus(5), 10}, {KindDND, DNDTomorrow, Minus(1), 5}, {KindDND, 30, Preset(15), 15},
	} {
		n, warn := Next(State{Kind: tt.k, Dur: tt.from}, tt.op, base, time.UTC)
		if n.Dur != tt.want || warn {
			t.Errorf("%s %d %s = %d (warn %v), want %d", tt.k, tt.from, tt.op, n.Dur, warn, tt.want)
		}
	}
	// focus has no "until tomorrow"
	if _, _, ok := Decode("tp:fok:abcdef12:d-1:ok"); ok {
		t.Error("a focus until tomorrow")
	}
	if ClampDur(KindFocus, DNDTomorrow) != FocusMin {
		t.Error("clamp of -1 for focus")
	}
}

func TestReminderStepsCrossMidnightAndNeverGoIntoThePast(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 6, 23, 50, 10, 0, loc)
	s := State{Kind: KindRemind, Day: 0, Min: 23*60 + 55}
	n, warn := Next(s, Plus(5), now, loc)
	if n.Day != 1 || n.Min != 0 || warn {
		t.Fatalf("23:55 + 5 = day %d min %d", n.Day, n.Min)
	}
	n, _ = Next(n, Plus(60), now, loc)
	if n.Day != 1 || n.Min != 60 {
		t.Fatalf("+1 h = day %d min %d", n.Day, n.Min)
	}
	// stepping back over midnight to the day before
	n, _ = Next(State{Kind: KindRemind, Day: 2, Min: 10}, Minus(15), now, loc)
	if n.Day != 1 || n.Min != minutesPerDay-5 {
		t.Fatalf("day 2 00:10 - 15 = day %d min %d", n.Day, n.Min)
	}
	// into the past: it stops at the first minute after now and warns
	now = time.Date(2026, 12, 6, 10, 0, 30, 0, loc)
	n, warn = Next(State{Kind: KindRemind, Day: 0, Min: 10*60 + 5}, Minus(15), now, loc)
	if !warn || n.Day != 0 || n.Min != 10*60+1 || !n.Time(now, loc).After(now) {
		t.Fatalf("into the past: %+v warn %v", n, warn)
	}
	n, warn = Next(State{Kind: KindRemind, Day: 0, Min: 10*60 + 1}, Minus(60), now, loc)
	if !warn || n.Min != 10*60+1 {
		t.Fatalf("again: %+v warn %v", n, warn)
	}
	// from day 1 back to day 0 before now
	n, warn = Next(State{Kind: KindRemind, Day: 1, Min: 8 * 60}, Preset(0), now, loc)
	_ = n
	n, warn = Next(State{Kind: KindRemind, Day: 1, Min: 8 * 60}, PresetDay(0, 8*60), now, loc)
	if !warn || n.Time(now, loc).Before(now) {
		t.Fatalf("a preset in the past: %+v %v", n, warn)
	}
	// near midnight "now+1 minute" can be the next day
	late := time.Date(2026, 12, 6, 23, 59, 30, 0, loc)
	n, warn = Next(State{Kind: KindRemind, Day: 0, Min: 23*60 + 59}, Minus(5), late, loc)
	if !warn || n.Day != 1 || n.Min != 0 {
		t.Fatalf("at 23:59:30: %+v %v", n, warn)
	}
}

func TestTheDayCycleAndTheGrid(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	s := State{Kind: KindRemind, Day: 0, Min: 12 * 60}
	var seq []string
	for i := 0; i < 5; i++ {
		s, _ = Next(s, OpDay, now, time.UTC)
		seq = append(seq, fmt.Sprintf("%d%v", s.Day, s.Grid))
	}
	if got := strings.Join(seq, " "); got != "1false 2false 2true 2false 2true" {
		t.Fatalf("cycle = %s", got)
	}
	// picking a day of the grid
	s = State{Kind: KindRemind, Day: 2, Min: 12 * 60, Grid: true}
	n, _ := Next(s, GridPick(5), now, time.UTC)
	if n.Day != 5 || n.Grid || n.Min != 12*60 {
		t.Fatalf("grid pick = %+v", n)
	}
	// today with a time that has passed: stopped at now+1 minute
	n, warn := Next(State{Kind: KindRemind, Day: 1, Min: 9 * 60}, OpDay, now, time.UTC)
	_ = n
	n, warn = Next(State{Kind: KindRemind, Day: 2, Min: 9 * 60, Grid: true}, GridPick(0), now, time.UTC)
	if !warn || n.Day != 0 || n.Min != 10*60+1 {
		t.Fatalf("today at 09:00: %+v %v", n, warn)
	}
	// the other modes ignore the day operations
	other, _ := Next(State{Kind: KindFocus, Dur: 25}, OpDay, now, time.UTC)
	if other.Dur != 25 {
		t.Fatal("a focus changed day")
	}
}

func TestRangeSteps(t *testing.T) {
	now := time.Date(2026, 12, 6, 17, 3, 0, 0, time.UTC)
	s := Initial(KindOTRange, "abcdef12", now, time.UTC, Hints{})
	if s.Phase != 0 || s.Min != 17*60+5 || s.End != 18*60+5 {
		t.Fatalf("initial = %+v", s)
	}
	s, _ = Next(s, Preset(19*60), now, time.UTC)
	s, _ = Next(s, OpNext, now, time.UTC)
	if s.Phase != 1 {
		t.Fatalf("phase %d", s.Phase)
	}
	s, _ = Next(s, Plus(60), now, time.UTC) // the end moves, the start stays
	if s.Min != 19*60 || s.End != 21*60 {   // the end began an hour after the start (20:00), then +1 h
		t.Fatalf("after +1 h: %+v", s)
	}
	s, _ = Next(s, Preset(wrap(s.Min+3*60)), now, time.UTC)
	if s.End != 22*60 || s.RangeSpan() != 180 {
		t.Fatalf("a preset of +3 h: %+v span %d", s, s.RangeSpan())
	}
	// past midnight: 23:30 to 00:30 is an hour
	s = State{Kind: KindOTRange, Phase: 1, Min: 23*60 + 30, End: 30}
	if s.RangeSpan() != 60 {
		t.Fatalf("span over midnight = %d", s.RangeSpan())
	}
	if (State{Kind: KindOTRange, Min: 600, End: 600}).RangeSpan() != 24*60 {
		t.Fatal("the same time twice is a whole day (the service refuses it)")
	}
	s, _ = Next(s, OpNext, now, time.UTC)
	if s.Phase != 2 {
		t.Fatal("next to the day")
	}
	s, _ = Next(s, OpNext, now, time.UTC)
	if s.Phase != 2 {
		t.Fatal("past the last step")
	}
	s, _ = Next(s, OpRDay, now, time.UTC)
	if s.Day != 1 {
		t.Fatal("yesterday")
	}
	s, _ = Next(s, OpRDay, now, time.UTC)
	if s.Day != 0 {
		t.Fatal("today again")
	}
	s, _ = Next(s, OpBack, now, time.UTC)
	s, _ = Next(s, OpBack, now, time.UTC)
	s, _ = Next(s, OpBack, now, time.UTC)
	if s.Phase != 0 {
		t.Fatal("back to the start")
	}
}

func TestRoundUp5(t *testing.T) {
	for in, want := range map[string]string{"10:00:00": "10:05", "10:00:30": "10:05", "10:04:59": "10:05", "10:05:00": "10:10", "10:59:59": "11:00", "23:58:00": "00:00"} {
		tm, _ := time.Parse("15:04:05", in)
		got := RoundUp5(tm).Format("15:04")
		if got != want {
			t.Errorf("RoundUp5(%s) = %s, want %s", in, got, want)
		}
	}
}

// ---- words ----

func TestClockEmojiForAll48HalfHours(t *testing.T) {
	// 🕐 is one o'clock (U+1F550) up to 🕛 twelve; 🕜 is half past one (U+1F55C) up to 🕧 half past twelve
	seen := map[string]int{}
	for half := 0; half < 48; half++ {
		min := half * 30
		h12 := (half / 2) % 12
		if h12 == 0 {
			h12 = 12
		}
		want := string(rune(0x1F550 + h12 - 1))
		if half%2 == 1 {
			want = string(rune(0x1F55C + h12 - 1))
		}
		if got := ClockEmoji(min); got != want {
			t.Errorf("%s -> %s, want %s", Clock(min), got, want)
		}
		seen[ClockEmoji(min)]++
	}
	if len(seen) != 24 {
		t.Errorf("%d faces, want 24 (12 hours and 12 half hours)", len(seen))
	}
	for face, n := range seen {
		if n != 2 {
			t.Errorf("%s used %d times", face, n)
		}
	}
	// the nearest half hour
	for min, want := range map[int]string{0: "🕛", 14: "🕛", 15: "🕧", 44: "🕧", 45: "🕐", 59: "🕐", 12*60 + 20: "🕧", 23*60 + 50: "🕛", minutesPerDay: "🕛"} {
		if got := ClockEmoji(min); got != want {
			t.Errorf("%s -> %s, want %s", Clock(wrap(min)), got, want)
		}
	}
	if ClockEmoji(9*60) != "🕘" || ClockEmoji(9*60+30) != "🕤" || ClockEmoji(15*60) != "🕒" {
		t.Error("spot checks")
	}
}

func TestRelative(t *testing.T) {
	m := func(n int) time.Duration { return time.Duration(n) * time.Minute }
	for _, tt := range []struct {
		d    time.Duration
		want string
	}{
		{0, "sekarang"}, {-5 * time.Minute, "sekarang"}, {30 * time.Second, "sekarang"}, {m(1), "dalam 1 menit"}, {m(5), "dalam 5 menit"}, {m(59), "dalam 59 menit"},
		{m(60), "dalam 1 jam"}, {m(61), "dalam 1 jam 1 menit"}, {m(130), "dalam 2 jam 10 menit"}, {m(11*60 + 42), "dalam 11 jam 42 menit"},
		{m(23*60 + 59), "dalam 23 jam 59 menit"}, {m(24 * 60), "dalam 1 hari"}, {m(24*60 + 90), "dalam 1 hari 1 jam"}, {m(3*24*60 + 5*60), "dalam 3 hari 5 jam"},
	} {
		if got := Relative(tt.d); got != tt.want {
			t.Errorf("Relative(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
	for min, want := range map[int]string{5: "5 menit", 60: "1 jam", 90: "1 jam 30 menit", 120: "2 jam"} {
		if got := DurText(min); got != want {
			t.Errorf("DurText(%d) = %q", min, got)
		}
	}
}

func TestDayNames(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC) // a Sunday
	for day, want := range map[int]string{0: "Hari ini", 1: "Besok", 2: "Lusa", 3: "Rab 9 Des", 6: "Sab 12 Des"} {
		if got := DayName(now, time.UTC, day); got != want {
			t.Errorf("day %d = %q, want %q", day, got, want)
		}
	}
	if got := DayDate(now, time.UTC, 0); got != "Min 6 Des" {
		t.Errorf("DayDate = %q", got)
	}
	if got := DayDate(time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC), time.UTC, 3); got != "Jum 1 Jan" {
		t.Errorf("across the year = %q", got)
	}
}

// ---- the property: what is previewed is what the typed parser reads ----

func TestCanonicalStringParsesToTheInstantThatWasPreviewed(t *testing.T) {
	zones := []string{"UTC", "Asia/Jakarta", "America/New_York", "Europe/London", "Australia/Lord_Howe", "Pacific/Auckland", "Asia/Kolkata", "America/Sao_Paulo"}
	r := rand.New(rand.NewPCG(7, 8))
	// clocks near a daylight saving change, near midnight, and an ordinary one
	clocks := []time.Time{
		time.Date(2026, 3, 8, 1, 30, 0, 0, time.UTC),   // New York spring forward day
		time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC),  // New York fall back day
		time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC),  // London
		time.Date(2026, 10, 4, 14, 30, 0, 0, time.UTC), // Lord Howe (30 minute change)
		time.Date(2026, 12, 6, 16, 59, 30, 0, time.UTC),
		time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC),
		time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
	}
	checked := 0
	for _, name := range zones {
		loc := zone(t, name)
		for _, c := range clocks {
			now := c.In(loc)
			for i := 0; i < 400; i++ {
				s := State{Kind: KindRemind, PID: "abcdef12", Day: r.IntN(GridDays), Min: r.IntN(minutesPerDay)}
				s, _ = clampPast(s, now, loc)
				// a few random steps, each must keep the state valid and in the future
				for j := 0; j < 4; j++ {
					ops := allOps()
					s, _ = Next(s, ops[r.IntN(len(ops))], now, loc)
				}
				at := s.Time(now, loc)
				if !at.After(now) {
					t.Fatalf("%s %v: %+v is not after now (%v)", name, c, s, at)
				}
				canon := fmt.Sprintf("%s %02d:%02d teks", at.Format("2006-01-02"), at.Hour(), at.Minute())
				p, err := reminders.Parse(canon, now, loc)
				if err != nil {
					t.Fatalf("%s %v: %q does not parse: %v (state %+v)", name, c, canon, err, s)
				}
				if !p.At.Equal(at) {
					t.Fatalf("%s %v: %q parses to %v, previewed %v", name, c, canon, p.At, at)
				}
				if !p.At.After(now) {
					t.Fatalf("a reminder in the past: %v", p.At)
				}
				checked++
			}
		}
	}
	t.Logf("%d states checked", checked)
}

func TestNextNeverBreaksAState(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	loc := time.UTC
	now := time.Date(2026, 12, 6, 10, 0, 30, 0, loc)
	for i := 0; i < 20000; i++ {
		k := allKinds[r.IntN(len(allKinds))]
		s := randState(r, k)
		if k == KindRemind {
			s, _ = clampPast(s, now, loc) // a reminder state is never in the past when it is shown
		}
		op := allOps()[r.IntN(len(allOps()))]
		n, _ := Next(s, op, now, loc)
		if _, _, ok := Decode(Encode(n, OpSet)); !ok {
			t.Fatalf("%+v %s gave %+v which is not a valid state", s, op, n)
		}
		if k == KindRemind && !n.Time(now, loc).After(now) && !(s.Day < 0) {
			// a state that was not clamped may be in the past only if no op touched the time
			if op != OpSet && op != OpCancel && op != OpOff && op != OpNext && op != OpBack && op != OpRDay {
				t.Fatalf("%+v %s -> %+v is in the past", s, op, n)
			}
		}
	}
}
