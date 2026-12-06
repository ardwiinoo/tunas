// Package lembur is the server side of the overtime notes (PRD 6.12, 6.13):
// /lembur on Telegram, the laptop endpoints and the scheduled messages. The
// rules themselves (time ranges, durations, overlaps) are in internal/overtime.
// Overtime notes never reach an LLM.
package lembur

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/overtime"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

// Settings keys.
const (
	KeyOpen       = "overtime.open"        // the running overtime (overtime.Open)
	KeySeen       = "overtime.seen"        // client ids of laptop operations already applied
	KeyReport     = "overtime.report"      // month-end report (default on)
	KeyReportSent = "overtime.report_sent" // "YYYY-MM" of the last report
	KeyRemind     = "overtime.remind"      // the laptop asks about overtime (default off)
	KeyRemindOff  = "overtime.remind_off"  // ... also on days off (default off)
	KeyGrace      = "lembur.grace_minutes" // minutes after work.end before asking
	DefaultGrace  = 15
)

// Pending kinds (bot_pending.kind); handled through worklog.Service.ExtraPending.
const (
	pendingNote = "lembur.note"
	pendingEdit = "lembur.edit"
	pendingTTL  = 30 * time.Minute
	maxSeen     = 50
	// MaxRunning is how long one overtime may run before the owner is asked.
	MaxRunning = time.Duration(overtime.MaxMinutes) * time.Minute
	// confirmFlag is added by the laptop to approve a question it was asked.
	confirmFlag = "--ya"
	backLabel   = "◀ Kembali"
	reMonthExpr = `^\d{4}-(0[1-9]|1[0-2])$`
	monthLayout = "2006-01"
)

var reMonth = regexp.MustCompile(reMonthExpr)

// Service is /lembur.
type Service struct {
	WL *worklog.Service
	// Send posts a message and SendDoc a file; both optional.
	Send    func(ctx context.Context, r bot.Reply) error
	SendDoc func(ctx context.Context, name string, data []byte, caption string) error
}

func (s *Service) db() *store.DB    { return s.WL.DB }
func (s *Service) now() time.Time   { return s.WL.Now().In(s.WL.Loc) }
func (s *Service) today() time.Time { return worklog.LocalDate(s.WL.Now(), s.WL.Loc) }

func (s *Service) fail(op string, err error) bot.Reply {
	s.WL.Log.Error("lembur failed", "op", op, "err", err)
	return bot.Reply{Text: "Maaf, ada gangguan saat membaca/menyimpan lembur. Coba lagi sebentar."}
}

func (s *Service) log() *slog.Logger { return s.WL.Log }

func monthBounds(m time.Time) (time.Time, time.Time) {
	from := time.Date(m.Year(), m.Month(), 1, 0, 0, 0, 0, time.UTC)
	return from, from.AddDate(0, 1, 0)
}

func key(d time.Time) string { return d.Format(time.DateOnly) }

func newToken() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// kindFunc builds the weekend/holiday lookup for [from, to) from the same
// calendar the worklog uses (national holidays, /libur and /kerja).
func (s *Service) kindFunc(ctx context.Context, from, to time.Time) (overtime.DayKind, error) {
	rules, err := s.WL.Rules(ctx, from, to)
	if err != nil {
		return nil, err
	}
	return func(d time.Time) (bool, string) {
		switch rules.Kind(d) {
		case worklog.Weekend:
			return true, ""
		case worklog.Holiday:
			if rules.Overrides[key(d)] == "off" {
				return true, ""
			}
			for _, h := range rules.Holidays[key(d)] {
				if h.Type == "holiday" {
					return true, h.Name
				}
			}
			return true, ""
		}
		return false, ""
	}, nil
}

func toEntry(e store.OvertimeEntry) overtime.Entry {
	st, _ := overtime.ParseHM(e.Start)
	en, _ := overtime.ParseHM(e.End)
	return overtime.Entry{ID: e.ID, Date: e.Date, Range: overtime.Range{Start: st, End: en}, Minutes: e.Minutes, Note: e.Note}
}

