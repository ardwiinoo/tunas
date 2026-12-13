package music

import (
	"errors"
	"sync"
	"time"
)

// TunasQueue is the queue that Tunas owns (Fase 22g, B). Spotify has an endpoint to add a song to its
// queue and none to remove one, so the songs wait here, in memory only (never on disk: a title is
// private), and the next one is handed to Spotify only in the last seconds of the song that plays.
// Until then it can be removed or changed; after, it is locked.

// MaxTunasQueue is how many songs the queue holds.
const MaxTunasQueue = 100

// UndoFor is how long the last removal can be taken back.
const UndoFor = 5 * time.Second

// Errors the commands turn into sentences.
var (
	ErrQueueFull   = errors.New("antrean penuh")
	ErrOutOfRange  = errors.New("nomor di luar antrean")
	ErrHandedOff   = errors.New("sudah diserahkan ke Spotify")
	ErrNothingBack = errors.New("tidak ada yang bisa diurungkan")
)

// QItem is one song of the queue.
type QItem struct {
	Track
	Handed bool // already given to Spotify: it cannot be removed any more
	age    int  // how many song changes it has seen since it was handed
}

type undoRec struct {
	item QItem
	at   int // where it was
	when time.Time
}

// TunasQueue is safe for several goroutines.
type TunasQueue struct {
	mu    sync.Mutex
	items []QItem
	undo  *undoRec
}

// Add puts a song at the end. The same song may be there many times.
func (q *TunasQueue) Add(t Track) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= MaxTunasQueue {
		return ErrQueueFull
	}
	q.items = append(q.items, QItem{Track: t})
	return nil
}

// Items is a copy of the queue.
func (q *TunasQueue) Items() []QItem {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]QItem(nil), q.items...)
}

// Len is how many songs wait.
func (q *TunasQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Remove takes out song number i (0 based). A song that was handed to Spotify stays and ErrHandedOff comes
// back. The removal can be undone for UndoFor.
func (q *TunasQueue) Remove(i int, now time.Time) (QItem, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i < 0 || i >= len(q.items) {
		return QItem{}, ErrOutOfRange
	}
	it := q.items[i]
	if it.Handed {
		return it, ErrHandedOff
	}
	q.items = append(q.items[:i:i], q.items[i+1:]...)
	q.undo = &undoRec{item: it, at: i, when: now}
	return it, nil
}

// Clear removes every song that is not handed off yet and returns how many it removed. It cannot be undone.
func (q *TunasQueue) Clear() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	var keep []QItem
	for _, it := range q.items {
		if it.Handed {
			keep = append(keep, it)
		}
	}
	n := len(q.items) - len(keep)
	q.items, q.undo = keep, nil
	return n
}

// Undo puts the last removed song back where it was, within UndoFor of the removal.
func (q *TunasQueue) Undo(now time.Time) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	u := q.undo
	if u == nil || now.Sub(u.when) > UndoFor || now.Before(u.when) || len(q.items) >= MaxTunasQueue {
		q.undo = nil
		return ErrNothingBack
	}
	at := min(u.at, len(q.items))
	q.items = append(q.items[:at:at], append([]QItem{u.item}, q.items[at:]...)...)
	q.undo = nil
	return nil
}

// UndoLeft is how long the undo is still possible (0 when it is not).
func (q *TunasQueue) UndoLeft(now time.Time) time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.undo == nil {
		return 0
	}
	return max(UndoFor-now.Sub(q.undo.when), 0)
}

// NextToHand is the first song that is not handed yet, and its place; ok is false when none waits, and also
// when a song is handed already: only one song is ever with Spotify, the next one waits for its own turn.
func (q *TunasQueue) NextToHand() (QItem, int, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, it := range q.items {
		if it.Handed {
			return QItem{}, 0, false
		}
	}
	for i, it := range q.items {
		if !it.Handed {
			return it, i, true
		}
	}
	return QItem{}, 0, false
}

// MarkHanded locks song i after Spotify took it.
func (q *TunasQueue) MarkHanded(i int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i >= 0 && i < len(q.items) {
		q.items[i].Handed = true
	}
}

// MarkHandedURI locks the first song with this URI that is not locked yet (the place may have moved
// while Spotify was answering).
func (q *TunasQueue) MarkHandedURI(uri string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if !q.items[i].Handed && q.items[i].URI == uri {
			q.items[i].Handed = true
			return true
		}
	}
	return false
}

// Reset forgets everything, the locked songs too (the player was closed).
func (q *TunasQueue) Reset() {
	q.mu.Lock()
	q.items, q.undo = nil, nil
	q.mu.Unlock()
}

// Unhand takes the lock back from the first handed song with this URI: the call to Spotify did not succeed.
func (q *TunasQueue) Unhand(uri string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].Handed && q.items[i].URI == uri {
			q.items[i].Handed, q.items[i].age = false, 0
			return
		}
	}
}

// RemoveURI removes song i when it is that URI; when the list moved since the caller looked, it removes the
// first song of Tunas with that URI that is not handed instead (so that a click on a stale row never
// removes another song). ok is false when there is no such song.
func (q *TunasQueue) RemoveURI(i int, uri string, now time.Time) (QItem, error) {
	q.mu.Lock()
	idx := -1
	if i >= 0 && i < len(q.items) && q.items[i].URI == uri {
		idx = i
	} else {
		for j, it := range q.items {
			if it.URI == uri && !it.Handed {
				idx = j
				break
			}
		}
	}
	q.mu.Unlock()
	if idx < 0 {
		return QItem{}, ErrOutOfRange
	}
	return q.Remove(idx, now)
}

// Advance is called when the song that plays changes to uri (not on every state event). The handed song that
// has started leaves the queue. A handed song that did not start (Spotify played something else, a skip, a
// relinked track) is dropped after it has seen two song changes, so that it cannot block the queue for ever.
func (q *TunasQueue) Advance(uri string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, it := range q.items {
		if it.Handed && it.URI == uri {
			q.items = append(q.items[:i:i], q.items[i+1:]...)
			return
		}
	}
	keep := q.items[:0:0]
	for _, it := range q.items {
		if it.Handed {
			it.age++
			if it.age >= 2 {
				continue
			}
		}
		keep = append(keep, it)
	}
	q.items = keep
}

// HandoffDue says that the next song of the queue goes to Spotify now: the song that plays has
// handoff or less left, it is not paused, and the music is not taken by another device. It is a pure
// function of the clock so that the schedule can be tested with a fake one.
func HandoffDue(remaining, handoff time.Duration, playing bool) bool {
	return playing && handoff > 0 && remaining > 0 && remaining <= handoff
}

// The settings of the queue.
const (
	WhenEmptyStop     = "stop"
	WhenEmptyContinue = "continue"
	DefaultHandoff    = 12
)
