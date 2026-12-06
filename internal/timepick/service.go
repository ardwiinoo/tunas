package timepick

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/jokes"
	"github.com/ardwiinoo/tunas/internal/kb"
	"github.com/ardwiinoo/tunas/internal/reminders"
)

// UndoFor is how long the Batal of a confirmation works.
const UndoFor = 10 * time.Second

// Reminders is what the picker needs to make and cancel a reminder (the same
// store as the typed /remind).
type Reminders interface {
	Add(ctx context.Context, p reminders.Parsed) (id int64, when string, err error)
	Cancel(ctx context.Context, id int64) error
}

// JokeTimes is the setting jokes.jam.
type JokeTimes interface {
	Times(ctx context.Context) []string
	SetTimes(ctx context.Context, times []string) error
}

// Deps connects the picker to the rest of Tunas. Every function does what the typed
// command does.
type Deps struct {
	Now       func() time.Time
	Loc       *time.Location
	Owner     int64
	Reminders Reminders
	DND       func(ctx context.Context, args string) string    // /dnd <args>
	Focus     func(ctx context.Context, args string) string    // /fokus <args>
	Lembur    func(ctx context.Context, args string) bot.Reply // /lembur <args>
	Jokes     JokeTimes                                        // /jokes jam
	Hints     func(ctx context.Context) Hints                  // the worklog slots and the work hours
	Lines     []string                                         // one sentence for a confirmation (modes/waktu.yaml)
	Pick      func(n int) int                                  // nil = math/rand
}

// Service is the time picker.
type Service struct {
	Deps
	drafts kb.Drafts

	mu    sync.Mutex
	done  map[string]time.Time // sessions that were set (a second Set says "Sudah diset")
	undos map[string]undo
}

type undo struct {
	at time.Time
	fn func(ctx context.Context) string
}

// New creates the picker.
func New(d Deps) *Service {
	s := &Service{Deps: d, done: map[string]time.Time{}, undos: map[string]undo{}}
	s.drafts.Now = d.Now
	return s
}

func (s *Service) now() time.Time { return s.Now().In(s.Loc) }

func (s *Service) hints(ctx context.Context) Hints {
	if s.Hints == nil {
		return Hints{}
	}
	return s.Hints(ctx)
}

func plain(text string) bot.Reply { return bot.Reply{Text: text} }

// ---- the entry points ----

// Entry starts a picker for a typed command when the command is one of the entry
// points (PRD table): ok is false for anything else, so the typed command runs as it
// always did. Typed arguments are never taken over.
func (s *Service) Entry(ctx context.Context, cmd, args string) (bot.Reply, bool) {
	args = strings.TrimSpace(args)
	switch cmd {
	case "remind":
		if args == "" {
			return bot.Reply{}, false
		}
		_, err := reminders.Parse(args, s.now(), s.Loc)
		var noTime *reminders.NoTimeError
		if !errors.As(err, &noTime) { // a time that is there (or is broken) is the typed command's business
			return bot.Reply{}, false
		}
		if utf8.RuneCountInString(args) > reminders.MaxTextLen {
			return plain(fmt.Sprintf("Teks pengingat terlalu panjang (maks %d karakter).", reminders.MaxTextLen)), true
		}
		return s.start(ctx, KindRemind, args, ""), true
	case "dnd":
		if args != "" {
			return bot.Reply{}, false
		}
		extra := ""
		if s.DND != nil {
			extra = s.DND(ctx, "")
		}
		return s.start(ctx, KindDND, "", extra), true
	case "fokus":
		if args != "" {
			return bot.Reply{}, false
		}
		return s.start(ctx, KindFocus, "", ""), true
	case "lembur":
		switch strings.ToLower(args) {
		case "mulai":
			return s.start(ctx, KindOTStart, "", ""), true
		case "selesai":
			return s.start(ctx, KindOTEnd, "", ""), true
		}
	case "jokes":
		if strings.EqualFold(args, "jam") {
			extra := "Belum ada jam tambahan."
			if s.Jokes != nil {
				if t := s.Jokes.Times(ctx); len(t) > 0 {
					extra = "Jam tambahan sekarang: " + strings.Join(t, ", ")
				}
			}
			return s.start(ctx, KindJoke, "", extra), true
		}
	}
	return bot.Reply{}, false
}

