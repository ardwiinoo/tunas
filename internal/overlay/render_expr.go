package overlay

import (
	"math"

	"github.com/ardwiinoo/tunas/internal/forms"
)

// Fase 14a: ambient expressions and idle micro-animations. Everything here is
// drawn with paths (no image files) and is a pure function of the clock t, so a
// frame costs nothing extra: no state, no allocation beyond the paths drawn.

// hash01 is a cheap deterministic hash of n into [0,1).
func hash01(n int64, salt uint64) float64 {
	x := uint64(n)*0x9E3779B97F4A7C15 + salt*0xBF58476D1CE4E5B9 + 0x94D049BB133111EB
	x ^= x >> 30
	x *= 0xBF58476D1CE4E5B9
	x ^= x >> 27
	x *= 0x94D049BB133111EB
	x ^= x >> 31
	return float64(x>>11) / (1 << 53)
}

// Idle micro-animation timing. The blink slot is 5 s long and the blink starts
// 1..3 s into its slot, so two blinks are always 3..7 s apart.
const (
	blinkSlot = 5.0
	blinkFor  = 0.22 // long enough to be caught by a slow idle frame (about 5 per second)
	glanceSlt = 14.0 // a glance to the left or right once per slot
	glanceFor = 1.6
	yawnSlot  = 18.0
	yawnFor   = 2.6
)

// idleBlink reports whether the eyes are closed for a blink at time t.
func idleBlink(t float64, salt uint64) bool {
	if t < 0 {
		return false
	}
	slot := int64(t / blinkSlot)
	start := float64(slot)*blinkSlot + 1 + 2*hash01(slot, salt)
	return t >= start && t < start+blinkFor
}

// idleGlance is how far the eyes look to the side at time t: -1 (left) .. 1
// (right), 0 most of the time; it eases in and out over a glance.
func idleGlance(t float64, salt uint64) float64 {
	if t < 0 {
		return 0
	}
	slot := int64(t / glanceSlt)
	start := float64(slot)*glanceSlt + 3 + 7*hash01(slot, salt^0x51)
	u := (t - start) / glanceFor
	if u < 0 || u >= 1 {
		return 0
	}
	dir := 1.0
	if hash01(slot, salt^0x77) < 0.5 {
		dir = -1
	}
	return dir * math.Sin(u*math.Pi)
}

// yawnAmount is 0..1: how wide the yawn is at time t (0 most of the time).
func yawnAmount(t float64) float64 {
	if t < 0 {
		return 0
	}
	slot := int64(t / yawnSlot)
	start := float64(slot)*yawnSlot + 4 + 8*hash01(slot, 0x7a)
	u := (t - start) / yawnFor
	if u < 0 || u >= 1 {
		return 0
	}
	s := math.Sin(u * math.Pi)
	return s * s
}

// slowBlink is the sleepy blink: rarer and slower than the idle blink.
func slowBlink(t float64) bool {
	const slot, dur = 6.0, 0.6
	if t < 0 {
		return false
	}
	n := int64(t / slot)
	start := float64(n)*slot + 1 + 2*hash01(n, 0x3d)
	return t >= start && t < start+dur
}

// expressive reports whether f is one of the Fase 14a faces drawn by
// drawExpressiveFace.
func expressive(f forms.Form) bool {
	switch f {
	case forms.Ngantuk, forms.Semangat, forms.Kaget, forms.Ngopi, forms.Diangkat, forms.Menari:
		return true
	}
	return false
}

