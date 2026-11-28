package lembur

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

var jkt, _ = time.LoadLocation("Asia/Jakarta")

const owner = int64(42)

type env struct {
	t    *testing.T
	s    *Service
	db   *store.DB
	now  *time.Time
	sent []bot.Reply
	docs []string
}

func at(day string, hh, mm int) time.Time {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, jkt)
}

func date(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

// newEnv starts at Friday 2026-11-27 20:00 Jakarta.
func newEnv(t *testing.T) *env {
	db := storetest.New(t)
	now := at("2026-11-27", 20, 0)
	e := &env{t: t, db: db, now: &now}
	wl := &worklog.Service{DB: db, Loc: jkt, Now: func() time.Time { return *e.now }, Log: slog.New(slog.DiscardHandler), ChatID: owner}
	e.s = &Service{WL: wl,
		Send: func(_ context.Context, r bot.Reply) error { e.sent = append(e.sent, r); return nil },
		SendDoc: func(_ context.Context, name string, _ []byte, _ string) error {
			e.docs = append(e.docs, name)
			return nil
		}}
	wl.ExtraPending = e.s.PendingText
	return e
}

func (e *env) cmd(args string) bot.Reply { return e.s.Command(context.Background(), args) }

func (e *env) cb(data string) bot.Reply {
	e.t.Helper()
	r, ok := e.s.Callback(context.Background(), data)
	if !ok {
		e.t.Fatalf("callback %q not handled", data)
	}
	return r
}

func (e *env) text(s string) bot.Reply {
	e.t.Helper()
	r, ok := e.s.WL.PendingText(context.Background(), s)
	if !ok {
		e.t.Fatalf("text %q was not taken as an answer", s)
	}
	return r
}

func data(t *testing.T, r bot.Reply, prefix string) string {
	t.Helper()
	for _, row := range r.Rows {
		for _, b := range row {
			if strings.HasPrefix(b.Text, prefix) {
				return b.Data
			}
		}
	}
	t.Fatalf("no button %q in %+v", prefix, r.Rows)
	return ""
}

func checkData(t *testing.T, r bot.Reply) {
	t.Helper()
	for _, row := range r.Rows {
		for _, b := range row {
			if len(b.Data) > 64 {
				t.Errorf("callback_data %q is %d bytes", b.Data, len(b.Data))
			}
		}
	}
}

func (e *env) month(m string) []store.OvertimeEntry {
	from, _ := time.Parse(monthLayout, m)
	es, err := e.db.OvertimeBetween(context.Background(), from, from.AddDate(0, 1, 0))
	if err != nil {
		e.t.Fatal(err)
	}
	return es
}

func TestAddSaveUndoAndNote(t *testing.T) {
	e := newEnv(t)
	r := e.cmd("19:00-22:30 deploy rilis")
	if !strings.HasPrefix(r.Text, "✅ Lembur tersimpan: Jum 27 Nov, 19:00–22:30 (3j 30m)") {
		t.Fatalf("reply = %q", r.Text)
	}
	checkData(t, r)
	es := e.month("2026-11")
	if len(es) != 1 || es[0].Minutes != 210 || es[0].Note != "deploy rilis" || es[0].Source != "telegram" {
		t.Fatalf("stored = %+v", es)
	}
	// ✏️ Catatan: the next text replaces the note
	e.cb(data(t, r, "✏️ Catatan"))
	if got := e.text("deploy rilis v2\ndan rollback"); !strings.Contains(got.Text, "Diubah") {
		t.Fatalf("note reply = %q", got.Text)
	}
	if es = e.month("2026-11"); es[0].Note != "deploy rilis v2 dan rollback" {
		t.Fatalf("note = %q", es[0].Note)
	}
	// ↩️ Batalkan deletes
	e.cb(data(t, r, "↩️ Batalkan"))
	if len(e.month("2026-11")) != 0 {
		t.Fatal("undo kept the entry")
	}
	// a worklog-style text after nothing pending is not swallowed
	if _, ok := e.s.WL.PendingText(context.Background(), "halo"); ok {
		t.Fatal("a plain text was taken as an answer")
	}
}

func TestAddDatesAndRejections(t *testing.T) {
	e := newEnv(t)
	for in, want := range map[string]string{
		"25:00-22:00":            "jam harus 0-23",
		"19:60-22:00":            "menit harus 0-59",
		"19:00-19:00":            "sama",
		"2026-11-28 19:00-21:00": "belum terjadi",
		"deploy":                 "tidak dikenali",
		"06:00-23:00":            "", // 17h: over the limit
	} {
		r := e.cmd(in)
		if !strings.HasPrefix(r.Text, "❌") {
			t.Errorf("%q accepted: %q", in, r.Text)
			continue
		}
		if want != "" && !strings.Contains(r.Text, want) {
			t.Errorf("%q: %q, want %q", in, r.Text, want)
		}
	}
	if len(e.month("2026-11")) != 0 {
		t.Fatal("a rejected note was stored")
	}
	r := e.cmd("kemarin 19:00-21:00 x")
	if !strings.Contains(r.Text, "Kam 26 Nov") {
		t.Fatalf("kemarin = %q", r.Text)
	}
	r = e.cmd("2026-11-20 18:00–21:00")
	if !strings.Contains(r.Text, "Jum 20 Nov, 18:00–21:00 (3j 00m)") {
		t.Fatalf("explicit date + en dash = %q", r.Text)
	}
}

func TestMidnightAndShortNeedConfirmation(t *testing.T) {
	e := newEnv(t)
	r := e.cmd("22:00-01:00 migrasi")
	if !strings.Contains(r.Text, "Berakhir besok 01:00, benar?") {
		t.Fatalf("question = %q", r.Text)
	}
	checkData(t, r)
	if len(e.month("2026-11")) != 0 {
		t.Fatal("stored before the answer")
	}
	e.cb(data(t, r, "Batal"))
	if len(e.month("2026-11")) != 0 {
		t.Fatal("cancel stored it")
	}
	r = e.cmd("22:00-01:00 migrasi")
	yes := data(t, r, "✅ Ya")
	got := e.cb(yes)
	if !strings.Contains(got.Text, "Lembur tersimpan: Jum 27 Nov, 22:00–01:00 (+1) (3j 00m)") {
		t.Fatalf("after yes = %q", got.Text)
	}
	if again := e.cb(yes); !strings.Contains(again.Text, "kedaluwarsa") {
		t.Fatalf("a used token worked twice: %q", again.Text)
	}
	if n := len(e.month("2026-11")); n != 1 {
		t.Fatalf("entries = %d", n)
	}

	// under five minutes asks too
	r = e.cmd("kemarin 10:00-10:03")
	if !strings.Contains(r.Text, "hanya 3m") {
		t.Fatalf("short = %q", r.Text)
	}
	e.cb(data(t, r, "✅ Ya"))
	if n := len(e.month("2026-11")); n != 2 {
		t.Fatalf("entries = %d", n)
	}
}

func TestOverlapIsRejected(t *testing.T) {
	e := newEnv(t)
	e.cmd("19:00-22:00 a")
	r := e.cmd("21:00-23:00 b")
	if !strings.HasPrefix(r.Text, "❌") || !strings.Contains(r.Text, "tumpang tindih") || !strings.Contains(r.Text, "19:00–22:00") {
		t.Fatalf("overlap = %q", r.Text)
	}
	if r := e.cmd("22:00-23:00 c"); !strings.HasPrefix(r.Text, "✅") {
		t.Fatalf("touching ends rejected: %q", r.Text)
	}
	// today's early hours collide with yesterday's overtime that ran past midnight
	y := e.cmd("kemarin 22:00-02:00 d")
	e.cb(data(t, y, "✅ Ya"))
	if r := e.cmd("01:00-03:00 e"); !strings.Contains(r.Text, "tumpang tindih") {
		t.Fatalf("midnight overlap = %q", r.Text)
	}
}

func TestMonthSummaryUsesTheWorklogCalendar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if r := e.cmd("2026-10"); !strings.Contains(r.Text, "Belum ada lembur") || !strings.Contains(r.Text, "Oktober 2026") {
		t.Fatalf("empty month = %q", r.Text)
	}
	e.cmd("2026-11-24 18:00-19:30 a") // Tuesday: working day
	e.cmd("2026-11-27 19:00-22:30 deploy rilis")
	e.cmd("2026-11-21 09:00-13:30 weekend")        // Saturday
	e.cmd("2026-11-25 20:00-21:00 libur nasional") // Wednesday marked a holiday below
	if err := e.db.UpsertHolidays(ctx, []store.Holiday{{Day: date("2026-11-25"), Name: "Hari Uji", Type: "holiday"}}, *e.now); err != nil {
		t.Fatal(err)
	}
	r := e.cmd("")
	for _, want := range []string{
		"🕗 Lembur November 2026", "4 kali · total 10j 30m",
		"· hari kerja: 2 kali, 5j 00m", "· hari libur: 2 kali, 5j 30m",
		"Jum 27 Nov  19:00–22:30  3j 30m  deploy rilis",
		"Sab 21 Nov  09:00–13:30  4j 30m  📅 libur · weekend",
		"Rab 25 Nov  20:00–21:00  1j 00m  📅 libur Hari Uji · libur nasional",
	} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("missing %q in\n%s", want, r.Text)
		}
	}
	checkData(t, r)
	// /kerja turns the holiday back into a working day, /libur the Tuesday into a day off
	if err := e.db.SetOverride(ctx, date("2026-11-25"), "work", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetOverride(ctx, date("2026-11-24"), "off", ""); err != nil {
		t.Fatal(err)
	}
	r = e.cmd("2026-11")
	if !strings.Contains(r.Text, "· hari kerja: 2 kali, 4j 30m") || !strings.Contains(r.Text, "· hari libur: 2 kali, 6j 00m") {
		t.Fatalf("with overrides:\n%s", r.Text)
	}
	// navigation: a previous-month button always, a next-month one only for past months
	if data(t, r, "◀") != "lm:m:2026-10" {
		t.Fatal("prev button")
	}
	for _, row := range r.Rows {
		for _, b := range row {
			if strings.Contains(b.Text, "▶") {
				t.Fatalf("the current month has a next button: %+v", b)
			}
		}
	}
	past := e.cb("lm:m:2026-10")
	if data(t, past, "Nov") == "" || !strings.Contains(past.Text, "Oktober 2026") {
		t.Fatalf("past month = %+v", past)
	}
	if got := e.cmd("bulan lalu"); !strings.Contains(got.Text, "Oktober 2026") {
		t.Fatalf("bulan lalu = %q", got.Text)
	}
	// the /rekap line
	if line := e.s.RekapLine(ctx, date("2026-11-01")); line != "Lembur: 4 kali, 10j 30m" {
		t.Fatalf("rekap line = %q", line)
	}
	if line := e.s.RekapLine(ctx, date("2026-10-01")); line != "" {
		t.Fatalf("empty month line = %q", line)
	}
}

