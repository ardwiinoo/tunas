package lembur

import (
	"context"
	"fmt"
	"time"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/overtime"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

const (
	// fallbackHour is when the server asks about an overtime the laptop never closed.
	fallbackHour = 6
	// reportHour is when the month-end report goes out, on the last working day.
	reportHour = 17
)

// Run ticks every 30 seconds until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log().Warn("lembur tick failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick sends what is due: the "still running" nudge, the morning question
// about an overtime nobody closed, and the month-end report.
func (s *Service) Tick(ctx context.Context) error {
	if s.Send == nil {
		return nil
	}
	if err := s.tickRunning(ctx); err != nil {
		return err
	}
	return s.tickReport(ctx)
}

func (s *Service) tickRunning(ctx context.Context) error {
	open, ok, err := s.loadOpen(ctx)
	if err != nil || !ok {
		return err
	}
	now := s.now()
	started, err := open.StartedAt(s.WL.Loc)
	if err != nil {
		return nil // a broken record is left for /lembur batal
	}
	if !open.Reminded && now.Sub(started) > MaxRunning {
		open.Reminded = true
		if err := s.db().SetSetting(ctx, KeyOpen, open); err != nil { // marked first: never twice
			return err
		}
		text := fmt.Sprintf("🕗 Lembur masih berjalan sejak %s, selesai?", open.Start)
		return s.Send(ctx, bot.Reply{Text: text, Rows: runningRows()})
	}
	today := key(s.today())
	if open.Date >= today || now.Hour() < fallbackHour || open.Asked == today {
		return nil
	}
	return s.askFallback(ctx, open, started, now, today)
}

// lastActivity is the end of the latest minute with activity after since.
func (s *Service) lastActivity(ctx context.Context, since, until time.Time) (time.Time, bool, error) {
	bs, err := s.db().BucketsBetween(ctx, since, until)
	if err != nil {
		return time.Time{}, false, err
	}
	var last time.Time
	for _, b := range bs {
		if b.ActiveSeconds > 0 && b.Start.After(last) {
			last = b.Start
		}
	}
	if last.IsZero() {
		return time.Time{}, false, nil
	}
	return last.Add(time.Minute), true, nil
}

func (s *Service) askFallback(ctx context.Context, open overtime.Open, started, now time.Time, today string) error {
	open.Asked = today
	last, found, err := s.lastActivity(ctx, started, now)
	if err != nil {
		return err
	}
	when := "sejak " + open.Start
	if open.Date == key(s.today().AddDate(0, 0, -1)) {
		when = "sejak kemarin " + open.Start
	} else if d, perr := time.Parse(time.DateOnly, open.Date); perr == nil {
		when = fmt.Sprintf("sejak %s %s", overtime.DayLabel(d), open.Start)
	}
	var r bot.Reply
	if found {
		l := last.In(s.WL.Loc)
		open.Proposed = l.Format("2006-01-02 15:04")
		r = bot.Reply{
			Text: fmt.Sprintf("🕗 Lembur berjalan %s; aktivitas terakhir %s. Tutup di jam itu?", when, l.Format("15:04")),
			Rows: [][]bot.Button{{{Text: "✅ Tutup " + l.Format("15:04"), Data: "lm:ly"}, {Text: "Masih lanjut", Data: "lm:ln"}},
				{{Text: "🗑 Buang", Data: "lm:cxo"}}},
		}
	} else {
		open.Proposed = ""
		r = bot.Reply{
			Text: fmt.Sprintf("🕗 Lembur berjalan %s dan tidak ada aktivitas tercatat sesudahnya. Tentukan jam selesainya dengan /lembur selesai HH:MM, atau buang.", when),
			Rows: [][]bot.Button{{{Text: "🗑 Buang", Data: "lm:cxo"}}},
		}
	}
	if err := s.db().SetSetting(ctx, KeyOpen, open); err != nil { // marked first: asked once
		return err
	}
	return s.Send(ctx, r)
}

// fallbackAnswer handles "Tutup <jam>" (yes) and "Masih lanjut" (no).
func (s *Service) fallbackAnswer(ctx context.Context, yes bool) bot.Reply {
	open, ok, err := s.loadOpen(ctx)
	if err != nil {
		return s.fail("open", err)
	}
	if !ok {
		return bot.Reply{Text: "Tidak ada lembur yang berjalan lagi."}
	}
	if !yes {
		return bot.Reply{Text: "Oke, lembur dibiarkan berjalan. Akhiri dengan /lembur selesai HH:MM."}
	}
	p, perr := time.ParseInLocation("2006-01-02 15:04", open.Proposed, s.WL.Loc)
	if perr != nil {
		return bot.Reply{Text: "Jam aktivitas terakhirnya tidak tersedia. Pakai /lembur selesai HH:MM."}
	}
	return s.finish(ctx, overtime.FormatClock(minutesOf(p)), s.now(), "telegram", "", true).Reply
}

// lastWorkday is the last working day of the month of d.
func lastWorkday(rules worklog.Rules, d time.Time) time.Time {
	last := time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC)
	for x := last; x.Month() == d.Month(); x = x.AddDate(0, 0, -1) {
		if rules.IsWorkday(x) {
			return x
		}
	}
	return last
}

func (s *Service) tickReport(ctx context.Context) error {
	if !s.flag(ctx, KeyReport, true) || s.now().Hour() < reportHour {
		return nil
	}
	today := s.today()
	from, to := monthBounds(today)
	rules, err := s.WL.Rules(ctx, from, to)
	if err != nil {
		return err
	}
	if !lastWorkday(rules, today).Equal(today) {
		return nil
	}
	month := from.Format(monthLayout)
	var sent string
	if _, err := s.db().GetSetting(ctx, KeyReportSent, &sent); err != nil || sent == month {
		return err
	}
	if err := s.db().SetSetting(ctx, KeyReportSent, month); err != nil { // marked first: once
		return err
	}
	text, es, err := s.MonthText(ctx, from)
	if err != nil || len(es) == 0 {
		return err // a month without overtime sends nothing
	}
	if len([]rune(text)) > worklog.TelegramLimit && s.SendDoc != nil {
		return s.SendDoc(ctx, "lembur-"+month+".md", []byte(text+"\n"), "Rekap lembur "+overtime.MonthTitle(from))
	}
	return s.Send(ctx, bot.Reply{Text: "📅 Rekap akhir bulan\n" + text})
}
