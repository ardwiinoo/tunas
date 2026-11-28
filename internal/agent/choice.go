package agent

import (
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
)

// Choice is one answer of a choice bubble. Key is the letter that picks it
// (case does not matter); Default marks the answer Enter picks.
type Choice struct {
	Key     rune
	Label   string
	ID      string
	Default bool
}

// ChoiceAsk is a question with keyed answers, shown by the overlay without
// taking focus (the overtime question; later greetings and the thirst bubble).
type ChoiceAsk struct {
	Kind    string // what the answer is for, e.g. "lembur"
	Text    string
	Choices []Choice
	Form    forms.Form    // the character's look while it waits (default ingat)
	AskFor  time.Duration // how long it waits unanswered (default 2 min)
}

// Hint lists the keys: "Enter = Ya · S = sekarang".
func (a ChoiceAsk) Hint() string {
	var parts []string
	for _, c := range a.Choices {
		key := strings.ToUpper(string(c.Key))
		if c.Default {
			key = "Enter"
		}
		parts = append(parts, key+" = "+c.Label)
	}
	return strings.Join(parts, " · ")
}
