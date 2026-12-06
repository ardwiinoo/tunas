package overlay

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
)

var dotScales = []float64{1, 1.25, 1.5, 2}

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

// ---- DotsFrame ----

func TestDotsFrameGeometry(t *testing.T) {
	for _, s := range dotScales {
		for ms := 0; ms < 3300; ms += 7 {
			d := DotsFrame(time.Duration(ms)*time.Millisecond, s)
			for i, dot := range d {
				if !near(float64(dot.X), float64(i-1)*14*s, 1e-4) {
					t.Fatalf("scale %v dot %d x %v: not 14 px apart", s, i, dot.X)
				}
				if !near(float64(dot.R), 3*s, 1e-4) {
					t.Fatalf("radius %v", dot.R)
				}
				if float64(dot.Y) < -3*s-1e-4 || float64(dot.Y) > 3*s+1e-4 {
					t.Fatalf("scale %v t=%dms dot %d moved %v", s, ms, i, dot.Y)
				}
				if dot.A < 0.45-1e-6 || dot.A > 1+1e-6 {
					t.Fatalf("opacity %v out of 0.45..1", dot.A)
				}
			}
		}
	}
}

func TestDotsFrameWaveAndPeriod(t *testing.T) {
	for _, s := range dotScales {
		for ms := 0; ms < 2400; ms += 13 {
			at := time.Duration(ms) * time.Millisecond
			a, b := DotsFrame(at, s), DotsFrame(at+DotPeriod, s)
			for i := range a {
				if !near(float64(a[i].Y), float64(b[i].Y), 1e-3) || !near(float64(a[i].A), float64(b[i].A), 1e-4) {
					t.Fatalf("not periodic at %v dot %d", at, i)
				}
			}
			// each circle is the previous one a third of a cycle later
			for i := 1; i < 3; i++ {
				late := DotsFrame(at+time.Duration(i)*DotPeriod/3, s)
				if !near(float64(late[i].Y), float64(a[0].Y), 2e-3) || !near(float64(late[i].A), float64(a[0].A), 2e-4) {
					t.Fatalf("dot %d is not dot 0 shifted by %d/3 of a cycle at %v", i, i, at)
				}
			}
		}
	}
}

func TestDotsFrameKnownValues(t *testing.T) {
	d := DotsFrame(0, 1)
	if d[0].Y != 0 || !near(float64(d[0].A), 0.725, 1e-4) {
		t.Fatalf("t=0: first circle at rest, half way in opacity: %+v", d[0])
	}
	// at a quarter cycle the first circle is at the bottom (sin = 1 is the top: Y = -3), dimmest at the bottom
	q := DotsFrame(DotPeriod/4, 1)
	if !near(float64(q[0].Y), -3, 1e-3) || !near(float64(q[0].A), 1, 1e-4) {
		t.Fatalf("quarter cycle: %+v", q[0])
	}
	h := DotsFrame(3*DotPeriod/4, 1)
	if !near(float64(h[0].Y), 3, 1e-3) || !near(float64(h[0].A), 0.45, 1e-4) {
		t.Fatalf("three quarters: %+v", h[0])
	}
	// the border of the cycle is the start
	e := DotsFrame(DotPeriod, 1)
	if !near(float64(e[0].Y), 0, 1e-3) || !near(float64(e[0].A), float64(d[0].A), 1e-4) {
		t.Fatalf("end of the cycle: %+v", e[0])
	}
	if DotPeriod < 1050*time.Millisecond || DotPeriod > 1150*time.Millisecond {
		t.Fatalf("the cycle is about 1.1 s, not %v", DotPeriod)
	}
}

func TestDotsStillIsOneLevelFrame(t *testing.T) {
	for _, s := range dotScales {
		for i, dot := range DotsStill(s) {
			if dot.Y != 0 || dot.A != 1 || !near(float64(dot.R), 3*s, 1e-4) || !near(float64(dot.X), float64(i-1)*14*s, 1e-4) {
				t.Fatalf("still circle %d: %+v", i, dot)
			}
		}
	}
}

func TestDotsFrameDoesNotAllocate(t *testing.T) {
	var sink Dots
	if n := testing.AllocsPerRun(200, func() { sink = DotsFrame(317*time.Millisecond, 1.5) }); n != 0 {
		t.Fatalf("DotsFrame allocates %v times", n)
	}
	_ = sink
}