// drawExpressiveFace draws the face of the new forms. t is the time since the
// form started; still draws the resting pose (no blink, no yawn).
func drawExpressiveFace(c *Canvas, f forms.Form, cx, cy, sc, lw float32, t float64, still bool) {
	ex, ey := 15*sc, -4*sc
	my := cy + 12*sc
	var p, m Path
	switch f {
	case forms.Ngantuk:
		yawn := 0.0
		if !still {
			yawn = yawnAmount(t)
		}
		if yawn > 0.25 || (!still && slowBlink(t)) { // eyes shut tight in a yawn, or a slow blink
			for _, sx := range []float32{-1, 1} {
				p.MoveTo(cx+sx*ex-6*sc, cy+ey+1*sc)
				p.QuadTo(cx+sx*ex, cy+ey+5*sc, cx+sx*ex+6*sc, cy+ey+1*sc)
			}
			c.Stroke(&p, lw*1.4, ColFace)
		} else { // heavy lids: only the lower half of the eye shows; the lid sinks slowly
			sink := float32(0)
			if !still {
				sink = float32(0.5 + 0.5*math.Sin(t*0.9))
			}
			r := 4.2 * sc
			var lid Path
			for _, sx := range []float32{-1, 1} {
				x := cx + sx*ex
				y := cy + ey + (1+sink*1.8)*sc
				p.MoveTo(x-r, y)
				p.QuadTo(x, y+2.1*r, x+r, y)
				p.Close()
				lid.MoveTo(x-r-1.5*sc, y)
				lid.LineTo(x+r+1.5*sc, y)
			}
			c.Fill(&p, ColFace)
			c.Stroke(&lid, lw*1.4, ColFace)
		}
		if yawn > 0.05 { // a big open mouth
			m.Ellipse(cx, my+3*sc, float32(3+3.5*yawn)*sc, float32(2+7*yawn)*sc)
			c.Fill(&m, ColFace)
		} else { // a small drooping mouth
			m.MoveTo(cx-4*sc, my+1*sc)
			m.QuadTo(cx, my+3*sc, cx+4*sc, my+1*sc)
			c.Stroke(&m, lw*1.2, ColFace)
		}
	case forms.Semangat: // sparkling eyes and a wide smile
		r := 5 * sc
		p.Ellipse(cx-ex, cy+ey, r, r)
		p.Ellipse(cx+ex, cy+ey, r, r)
		c.Fill(&p, ColFace)
		var g Path // two glints per eye
		for _, sx := range []float32{-1, 1} {
			g.Ellipse(cx+sx*ex-1.6*sc, cy+ey-1.8*sc, 1.7*sc, 1.7*sc)
			g.Ellipse(cx+sx*ex+1.8*sc, cy+ey+1.6*sc, 0.9*sc, 0.9*sc)
		}
		c.Fill(&g, ColBubble)
		m.MoveTo(cx-12*sc, my-3*sc)
		m.QuadTo(cx, my+14*sc, cx+12*sc, my-3*sc)
		m.QuadTo(cx, my+3*sc, cx-12*sc, my-3*sc)
		m.Close()
		c.Fill(&m, ColFace)
	case forms.Kaget: // wide eyes with tiny pupils, raised brows, a round mouth
		r := 6.5 * sc
		p.Ellipse(cx-ex, cy+ey-1*sc, r, r)
		p.Ellipse(cx+ex, cy+ey-1*sc, r, r)
		c.Fill(&p, ColBubble)
		c.Stroke(&p, lw*1.2, ColFace)
		var pu Path
		pu.Ellipse(cx-ex, cy+ey-1*sc, 1.9*sc, 1.9*sc)
		pu.Ellipse(cx+ex, cy+ey-1*sc, 1.9*sc, 1.9*sc)
		c.Fill(&pu, ColFace)
		var b Path
		b.MoveTo(cx-ex-6*sc, cy+ey-12*sc)
		b.QuadTo(cx-ex, cy+ey-15*sc, cx-ex+6*sc, cy+ey-12*sc)
		b.MoveTo(cx+ex-6*sc, cy+ey-12*sc)
		b.QuadTo(cx+ex, cy+ey-15*sc, cx+ex+6*sc, cy+ey-12*sc)
		c.Stroke(&b, lw*1.2, ColFace)
		m.Ellipse(cx, my+3*sc, 3.4*sc, 4.6*sc)
		c.Fill(&m, ColFace)
	case forms.Menari: // happy closed eyes and a soft smile
		for _, sx := range []float32{-1, 1} {
			p.MoveTo(cx+sx*ex-5.5*sc, cy+ey+1*sc)
			p.QuadTo(cx+sx*ex, cy+ey-5*sc, cx+sx*ex+5.5*sc, cy+ey+1*sc)
		}
		c.Stroke(&p, lw*1.4, ColFace)
		m.MoveTo(cx-7*sc, my-1*sc)
		m.QuadTo(cx, my+7*sc, cx+7*sc, my-1*sc)
		c.Stroke(&m, lw*1.3, ColFace)
	case forms.Diangkat: // carried: round eyes looking down, a small round mouth
		r := 5.5 * sc
		p.Ellipse(cx-ex, cy+ey, r, r)
		p.Ellipse(cx+ex, cy+ey, r, r)
		c.Fill(&p, ColBubble)
		c.Stroke(&p, lw*1.2, ColFace)
		var pu Path
		pu.Ellipse(cx-ex, cy+ey+2*sc, 2.2*sc, 2.2*sc)
		pu.Ellipse(cx+ex, cy+ey+2*sc, 2.2*sc, 2.2*sc)
		c.Fill(&pu, ColFace)
		m.Ellipse(cx, my+3*sc, 2.6*sc, 3.4*sc)
		c.Fill(&m, ColFace)
	case forms.Ngopi: // content, eyes closed: ^ ^ and a small smile
		for _, sx := range []float32{-1, 1} {
			p.MoveTo(cx+sx*ex-6*sc, cy+ey+2*sc)
			p.QuadTo(cx+sx*ex, cy+ey-5*sc, cx+sx*ex+6*sc, cy+ey+2*sc)
		}
		c.Stroke(&p, lw*1.4, ColFace)
		m.MoveTo(cx-5*sc, my-1*sc)
		m.QuadTo(cx, my+4*sc, cx+5*sc, my-1*sc)
		c.Stroke(&m, lw*1.3, ColFace)
	}
}

