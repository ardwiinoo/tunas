package overlay

import (
	"image/color"
	"testing"
)

func shape(dx, dy float32) *Path {
	var p Path
	p.MoveTo(dx+20, dy+10)
	p.LineTo(dx+60, dy+30)
	p.QuadTo(dx+70, dy+60, dx+30, dy+55)
	p.Close()
	return &p
}

// Defect 1 (PRD 22f): every Fill and Stroke reset and swept the rasterizer over the whole canvas, so one
// icon cost as much as the background (1.4 ms against 3.0 ms at scale 1.0, 4.3 against 8.2 at 1.5) and a
// keystroke took 38 / 109 ms to reach the screen. A path is now rasterized in its own box. The picture
// must be the same as drawing it on a canvas where the box is only a part.
func TestBoxedFillGivesTheSamePixelsWhereverTheCanvasEnds(t *testing.T) {
	ink := color.RGBA{R: 200, G: 30, B: 40, A: 255}
	small, big := NewCanvas(100, 80), NewCanvas(400, 300)
	small.Fill(shape(0, 0), ink)
	small.Stroke(shape(0, 0), 3, color.RGBA{B: 255, A: 255})
	big.Fill(shape(150, 90), ink)
	big.Stroke(shape(150, 90), 3, color.RGBA{B: 255, A: 255})
	for y := 0; y < 80; y++ {
		for x := 0; x < 100; x++ {
			if a, b := small.Img.RGBAAt(x, y), big.Img.RGBAAt(x+150, y+90); !nearPixel(a, b) {
				t.Fatalf("pixel %d,%d: %v on the small canvas, %v on the big one", x, y, a, b)
			}
		}
	}
	// nothing is painted outside the box of the path
	if p := big.Img.RGBAAt(5, 5); p.A != 0 {
		t.Fatalf("a pixel far from the path was painted: %v", p)
	}
}

func TestBoxedFillOfAPathPartlyOutsideStaysInsideTheCanvas(t *testing.T) {
	c := NewCanvas(50, 50)
	c.Fill(shape(-30, -20), color.RGBA{R: 255, A: 255}) // half of it is off the canvas
	c.Fill(shape(500, 500), color.RGBA{G: 255, A: 255}) // all of it is off the canvas
	painted := 0
	for y := 0; y < 50; y++ {
		for x := 0; x < 50; x++ {
			if p := c.Img.RGBAAt(x, y); p.A != 0 {
				painted++
				if p.G != 0 {
					t.Fatal("the path outside the canvas painted something")
				}
			}
		}
	}
	if painted == 0 {
		t.Fatal("the visible part was not drawn")
	}
}

// The only allocation left is the mask that golang.org/x/image/vector makes inside Draw.
func TestBoxedFillAllocatesAtMostTheLibraryMask(t *testing.T) {
	c := NewCanvas(400, 300)
	p := shape(100, 100)
	c.Fill(p, color.RGBA{A: 255}) // the first call grows the rasterizer
	if a := testing.AllocsPerRun(100, func() { c.Fill(p, color.RGBA{A: 255}) }); a > 1 {
		t.Fatalf("%v allocations per fill", a)
	}
}

// nearPixel allows one step of rounding: the box moves the origin of the rasterizer, which changes the last bit of a float.
func nearPixel(a, b color.RGBA) bool {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R) <= 2 && d(a.G, b.G) <= 2 && d(a.B, b.B) <= 2 && d(a.A, b.A) <= 2
}