func TestDrawDotsAddsFewAllocations(t *testing.T) {
	c := NewCanvas(WindowW, WindowH)
	r := DotsRow{On: true, CX: 50, CY: 50, T: 300 * time.Millisecond}
	DrawDots(c, r, 1)
	// the path lives on the stack; only what the canvas allocates per fill (three circles, about 2 each)
	if n := testing.AllocsPerRun(50, func() { DrawDots(c, r, 1) }); n > 9 {
		t.Errorf("the circles allocate %v times a frame", n)
	}
	r.On = false
	if n := testing.AllocsPerRun(50, func() { DrawDots(c, r, 1) }); n != 0 {
		t.Errorf("an absent row allocates %v times", n)
	}
}

// ---- style x phase ----

// waitingAt is a presenter with a request pending for d, in the style st.
func waitingAt(st LoadingStyle, d time.Duration) (*Presenter, time.Time) {
	picks := 0
	p := loadingPresenter(&picks)
	p.Style = st
	clk := &fakeClock{now: t0}
	p.OnHotkey(clk.now)
	p.Type([]rune("halo"), clk.now)
	p.Submit(clk.now)
	for e := 100 * time.Millisecond; e <= d; e += 100 * time.Millisecond {
		p.Tick(clk.add(100 * time.Millisecond))
	}
	return p, clk.now
}

func TestStyleByPhaseTable(t *testing.T) {
	type row struct {
		style   LoadingStyle
		at      time.Duration
		state   State
		text    string
		compact bool
		circles bool
		dots    bool // the sentence gets animated text dots
	}
	rows := []row{
		{StyleText, 1 * time.Second, Thinking, "bentar ya...", false, false, true},
		{StyleText, 4 * time.Second, Slow, "agak lama ya...", false, false, true},
		{StyleText, 9 * time.Second, VerySlow, "maaf lama, masih nyari jawabannya...\n" + CancelHint, false, false, true},
		{StyleDots, 1 * time.Second, Thinking, "", true, true, false},
		{StyleDots, 4 * time.Second, Slow, "", true, true, false},
		{StyleDots, 9 * time.Second, VerySlow, CancelHint, true, true, false},
		{StyleBoth, 1 * time.Second, Thinking, "bentar ya\n", false, true, false},
		{StyleBoth, 4 * time.Second, Slow, "agak lama ya\n", false, true, false},
		{StyleBoth, 9 * time.Second, VerySlow, "maaf lama, masih nyari jawabannya\n" + CancelHint + "\n", false, true, false},
	}
	for _, r := range rows {
		p, now := waitingAt(r.style, r.at)
		if p.State != r.state {
			t.Fatalf("%s at %v: state %s, want %s", r.style, r.at, p.State, r.state)
		}
		text, compact := p.WaitLayout()
		if text != r.text || compact != r.compact || p.Circles() != r.circles || p.Compact() != r.compact {
			t.Errorf("%s/%s: text %q compact %v circles %v, want %q %v %v", r.style, r.state, text, compact, p.Circles(), r.text, r.compact, r.circles)
		}
		if (p.TextDots(now) > 0) != r.dots {
			t.Errorf("%s/%s: text dots %d", r.style, r.state, p.TextDots(now))
		}
		if strings.Contains(text, "lagi nanya") {
			t.Errorf("%s/%s: a sentence in a style without sentences", r.style, r.state)
		}
		if !p.Waiting() || !p.KeysWanted() {
			t.Errorf("%s/%s: the state machine changed (Esc must work)", r.style, r.state)
		}
	}
}

// The style text is the behaviour from before Fase 20, byte for byte: the same text to lay
// out, the same animated text dots, in every state and at every moment.
func TestStyleTextIsTheOldBehaviour(t *testing.T) {
	for _, st := range []LoadingStyle{"", StyleText} {
		for ms := 0; ms <= 12000; ms += 100 {
			p, now := waitingAt(st, time.Duration(ms)*time.Millisecond)
			if txt, compact := p.WaitLayout(); txt != p.BubbleText() || compact {
				t.Fatalf("style %q at %dms: %q compact %v, BubbleText %q", st, ms, txt, compact, p.BubbleText())
			}
			if p.Circles() || p.Compact() {
				t.Fatalf("style %q shows circles", st)
			}
			if p.TextDots(now) != p.Dots(now) {
				t.Fatalf("style %q at %dms: text dots %d, old %d", st, ms, p.TextDots(now), p.Dots(now))
			}
			// and what the renderer makes of it
			lines := Wrap(p.BubbleText(), 200, mono)
			a, b := WithDots(lines, p.TextDots(now)), WithDots(lines, p.Dots(now))
			if strings.Join(a, "|") != strings.Join(b, "|") {
				t.Fatalf("style %q at %dms: lines differ", st, ms)
			}
		}
	}
	// the thresholds did not move: 3 s and 8 s
	for _, c := range []struct {
		at time.Duration
		s  State
	}{{2900 * time.Millisecond, Thinking}, {3 * time.Second, Slow}, {7900 * time.Millisecond, Slow}, {8 * time.Second, VerySlow}} {
		for _, st := range []LoadingStyle{StyleText, StyleDots, StyleBoth} {
			if p, _ := waitingAt(st, c.at); p.State != c.s {
				t.Errorf("%s at %v: %s, want %s", st, c.at, p.State, c.s)
			}
		}
	}
}

