package overlay

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // the decoders of a joke picture (the standard library; no WebP)
	_ "image/png"
	"math"
	"runtime/debug"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/ardwiinoo/tunas/internal/jokes"
)

// The picture of a daily joke (PRD Fase 14b): decoded from JPEG or PNG, scaled
// down to at most 320 x 240 keeping its ratio, rounded corners, drawn in the
// overlay's own buffer (it replaces the character while it is up, like the
// calendar card). It does not take the focus, closes by itself after 10 s, by
// Esc or by a click, and its memory is let go when it closes. Only one picture
// is up at a time. Nothing of it is saved.

// Picture limits.
const (
	ImageMaxW     = 320
	ImageMaxH     = 240
	ImageShowFor  = 10 * time.Second
	ImageRadius   = 12.0 // logical px
	imageMargin   = 8.0  // from the window edge
	imageEdgeLine = 1.5
)

var errNoImage = errors.New("not a usable picture")

// ImageCard is a scaled picture ready to be drawn.
type ImageCard struct {
	Pix   *image.RGBA // device pixels, corners already transparent
	Scale float64     // device scale it was made for
	Until time.Time
	// The now-playing card (Fase 22d) moves its line: Update redraws the card for the time now,
	// Moving says that it is moving (so that it is drawn often only then), Frame is the pause
	// between two drawings while it moves. All three are nil/zero for a joke picture.
	Update func(now time.Time)
	Moving func(now time.Time) bool
	Frame  time.Duration
}

// Size is the card's size in logical px.
func (c *ImageCard) Size() (w, h float64) {
	if c == nil || c.Pix == nil {
		return 0, 0
	}
	b := c.Pix.Bounds()
	return float64(b.Dx()) / c.Scale, float64(b.Dy()) / c.Scale
}

// FitSize is the size of a w x h picture scaled down to fit ImageMaxW x ImageMaxH
// (a smaller picture is not enlarged).
func FitSize(w, h int) (int, int) { return FitSizeMax(w, h, ImageMaxW, ImageMaxH) }

// CardLimits gives the biggest card for a bubble width the owner chose: the
// width is that width kept between 320 and 480, the height is 3/4 of it.
func CardLimits(bubbleW int) (maxW, maxH int) {
	w := min(max(bubbleW, ImageMaxW), 480)
	return w, w * 3 / 4
}

// FitSizeMax is FitSize for a card of at most maxW x maxH.
func FitSizeMax(w, h, maxW, maxH int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	k := math.Min(1, math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h)))
	return max(1, int(math.Round(float64(w)*k))), max(1, int(math.Round(float64(h)*k)))
}

// NewImageCard decodes data (a JPEG or PNG that passes the picture rules) and
// scales it for a device scale s. The decoded full-size picture is dropped
// before the function returns.
func NewImageCard(data []byte, s float64, now time.Time) (*ImageCard, error) {
	return NewImageCardMax(data, s, now, ImageMaxW, ImageMaxH)
}

// NewImageCardMax is NewImageCard for a card of at most maxW x maxH logical px.
func NewImageCardMax(data []byte, s float64, now time.Time, maxW, maxH int) (*ImageCard, error) {
	if s <= 0 {
		s = 1
	}
	if _, err := jokes.CheckDecodable(data); err != nil {
		return nil, errNoImage
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errNoImage
	}
	b := src.Bounds()
	lw, lh := FitSizeMax(b.Dx(), b.Dy(), maxW, maxH)
	dw, dh := max(1, int(math.Round(float64(lw)*s))), max(1, int(math.Round(float64(lh)*s)))
	// a picture smaller than the card is drawn at its own size: one device pixel per
	// source pixel at scale 1, scaled up with the screen's scale otherwise
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	roundCorners(dst, ImageRadius*s)
	drawEdge(dst, ImageRadius*s, imageEdgeLine*s)
	return &ImageCard{Pix: dst, Scale: s, Until: now.Add(ImageShowFor)}, nil
}

// roundCorners makes the pixels outside a rounded rectangle transparent (with a
// soft one-pixel edge).
func roundCorners(img *image.RGBA, r float64) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	r = math.Min(r, math.Min(w, h)/2)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			a := cornerCoverage(float64(x)+0.5, float64(y)+0.5, w, h, r)
			if a >= 1 {
				continue
			}
			i := img.PixOffset(x, y)
			for k := 0; k < 4; k++ {
				img.Pix[i+k] = uint8(math.Round(float64(img.Pix[i+k]) * a))
			}
		}
	}
}

// cornerCoverage is how much of the pixel centred at (x, y) lies inside the rounded rectangle, 0..1.
func cornerCoverage(x, y, w, h, r float64) float64 {
	cx, cy := math.Min(math.Max(x, r), w-r), math.Min(math.Max(y, r), h-r)
	d := math.Hypot(x-cx, y-cy)
	return math.Min(1, math.Max(0, r-d+0.5))
}

