package overlay

import (
	"time"

	"github.com/ardwiinoo/tunas/internal/agent"
)

// Clicking the character (PRD Fase 12c). A left click makes it react: a hop,
// a blink, or one line from modes/klik.yaml. Reactions are at least ReactGap
// apart. A click is something the owner did, so it is not an ambient bubble
// and does not use the bubble budget.

// Reaction timings.
const (
	ReactGap     = 2 * time.Second
	ReactShowFor = 4 * time.Second
)

// Reaction is what the character did.
type Reaction int

// Reactions.
const (
	ReactNone  Reaction = iota // too soon after the last one, or busy
	ReactHop                   // a small jump
	ReactBlink                 // the idle wiggle with a blink
	ReactSay                   // one line in a bubble
)

// ClickLines are the sentences a click can bring up (modes/klik.yaml).
func (p *Presenter) SetClickLines(lines []string) { p.clickLines = lines }

// Click reacts to a left click on the character. pick(n) returns a number in
// [0, n) (a fake in tests). Only an idle character or one showing chatter
// reacts: anything else (a question, the text box, a pending answer) keeps
// the click for itself.
func (p *Presenter) Click(now time.Time, pick func(n int) int) Reaction {
	if p.State != Idle && !(p.State == Showing && p.cur.kind == kindChatter) {
		return ReactNone
	}
	if !p.lastReact.IsZero() && now.Sub(p.lastReact) < ReactGap {
		return ReactNone
	}
	kinds := []Reaction{ReactHop, ReactBlink}
	if len(p.clickLines) > 0 {
		kinds = append(kinds, ReactSay)
	}
	if p.NoAnimations { // static poses: a line is all there is to show
		kinds = kinds[:0]
		if len(p.clickLines) > 0 {
			kinds = append(kinds, ReactSay)
		}
	}
	if len(kinds) == 0 {
		return ReactNone
	}
	r := kinds[pick(len(kinds))]
	p.lastReact = now
	switch r {
	case ReactHop:
		p.hopAt = now
	case ReactSay:
		if p.clickPicker == nil {
			p.clickPicker = &agent.LinePicker{}
		}
		p.Say(p.clickPicker.Pick(p.clickLines, ""), ReactShowFor, now)
	}
	return r
}

// CanReact reports whether a click on the character is a reaction (an idle
// character, or one showing chatter) and not an answer to something else.
func (p *Presenter) CanReact() bool {
	return p.State == Idle || (p.State == Showing && p.cur.kind == kindChatter)
}