func savedLine(e store.OvertimeEntry) string {
	oe := toEntry(e)
	return fmt.Sprintf("%s, %s (%s)", overtime.DayLabel(oe.Date), oe.Range.Format(), overtime.FormatDuration(oe.Minutes))
}

// ---- settings -------------------------------------------------------------

func (s *Service) flag(ctx context.Context, key string, def bool) bool {
	v := def
	if _, err := s.db().GetSetting(ctx, key, &v); err != nil {
		s.log().Warn("lembur setting read failed", "key", key, "err", err)
		return def
	}
	return v
}

func (s *Service) loadOpen(ctx context.Context) (overtime.Open, bool, error) {
	var o overtime.Open
	found, err := s.db().GetSetting(ctx, KeyOpen, &o)
	if err != nil || !found || o.Start == "" {
		return overtime.Open{}, false, err
	}
	return o, true, nil
}

func (s *Service) seen(ctx context.Context, id string) bool {
	if id == "" {
		return false
	}
	var ids []string
	if _, err := s.db().GetSetting(ctx, KeySeen, &ids); err != nil {
		return false
	}
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func (s *Service) markSeen(ctx context.Context, id string) {
	if id == "" {
		return
	}
	var ids []string
	_, _ = s.db().GetSetting(ctx, KeySeen, &ids)
	ids = append(ids, id)
	if len(ids) > maxSeen {
		ids = ids[len(ids)-maxSeen:]
	}
	if err := s.db().SetSetting(ctx, KeySeen, ids); err != nil {
		s.log().Warn("lembur seen list not saved", "err", err)
	}
}

// ---- checks ---------------------------------------------------------------

// draft is a note about to be stored.
type draft struct {
	ID       int64 // set when editing (excluded from the overlap check)
	Date     time.Time
	Range    overtime.Range
	Note     string
	Source   string
	ClientID string
	// SkipConfirm: the owner already approved the question.
	SkipConfirm bool
	// CloseOpen: ends the running overtime when saved.
	CloseOpen bool
}

// check validates a draft. A non-empty confirm is a question the owner must
// answer before it is stored; err is a rejection with the reason.
func (s *Service) check(ctx context.Context, d draft) (span overtime.Span, confirm string, err error) {
	if span, err = overtime.Measure(d.Range); err != nil {
		return span, "", rejection(err.Error())
	}
	near, err := s.db().OvertimeNear(ctx, d.Date)
	if err != nil {
		return span, "", err
	}
	mine := overtime.At(d.Date, d.Range)
	for _, e := range near {
		if e.ID == d.ID {
			continue
		}
		if mine.Overlaps(overtime.At(e.Date, toEntry(e).Range)) {
			return span, "", rejection("tumpang tindih dengan lembur lain: " + savedLine(e))
		}
	}
	if d.SkipConfirm {
		return span, "", nil
	}
	var q []string
	if span.NextDay {
		q = append(q, fmt.Sprintf("Berakhir besok %s", overtime.FormatClock(d.Range.End)))
	}
	if span.Short() {
		q = append(q, fmt.Sprintf("Durasinya hanya %s", overtime.FormatDuration(span.Minutes)))
	}
	if len(q) > 0 {
		confirm = strings.Join(q, " dan ") + ", benar?"
	}
	return span, confirm, nil
}

func (s *Service) store(ctx context.Context, d draft, span overtime.Span) (store.OvertimeEntry, bool, error) {
	e, dup, err := s.db().AddOvertime(ctx, store.OvertimeEntry{
		Date: d.Date, Start: overtime.FormatClock(d.Range.Start), End: overtime.FormatClock(d.Range.End),
		Minutes: span.Minutes, Note: d.Note, Source: d.Source, ClientID: d.ClientID,
	})
	if err != nil {
		return e, false, err
	}
	if d.CloseOpen && !dup {
		if err := s.db().DeleteSetting(ctx, KeyOpen); err != nil {
			s.log().Warn("running overtime not cleared", "err", err)
		}
	}
	return e, dup, nil
}

type confirmPayload struct {
	Date      string `json:"date"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Note      string `json:"note"`
	CloseOpen bool   `json:"close_open,omitempty"`
}

func (s *Service) askConfirm(ctx context.Context, d draft, question string) bot.Reply {
	tok := newToken()
	p := confirmPayload{Date: key(d.Date), Start: d.Range.Start, End: d.Range.End, Note: d.Note, CloseOpen: d.CloseOpen}
	if err := s.db().SaveBatchPreview(ctx, "lm"+tok, p, s.WL.Now().Add(pendingTTL)); err != nil {
		return s.fail("confirm", err)
	}
	return bot.Reply{
		Text: fmt.Sprintf("🕗 %s, %s\n%s", overtime.DayLabel(d.Date), d.Range.Format(), question),
		Rows: [][]bot.Button{{{Text: "✅ Ya", Data: "lm:cy:" + tok}, {Text: "Batal", Data: "lm:cn:" + tok}}},
	}
}

func (s *Service) savedReply(e store.OvertimeEntry) bot.Reply {
	text := "✅ Lembur tersimpan: " + savedLine(e)
	if e.Note != "" {
		text += "\n" + e.Note
	}
	return bot.Reply{Text: text, Rows: [][]bot.Button{{
		{Text: "↩️ Batalkan", Data: fmt.Sprintf("lm:u:%d", e.ID)},
		{Text: "✏️ Catatan", Data: fmt.Sprintf("lm:n:%d", e.ID)},
	}}}
}

// ---- Telegram -------------------------------------------------------------

const usage = "Pakai:\n/lembur 19:00-22:30 catatan (hari ini)\n/lembur kemarin 19:00-22:30 catatan\n/lembur 2026-11-27 18:00-21:00\n" +
	"/lembur mulai [19:00] · /lembur selesai [22:30] · /lembur batal\n/lembur (bulan ini) · /lembur 2026-10 · /lembur bulan lalu\n" +
	"/lembur laporan on|off · /lembur ingatkan on|off|libur on|libur off"

// Command handles /lembur.
func (s *Service) Command(ctx context.Context, args string) bot.Reply {
	args = strings.TrimSpace(args)
	f := strings.Fields(strings.ToLower(args))
	rest := ""
	if len(f) > 0 {
		rest = strings.TrimSpace(args[len(f[0]):])
	}
	switch {
	case len(f) == 0:
		return s.monthReply(ctx, s.today())
	case f[0] == "bulan" && len(f) == 2 && f[1] == "lalu":
		return s.monthReply(ctx, s.today().AddDate(0, -1, 0))
	case f[0] == "bulan" && len(f) == 2 && f[1] == "ini":
		return s.monthReply(ctx, s.today())
	case len(f) == 1 && reMonth.MatchString(f[0]):
		t, _ := time.Parse(monthLayout, f[0])
		return s.monthReply(ctx, t)
	case f[0] == "mulai":
		return s.start(ctx, rest, s.now(), "").Reply
	case f[0] == "selesai":
		return s.finish(ctx, rest, s.now(), "telegram", "", false).Reply
	case f[0] == "batal" && len(f) == 1:
		return s.cancel(ctx).Reply
	case f[0] == "laporan", f[0] == "ingatkan":
		return s.settings(ctx, f)
	case f[0] == "bantuan" || f[0] == "help":
		return bot.Reply{Text: usage}
	}
	return s.add(ctx, args, s.today(), "telegram", "", false).Reply
}

// outcome is the result of one operation, for Telegram (Reply) and the laptop (Text).
type outcome struct {
	Reply     bot.Reply
	Text      string
	Entry     *store.OvertimeEntry
	Duplicate bool
	// Bad is a rejection the owner has to fix; Confirm a question that needs a yes.
	Bad     string
	Confirm string
}

func bad(msg string) outcome {
	return outcome{Reply: bot.Reply{Text: "❌ " + msg}, Text: msg, Bad: msg}
}

// add reads "[date] range [note]" and stores it (or asks first).
func (s *Service) add(ctx context.Context, args string, today time.Time, source, clientID string, approved bool) outcome {
	args = strings.TrimSpace(args)
	if strings.HasSuffix(args, confirmFlag) && source == "agent" {
		approved, args = true, strings.TrimSpace(strings.TrimSuffix(args, confirmFlag))
	}
	req, err := overtime.ParseRequest(args, today)
	if err != nil {
		return bad(err.Error() + "\n\n" + usage)
	}
	d := draft{Date: req.Date, Range: req.Range, Note: req.Note, Source: source, ClientID: clientID, SkipConfirm: approved}
	return s.commit(ctx, d)
}

func (s *Service) commit(ctx context.Context, d draft) outcome {
	span, confirm, err := s.check(ctx, d)
	if err != nil {
		var rj rejection
		if errors.As(err, &rj) {
			return bad(err.Error())
		}
		return outcome{Reply: s.fail("check", err), Text: serverTrouble, Bad: serverTrouble}
	}
	if confirm != "" {
		o := outcome{Confirm: confirm, Text: confirm}
		if d.Source == "agent" {
			return outcome{Bad: confirm + " Kirim ulang dengan akhiran " + confirmFlag + " bila benar.", Text: confirm,
				Reply: bot.Reply{Text: confirm}}
		}
		o.Reply = s.askConfirm(ctx, d, confirm)
		return o
	}
	e, dup, err := s.store(ctx, d, span)
	if err != nil {
		return outcome{Reply: s.fail("add", err), Text: serverTrouble, Bad: serverTrouble}
	}
	r := s.savedReply(e)
	return outcome{Reply: r, Text: "Lembur tersimpan: " + savedLine(e), Entry: &e, Duplicate: dup}
}

// rejection is a problem the owner can fix (as opposed to a database failure).
type rejection string

func (r rejection) Error() string { return string(r) }

// ---- running overtime -------------------------------------------------------

func minutesOf(t time.Time) int { return t.Hour()*60 + t.Minute() }

func (s *Service) start(ctx context.Context, args string, now time.Time, clientID string) outcome {
	if open, ok, err := s.loadOpen(ctx); err != nil {
		return outcome{Reply: s.fail("open", err), Text: serverTrouble, Bad: serverTrouble}
	} else if ok {
		msg := fmt.Sprintf("Lembur sudah berjalan sejak %s. Akhiri dengan /lembur selesai atau buang dengan /lembur batal.", open.Start)
		return outcome{Reply: bot.Reply{Text: "⚠️ " + msg, Rows: runningRows()}, Text: msg, Bad: msg}
	}
	m, rest, ok, err := overtime.ParseLeadingClock(args)
	if err != nil {
		return bad(err.Error())
	}
	nowMin := minutesOf(now)
	if !ok {
		m = nowMin
	} else if m > nowMin {
		return bad("jam mulai " + overtime.FormatClock(m) + " belum terjadi hari ini")
	}
	note, err := overtime.CleanNote(rest)
	if err != nil {
		return bad(err.Error())
	}
	open := overtime.Open{Date: key(worklog.LocalDate(now, s.WL.Loc)), Start: overtime.FormatClock(m), Note: note}
	if err := s.db().SetSetting(ctx, KeyOpen, open); err != nil {
		return outcome{Reply: s.fail("open", err), Text: serverTrouble, Bad: serverTrouble}
	}
	s.markSeen(ctx, clientID)
	text := fmt.Sprintf("▶️ Lembur dimulai %s. Selesaikan dengan /lembur selesai.", open.Start)
	return outcome{Reply: bot.Reply{Text: text, Rows: runningRows()}, Text: text}
}

func runningRows() [][]bot.Button {
	return [][]bot.Button{{{Text: "⏹ Selesai sekarang", Data: "lm:fin"}, {Text: "🗑 Batalkan", Data: "lm:cxo"}}}
}

func (s *Service) finish(ctx context.Context, args string, now time.Time, source, clientID string, approved bool) outcome {
	open, ok, err := s.loadOpen(ctx)
	if err != nil {
		return outcome{Reply: s.fail("open", err), Text: serverTrouble, Bad: serverTrouble}
	}
	if !ok {
		return bad("tidak ada lembur yang berjalan. Mulai dengan /lembur mulai.")
	}
	if source == "agent" && strings.HasSuffix(strings.TrimSpace(args), confirmFlag) {
		approved, args = true, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(args), confirmFlag))
	}
	endMin, rest, explicit, err := overtime.ParseLeadingClock(args)
	if err != nil {
		return bad(err.Error())
	}
	if !explicit {
		endMin = minutesOf(now)
	}
	startMin, err := overtime.ParseHM(open.Start)
	if err != nil {
		return bad("lembur berjalan rusak; buang dengan /lembur batal")
	}
	extra, err := overtime.CleanNote(rest)
	if err != nil {
		return bad(err.Error())
	}
	note := strings.TrimSpace(open.Note + " " + extra)
	date, _ := time.Parse(time.DateOnly, open.Date)
	d := draft{Date: date, Range: overtime.Range{Start: startMin, End: endMin}, Note: note,
		Source: source, ClientID: clientID, SkipConfirm: approved || !explicit, CloseOpen: true}
	if !explicit {
		// ending "now" is natural, even after midnight; only a too-short one is asked about
		d.SkipConfirm = approved
		if span, merr := overtime.Measure(d.Range); merr == nil && !span.Short() {
			d.SkipConfirm = true
		}
	}
	out := s.commit(ctx, d)
	if out.Bad != "" && strings.Contains(out.Bad, "melebihi batas") {
		hint := "Lembur ini sudah lewat batas 16 jam, jadi jam selesainya perlu kamu tentukan: /lembur selesai HH:MM."
		out.Bad += "\n" + hint
		out.Reply = bot.Reply{Text: "❌ " + out.Bad}
		out.Text = out.Bad
	}
	if out.Entry != nil {
		s.markSeen(ctx, clientID)
	}
	return out
}

func (s *Service) cancel(ctx context.Context) outcome {
	open, ok, err := s.loadOpen(ctx)
	if err != nil {
		return outcome{Reply: s.fail("open", err), Text: serverTrouble, Bad: serverTrouble}
	}
	if !ok {
		return bad("tidak ada lembur yang berjalan.")
	}
	if err := s.db().DeleteSetting(ctx, KeyOpen); err != nil {
		return outcome{Reply: s.fail("open", err), Text: serverTrouble, Bad: serverTrouble}
	}
	text := fmt.Sprintf("🗑 Lembur yang berjalan sejak %s dibuang (tidak disimpan).", open.Start)
	return outcome{Reply: bot.Reply{Text: text}, Text: text}
}

// ---- settings commands ----------------------------------------------------------

func onOff(v bool) string { return map[bool]string{true: "on", false: "off"}[v] }

func (s *Service) settings(ctx context.Context, f []string) bot.Reply {
	set := func(key string, v bool) bot.Reply {
		if err := s.db().SetSetting(ctx, key, v); err != nil {
			return s.fail("settings", err)
		}
		return s.settingsText(ctx, "✅ Tersimpan.\n")
	}
	arg := func(i int) string {
		if len(f) > i {
			return f[i]
		}
		return ""
	}
	switch f[0] {
	case "laporan":
		if a := arg(1); len(f) == 2 && (a == "on" || a == "off") {
			return set(KeyReport, a == "on")
		}
	case "ingatkan":
		switch {
		case len(f) == 1:
			return s.settingsText(ctx, "")
		case len(f) == 2 && (f[1] == "on" || f[1] == "off"):
			return set(KeyRemind, f[1] == "on")
		case len(f) == 3 && f[1] == "libur" && (f[2] == "on" || f[2] == "off"):
			return set(KeyRemindOff, f[2] == "on")
		}
	}
	return bot.Reply{Text: usage}
}

func (s *Service) settingsText(ctx context.Context, prefix string) bot.Reply {
	return bot.Reply{Text: fmt.Sprintf("%s🕗 Pengaturan lembur\nLaporan akhir bulan: %s\nTanya lembur di laptop: %s (hari libur: %s)\n"+
		"Jam kerja dari /jamkerja; bertanya setelah jam pulang + %d menit bila kamu masih aktif.",
		prefix, onOff(s.flag(ctx, KeyReport, true)), onOff(s.flag(ctx, KeyRemind, false)), onOff(s.flag(ctx, KeyRemindOff, false)), s.grace(ctx))}
}

func (s *Service) grace(ctx context.Context) int {
	g := DefaultGrace
	if _, err := s.db().GetSetting(ctx, KeyGrace, &g); err != nil || g < 0 || g > 240 {
		return DefaultGrace
	}
	return g
}

// ---- month view -------------------------------------------------------------------

// MonthText is the summary of a month as plain text.
func (s *Service) MonthText(ctx context.Context, month time.Time) (string, []store.OvertimeEntry, error) {
	from, to := monthBounds(month)
	es, err := s.db().OvertimeBetween(ctx, from, to)
	if err != nil {
		return "", nil, err
	}
	kind, err := s.kindFunc(ctx, from, to)
	if err != nil {
		return "", nil, err
	}
	oes := make([]overtime.Entry, len(es))
	for i, e := range es {
		oes[i] = toEntry(e)
	}
	return overtime.MonthText(from, oes, kind), es, nil
}

func (s *Service) monthReply(ctx context.Context, month time.Time) bot.Reply {
	from, _ := monthBounds(month)
	text, es, err := s.MonthText(ctx, from)
	if err != nil {
		return s.fail("month", err)
	}
	r := bot.Reply{Text: text}
	if open, ok, _ := s.loadOpen(ctx); ok && from.Equal(firstOfMonth(s.today())) {
		r.Text += fmt.Sprintf("\n\n▶️ Sedang berjalan sejak %s (belum dihitung)", open.Start)
	}
	if len([]rune(r.Text)) > worklog.TelegramLimit {
		name := "lembur-" + from.Format(monthLayout) + ".md"
		if s.SendDoc != nil {
			if err := s.SendDoc(ctx, name, []byte(r.Text+"\n"), "Rekap lembur "+overtime.MonthTitle(from)); err != nil {
				s.log().Warn("lembur document not sent", "err", err)
			}
		}
		r.Text = fmt.Sprintf("🕗 Lembur %s: %d kali. Rekapnya panjang, dikirim sebagai dokumen %s.", overtime.MonthTitle(from), len(es), name)
	}
	const maxButtons = 31
	for i, e := range es {
		if i == maxButtons {
			break
		}
		oe := toEntry(e)
		r.Rows = append(r.Rows, []bot.Button{{
			Text: fmt.Sprintf("%s %s", overtime.DayLabel(oe.Date), oe.Range.Format()),
			Data: fmt.Sprintf("lm:e:%d", e.ID),
		}})
	}
	nav := []bot.Button{{Text: "◀ " + overtime.MonthTitle(from.AddDate(0, -1, 0)), Data: "lm:m:" + from.AddDate(0, -1, 0).Format(monthLayout)}}
	if from.Before(firstOfMonth(s.today())) {
		nav = append(nav, bot.Button{Text: overtime.MonthTitle(from.AddDate(0, 1, 0)) + " ▶", Data: "lm:m:" + from.AddDate(0, 1, 0).Format(monthLayout)})
	}
	r.Rows = append(r.Rows, nav)
	// the time picker of Fase 18 (its button opens the two steps: start, end, then the day)
	r.Rows = append(r.Rows, []bot.Button{{Text: "➕ Catat", Data: "tp:lbr:::go"}})
	return r
}

func firstOfMonth(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// RekapLine is the line /rekap adds ("" when the month has no overtime).
func (s *Service) RekapLine(ctx context.Context, month time.Time) string {
	from, to := monthBounds(month)
	es, err := s.db().OvertimeBetween(ctx, from, to)
	if err != nil || len(es) == 0 {
		return ""
	}
	total := 0
	for _, e := range es {
		total += e.Minutes
	}
	return fmt.Sprintf("Lembur: %d kali, %s", len(es), overtime.FormatDuration(total))
}

// ---- callbacks ------------------------------------------------------------------

func (s *Service) detail(ctx context.Context, id int64) bot.Reply {
	e, err := s.db().OvertimeByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return bot.Reply{Text: "Catatan lembur itu sudah tidak ada.", Rows: [][]bot.Button{{{Text: "🕗 Bulan ini", Data: "lm:m:" + s.today().Format(monthLayout)}}}}
	}
	if err != nil {
		return s.fail("detail", err)
	}
	text := "🕗 " + savedLine(e)
	if e.Note != "" {
		text += "\n" + e.Note
	} else {
		text += "\n(belum ada catatan)"
	}
	return bot.Reply{Text: text, Rows: [][]bot.Button{
		{{Text: "✏️ Edit", Data: fmt.Sprintf("lm:ed:%d", id)}, {Text: "🗑 Hapus", Data: fmt.Sprintf("lm:dl:%d", id)}},
		{{Text: backLabel, Data: "lm:m:" + e.Date.Format(monthLayout)}},
	}}
}

// Callback handles lm:* buttons (the bot has checked the owner already).
func (s *Service) Callback(ctx context.Context, data string) (bot.Reply, bool) {
	rest, ok := strings.CutPrefix(data, "lm:")
	if !ok {
		return bot.Reply{}, false
	}
	verb, arg, _ := strings.Cut(rest, ":")
	id, _ := strconv.ParseInt(arg, 10, 64)
	switch verb {
	case "m":
		t, err := time.Parse(monthLayout, arg)
		if err != nil {
			return bot.Reply{Keep: true}, true
		}
		return s.monthReply(ctx, t), true
	case "e":
		return s.detail(ctx, id), true
	case "u": // undo right after saving
		return s.deleteNow(ctx, id, "↩️ Dibatalkan, lembur tadi dihapus."), true
	case "dl":
		e, err := s.db().OvertimeByID(ctx, id)
		if err != nil {
			return s.detail(ctx, id), true
		}
		return bot.Reply{Text: "🗑 Hapus lembur ini?\n" + savedLine(e), Rows: [][]bot.Button{{
			{Text: "🗑 Ya, hapus", Data: fmt.Sprintf("lm:dy:%d", id)}, {Text: "Batal", Data: fmt.Sprintf("lm:e:%d", id)}}}}, true
	case "dy":
		return s.deleteNow(ctx, id, "🗑 Lembur dihapus."), true
	case "n", "ed":
		return s.askText(ctx, verb, id), true
	case "cy", "cn":
		return s.confirmReply(ctx, verb == "cy", arg), true
	case "fin":
		return s.finish(ctx, "", s.now(), "telegram", "", false).Reply, true
	case "cxo":
		return s.cancel(ctx).Reply, true
	case "ly", "ln":
		return s.fallbackAnswer(ctx, verb == "ly"), true
	}
	return bot.Reply{Keep: true}, true
}

func (s *Service) deleteNow(ctx context.Context, id int64, text string) bot.Reply {
	e, err := s.db().DeleteOvertime(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return s.fail("delete", err)
	}
	r := bot.Reply{Text: text}
	if err == nil {
		r.Rows = [][]bot.Button{{{Text: "🕗 Lihat bulannya", Data: "lm:m:" + e.Date.Format(monthLayout)}}}
	}
	return r
}

func (s *Service) askText(ctx context.Context, verb string, id int64) bot.Reply {
	e, err := s.db().OvertimeByID(ctx, id)
	if err != nil {
		return s.detail(ctx, id)
	}
	kind, prompt := pendingNote, "✏️ Kirim catatan untuk lembur ini (satu pesan; berlaku 30 menit)."
	if verb == "ed" {
		kind = pendingEdit
		prompt = "✏️ Kirim jam baru (mis. 19:00-22:00, catatan tetap) atau catatan baru (teks biasa). Berlaku 30 menit."
	}
	if err := s.db().SetPending(ctx, s.WL.ChatID, kind, map[string]int64{"id": id}, s.WL.Now().Add(pendingTTL)); err != nil {
		return s.fail("pending", err)
	}
	return bot.Reply{Text: prompt + "\n" + savedLine(e), Rows: [][]bot.Button{{{Text: "❌ Batal", Data: fmt.Sprintf("lm:e:%d", id)}}}}
}

func (s *Service) confirmReply(ctx context.Context, yes bool, tok string) bot.Reply {
	raw, ok, err := s.db().TakeBatchPreview(ctx, "lm"+tok, s.WL.Now())
	if err != nil {
		return s.fail("confirm", err)
	}
	if !ok {
		return bot.Reply{Text: "Pertanyaan itu sudah kedaluwarsa atau sudah dijawab. Catat lagi ya."}
	}
	if !yes {
		return bot.Reply{Text: "Oke, tidak disimpan."}
	}
	var p confirmPayload
	date, derr := time.Parse(time.DateOnly, "")
	if json.Unmarshal(raw, &p) != nil {
		return bot.Reply{Text: "Data konfirmasi rusak. Catat lagi ya."}
	}
	if date, derr = time.Parse(time.DateOnly, p.Date); derr != nil || date.After(s.today()) {
		return bot.Reply{Text: "Tanggalnya tidak valid. Catat lagi ya."}
	}
	d := draft{Date: date, Range: overtime.Range{Start: p.Start, End: p.End}, Note: p.Note, Source: "telegram", SkipConfirm: true, CloseOpen: p.CloseOpen}
	return s.commit(ctx, d).Reply
}

// PendingText answers a text that follows ✏️ Catatan / ✏️ Edit (wired to
// worklog.Service.ExtraPending).
func (s *Service) PendingText(ctx context.Context, kind string, raw []byte, text string) (bot.Reply, bool) {
	if kind != pendingNote && kind != pendingEdit {
		return bot.Reply{}, false
	}
	var p struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &p)
	again := func(msg string) (bot.Reply, bool) {
		_ = s.db().SetPending(ctx, s.WL.ChatID, kind, p, s.WL.Now().Add(pendingTTL))
		return bot.Reply{Text: "❌ " + msg + " Kirim lagi ya."}, true
	}
	e, err := s.db().OvertimeByID(ctx, p.ID)
	if errors.Is(err, store.ErrNotFound) {
		return bot.Reply{Text: "Catatan lembur itu sudah tidak ada."}, true
	}
	if err != nil {
		return s.fail("pending", err), true
	}
	e, err = s.applyEdit(ctx, e, text, kind == pendingNote)
	var rj rejection
	if errors.As(err, &rj) {
		return again(err.Error())
	}
	if err != nil {
		return s.fail("update", err), true
	}
	return bot.Reply{Text: "✏️ Diubah: " + savedLine(e), Rows: [][]bot.Button{{{Text: "🕗 Lihat bulannya", Data: "lm:m:" + e.Date.Format(monthLayout)}}}}, true
}

// serverTrouble is the short text for a database failure.
const serverTrouble = "gangguan di server"

// applyEdit rewrites an entry from owner text: a time range (the note stays
// unless text follows it), or - when noteOnly or the text has no range - a
// new note. Problems the owner can fix come back as a rejection.
func (s *Service) applyEdit(ctx context.Context, e store.OvertimeEntry, text string, noteOnly bool) (store.OvertimeEntry, error) {
	note, rng := e.Note, toEntry(e).Range
	var err error
	if noteOnly {
		if note, err = overtime.CleanNote(text); err != nil {
			return e, rejection(err.Error())
		}
	} else {
		newR, rest, rerr := overtime.ParseRange(text)
		switch {
		case rerr == nil:
			rng = newR
			if strings.TrimSpace(rest) != "" {
				if note, err = overtime.CleanNote(rest); err != nil {
					return e, rejection(err.Error())
				}
			}
		case errors.Is(rerr, overtime.ErrNoRange):
			if note, err = overtime.CleanNote(text); err != nil {
				return e, rejection(err.Error())
			}
		default:
			return e, rejection(rerr.Error())
		}
	}
	span, _, err := s.check(ctx, draft{ID: e.ID, Date: e.Date, Range: rng, SkipConfirm: true})
	if err != nil {
		return e, err
	}
	e.Start, e.End, e.Minutes, e.Note = overtime.FormatClock(rng.Start), overtime.FormatClock(rng.End), span.Minutes, note
	return s.db().UpdateOvertime(ctx, e, s.WL.Now())
}
