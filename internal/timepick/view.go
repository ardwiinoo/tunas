package timepick

import (
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ardwiinoo/tunas/internal/bot"
)

// Hints are what Tunas already knows that makes good shortcuts: the next worklog
// slot and the work hours ("HH:MM", "" when unknown). There is no setting for them.
type Hints struct {
	Slots     []string // the worklog reminder times of the day
	WorkStart string
	WorkEnd   string
}

// ---- words ----

var weekdayShort = [...]string{"Min", "Sen", "Sel", "Rab", "Kam", "Jum", "Sab"}
var monthShort = [...]string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// DayName is the name of a day: "Hari ini", "Besok", "Lusa", or "Sab 6 Des".
func DayName(now time.Time, loc *time.Location, day int) string {
	switch day {
	case 0:
		return "Hari ini"
	case 1:
		return "Besok"
	case 2:
		return "Lusa"
	}
	return DayDate(now, loc, day)
}

// DayDate is a day written as short weekday and date: "Sab 6 Des".
func DayDate(now time.Time, loc *time.Location, day int) string {
	t := dayStart(now, loc, day)
	return fmt.Sprintf("%s %d %s", weekdayShort[t.Weekday()], t.Day(), monthShort[t.Month()-1])
}

// Clock writes a minute of the day as "09:30".
func Clock(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// ClockEmoji is the clock face for a minute of the day: the nearest of the 48 faces
// (on the hour and the half hour: 🕐 to 🕛 and 🕜 to 🕧).
func ClockEmoji(min int) string {
	half := (wrap(min) + 15) / 30 // 0..48, rounded to the nearest half hour
	h, odd := (half/2)%24, half%2
	h12 := h % 12
	if h12 == 0 {
		h12 = 12
	}
	base := rune(0x1F550) // 🕐 one o'clock .. 🕛 twelve
	if odd == 1 {
		base = 0x1F55C // 🕜 half past one .. 🕧 half past twelve
	}
	return string(base + rune(h12-1))
}

// Relative writes how far a time is, in Indonesian: "sekarang", "dalam 5 menit",
// "dalam 2 jam 10 menit", "dalam 1 hari 3 jam". d is counted in whole minutes.
func Relative(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m <= 0:
		return "sekarang"
	case m < 60:
		return fmt.Sprintf("dalam %d menit", m)
	case m < minutesPerDay:
		return "dalam " + parts(m/60, "jam", m%60, "menit")
	}
	return "dalam " + parts(m/minutesPerDay, "hari", (m%minutesPerDay)/60, "jam")
}

func parts(a int, ua string, b int, ub string) string {
	s := fmt.Sprintf("%d %s", a, ua)
	if b > 0 {
		s += fmt.Sprintf(" %d %s", b, ub)
	}
	return s
}

// DurText writes a duration in minutes: "25 menit", "1 jam", "1 jam 30 menit".
func DurText(min int) string {
	switch {
	case min < 60:
		return fmt.Sprintf("%d menit", min)
	case min%60 == 0:
		return fmt.Sprintf("%d jam", min/60)
	}
	return fmt.Sprintf("%d jam %d menit", min/60, min%60)
}

func esc(s string) string { return html.EscapeString(s) }

// ---- the message ----

// Context is what a view needs besides the state.
type Context struct {
	Now   time.Time
	Loc   *time.Location
	Hints Hints
	Text  string // the text of a reminder (/remind)
	Warn  string // a line of warning above the keys ("" = none)
	Extra string // another line under the preview (e.g. the times already set)
}

// maxShownText is how much of a reminder's text the preview shows.
const maxShownText = 120

// View builds the message of a state: the preview on top and the keys under it.
func View(s State, c Context) bot.Reply {
	now := c.Now.In(c.Loc)
	var head []string
	var rows [][]bot.Button
	data := func(op Op) string { return Encode(s, op) }
	btn := func(text string, op Op) bot.Button { return bot.Button{Text: text, Data: data(op)} }
	set := btn("✅ Set", OpSet)
	cancel := btn("✖", OpCancel)

	switch ModeOf(s.Kind) {
	case ModeDuration:
		head, rows = durationView(s, c, now, btn)
		rows = append(rows, []bot.Button{set, cancel})
	case ModeClock:
		head, rows = clockView(s, c, now, btn)
		rows = append(rows, []bot.Button{set, cancel})
	case ModeDayClock:
		head, rows = dayClockView(s, c, now, btn)
		if s.Grid {
			rows = append(rows, []bot.Button{cancel})
		} else {
			rows = append(rows, []bot.Button{btn("📅 Ganti hari", OpDay), set, cancel})
		}
	case ModeRange:
		head, rows = rangeView(s, c, now, btn)
	}
	if c.Extra != "" {
		head = append(head, esc(c.Extra))
	}
	if c.Warn != "" {
		head = append(head, "⚠️ "+esc(c.Warn))
	}
	return bot.Reply{HTML: true, Text: strings.Join(head, "\n"), Rows: rows, Throttle: true}
}

