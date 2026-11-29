package overlay

import (
	"image/color"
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

// DrawProgress draws the focus session's small progress bar along the foot of
// the character's box.
func DrawProgress(c *Canvas, char Rect, frac float64, s float64) {
	frac = min(max(frac, 0), 1)
	x0, x1 := (char.X+14)*s, (char.X+char.W-14)*s
	y0, y1 := (char.Y+char.H-7)*s, (char.Y+char.H-3)*s
	r := float32((y1 - y0) / 2)
	bar := func(xa, xb float64, col color.RGBA) {
		if xb-xa < 1 {
			return
		}
		var p Path
		p.MoveTo(float32(xa)+r, float32(y0))
		p.LineTo(float32(xb)-r, float32(y0))
		p.QuadTo(float32(xb), float32(y0), float32(xb), float32(y0)+r)
		p.QuadTo(float32(xb), float32(y1), float32(xb)-r, float32(y1))
		p.LineTo(float32(xa)+r, float32(y1))
		p.QuadTo(float32(xa), float32(y1), float32(xa), float32(y0)+r)
		p.QuadTo(float32(xa), float32(y0), float32(xa)+r, float32(y0))
		p.Close()
		c.Fill(&p, col)
	}
	bar(x0, x1, hexColor(0x3B6D11, 90))
	bar(x0, x0+(x1-x0)*frac, ColLeaf)
}