// expressiveLeaf is the leaf angle of the new forms.
func expressiveLeaf(f forms.Form, t float64, still bool) float64 {
	if still {
		switch f {
		case forms.Ngantuk:
			return 1.1
		case forms.Kaget:
			return 0
		}
		return 0.5
	}
	switch f {
	case forms.Ngantuk: // droops, and dips lower in a yawn
		return 1.1 + math.Sin(t*0.8)*0.06 + 0.35*yawnAmount(t)
	case forms.Semangat:
		return 0.5 + math.Sin(t*9)*0.28
	case forms.Kaget: // shoots straight up, trembling at first
		return math.Sin(t*45) * 0.05 * math.Max(0, 1-t/0.6)
	case forms.Ngopi:
		return 0.5 + math.Sin(t*1.1)*0.07
	case forms.Menari: // the leaf swings with the body
		return 0.5 + math.Sin(t*2.8)*0.3
	case forms.Diangkat: // the leaf is blown up and flutters
		return 0.15 + math.Sin(t*9)*0.2
	}
	return 0.5
}

// expressiveOffset is the body movement of the new forms: dx, dy in logical px.
func expressiveOffset(f forms.Form, t float64, still bool) (dx, dy float64) {
	if still {
		return 0, 0
	}
	switch f {
	case forms.Semangat: // hops, a little quicker than senang
		return 0, -math.Abs(math.Sin(t*math.Pi*3)) * 9
	case forms.Kaget: // a jump up, then a tremble
		if t < 0.3 {
			dy = -math.Sin(t/0.3*math.Pi) * 14
		}
		if t < 0.7 {
			dx = math.Sin(t*60) * 1.4 * (1 - t/0.7)
		}
		return dx, dy
	case forms.Ngantuk: // sways slowly; never lower than the resting pose (the feet stay inside the window)
		return math.Sin(t*0.6) * 1.2, -0.8 + math.Sin(t*0.9)*0.8 - 1.5*yawnAmount(t)
	case forms.Ngopi:
		return 0, -0.8 + math.Sin(t*1.4)*0.8
	case forms.Menari: // a slow sway with a small hop on every beat
		return math.Sin(t*2.8) * 4, -math.Abs(math.Sin(t*2.8)) * 3.5
	case forms.Diangkat: // held up, swaying a little
		return math.Sin(t*5) * 1.5, -4
	}
	return 0, 0
}