type btnFn func(text string, op Op) bot.Button

func stepRows(btn btnFn, unit1, unit2, unit3 int, hours bool) [][]bot.Button {
	lab := func(sign string, n int) string {
		if hours && n == 60 {
			return sign + "1 j"
		}
		return fmt.Sprintf("%s%d m", sign, n)
	}
	return [][]bot.Button{
		{btn(lab("−", unit3), Minus(unit3)), btn(lab("−", unit2), Minus(unit2)), btn(lab("−", unit1), Minus(unit1))},
		{btn(lab("+", unit1), Plus(unit1)), btn(lab("+", unit2), Plus(unit2)), btn(lab("+", unit3), Plus(unit3))},
	}
}

func row(bs ...bot.Button) []bot.Button { return bs }

func durationView(s State, c Context, now time.Time, btn btnFn) ([]string, [][]bot.Button) {
	var head []string
	var rows [][]bot.Button
	if s.Kind == KindFocus {
		head = []string{fmt.Sprintf("🎯 Fokus: %s", DurText(s.Dur)), "selesai pukul " + Clock(MinuteOfDay(DurationEnd(now, s.Dur)))}
		rows = append(rows,
			row(btn("⚡ 5 mnt", Preset(5)), btn("10 mnt", Preset(10)), btn("15 mnt", Preset(15))),
			row(btn("25 mnt", Preset(25)), btn("45 mnt", Preset(45)), btn("1 jam", Preset(60)), btn("2 jam", Preset(120))),
		)
	} else {
		if s.Dur == DNDTomorrow {
			head = []string{"🔕 Jangan ganggu: sampai besok pagi"}
		} else {
			head = []string{fmt.Sprintf("🔕 Jangan ganggu: %s", DurText(s.Dur)), "selesai pukul " + Clock(MinuteOfDay(DurationEnd(now, s.Dur)))}
		}
		rows = append(rows,
			row(btn("⚡ 15 mnt", Preset(15)), btn("30 mnt", Preset(30)), btn("1 jam", Preset(60)), btn("2 jam", Preset(120))),
			row(btn("🌅 Sampai besok", Preset(DNDTomorrow)), btn("🔔 Matikan", OpOff)),
		)
	}
	rows = append(rows, stepRows(btn, 1, 5, 15, false)...)
	return head, rows
}

// clockPresets are the shortcuts of a time of day, from what Tunas knows; the ones that
// are already past today are left out where they would be in the past.
func clockPresets(s State, c Context, now time.Time, btn btnFn, skipPast bool) []bot.Button {
	var out []bot.Button
	add := func(label string, min int) {
		if len(out) < 4 {
			out = append(out, btn(label, Preset(min)))
		}
	}
	add("Sekarang "+Clock(MinuteOfDay(RoundUp5(now))), MinuteOfDay(RoundUp5(now)))
	if m, ok := parseHM(c.Hints.WorkEnd); ok && (!skipPast || m > MinuteOfDay(now)) {
		add("🏠 "+Clock(m), m)
	}
	if m, ok := nextSlot(c.Hints.Slots, MinuteOfDay(now)); ok {
		add("🕑 "+Clock(m)+" worklog", m)
	}
	if m, ok := parseHM(c.Hints.WorkStart); ok {
		add("🌅 "+Clock(m), m)
	}
	return out
}

func clockView(s State, c Context, now time.Time, btn btnFn) ([]string, [][]bot.Button) {
	title := map[Kind]string{KindOTStart: "⏱ Lembur mulai", KindOTEnd: "⏹ Lembur selesai", KindJoke: "🃏 Candaan terjadwal"}[s.Kind]
	head := []string{fmt.Sprintf("%s %s: %s", ClockEmoji(s.Min), title, Clock(s.Min))}
	rows := [][]bot.Button{clockPresets(s, c, now, btn, false)}
	rows = append(rows, stepRows(btn, 5, 15, 60, true)...)
	return head, rows
}

