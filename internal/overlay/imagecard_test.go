package overlay

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"runtime"
	"testing"
	"time"
)

func testPNG(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: uint8(x % 256), B: uint8(y % 256), A: 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func testJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y += 97 {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{30, 120, 200, 255})
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: 60})
	return b.Bytes()
}

var jt0 = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

func TestFitSize(t *testing.T) {
	tests := []struct{ w, h, ew, eh int }{
		{320, 240, 320, 240},
		{640, 480, 320, 240},
		{1000, 200, 320, 64},
		{200, 1000, 48, 240},
		{100, 50, 100, 50}, // never enlarged
		{1, 1, 1, 1},
		{4000, 4000, 240, 240},
		{321, 240, 320, 239},
		{3000, 2000, 320, 213},
		{0, 10, 0, 0},
		{-5, 10, 0, 0},
	}
	for _, tt := range tests {
		if w, h := FitSize(tt.w, tt.h); w != tt.ew || h != tt.eh {
			t.Errorf("FitSize(%d,%d) = %d,%d want %d,%d", tt.w, tt.h, w, h, tt.ew, tt.eh)
		}
	}
	// the ratio is kept (within a pixel) and the limits hold for any size
	for _, d := range [][2]int{{777, 333}, {333, 777}, {4000, 3999}, {2999, 2001}, {5, 4000}} {
		w, h := FitSize(d[0], d[1])
		if w > ImageMaxW || h > ImageMaxH || w < 1 || h < 1 {
			t.Errorf("%v -> %d,%d out of range", d, w, h)
		}
		if r1, r2 := float64(d[0])/float64(d[1]), float64(w)/float64(h); w > 20 && h > 20 && (r2/r1 < 0.97 || r2/r1 > 1.03) {
			t.Errorf("%v -> %d,%d changes the ratio", d, w, h)
		}
	}
}

func TestNewImageCard(t *testing.T) {
	for _, tt := range []struct {
		name string
		data []byte
		w, h int
	}{
		{"png 640x480", testPNG(640, 480), 320, 240},
		{"jpeg 800x200", testJPEG(800, 200), 320, 80},
		{"small png", testPNG(60, 40), 60, 40},
	} {
		for _, s := range []float64{1, 1.5, 2} {
			c, err := NewImageCard(tt.data, s, jt0)
			if err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}
			w, h := c.Size()
			if w < float64(tt.w)-0.5 || w > float64(tt.w)+0.5 || h < float64(tt.h)-0.5 || h > float64(tt.h)+0.5 {
				t.Errorf("%s at %vx: %vx%v want %dx%d", tt.name, s, w, h, tt.w, tt.h)
			}
			b := c.Pix.Bounds()
			if b.Dx() != int(float64(tt.w)*s+0.5) || b.Dy() != int(float64(tt.h)*s+0.5) {
				t.Errorf("%s at %vx: pixels %v", tt.name, s, b)
			}
			if !c.Until.Equal(jt0.Add(10 * time.Second)) {
				t.Errorf("until %v", c.Until)
			}
			// rounded: the corners are clear, the middle is not
			alpha := func(x, y int) uint8 { return c.Pix.Pix[c.Pix.PixOffset(x, y)+3] }
			for _, p := range [][2]int{{0, 0}, {b.Dx() - 1, 0}, {0, b.Dy() - 1}, {b.Dx() - 1, b.Dy() - 1}} {
				if alpha(p[0], p[1]) != 0 {
					t.Errorf("%s: the corner %v is not transparent", tt.name, p)
				}
			}
			if alpha(b.Dx()/2, b.Dy()/2) != 255 || alpha(b.Dx()/2, 0) == 0 {
				t.Errorf("%s: the middle or the straight edge is not opaque", tt.name)
			}
			// the edge line is dark green (the rim of the picture)
			if r := c.Pix.Pix[c.Pix.PixOffset(b.Dx()/2, 0)]; r > 120 {
				t.Errorf("%s: no edge line (R=%d)", tt.name, r)
			}
		}
	}
}

