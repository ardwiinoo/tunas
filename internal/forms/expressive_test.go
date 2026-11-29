package forms

import (
	"testing"
	"time"
)

func at(h, m int) time.Time { return time.Date(2026, 11, 23, h, m, 0, 0, time.UTC) }

// The new states and their place in the priority list:
// ingat > kaget > semangat/senang > haus > ngopi > ngantuk > tidur > fokus > biasa.
func TestExpressivePriorities(t *testing.T) {
	day := at(14, 0)
	tests := []struct {
		name string
		s    Signals
		want Form
	}{
		{"kaget alone", Signals{KagetAt: day.Add(-time.Second)}, Kaget},
		{"kaget expired", Signals{KagetAt: day.Add(-4 * time.Second)}, Biasa},
		{"kaget beats semangat", Signals{KagetAt: day, SemangatAt: day}, Kaget},
		{"kaget beats senang", Signals{KagetAt: day, TaskDoneAt: day}, Kaget},
		{"kaget beats haus", Signals{KagetAt: day, Thirsty: true}, Kaget},
		{"kaget beats fokus", Signals{KagetAt: day, Category: "work"}, Kaget},
		{"ingat beats kaget", Signals{KagetAt: day, ReminderAt: day, ReminderText: "x"}, Ingat},
		{"override beats kaget", Signals{KagetAt: day, Override: Tidur}, Tidur},

		{"semangat alone", Signals{SemangatAt: day.Add(-2 * time.Second)}, Semangat},
		{"semangat expired", Signals{SemangatAt: day.Add(-5 * time.Second)}, Biasa},
		{"semangat beats senang", Signals{SemangatAt: day, TaskDoneAt: day}, Semangat},
		{"semangat beats haus", Signals{SemangatAt: day, Thirsty: true}, Semangat},
		{"semangat beats ngopi", Signals{SemangatAt: day, CoffeeAt: day}, Semangat},
		{"semangat beats fokus", Signals{SemangatAt: day, Category: "work", Focusing: true}, Semangat},
		{"ingat beats semangat", Signals{SemangatAt: day, ReminderAt: day, ReminderText: "x"}, Ingat},
		{"senang alone after semangat expired", Signals{SemangatAt: day.Add(-5 * time.Second), TaskDoneAt: day.Add(-time.Second)}, Senang},

		{"haus beats ngopi", Signals{Thirsty: true, CoffeeAt: day}, Haus},
		{"haus beats ngantuk", Signals{Thirsty: true, Idle: 6 * time.Minute}, Haus},
		{"ngopi alone", Signals{CoffeeAt: day.Add(-time.Minute), Idle: time.Hour}, Ngopi}, // away at the break: still ngopi
		{"ngopi beats ngantuk", Signals{CoffeeAt: day.Add(-time.Minute), Idle: 6 * time.Minute}, Ngopi},
		{"ngopi beats fokus", Signals{CoffeeAt: day.Add(-time.Minute), Idle: 50 * time.Second, Category: "work"}, Ngopi},
		{"ngopi ends after 5 minutes", Signals{CoffeeAt: day.Add(-5 * time.Minute), Idle: 5 * time.Minute, Category: "work"}, Ngantuk},
		{"ngopi ends when a new focus session starts", Signals{CoffeeAt: day.Add(-time.Minute), Focusing: true}, Fokus},
		{"ngopi survives the first input right after the session", Signals{CoffeeAt: day.Add(-10 * time.Second), Idle: time.Second}, Ngopi},
		{"ngopi ends when the owner types again", Signals{CoffeeAt: day.Add(-2 * time.Minute), Idle: time.Second, Category: "work"}, Fokus},
		{"ngopi survives input from before the grace", Signals{CoffeeAt: day.Add(-2 * time.Minute), Idle: 2*time.Minute - 10*time.Second}, Ngopi},

		{"ngantuk idle 5m", Signals{Idle: 5 * time.Minute}, Ngantuk},
		{"not ngantuk idle 4m59", Signals{Idle: 5*time.Minute - time.Second}, Biasa},
		{"ngantuk idle 9m59", Signals{Idle: 10*time.Minute - time.Second}, Ngantuk},
		{"tidur idle 10m", Signals{Idle: 10 * time.Minute}, Tidur},
		{"ngantuk beats fokus", Signals{Idle: 6 * time.Minute, Category: "work"}, Ngantuk},
		{"tidur beats ngantuk at night", Signals{Now: at(23, 0), Idle: 10 * time.Minute}, Tidur},
		{"fokus", Signals{Category: "work"}, Fokus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.s.Now.IsZero() {
				tt.s.Now = day
			}
			if got := newM().Step(tt.s); got.Form != tt.want {
				t.Fatalf("Step = %s, want %s", got.Form, tt.want)
			}
		})
	}
}

func TestNgantukNightWindow(t *testing.T) {
	tests := []struct {
		h, m int
		want Form
	}{
		{21, 59, Biasa}, {22, 0, Ngantuk}, {23, 59, Ngantuk}, {0, 0, Ngantuk}, {4, 59, Ngantuk}, {5, 0, Biasa}, {12, 0, Biasa},
	}
	for _, tt := range tests {
		got := newM().Step(Signals{Now: at(tt.h, tt.m)}).Form
		if got != tt.want {
			t.Errorf("%02d:%02d = %s, want %s", tt.h, tt.m, got, tt.want)
		}
	}
	// at night a working laptop is drowsy too (PRD: ngantuk above fokus)
	if got := newM().Step(Signals{Now: at(23, 30), Category: "work"}).Form; got != Ngantuk {
		t.Errorf("night work = %s", got)
	}
	// a zero clock is no night
	if got := newM().Step(Signals{Category: "work"}).Form; got != Fokus {
		t.Errorf("zero clock = %s", got)
	}
}

func TestNightWindowIsConfigurable(t *testing.T) {
	c := cfg
	c.NightFrom, c.NightTo = 1, 4 // a window that does not cross midnight
	if !c.IsNight(at(1, 0)) || !c.IsNight(at(3, 59)) || c.IsNight(at(4, 0)) || c.IsNight(at(0, 59)) || c.IsNight(at(23, 0)) {
		t.Fatal("window 1..4")
	}
}

func TestNewFormsAreValidAndHaveNoSpeech(t *testing.T) {
	for _, f := range []Form{Ngantuk, Semangat, Kaget, Ngopi} {
		if !Valid(f) {
			t.Errorf("%s is not valid", f)
		}
	}
	day := at(14, 0)
	for _, s := range []Signals{{Now: day, KagetAt: day}, {Now: day, SemangatAt: day}, {Now: day, CoffeeAt: day}, {Now: day, Idle: 6 * time.Minute}} {
		if out := newM().Step(s); out.Speech != "" {
			t.Errorf("%s has speech %q (the other bubbles already speak)", out.Form, out.Speech)
		}
	}
}
