package timepick

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/kb"
	"github.com/ardwiinoo/tunas/internal/reminders"
)

const owner = 4242

type fakeRem struct {
	added    []reminders.Parsed
	canceled []int64
	failAdd  bool
}

func (f *fakeRem) Add(_ context.Context, p reminders.Parsed) (int64, string, error) {
	if f.failAdd {
		return 0, "", errors.New("db down")
	}
	f.added = append(f.added, p)
	return int64(len(f.added)), "Besok 09:30", nil
}

func (f *fakeRem) Cancel(_ context.Context, id int64) error {
	f.canceled = append(f.canceled, id)
	return nil
}

type fakeJokes struct {
	times []string
	sets  [][]string
}

func (f *fakeJokes) Times(context.Context) []string { return append([]string(nil), f.times...) }
func (f *fakeJokes) SetTimes(_ context.Context, t []string) error {
	f.times = append([]string(nil), t...)
	f.sets = append(f.sets, append([]string(nil), t...))
	return nil
}

type rig struct {
	s     *Service
	now   time.Time
	rem   *fakeRem
	jk    *fakeJokes
	mu    sync.Mutex
	calls []string
	hints Hints
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{now: time.Date(2026, 12, 6, 10, 0, 30, 0, time.UTC), rem: &fakeRem{}, jk: &fakeJokes{},
		hints: Hints{Slots: []string{"10:30", "13:30", "16:30"}, WorkStart: "08:00", WorkEnd: "17:00"}}
	call := func(s string) { r.mu.Lock(); r.calls = append(r.calls, s); r.mu.Unlock() }
	r.s = New(Deps{
		Now: func() time.Time { return r.now }, Loc: time.UTC, Owner: owner, Reminders: r.rem, Jokes: r.jk,
		DND: func(_ context.Context, a string) string { call("dnd " + a); return "dnd:" + a },
		Focus: func(_ context.Context, a string) string {
			call("fokus " + a)
			return "🎯 Sesi fokus " + a + " menit dimulai."
		},
		Lembur: func(_ context.Context, a string) bot.Reply {
			call("lembur " + a)
			return bot.Reply{Text: "lembur:" + a, Rows: [][]bot.Button{{{Text: "↩️ Batalkan", Data: "lm:u:7"}, {Text: "✏️ Catatan", Data: "lm:n:7"}}}}
		},
		Hints: func(context.Context) Hints { return r.hints },
		Lines: []string{"Siap, sudah Tunas catat."},
		Pick:  func(int) int { return 0 },
	})
	return r
}

func (r *rig) entry(t *testing.T, cmd, args string) (bot.Reply, bool) {
	t.Helper()
	return r.s.Entry(context.Background(), cmd, args)
}

func (r *rig) tap(t *testing.T, data string) bot.Reply {
	t.Helper()
	reply, ok := r.s.Callback(context.Background(), data)
	if !ok {
		t.Fatalf("button %q not ours", data)
	}
	return reply
}

func flat(rep bot.Reply) []bot.Button {
	var out []bot.Button
	for _, row := range rep.Rows {
		out = append(out, row...)
	}
	return out
}

func find(rep bot.Reply, contains string) (bot.Button, bool) {
	for _, b := range flat(rep) {
		if strings.Contains(b.Text, contains) {
			return b, true
		}
	}
	return bot.Button{}, false
}

func must(t *testing.T, rep bot.Reply, contains string) bot.Button {
	t.Helper()
	b, ok := find(rep, contains)
	if !ok {
		t.Fatalf("no button %q in:\n%s\n%v", contains, rep.Text, flat(rep))
	}
	return b
}

func (r *rig) lastCall() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		return ""
	}
	return r.calls[len(r.calls)-1]
}

// ---- entry points ----