func dayClockView(s State, c Context, now time.Time, btn btnFn) ([]string, [][]bot.Button) {
	at := s.Time(now, c.Loc)
	head := []string{fmt.Sprintf("%s Ingatkan: %s, %s", ClockEmoji(s.Min), DayName(now, c.Loc, s.Day), Clock(s.Min)),
		"    " + Relative(at.Truncate(time.Minute).Sub(now.Truncate(time.Minute)))}
	if c.Text != "" {
		head = append(head, "“"+esc(shorten(c.Text, maxShownText))+"”")
	}
	if s.Grid {
		var grid [][]bot.Button
		var cur []bot.Button
		for i := 0; i < GridDays; i++ {
			cur = append(cur, btn(DayDate(now, c.Loc, i), GridPick(i)))
			if len(cur) == 3 {
				grid, cur = append(grid, cur), nil
			}
		}
		if len(cur) > 0 {
			grid = append(grid, cur)
		}
		head = append(head, "Pilih hari. Tanggal yang lebih jauh: ketik /remind 2027-01-15 09:00 teks")
		return head, grid
	}
	var rows [][]bot.Button
	rel := func(label string, d time.Duration) bot.Button {
		t := now.Add(d).Truncate(time.Minute).Add(time.Minute)
		return btn(label, PresetDay(daysFrom(now, c.Loc, t), MinuteOfDay(t)))
	}
	rows = append(rows, row(rel("⚡ 10 mnt", 10*time.Minute), rel("30 mnt", 30*time.Minute), rel("1 jam", time.Hour)))
	var ctxRow []bot.Button
	today := MinuteOfDay(now)
	if m, ok := nextSlot(c.Hints.Slots, today); ok {
		ctxRow = append(ctxRow, btn("🕑 "+Clock(m)+" worklog", PresetDay(0, m)))
	}
	if m, ok := parseHM(c.Hints.WorkEnd); ok && m > today {
		ctxRow = append(ctxRow, btn("🏠 "+Clock(m), PresetDay(0, m)))
	}
	if m, ok := parseHM(c.Hints.WorkStart); ok {
		ctxRow = append(ctxRow, btn("🌅 Besok "+Clock(m), PresetDay(1, m)))
	}
	if len(ctxRow) > 0 {
		rows = append(rows, ctxRow)
	}
	rows = append(rows, stepRows(btn, 5, 15, 60, true)...)
	return head, rows
}

func rangeView(s State, c Context, now time.Time, btn btnFn) ([]string, [][]bot.Button) {
	span := s.RangeSpan()
	day := "hari ini"
	if s.Day == 1 {
		day = "kemarin"
	}
	var head []string
	var rows [][]bot.Button
	set := btn("✅ Set", OpSet)
	cancel := btn("✖", OpCancel)
	switch s.Phase {
	case 0:
		head = []string{fmt.Sprintf("%s Lembur: mulai %s", ClockEmoji(s.Min), Clock(s.Min)), "pilih jam MULAI"}
		rows = append(rows, clockPresets(s, c, now, btn, false))
		rows = append(rows, stepRows(btn, 5, 15, 60, true)...)
		rows = append(rows, row(btn("➡ Lanjut", OpNext), cancel))
	case 1:
		head = []string{fmt.Sprintf("%s Lembur: %s sampai %s (%s)", ClockEmoji(s.End), Clock(s.Min), Clock(s.End), DurText(span)), "pilih jam SELESAI"}
		var pr []bot.Button
		for _, h := range []int{1, 2, 3} {
			pr = append(pr, btn(fmt.Sprintf("+%d jam", h), Preset(wrap(s.Min+h*60))))
		}
		rows = append(rows, pr)
		rows = append(rows, stepRows(btn, 5, 15, 60, true)...)
		rows = append(rows, row(btn("⬅ Kembali", OpBack), btn("➡ Lanjut", OpNext), cancel))
	default:
		head = []string{fmt.Sprintf("%s Lembur: %s sampai %s (%s), %s", ClockEmoji(s.End), Clock(s.Min), Clock(s.End), DurText(span), day), "pilih harinya"}
		toggle := btn("📅 Kemarin", OpRDay)
		if s.Day == 1 {
			toggle = btn("📅 Hari ini", OpRDay)
		}
		rows = append(rows, row(toggle))
		rows = append(rows, row(btn("⬅ Kembali", OpBack), set, cancel))
	}
	return head, rows
}

func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n])) + "…"
}

func parseHM(s string) (int, bool) {
	var h, m int
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	if _, err := fmt.Sscanf(s, "%2d:%2d", &h, &m); err != nil || h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// nextSlot is the first worklog slot after the minute now.
func nextSlot(slots []string, now int) (int, bool) {
	best, found := 0, false
	for _, sl := range slots {
		if m, ok := parseHM(sl); ok && m > now && (!found || m < best) {
			best, found = m, true
		}
	}
	return best, found
}

// ---- the final text ----

// Describe writes what a state stands for in one line (the confirmation).
func Describe(s State, now time.Time, loc *time.Location) string {
	switch ModeOf(s.Kind) {
	case ModeDuration:
		if s.Dur == DNDTomorrow {
			return "sampai besok pagi"
		}
		return DurText(s.Dur)
	case ModeClock:
		return Clock(s.Min)
	case ModeDayClock:
		return DayName(now, loc, s.Day) + ", " + Clock(s.Min)
	case ModeRange:
		return Clock(s.Min) + "–" + Clock(s.End)
	}
	return ""
}
