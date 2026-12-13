package overlay

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
)

// drawInto draws on a canvas that is reused (a fresh canvas per frame is slow under the race detector).
func drawInto(c *Canvas, f forms.Form, a Anim) [32]byte {
	c.Clear()
	Procedural{}.DrawCharacter(c, f, petScene().Char, a, 1)
	return sha256.Sum256(c.Img.Pix)
}

var newForms = []forms.Form{forms.Ngantuk, forms.Semangat, forms.Kaget, forms.Ngopi}

func TestNewFormsLookDifferentFromEachOtherAndFromBiasa(t *testing.T) {
	seen := map[[32]byte]forms.Form{}
	for _, f := range append([]forms.Form{forms.Biasa, forms.Fokus, forms.Tidur, forms.Senang, forms.Haus}, newForms...) {
		_, h := drawChar(f, Anim{T: 10, Still: true})
		if prev, dup := seen[h]; dup {
			t.Errorf("%s looks the same as %s", f, prev)
		}
		seen[h] = f
	}
}

func TestNewFormsStayInsideTheWindowAtEveryMoment(t *testing.T) {
	c := NewCanvas(WindowW, WindowH)
	for _, f := range newForms {
		for _, stage := range []int{0, StageFlowering} {
			for _, tt := range []float64{0, 0.15, 0.3, 0.6, 1.1, 2.4, 5.2, 7.9, 11.3} { // jump, tremble, yawns
				drawInto(c, f, Anim{T: tt, Stage: stage})
				pix, stride := c.Img.Pix, c.Img.Stride
				w := c.Img.Bounds().Dx()
				last := (c.Img.Bounds().Dy() - 1) * stride
				for x := 0; x < w; x++ { // the alpha of the top and the bottom row
					if pix[x*4+3] > 0 {
						t.Fatalf("%s stage %d t=%.1f touches the top edge", f, stage, tt)
					}
					if pix[last+x*4+3] > 0 {
						t.Fatalf("%s stage %d t=%.1f touches the bottom edge", f, stage, tt)
					}
				}
			}
		}
	}
}

// With animations off (and in eco mode) the pose is the same at every moment.
func TestStillPosesDoNotMove(t *testing.T) {
	c := NewCanvas(WindowW, WindowH)
	for _, f := range append([]forms.Form{forms.Biasa, forms.Fokus}, newForms...) {
		ref := drawInto(c, f, Anim{T: 10, Still: true})
		for _, tt := range []float64{0, 0.3, 1.7, 4.4, 7.1, 13, 99.5} {
			if h := drawInto(c, f, Anim{T: tt, Still: true}); h != ref {
				t.Errorf("%s moves at t=%v although Still is set", f, tt)
			}
		}
	}
}

// The idle forms do move when animations are on.
func TestIdleFormsAnimate(t *testing.T) {
	c := NewCanvas(WindowW, WindowH)
	for _, f := range []forms.Form{forms.Biasa, forms.Fokus, forms.Ngantuk} {
		frames := map[[32]byte]bool{}
		for tt := 0.0; tt < 40; tt += 3.3 {
			frames[drawInto(c, f, Anim{T: tt})] = true
		}
		if len(frames) < 4 {
			t.Errorf("%s has only %d distinct frames in a minute", f, len(frames))
		}
	}
}

func TestBlinksComeEvery3To7SecondsAndAreCaughtBySlowFrames(t *testing.T) {
	for _, salt := range []uint64{1, 2} {
		var starts []float64
		prev := false
		const step = 0.01
		for tt := 0.0; tt < 1200; tt += step {
			on := idleBlink(tt, salt)
			if on && !prev {
				starts = append(starts, tt)
			}
			prev = on
		}
		if len(starts) < 150 {
			t.Fatalf("salt %d: %d blinks in 20 minutes", salt, len(starts))
		}
		for i := 1; i < len(starts); i++ {
			if gap := starts[i] - starts[i-1]; gap < 3-0.02 || gap > 7+0.02 {
				t.Fatalf("salt %d: gap %.2f s between blinks %d and %d", salt, gap, i-1, i)
			}
		}
		// frames come at least every 200 ms (150 ms interval on a 66 ms tick): each blink is seen
		for _, s := range starts {
			seen := false
			for f := s; f < s+0.2; f += 0.2 { // the worst case: a frame just before the blink and one 200 ms later
				seen = seen || idleBlink(f+0.0001, salt) || idleBlink(f+0.1, salt)
			}
			if !seen {
				t.Fatalf("a blink at %.2f is too short to be seen", s)
			}
		}
	}
	if idleBlink(-1, 1) {
		t.Error("blink before the start")
	}
}

