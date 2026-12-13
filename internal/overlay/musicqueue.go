package overlay

import "time"

// The queue of the music card is the queue that Tunas owns (Fase 22g, B): a row is removed by dragging it to
// the left, by its × button, by the Delete key; the whole queue by "Kosongkan" (two steps); and the last
// removal can be taken back for five seconds. This file is the model of all that, without a window.

const (
	swipeSlop = 5.0  // less than this is a click, not a drag
	swipeAbs  = 80.0 // a drag to the left of more than this many px removes the row ...
	swipeFrac = 0.25 // ... or of more than this part of its width
	// muClearAsk is how long "Yakin?" waits for the second click.
	muClearAsk = 3 * time.Second
	// muUndoShow is how long "Dihapus · Urungkan" shows.
	muUndoShow = 5 * time.Second
	muShakeFor = 200 * time.Millisecond
)

type swipeMode int8

const (
	swipeUndecided swipeMode = iota
	swipeHorizontal
	swipeVertical
	swipeCancelled
)

// Swipe recognises the drag of a row. It holds numbers only: following the pointer allocates nothing.
type Swipe struct {
	active bool
	row    int
	x0, y0 float64
	dx     float64
	w      float64
	mode   swipeMode
}

// Begin starts a press on row (width w) at (x, y).
func (s *Swipe) Begin(row int, x, y, w float64) {
	*s = Swipe{active: true, row: row, x0: x, y0: y, w: w}
}

// Active says that a press on a row is held.
func (s *Swipe) Active() bool { return s.active }

// Row is the row that is held.
func (s *Swipe) Row() int { return s.row }

// Offset is how far the row follows the pointer to the left (0 or negative); it is 0 until the drag is
// known to be horizontal, and for a drag to the right.
func (s *Swipe) Offset() float64 {
	if !s.active || s.mode != swipeHorizontal {
		return 0
	}
	return min(s.dx, 0)
}

// Move follows the pointer and returns the offset of the row.
func (s *Swipe) Move(x, y float64) float64 {
	if !s.active || s.mode == swipeCancelled || s.mode == swipeVertical {
		return 0
	}
	s.dx = x - s.x0
	dy := y - s.y0
	if s.mode == swipeUndecided {
		adx, ady := absF(s.dx), absF(dy)
		switch {
		case adx > swipeSlop && adx >= ady:
			s.mode = swipeHorizontal
		case ady > swipeSlop:
			s.mode = swipeVertical // a vertical drag never removes a row
			return 0
		}
	}
	return s.Offset()
}

// End is the release. remove is true for a drag to the left that is long enough; click is true when the
// pointer hardly moved (it was a click, not a drag).
func (s *Swipe) End(x, y float64) (remove, click bool) {
	if !s.active {
		return false, false
	}
	s.Move(x, y)
	mode, dx := s.mode, s.dx
	w := s.w
	*s = Swipe{}
	switch mode {
	case swipeUndecided:
		return false, true
	case swipeHorizontal:
		return -dx > swipeAbs || -dx > swipeFrac*w, false
	}
	return false, false
}

// Cancel drops the drag (Esc, or the capture was taken away): nothing is removed.
func (s *Swipe) Cancel() { *s = Swipe{} }

