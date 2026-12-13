package overlay

import (
	"image"
	"math"
	"time"

	"golang.org/x/image/font"
)

// The now-playing card (PRD Fase 22d): a small cover and one line "Judul · Artis". A line longer than
// its room scrolls (a marquee). The card is an ImageCard, so it takes the place of the character
// like a joke picture does, ends by itself (np_seconds), stands still while the cursor is on it and
// closes on a click or Esc. Nothing of it is logged or stored.

// Sizes of the card, in logical px.
const (
	NowCardW     = 280.0
	NowCardH     = 64.0
	nowCover     = 48.0
	nowPad       = 8.0
	nowGap       = 10.0
	nowViewW     = NowCardW - nowPad - nowCover - nowGap - 12 // the room of the line
	MarqueeSpeed = 40.0                                       // logical px per second
	MarqueeHold  = time.Second                                // the stand at the start and at the end
	NowMaxShow   = 15 * time.Second
	nowFrame     = 50 * time.Millisecond // at most 20 frames a second, only while scrolling
)

// MarqueeOffset is how far the line has moved left (logical px, >= 0) after elapsed: it stands for
// one second, moves at speed px per second until its end shows, then stands. A line that fits does
// not move. It is a pure function of the time.
func MarqueeOffset(elapsed time.Duration, textW, viewW, speed float64) float64 {
	over := textW - viewW
	if over <= 0 || speed <= 0 || elapsed <= MarqueeHold {
		return 0
	}
	return math.Min(over, speed*(elapsed-MarqueeHold).Seconds())
}

// MarqueeDuration is how long the whole motion takes: the first stand, the move and the last stand
// (0 when the line fits).
func MarqueeDuration(textW, viewW, speed float64) time.Duration {
	over := textW - viewW
	if over <= 0 || speed <= 0 {
		return 0
	}
	return 2*MarqueeHold + time.Duration(over/speed*float64(time.Second))
}

// NowShowFor is how long the card stays: np_seconds (3..15), longer for a long line so that the
// motion ends before the card does, never more than 15 seconds. With animations off the line does
// not move, so np_seconds is all.
func NowShowFor(npSeconds int, textW, viewW float64, animate bool) time.Duration {
	d := time.Duration(min(max(npSeconds, 3), 15)) * time.Second
	if animate {
		d = max(d, MarqueeDuration(textW, viewW, MarqueeSpeed))
	}
	return min(d, NowMaxShow)
}

// NowText is the line of the card: "Judul · Artis".
func NowText(title, artist string) string {
	switch {
	case title == "":
		return artist
	case artist == "":
		return title
	}
	return title + " · " + artist
}

// NewNowCard makes the card for a device scale s. cover (JPEG or PNG bytes, may be nil) is the small
// picture; without it a note stands in its place. With animate false (animations off, or the power
// saver) a long line is cut with "…" and never moves. It returns the card and how long it shows.
// The card's Update redraws only the line, with no allocation.
func NewNowCard(title, artist string, cover []byte, s float64, now time.Time, animate bool, npSeconds int, face font.Face, measure func(string) float64) (*ImageCard, time.Duration) {
	if s <= 0 {
		s = 1
	}
	line := NowText(title, artist)
	textW := measure(line)
	fx := animate // the sparkles follow the setting of animations, not the length of the line
	if !animate || textW <= nowViewW {
		line = clip(line, measure, nowViewW)
		textW = measure(line)
		animate = false
	}
	showFor := NowShowFor(npSeconds, textW, nowViewW, animate)

	w, h := int(math.Round(NowCardW*s)), int(math.Round(NowCardH*s))
	cv := NewCanvas(w, h)
	bg := roundRectPath(float32(1*s), float32(1*s), float32(w)-float32(2*s), float32(h)-float32(2*s), float32(BubbleRadius*s))
	cv.Fill(bg, ColBubble)
	cv.Stroke(bg, float32(1.5*s), ColBubbleInk)
	cx, cy := int(math.Round(nowPad*s)), int(math.Round((NowCardH-nowCover)/2*s))
	drawn := false
	if len(cover) > 0 {
		if pic, err := NewImageCardMax(cover, s, now, int(nowCover), int(nowCover)); err == nil {
			blit(cv.Img, pic.Pix, cx+(int(math.Round(nowCover*s))-pic.Pix.Bounds().Dx())/2, cy+(int(math.Round(nowCover*s))-pic.Pix.Bounds().Dy())/2)
			pic.Release()
			drawn = true
		}
	}
	if !drawn {
		drawNote(cv, float32(nowPad+nowCover/2), float32(NowCardH/2), float32(s))
	}

	drawSpotifyMark(cv, float32(nowPad+nowCover-4), float32(NowCardH/2+nowCover/2-4), 8, float32(s))

	// the whole line once, in a strip; the card shows a window of it
	sh := int(math.Ceil(LineHeight*s)) + 2
	sw := int(math.Ceil(textW*s)) + 4
	strip := NewCanvas(sw, sh)
	strip.Text(face, line, 0, 0, ColBubbleInk)
	tx := int(math.Round((nowPad + nowCover + nowGap) * s))
	ty := int(math.Round((NowCardH - LineHeight) / 2 * s))
	vw := int(math.Round(nowViewW * s))

	card := &ImageCard{Pix: cv.Img, Scale: s, Until: now.Add(showFor)}
	start, lastOff := now, -1
	draw := func(off int) { composeLine(card.Pix, strip.Img, tx, ty, vw, off) }
	draw(0)
	lastOff = 0
	var frames []*image.RGBA
	if fx {
		frames = makeSparkFrames(card.Pix, tx, float32(s))
		copyLeft(card.Pix, frames[0], tx)
	}
	lastFrame := 0
	if animate || fx {
		card.Update = func(t time.Time) {
			if card.Pix == nil {
				return
			}
			if fx {
				f := min(int(t.Sub(start)/sparkFrame), sparkFrames-1)
				if f != lastFrame {
					lastFrame = f
					copyLeft(card.Pix, frames[f], tx)
				}
			}
			if animate {
				off := int(math.Round(MarqueeOffset(t.Sub(start), textW, nowViewW, MarqueeSpeed) * s))
				if off != lastOff {
					lastOff = off
					draw(off)
				}
			}
		}
		card.Moving = func(t time.Time) bool {
			if fx && t.Sub(start) < SparkDuration {
				return true
			}
			return animate && t.Sub(start) < MarqueeDuration(textW, nowViewW, MarqueeSpeed)-MarqueeHold
		}
		card.Frame = nowFrame
	}
	return card, showFor
}

