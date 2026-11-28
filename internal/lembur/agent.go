package lembur

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/overtime"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

var reUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// AgentReq is one overtime operation from the laptop (bubble, tray or the
// offline queue). Text is what followed /lembur; Date and At are the laptop's
// local day and moment when the owner typed it, so a command that waited in
// the queue still means "today" and "now" as the owner saw them.
type AgentReq struct {
	ClientID string
	Text     string
	Date     string
	At       time.Time
}

// AgentResult is the answer shown in the bubble.
type AgentResult struct {
	Text      string
	ID        int64
	Duplicate bool
}

// AgentDo runs a write operation (add, mulai, selesai, batal, laporan,
// ingatkan). A resend with the same ClientID changes nothing. A rejection is
// a *worklog.InputError carrying the reason.
func (s *Service) AgentDo(ctx context.Context, req AgentReq) (AgentResult, error) {
	if !reUUID.MatchString(req.ClientID) {
		return AgentResult{}, &worklog.InputError{Reason: "client_id harus UUID"}
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return AgentResult{}, &worklog.InputError{Reason: "isi perintahnya kosong; contoh: 19:00-22:30 deploy"}
	}
	if s.seen(ctx, req.ClientID) {
		return AgentResult{Text: "Sudah tercatat sebelumnya.", Duplicate: true}, nil
	}
	today := s.today()
	if req.Date != "" {
		d, err := time.Parse(time.DateOnly, req.Date)
		if err != nil {
			return AgentResult{}, &worklog.InputError{Reason: "tanggal harus YYYY-MM-DD"}
		}
		if d.Before(today) {
			today = d // typed on an earlier day, sent later
		}
	}
	now := s.now()
	if !req.At.IsZero() && req.At.Before(now) {
		now = req.At.In(s.WL.Loc)
	}
	first, rest, _ := strings.Cut(text, " ")
	var out outcome
	switch strings.ToLower(first) {
	case "mulai":
		out = s.start(ctx, rest, now, req.ClientID)
	case "selesai":
		out = s.finish(ctx, rest, now, "agent", req.ClientID, false)
	case "batal":
		out = s.cancel(ctx)
		if out.Bad == "" {
			s.markSeen(ctx, req.ClientID)
		}
	case "laporan", "ingatkan":
		r := s.settings(ctx, strings.Fields(strings.ToLower(text)))
		if strings.HasPrefix(r.Text, "Pakai:") {
			return AgentResult{}, &worklog.InputError{Reason: "pakai: laporan on|off · ingatkan on|off"}
		}
		s.markSeen(ctx, req.ClientID)
		return AgentResult{Text: r.Text}, nil
	default:
		out = s.add(ctx, text, today, "agent", req.ClientID, false)
		if out.Entry != nil {
			s.markSeen(ctx, req.ClientID)
		}
	}
	if out.Bad != "" {
		return AgentResult{}, &worklog.InputError{Reason: out.Bad}
	}
	res := AgentResult{Text: out.Text, Duplicate: out.Duplicate}
	if out.Entry != nil {
		res.ID = out.Entry.ID
	}
	return res, nil
}

// AgentState is what the laptop needs to decide whether to ask about
// overtime (PRD 6.13); it is part of GET /v1/agent/state.
type AgentState struct {
	WorkStart string     `json:"work_start"`
	WorkEnd   string     `json:"work_end"`
	Workday   bool       `json:"workday"`
	Remind    bool       `json:"remind"`
	RemindOff bool       `json:"remind_off"` // also ask on days off
	Grace     int        `json:"grace_minutes"`
	Open      *OpenState `json:"open,omitempty"`
	Covered   bool       `json:"covered"` // an overtime note already covers this moment
}

// OpenState is the running overtime.
type OpenState struct {
	Date  string `json:"date"`
	Start string `json:"start"`
}

// AgentState collects the values above.
func (s *Service) AgentState(ctx context.Context) (AgentState, error) {
	wh, err := s.WL.WorkHours(ctx)
	if err != nil {
		return AgentState{}, err
	}
	today := s.today()
	rules, err := s.WL.Rules(ctx, today, today.AddDate(0, 0, 1))
	if err != nil {
		return AgentState{}, err
	}
	st := AgentState{WorkStart: wh.Start, WorkEnd: wh.End, Workday: rules.IsWorkday(today),
		Remind: s.flag(ctx, KeyRemind, false), RemindOff: s.flag(ctx, KeyRemindOff, false), Grace: s.grace(ctx)}
	open, ok, err := s.loadOpen(ctx)
	if err != nil {
		return st, err
	}
	if ok {
		st.Open = &OpenState{Date: open.Date, Start: open.Start}
	}
	near, err := s.db().OvertimeNear(ctx, today)
	if err != nil {
		return st, err
	}
	nowLocal := s.now()
	wall := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), nowLocal.Hour(), nowLocal.Minute(), 0, 0, time.UTC)
	for _, e := range near {
		iv := overtime.At(e.Date, toEntry(e).Range)
		if !wall.Before(iv.From) && wall.Before(iv.To) {
			st.Covered = true
		}
	}
	return st, nil
}

// ErrGone means the note no longer exists.
var ErrGone = errors.New("overtime entry not found")

// AgentEntry is one note in the month reply.
type AgentEntry struct {
	ID      int64  `json:"id"`
	Date    string `json:"date"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Minutes int    `json:"minutes"`
	Note    string `json:"note"`
	Off     bool   `json:"off"` // a weekend or holiday
}

// AgentMonth is GET /v1/agent/overtime/month.
type AgentMonth struct {
	Month   string       `json:"month"`
	Text    string       `json:"text"`
	Count   int          `json:"count"`
	Minutes int          `json:"minutes"`
	Entries []AgentEntry `json:"entries"`
}

// AgentMonth lists a month ("YYYY-MM").
func (s *Service) AgentMonth(ctx context.Context, month string) (AgentMonth, error) {
	t, err := time.Parse(monthLayout, month)
	if err != nil {
		return AgentMonth{}, &worklog.InputError{Reason: "bulan harus YYYY-MM"}
	}
	text, es, err := s.MonthText(ctx, t)
	if err != nil {
		return AgentMonth{}, err
	}
	from, to := monthBounds(t)
	kind, err := s.kindFunc(ctx, from, to)
	if err != nil {
		return AgentMonth{}, err
	}
	out := AgentMonth{Month: month, Text: text, Count: len(es), Entries: []AgentEntry{}}
	for _, e := range es {
		off, _ := kind(e.Date)
		out.Minutes += e.Minutes
		out.Entries = append(out.Entries, AgentEntry{ID: e.ID, Date: key(e.Date), Start: e.Start, End: e.End,
			Minutes: e.Minutes, Note: e.Note, Off: off})
	}
	return out, nil
}

// AgentEdit changes the time range and/or the note of an entry.
func (s *Service) AgentEdit(ctx context.Context, id int64, text string) (string, error) {
	e, err := s.db().OvertimeByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrGone
	}
	if err != nil {
		return "", err
	}
	e, err = s.applyEdit(ctx, e, text, false)
	var rj rejection
	switch {
	case errors.As(err, &rj):
		return "", &worklog.InputError{Reason: err.Error()}
	case errors.Is(err, store.ErrNotFound):
		return "", ErrGone
	case err != nil:
		return "", err
	}
	return "Diubah: " + savedLine(e), nil
}

// AgentDelete removes an entry.
func (s *Service) AgentDelete(ctx context.Context, id int64) error {
	if _, err := s.db().DeleteOvertime(ctx, id); errors.Is(err, store.ErrNotFound) {
		return ErrGone
	} else {
		return err
	}
}