func TestLongMonthGoesAsADocument(t *testing.T) {
	e := newEnv(t)
	note := strings.Repeat("catatan panjang ", 60)
	for d := 1; d <= 26; d++ {
		day := time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		if r := e.cmd(day + " 19:00-20:00 " + note); !strings.HasPrefix(r.Text, "✅") {
			t.Fatalf("%s: %q", day, r.Text)
		}
	}
	r := e.cmd("")
	if len(e.docs) != 1 || e.docs[0] != "lembur-2026-11.md" || !strings.Contains(r.Text, "dokumen") {
		t.Fatalf("docs = %v, reply = %q", e.docs, r.Text)
	}
	if len([]rune(r.Text)) > worklog.TelegramLimit {
		t.Fatal("reply over the Telegram limit")
	}
}

func TestEntryDetailEditAndConfirmedDelete(t *testing.T) {
	e := newEnv(t)
	save := e.cmd("19:00-22:30 deploy")
	_ = save
	list := e.cmd("")
	detail := e.cb(data(t, list, "Jum 27 Nov"))
	if !strings.Contains(detail.Text, "19:00–22:30") || !strings.Contains(detail.Text, "deploy") {
		t.Fatalf("detail = %q", detail.Text)
	}
	checkData(t, detail)
	// edit the time: the note stays
	e.cb(data(t, detail, "✏️ Edit"))
	if got := e.text("19:00-23:00"); !strings.Contains(got.Text, "Diubah") || !strings.Contains(got.Text, "(4j 00m)") {
		t.Fatalf("edit = %q", got.Text)
	}
	if es := e.month("2026-11"); es[0].Note != "deploy" || es[0].Minutes != 240 {
		t.Fatalf("after time edit = %+v", es[0])
	}
	// edit with plain text: the note changes
	e.cb(data(t, detail, "✏️ Edit"))
	e.text("rilis dan monitoring")
	if es := e.month("2026-11"); es[0].Note != "rilis dan monitoring" || es[0].Minutes != 240 {
		t.Fatalf("after note edit = %+v", es[0])
	}
	// a bad time is refused and the question stays open
	e.cb(data(t, detail, "✏️ Edit"))
	if got := e.text("25:00-26:00"); !strings.HasPrefix(got.Text, "❌") {
		t.Fatalf("bad edit = %q", got.Text)
	}
	e.text("19:00-21:00")
	if es := e.month("2026-11"); es[0].Minutes != 120 {
		t.Fatalf("retry = %+v", es[0])
	}
	// delete asks first
	ask := e.cb(data(t, detail, "🗑 Hapus"))
	if len(e.month("2026-11")) != 1 {
		t.Fatal("deleted before the confirmation")
	}
	e.cb(data(t, ask, "🗑 Ya"))
	if len(e.month("2026-11")) != 0 {
		t.Fatal("not deleted after the confirmation")
	}
	if got := e.cb("lm:e:999"); !strings.Contains(got.Text, "sudah tidak ada") {
		t.Fatalf("missing entry = %q", got.Text)
	}
}