// Nothing but a pending request changes with the style.
func TestStyleOnlyAffectsWaiting(t *testing.T) {
	picks := 0
	for _, st := range []LoadingStyle{StyleDots, StyleBoth} {
		p := loadingPresenter(&picks)
		p.Style = st
		clk := &fakeClock{now: t0}
		if txt, c := p.WaitLayout(); txt != p.BubbleText() || c {
			t.Fatalf("%s idle", st)
		}
		p.OnHotkey(clk.now)
		p.Type([]rune("hai"), clk.now)
		if txt, c := p.WaitLayout(); txt != p.BubbleText() || c || p.Circles() {
			t.Fatalf("%s while typing: %q", st, txt)
		}
		p.Say("Halo!", 0, clk.now)
		if txt, c := p.WaitLayout(); txt != p.BubbleText() || c || p.Circles() {
			t.Fatalf("%s for another bubble: %q", st, txt)
		}
	}
}

func TestBothHasNoTextDots(t *testing.T) {
	for _, at := range []time.Duration{time.Second, 4 * time.Second, 9 * time.Second} {
		p, now := waitingAt(StyleBoth, at)
		txt, _ := p.WaitLayout()
		for _, l := range strings.Split(txt, "\n") {
			if strings.HasSuffix(l, ".") || strings.HasSuffix(l, "…") {
				t.Errorf("at %v: %q still ends in dots", at, l)
			}
		}
		lines := Wrap(txt, 200, mono)
		if got := WithDots(lines, p.TextDots(now)); strings.Join(got, "|") != strings.Join(lines, "|") {
			t.Errorf("at %v: the renderer adds text dots to %q", at, lines)
		}
	}
}

// ---- the compact bubble ----

func TestCompactSizeAndPlacementFourScales(t *testing.T) {
	for _, hint := range []string{"", CancelHint} {
		bw, bh := CompactSize(hint, mono)
		if hint == "" && (bw != 56 || bh != 32) {
			t.Fatalf("the compact bubble is 56x32, not %vx%v", bw, bh)
		}
		if hint != "" && (bh <= 32 || bw < mono(hint)+2*BubblePad) {
			t.Fatalf("with the hint: %vx%v", bw, bh)
		}
		nw, nh := CompactNeed(hint, mono)
		if nw > WindowW || nh > WindowH {
			t.Fatalf("the compact bubble needs %dx%d, more than the basic window", nw, nh)
		}
		for _, s := range dotScales {
			for _, right := range []bool{true, false} {
				l := CornerLayout(right, WindowW, WindowH)
				sc := ComputeSceneCompact(l, hint, mono)
				b := sc.Bubble
				if b.X < 0 || b.Y < 0 || b.X+b.W > WindowW || b.Y+b.H > WindowH {
					t.Fatalf("scale %v: the bubble %+v leaves the window", s, b)
				}
				if b.Y+b.H > sc.Char.Y {
					t.Fatalf("the bubble covers the character: %+v %+v", b, sc.Char)
				}
				if sc.Grip.W != 0 {
					t.Fatal("the compact bubble has no grip")
				}
				// the circles lie inside the bubble, also when moving
				for ms := 0; ms < 1200; ms += 50 {
					for _, d := range DotsFrame(time.Duration(ms)*time.Millisecond, s) {
						x := (sc.Dots.CX*s + float64(d.X)) / s
						y := (sc.Dots.CY*s + float64(d.Y)) / s
						r := float64(d.R) / s
						if x-r < b.X || x+r > b.X+b.W || y-r < b.Y || y+r > b.Y+CompactH {
							t.Fatalf("scale %v: a circle leaves the bubble at %dms", s, ms)
						}
					}
				}
				// and it is really painted on a canvas of that scale
				face, err := NewFace(14 * s)
				if err != nil {
					t.Skip("no font")
				}
				c := NewCanvas(int(WindowW*s), int(WindowH*s))
				Frame(c, Procedural{}, sc, forms.Biasa, face, Anim{Still: true}, s)
			}
		}
		// below the character the tail points up and the circles stay in the bubble
		below := ComputeSceneCompact(Layout{WinW: 340, WinH: 300, Char: Rect{X: 100, Y: 20, W: CharW, H: CharH}, Below: true}, hint, mono)
		if below.Bubble.Y < 20+CharH || below.Grip.W != 0 {
			t.Fatalf("below: %+v", below)
		}
	}
}