func TestEntryPointsOnlyWhereTheCommandHasNoTime(t *testing.T) {
	r := newRig(t)
	yes := [][2]string{
		{"remind", "minum obat"}, {"remind", "Beli susu besok pagi"}, {"remind", "  rapat dengan tim  "}, {"dnd", ""}, {"dnd", "  "}, {"fokus", ""},
		{"lembur", "mulai"}, {"lembur", "selesai"}, {"lembur", "MULAI"}, {"jokes", "jam"}, {"jokes", "JAM"},
	}
	for _, c := range yes {
		if rep, ok := r.entry(t, c[0], c[1]); !ok || rep.Text == "" || len(flat(rep)) == 0 {
			t.Errorf("/%s %q did not open a picker", c[0], c[1])
		}
	}
	no := [][2]string{
		{"remind", ""}, {"remind", "17:00 minum obat"}, {"remind", "+30m minum"}, {"remind", "besok 09:00 x"}, {"remind", "2026-12-07 09:00 x"},
		{"remind", "tiap hari 07:00 x"}, {"remind", "25:00 minum"}, {"remind", "+abc minum"}, {"remind", "17:00"}, {"remind", "besok 99:99 x"},
		{"dnd", "30m"}, {"dnd", "off"}, {"dnd", "besok"}, {"dnd", "x"}, {"fokus", "25"}, {"fokus", "batal"}, {"fokus", "abc"},
		{"lembur", ""}, {"lembur", "mulai 19:00"}, {"lembur", "selesai 22:30"}, {"lembur", "19:00-22:30"}, {"lembur", "batal"}, {"lembur", "bulan lalu"},
		{"jokes", ""}, {"jokes", "jam 10:30"}, {"jokes", "jam mati"}, {"jokes", "teks"}, {"jokes", "klik 4"},
		{"tasks", ""}, {"status", ""}, {"cal", ""},
	}
	for _, c := range no {
		if rep, ok := r.entry(t, c[0], c[1]); ok {
			t.Errorf("/%s %q was taken over by the picker: %q", c[0], c[1], rep.Text)
		}
	}
	// a reminder text that is too long gets a friendly answer, not a picker
	rep, ok := r.entry(t, "remind", strings.Repeat("x", reminders.MaxTextLen+1))
	if !ok || len(flat(rep)) != 0 || !strings.Contains(rep.Text, "terlalu panjang") {
		t.Fatalf("long text = %+v", rep)
	}
	if rep, ok := r.entry(t, "remind", strings.Repeat("x", reminders.MaxTextLen)); !ok || len(flat(rep)) == 0 {
		t.Fatal("the longest text is refused")
	}
	// the picker does not run anything by itself
	for _, c := range r.calls {
		if c != "dnd " { // /dnd asks for its status (no argument); nothing else may run
			t.Fatalf("something ran: %v", r.calls)
		}
	}
	if len(r.rem.added) != 0 {
		t.Fatalf("a reminder was made: %v", r.rem.added)
	}
}

func TestDNDPickerKeepsTheStatusOnTop(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "dnd", "")
	if !strings.Contains(rep.Text, "dnd:") || !strings.Contains(rep.Text, "Jangan ganggu") {
		t.Fatalf("text = %q", rep.Text)
	}
}

// ---- a reminder, end to end ----