// drawEdge draws a thin line along the rounded edge.
func drawEdge(img *image.RGBA, r, width float64) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	r = math.Min(r, math.Min(w, h)/2)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			cx, cy := math.Min(math.Max(px, r), w-r), math.Min(math.Max(py, r), h-r)
			d := math.Hypot(px-cx, py-cy)
			// distance inside the edge: 0 at the rim
			in := r - d
			if in < -0.5 || in > width+0.5 {
				continue
			}
			cov := math.Min(1, math.Max(0, math.Min(in+0.5, width+0.5-in)))
			i := img.PixOffset(x, y)
			a := float64(img.Pix[i+3]) / 255
			if a == 0 {
				continue
			}
			for k, v := range [3]uint8{ColLine.R, ColLine.G, ColLine.B} {
				img.Pix[i+k] = uint8(math.Round(float64(img.Pix[i+k])*(1-cov) + float64(v)*cov*a))
			}
		}
	}
}

// Place is the card's rectangle in the basic window (logical px): centred, near the bottom.
func (c *ImageCard) Place() Rect { return c.PlaceIn(WindowW, WindowH) }

// PlaceIn is Place for a window of winW x winH.
func (c *ImageCard) PlaceIn(winW, winH float64) Rect {
	w, h := c.Size()
	return Rect{X: math.Round((winW - w) / 2), Y: math.Round(winH - h - imageMargin), W: w, H: h}
}

// Need is the window the card needs, in logical px (the card and its margin).
func (c *ImageCard) Need() (w, h int) {
	cw, ch := c.Size()
	return int(cw+0.999) + 2*imageMargin, int(ch+0.999) + 2*imageMargin
}

// DrawImageCard draws the card onto an empty canvas at device scale s (the card must have been made for s).
func DrawImageCard(cv *Canvas, c *ImageCard, s float64) {
	cv.Clear()
	if c == nil || c.Pix == nil || c.Scale != s {
		return
	}
	r := c.PlaceIn(float64(cv.Img.Bounds().Dx())/s, float64(cv.Img.Bounds().Dy())/s)
	x0, y0 := int(math.Round(r.X*s)), int(math.Round(r.Y*s))
	b := c.Pix.Bounds()
	dst := cv.Img
	for y := 0; y < b.Dy(); y++ {
		ty := y0 + y
		if ty < 0 || ty >= dst.Bounds().Dy() {
			continue
		}
		for x := 0; x < b.Dx(); x++ {
			tx := x0 + x
			if tx < 0 || tx >= dst.Bounds().Dx() {
				continue
			}
			si, di := c.Pix.PixOffset(x, y), dst.PixOffset(tx, ty)
			copy(dst.Pix[di:di+4], c.Pix.Pix[si:si+4])
		}
	}
}

// Release lets go of the picture's memory.
func (c *ImageCard) Release() {
	if c != nil {
		c.Pix, c.Update, c.Moving = nil, nil, nil
	}
}

// JokeImage is the one picture that may be up: it decides whether a new picture
// is taken, and when it ends (time, Esc, a click).
type JokeImage struct {
	card *ImageCard
	hold HoverPause // the timer: it stops while the cursor is on the card (Fase 16)
	// Free is called after a picture closes, to give its memory back to the system
	// (nil = debug.FreeOSMemory in the background).
	Free func()
}

// Active reports whether a picture is up.
func (j *JokeImage) Active() bool { return j.card != nil }

// Card is the picture that is up (nil when none).
func (j *JokeImage) Card() *ImageCard { return j.card }

// Offer takes a picture unless one is already up or the character is busy
// (busy: a question, the text box, the calendar). It reports whether it was taken.
func (j *JokeImage) Offer(data []byte, s float64, now time.Time, busy bool, bubbleW int, showFor time.Duration) bool {
	if j.card != nil || busy {
		return false
	}
	maxW, maxH := CardLimits(bubbleW)
	c, err := NewImageCardMax(data, s, now, maxW, maxH)
	if err != nil {
		return false
	}
	if showFor <= 0 {
		showFor = ImageShowFor
	}
	c.Until = now.Add(showFor)
	j.card, j.hold = c, NewHoverPause(c.Until)
	return true
}

// OfferCard is Offer for a card that is already made (the now-playing card): it is taken unless
// a picture is up or the character is busy, and ends after showFor.
func (j *JokeImage) OfferCard(c *ImageCard, now time.Time, busy bool, showFor time.Duration) bool {
	if j.card != nil || busy || c == nil {
		return false
	}
	c.Until = now.Add(showFor)
	j.card, j.hold = c, NewHoverPause(c.Until)
	return true
}

// Tick closes the picture when its time is up (it stands still while the cursor
// is on it: over), or at once when Esc is down. It reports whether it closed.
func (j *JokeImage) Tick(now time.Time, escDown, over bool) bool {
	if j.card == nil {
		return false
	}
	if j.hold.Tick(now, over) || escDown {
		j.Close()
		return true
	}
	return false
}

// Close ends the picture (a click, Esc, or the time) and lets go of its memory.
func (j *JokeImage) Close() {
	if j.card == nil {
		return
	}
	j.card.Release()
	j.card = nil
	if j.Free != nil {
		j.Free()
		return
	}
	go debug.FreeOSMemory()
}
