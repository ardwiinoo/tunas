package overlay

import "time"

// Hover pause (PRD Fase 16): while the cursor is on a joke bubble or a joke
// picture its timer stands still, so that it can be read in peace; when the
// cursor leaves, at least HoverMinLeft is left. The time spent standing still is
// at most HoverMaxHold in all, so that a cursor left on the bubble does not keep
// it up forever.
const (
	HoverMinLeft = 3 * time.Second
	HoverMaxHold = 60 * time.Second
)

// HoverPause is the timer of one joke bubble or picture.
type HoverPause struct {
	deadline time.Time
	hovering bool
	since    time.Time     // when the current pause began
	left     time.Duration // what was left when it began
	held     time.Duration // the pauses so far
}

// NewHoverPause starts a timer that ends at deadline.
func NewHoverPause(deadline time.Time) HoverPause { return HoverPause{deadline: deadline} }

// Tick follows the clock and whether the cursor is on the bubble. It reports
// whether the time is up.
func (h *HoverPause) Tick(now time.Time, over bool) (expired bool) {
	if h.hovering {
		if over && h.held+now.Sub(h.since) < HoverMaxHold {
			return false // standing still
		}
		// the cursor left, or the 60 s are used up: the time runs again, with at least 3 s left
		h.held += now.Sub(h.since)
		h.hovering = false
		h.deadline = now.Add(max(h.left, HoverMinLeft))
		return false
	}
	if over && h.held < HoverMaxHold {
		h.hovering, h.since = true, now
		h.left = max(h.deadline.Sub(now), 0)
		return false
	}
	return !now.Before(h.deadline)
}

// Paused reports whether the timer is standing still.
func (h *HoverPause) Paused() bool { return h.hovering }
