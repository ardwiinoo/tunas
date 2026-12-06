package overlay

import (
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/agent"
	"github.com/ardwiinoo/tunas/internal/forms"
)

// A choice bubble is a question with a few keyed answers, shown without
// taking focus (the overtime question, later greetings and the thirst bubble).
// Like the worklog reminder, the keys only work once the bubble is clicked or
// Alt+Space is pressed; unanswered it goes away by itself.

// The question and its answers are agent.ChoiceAsk and agent.Choice (the agent
// decides when to ask; the overlay only shows it).
type (
	Choice    = agent.Choice
	ChoiceAsk = agent.ChoiceAsk
)

// Choice texts.
const (
	HintChoiceIdle = "klik atau Alt+Space untuk menjawab"
	ChoiceAskFor   = 2 * time.Minute
)

// ChoiceDue shows the question without taking focus. Like the nudge it only
// replaces chatter or nothing; whatever else is going on wins and the caller
// may try again later.
func (p *Presenter) ChoiceDue(a ChoiceAsk, now time.Time) bool {
	if len(a.Choices) == 0 || (p.State != Idle && !(p.State == Showing && p.cur.kind == kindChatter)) {
		return false
	}
	if a.Form == "" {
		a.Form = forms.Ingat
	}
	if a.AskFor <= 0 {
		a.AskFor = ChoiceAskFor
	}
	p.State, p.choice, p.choiceKeys, p.typedAt = ChoiceWait, a, false, now
	p.cur, p.hideAt = bubble{}, time.Time{}
	return true
}

// FocusChoice is a click or Alt+Space on the question: the keys work now.
func (p *Presenter) FocusChoice(now time.Time) bool {
	if p.State != ChoiceWait {
		return false
	}
	p.choiceKeys, p.typedAt = true, now
	return true
}

// ChoiceKey handles a key on the focused question. ok=false: not an answer.
// Esc closes without answering (id "").
func (p *Presenter) ChoiceKey(r rune, now time.Time) (kind, id string, ok bool) {
	if p.State != ChoiceWait || !p.choiceKeys {
		return "", "", false
	}
	kind = p.choice.Kind
	if r == 0x1B {
		p.next(now)
		return kind, "", true
	}
	for _, c := range p.choice.Choices {
		if (r == '\r' && c.Default) || (r != '\r' && strings.EqualFold(string(r), string(c.Key))) {
			p.next(now)
			return kind, c.ID, true
		}
	}
	return "", "", false
}

func (p *Presenter) choiceBubble() string {
	hint := HintChoiceIdle
	if p.choiceKeys {
		hint = p.choice.Hint()
	}
	return p.choice.Text + "\n" + hint
}

func (p *Presenter) choiceTick(now time.Time) {
	limit := p.choice.AskFor
	if p.choiceKeys {
		limit = p.idleClose()
	}
	if now.Sub(p.typedAt) >= limit {
		p.next(now)
	}
}

// Say shows a short text for a while without asking anything (the morning
// greeting). Like chatter it is replaceable and never queued.
func (p *Presenter) Say(text string, d time.Duration, now time.Time) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if d <= 0 {
		d = DefaultShow
	}
	p.offer(bubble{text: text, kind: kindChatter, d: d}, now)
}

// SayJoke shows a daily joke like Say, but its timer stops while the cursor is on
// it (see HoverPause).
func (p *Presenter) SayJoke(text string, d time.Duration, now time.Time) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if d <= 0 {
		d = DefaultShow
	}
	p.offer(bubble{text: text, kind: kindChatter, d: d, joke: true}, now)
}

// SetHover tells whether the cursor is on the bubble (or its grip).
func (p *Presenter) SetHover(over bool) { p.hoverOver = over }
