package overlay

import (
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/agent"
	"github.com/ardwiinoo/tunas/modes"
)

func TestWorklogBubbleCarriesTheGreeting(t *testing.T) {
	p := &Presenter{}
	if !p.WorklogDue(7, "Udah jam pulang. Hari ini aktif 7j 20m, worklog 1 poin", tNow) {
		t.Fatal("not shown")
	}
	got := p.BubbleText()
	want := "Udah jam pulang. Hari ini aktif 7j 20m, worklog 1 poin\n" + TextWorklogAsk + "\n" + HintWorklogIdle
	if got != want {
		t.Fatalf("bubble %q, want %q", got, want)
	}
	// a plain reminder is unchanged, and the greeting does not stick to the next one
	q := &Presenter{}
	q.WorklogDue(8, "", tNow)
	if got := q.BubbleText(); got != TextWorklogAsk+"\n"+HintWorklogIdle {
		t.Fatalf("plain bubble %q", got)
	}
	p.next(tNow)
	p.WorklogDue(9, "", tNow)
	if strings.Contains(p.BubbleText(), "jam pulang") {
		t.Fatal("the greeting stuck to the next reminder")
	}
}

func TestSayIsReplaceableChatter(t *testing.T) {
	p := &Presenter{}
	p.Say("Pagi! Hari ini: 2 tugas, 1 pengingat", 8*time.Second, tNow)
	if p.State != Showing || p.BubbleText() != "Pagi! Hari ini: 2 tugas, 1 pengingat" {
		t.Fatalf("state %v, bubble %q", p.State, p.BubbleText())
	}
	p.Tick(tNow.Add(7 * time.Second))
	if p.State != Showing {
		t.Fatal("hidden before 8 seconds")
	}
	p.Tick(tNow.Add(8 * time.Second))
	if p.State != Idle {
		t.Fatalf("still %v after 8 seconds", p.State)
	}
	p.Say("   ", time.Second, tNow)
	if p.State != Idle {
		t.Fatal("an empty text opened a bubble")
	}
	// it never interrupts typing
	p.OnHotkey(tNow)
	p.Say("Pagi!", 8*time.Second, tNow)
	if p.State != Input {
		t.Fatalf("a greeting interrupted the text box: %v", p.State)
	}
}

func TestGreetingTextsHaveGlyphs(t *testing.T) {
	face, err := NewFace(14)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := modes.Load()
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, ls := range ms["sapa"].Lines {
		for _, l := range ls {
			texts = append(texts,
				agent.MorningText(l, agent.DayInfo{Date: "x", Tasks: 2, Reminders: 1, TomorrowHoliday: "Hari Natal"}),
				agent.EveningText(l, agent.DayInfo{ActiveMinutes: 440, Worklog: 1}),
				agent.EveningText(l, agent.DayInfo{}),
				agent.MorningText(l, agent.DayInfo{Date: "x"}))
		}
	}
	if len(texts) == 0 {
		t.Fatal("modes/sapa.yaml has no lines")
	}
	for _, s := range texts {
		for _, r := range agent.PlainText(s) {
			if r == 10 { // a new line is not drawn as a glyph
				continue
			}
			if _, ok := face.GlyphAdvance(r); !ok {
				t.Errorf("font has no glyph for %q (U+%04X) in %q", r, r, s)
			}
		}
	}
	for _, phase := range []string{"pagi", "siang", "sore", "pulang"} {
		if len(ms["sapa"].Lines[phase]) < 4 {
			t.Errorf("lines.%s has fewer than 4 lines: the last-three rule needs room", phase)
		}
	}
}