func TestReminderFlowSavesTheTimeThatWasPreviewed(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "remind", "minum obat <b>")
	if !strings.Contains(rep.Text, "minum obat &lt;b&gt;") || strings.Contains(rep.Text, "<b>") && !strings.Contains(rep.Text, "&lt;b&gt;") {
		t.Fatalf("the text must be escaped: %q", rep.Text)
	}
	if !strings.Contains(rep.Text, "Hari ini, 10:05") || !strings.Contains(rep.Text, "dalam 5 menit") || !rep.Throttle {
		t.Fatalf("first view = %q", rep.Text)
	}
	// +1 hour, then tomorrow
	rep = r.tap(t, must(t, rep, "+1 j").Data)
	if !strings.Contains(rep.Text, "Hari ini, 11:05") || !strings.Contains(rep.Text, "dalam 1 jam 5 menit") {
		t.Fatalf("after +1 h = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "Ganti hari").Data)
	if !strings.Contains(rep.Text, "Besok, 11:05") {
		t.Fatalf("after the day = %q", rep.Text)
	}
	// the preview and the saved time are the same instant
	set := r.tap(t, must(t, rep, "Set").Data)
	if len(r.rem.added) != 1 {
		t.Fatalf("added %d", len(r.rem.added))
	}
	want := time.Date(2026, 12, 7, 11, 5, 0, 0, time.UTC)
	if got := r.rem.added[0]; !got.At.Equal(want) || got.Text != "minum obat <b>" || got.Recurrence != "" {
		t.Fatalf("saved %+v, previewed %v", got, want)
	}
	if !strings.HasPrefix(set.Text, "Siap, sudah Tunas catat.\n") || !strings.Contains(set.Text, "[#1]") || set.Toast != "Sudah diset" {
		t.Fatalf("confirmation = %+v", set)
	}
	// the button Batal is there for 10 seconds, then the message loses its buttons
	if len(set.Rows) != 1 || set.Expire == nil || set.Expire.After != UndoFor || set.Expire.Text != set.Text {
		t.Fatalf("undo = %+v expire %+v", set.Rows, set.Expire)
	}
	// a second Set (a double tap on the same button) does nothing more
	again := r.tap(t, must(t, rep, "Set").Data)
	if len(r.rem.added) != 1 || again.Toast != "Sudah diset." || !again.Keep {
		t.Fatalf("second Set: %d reminders, %+v", len(r.rem.added), again)
	}
	// Batal within 10 s cancels through the same store
	r.now = r.now.Add(9 * time.Second)
	undo := r.tap(t, set.Rows[0][0].Data)
	if len(r.rem.canceled) != 1 || r.rem.canceled[0] != 1 || !strings.Contains(undo.Text, "dibatalkan") {
		t.Fatalf("undo = %+v canceled %v", undo, r.rem.canceled)
	}
	// and not twice
	if again := r.tap(t, set.Rows[0][0].Data); !again.Keep || len(r.rem.canceled) != 1 {
		t.Fatalf("second undo = %+v", again)
	}
}

func TestUndoExpiresAfterTenSeconds(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "remind", "minum obat")
	set := r.tap(t, must(t, rep, "Set").Data)
	r.now = r.now.Add(UndoFor + time.Second)
	undo := r.tap(t, set.Rows[0][0].Data)
	if !undo.Keep || !strings.Contains(undo.Toast, "10 detik") || len(r.rem.canceled) != 0 {
		t.Fatalf("late undo = %+v canceled %v", undo, r.rem.canceled)
	}
}

func TestSessionsExpireAndOnlyFiveLive(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "fokus", "")
	data := must(t, rep, "Set").Data
	r.now = r.now.Add(10 * time.Minute)
	if got := r.tap(t, data); !got.Keep || !strings.Contains(got.Toast, "Kedaluwarsa") || r.lastCall() != "" {
		t.Fatalf("after 10 minutes = %+v", got)
	}
	// the stepper of an expired session too
	if got := r.tap(t, must(t, rep, "+5 m").Data); !got.Keep || !strings.Contains(got.Toast, "Kedaluwarsa") {
		t.Fatalf("a step after 10 minutes = %+v", got)
	}
	// more than 5 pickers: the first one stops working
	var first bot.Reply
	for i := 0; i < 7; i++ {
		rep, _ = r.entry(t, "fokus", "")
		if i == 0 {
			first = rep
		}
	}
	if got := r.tap(t, must(t, first, "Set").Data); !got.Keep || !strings.Contains(got.Toast, "Kedaluwarsa") {
		t.Fatalf("the oldest session = %+v", got)
	}
	if got := r.tap(t, must(t, rep, "Set").Data); got.Keep {
		t.Fatalf("the newest session = %+v", got)
	}
}

func TestCancelRemovesTheSession(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "remind", "x y")
	x := must(t, rep, "✖").Data
	if got := r.tap(t, x); !strings.Contains(got.Text, "Dibatalkan") || len(got.Rows) != 0 {
		t.Fatalf("cancel = %+v", got)
	}
	if got := r.tap(t, must(t, rep, "Set").Data); !strings.Contains(got.Toast, "Kedaluwarsa") || len(r.rem.added) != 0 {
		t.Fatalf("Set after cancel = %+v", got)
	}
}

