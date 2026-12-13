package overlay

import (
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
)

// Frame pacing (Fase 14a). The idle animations (blink, glance, sway, yawn) are
// slow, so they are drawn at a low rate, and not at all when nothing can move.
const (
	visibleTick = 67  // ms between window ticks while drawing (14.9 fps, the most any frame rate gets)
	hiddenTick  = 200 // ms between window ticks while nothing is drawn (5 ticks/s)
	// MaxFPS is the highest frame rate the overlay uses (a bubble being typed
	// out); the lone idle character uses far fewer.
	MaxFPS = 15
	// idleFrameInterval is how often the lone idle character is redrawn (a slow
	// sway does not need the 15 fps of a bubble being typed out).
	idleFrameInterval = 150 * time.Millisecond
	// stillFrameInterval is how often the lone idle character is redrawn when it
	// cannot move (animations off, eco mode): its pose is the same every time.
	stillFrameInterval = 2 * time.Second
	// ecoCheckEvery is how often the eco state (full screen, locked screen,
	// battery saver) is read.
	ecoCheckEvery = 3 * time.Second
)

// idleActivityWindow is how long after a click, a hop or an idle wiggle the
// character is drawn at the normal rate.
const idleActivityWindow = 1500 * time.Millisecond

// IdleFrameSkipped reports whether this frame can be skipped: only the idle
// character is up and nothing is moving because of a click, a hop or a form
// change. A character that cannot move (animations off, or eco mode) is
// redrawn only every stillFrameInterval. lastDraw is when it was last drawn.
func (p *Presenter) IdleFrameSkipped(now, motionAt, formAt, lastDraw time.Time, calendarOpen, eco bool) bool {
	if p.State != Idle || calendarOpen {
		return false
	}
	if now.Sub(p.hopAt) < 2*HopFor || now.Sub(motionAt) < idleActivityWindow || now.Sub(p.lastReact) < idleActivityWindow ||
		now.Sub(formAt) < time.Second {
		return false
	}
	interval := idleFrameInterval
	switch {
	case p.NoAnimations || eco:
		interval = stillFrameInterval
	case p.Form == forms.Semangat || p.Form == forms.Kaget || p.Dancing():
		return false // a few seconds of hops and a jump: every tick (~15 fps)
	}
	return now.Sub(lastDraw) < interval
}
