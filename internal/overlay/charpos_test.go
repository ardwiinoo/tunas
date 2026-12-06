package overlay

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
)

var cp0 = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

// ---- the saved position ----

func TestParseCharPos(t *testing.T) {
	good := map[string]CharPos{
		`{"m":"\\\\.\\DISPLAY1","x":0.5,"y":0.25}`: {`\\.\DISPLAY1`, 0.5, 0.25},
		`{"m":"","x":0,"y":1}`:                     {"", 0, 1},
		`{"m":"a","x":1.5,"y":-0.5}`:               {"a", 1.5, -0.5}, // outside a little: Box clamps it
		`{"m":"a","x":0.1,"y":0.2,"z":9}`:          {"a", 0.1, 0.2},  // an unknown field is ignored
		` {"y":0.2,"x":0.1,"m":"b"} `:              {"b", 0.1, 0.2},
	}
	for in, want := range good {
		got, ok := ParseCharPos(in)
		if !ok || got != want {
			t.Errorf("Parse(%q) = %+v %v, want %+v", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", " ", "x", "null", "[]", "{}", `{"m":"a"}`, `{"x":0.5,"y":0.5}`, `{"m":"a","x":0.5}`, `{"m":"a","y":0.5}`, `{"m":1,"x":0.5,"y":0.5}`,
		`{"m":"a","x":"0.5","y":0.5}`, `{"m":"a","x":null,"y":0.5}`, `{"m":"a","x":3,"y":0.5}`, `{"m":"a","x":0.5,"y":-1.5}`, `{"m":"a","x":1e300,"y":0.5}`,
		`{"m":"a","x":-1e300,"y":0.5}`, `{"m":"a","x":0.5,"y":0.5`, `{"m":"a","x":0.5,"y":0.5}}`, strings.Repeat("a", 500), `{"m":"` + strings.Repeat("a", 200) + `","x":0.5,"y":0.5}`,
		"\x00\x01", `{"m":"a\u0000b","x":0.5,"y":0.5}`, `{"m":"a","x":true,"y":0.5}`,
	} {
		if got, ok := ParseCharPos(in); ok && !strings.HasSuffix(in, "}}") {
			t.Errorf("Parse(%q) = %+v, accepted", in, got)
		}
	}
	// the round trip
	for _, p := range []CharPos{{`\\.\DISPLAY2`, 0.123456789, 0.987654321}, {"", 0, 0}, {"x", 1, 1}} {
		back, ok := ParseCharPos(FormatCharPos(p))
		if !ok || back != p {
			t.Errorf("round trip %+v -> %+v %v", p, back, ok)
		}
	}
	if got, ok := ParseCharPos(`{"m":"a","x":0.5,"y":0.5}}`); ok {
		t.Errorf("trailing text accepted: %+v", got)
	}
}

func TestFindMonitor(t *testing.T) {
	names := []string{`\\.\DISPLAY1`, `\\.\DISPLAY2`}
	if FindMonitor(names, `\\.\DISPLAY2`) != 1 || FindMonitor(names, `\\.\DISPLAY1`) != 0 {
		t.Fatal("found")
	}
	for _, gone := range []string{`\\.\DISPLAY3`, "", `\\.\display2`} {
		if FindMonitor(names, gone) != -1 {
			t.Errorf("%q was found", gone)
		}
	}
	if FindMonitor(nil, "x") != -1 {
		t.Fatal("no monitors")
	}
}

// ---- fractions and pixels ----

// work areas: the taskbar on each of the four sides of a 1920 x 1080 screen, and a few others
var workAreas = []struct {
	name        string
	devW, devH  int
	originX, oY int
}{
	{"taskbar below", 1920, 1040, 0, 0},
	{"taskbar above", 1920, 1040, 0, 40},
	{"taskbar left", 1872, 1080, 48, 0},
	{"taskbar right", 1872, 1080, 0, 0},
	{"laptop", 1366, 728, 0, 0},
	{"4k", 3840, 2120, 0, 0},
}

func TestFractionsToPixelsAtEveryScaleAndTaskbar(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		for _, wa := range workAreas {
			workW, workH := int(float64(wa.devW)/scale), int(float64(wa.devH)/scale)
			for _, p := range []CharPos{{"m", 0.5, 0.5}, {"m", 0, 0}, {"m", 1, 1}, {"m", 0.9, 0.9}, {"m", 0.05, 0.95}, {"m", 0.3, 0.7}} {
				b := p.Box(workW, workH)
				if b.X < 0 || b.Y < 0 || b.X+b.W > float64(workW) || b.Y+b.H > float64(workH) || b.W != CharW || b.H != CharH {
					t.Fatalf("%s %v %+v: box %+v outside %dx%d", wa.name, scale, p, b, workW, workH)
				}
				// the same fractions on another resolution give the same RELATIVE place
				back := PosOf(b, workW, workH, "m")
				again := back.Box(workW, workH)
				if math.Abs(again.X-b.X) > 0.001 || math.Abs(again.Y-b.Y) > 0.001 {
					t.Fatalf("%s %v: %+v -> %+v -> %+v", wa.name, scale, b, back, again)
				}
			}
			// the middle stays the middle at every scale
			mid := CharPos{"m", 0.5, 0.5}.Box(workW, workH)
			if math.Abs(mid.X+mid.W/2-float64(workW)/2) > 0.5 || math.Abs(mid.Y+mid.H/2-float64(workH)/2) > 0.5 {
				t.Fatalf("%s %v: the middle is at %+v", wa.name, scale, mid)
			}
		}
	}
	// the same fractions at two resolutions are at the same relative place
	a := CharPos{"m", 0.3, 0.7}.Box(1920, 1040)
	b := CharPos{"m", 0.3, 0.7}.Box(1536, 832) // the same screen at 125%
	if math.Abs((a.X+a.W/2)/1920-(b.X+b.W/2)/1536) > 0.001 {
		t.Fatalf("not the same relative place: %+v %+v", a, b)
	}
	// a work area smaller than the character
	if got := (CharPos{"m", 0.5, 0.5}).Box(50, 50); got.X != 0 || got.Y != 0 {
		t.Fatalf("tiny work area: %+v", got)
	}
	if got := PosOf(Rect{}, 0, 0, "m"); got.X != 0.5 || got.Y != 0.5 {
		t.Fatalf("no work area: %+v", got)
	}
}

func TestCornerPresetsAreTheDefaultPlaces(t *testing.T) {
	for _, corner := range []string{PosBottomRight, PosBottomLeft, PosTopRight, PosTopLeft} {
		for _, m := range [][2]int{{24, 24}, {0, 0}, {50, 10}, {12, 80}} {
			for _, wa := range workAreas {
				box := CornerBox(corner, wa.devW, wa.devH, m[0], m[1])
				want := Anchor{Corner: corner, MarginX: m[0], MarginY: m[1]}.CharRect(wa.devW, wa.devH)
				if box != want {
					t.Fatalf("%s %v %s: %+v != the default %+v", corner, m, wa.name, box, want)
				}
				// saved as a position and read back: the same place (within a pixel)
				back := PosOf(box, wa.devW, wa.devH, "m").Box(wa.devW, wa.devH)
				if math.Abs(back.X-box.X) > 1 || math.Abs(back.Y-box.Y) > 1 {
					t.Fatalf("%s %v %s: %+v saved as %+v", corner, m, wa.name, box, back)
				}
			}
		}
	}
	bc := CornerBox(PosBottomCenter, 1920, 1040, 24, 24)
	br := CornerBox(PosBottomRight, 1920, 1040, 24, 24)
	if bc.Y != br.Y || math.Abs(bc.X+bc.W/2-960) > 0.5 {
		t.Fatalf("bottom center = %+v", bc)
	}
}

func TestMagnetSticksWithinTheDistanceAndNotBeyond(t *testing.T) {
	const w, h = 1920, 1040
	ix, iy := 32.0, 24.0 // margin 24 + 8, margin 24
	box := func(x, y float64) Rect { return Rect{X: x, Y: y, W: CharW, H: CharH} }
	right := float64(w) - CharW - ix
	bottom := float64(h) - CharH - iy
	tests := []struct {
		name         string
		in           Rect
		wantX, wantY float64
	}{
		{"left edge exactly", box(ix, 500), ix, 500},
		{"left edge 24 away", box(ix+24, 500), ix, 500},
		{"left edge 25 away", box(ix+25, 500), ix + 25, 500},
		{"left edge past the default place", box(0, 500), 0, 500}, // the border itself is a line too
		{"nearer the border than the default place", box(10, 500), 0, 500},
		{"nearer the default place", box(22, 500), ix, 500},
		{"right edge 24 away", box(right-24, 500), right, 500},
		{"right edge 25 away", box(right-25, 500), right - 25, 500},
		{"right beyond", box(float64(w)-CharW, 500), float64(w) - CharW, 500},
		{"top 24 away", box(500, iy+24), 500, iy},
		{"top 25 away", box(500, iy+25), 500, iy + 25},
		{"bottom 24 away", box(500, bottom-24), 500, bottom},
		{"bottom 25 away", box(500, bottom-25), 500, bottom - 25},
		{"the bottom right corner", box(right-10, bottom-10), right, bottom},
		{"the top left corner", box(ix+5, iy+5), ix, iy},
		{"the top right corner", box(right-3, iy+20), right, iy},
		{"the bottom left corner", box(ix+24, bottom-24), ix, bottom},
		{"in the middle: nothing", box(900, 500), 900, 500},
	}
	for _, tt := range tests {
		got := Magnet(tt.in, w, h, ix, iy)
		if got.X != tt.wantX || got.Y != tt.wantY || got.W != CharW {
			t.Errorf("%s: %+v, want x %v y %v", tt.name, got, tt.wantX, tt.wantY)
		}
	}
	// the magnet never takes the box out of the work area
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 5000; i++ {
		in := box(r.Float64()*float64(w+400)-200, r.Float64()*float64(h+400)-200)
		got := Magnet(in, w, h, ix, iy)
		if got.X < 0 || got.Y < 0 || got.X+got.W > w || got.Y+got.H > h {
			t.Fatalf("%+v -> %+v leaves the work area", in, got)
		}
	}
	if MagnetDist != 24 {
		t.Fatal("the distance is 24 px")
	}
}

// ---- the drag ----

func TestCharDragIsAClickUntilItGoesMoreThan5Pixels(t *testing.T) {
	const w, h = 1920, 1040
	start := Rect{X: 800, Y: 500, W: CharW, H: CharH}
	for _, tt := range []struct {
		dx, dy float64
		moved  bool
	}{{0, 0, false}, {1, 1, false}, {3, 4, false}, {4, 0, false}, {5, 0, false}, {0, -5, false}, {3, 4.1, true}, {6, 0, true}, {-6, 0, true}, {0, 6, true}, {30, 30, true}} {
		d := NewCharDrag(start, 850, 550)
		d.Move(850+tt.dx, 550+tt.dy, w, h, 0, 0, 32, 24, cp0)
		if d.Moved != tt.moved {
			t.Errorf("dx %v dy %v: moved = %v", tt.dx, tt.dy, d.Moved)
		}
		if !tt.moved && d.Cur != start {
			t.Errorf("a click moved the box: %+v", d.Cur)
		}
	}
}

func TestCharDragFollowsTheCursorWithTheGrabOffset(t *testing.T) {
	const w, h = 1920, 1040
	start := Rect{X: 800, Y: 500, W: CharW, H: CharH}
	d := NewCharDrag(start, 820, 530) // grabbed 20 px right and 30 px below the top left
	got, changed := d.Move(1120, 730, w, h, 0, 0, 32, 24, cp0)
	if !changed || got.X != 1100 || got.Y != 700 || got.W != CharW || got.H != CharH {
		t.Fatalf("box = %+v", got)
	}
	// the work area starts at (48, 0) on the screen: the box is relative to it
	d = NewCharDrag(Rect{X: 848, Y: 500, W: CharW, H: CharH}, 868, 530)
	got, _ = d.Move(1168, 730, w, h, 48, 0, 32, 24, cp0)
	if got.X != 1100 || got.Y != 700 {
		t.Fatalf("with an origin: %+v", got)
	}
	// it stays inside the work area and the magnet pulls to the corner
	d = NewCharDrag(start, 820, 530)
	got, _ = d.Move(-5000, -5000, w, h, 0, 0, 32, 24, cp0)
	if got.X != 0 || got.Y != 0 {
		t.Fatalf("top left corner = %+v", got)
	}
	d = NewCharDrag(start, 820, 530)
	got, _ = d.Move(99999, 99999, w, h, 0, 0, 32, 24, cp0.Add(time.Second))
	if got.X != float64(w)-CharW || got.Y != float64(h)-CharH {
		t.Fatalf("bottom right corner = %+v", got)
	}
}

func TestCharDragUpdatesAtMost60TimesASecond(t *testing.T) {
	d := NewCharDrag(Rect{X: 100, Y: 100, W: CharW, H: CharH}, 150, 150)
	n := 0
	for i := 0; i < 1000; i++ { // a mouse that reports every millisecond
		if _, changed := d.Move(150+float64(i)/2, 150+float64(i)/3, 1920, 1040, 0, 0, 32, 24, cp0.Add(time.Duration(i)*time.Millisecond)); changed {
			n++
		}
	}
	if n < 40 || n > 60 {
		t.Fatalf("%d updates in a second", n)
	}
	// the last position is never lost
	last := d.Flush(900, 700, 1920, 1040, 0, 0, 32, 24, cp0.Add(1001*time.Millisecond))
	if last.X != 900-50 || last.Y != 700-50 {
		t.Fatalf("flush = %+v", last)
	}
}

func TestCharDragCancelPutsTheBoxBack(t *testing.T) {
	start := Rect{X: 300, Y: 300, W: CharW, H: CharH}
	d := NewCharDrag(start, 350, 350)
	d.Move(700, 700, 1920, 1040, 0, 0, 32, 24, cp0)
	if d.Cur == start {
		t.Fatal("did not move")
	}
	if got := d.Cancel(); got != start || d.Cur != start {
		t.Fatalf("cancel = %+v", got)
	}
}

func TestOnlyOneDragAtATime(t *testing.T) {
	var g Gate
	if g.Mode() != DragNone {
		t.Fatal("not none at the start")
	}
	if g.Begin(DragNone) {
		t.Fatal("a drag of no kind")
	}
	if !g.Begin(DragResize) || g.Mode() != DragResize {
		t.Fatal("the grip drag")
	}
	if g.Begin(DragMove) || g.Begin(DragResize) {
		t.Fatal("a second drag began")
	}
	g.End(DragMove) // ending the other kind leaves it alone
	if g.Mode() != DragResize {
		t.Fatal("the drag of the grip was ended by the other kind")
	}
	g.End(DragResize)
	if !g.Begin(DragMove) || g.Begin(DragResize) {
		t.Fatal("after the grip: the character, and not the grip")
	}
	g.End(DragMove)
	if g.Mode() != DragNone {
		t.Fatal("ended")
	}
}

// the grip is tested first: a press on the grip is never a press on the character
func TestTheGripHasPriorityOverTheCharacter(t *testing.T) {
	// a bubble that reaches over the character's box (below the character, close to it)
	s := ComputeSceneLaid(Layout{WinW: 400, WinH: 400, Char: Rect{X: 20, Y: 20, W: CharW, H: CharH}, Right: false, Below: true}, DefaultBubble, false, "Halo, ini teks yang cukup panjang untuk beberapa baris.", mono)
	g := s.Grip
	if got := s.HitTest(g.X+g.W/2, g.Y+g.H/2); got != HitGrip {
		t.Fatalf("grip = %v", got)
	}
	// and a press on the character is not on the bubble
	if got := s.HitTest(s.Char.X+s.Char.W/2, s.Char.Y+s.Char.H/2); got != HitChar {
		t.Fatalf("char = %v", got)
	}
}

// ---- the keyboard ----

func TestKeyboardMode(t *testing.T) {
	const w, h = 1920, 1040
	start := Rect{X: 500, Y: 500, W: CharW, H: CharH}
	k := NewKeyMove(start, cp0)
	step := func(key MoveKey, shift, ctrl bool) KeyAction { return k.Key(key, shift, ctrl, w, h, cp0) }
	if step(MvRight, false, false) != KaMoved || k.Cur.X != 520 {
		t.Fatalf("right = %+v", k.Cur)
	}
	if step(MvDown, true, false) != KaMoved || k.Cur.Y != 600 {
		t.Fatalf("shift down = %+v", k.Cur)
	}
	if step(MvLeft, false, true) != KaMoved || k.Cur.X != 516 {
		t.Fatalf("ctrl left = %+v", k.Cur)
	}
	if step(MvUp, true, true) != KaMoved || k.Cur.Y != 500 { // both: the bigger step
		t.Fatalf("shift+ctrl up = %+v", k.Cur)
	}
	if Step(false, false) != 20 || Step(true, false) != 100 || Step(false, true) != 4 || Step(true, true) != 100 {
		t.Fatal("the steps are 20, 100 and 4")
	}
	// the work area: no step goes out of it, and a step that does nothing says so
	k = NewKeyMove(Rect{X: 5, Y: 5, W: CharW, H: CharH}, cp0)
	if k.Key(MvLeft, true, false, w, h, cp0) != KaMoved || k.Cur.X != 0 {
		t.Fatalf("clamped left = %+v", k.Cur)
	}
	if k.Key(MvLeft, false, false, w, h, cp0) != KaNothing || k.Key(MvUp, true, false, w, h, cp0) != KaMoved || k.Cur.Y != 0 {
		t.Fatalf("at the edge = %+v", k.Cur)
	}
	k = NewKeyMove(Rect{X: float64(w) - CharW - 2, Y: float64(h) - CharH - 2, W: CharW, H: CharH}, cp0)
	k.Key(MvRight, true, false, w, h, cp0)
	k.Key(MvDown, true, false, w, h, cp0)
	if k.Cur.X+k.Cur.W != w || k.Cur.Y+k.Cur.H != h {
		t.Fatalf("clamped right and down = %+v", k.Cur)
	}
	// Enter, Esc, Home and other keys
	if k.Key(MvEnter, false, false, w, h, cp0) != KaSave || k.Key(MvEsc, false, false, w, h, cp0) != KaCancel ||
		k.Key(MvHome, false, false, w, h, cp0) != KaReset || k.Key(MvNone, false, false, w, h, cp0) != KaNothing {
		t.Fatal("the keys")
	}
}

func TestKeyboardModeEndsAfter30SecondsWithoutAKey(t *testing.T) {
	k := NewKeyMove(Rect{X: 100, Y: 100, W: CharW, H: CharH}, cp0)
	if k.Expired(cp0.Add(29*time.Second + 900*time.Millisecond)) {
		t.Fatal("ended before 30 s")
	}
	if !k.Expired(cp0.Add(30 * time.Second)) {
		t.Fatal("not ended at 30 s")
	}
	// a key restarts the 30 seconds
	k.Key(MvRight, false, false, 1920, 1040, cp0.Add(20*time.Second))
	if k.Expired(cp0.Add(49 * time.Second)) {
		t.Fatal("a key did not restart the time")
	}
	if !k.Expired(cp0.Add(50 * time.Second)) {
		t.Fatal("not ended 30 s after the last key")
	}
	if KeyHint != "Panah geser · Enter simpan · Esc batal · Home bawaan" {
		t.Fatalf("hint = %q", KeyHint)
	}
}

// ---- where the bubble goes ----

type region struct {
	name   string
	fx, fy float64
}

var nineRegions = []region{
	{"top left", 0.02, 0.05}, {"top", 0.5, 0.05}, {"top right", 0.98, 0.05},
	{"left", 0.02, 0.5}, {"middle", 0.5, 0.5}, {"right", 0.98, 0.5},
	{"bottom left", 0.02, 0.95}, {"bottom", 0.5, 0.95}, {"bottom right", 0.98, 0.95},
}

func TestBubblePlacementNeverLeavesTheWorkArea(t *testing.T) {
	texts := map[string]string{
		"short":  "Halo!",
		"medium": "Halo, aku Tunas! Jangan lupa minum air putih ya, dan istirahat sebentar.",
		"long":   strings.Repeat("kalimat yang agak panjang sekali dan terus berlanjut ", 30),
	}
	for _, wa := range []struct{ w, h int }{{1920, 1040}, {1366, 728}, {1280, 680}} {
		for _, rg := range nineRegions {
			for name, text := range texts {
				for _, sz := range []BubbleSize{DefaultBubble, {W: MinBubbleW, H: LinesToH(MinLines)}, {W: 560, H: LinesToH(20)}, {W: 420, H: LinesToH(12)}} {
					box := CharPos{"m", rg.fx, rg.fy}.Box(wa.w, wa.h)
					a := FreeAnchor(box, wa.w, wa.h, 24, 24)
					// the limits of this place, then the size clamped to them (as the overlay does)
					var below bool
					for pass := 0; pass < 2; pass++ { // the choice of the side depends on the size, the size on the side
						rw, rv := a.RoomFor(wa.w, wa.h, below)
						sz2 := LimitsFor(wa.w, wa.h, rw, rv).Clamp(sz)
						nw, nh := BubbleNeed(text, sz2, true, mono)
						below = a.Below(wa.w, wa.h, nh-CharH)
						var plan WinPlan
						maxW, maxH := a.MaxWindow(wa.w, wa.h)
						winW, winH := plan.Plan(cp0, nw, nh, true, maxW, maxH)
						x, y, charIn := a.Place(wa.w, wa.h, winW, winH, below)
						s := ComputeSceneLaid(Layout{WinW: winW, WinH: winH, Char: charIn, Right: a.Right(), Below: below}, sz2, true, text, mono)
						tag := wa.w
						// the window lies inside the work area
						if x < 0 || y < 0 || x+winW > wa.w || y+winH > wa.h {
							t.Fatalf("%dx%d %s %s %+v: window %d,%d %dx%d leaves the work area", tag, wa.h, rg.name, name, sz2, x, y, winW, winH)
						}
						// the character is inside the window, and on screen where the owner put it (if the window did not have to move)
						if charIn.X < 0 || charIn.Y < 0 || charIn.X+charIn.W > float64(winW) || charIn.Y+charIn.H > float64(winH) {
							t.Fatalf("%s %s: the character leaves the window: %+v in %dx%d", rg.name, name, charIn, winW, winH)
						}
						if got := (Rect{X: float64(x) + charIn.X, Y: float64(y) + charIn.Y, W: CharW, H: CharH}); got != a.CharRect(wa.w, wa.h) {
							t.Fatalf("%s %s: the character is at %+v on the screen, put at %+v", rg.name, name, got, a.CharRect(wa.w, wa.h))
						}
						if s.Bubble.W == 0 {
							t.Fatal("no bubble")
						}
						b := s.Bubble
						// the bubble is inside the window ...
						if b.X < 0 || b.Y < 0 || b.X+b.W > float64(winW)+0.001 || b.Y+b.H > float64(winH)+0.001 {
							t.Fatalf("%dx%d %s %s %+v below=%v: the bubble %+v leaves the window %dx%d (char %+v)", tag, wa.h, rg.name, name, sz2, below, b, winW, winH, charIn)
						}
						// ... and so is its tail, and it does not cover the character
						if below && b.Y < charIn.Y+charIn.H || !below && b.Y+b.H > charIn.Y {
							t.Fatalf("%s %s: the bubble %+v covers the character %+v (below=%v)", rg.name, name, b, charIn, below)
						}
						if s.Below != below || s.Right != a.Right() {
							t.Fatalf("scene flags %v %v", s.Below, s.Right)
						}
						// the grip is inside the bubble
						g := s.Grip
						if g.X < b.X || g.Y < b.Y || g.X+g.W > b.X+b.W || g.Y+g.H > b.Y+b.H {
							t.Fatalf("grip %+v outside the bubble %+v", g, b)
						}
					}
				}
			}
		}
	}
}

func TestTheSideAndTheBubbleFollowTheScreen(t *testing.T) {
	const w, h = 1920, 1040
	for _, rg := range nineRegions {
		box := CharPos{"m", rg.fx, rg.fy}.Box(w, h)
		a := FreeAnchor(box, w, h, 24, 24)
		if a.Right() != (rg.fx > 0.5) && rg.fx != 0.5 {
			t.Errorf("%s: right = %v", rg.name, a.Right())
		}
		need := LinesToH(DefaultLines) // a default bubble
		if below := a.Below(w, h, need); below != (rg.fy < 0.2) {
			t.Errorf("%s: below = %v", rg.name, below)
		}
	}
	// a corner keeps the bubble above, always (as it always was)
	for _, corner := range []string{"bottom-right", "bottom-left", "top-right", "top-left"} {
		a := Anchor{Corner: corner, MarginX: 24, MarginY: 24}
		if a.Below(w, h, 500) {
			t.Errorf("%s puts the bubble below", corner)
		}
		rw, ru := a.Room(w, h)
		rw2, ru2 := a.RoomFor(w, h, false)
		if rw != rw2 || ru != ru2 {
			t.Errorf("%s: RoomFor(above) differs from Room", corner)
		}
	}
	// the choice: below only when there is no room above and more below
	a := FreeAnchor(Rect{X: 900, Y: 100, W: CharW, H: CharH}, w, h, 24, 24) // 84 px of room above, a lot below
	if !a.Below(w, h, 200) || a.Below(w, h, 20) {
		t.Fatalf("top of the screen: below(200)=%v below(20)=%v", a.Below(w, h, 200), a.Below(w, h, 20))
	}
	rwB, rvB := a.RoomFor(w, h, true)
	rwA, rvA := a.RoomFor(w, h, false)
	if rvB <= rvA || rwA != rwB {
		t.Fatalf("room above %d below %d", rvA, rvB)
	}
}

// ---- without a saved position everything is as before (golden) ----

func TestWithoutAPositionThePlacementIsTheOldOne(t *testing.T) {
	for _, corner := range []string{"bottom-right", "bottom-left", "top-right", "top-left"} {
		for _, m := range [][2]int{{24, 24}, {0, 0}, {50, 10}, {12, 80}} {
			for _, wa := range workAreas {
				a := Anchor{Corner: corner, MarginX: m[0], MarginY: m[1]}
				wantX, wantY := WindowPosition(corner, wa.devW, wa.devH, m[0], m[1])
				x, y, char := a.Place(wa.devW, wa.devH, WindowW, WindowH, false)
				if x != wantX || y != wantY || char != charInWindow(strings.HasSuffix(corner, "right"), WindowW, WindowH) {
					t.Fatalf("%s %v %s: %d,%d %+v want %d,%d", corner, m, wa.name, x, y, char, wantX, wantY)
				}
				// the scene of the corner layout is the old scene, for text and without
				for _, text := range sampleTexts {
					got := ComputeSceneLaid(CornerLayout(a.Right(), WindowW, WindowH), BubbleSize{W: 240, H: LinesToH(MaxLines)}, false, text, mono)
					c, b, _, all, tail := oldScene(corner, text, mono)
					if got.Char != c || got.Bubble != b || got.TailX != tail || len(got.All) != len(all) || got.Below {
						t.Fatalf("%s %q: %+v != the old scene", corner, text, got)
					}
				}
			}
		}
	}
	// and a bigger window grows to the outer side with the character fixed (Fase 15)
	a := Anchor{Corner: "bottom-right", MarginX: 24, MarginY: 24}
	x, y, ch := a.Place(1920, 1040, 480, 420, false)
	bx, by := WindowPosition("bottom-right", 1920, 1040, 24, 24)
	if x != bx+WindowW-480 || y != by+WindowH-420 || ch != charInWindow(true, 480, 420) {
		t.Fatalf("grown corner window: %d,%d %+v", x, y, ch)
	}
}

// ---- the form diangkat ----

func TestDiangkatIsADisplayFormLikeMikir(t *testing.T) {
	if forms.Valid(forms.Diangkat) {
		t.Fatal("diangkat can be set with /form")
	}
	for _, f := range forms.All {
		if f == forms.Diangkat {
			t.Fatal("diangkat is in the list of forms")
		}
	}
	if !expressive(forms.Diangkat) {
		t.Fatal("not drawn as an expression")
	}
}

func TestLiftDropAndTheBounce(t *testing.T) {
	p := &Presenter{Form: forms.Fokus}
	if l := p.Look(cp0); l.Form != forms.Fokus || l.Bounce != 0 {
		t.Fatalf("before: %+v", l)
	}
	p.Lift(cp0)
	if !p.Lifted() {
		t.Fatal("not lifted")
	}
	if l := p.Look(cp0.Add(2 * time.Second)); l.Form != forms.Diangkat || l.T != 2 || l.Bounce != 0 {
		t.Fatalf("lifted: %+v", l)
	}
	// the form that goes on under it is kept, and comes back
	p.OnForm(forms.Output{Form: forms.Senang}, cp0)
	drop := cp0.Add(3 * time.Second)
	p.Drop(drop)
	if p.Lifted() {
		t.Fatal("still lifted")
	}
	for _, tt := range []struct {
		after  time.Duration
		bounce bool
	}{{0, false}, {100 * time.Millisecond, true}, {399 * time.Millisecond, true}, {400 * time.Millisecond, false}, {time.Second, false}} {
		l := p.Look(drop.Add(tt.after))
		if l.Form != forms.Senang {
			t.Fatalf("after %v: form %s", tt.after, l.Form)
		}
		if (l.Bounce > 0) != tt.bounce {
			t.Errorf("after %v: bounce %v", tt.after, l.Bounce)
		}
	}
	// animations off or eco mode: the bounce is dropped
	q := &Presenter{Form: forms.Biasa, NoAnimations: true}
	q.Lift(cp0)
	q.Drop(cp0)
	if l := q.Look(cp0.Add(100 * time.Millisecond)); l.Bounce != 0 {
		t.Fatalf("a bounce without animations: %+v", l)
	}
	// Drop without Lift does nothing (a click)
	r := &Presenter{}
	r.Drop(cp0)
	if l := r.Look(cp0); l.Bounce != 0 || r.Lifted() {
		t.Fatal("a drop without a lift")
	}
}

func TestDiangkatLooksDifferentAndStaysInTheBox(t *testing.T) {
	c := NewCanvas(WindowW, WindowH)
	ref := drawInto(c, forms.Biasa, Anim{T: 10, Still: true})
	got := drawInto(c, forms.Diangkat, Anim{T: 10, Still: true})
	if got == ref {
		t.Fatal("diangkat looks like biasa")
	}
	for _, other := range newForms {
		if drawInto(c, forms.Diangkat, Anim{T: 10, Still: true}) == drawInto(c, other, Anim{T: 10, Still: true}) {
			t.Errorf("diangkat looks like %s", other)
		}
	}
	// still: the same at every moment (the feet do not swing)
	for _, tt := range []float64{0, 0.3, 1.7, 9} {
		if drawInto(c, forms.Diangkat, Anim{T: tt, Still: true}) != got {
			t.Errorf("a still diangkat moves at t=%v", tt)
		}
	}
	// moving: the feet swing
	frames := map[[32]byte]bool{}
	for tt := 0.0; tt < 1; tt += 0.1 {
		frames[drawInto(c, forms.Diangkat, Anim{T: tt})] = true
	}
	if len(frames) < 3 {
		t.Errorf("%d frames: the feet do not swing", len(frames))
	}
	// nothing touches the edge of the window, also with the bounce
	for _, a := range []Anim{{T: 0}, {T: 0.4}, {T: 2}, {T: 10, Bounce: 0.1}, {T: 10, Bounce: 0.25}, {T: 10, Bounce: 0.6}} {
		drawInto(c, forms.Diangkat, a)
		for x := 0; x < WindowW; x++ {
			if c.Img.Pix[x*4+3] > 0 || c.Img.Pix[(WindowH-1)*c.Img.Stride+x*4+3] > 0 {
				t.Fatalf("%+v touches the edge of the window", a)
			}
		}
	}
	// a bounce raises the character and dies out; without animation it does nothing
	base := drawInto(c, forms.Biasa, Anim{T: 10})
	if drawInto(c, forms.Biasa, Anim{T: 10, Bounce: 0.2}) == base {
		t.Error("the bounce changed nothing")
	}
	if drawInto(c, forms.Biasa, Anim{T: 10, Bounce: 0.2, Still: true}) != drawInto(c, forms.Biasa, Anim{T: 10, Still: true}) {
		t.Error("a bounce in a still pose")
	}
}

func TestMenuHasThePositionSubmenu(t *testing.T) {
	info := MenuInfo{Status: "Tunas", CharacterShown: true}
	var sub []MenuItem
	for _, it := range TrayMenu(info) {
		if len(it.Sub) > 0 && it.Text == "Posisi" {
			sub = it.Sub
		}
	}
	got := strings.Join(texts(sub), "|")
	want := "Kanan bawah|Kiri bawah|Kanan atas|Kiri atas|Tengah bawah||Monitor berikutnya|Pindahkan dengan keyboard…|Kembalikan ke bawaan"
	if got != want {
		t.Fatalf("submenu = %q", got)
	}
	ids := map[int]bool{}
	for _, it := range sub {
		if !it.Sep {
			if it.ID == CmdNone || ids[it.ID] {
				t.Errorf("bad or duplicate id for %q", it.Text)
			}
			ids[it.ID] = true
		}
	}
	// the quick menu (right click) has the keyboard mode but not the whole submenu
	quick := strings.Join(texts(QuickMenu(info)), "|")
	if !strings.Contains(quick, "Pindahkan dengan keyboard…") || strings.Contains(quick, "Kanan bawah") {
		t.Fatalf("quick = %q", quick)
	}
}