func TestNewImageCardRefusesWhatIsNotAPicture(t *testing.T) {
	for name, data := range map[string][]byte{
		"nil":            nil,
		"html":           []byte("<html><script>alert(1)</script></html>"),
		"gif":            []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		"truncated png":  testPNG(50, 50)[:30],
		"png magic only": {0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'},
		"over 4000 wide": testPNG(4001, 1),
		"over 4 million": testPNG(2001, 2000),
		"svg":            []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
	} {
		if c, err := NewImageCard(data, 1, jt0); err == nil || c != nil {
			t.Errorf("%s: a card was made", name)
		}
	}
}

func TestTheLargestPictureTheLaptopTakes(t *testing.T) {
	data := testJPEG(2000, 2000) // 4 million pixels
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	c, err := NewImageCard(data, 1, jt0)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	t.Logf("a 2000x2000 JPEG (%d KB) allocated %.1f MB while decoding", len(data)/1024, float64(after.TotalAlloc-before.TotalAlloc)/(1<<20))
	if w, h := c.Size(); w != 240 || h != 240 {
		t.Fatalf("size %vx%v", w, h)
	}
	// what stays is the card: 240 x 240 x 4 bytes
	if got := len(c.Pix.Pix); got != 240*240*4 {
		t.Fatalf("the card holds %d bytes", got)
	}
}

func TestPlaceAndDraw(t *testing.T) {
	for _, s := range []float64{1, 1.25, 1.5, 2} {
		for _, data := range [][]byte{testPNG(640, 480), testPNG(60, 40), testPNG(1000, 100), testPNG(100, 1000)} {
			c, err := NewImageCard(data, s, jt0)
			if err != nil {
				t.Fatal(err)
			}
			r := c.Place()
			if r.X < 0 || r.Y < 0 || r.X+r.W > WindowW || r.Y+r.H > WindowH {
				t.Fatalf("the card %+v leaves the window", r)
			}
			cv := NewCanvas(int(WindowW*s), int(WindowH*s))
			cv.Img.Pix[3] = 255 // old content is cleared
			DrawImageCard(cv, c, s)
			if cv.Img.Pix[3] != 0 {
				t.Fatal("the canvas was not cleared")
			}
			x, y := int((r.X+r.W/2)*s), int((r.Y+r.H/2)*s)
			if cv.Img.Pix[cv.Img.PixOffset(x, y)+3] != 255 {
				t.Fatalf("the middle of the card is not drawn at %v scale", s)
			}
			if cv.Img.Pix[cv.Img.PixOffset(1, 1)+3] != 0 {
				t.Fatal("something is drawn outside the card")
			}
			// a card made for another scale is not drawn (no garbled picture)
			DrawImageCard(cv, c, s+0.5)
			for _, v := range cv.Img.Pix {
				if v != 0 {
					t.Fatal("a card for another scale was drawn")
				}
			}
		}
	}
}

func TestOnePictureAtATime(t *testing.T) {
	freed := 0
	j := &JokeImage{Free: func() { freed++ }}
	data := testPNG(100, 80)
	if j.Active() || j.Tick(jt0, false, false) {
		t.Fatal("active at the start")
	}
	if j.Offer(data, 1, jt0, true, 300, ImageShowFor) || j.Active() {
		t.Fatal("a picture taken while the character is busy")
	}
	if j.Offer([]byte("not a picture"), 1, jt0, false, 300, ImageShowFor) || j.Active() {
		t.Fatal("a bad picture was taken")
	}
	if !j.Offer(data, 1, jt0, false, 300, ImageShowFor) || !j.Active() || j.Card() == nil {
		t.Fatal("a good picture was not taken")
	}
	card := j.Card()
	if j.Offer(testPNG(10, 10), 1, jt0.Add(time.Second), false, 300, ImageShowFor) || j.Card() != card {
		t.Fatal("a second picture while one is up")
	}
	if j.Tick(jt0.Add(9*time.Second+900*time.Millisecond), false, false) || !j.Active() {
		t.Fatal("closed before 10 s")
	}
	if !j.Tick(jt0.Add(10*time.Second), false, false) || j.Active() {
		t.Fatal("not closed after 10 s")
	}
	if card.Pix != nil || freed != 1 {
		t.Fatalf("memory not let go: pix=%v freed=%d", card.Pix != nil, freed)
	}
	// Esc closes at once
	j.Offer(data, 1, jt0, false, 300, ImageShowFor)
	if j.Tick(jt0.Add(time.Second), false, false) || !j.Tick(jt0.Add(2*time.Second), true, false) || j.Active() || freed != 2 {
		t.Fatal("Esc did not close the picture")
	}
	// a click closes it (Close), twice is harmless
	j.Offer(data, 1, jt0, false, 300, ImageShowFor)
	j.Close()
	j.Close()
	if j.Active() || freed != 3 {
		t.Fatalf("a click did not close it: active=%v freed=%d", j.Active(), freed)
	}
	// and the next one can come
	if !j.Offer(data, 1, jt0.Add(time.Minute), false, 300, ImageShowFor) {
		t.Fatal("no picture after the last one closed")
	}
	if got := j.Card().Until; !got.Equal(jt0.Add(time.Minute + 10*time.Second)) {
		t.Fatalf("until %v", got)
	}
}

func TestReleasedCardDrawsNothing(t *testing.T) {
	c, _ := NewImageCard(testPNG(50, 50), 1, jt0)
	c.Release()
	if w, h := c.Size(); w != 0 || h != 0 {
		t.Fatal("a released card has a size")
	}
	cv := NewCanvas(WindowW, WindowH)
	DrawImageCard(cv, c, 1)
	DrawImageCard(cv, nil, 1)
	c.Release()
	var nilCard *ImageCard
	nilCard.Release()
}