// blit draws src onto dst with its top-left at (x, y) (source over destination).
func blit(dst, src *image.RGBA, x, y int) {
	b := src.Bounds()
	for sy := 0; sy < b.Dy(); sy++ {
		dy := y + sy
		if dy < 0 || dy >= dst.Bounds().Dy() {
			continue
		}
		for sx := 0; sx < b.Dx(); sx++ {
			dx := x + sx
			if dx < 0 || dx >= dst.Bounds().Dx() {
				continue
			}
			si, di := src.PixOffset(sx, sy), dst.PixOffset(dx, dy)
			a := uint32(src.Pix[si+3])
			if a == 0 {
				continue
			}
			for k := 0; k < 4; k++ {
				dst.Pix[di+k] = uint8(uint32(src.Pix[si+k]) + uint32(dst.Pix[di+k])*(255-a)/255)
			}
		}
	}
}

// composeLine draws the window of strip that starts at column off, vw px wide, on the card at (tx, ty).
// The card's colour there is the opaque bubble colour, so the window is the strip over that colour.
// It allocates nothing.
func composeLine(dst, strip *image.RGBA, tx, ty, vw, off int) {
	sw, sh := strip.Bounds().Dx(), strip.Bounds().Dy()
	bgR, bgG, bgB := uint32(ColBubble.R), uint32(ColBubble.G), uint32(ColBubble.B)
	for y := 0; y < sh; y++ {
		dy := ty + y
		if dy < 0 || dy >= dst.Bounds().Dy() {
			continue
		}
		for x := 0; x < vw; x++ {
			dx := tx + x
			if dx >= dst.Bounds().Dx() {
				break
			}
			di := dst.PixOffset(dx, dy)
			sx := x + off
			if sx >= sw {
				dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = uint8(bgR), uint8(bgG), uint8(bgB), 255
				continue
			}
			si := strip.PixOffset(sx, y)
			a := uint32(strip.Pix[si+3])
			dst.Pix[di] = uint8(uint32(strip.Pix[si]) + bgR*(255-a)/255)
			dst.Pix[di+1] = uint8(uint32(strip.Pix[si+1]) + bgG*(255-a)/255)
			dst.Pix[di+2] = uint8(uint32(strip.Pix[si+2]) + bgB*(255-a)/255)
			dst.Pix[di+3] = 255
		}
	}
}

// drawNote draws a note (the stand-in of a missing cover) centred at (cx, cy) logical px.
func drawNote(c *Canvas, cx, cy, s float32) {
	var head Path
	head.Ellipse((cx-4)*s, (cy+9)*s, 6*s, 4.5*s)
	c.Fill(&head, ColLine)
	var stem Path
	stem.MoveTo((cx+1.5)*s, (cy+8)*s)
	stem.LineTo((cx+1.5)*s, (cy-14)*s)
	stem.LineTo((cx+11)*s, (cy-9)*s)
	c.Stroke(&stem, 2.4*s, ColLine)
}