// drawExpressiveExtras draws the things around the body: the "!" of kaget, the
// sparkles of semangat and the cup of ngopi. side is -1 or 1: the side with room.
func drawExpressiveExtras(c *Canvas, f forms.Form, cx, cy, rx, ry, sc, lw float32, t float64, still bool, side float32) {
	switch f {
	case forms.Kaget:
		x, y := cx+rx*0.78*side, cy-ry*1.05
		var bar Path
		bar.MoveTo(x, y-9*sc)
		bar.LineTo(x, y+2*sc)
		c.Stroke(&bar, lw*2.2, ColLine)
		var dot Path
		dot.Ellipse(x, y+7*sc, 1.7*sc, 1.7*sc)
		c.Fill(&dot, ColLine)
	case forms.Semangat:
		for i, pos := range [3][2]float32{{-0.95, -0.55}, {0.95, -0.7}, {0.8, 0.2}} {
			s := float32(0.6 + 0.4*math.Abs(math.Sin(t*5+float64(i)*2.1)))
			if still {
				s = 1
			}
			drawSparkle(c, cx+pos[0]*rx, cy+pos[1]*ry, 5.5*sc*s, lw)
		}
	case forms.Menari:
		if !still {
			drawMusicNotes(c, cx, cy, rx, ry, sc, lw, t, side)
		}
	case forms.Ngopi:
		drawCup(c, cx+side*rx*1.2, cy+ry*0.4, side, sc, lw, t, still)
	case forms.Diangkat:
		drawLegs(c, cx, cy+ry, sc, lw, t, still)
	}
}

// drawSparkle is a four-pointed star made of two crossing strokes.
func drawSparkle(c *Canvas, x, y, r, lw float32) {
	var s Path
	s.MoveTo(x, y-r)
	s.LineTo(x, y+r)
	s.MoveTo(x-r, y)
	s.LineTo(x+r, y)
	c.Stroke(&s, lw*1.1, ColLeaf)
}

// drawCup draws a small cup with two wisps of steam.
func drawCup(c *Canvas, x, y, side, sc, lw float32, t float64, still bool) {
	w, h := 9*sc, 10*sc
	var cup Path
	cup.MoveTo(x-w, y-h/2)
	cup.LineTo(x+w, y-h/2)
	cup.QuadTo(x+w, y+h/2, x, y+h/2)
	cup.QuadTo(x-w, y+h/2, x-w, y-h/2)
	cup.Close()
	c.Fill(&cup, ColBubble)
	c.Stroke(&cup, lw, ColLine)
	var handle Path
	handle.MoveTo(x+side*w, y-h*0.25)
	handle.QuadTo(x+side*(w+7*sc), y-h*0.1, x+side*w*0.92, y+h*0.2)
	c.Stroke(&handle, lw, ColLine)
	var steam Path
	for i, dx := range [2]float32{-3.5, 3.5} {
		ph := float32(0)
		if !still {
			ph = float32(math.Sin(t*2.2 + float64(i)*1.7))
		}
		bx := x + dx*sc
		steam.MoveTo(bx, y-h/2-1*sc)
		steam.QuadTo(bx+3*sc*ph, y-h/2-6*sc, bx, y-h/2-10*sc)
	}
	c.Stroke(&steam, lw*0.9, ColLeaf)
}

// drawLegs draws two short dangling feet under the body (they swing a little).
func drawLegs(c *Canvas, x, y, sc, lw float32, t float64, still bool) {
	swing := float32(0)
	if !still {
		swing = float32(math.Sin(t*7)) * 2.5 * sc
	}
	var p Path
	for i, dx := range [2]float32{-12, 12} {
		sw := swing
		if i == 1 {
			sw = -swing
		}
		bx := x + dx*sc
		p.MoveTo(bx, y-1*sc)
		p.LineTo(bx+sw, y+7*sc)
	}
	c.Stroke(&p, lw*1.6, ColLine)
	var f Path
	for i, dx := range [2]float32{-12, 12} {
		sw := swing
		if i == 1 {
			sw = -swing
		}
		f.Ellipse(x+dx*sc+sw, y+8*sc, 3.6*sc, 2.2*sc)
	}
	c.Fill(&f, ColLine)
}