func TestGlanceAndYawnStayInRange(t *testing.T) {
	left, right, yawned := false, false, false
	for tt := 0.0; tt < 600; tt += 0.05 {
		g := idleGlance(tt, 1)
		if g < -1 || g > 1 {
			t.Fatalf("glance %v at %v", g, tt)
		}
		left, right = left || g < -0.9, right || g > 0.9
		y := yawnAmount(tt)
		if y < 0 || y > 1 {
			t.Fatalf("yawn %v at %v", y, tt)
		}
		yawned = yawned || y > 0.9
	}
	if !left || !right || !yawned {
		t.Fatalf("a glance to the left=%v, to the right=%v, a yawn=%v never happened", left, right, yawned)
	}
	if idleGlance(-3, 1) != 0 || yawnAmount(-3) != 0 {
		t.Fatal("something moves before the start")
	}
}

// A frame of an idle form costs no more allocations than before Fase 14a (68,
// or 71 while the eyes are shut, measured on main): the micro-animations are
// pure functions of the clock and add no paths.
func TestIdleFramesDoNotAllocateMore(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector adds allocations of its own")
	}
	c := NewCanvas(WindowW, WindowH)
	scene := petScene()
	limits := map[forms.Form]float64{forms.Biasa: 71, forms.Fokus: 71, forms.Ngantuk: 95, forms.Semangat: 105, forms.Kaget: 120, forms.Ngopi: 120}
	for f, limit := range limits {
		for _, tt := range []float64{0.5, 1.9, 3.2, 6.5, 10, 17.1, 40} {
			n := testing.AllocsPerRun(20, func() {
				c.Clear()
				Procedural{}.DrawCharacter(c, f, scene.Char, Anim{T: tt}, 1)
			})
			if n > limit {
				t.Errorf("%s at t=%v: %v allocations per frame, limit %v", f, tt, n, limit)
			}
		}
	}
}

func TestPaceNeverExceeds15FPS(t *testing.T) {
	if fps := 1000.0 / visibleTick; fps > MaxFPS {
		t.Fatalf("%.1f fps at the visible tick", fps)
	}
	if fps := float64(time.Second) / float64(idleFrameInterval); fps > MaxFPS {
		t.Fatalf("%.1f fps for the idle character", fps)
	}
	if stillFrameInterval < time.Second {
		t.Fatal("a pose that cannot move is redrawn more than once a second")
	}
}

func TestIdleFrameSkipping(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	old := now.Add(-time.Hour)
	tests := []struct {
		name      string
		p         Presenter
		motionAt  time.Time
		formAt    time.Time
		lastDraw  time.Time
		cal, eco  bool
		wantSkip  bool
		afterWait time.Duration // draw again after this much time (0 = not checked)
	}{
		{"a frame was drawn a moment ago", Presenter{}, old, old, now.Add(-70 * time.Millisecond), false, false, true, 0},
		{"the idle interval has passed", Presenter{}, old, old, now.Add(-150 * time.Millisecond), false, false, false, 0},
		{"first frame", Presenter{}, old, old, time.Time{}, false, false, false, 0},
		{"animations off: still pose, drawn every 2 s", Presenter{NoAnimations: true}, old, old, now.Add(-time.Second), false, false, true, 0},
		{"animations off, 2 s later", Presenter{NoAnimations: true}, old, old, now.Add(-2 * time.Second), false, false, false, 0},
		{"eco mode: drawn every 2 s", Presenter{}, old, old, now.Add(-time.Second), false, true, true, 0},
		{"eco mode, 2 s later", Presenter{}, old, old, now.Add(-2 * time.Second), false, true, false, 0},
		{"a click wiggle runs: every frame", Presenter{}, now.Add(-time.Second), old, now.Add(-70 * time.Millisecond), false, false, false, 0},
		{"a form just changed: every frame, even in eco mode", Presenter{}, old, now.Add(-500 * time.Millisecond), now.Add(-70 * time.Millisecond), false, true, false, 0},
		{"a bubble is up", Presenter{State: Reply}, old, old, now.Add(-10 * time.Millisecond), false, false, false, 0},
		{"the calendar is open", Presenter{}, old, old, now.Add(-10 * time.Millisecond), true, false, false, 0},
		{"semangat hops every tick", Presenter{Form: forms.Semangat}, old, old, now.Add(-70 * time.Millisecond), false, false, false, 0},
		{"kaget jumps every tick", Presenter{Form: forms.Kaget}, old, old, now.Add(-70 * time.Millisecond), false, false, false, 0},
		{"semangat in eco mode rests", Presenter{Form: forms.Semangat}, old, old, now.Add(-time.Second), false, true, true, 0},
		{"ngopi steam at the idle rate", Presenter{Form: forms.Ngopi}, old, old, now.Add(-70 * time.Millisecond), false, false, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.p
			if got := p.IdleFrameSkipped(now, tt.motionAt, tt.formAt, tt.lastDraw, tt.cal, tt.eco); got != tt.wantSkip {
				t.Fatalf("skipped = %v, want %v", got, tt.wantSkip)
			}
		})
	}
}

