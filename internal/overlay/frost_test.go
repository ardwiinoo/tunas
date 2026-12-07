package overlay

import (
	"fmt"
	"testing"
	"time"
)

var looks = []string{LookAurora, LookMono, LookNoir}

func stampAt(t *testing.T, scale float64) *Stamp {
	t.Helper()
	face, err := NewFace(14 * scale)
	if err != nil {
		t.Skip("no font")
	}
	return MakeStamp(face, scale)
}

// The test that keeps a handsome curtain from leaking: read the bitmap back and look at the
// opacity of every pixel. Whatever the look, the scale or the size, nothing in the shape of
// the window is less opaque than strength x 255.
func TestCurtainIsNeverLessOpaqueThanStrength(t *testing.T) {
	for _, strength := range []float64{0.80, 0.94, 0.97, 0.99} {
		min8 := int(strength*255 + 0.999999)
		for _, look := range looks {
			for _, dark := range []bool{true, false} {
				for _, scale := range []float64{1, 1.25, 1.5, 2} {
					st := stampAt(t, scale)
					for _, sz := range [][2]int{{int(380 * scale), int(900 * scale)}, {int(150 * scale), int(120 * scale)}, {int(1200 * scale), int(700 * scale)}} {
						for _, round := range [][4]bool{{}, {false, false, true, true}} {
							w, h := sz[0], sz[1]
							buf := make([]byte, w*h*4)
							RenderCurtain(buf, FrostSpec{W: w, H: h, Scale: scale, Dark: dark, Look: look, Strength: strength, Round: round, Stamp: st})
							r := int(8*scale + 0.5)
							for y := 0; y < h; y++ {
								for x := 0; x < w; x++ {
									i := (y*w + x) * 4
									if inRoundedCorner(x, y, w, h, r, round) {
										continue // outside the shape of the window: it is not there to be read
									}
									if int(buf[i+3]) < min8 {
										t.Fatalf("%s dark=%v scale %v %dx%d strength %v: pixel %d,%d has opacity %d < %d", look, dark, scale, w, h, strength, x, y, buf[i+3], min8)
									}
									if buf[i] > buf[i+3] || buf[i+1] > buf[i+3] || buf[i+2] > buf[i+3] {
										t.Fatalf("%s: not premultiplied at %d,%d", look, x, y)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

// inRoundedCorner says whether the pixel is in the square of a rounded corner (the part
// that is cut away, with its soft edge).
func inRoundedCorner(x, y, w, h, r int, round [4]bool) bool {
	left, right, top, bottom := x < r, x >= w-r, y < r, y >= h-r
	return (round[0] && left && top) || (round[1] && right && top) || (round[2] && left && bottom) || (round[3] && right && bottom)
}

func TestPlainCurtainIsOpaqueToo(t *testing.T) {
	buf := make([]byte, 300*200*4)
	for _, look := range looks {
		RenderCurtain(buf, FrostSpec{W: 300, H: 200, Scale: 1, Dark: true, Look: look, Strength: 0.97, Plain: true})
		for i := 3; i < len(buf); i += 4 {
			if int(buf[i]) < 248 {
				t.Fatalf("%s: plain opacity %d", look, buf[i])
			}
		}
	}
}

// What a reader would still see: a pattern of text (light on dark) under the curtain. The
// difference between a text pixel and its background after the curtain is at most the part
// that is let through: (1 - strength) x the difference before.
func TestWhatShowsThroughIsWithinWhatStrengthAllows(t *testing.T) {
	for _, strength := range []float64{0.94, 0.97} {
		a := float64(CurtainAlpha(strength)) / 255
		left := (1 - a) * 255 // the most a full white-on-black difference can show through
		t.Logf("strength %.2f: a text pixel differs from its background by at most %.1f of 255 levels", strength, left)
		if strength == 0.94 && left < 12 {
			t.Fatalf("the 0.94 of 21a leaves %.1f levels", left)
		}
		if strength == 0.97 && left > 8 {
			t.Fatalf("the default leaves %.1f levels", left)
		}
	}
}

func TestCurtainAlphaIsRoundedUp(t *testing.T) {
	for _, s := range []float64{0.80, 0.8001, 0.9, 0.94, 0.97, 0.99} {
		if float64(CurtainAlpha(s)) < s*255 {
			t.Errorf("strength %v gives %d < %v", s, CurtainAlpha(s), s*255)
		}
		if float64(CurtainAlpha(s)) >= s*255+1 {
			t.Errorf("strength %v gives %d, more than one level too much", s, CurtainAlpha(s))
		}
	}
}

func TestLooksDifferButTheSameSizeGivesTheSamePicture(t *testing.T) {
	sums := map[string]int{}
	for _, look := range looks {
		a, b := make([]byte, 400*300*4), make([]byte, 400*300*4)
		sp := FrostSpec{W: 400, H: 300, Scale: 1, Dark: true, Look: look, Strength: 0.97}
		RenderCurtain(a, sp)
		RenderCurtain(b, sp)
		if string(a) != string(b) {
			t.Fatalf("%s: the same size gave another picture", look)
		}
		s := 0
		for i := 0; i < len(a); i += 4 {
			s += int(a[i]) + int(a[i+1]) + int(a[i+2])
		}
		sums[look] = s
	}
	if sums[LookAurora] == sums[LookMono] || sums[LookMono] == sums[LookNoir] {
		t.Fatalf("the looks are not different: %v", sums)
	}
	if !(sums[LookNoir] < sums[LookMono]) {
		t.Fatalf("noir should be the darkest: %v", sums)
	}
}

func TestRoundedCornersOnlyWhereAsked(t *testing.T) {
	w, h := 200, 160
	r := 8
	flat, round := make([]byte, w*h*4), make([]byte, w*h*4)
	RenderCurtain(flat, FrostSpec{W: w, H: h, Scale: 1, Dark: true, Look: LookAurora, Strength: 0.97})
	RenderCurtain(round, FrostSpec{W: w, H: h, Scale: 1, Dark: true, Look: LookAurora, Strength: 0.97, Round: [4]bool{false, false, true, true}})
	alpha := func(b []byte, x, y int) byte { return b[(y*w+x)*4+3] }
	if alpha(round, 0, h-1) > 40 || alpha(round, w-1, h-1) > 40 {
		t.Fatal("the bottom corners are not cut")
	}
	if alpha(round, 0, 0) != alpha(flat, 0, 0) || alpha(round, w-1, 0) != alpha(flat, w-1, 0) {
		t.Fatal("a top corner was cut that was not asked for")
	}
	if alpha(round, r, h-1) != alpha(flat, r, h-1) || alpha(round, w/2, h-1) != alpha(flat, w/2, h-1) {
		t.Fatal("the bottom edge is cut beyond the corner")
	}
}

func TestStampStaysInsideAndOnlyOnWideZones(t *testing.T) {
	st := stampAt(t, 1)
	if st.W <= 0 || st.H <= 0 {
		t.Fatal("empty stamp")
	}
	var ink int
	for _, m := range st.Mask {
		if m > 0 {
			ink++
		}
	}
	if ink < 40 {
		t.Fatalf("the stamp is nearly empty (%d pixels)", ink)
	}
	narrow, wide := make([]byte, 60*400*4), make([]byte, 380*400*4)
	n2, w2 := make([]byte, len(narrow)), make([]byte, len(wide))
	RenderCurtain(narrow, FrostSpec{W: 60, H: 400, Scale: 1, Dark: true, Look: LookMono, Strength: 0.97})
	RenderCurtain(n2, FrostSpec{W: 60, H: 400, Scale: 1, Dark: true, Look: LookMono, Strength: 0.97, Stamp: st})
	RenderCurtain(wide, FrostSpec{W: 380, H: 400, Scale: 1, Dark: true, Look: LookMono, Strength: 0.97})
	RenderCurtain(w2, FrostSpec{W: 380, H: 400, Scale: 1, Dark: true, Look: LookMono, Strength: 0.97, Stamp: st})
	if string(narrow) != string(n2) {
		t.Fatal("the label is drawn in a zone that is too narrow")
	}
	if string(wide) == string(w2) {
		t.Fatal("no label in a wide zone")
	}
}

func TestCurtainDrawingDoesNotAllocate(t *testing.T) {
	buf := make([]byte, 380*900*4)
	sp := FrostSpec{W: 380, H: 900, Scale: 1, Dark: true, Look: LookAurora, Strength: 0.97, Round: [4]bool{false, false, true, true}}
	if n := testing.AllocsPerRun(3, func() { RenderCurtain(buf, sp) }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
}

// The cost of drawing once per size, for the sizes of a real window. Only logged: the
// curtain draws a flat colour while a window is being resized and the full look 150 ms after.
func TestCurtainCostPerSize(t *testing.T) {
	for _, sz := range [][2]int{{380, 900}, {1400, 900}, {1920, 1032}} {
		buf := make([]byte, sz[0]*sz[1]*4)
		for _, plain := range []bool{true, false} {
			start := time.Now()
			const n = 3
			for i := 0; i < n; i++ {
				RenderCurtain(buf, FrostSpec{W: sz[0], H: sz[1], Scale: 1, Dark: true, Look: LookAurora, Strength: 0.97, Plain: plain})
			}
			t.Log(fmt.Sprintf("%dx%d plain=%v: %v per drawing", sz[0], sz[1], plain, (time.Since(start) / n).Round(100*time.Microsecond)))
		}
	}
}

// ---- the strip ----

func TestHoleFactorShape(t *testing.T) {
	const top, bottom, f = 100, 176, 10
	if HoleFactor(120, top, bottom, f, 1) != 0 || HoleFactor(top, top, bottom, f, 1) != 0 || HoleFactor(bottom-1, top, bottom, f, 1) != 0 {
		t.Fatal("the strip is not fully open")
	}
	if HoleFactor(top-f-1, top, bottom, f, 1) != 1 || HoleFactor(bottom+f, top, bottom, f, 1) != 1 || HoleFactor(0, top, bottom, f, 1) != 1 {
		t.Fatal("the curtain is not whole beyond the feather")
	}
	prev := 0.0
	for y := top - 1; y >= top-f; y-- { // away from the strip the curtain only comes back
		v := HoleFactor(y, top, bottom, f, 1)
		if v < prev || v <= 0 || v >= 1 {
			t.Fatalf("not a smooth ramp at %d: %v after %v", y, v, prev)
		}
		prev = v
	}
	for y := bottom; y < bottom+f; y++ {
		if v := HoleFactor(y, top, bottom, f, 1); v <= 0 || v >= 1 {
			t.Fatalf("lower edge %d: %v", y, v)
		}
	}
	if HoleFactor(120, top, bottom, f, 0) != 1 {
		t.Fatal("a closed strip is a whole curtain")
	}
	if v := HoleFactor(120, top, bottom, f, 0.5); v != 0.5 {
		t.Fatalf("half open: %v", v)
	}
}

func TestApplyHole(t *testing.T) {
	const w, h = 40, 400
	base := make([]byte, w*h*4)
	RenderCurtain(base, FrostSpec{W: w, H: h, Scale: 1, Dark: true, Look: LookAurora, Strength: 0.97})
	bits := make([]byte, len(base))
	copy(bits, base)
	top, bottom, feather := 120, 196, 10
	y0, y1 := HoleRows(top, bottom, feather, h)
	ApplyHole(bits, base, w, h, y0, y1, top, bottom, feather, 1)
	a := CurtainAlpha(0.97)
	for y := 0; y < h; y++ {
		got := bits[(y*w+5)*4+3]
		switch {
		case y >= top && y < bottom:
			if got != 0 {
				t.Fatalf("row %d inside the strip has opacity %d: a click would not get through", y, got)
			}
		case y < top-feather || y >= bottom+feather:
			if uint32(got) != a {
				t.Fatalf("row %d outside has opacity %d, not %d", y, got, a)
			}
		default:
			if uint32(got) > a {
				t.Fatalf("feather row %d is more opaque than the curtain", y)
			}
		}
	}
	// moving the strip restores what it left: nothing is worn away
	for step := 0; step < 50; step++ {
		nt := 120 + step*3
		oy0, oy1 := HoleRows(top, bottom, feather, h)
		ny0, ny1 := HoleRows(nt, nt+76, feather, h)
		ApplyHole(bits, base, w, h, min(oy0, ny0), max(oy1, ny1), nt, nt+76, feather, 1)
		top, bottom = nt, nt+76
	}
	ApplyHole(bits, base, w, h, 0, h, 0, 0, 0, 0) // closed
	if string(bits) != string(base) {
		t.Fatal("after the strip closes the curtain is not whole again")
	}
	// the hole is cut from the picture of the curtain, not from the picture before: depth 1 twice is the same
	ApplyHole(bits, base, w, h, 0, h, 100, 176, 10, 1)
	one := append([]byte(nil), bits...)
	ApplyHole(bits, base, w, h, 0, h, 100, 176, 10, 1)
	if string(bits) != string(one) {
		t.Fatal("cutting twice cuts deeper")
	}
}

func TestApplyHoleDoesNotAllocate(t *testing.T) {
	const w, h = 380, 900
	base, bits := make([]byte, w*h*4), make([]byte, w*h*4)
	if n := testing.AllocsPerRun(20, func() { ApplyHole(bits, base, w, h, 100, 220, 120, 196, 10, 1) }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
}
