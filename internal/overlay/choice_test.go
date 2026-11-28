package overlay

import (
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
)

func lemburAsk() ChoiceAsk {
	return ChoiceAsk{Kind: "lembur", Text: "Masih kerja? Mulai catat lembur?", Choices: []Choice{
		{Key: 'y', Label: "Ya, mulai dari 17:00", ID: "start_end", Default: true},
		{Key: 's', Label: "Ya, mulai sekarang", ID: "start_now"},
		{Key: 'n', Label: "Bukan lembur", ID: "no"},
		{Key: 't', Label: "Tanya lagi 30 menit", ID: "later"},
	}}
}

func TestChoiceNeedsAClickForKeys(t *testing.T) {
	p := &Presenter{}
	if !p.ChoiceDue(lemburAsk(), tNow) || p.State != ChoiceWait || !p.Visible() {
		t.Fatalf("not shown: %v", p.State)
	}
	if got := p.BubbleText(); !strings.HasPrefix(got, "Masih kerja?") || !strings.Contains(got, HintChoiceIdle) {
		t.Fatalf("bubble %q", got)
	}
	if p.KeysWanted() {
		t.Fatal("the question must not take the keyboard before it is clicked")
	}
	if _, _, ok := p.ChoiceKey('s', tNow); ok || p.State != ChoiceWait {
		t.Fatal("keys must be ignored before the click")
	}
	if l := p.Look(tNow); l.Form != forms.Ingat {
		t.Fatalf("form %v", l.Form)
	}
	p.OnHotkey(tNow) // Alt+Space focuses it
	got := p.BubbleText()
	if !p.KeysWanted() || !strings.Contains(got, "Enter = Ya, mulai dari 17:00") || !strings.Contains(got, "S = Ya, mulai sekarang") ||
		!strings.Contains(got, "N = Bukan lembur") || !strings.Contains(got, "T = Tanya lagi 30 menit") {
		t.Fatalf("after focus: keys %v, bubble %q", p.KeysWanted(), got)
	}
}

func TestChoiceAnswers(t *testing.T) {
	for r, want := range map[rune]string{'\r': "start_end", 's': "start_now", 'S': "start_now", 'n': "no", 'N': "no", 't': "later", 0x1B: ""} {
		p := &Presenter{}
		p.ChoiceDue(lemburAsk(), tNow)
		p.FocusChoice(tNow)
		kind, id, ok := p.ChoiceKey(r, tNow)
		if !ok || kind != "lembur" || id != want || p.State != Idle {
			t.Errorf("key %q = %q %q %v (state %v), want %q and a closed bubble", r, kind, id, ok, p.State, want)
		}
	}
	p := &Presenter{}
	p.ChoiceDue(lemburAsk(), tNow)
	p.FocusChoice(tNow)
	if _, _, ok := p.ChoiceKey('x', tNow); ok || p.State != ChoiceWait {
		t.Fatal("an unrelated key closed the question")
	}
}

func TestChoiceGivesWayToABusyBubble(t *testing.T) {
	p := &Presenter{}
	p.State = Input
	if p.ChoiceDue(lemburAsk(), tNow) || p.State != Input {
		t.Fatal("the question interrupted typing")
	}
	if (&Presenter{}).ChoiceDue(ChoiceAsk{Kind: "x"}, tNow) {
		t.Fatal("a question without answers was shown")
	}
}

func TestChoiceClosesByItselfUnanswered(t *testing.T) {
	p := &Presenter{}
	p.ChoiceDue(lemburAsk(), tNow)
	p.Tick(tNow.Add(ChoiceAskFor - time.Second))
	if p.State != ChoiceWait {
		t.Fatal("closed too early")
	}
	p.Tick(tNow.Add(ChoiceAskFor))
	if p.State != Idle {
		t.Fatalf("still %v after the wait", p.State)
	}
}
