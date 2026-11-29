package overlay

import (
	"math"

	"github.com/ardwiinoo/tunas/internal/forms"
)

// The six stages of "Tunas tumbuh" (PRD Fase 12f) and the watering animation.
// Everything is drawn from vector paths like the rest of the character: simple
// on purpose, to be polished by the owner. Stage 3 is the character as it was.

// Stages by number.
const (
	StageSeed       = 1 // Biji
	StageSprout     = 2 // Kecambah
	StageTunas      = 3 // Tunas: the original look
	StageSapling    = 4 // Semai
	StageSmallTree  = 5 // Pohon kecil
	StageFlowering  = 6 // Berbunga
	WaterAnimLength = 2600
)

var (
	ColSeed   = hexColor(0x8B6B3E, 255)
	ColSoil   = hexColor(0x6E5233, 255)
	ColPetal  = hexColor(0xF2A0B5, 255)
	ColCenter = hexColor(0xF5C542, 255)
	ColWater  = hexColor(0x6FB1E8, 255)
	ColCan    = hexColor(0xB8C4CE, 255)
)

// stageScale is the size of the body at each stage.
func stageScale(stage int) float64 {
	switch stage {
	case StageSeed:
		return 0.5
	case StageSprout:
		return 0.72
	}
	return 1
}

// drawStageBehind draws what sits behind the body: the soil of the seed, the
// side leaves of the sapling, the crown of the small tree.
func drawStageBehind(c *Canvas, stage int, cx, cy, rx, ry, sc, lw float32, t float64) {
	switch stage {
	case StageSprout:
		drawLeaf(c, cx, cy-ry+2*sc, -0.55+math.Sin(t*1.1)*0.05, 1, sc*0.7, lw)
	case StageSapling:
		sway := math.Sin(t*1.2) * 0.06
		drawLeaf(c, cx-rx*0.55, cy-ry*0.7, -1.0+sway, 1, sc*0.8, lw)
		drawLeaf(c, cx+rx*0.55, cy-ry*0.7, 1.0-sway, 1, sc*0.8, lw)
	case StageSmallTree, StageFlowering:
		for _, b := range [][3]float32{{-14, -22, 12}, {14, -22, 12}, {0, -34, 14}} {
			var p Path
			p.Ellipse(cx+b[0]*sc, cy-ry+b[1]*sc, b[2]*sc, b[2]*sc*0.9)
			c.Fill(&p, ColLeaf)
			c.Stroke(&p, lw, ColLine)
		}
	}
}

// drawStageFront draws what sits over the body: the flower of the last stage.
func drawStageFront(c *Canvas, stage int, cx, cy, ry, sc, lw float32) {
	if stage != StageFlowering {
		return
	}
	fx, fy := cx, cy-ry-47*sc
	for i := 0; i < 5; i++ {
		ang := float64(i)*2*math.Pi/5 - math.Pi/2
		var p Path
		p.Ellipse(fx+float32(math.Cos(ang))*7*sc, fy+float32(math.Sin(ang))*7*sc, 5*sc, 5*sc)
		c.Fill(&p, ColPetal)
		c.Stroke(&p, lw*0.8, ColLine)
	}
	var mid Path
	mid.Ellipse(fx, fy, 4*sc, 4*sc)
	c.Fill(&mid, ColCenter)
	c.Stroke(&mid, lw*0.8, ColLine)
}

