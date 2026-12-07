package overlay

import (
	"image/color"

	"golang.org/x/image/font"
)

// MakeStamp draws the leaf of Tunas and the word "Privat" once for a scale and keeps only
// their shape as a mask. The curtain uses the mask to tint its colour in one place.
func MakeStamp(face font.Face, scale float64) *Stamp {
	measure := Measurer(face)
	const word = "Privat"
	tw := int(measure(word)) + 1
	leaf := int(22 * scale)
	gap := int(8 * scale)
	w := max(leaf, tw) + 2
	h := leaf + gap + int(20*scale) + 2
	c := NewCanvas(w, h)
	ink := color.RGBA{0, 0, 0, 255}
	// the leaf: a pointed oval standing on a short stem
	cx := float32(w) / 2
	var p Path
	p.MoveTo(cx, 1)
	p.CubicTo(cx+float32(leaf)*0.55, float32(leaf)*0.25, cx+float32(leaf)*0.45, float32(leaf)*0.85, cx, float32(leaf)-1)
	p.CubicTo(cx-float32(leaf)*0.45, float32(leaf)*0.85, cx-float32(leaf)*0.55, float32(leaf)*0.25, cx, 1)
	p.Close()
	c.Fill(&p, ink)
	var stem Path
	stem.MoveTo(cx-1, float32(leaf)*0.55)
	stem.LineTo(cx+1, float32(leaf)*0.55)
	stem.LineTo(cx+1, float32(leaf)+1)
	stem.LineTo(cx-1, float32(leaf)+1)
	stem.Close()
	c.Fill(&stem, ink)
	c.Text(face, word, float64(w-tw)/2, float64(leaf+gap), ink)
	m := make([]byte, w*h)
	for i := range m {
		m[i] = c.Img.Pix[i*4+3]
	}
	return &Stamp{W: w, H: h, Mask: m}
}
