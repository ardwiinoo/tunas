package overlay

import "math"

// The headphones of the dancing character (22i): it listens to music, so it wears headphones and
// two notes float up beside its head. Only the form menari has them (no notes with animations off).

var colHeadset = hexColor(0x2C2C2A, 255)

// drawHeadband draws the band over the top of the head, along the outline of the body, from one
// cup to the other. It is drawn after the body; the leaf grows out from under it.
func drawHeadband(c *Canvas, cx, cy, rx, ry, sc float32) {
	var band Path
	const n = 18
	for i := 0; i <= n; i++ {
		a := math.Pi*(1.06+0.88*float64(i)/n) - 0 // from the left cup over the top to the right cup
		x := cx + (rx+2.5*sc)*float32(math.Cos(a))
		y := cy - 0.1*ry + (ry*1.0+2.5*sc)*float32(math.Sin(a))*1.0
		if i == 0 {
			band.MoveTo(x, y)
		} else {
			band.LineTo(x, y)
		}
	}
	c.Stroke(&band, 4*sc, colHeadset)
}

// drawEarCups draws the band and the two cups over the sides of the body.
func drawEarCups(c *Canvas, cx, cy, rx, ry, sc, lw float32) {
	drawHeadband(c, cx, cy, rx, ry, sc)
	for _, sx := range []float32{-1, 1} {
		x := cx + sx*(rx+1*sc)
		var cup Path
		cup.Ellipse(x, cy-ry*0.1, 7*sc, 12*sc)
		c.Fill(&cup, colHeadset)
		var pad Path
		pad.Ellipse(x-sx*3*sc, cy-ry*0.1, 3.2*sc, 8.5*sc)
		c.Fill(&pad, ColLeaf)
	}
}

// drawMusicNotes draws two notes that float up beside the head.
func drawMusicNotes(c *Canvas, cx, cy, rx, ry, sc, lw float32, t float64, side float32) {
	for i := 0; i < 2; i++ {
		ph := math.Mod(t*0.55+float64(i)*0.5, 1) // 0..1 rise
		x := cx + side*(rx*0.95+float32(ph)*8*sc+float32(i)*7*sc)
		y := cy - ry*0.2 - float32(ph)*ry*1.1
		fade := float32(math.Sin(math.Pi * ph))
		if fade < 0.15 {
			continue
		}
		s := sc * (0.7 + 0.3*fade)
		var head Path
		head.Ellipse(x, y+5*s, 3.6*s, 2.7*s)
		c.Fill(&head, ColLine)
		var stem Path
		stem.MoveTo(x+3*s, y+4.5*s)
		stem.LineTo(x+3*s, y-6*s)
		stem.LineTo(x+7*s, y-3.5*s)
		c.Stroke(&stem, 1.5*s, ColLine)
	}
}
