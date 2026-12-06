package overlay

import (
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
	"github.com/ardwiinoo/tunas/modes"
)

func first(int) int { return 0 }

func TestClickReactionsHaveAGap(t *testing.T) {
	p := &Presenter{}
	p.SetClickLines([]string{"Eh, geli!", "Halo juga!"})
	if r := p.Click(tNow, first); r != ReactHop || p.hopAt != tNow {
		t.Fatalf("first click = %v", r)
	}
	if got := p.Look(tNow.Add(100 * time.Millisecond)); got.Hop <= 0 || got.Form != forms.Senang {
		t.Fatalf("no hop after a click: %+v", got)
	}
	for _, d := range []time.Duration{0, time.Second, ReactGap - time.Millisecond} {
		if r := p.Click(tNow.Add(d), first); r != ReactNone {
			t.Errorf("a click %v after the last reacted: %v", d, r)
		}
	}
	if r := p.Click(tNow.Add(ReactGap), func(n int) int { return 1 }); r != ReactBlink {
		t.Fatalf("after the gap = %v", r)
	}
	if r := p.Click(tNow.Add(2*ReactGap), func(n int) int { return 2 }); r != ReactSay || p.State != Showing {
		t.Fatalf("a line = %v (state %v)", r, p.State)
	}
	if got := p.BubbleText(); got != "Eh, geli!" && got != "Halo juga!" {
		t.Fatalf("bubble %q", got)
	}
	at := tNow.Add(2 * ReactGap)
	p.Tick(at.Add(ReactShowFor - time.Millisecond))
	if p.State != Showing {
		t.Fatal("hidden too early")
	}
	p.Tick(at.Add(ReactShowFor))
	if p.State != Idle {
		t.Fatalf("still %v", p.State)
	}
}

func TestClickDoesNotInterrupt(t *testing.T) {
	for _, st := range []State{Input, Thinking, Confirm, WorklogAsk, TegurAsk, ChoiceWait, Reply} {
		p := &Presenter{}
		p.SetClickLines([]string{"x"})
		p.State = st
		if r := p.Click(tNow, first); r != ReactNone || p.State != st || !p.lastReact.IsZero() {
			t.Errorf("state %v: reaction %v, state now %v", st, r, p.State)
		}
	}
	// chatter (form speech) gives way to a click
	p := &Presenter{}
	p.SetClickLines([]string{"x"})
	p.OnForm(forms.Output{Form: forms.Fokus, Speech: "fokus ya"}, tNow)
	if p.State != Showing {
		t.Fatal("no chatter")
	}
	if r := p.Click(tNow, func(int) int { return 2 }); r != ReactSay {
		t.Fatalf("a click on chatter = %v", r)
	}
}

func TestClickWithoutAnimationsOrLines(t *testing.T) {
	p := &Presenter{NoAnimations: true}
	if r := p.Click(tNow, first); r != ReactNone {
		t.Fatalf("static character without lines reacted: %v", r)
	}
	p.SetClickLines([]string{"Halo!"})
	if r := p.Click(tNow, first); r != ReactSay {
		t.Fatalf("static character with lines = %v", r)
	}
	q := &Presenter{} // no lines: hop or blink only
	for i := 0; i < 20; i++ {
		r := q.Click(tNow.Add(time.Duration(i)*ReactGap), func(n int) int {
			if n != 2 {
				t.Fatalf("%d reaction kinds without lines", n)
			}
			return i % n
		})
		if r == ReactSay || r == ReactNone {
			t.Fatalf("reaction %v", r)
		}
	}
}

func TestClickLinesNeverRepeatTheLastThree(t *testing.T) {
	ms, err := modes.Load()
	if err != nil {
		t.Fatal(err)
	}
	lines := ms["klik"].Lines["klik"]
	if len(lines) < 8 {
		t.Fatalf("only %d click lines", len(lines))
	}
	p := &Presenter{}
	p.SetClickLines(lines)
	var got []string
	for i := 0; i < 200; i++ {
		now := tNow.Add(time.Duration(i) * ReactGap)
		p.State = Idle
		if r := p.Click(now, func(n int) int { return n - 1 }); r != ReactSay {
			t.Fatalf("not a line: %v", r)
		}
		l := p.BubbleText()
		for _, prev := range got[max(0, len(got)-3):] {
			if prev == l {
				t.Fatalf("%q repeats one of the last three", l)
			}
		}
		got = append(got, l)
	}
	face, _ := NewFace(14)
	for _, l := range lines {
		for _, r := range l {
			if _, ok := face.GlyphAdvance(r); !ok {
				t.Errorf("font has no glyph for %q in %q", r, l)
			}
		}
		if strings.TrimSpace(l) == "" {
			t.Error("empty line")
		}
	}
}

