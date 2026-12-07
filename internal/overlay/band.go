package overlay

import (
	"math"
	"time"
)

// Band is the strip that follows the cursor in the list of chats. It does not know of rows
// (the list is not read): the strip is a fixed height, centred on the cursor, and it slides
// to it with damping so that it does not jump. It draws at most 30 times a second and
// nothing at all once it has arrived.
type Band struct {
	center float64 // where it is now (device px, screen y)
	target float64
	has    bool
	dirty  bool
	lastAt time.Time
}

const (
	bandTau  = 60 * time.Millisecond // the time constant of the slide
	bandStep = 33 * time.Millisecond // 30 steps a second at most
	bandRest = 0.5                   // closer than this (px) is arrived
)

// Aim sets where the strip should be. The first aim puts it there at once.
func (b *Band) Aim(y float64) {
	b.target = y
	if !b.has {
		b.center, b.has, b.dirty = y, true, true
	}
}

// Reset forgets the position: the next Aim starts there (the strip opens where the cursor is).
func (b *Band) Reset() { *b = Band{} }

// Step moves the strip towards the target at the time now. It says whether the strip moved
// (and so must be drawn). smooth false = no animation: it jumps.
func (b *Band) Step(now time.Time, smooth bool) bool {
	if b.Arrived() {
		return false
	}
	if !b.lastAt.IsZero() && now.Sub(b.lastAt) < bandStep {
		return false
	}
	dt := bandStep
	if !b.lastAt.IsZero() {
		dt = now.Sub(b.lastAt)
	}
	b.lastAt = now
	b.dirty = false
	if !smooth {
		b.center = b.target
		return true
	}
	b.center += (b.target - b.center) * (1 - math.Exp(-float64(dt)/float64(bandTau)))
	if math.Abs(b.target-b.center) < bandRest {
		b.center = b.target
	}
	return true
}

// Arrived says that nothing is left to draw.
func (b *Band) Arrived() bool { return b.has && b.center == b.target && !b.dirty }

// Center is the middle of the strip now.
func (b *Band) Center() float64 { return b.center }

// Rows is the strip as rows of the curtain (top inclusive, bottom exclusive): rowH tall,
// centred on the strip, never out of 0..h. The cursor over the first or the last row of
// the list gives a strip that stops at the edge.
func (b *Band) Rows(zoneY, h, rowH int) (top, bottom int) {
	rowH = min(rowH, h)
	top = int(math.Round(b.center)) - zoneY - rowH/2
	top = min(max(top, 0), h-rowH)
	return top, top + rowH
}
