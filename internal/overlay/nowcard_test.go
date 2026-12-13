package overlay

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestMarqueeOffset(t *testing.T) {
	const view, speed = 200.0, 40.0
	for _, tc := range []struct {
		name         string
		el           time.Duration
		textW, viewW float64
		want         float64
	}{
		{"short text never moves", 5 * time.Second, 150, view, 0},
		{"text that exactly fits", 5 * time.Second, view, view, 0},
		{"t = 0", 0, 400, view, 0},
		{"inside the first stand", 999 * time.Millisecond, 400, view, 0},
		{"at the end of the first stand", time.Second, 400, view, 0},
		{"one second of moving", 2 * time.Second, 400, view, 40},
		{"half a second of moving", 1500 * time.Millisecond, 400, view, 20},
		{"the end shows", 6 * time.Second, 400, view, 200},
		{"just before the end", 5999 * time.Millisecond, 400, view, 199.96},
		{"stays at the end", 60 * time.Second, 400, view, 200},
		{"negative time", -time.Second, 400, view, 0},
		{"no speed", 5 * time.Second, 400, view, 0},
	} {
		sp := speed
		if tc.name == "no speed" {
			sp = 0
		}
		if got := MarqueeOffset(tc.el, tc.textW, tc.viewW, sp); got < tc.want-0.01 || got > tc.want+0.01 {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	// the device offset of a scale is the logical one times the scale, rounded: it never jumps back
	for _, s := range []float64{1, 1.25, 1.5, 2} {
		prev := -1
		for ms := 0; ms <= 8000; ms += 25 {
			off := int(MarqueeOffset(time.Duration(ms)*time.Millisecond, 400, view, speed)*s + 0.5)
			if off < prev {
				t.Fatalf("scale %v goes back at %d ms", s, ms)
			}
			prev = off
		}
		if prev != int(200*s+0.5) {
			t.Errorf("scale %v ends at %d", s, prev)
		}
	}
}

func TestMarqueeDurationAndShowFor(t *testing.T) {
	if MarqueeDuration(100, 200, 40) != 0 {
		t.Fatal("a short line has no motion")
	}
	if d := MarqueeDuration(400, 200, 40); d != 7*time.Second { // 1 s + 5 s + 1 s
		t.Fatalf("%v", d)
	}
	for _, tc := range []struct {
		np      int
		textW   float64
		animate bool
		want    time.Duration
	}{
		{6, 150, true, 6 * time.Second},
		{6, nowViewW + 200, true, 7 * time.Second},  // the motion ends before the card does
		{6, nowViewW + 200, false, 6 * time.Second}, // animations off: np_seconds only
		{3, 150, true, 3 * time.Second},
		{15, 150, true, 15 * time.Second},
		{6, 5000, true, 15 * time.Second}, // never more than 15 s
		{1, 150, true, 3 * time.Second},
		{99, 150, true, 15 * time.Second},
	} {
		if got := NowShowFor(tc.np, tc.textW, nowViewW, tc.animate); got != tc.want {
			t.Errorf("%+v = %v", tc, got)
		}
	}
}

func TestNowText(t *testing.T) {
	for _, tc := range [][3]string{{"Judul", "Artis", "Judul · Artis"}, {"Judul", "", "Judul"}, {"", "Artis", "Artis"}} {
		if got := NowText(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%v → %q", tc, got)
		}
	}
}

func coverPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{200, 30, 30, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestNowCardMarqueeNoAllocationsAndHides(t *testing.T) {
	for _, s := range []float64{1, 1.25, 1.5, 2} {
		face, err := NewFace(testFontPx * s)
		if err != nil {
			t.Fatal(err)
		}
		f1, _ := NewFace(testFontPx)
		measure := Measurer(f1)
		now := time.Unix(5000, 0)
		long := strings.Repeat("Judul yang sangat panjang ", 4)
		c, d := NewNowCard(long, "Artis", coverPNG(t), s, now, true, 6, face, measure)
		if c.Update == nil || c.Moving == nil || c.Frame != nowFrame {
			t.Fatalf("scale %v: a long line must scroll", s)
		}
		if d <= 6*time.Second || d > 15*time.Second {
			t.Errorf("scale %v: shows for %v", s, d)
		}
		w, h := c.Size()
		if int(w+0.5) != int(NowCardW) || int(h+0.5) != int(NowCardH) {
			t.Errorf("scale %v: size %vx%v", s, w, h)
		}
		before := append([]byte(nil), c.Pix.Pix...)
		el := 0
		allocs := testing.AllocsPerRun(100, func() { el += 70; c.Update(now.Add(time.Duration(el) * time.Millisecond)) })
		if allocs != 0 {
			t.Errorf("scale %v: %v allocations a frame", s, allocs)
		}
		if bytes.Equal(before, c.Pix.Pix) {
			t.Errorf("scale %v: the line did not move", s)
		}
		if !c.Moving(now.Add(time.Second)) || c.Moving(now.Add(d)) {
			t.Errorf("scale %v: Moving", s)
		}
		c.Release()
		c.Update = nil
	}
}

func TestNowCardShortLineAndAnimationsOff(t *testing.T) {
	face, _ := NewFace(testFontPx)
	measure := Measurer(face)
	now := time.Unix(5000, 0)
	short, d := NewNowCard("Pendek", "Artis", nil, 1, now, true, 6, face, measure)
	if d != 6*time.Second || short.Update == nil || short.Moving(now.Add(SparkDuration)) {
		t.Fatalf("a short line only has the sparkles at the start: %v", d)
	}
	long := strings.Repeat("Judul panjang ", 10)
	off, d := NewNowCard(long, "Artis", nil, 1, now, false, 6, face, measure)
	if off.Update != nil || off.Moving != nil || d != 6*time.Second {
		t.Fatalf("animations off: it must not move, and the time is np_seconds (%v)", d)
	}
	// the cut line has the dots: its width is within the room
	cut := clip(NowText(long, "Artis"), measure, nowViewW)
	if !strings.HasSuffix(cut, "…") || measure(cut) > nowViewW {
		t.Fatalf("%q", cut)
	}
}

func TestNowCardHidesOnTimeHoldsUnderTheCursor(t *testing.T) {
	face, _ := NewFace(testFontPx)
	measure := Measurer(face)
	now := time.Unix(5000, 0)
	var j JokeImage
	j.Free = func() {}
	c, d := NewNowCard("Judul", "Artis", nil, 1, now, true, 6, face, measure)
	if !j.OfferCard(c, now, false, d) {
		t.Fatal("not taken")
	}
	if j.OfferCard(c, now, false, d) {
		t.Fatal("a second card was taken")
	}
	if j.Tick(now.Add(5900*time.Millisecond), false, false) {
		t.Fatal("it closed before np_seconds")
	}
	// the cursor comes onto the card just before the end: it stays up
	if j.Tick(now.Add(5950*time.Millisecond), false, true) {
		t.Fatal("it closed under the cursor")
	}
	if j.Tick(now.Add(20*time.Second), false, true) || !j.Active() {
		t.Fatal("the card did not hold under the cursor")
	}
	// the cursor leaves: it goes after at least the minimum that is left
	if j.Tick(now.Add(21*time.Second), false, false) {
		t.Fatal("closed at once when the cursor left")
	}
	if !j.Tick(now.Add(30*time.Second), false, false) || j.Active() {
		t.Fatal("it did not close after the cursor left")
	}
	// Esc closes at once
	c2, d2 := NewNowCard("Judul", "Artis", nil, 1, now, true, 6, face, measure)
	j.OfferCard(c2, now, false, d2)
	if !j.Tick(now.Add(time.Second), true, false) {
		t.Fatal("Esc did not close")
	}
	// a busy character does not take it
	c3, d3 := NewNowCard("Judul", "Artis", nil, 1, now, true, 6, face, measure)
	if j.OfferCard(c3, now, true, d3) {
		t.Fatal("taken while busy")
	}
}

func TestNowCardSparklesOnlyAtTheStartAndChangePixels(t *testing.T) {
	face, _ := NewFace(testFontPx)
	measure := Measurer(face)
	now := time.Unix(5000, 0)
	c, _ := NewNowCard("Pendek", "Artis", nil, 1, now, true, 6, face, measure)
	if !c.Moving(now) || !c.Moving(now.Add(SparkDuration-time.Millisecond)) {
		t.Fatal("the sparkles must play for SparkDuration")
	}
	first := append([]byte(nil), c.Pix.Pix...)
	c.Update(now.Add(SparkDuration / 3))
	if string(first) == string(c.Pix.Pix) {
		t.Fatal("a frame of the burst drew nothing")
	}
	c.Update(now.Add(SparkDuration + time.Second))
	if string(first) != string(c.Pix.Pix) {
		t.Fatal("after the burst the card is the card without stars")
	}
	if n := testing.AllocsPerRun(20, func() { c.Update(now.Add(SparkDuration / 2)); c.Update(now.Add(SparkDuration / 3)) }); n != 0 {
		t.Fatalf("a frame allocates %v", n)
	}
	off, _ := NewNowCard("Pendek", "Artis", nil, 1, now, false, 6, face, measure)
	if off.Update != nil {
		t.Fatal("animations off: no sparkles")
	}
}