// start opens a picker: a session (a draft that holds the reminder text and tells
// whether a tap is still wanted) and the first view.
func (s *Service) start(ctx context.Context, k Kind, text, extra string) bot.Reply {
	pid := s.drafts.Put(kb.Draft{Owner: s.Owner, Data: text})
	h := s.hints(ctx)
	st := Initial(k, pid, s.now(), s.Loc, h)
	return View(st, Context{Now: s.now(), Loc: s.Loc, Hints: h, Text: text, Extra: extra})
}

// ---- the buttons ----

// Callback handles the buttons of a picker (ok is false for data that is not ours).
func (s *Service) Callback(ctx context.Context, data string) (bot.Reply, bool) {
	if !strings.HasPrefix(data, prefix) {
		return bot.Reply{}, false
	}
	st, op, ok := Decode(data)
	if !ok {
		return bot.Reply{Toast: "Tombol tidak dikenal.", Keep: true}, true
	}
	switch op {
	case OpGo: // a button of another message (the overtime summary) opens a picker
		return s.start(ctx, st.Kind, "", ""), true
	case OpUndo:
		return s.undo(ctx, st.PID), true
	}
	d, err := s.drafts.Get(s.Owner, st.PID)
	if err != nil {
		s.mu.Lock()
		_, already := s.done[st.PID]
		s.mu.Unlock()
		if already && op == OpSet {
			return bot.Reply{Toast: "Sudah diset.", Keep: true}, true
		}
		return bot.Reply{Toast: "Kedaluwarsa, ulangi perintahnya.", Keep: true}, true
	}
	switch op {
	case OpCancel:
		s.drafts.Discard(s.Owner, st.PID)
		return bot.Reply{Text: "Dibatalkan. Tidak ada yang diubah.", Toast: "Dibatalkan"}, true
	case OpSet:
		return s.apply(ctx, st, d.Data), true
	case OpOff:
		if st.Kind != KindDND || s.DND == nil {
			return bot.Reply{Toast: "Tombol tidak dikenal.", Keep: true}, true
		}
		s.drafts.Take(s.Owner, st.PID) //nolint:errcheck
		s.markDone(st.PID)
		return bot.Reply{Text: s.DND(ctx, "off"), Toast: "Dimatikan"}, true
	}
	next, warned := Next(st, op, s.now(), s.Loc)
	c := Context{Now: s.now(), Loc: s.Loc, Hints: s.hints(ctx), Text: d.Data}
	if warned {
		c.Warn = "Waktu yang sudah lewat tidak bisa dipilih: berhenti di menit berikutnya."
	}
	return View(next, c), true
}

func (s *Service) markDone(pid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	for k, t := range s.done {
		if now.Sub(t) > kb.DraftTTL {
			delete(s.done, k)
		}
	}
	s.done[pid] = now
}

func (s *Service) sentence() string {
	if len(s.Lines) == 0 {
		return "Siap!"
	}
	pick := s.Pick
	if pick == nil {
		pick = mrand.IntN
	}
	return s.Lines[pick(len(s.Lines))]
}