func absF(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// muQueueUI is what the queue part of the card remembers between events. The zero value is a card whose
// queue was not touched; hover and sel hold the row plus one so that 0 means none.
type muQueueUI struct {
	swipe      Swipe
	hover, sel int
	undoUntil  time.Time
	clearUntil time.Time
	shakeRow   int // plus one
	shakeUntil time.Time
	// Clock is the time of the card; tests put a fake one.
	Clock func() time.Time
}

func (c *MusicCard) now() time.Time {
	if c.q.Clock != nil {
		return c.q.Clock()
	}
	return time.Now()
}

// Removable says that row i of the queue can be removed: it is a song of Tunas that was not handed to
// Spotify yet.
func (c *MusicCard) Removable(i int) bool {
	return i >= 0 && i < len(c.Snap.Queue) && !c.Snap.Queue[i].Locked && !c.Snap.Queue[i].FromSpotify
}

// queueRowAt is the row of the queue under (x, y), or -1.
func (c *MusicCard) queueRowAt(l MuLayout, x, y float64) int {
	for i := 0; i < muQueue && i < len(c.Snap.Queue); i++ {
		if l.QueueRows[i].Contains(x, y) {
			return i
		}
	}
	return -1
}

// QueueDel is the × button of row i.
func (l MuLayout) QueueDel(i int) Rect {
	r := l.QueueRows[i]
	return Rect{X: r.X + r.W - 18, Y: r.Y, W: 18, H: r.H}
}

// Hover tells the card where the pointer is; it returns true when something that shows has changed.
func (c *MusicCard) Hover(x, y float64) bool {
	h := c.queueRowAt(c.Layout(), x, y) + 1
	if h == c.q.hover {
		return false
	}
	c.q.hover = h
	return true
}

// HoverRow is the row under the pointer, or -1.
func (c *MusicCard) HoverRow() int { return c.q.hover - 1 }

// SelRow is the row that the keyboard has marked, or -1.
func (c *MusicCard) SelRow() int { return c.q.sel - 1 }

// SwipeOffset is how far the row follows the pointer; Swiping is the row, or -1.
func (c *MusicCard) SwipeOffset() (row int, dx float64) {
	if !c.q.swipe.Active() {
		return -1, 0
	}
	return c.q.swipe.Row(), c.q.swipe.Offset()
}

// ShakeOffset is how far a row that cannot be removed is moved: it jumps a little for a moment.
func (c *MusicCard) ShakeOffset(i int) float64 {
	if c.q.shakeRow != i+1 || !c.now().Before(c.q.shakeUntil) {
		return 0
	}
	return -4
}

func (c *MusicCard) shake(i int) {
	c.q.shakeRow, c.q.shakeUntil = i+1, c.now().Add(muShakeFor)
}

// ShowUndo opens "Dihapus · Urungkan" for five seconds.
func (c *MusicCard) ShowUndo() { c.q.undoUntil = c.now().Add(muUndoShow) }

// UndoShowing says that the undo bar is up.
func (c *MusicCard) UndoShowing() bool { return c.now().Before(c.q.undoUntil) }

// HideUndo closes the bar (the undo was used).
func (c *MusicCard) HideUndo() { c.q.undoUntil = time.Time{} }

// ClearAsking says that the button of "Kosongkan" shows "Yakin?".
func (c *MusicCard) ClearAsking() bool { return c.now().Before(c.q.clearUntil) }

// ClearBtn is where "Kosongkan" is and UndoBtn where "Dihapus · Urungkan" is; both are on the line under the queue.
func (l MuLayout) ClearBtn() Rect {
	return Rect{X: l.QueueMore.X + l.QueueMore.W - 86, Y: l.QueueMore.Y, W: 86, H: l.QueueMore.H}
}

// UndoBtn is the text "Dihapus · Urungkan" on the line under the queue.
func (l MuLayout) UndoBtn() Rect {
	return Rect{X: l.QueueMore.X, Y: l.QueueMore.Y, W: l.QueueMore.W - 92, H: l.QueueMore.H}
}

// hasRemovable says that the queue has a song of Tunas that "Kosongkan" would remove.
func (c *MusicCard) hasRemovable() bool {
	for i := range c.Snap.Queue {
		if c.Removable(i) {
			return true
		}
	}
	return false
}

// removeSel is the Delete key: it removes the marked row, or the one under the pointer.
func (c *MusicCard) removeSel() MuReq {
	i := c.HoverRow() // the pointer is on a row: that one; a key press moves the mark and clears the hover
	if i < 0 {
		i = c.SelRow()
	}
	if i < 0 {
		return MuReq{}
	}
	if !c.Removable(i) {
		c.shake(i)
		c.Say(lockedSay(c.Snap.Queue[i]))
		return MuReq{}
	}
	return MuReq{Kind: MuRemove, Pct: i}
}

func lockedSay(r MusicRow) string {
	if r.FromSpotify {
		return "Lagu dari Spotify tidak bisa dihapus dari sini."
	}
	return "Sudah diserahkan ke Spotify, tidak bisa dihapus lagi."
}
