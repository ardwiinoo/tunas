package bot

import (
	"context"
	"sync"
	"time"
)

// Editor applies the replies of button taps to their messages (PRD Fase 18). It
//   - keeps a version of every message it edited, so that a later edit that was
//     planned (the buttons that go away after a while) is dropped when the message
//     has been edited since (a tap on Batal, a newer choice);
//   - limits edits of a message that asks for it (Reply.Throttle) to one a second:
//     taps that come faster are merged and only the last state is shown, after the
//     wait (the tap itself is answered at once by the caller);
//   - plans the Reply.Expire edit.
//
// The clock, the timer and the edit itself are replaceable for tests.
type Editor struct {
	Now       func() time.Time
	AfterFunc func(d time.Duration, f func()) (stop func())
	Edit      func(ctx context.Context, chatID int64, msgID int, r Reply) error

	mu   sync.Mutex
	msgs map[msgKey]*msgState
}

type msgKey struct {
	chat int64
	msg  int
}

type msgState struct {
	version int
	last    time.Time
	pending *Reply
	waiting bool
}

// EditEvery is the shortest time between two edits of one message that is throttled.
const EditEvery = time.Second

// editorKeep is how many messages the editor remembers.
const editorKeep = 200

func (e *Editor) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Editor) after(d time.Duration, f func()) {
	if e.AfterFunc != nil {
		e.AfterFunc(d, f)
		return
	}
	time.AfterFunc(d, f)
}

func (e *Editor) state(k msgKey) *msgState {
	if e.msgs == nil {
		e.msgs = map[msgKey]*msgState{}
	}
	s := e.msgs[k]
	if s == nil {
		if len(e.msgs) >= editorKeep { // forget the oldest half: the buttons of old messages are long gone
			for kk, v := range e.msgs {
				if v.pending == nil && !v.waiting {
					delete(e.msgs, kk)
				}
				if len(e.msgs) <= editorKeep/2 {
					break
				}
			}
		}
		s = &msgState{}
		e.msgs[k] = s
	}
	return s
}

// Apply shows r on the message. A throttled reply that comes within a second of
// the last edit waits for the rest of the second (and is replaced by a newer one that
// comes in the meantime).
func (e *Editor) Apply(ctx context.Context, chatID int64, msgID int, r Reply) {
	k := msgKey{chatID, msgID}
	e.mu.Lock()
	s := e.state(k)
	now := e.now()
	if r.Throttle && !s.last.IsZero() && now.Sub(s.last) < EditEvery {
		c := r
		s.pending = &c
		if !s.waiting {
			s.waiting = true
			wait := EditEvery - now.Sub(s.last)
			e.mu.Unlock()
			e.after(wait, func() { e.flush(ctx, k) })
			return
		}
		e.mu.Unlock()
		return
	}
	e.editLocked(ctx, k, s, r)
}

// flush shows the last reply that was waiting.
func (e *Editor) flush(ctx context.Context, k msgKey) {
	e.mu.Lock()
	s := e.msgs[k]
	if s == nil || s.pending == nil {
		if s != nil {
			s.waiting = false
		}
		e.mu.Unlock()
		return
	}
	r := *s.pending
	s.pending, s.waiting = nil, false
	e.editLocked(ctx, k, s, r)
}

// editLocked edits and releases the lock (e.mu is held on entry).
func (e *Editor) editLocked(ctx context.Context, k msgKey, s *msgState, r Reply) {
	s.version++
	s.last = e.now()
	ver := s.version
	e.mu.Unlock()
	if e.Edit != nil {
		_ = e.Edit(ctx, k.chat, k.msg, r)
	}
	if r.Expire != nil {
		ex := *r.Expire
		e.after(ex.After, func() { e.expire(ctx, k, ver, ex) })
	}
}

// expire shows the final text of a message, unless the message was edited since.
func (e *Editor) expire(ctx context.Context, k msgKey, ver int, ex Expire) {
	e.mu.Lock()
	s := e.msgs[k]
	if s == nil || s.version != ver {
		e.mu.Unlock()
		return
	}
	e.editLocked(ctx, k, s, Reply{Text: ex.Text, HTML: ex.HTML})
}

// Version is how many times a message was edited (tests).
func (e *Editor) Version(chatID int64, msgID int) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.msgs[msgKey{chatID, msgID}]; s != nil {
		return s.version
	}
	return 0
}
