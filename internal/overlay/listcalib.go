package overlay

import (
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
)

// ListCalib is "Atur daftar chat…": the owner moves the left and the right edge of the
// list of chats over the real window with the keyboard (the numbers differ between
// machines and versions of the app). It works in logical px, and knows nothing of windows.
type ListCalib struct {
	Left, Width int
	Right       bool // the right edge is the one that moves (Tab changes it)

	start    ListGeo
	last     time.Time
	defaults ListGeo
}

// CalibKey is a key of the calibration.
type CalibKey int

// The keys.
const (
	CkNone CalibKey = iota
	CkLeft
	CkRight
	CkTab
	CkEnter
	CkEsc
	CkHome
)

// CalibAction is what the key asks of the caller.
type CalibAction int

// The actions.
const (
	CaNothing CalibAction = iota
	CaMoved               // an edge moved: draw the guides again
	CaSave                // Enter: keep it
	CaCancel              // Esc, or the time ran out
)

// Steps of the arrows in logical px: the plain key, with Shift, with Ctrl.
const (
	calibStep      = 4
	calibStepShift = 20
	calibStepCtrl  = 1
	// CalibIdle is how long the calibration waits for a key.
	CalibIdle = 60 * time.Second
	// CalibHint is the line shown while it is on.
	CalibHint = "Tab ganti tepi · panah geser · Enter simpan · Esc batal · Home bawaan"
)

// NewListCalib starts from the list as it is now; def is what Home goes back to.
func NewListCalib(cur, def ListGeo, now time.Time) *ListCalib {
	return &ListCalib{Left: cur.Left, Width: cur.Width, start: cur, defaults: def, last: now}
}

// Geo is the list as it is set now.
func (c *ListCalib) Geo() ListGeo { return ListGeo{c.Left, c.Width} }

// Key handles a key. Moving the left edge keeps the right edge where it is.
func (c *ListCalib) Key(k CalibKey, shift, ctrl bool, now time.Time) CalibAction {
	c.last = now
	step := calibStep
	switch {
	case shift:
		step = calibStepShift
	case ctrl:
		step = calibStepCtrl
	}
	switch k {
	case CkTab:
		c.Right = !c.Right
		return CaMoved
	case CkEnter:
		return CaSave
	case CkEsc:
		return CaCancel
	case CkHome:
		c.Left, c.Width = c.defaults.Left, c.defaults.Width
		return CaMoved
	case CkLeft, CkRight:
		d := step
		if k == CkLeft {
			d = -step
		}
		before := c.Geo()
		if c.Right {
			c.Width = clampInt(c.Width+d, config.ListWidthMin, config.ListWidthMax)
		} else {
			right := c.Left + c.Width
			c.Left = clampInt(c.Left+d, max(config.ListLeftMin, 1), config.ListLeftMax) // 0 would be "not set"
			c.Width = clampInt(right-c.Left, config.ListWidthMin, config.ListWidthMax)
			c.Left = clampInt(right-c.Width, max(config.ListLeftMin, 1), config.ListLeftMax)
		}
		if c.Geo() != before {
			return CaMoved
		}
	}
	return CaNothing
}

// Expired says that nobody pressed a key for CalibIdle.
func (c *ListCalib) Expired(now time.Time) bool { return now.Sub(c.last) >= CalibIdle }

func clampInt(v, lo, hi int) int { return min(max(v, lo), hi) }