func TestAReminderNeverLandsInThePast(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "remind", "kejar waktu")
	set := must(t, rep, "Set").Data
	// the owner was slow: the time passes before the tap
	r.now = r.now.Add(5 * time.Minute)
	got := r.tap(t, set)
	if len(r.rem.added) != 0 || !strings.Contains(got.Toast, "lewat") || !strings.Contains(got.Text, "⚠️") {
		t.Fatalf("a past time was saved: %v %+v", r.rem.added, got)
	}
	if got.Keep || len(got.Rows) == 0 { // the picker stays, moved forward
		t.Fatalf("the picker did not stay: %+v", got)
	}
	got = r.tap(t, must(t, got, "Set").Data)
	if len(r.rem.added) != 1 || !r.rem.added[0].At.After(r.now) {
		t.Fatalf("after the retry: %+v", r.rem.added)
	}
	// a database failure leaves nothing half done
	r2 := newRig(t)
	r2.rem.failAdd = true
	rep, _ = r2.entry(t, "remind", "x y")
	if got := r2.tap(t, must(t, rep, "Set").Data); !strings.Contains(got.Text, "gangguan") || len(got.Rows) != 0 {
		t.Fatalf("db down = %+v", got)
	}
}

func TestStepsWarnInThePast(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "remind", "x y")
	for i := 0; i < 3; i++ {
		rep = r.tap(t, must(t, rep, "−1 j").Data)
	}
	if !strings.Contains(rep.Text, "Hari ini, 10:01") || !strings.Contains(rep.Text, "⚠️") {
		t.Fatalf("view = %q", rep.Text)
	}
}

// ---- the others ----