func TestRunningOvertimeSurvivesARestart(t *testing.T) {
	e := newEnv(t)
	if r := e.cmd("selesai"); !strings.HasPrefix(r.Text, "❌") {
		t.Fatalf("selesai without mulai: %q", r.Text)
	}
	r := e.cmd("mulai 19:00 deploy")
	if !strings.Contains(r.Text, "dimulai 19:00") {
		t.Fatalf("mulai = %q", r.Text)
	}
	checkData(t, r)
	if again := e.cmd("mulai 20:00"); !strings.Contains(again.Text, "sudah berjalan sejak 19:00") {
		t.Fatalf("second mulai = %q", again.Text)
	}
	if future := e.cmd("batal"); !strings.Contains(future.Text, "dibuang") {
		t.Fatalf("batal = %q", future.Text)
	}
	if r := e.cmd("mulai 21:00"); !strings.HasPrefix(r.Text, "❌") || !strings.Contains(r.Text, "belum terjadi") {
		t.Fatalf("a start in the future: %q", r.Text)
	}
	e.cmd("mulai 19:00 deploy")

	// the server restarts: a new Service on the same database still knows
	e2 := &env{t: t, db: e.db, now: e.now}
	e2.s = &Service{WL: e.s.WL}
	*e.now = at("2026-11-27", 22, 30)
	got := e2.s.Command(context.Background(), "selesai tambahan catatan")
	if !strings.Contains(got.Text, "Jum 27 Nov, 19:00–22:30 (3j 30m)") {
		t.Fatalf("selesai = %q", got.Text)
	}
	es := e.month("2026-11")
	if len(es) != 1 || es[0].Note != "deploy tambahan catatan" {
		t.Fatalf("stored = %+v", es)
	}
	if _, ok, _ := e.s.loadOpen(context.Background()); ok {
		t.Fatal("still running after selesai")
	}
	// selesai HH:MM past midnight: asked, then saved once confirmed
	*e.now = at("2026-11-28", 22, 30)
	e.cmd("mulai 22:00")
	if r := e.cmd("selesai 01:00"); !strings.Contains(r.Text, "Berakhir besok 01:00") {
		t.Fatalf("explicit wrap = %q", r.Text)
	}
}

func TestStillRunningReminderIsSentOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	*e.now = at("2026-11-27", 9, 0)
	e.cmd("mulai 09:00")
	*e.now = at("2026-11-27", 24, 59-59) // 00:00 next day: 15 h
	if err := e.s.Tick(ctx); err != nil || len(e.sent) != 0 {
		t.Fatalf("15 h: sent=%d err=%v", len(e.sent), err)
	}
	*e.now = at("2026-11-28", 1, 5) // 16 h 05
	for range 3 {
		if err := e.s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(e.sent) != 1 || !strings.Contains(e.sent[0].Text, "masih berjalan sejak 09:00") {
		t.Fatalf("sent = %+v", e.sent)
	}
	checkData(t, e.sent[0])
	// past 16 h the entry cannot be closed "now": the owner is told to give a time
	r := e.cb(data(t, e.sent[0], "⏹"))
	if !strings.Contains(r.Text, "/lembur selesai HH:MM") {
		t.Fatalf("selesai sekarang after 16 h = %q", r.Text)
	}
	if r := e.cmd("selesai 21:00"); !strings.Contains(r.Text, "Lembur tersimpan") {
		t.Fatalf("explicit end = %q", r.Text)
	}
}

func TestMorningFallbackAsksOnceAndClosesAtLastActivity(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	d, _, err := e.db.CreateDevice(ctx, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	*e.now = at("2026-11-27", 19, 0)
	e.cmd("mulai 19:00 deploy")
	if err := e.db.UpsertBuckets(ctx, d.ID, []store.Bucket{
		{Start: at("2026-11-27", 21, 40).UTC(), App: "Code.exe", Category: "work", ActiveSeconds: 50},
		{Start: at("2026-11-27", 21, 44).UTC(), App: "Code.exe", Category: "work", ActiveSeconds: 30},
		{Start: at("2026-11-27", 21, 46).UTC(), App: "Code.exe", Category: "work", IdleSeconds: 60}, // idle: not activity
	}); err != nil {
		t.Fatal(err)
	}
	*e.now = at("2026-11-28", 5, 59)
	_ = e.s.Tick(ctx)
	if len(e.sent) != 0 {
		t.Fatal("asked before 06:00")
	}
	*e.now = at("2026-11-28", 6, 0)
	for range 3 {
		if err := e.s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(e.sent) != 1 || !strings.Contains(e.sent[0].Text, "sejak kemarin 19:00; aktivitas terakhir 21:45") {
		t.Fatalf("sent = %+v", e.sent)
	}
	checkData(t, e.sent[0])
	got := e.cb(data(t, e.sent[0], "✅ Tutup"))
	if !strings.Contains(got.Text, "Jum 27 Nov, 19:00–21:45 (2j 45m)") {
		t.Fatalf("closed = %q", got.Text)
	}
	// nothing running now: no more questions
	*e.now = at("2026-11-29", 6, 0)
	e.sent = nil
	_ = e.s.Tick(ctx)
	if len(e.sent) != 0 {
		t.Fatal("asked again with nothing running")
	}
}

func TestMorningFallbackWithoutActivityOnlyOffersToDiscard(t *testing.T) {
	e := newEnv(t)
	*e.now = at("2026-11-27", 19, 0)
	e.cmd("mulai 19:00")
	*e.now = at("2026-11-28", 7, 0)
	_ = e.s.Tick(context.Background())
	if len(e.sent) != 1 || !strings.Contains(e.sent[0].Text, "tidak ada aktivitas") {
		t.Fatalf("sent = %+v", e.sent)
	}
	for _, row := range e.sent[0].Rows {
		for _, b := range row {
			if strings.Contains(b.Text, "Tutup") {
				t.Fatalf("offered to close without a time: %+v", b)
			}
		}
	}
}

func TestMonthEndReportOnTheLastWorkdayOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.cmd("19:00-22:30 deploy")
	// Mon 30 Nov is the last working day; at 16:59 nothing is sent
	*e.now = at("2026-11-30", 16, 59)
	_ = e.s.Tick(ctx)
	if len(e.sent) != 0 {
		t.Fatal("sent before 17:00")
	}
	*e.now = at("2026-11-27", 18, 0) // Friday is not the last workday
	_ = e.s.Tick(ctx)
	if len(e.sent) != 0 {
		t.Fatal("sent on a day that is not the last workday")
	}
	*e.now = at("2026-11-30", 17, 0)
	for range 3 {
		_ = e.s.Tick(ctx)
	}
	if len(e.sent) != 1 || !strings.Contains(e.sent[0].Text, "Rekap akhir bulan") || !strings.Contains(e.sent[0].Text, "1 kali · total 3j 30m") {
		t.Fatalf("sent = %+v", e.sent)
	}
	// switched off
	e = newEnv(t)
	e.cmd("19:00-22:30 deploy")
	if r := e.cmd("laporan off"); !strings.Contains(r.Text, "Laporan akhir bulan: off") {
		t.Fatalf("laporan off = %q", r.Text)
	}
	*e.now = at("2026-11-30", 17, 0)
	_ = e.s.Tick(ctx)
	if len(e.sent) != 0 {
		t.Fatal("sent while off")
	}
}

func TestLastWorkdayFollowsHolidaysAndOverrides(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.db.UpsertHolidays(ctx, []store.Holiday{{Day: date("2026-11-30"), Name: "Hari Uji", Type: "holiday"}}, *e.now); err != nil {
		t.Fatal(err)
	}
	rules, err := e.s.WL.Rules(ctx, date("2026-11-01"), date("2026-12-01"))
	if err != nil {
		t.Fatal(err)
	}
	if got := lastWorkday(rules, date("2026-11-10")); !got.Equal(date("2026-11-27")) {
		t.Fatalf("with a holiday on Monday the last workday is %s", got.Format(time.DateOnly))
	}
	if err := e.db.SetOverride(ctx, date("2026-11-30"), "work", ""); err != nil {
		t.Fatal(err)
	}
	rules, _ = e.s.WL.Rules(ctx, date("2026-11-01"), date("2026-12-01"))
	if got := lastWorkday(rules, date("2026-11-10")); !got.Equal(date("2026-11-30")) {
		t.Fatalf("/kerja on the holiday: %s", got.Format(time.DateOnly))
	}
}

func TestSettingsCommands(t *testing.T) {
	e := newEnv(t)
	if r := e.cmd("ingatkan"); !strings.Contains(r.Text, "Tanya lembur di laptop: off (hari libur: off)") {
		t.Fatalf("default = %q", r.Text)
	}
	e.cmd("ingatkan on")
	e.cmd("ingatkan libur on")
	st, err := e.s.AgentState(context.Background())
	if err != nil || !st.Remind || !st.RemindOff || st.Grace != 15 || st.WorkStart != "08:00" || st.WorkEnd != "17:00" {
		t.Fatalf("state = %+v %v", st, err)
	}
	if r := e.cmd("ingatkan sering"); !strings.HasPrefix(r.Text, "Pakai:") {
		t.Fatalf("bad setting = %q", r.Text)
	}
}

func TestAgentOperationsAreIdempotent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := "5b6f0f6e-0000-4000-8000-000000000001"
	req := AgentReq{ClientID: id, Text: "19:00-22:30 deploy", Date: "2026-11-27", At: *e.now}
	res, err := e.s.AgentDo(ctx, req)
	if err != nil || res.Duplicate || res.ID == 0 || !strings.Contains(res.Text, "19:00–22:30") {
		t.Fatalf("first = %+v %v", res, err)
	}
	res2, err := e.s.AgentDo(ctx, req)
	if err != nil || !res2.Duplicate {
		t.Fatalf("resend = %+v %v", res2, err)
	}
	if es := e.month("2026-11"); len(es) != 1 || es[0].Source != "agent" || es[0].ClientID != id {
		t.Fatalf("stored = %+v", es)
	}
	// the same note re-sent by an older laptop build under a new id collides on time, not on id
	if _, err := e.s.AgentDo(ctx, AgentReq{ClientID: "5b6f0f6e-0000-4000-8000-000000000002", Text: "19:00-22:30 deploy"}); err == nil {
		t.Fatal("overlap accepted from the agent")
	}
	// "today" and "now" are the moment the owner typed it, not when the queue was flushed
	*e.now = at("2026-11-29", 9, 0)
	res, err = e.s.AgentDo(ctx, AgentReq{ClientID: "5b6f0f6e-0000-4000-8000-000000000003", Text: "20:00-21:00 tulis kemarin",
		Date: "2026-11-26", At: at("2026-11-26", 21, 10)})
	if err != nil || !strings.Contains(res.Text, "Kam 26 Nov, 20:00") {
		t.Fatalf("queued from friday: %+v %v", res, err)
	}
	// mulai/selesai through the queue, each applied once
	start := AgentReq{ClientID: "5b6f0f6e-0000-4000-8000-000000000004", Text: "mulai", Date: "2026-11-29", At: at("2026-11-29", 7, 0)}
	if _, err := e.s.AgentDo(ctx, start); err != nil {
		t.Fatal(err)
	}
	fin := AgentReq{ClientID: "5b6f0f6e-0000-4000-8000-000000000005", Text: "selesai", Date: "2026-11-29", At: at("2026-11-29", 8, 15)}
	if _, err := e.s.AgentDo(ctx, fin); err != nil {
		t.Fatal(err)
	}
	if r, err := e.s.AgentDo(ctx, start); err != nil || !r.Duplicate { // a late resend of mulai must not reopen it
		t.Fatalf("mulai resend = %+v %v", r, err)
	}
	if _, ok, _ := e.s.loadOpen(ctx); ok {
		t.Fatal("a resent mulai reopened the overtime")
	}
	if es := e.month("2026-11"); len(es) != 3 || es[2].Start != "07:00" || es[2].End != "08:15" {
		t.Fatalf("stored = %+v", es)
	}
}

func TestAgentRejectionsAreInputErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for i, text := range []string{"", "25:00-26:00", "22:00-01:00", "selesai", "10:00-10:02"} {
		_, err := e.s.AgentDo(ctx, AgentReq{ClientID: "5b6f0f6e-0000-4000-8000-00000000" + fmt.Sprintf("%04d", i), Text: text})
		var bad *worklog.InputError
		if !errors.As(err, &bad) || bad.Reason == "" {
			t.Errorf("%q: %v", text, err)
		}
	}
	// the question for midnight is approved with the flag
	if _, err := e.s.AgentDo(ctx, AgentReq{ClientID: "5b6f0f6e-0000-4000-8000-00000000ffff", Text: "22:00-01:00 migrasi --ya"}); err != nil {
		t.Fatalf("approved midnight: %v", err)
	}
	if es := e.month("2026-11"); len(es) != 1 || es[0].Minutes != 180 {
		t.Fatalf("stored = %+v", es)
	}
}

func TestAgentStateCoversTheCurrentMoment(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st, _ := e.s.AgentState(ctx)
	if st.Covered || !st.Workday || st.Open != nil {
		t.Fatalf("fresh state = %+v", st)
	}
	e.cmd("19:00-22:30 deploy") // now is 20:00
	if st, _ = e.s.AgentState(ctx); !st.Covered {
		t.Fatal("a note over now was not reported")
	}
	*e.now = at("2026-11-27", 23, 0)
	if st, _ = e.s.AgentState(ctx); st.Covered {
		t.Fatal("covered after the note ended")
	}
	e.cmd("mulai 22:50")
	if st, _ = e.s.AgentState(ctx); st.Open == nil || st.Open.Start != "22:50" {
		t.Fatalf("open = %+v", st.Open)
	}
	*e.now = at("2026-11-28", 10, 0) // Saturday
	if st, _ = e.s.AgentState(ctx); st.Workday {
		t.Fatal("Saturday is a workday")
	}
}

// Overtime notes never go to an LLM (PRD 6.12): neither package imports it.
func TestNoLLMImports(t *testing.T) {
	for _, dir := range []string{".", "../overtime"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"internal/llm", "internal/assist", "internal/search"} {
				if strings.Contains(string(b), bad) {
					t.Errorf("%s imports %s", f, bad)
				}
			}
		}
	}
}

func TestAgentClientIDMustBeAUUID(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"", "abc", "5b6f0f6e-0000-4000-8000-00000000000g", strings.Repeat("a", 80)} {
		_, err := e.s.AgentDo(context.Background(), AgentReq{ClientID: id, Text: "19:00-20:00 x"})
		var bad *worklog.InputError
		if !errors.As(err, &bad) || !strings.Contains(bad.Reason, "client_id") {
			t.Errorf("client id %q: %v", id, err)
		}
	}
	if len(e.month("2026-11")) != 0 {
		t.Fatal("stored with a bad client id")
	}
}