func TestHitTest(t *testing.T) {
	measure := func(s string) float64 { return float64(len(s)) * 7 }
	s := ComputeScene("bottom-right", "", measure)
	c := s.Char
	if got := s.HitTest(c.X+c.W/2, c.Y+c.H/2); got != HitChar {
		t.Fatalf("centre of the character = %v", got)
	}
	for _, pt := range [][2]float64{{0, 0}, {c.X - 1, c.Y + 5}, {c.X + 5, c.Y - 1}, {c.X + c.W, c.Y + 5}, {c.X + 5, c.Y + c.H}} {
		if got := s.HitTest(pt[0], pt[1]); got != HitNone {
			t.Errorf("(%v,%v) outside the character = %v", pt[0], pt[1], got)
		}
	}
	s = ComputeScene("bottom-right", "Halo, ini teks bubble", measure)
	b := s.Bubble
	if got := s.HitTest(b.X+b.W/2, b.Y+b.H/2); got != HitBubble {
		t.Fatalf("bubble = %v", got)
	}
	if got := s.HitTest(s.Grip.X+1, s.Grip.Y+1); got != HitGrip {
		t.Fatalf("grip = %v", got)
	}
	if got := s.HitTest(s.Char.X+s.Char.W/2, s.Char.Y+s.Char.H/2); got != HitChar {
		t.Fatalf("the character under a bubble = %v", got)
	}
	l := ComputeScene("bottom-left", "", measure) // the left corner mirrors it
	if l.HitTest(l.Char.X+10, l.Char.Y+10) != HitChar || l.HitTest(WindowW-10, l.Char.Y+10) != HitNone {
		t.Fatal("left corner")
	}
}

// flattenMenu lists the items of a menu with the items of its submenus in their place.
func flattenMenu(items []MenuItem) []MenuItem {
	var out []MenuItem
	for _, it := range items {
		if len(it.Sub) > 0 {
			out = append(out, flattenMenu(it.Sub)...)
			continue
		}
		out = append(out, it)
	}
	return out
}

func texts(items []MenuItem) []string {
	var out []string
	for _, it := range items {
		if len(it.Sub) > 0 { // a submenu: its items count in their place
			out = append(out, texts(it.Sub)...)
			continue
		}
		out = append(out, it.Text)
	}
	return out
}

func TestQuickMenuAndTrayShareOneActionList(t *testing.T) {
	info := MenuInfo{Status: "Tunas", CharacterShown: true}
	quick, tray := QuickMenu(info), flattenMenu(TrayMenu(info)) // the items of a submenu count in their place
	// every quick entry is in the tray menu, same text, same order
	ti := 0
	for _, q := range quick {
		found := false
		for ; ti < len(tray); ti++ {
			if tray[ti].ID == q.ID {
				if tray[ti].Text != q.Text || tray[ti].Checked != q.Checked {
					t.Errorf("%d differs: %+v vs %+v", q.ID, q, tray[ti])
				}
				found = true
				ti++
				break
			}
		}
		if !found {
			t.Errorf("quick item %q (%d) is missing or out of order in the tray menu", q.Text, q.ID)
		}
	}
	want := "Tulis worklog…|Catat lembur…|Kalender worklog…|Status…|Pindahkan dengan keyboard…|Jangan ganggu 30 menit|Sembunyikan karakter"
	if got := strings.Join(texts(quick), "|"); got != want {
		t.Fatalf("quick menu = %s, want %s", got, want)
	}
	ids := map[int]bool{}
	for _, a := range Actions(info) {
		if ids[a.ID] {
			t.Errorf("duplicate id %d", a.ID)
		}
		ids[a.ID] = true
		if !a.Tray && !a.Quick {
			t.Errorf("%q is in neither menu", a.Text)
		}
	}
	// conditional entries
	info.GameOn, info.FocusAvailable, info.DNDUntil, info.CharacterShown = true, true, "15:30", false
	all := strings.Join(texts(QuickMenu(info)), "|")
	for _, w := range []string{"Siram", "Fokus…", "Matikan jangan ganggu (sampai 15:30)", "Tampilkan karakter"} {
		if !strings.Contains(all, w) {
			t.Errorf("quick menu lacks %q: %s", w, all)
		}
	}
	if strings.Contains(strings.Join(texts(QuickMenu(MenuInfo{})), "|"), "Siram") {
		t.Error("watering offered with the game off")
	}
	// tray-only items stay out of the quick menu
	for _, q := range quick {
		switch q.ID {
		case CmdPause, CmdProjects, CmdDomains, CmdCopyToken, CmdClipboard, CmdMuteWorklog, CmdLog, CmdConfigDir, CmdQuit, CmdAlwaysVisible:
			t.Errorf("tray-only item %q in the quick menu", q.Text)
		}
	}
}