// A day of idling at the idle rate stays far below 15 fps: count the frames
// drawn in a minute of 66 ms ticks.
func TestIdleDrawsFewFramesPerSecond(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	old := now.Add(-time.Hour)
	count := func(p Presenter, eco bool) int {
		var last time.Time
		n := 0
		for tick := now; tick.Before(now.Add(time.Minute)); tick = tick.Add(visibleTick * time.Millisecond) {
			if !p.IdleFrameSkipped(tick, old, old, last, false, eco) {
				n++
				last = tick
			}
		}
		return n
	}
	if n := count(Presenter{Form: forms.Biasa}, false); n > 60*7 {
		t.Errorf("%d frames in a minute of idling (more than 7 per second)", n)
	}
	if n := count(Presenter{Form: forms.Ngantuk}, false); n > 60*7 {
		t.Errorf("%d frames in a minute of ngantuk", n)
	}
	if n := count(Presenter{Form: forms.Biasa}, true); n > 31 {
		t.Errorf("%d frames in a minute in eco mode", n)
	}
	if n := count(Presenter{NoAnimations: true}, false); n > 31 {
		t.Errorf("%d frames in a minute with animations off", n)
	}
}

func TestNewFormsShowNoBubbleOfTheirOwn(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	for _, f := range newForms {
		p := &Presenter{}
		p.OnForm(forms.Output{Form: f}, now)
		if p.Form != f || p.Visible() {
			t.Errorf("%s: form %s visible %v", f, p.Form, p.Visible())
		}
		if l := p.Look(now); l.Form != f {
			t.Errorf("%s: look shows %s", f, l.Form)
		}
	}
}

// ---- the form menari (Fase 22): the character sways while music plays ----

func TestMenariIsNotASettableForm(t *testing.T) {
	if forms.Valid(forms.Menari) {
		t.Fatal("menari can be set with /form")
	}
	for _, f := range forms.All {
		if f == forms.Menari {
			t.Fatal("menari is in All")
		}
	}
}

func TestMenariMovesAndLooksDifferent(t *testing.T) {
	c := NewCanvas(WindowW, WindowH)
	_, still := drawChar(forms.Biasa, Anim{T: 10, Still: true})
	a := drawInto(c, forms.Menari, Anim{T: 0.3})
	b := drawInto(c, forms.Menari, Anim{T: 1.4})
	if a == b {
		t.Fatal("the sway does not move")
	}
	if a == still || b == still {
		t.Fatal("menari looks like biasa")
	}
	for _, tt := range []float64{0, 0.5, 1.1, 2.2, 4.4} { // inside the window at every moment
		drawInto(c, forms.Menari, Anim{T: tt, Stage: StageFlowering})
		last := (c.Img.Bounds().Dy() - 1) * c.Img.Stride
		for x := 0; x < c.Img.Bounds().Dx(); x++ {
			if c.Img.Pix[last+x*4+3] != 0 || c.Img.Pix[x*4+3] != 0 {
				t.Fatalf("t=%v: drawn on the edge row", tt)
			}
		}
	}
}

func TestPresenterDancesOnlyAtRestWithAnimations(t *testing.T) {
	var p Presenter
	p.Form = forms.Biasa
	now := time.Now()
	if p.Dancing() || p.Look(now).Form == forms.Menari {
		t.Fatal("dancing without music")
	}
	p.SetMusic(true, now)
	if !p.Dancing() || p.Look(now.Add(time.Second)).Form != forms.Menari || p.Look(now.Add(time.Second)).T < 0.99 {
		t.Fatalf("not dancing: %+v", p.Look(now.Add(time.Second)))
	}
	p.NoAnimations = true
	if p.Dancing() || p.Look(now).Form == forms.Menari {
		t.Fatal("dancing with animations off")
	}
	p.NoAnimations = false
	p.Form = forms.Tidur
	if p.Dancing() {
		t.Fatal("dancing over another form")
	}
	p.Form = forms.Biasa
	p.SetMusic(false, now)
	if p.Dancing() {
		t.Fatal("still dancing after the music")
	}
}

func TestDancingDrawsEveryTickAndRestsNeverWithoutMusic(t *testing.T) {
	var p Presenter
	p.Form = forms.Biasa
	now := time.Now()
	p.SetMusic(true, now)
	if p.IdleFrameSkipped(now.Add(time.Hour), now.Add(-time.Hour), now.Add(-time.Hour), now.Add(time.Hour-time.Millisecond), false, false) {
		t.Fatal("a dancing frame was skipped")
	}
	p.SetMusic(false, now)
	if !p.IdleFrameSkipped(now.Add(time.Hour), now.Add(-time.Hour), now.Add(-time.Hour), now.Add(time.Hour-time.Millisecond), false, false) {
		t.Fatal("a resting character is drawn at the tick rate")
	}
}
