package overlay

import (
	"image"
	"image/color"
	"math"
	"time"
)

// The look of the now-playing card (22i): a small round Spotify mark over the corner of the cover
// (it is drawn after the cover, so it is on top) and a short burst of sparkles over the cover when
// the card appears, like the character does when it is happy. The frames of the burst are made once,
// when the card is made, so drawing a frame is a copy and allocates nothing.

var colSpotify = color.RGBA{0x1D, 0xB9, 0x54, 0xFF}

const (
	sparkFrames = 24
	sparkFrame  = 50 * time.Millisecond
	// SparkDuration is how long the sparkles last.
	SparkDuration = sparkFrames * sparkFrame
)

// drawSpotifyMark draws the mark (a green disc with three curves) centred at (cx, cy) logical px.
func drawSpotifyMark(c *Canvas, cx, cy, r, s float32) {
	var disc Path
	disc.Ellipse(cx*s, cy*s, r*s, r*s)
	c.Fill(&disc, ColBubble) // a ring in the colour of the card keeps the mark apart from the cover
	var in Path
	in.Ellipse(cx*s, cy*s, (r-1.5)*s, (r-1.5)*s)
	c.Fill(&in, colSpotify)
	for i, w := range []float32{0.62, 0.48, 0.34} {
		var arc Path
		y := cy + (float32(i)-1)*r*0.34
		arc.MoveTo((cx-r*w)*s, (y+r*0.08)*s)
		arc.QuadTo(cx*s, (y-r*0.2)*s, (cx+r*w)*s, (y+r*0.08)*s)
		c.Stroke(&arc, 1.3*s, ColFace)
	}
}

// drawStar fills a four-pointed star centred at (x, y) with radius r (device px).
func drawStar(c *Canvas, x, y, r float32) {
	k := r * 0.22
	var p Path
	p.MoveTo(x, y-r)
	p.QuadTo(x+k, y-k, x+r, y)
	p.QuadTo(x+k, y+k, x, y+r)
	p.QuadTo(x-k, y+k, x-r, y)
	p.QuadTo(x-k, y-k, x, y-r)
	p.Close()
	c.Fill(&p, ColCenter)
}

// sparkles are the places (logical px, relative to the card), the size and the moment (0..1 of the burst).
var sparkles = [...]struct{ x, y, r, at float32 }{
	{14, 14, 6, 0.00}, {50, 20, 4.5, 0.12}, {30, 8, 4, 0.25}, {10, 48, 4.5, 0.33}, {54, 52, 3.5, 0.45}, {60, 8, 3.5, 0.55},
}

// sparkFrames makes the frames of the burst over the left part of base (width w device px): each is
// that part of the card with the stars of that moment on it. The last frame has no star.
func makeSparkFrames(base *image.RGBA, w int, s float32) []*image.RGBA {
	h := base.Bounds().Dy()
	if w > base.Bounds().Dx() {
		w = base.Bounds().Dx()
	}
	out := make([]*image.RGBA, sparkFrames)
	for f := range out {
		cv := NewCanvas(w, h)
		for y := 0; y < h; y++ {
			copy(cv.Img.Pix[y*cv.Img.Stride:y*cv.Img.Stride+w*4], base.Pix[y*base.Stride:y*base.Stride+w*4])
		}
		t := float32(f) / float32(sparkFrames-1)
		for _, sp := range sparkles {
			u := (t - sp.at) / 0.45 // each star lives for 45% of the burst
			if u <= 0 || u >= 1 {
				continue
			}
			size := sp.r * s * float32(math.Sin(math.Pi*float64(u)))
			if size < 0.8 {
				continue
			}
			drawStar(cv, sp.x*s, sp.y*s, size)
		}
		out[f] = cv.Img
	}
	return out
}

// copyLeft copies the left w device px of src over dst.
func copyLeft(dst, src *image.RGBA, w int) {
	for y := 0; y < src.Bounds().Dy(); y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+w*4], src.Pix[y*src.Stride:y*src.Stride+w*4])
	}
}