// apply carries out the choice through the same code as the typed command.
func (s *Service) apply(ctx context.Context, st State, text string) bot.Reply {
	now := s.now()
	retry := func(next State, warn string) bot.Reply {
		return View(next, Context{Now: now, Loc: s.Loc, Hints: s.hints(ctx), Text: text, Warn: warn})
	}
	var detail string
	var undoFn func(ctx context.Context) string
	var ownRows [][]bot.Button // the buttons the service itself gave (overtime)
	switch st.Kind {
	case KindRemind:
		t := st.Time(now, s.Loc)
		if !t.After(now) {
			next, _ := clampPast(st, now, s.Loc)
			r := retry(next, "Waktunya sudah lewat; digeser ke menit berikutnya. Periksa lalu tekan Set lagi.")
			r.Toast = "Waktu sudah lewat"
			return r
		}
		canon := fmt.Sprintf("%s %02d:%02d %s", t.Format("2006-01-02"), t.Hour(), t.Minute(), text)
		p, err := reminders.Parse(canon, now, s.Loc) // the SAME parser as /remind
		if err != nil {
			return retry(st, "Belum bisa diset: "+err.Error())
		}
		id, when, err := s.Reminders.Add(ctx, p)
		if err != nil {
			return plain("Maaf, ada gangguan di server. Coba lagi sebentar.")
		}
		detail = fmt.Sprintf("Diingatkan %s: %s [#%d]", when, p.Text, id)
		undoFn = func(ctx context.Context) string {
			if err := s.Reminders.Cancel(ctx, id); err != nil {
				return fmt.Sprintf("pengingat #%d sudah tidak bisa dibatalkan", id)
			}
			return fmt.Sprintf("pengingat #%d dibatalkan", id)
		}
	case KindDND:
		arg := "besok"
		if st.Dur != DNDTomorrow {
			arg = strconv.Itoa(st.Dur) + "m"
		}
		detail = s.DND(ctx, arg)
		undoFn = func(ctx context.Context) string { return s.DND(ctx, "off") }
	case KindFocus:
		detail = s.Focus(ctx, strconv.Itoa(st.Dur))
		if strings.Contains(detail, "dimulai") { // only a session that was started can be undone
			undoFn = func(ctx context.Context) string { return s.Focus(ctx, "batal") }
		}
	case KindOTStart, KindOTEnd:
		verb := "mulai "
		if st.Kind == KindOTEnd {
			verb = "selesai "
		}
		r := s.Lembur(ctx, verb+Clock(st.Min))
		detail, ownRows = r.Text, r.Rows
	case KindOTRange:
		if st.End == st.Min {
			next := st
			next.Phase = 1
			r := retry(next, "Jam selesai sama dengan jam mulai.")
			r.Toast = "Jam selesai sama dengan mulai"
			return r
		}
		args := Clock(st.Min) + "-" + Clock(st.End)
		if st.Day == 1 {
			args = "kemarin " + args
		}
		r := s.Lembur(ctx, args)
		detail, ownRows = r.Text, r.Rows
	case KindJoke:
		old := s.Jokes.Times(ctx)
		times, err := jokes.ParseTimes(append(append([]string(nil), old...), Clock(st.Min)))
		if err != nil {
			return retry(st, capitalize(err.Error())+".")
		}
		if err := s.Jokes.SetTimes(ctx, times); err != nil {
			return plain("Maaf, ada gangguan di server. Coba lagi sebentar.")
		}
		detail = "Jam candaan: " + strings.Join(times, ", ")
		undoFn = func(ctx context.Context) string {
			_ = s.Jokes.SetTimes(ctx, old)
			return "jam candaan dikembalikan"
		}
	}
	s.drafts.Take(s.Owner, st.PID) //nolint:errcheck
	s.markDone(st.PID)
	return s.confirm(detail, undoFn, ownRows, st.Kind)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// confirm is the message after a Set: one sentence of Tunas, the detail, and for 10
// seconds a Batal that uses the path that already exists; then the button goes.
func (s *Service) confirm(detail string, undoFn func(context.Context) string, ownRows [][]bot.Button, k Kind) bot.Reply {
	text := s.sentence() + "\n" + detail
	r := bot.Reply{Text: text, Toast: "Sudah diset"}
	var rows [][]bot.Button
	for _, row := range ownRows { // overtime brings its own undo buttons
		for _, b := range row {
			if strings.HasPrefix(b.Data, "lm:u:") || b.Data == "lm:cxo" {
				rows = append(rows, []bot.Button{{Text: "↩ Batal", Data: b.Data}})
			}
		}
	}
	if undoFn != nil {
		uid := s.newUndo(undoFn)
		rows = append(rows, []bot.Button{{Text: "↩ Batal", Data: EncodeBare(k, uid, OpUndo)}})
	}
	if len(rows) > 0 {
		r.Rows = rows
		r.Expire = &bot.Expire{After: UndoFor, Text: text}
	}
	return r
}

func (s *Service) newUndo(fn func(context.Context) string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	for k, u := range s.undos {
		if now.Sub(u.at) > time.Minute {
			delete(s.undos, k)
		}
	}
	s.undos[id] = undo{at: now, fn: fn}
	return id
}

func (s *Service) undo(ctx context.Context, uid string) bot.Reply {
	s.mu.Lock()
	u, ok := s.undos[uid]
	if ok {
		delete(s.undos, uid)
	}
	s.mu.Unlock()
	if !ok || s.Now().Sub(u.at) > UndoFor {
		return bot.Reply{Toast: "Batal hanya bisa dalam 10 detik.", Keep: true}
	}
	return bot.Reply{Text: "↩ Dibatalkan: " + u.fn(ctx), Toast: "Dibatalkan"}
}

// ---- helpers for the callers ----

// SortedTimes returns times sorted (used by tests and the jokes adapter).
func SortedTimes(t []string) []string {
	out := append([]string(nil), t...)
	sort.Strings(out)
	return out
}