func TestCompactIgnoresTheChosenBubbleSize(t *testing.T) {
	// the compact scene has no size parameter at all; the same text laid out as a normal
	// bubble of the largest size is a different, bigger bubble
	l := CornerLayout(true, WindowW, WindowH)
	c := ComputeSceneCompact(l, "", mono)
	big := ComputeSceneLaid(l, BubbleSize{W: 420, H: 300}, true, "x", mono)
	if c.Bubble.W != CompactW || c.Bubble.H != CompactH || big.Bubble.W == c.Bubble.W {
		t.Fatalf("compact %+v, big %+v", c.Bubble, big.Bubble)
	}
	for y := 0.0; y < WindowH; y += 2 {
		for x := 0.0; x < WindowW; x += 2 {
			if c.HitTest(x, y) == HitGrip {
				t.Fatalf("the grip answers at %v,%v", x, y)
			}
		}
	}
}

func TestCirclesRowOfASentenceBubble(t *testing.T) {
	p, _ := waitingAt(StyleBoth, time.Second)
	txt, _ := p.WaitLayout()
	sc := ComputeSceneLaid(CornerLayout(true, WindowW, WindowH), DefaultBubble, false, txt, mono).WithCirclesRow()
	if !sc.Dots.On || sc.Dots.CY < sc.Bubble.Y || sc.Dots.CY > sc.Bubble.Y+sc.Bubble.H {
		t.Fatalf("circles row %+v in %+v", sc.Dots, sc.Bubble)
	}
	if len(sc.Lines) != 2 || sc.Lines[1] != "" {
		t.Fatalf("the last row is kept free for the circles: %q", sc.Lines)
	}
	if sc.Grip.W == 0 {
		t.Fatal("style both keeps the normal bubble with its grip")
	}
}

func TestFramePaintsTheCircles(t *testing.T) {
	for _, s := range dotScales {
		l := CornerLayout(true, WindowW, WindowH)
		sc := ComputeSceneCompact(l, "", mono)
		sc.Dots.T = 250 * time.Millisecond
		face, err := NewFace(14 * s)
		if err != nil {
			t.Skip("no font")
		}
		c := NewCanvas(int(WindowW*s), int(WindowH*s))
		Frame(c, Procedural{}, sc, forms.Biasa, face, Anim{Still: true}, s)
		// the middle circle is dark at its centre
		x, y := int(sc.Dots.CX*s), int(sc.Dots.CY*s)
		i := c.Img.PixOffset(x, y+int(DotsFrame(sc.Dots.T, s)[1].Y))
		if c.Img.Pix[i+3] < 100 {
			t.Errorf("scale %v: nothing painted at the middle circle", s)
		}
	}
}

// ---- pacing ----

func TestWaitFrameSkipped(t *testing.T) {
	p, now := waitingAt(StyleDots, time.Second)
	if p.WaitFrameSkipped(now, now.Add(-time.Second), Thinking, false) {
		t.Fatal("moving circles are drawn every frame")
	}
	if !p.WaitFrameSkipped(now, now.Add(-500*time.Millisecond), Thinking, true) {
		t.Fatal("still circles are redrawn only every stillFrameInterval")
	}
	if p.WaitFrameSkipped(now, now.Add(-stillFrameInterval), Thinking, true) {
		t.Fatal("after stillFrameInterval it is drawn again")
	}
	if p.WaitFrameSkipped(now, now.Add(-100*time.Millisecond), Slow, true) {
		t.Fatal("a new phase (the Esc hint) is drawn at once")
	}
	q, now := waitingAt(StyleText, time.Second)
	if q.WaitFrameSkipped(now, now, Thinking, true) {
		t.Fatal("the style text keeps its own pacing")
	}
}