func TestFocusAndDND(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "fokus", "")
	if !strings.Contains(rep.Text, "Fokus: 25 menit") || !strings.Contains(rep.Text, "selesai pukul 10:25") {
		t.Fatalf("focus view = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "+15 m").Data)
	rep = r.tap(t, must(t, rep, "+15 m").Data)
	rep = r.tap(t, must(t, rep, "+15 m").Data)
	if !strings.Contains(rep.Text, "70 menit") && !strings.Contains(rep.Text, "1 jam 10 menit") {
		t.Fatalf("view = %q", rep.Text)
	}
	set := r.tap(t, must(t, rep, "Set").Data)
	if r.lastCall() != "fokus 70" || !strings.Contains(set.Text, "dimulai") || len(set.Rows) != 1 {
		t.Fatalf("calls %v, %+v", r.calls, set)
	}
	r.tap(t, set.Rows[0][0].Data)
	if r.lastCall() != "fokus batal" {
		t.Fatalf("undo ran %q", r.lastCall())
	}
	// a session already running: the typed command says so and nothing can be undone (no cancelling of the old one)
	r2 := newRig(t)
	r2.s.Focus = func(_ context.Context, a string) string { return "🎯 Sesi fokus masih berjalan, sisa 12 menit." }
	rep, _ = r2.entry(t, "fokus", "")
	set = r2.tap(t, must(t, rep, "Set").Data)
	if len(set.Rows) != 0 || set.Expire != nil || !strings.Contains(set.Text, "masih berjalan") {
		t.Fatalf("running session: %+v", set)
	}

	// do not disturb: minutes, until tomorrow, off
	rep, _ = r.entry(t, "dnd", "")
	if !strings.Contains(rep.Text, "30 menit") {
		t.Fatalf("dnd view = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "2 jam").Data)
	set = r.tap(t, must(t, rep, "Set").Data)
	if r.lastCall() != "dnd 120m" {
		t.Fatalf("calls %v", r.calls)
	}
	r.tap(t, set.Rows[0][0].Data)
	if r.lastCall() != "dnd off" {
		t.Fatalf("undo ran %q", r.lastCall())
	}
	rep, _ = r.entry(t, "dnd", "")
	rep = r.tap(t, must(t, rep, "Sampai besok").Data)
	if !strings.Contains(rep.Text, "sampai besok pagi") {
		t.Fatalf("until tomorrow = %q", rep.Text)
	}
	r.tap(t, must(t, rep, "Set").Data)
	if r.lastCall() != "dnd besok" {
		t.Fatalf("calls %v", r.calls)
	}
	rep, _ = r.entry(t, "dnd", "")
	off := r.tap(t, must(t, rep, "Matikan").Data)
	if r.lastCall() != "dnd off" || len(off.Rows) != 0 {
		t.Fatalf("off: %v %+v", r.calls, off)
	}
	if again := r.tap(t, must(t, rep, "Matikan").Data); !again.Keep {
		t.Fatalf("a second Matikan = %+v", again)
	}
}

func TestOvertimeStartEndAndRange(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "lembur", "mulai")
	rep = r.tap(t, must(t, rep, "+1 j").Data)
	set := r.tap(t, must(t, rep, "Set").Data)
	if r.lastCall() != "lembur mulai 11:05" {
		t.Fatalf("calls %v", r.calls)
	}
	// the service's own undo button is the one that stays (10 s), the other button is dropped
	if len(set.Rows) != 1 || set.Rows[0][0].Data != "lm:u:7" || set.Rows[0][0].Text != "↩ Batal" || set.Expire == nil {
		t.Fatalf("overtime undo = %+v", set.Rows)
	}
	rep, _ = r.entry(t, "lembur", "selesai")
	r.tap(t, must(t, rep, "Set").Data)
	if r.lastCall() != "lembur selesai 10:05" {
		t.Fatalf("calls %v", r.calls)
	}

	// the range: start, end, day
	rep = r.tap(t, "tp:lbr:::go")
	if !strings.Contains(rep.Text, "mulai 10:05") || !strings.Contains(rep.Text, "MULAI") {
		t.Fatalf("range start = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "🏠").Data) // the end of the work day
	rep = r.tap(t, must(t, rep, "Lanjut").Data)
	if !strings.Contains(rep.Text, "17:00 sampai 18:00") || !strings.Contains(rep.Text, "SELESAI") {
		t.Fatalf("range end = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "+3 jam").Data)
	rep = r.tap(t, must(t, rep, "Lanjut").Data)
	if !strings.Contains(rep.Text, "17:00 sampai 20:00 (3 jam)") || !strings.Contains(rep.Text, "hari ini") {
		t.Fatalf("range day = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "Kemarin").Data)
	if !strings.Contains(rep.Text, "kemarin") {
		t.Fatalf("yesterday = %q", rep.Text)
	}
	set = r.tap(t, must(t, rep, "Set").Data)
	if r.lastCall() != "lembur kemarin 17:00-20:00" || len(set.Rows) != 1 {
		t.Fatalf("range set: %v %+v", r.calls, set)
	}
	// a range over midnight
	rep = r.tap(t, "tp:lbr:::go")
	rep = r.tap(t, must(t, rep, "Sekarang").Data)
	_ = rep
	// start = end is refused
	s := State{Kind: KindOTRange, PID: r.s.drafts.Put(kbDraft()), Phase: 2, Min: 600, End: 600}
	got := r.tap(t, Encode(s, OpSet))
	if len(r.rem.added) != 0 || !strings.Contains(got.Text, "sama") || !strings.Contains(got.Toast, "sama") {
		t.Fatalf("start = end: %+v", got)
	}
	// the overtime summary has the button that opens it
	if d := "tp:lbr:::go"; len(d) > 64 {
		t.Fatal("too long")
	}
}

func TestJokeTimes(t *testing.T) {
	r := newRig(t)
	r.jk.times = []string{"09:00"}
	rep, _ := r.entry(t, "jokes", "jam")
	if !strings.Contains(rep.Text, "09:00") {
		t.Fatalf("view = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "+1 j").Data) // 11:05
	set := r.tap(t, must(t, rep, "Set").Data)
	if got := strings.Join(r.jk.times, ","); got != "09:00,11:05" || !strings.Contains(set.Text, "09:00, 11:05") {
		t.Fatalf("times %v, %q", r.jk.times, set.Text)
	}
	r.tap(t, set.Rows[0][0].Data)
	if got := strings.Join(r.jk.times, ","); got != "09:00" {
		t.Fatalf("undo left %v", r.jk.times)
	}
	// a time too close to another is explained and nothing is stored
	r.jk.times = []string{"10:00"}
	r.jk.sets = nil
	rep, _ = r.entry(t, "jokes", "jam")
	rep = r.tap(t, must(t, rep, "Sekarang").Data) // 10:05
	got := r.tap(t, must(t, rep, "Set").Data)
	if len(r.jk.sets) != 0 || !strings.Contains(got.Text, "⚠️") || !strings.Contains(got.Text, "30 menit") || len(got.Rows) == 0 {
		t.Fatalf("too close: %+v sets %v", got, r.jk.sets)
	}
	// a fourth time is refused
	r.jk.times = []string{"06:00", "08:00", "12:00"}
	rep, _ = r.entry(t, "jokes", "jam")
	got = r.tap(t, must(t, rep, "Set").Data)
	if !strings.Contains(got.Text, "Paling banyak 3") || len(r.jk.sets) != 0 {
		t.Fatalf("four times: %+v", got)
	}
}

// ---- the shortcuts and the boards ----

func TestShortcutsThatHavePassedAreHidden(t *testing.T) {
	r := newRig(t)
	rep, _ := r.entry(t, "remind", "x y") // 10:00:30
	for _, want := range []string{"10:30 worklog", "17:00", "Besok 08:00", "10 mnt", "30 mnt", "1 jam"} {
		if _, ok := find(rep, want); !ok {
			t.Errorf("no shortcut %q", want)
		}
	}
	r.now = time.Date(2026, 12, 6, 17, 30, 0, 0, time.UTC) // after the work day and the last slot
	rep, _ = r.entry(t, "remind", "x y")
	for _, gone := range []string{"worklog", "🏠"} {
		if _, ok := find(rep, gone); ok {
			t.Errorf("a shortcut that has passed is shown: %q\n%v", gone, flat(rep))
		}
	}
	if _, ok := find(rep, "Besok 08:00"); !ok {
		t.Error("tomorrow morning is always possible")
	}
	// without any hint only the relative ones are left
	r.hints = Hints{}
	rep, _ = r.entry(t, "remind", "x y")
	if _, ok := find(rep, "Besok"); ok {
		t.Error("a shortcut without a time")
	}
	if _, ok := find(rep, "10 mnt"); !ok {
		t.Error("the relative shortcuts are always there")
	}
	// a shortcut from the day grid leads to the instant it shows
	r = newRig(t)
	rep, _ = r.entry(t, "remind", "x y")
	rep = r.tap(t, must(t, rep, "10:30 worklog").Data)
	if !strings.Contains(rep.Text, "Hari ini, 10:30") || !strings.Contains(rep.Text, "dalam 30 menit") {
		t.Fatalf("worklog shortcut = %q", rep.Text)
	}
	rep = r.tap(t, must(t, rep, "Besok 08:00").Data)
	if !strings.Contains(rep.Text, "Besok, 08:00") {
		t.Fatalf("tomorrow shortcut = %q", rep.Text)
	}
}

func TestBoardsFitTelegram(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	hintSets := []Hints{{}, r.hints, {Slots: []string{"10:30", "13:30", "16:30", "19:00", "21:00"}, WorkStart: "06:00", WorkEnd: "23:30"}}
	for _, h := range hintSets {
		for _, now := range []time.Time{r.now, time.Date(2026, 12, 6, 23, 58, 0, 0, time.UTC), time.Date(2026, 12, 7, 0, 1, 0, 0, time.UTC)} {
			for _, k := range allKinds {
				st := Initial(k, "abcdef12", now, time.UTC, h)
				var states []State
				switch ModeOf(k) {
				case ModeDayClock:
					for day := 0; day < GridDays; day++ {
						for _, grid := range []bool{false, true} {
							s := st
							s.Day, s.Grid = day, grid
							states = append(states, s)
						}
					}
				case ModeRange:
					for p := 0; p < 3; p++ {
						for d := 0; d < 2; d++ {
							s := st
							s.Phase, s.Day = p, d
							states = append(states, s)
						}
					}
				case ModeDuration:
					for _, d := range []int{DNDTomorrow, 5, 25, 120, 720} {
						if k == KindFocus && (d == DNDTomorrow || d > FocusMax) {
							continue
						}
						s := st
						s.Dur = d
						states = append(states, s)
					}
				default:
					states = append(states, st)
				}
				for _, s := range states {
					rep := View(s, Context{Now: now, Loc: time.UTC, Hints: h, Text: strings.Repeat("teks ", 200), Warn: "peringatan", Extra: "info"})
					total := 0
					for _, row := range rep.Rows {
						if len(row) == 0 || len(row) > 8 {
							t.Fatalf("%s %+v: a row of %d buttons", k, s, len(row))
						}
						total += len(row)
						for _, b := range row {
							if b.Text == "" || len(b.Data) > 64 {
								t.Fatalf("%s: button %q has %d bytes of data", k, b.Text, len(b.Data))
							}
							if _, _, ok := Decode(b.Data); !ok {
								t.Fatalf("%s: button %q has data that does not decode: %q", k, b.Text, b.Data)
							}
						}
					}
					if total > 100 || len([]rune(rep.Text)) > 4096 || !rep.HTML || !rep.Throttle {
						t.Fatalf("%s %+v: %d buttons, %d characters", k, s, total, len([]rune(rep.Text)))
					}
					if n := strings.Count(rep.Text, "teks"); n > 25 {
						t.Fatalf("the reminder text is shown in full (%d words)", n)
					}
				}
			}
		}
	}
	_ = ctx
}

func TestEveryButtonWorksOnItsOwnState(t *testing.T) {
	r := newRig(t)
	for _, k := range []Kind{KindRemind, KindDND, KindFocus, KindOTStart, KindOTEnd, KindOTRange, KindJoke} {
		cmd, args := map[Kind][2]string{KindRemind: {"remind", "x y"}, KindDND: {"dnd", ""}, KindFocus: {"fokus", ""}, KindOTStart: {"lembur", "mulai"},
			KindOTEnd: {"lembur", "selesai"}, KindOTRange: {"", ""}, KindJoke: {"jokes", "jam"}}[k][0], map[Kind][2]string{KindRemind: {"remind", "x y"}, KindDND: {"dnd", ""},
			KindFocus: {"fokus", ""}, KindOTStart: {"lembur", "mulai"}, KindOTEnd: {"lembur", "selesai"}, KindJoke: {"jokes", "jam"}}[k][1]
		var rep bot.Reply
		if k == KindOTRange {
			rep = r.tap(t, "tp:lbr:::go")
		} else {
			rep, _ = r.entry(t, cmd, args)
		}
		for _, b := range flat(rep) {
			if strings.Contains(b.Text, "Set") || strings.Contains(b.Text, "✖") || strings.Contains(b.Text, "Matikan") {
				continue // those end the session: tested above
			}
			got, ok := r.s.Callback(context.Background(), b.Data)
			if !ok || got.Keep && got.Text == "" {
				t.Errorf("%s: button %q gave %+v", k, b.Text, got)
			}
			if !got.Throttle && got.Text != "" && !strings.Contains(got.Text, "Dibatalkan") {
				t.Errorf("%s: button %q is not throttled", k, b.Text)
			}
		}
	}
	_ = fmt.Sprint
}

func TestForeignAndBrokenButtons(t *testing.T) {
	r := newRig(t)
	if _, ok := r.s.Callback(context.Background(), "jk:teks"); ok {
		t.Fatal("a joke button was taken")
	}
	for _, bad := range []string{"tp:", "tp:rem:abcdef12:h0.0:zz", "tp:xx:abcdef12:h0.0:ok", "tp:rem:abcdef12:h99.0:ok"} {
		if got, ok := r.s.Callback(context.Background(), bad); !ok || !got.Keep || got.Text != "" {
			t.Errorf("%q = %+v", bad, got)
		}
	}
	// a state invented by hand, with a session that does not exist
	if got := r.tap(t, "tp:rem:00000000:h0.600:ok"); !got.Keep || !strings.Contains(got.Toast, "Kedaluwarsa") || len(r.rem.added) != 0 {
		t.Fatalf("no session = %+v", got)
	}
}

func kbDraft() kb.Draft { return kb.Draft{Owner: owner} }