// drawSeed is the first stage: a seed in a little mound of soil, with two eyes.
func drawSeed(c *Canvas, cx, cy float32, sc, lw float32, blink bool) {
	var soil Path
	soil.Ellipse(cx, cy+16*sc, 34*sc, 9*sc)
	c.Fill(&soil, ColSoil)
	c.Stroke(&soil, lw, ColLine)
	var seed Path
	seed.Ellipse(cx, cy, 24*sc, 30*sc)
	c.Fill(&seed, ColSeed)
	c.Stroke(&seed, lw, ColLine)
	var eyes Path
	for _, sx := range []float32{-1, 1} {
		if blink {
			eyes.MoveTo(cx+sx*8*sc-3*sc, cy-4*sc)
			eyes.LineTo(cx+sx*8*sc+3*sc, cy-4*sc)
		} else {
			eyes.Ellipse(cx+sx*8*sc, cy-4*sc, 2*sc, 2.6*sc)
		}
	}
	if blink {
		c.Stroke(&eyes, lw*1.4, ColFace)
	} else {
		c.Fill(&eyes, ColFace)
	}
	var sm Path
	sm.MoveTo(cx-4*sc, cy+6*sc)
	sm.QuadTo(cx, cy+9*sc, cx+4*sc, cy+6*sc)
	c.Stroke(&sm, lw, ColFace)
}

// drawWateringCan draws the can that tips over the leaf and the drops that fall
// from it. p is the progress of the animation in (0, 1).
func drawWateringCan(c *Canvas, cx, cy, ry, sc, lw float32, p float64, side float32) {
	if p <= 0.04 || p >= 0.92 {
		return
	}
	// it slides in, tips, pours, and slides out
	in := math.Min(p/0.2, 1)
	out := 1.0
	if p > 0.78 {
		out = (0.92 - p) / 0.14
	}
	vis := float32(math.Min(in, out))
	tip := math.Min(math.Max((p-0.2)/0.25, 0), 1) * 0.6 // radians, tipped towards the leaf
	px, py := cx+side*(30+30*(1-vis))*sc, cy-ry-22*sc-14*(1-vis)*sc
	rot := func(x, y float32) (float32, float32) { // the can in its own frame, mirrored by side, tipped about (px, py)
		x *= side
		sn, cs := float32(math.Sin(-float64(side)*tip)), float32(math.Cos(-float64(side)*tip))
		return px + x*cs - y*sn, py + x*sn + y*cs
	}
	var body Path
	for i, pt := range [][2]float32{{-2, -8}, {18, -8}, {20, 8}, {0, 8}} {
		x, y := rot(pt[0]*sc, pt[1]*sc)
		if i == 0 {
			body.MoveTo(x, y)
		} else {
			body.LineTo(x, y)
		}
	}
	body.Close()
	c.Fill(&body, ColCan)
	c.Stroke(&body, lw, ColLine)
	var spout Path
	sx0, sy0 := rot(0, 2*sc)
	sx1, sy1 := rot(-16*sc, -6*sc)
	spout.MoveTo(sx0, sy0)
	spout.LineTo(sx1, sy1)
	c.Stroke(&spout, lw*2, ColLine)
	var handle Path
	hx0, hy0 := rot(18*sc, -6*sc)
	hx1, hy1 := rot(26*sc, 0)
	hx2, hy2 := rot(18*sc, 6*sc)
	handle.MoveTo(hx0, hy0)
	handle.QuadTo(hx1, hy1, hx2, hy2)
	c.Stroke(&handle, lw*1.4, ColLine)
	if p < 0.4 || p > 0.8 {
		return
	}
	for i := 0; i < 5; i++ { // drops falling from the spout to the body
		ph := math.Mod(p*3.5+float64(i)*0.2, 1)
		x := sx1 - side*float32(i)*2.5*sc
		y := sy1 + float32(ph)*(cy-sy1+4*sc)
		var d Path
		d.Ellipse(x, y, 1.8*sc, 2.8*sc)
		c.Fill(&d, ColWater)
	}
}

// leafWilt is the leaf angle of the thirsty form: it hangs down and barely moves.
func leafWilt(t float64) float64 { return 1.25 + math.Sin(t*0.8)*0.04 }

// isThirsty reports whether a form is drawn as thirsty.
func isThirsty(f forms.Form) bool { return f == forms.Haus }

// canSide is the side the watering can comes from: the one with room.
func canSide(r Rect) float32 {
	if r.X+r.W/2 > WindowW/2 {
		return -1
	}
	return 1
}
