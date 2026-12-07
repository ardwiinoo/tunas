package overlay

import "math"

// The look of the curtain (PRD Fase 21, style frost). It is drawn by the agent itself, once
// per size, straight into the bitmap of the window: premultiplied BGRA, no allocation. It does
// not blur what lies behind it (a thin blur can still be read, a nearly opaque cover cannot).
//
// The one rule that matters: the layers on top of the base colour may change COLOUR only.
// Every pixel of the curtain, anywhere in the shape of the window, keeps the same opacity
// A = ceil(strength x 255). A test reads the bitmap back to prove it, for every look.

// Look names (config privacy.look).
const (
	LookAurora = "aurora"
	LookMono   = "mono"
	LookNoir   = "noir"
)

type rgb [3]uint8

// palette is the colours of one look in one Windows theme.
type palette struct {
	base       rgb    // the colour under everything
	blob       [2]rgb // the soft shapes
	gradTop    rgb    // the vertical gradient tints toward these
	gradBottom rgb
	border     rgb // the thin line along the inner edge
	label      rgb // the leaf and the word "Privat"
}

func paletteFor(look string, dark bool) palette {
	switch look {
	case LookMono:
		if dark {
			return palette{base: rgb{0x20, 0x21, 0x23}, blob: [2]rgb{{0x3A, 0x3B, 0x3E}, {0x2C, 0x2D, 0x30}}, gradTop: rgb{0x34, 0x35, 0x38}, gradBottom: rgb{0x18, 0x19, 0x1A}, border: rgb{0x55, 0x56, 0x5A}, label: rgb{0xB8, 0xBA, 0xBE}}
		}
		return palette{base: rgb{0xE4, 0xE5, 0xE7}, blob: [2]rgb{{0xCC, 0xCD, 0xD0}, {0xD8, 0xD9, 0xDC}}, gradTop: rgb{0xF0, 0xF0, 0xF2}, gradBottom: rgb{0xCE, 0xCF, 0xD2}, border: rgb{0xFA, 0xFA, 0xFB}, label: rgb{0x5C, 0x5E, 0x63}}
	case LookNoir:
		if dark {
			return palette{base: rgb{0x0B, 0x0B, 0x0D}, blob: [2]rgb{{0x16, 0x16, 0x1A}, {0x12, 0x12, 0x15}}, gradTop: rgb{0x16, 0x16, 0x19}, gradBottom: rgb{0x05, 0x05, 0x06}, border: rgb{0x2A, 0x2A, 0x2F}, label: rgb{0x6E, 0x6E, 0x76}}
		}
		return palette{base: rgb{0x16, 0x16, 0x19}, blob: [2]rgb{{0x22, 0x22, 0x27}, {0x1B, 0x1B, 0x1F}}, gradTop: rgb{0x25, 0x25, 0x2A}, gradBottom: rgb{0x0E, 0x0E, 0x10}, border: rgb{0x3A, 0x3A, 0x40}, label: rgb{0x80, 0x80, 0x88}}
	}
	// aurora: the green of Tunas and a blue grey
	if dark {
		return palette{base: rgb{0x15, 0x1C, 0x20}, blob: [2]rgb{{0x1F, 0x6B, 0x4A}, {0x35, 0x4A, 0x66}}, gradTop: rgb{0x20, 0x3A, 0x38}, gradBottom: rgb{0x0E, 0x14, 0x1A}, border: rgb{0x4C, 0x7A, 0x6A}, label: rgb{0x9C, 0xE0, 0xC0}}
	}
	return palette{base: rgb{0xDC, 0xE8, 0xE4}, blob: [2]rgb{{0xA8, 0xD8, 0xC0}, {0xB6, 0xC6, 0xDC}}, gradTop: rgb{0xEE, 0xF6, 0xF2}, gradBottom: rgb{0xC4, 0xD2, 0xD6}, border: rgb{0xFA, 0xFF, 0xFC}, label: rgb{0x2E, 0x6E, 0x54}}
}

// Stamp is the mask of the leaf and the word "Privat" (0..255 per pixel), made once per
// scale. It is only ever used to change the colour of the curtain.
type Stamp struct {
	W, H int
	Mask []byte
}

// FrostSpec says what to draw.
type FrostSpec struct {
	W, H     int
	Scale    float64
	Dark     bool
	Look     string
	Strength float64
	Plain    bool    // one flat colour: cheap, for while the window is being resized
	Round    [4]bool // corners to round: top left, top right, bottom left, bottom right
	Stamp    *Stamp  // the label; nil = none
}

// CurtainAlpha is the opacity every pixel of the curtain gets (0..255). It is never less than
// strength x 255.
func CurtainAlpha(strength float64) uint32 {
	a := uint32(math.Ceil(strength*255 - 1e-9))
	return min(a, 255)
}

// The grain: a tile of 64 x 64 small colour offsets, made once.
var grain = func() (g [64 * 64]int8) {
	s := uint32(2463534242)
	for i := range g {
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		g[i] = int8(s%9) - 4 // -4 .. 4
	}
	return g
}()

// RenderCurtain draws the curtain into dst (W*H*4 bytes, premultiplied BGRA).
func RenderCurtain(dst []byte, sp FrostSpec) {
	w, h := sp.W, sp.H
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}
	a := CurtainAlpha(sp.Strength)
	pal := paletteFor(sp.Look, sp.Dark)
	put := func(i int, c [3]int32) {
		r, g, b := uint32(clamp8(c[0])), uint32(clamp8(c[1])), uint32(clamp8(c[2]))
		dst[i], dst[i+1], dst[i+2], dst[i+3] = byte(b*a/255), byte(g*a/255), byte(r*a/255), byte(a)
	}
	if sp.Plain {
		for i := 0; i+3 < w*h*4; i += 4 {
			put(i, [3]int32{int32(pal.base[0]), int32(pal.base[1]), int32(pal.base[2])})
		}
		return
	}
	scale := max(sp.Scale, 1)
	// layers 1, 3 and 4: the base colour, the vertical gradient and the grain
	for y := 0; y < h; y++ {
		t := float64(y) / float64(max(h-1, 1))
		for x := 0; x < w; x++ {
			var c [3]int32
			for k := 0; k < 3; k++ {
				top, bot := float64(pal.gradTop[k]), float64(pal.gradBottom[k])
				grad := top + (bot-top)*t
				c[k] = int32(float64(pal.base[k])*0.55+grad*0.45) + int32(grain[(y&63)*64+(x&63)])
			}
			put((y*w+x)*4, c)
		}
	}
	// layer 2: three to five soft blobs, placed from the size alone
	seed := uint32(w)*2654435761 ^ uint32(h)*40503 ^ 0x9E3779B9
	rnd := func(n int) int {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return int(seed % uint32(max(n, 1)))
	}
	count := 3 + rnd(3)
	big := max(w, h)
	for k := 0; k < count; k++ {
		r := min(max(big/4+rnd(big/6+1), int(60*scale)), int(420*scale))
		cx, cy := rnd(w), rnd(h)
		col := pal.blob[k&1]
		for y := max(cy-r, 0); y < min(cy+r, h); y++ {
			dy := y - cy
			for x := max(cx-r, 0); x < min(cx+r, w); x++ {
				dx := x - cx
				d2 := dx*dx + dy*dy
				if d2 >= r*r {
					continue
				}
				f := 1 - float64(d2)/float64(r*r) // 1 in the middle, 0 at the edge
				mixIn(dst, (y*w+x)*4, col, f*f*0.55, a)
			}
		}
	}
	// layer 5: a thin light line along the inner edge
	bw := max(int(math.Round(scale)), 1)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < bw || y < bw || x >= w-bw || y >= h-bw {
				mixIn(dst, (y*w+x)*4, pal.border, 0.45, a)
			}
		}
	}
	// layer 7: the leaf and "Privat" in one place (colour only)
	if st := sp.Stamp; st != nil && st.W > 0 && w >= st.W+int(48*scale) && h >= st.H*3 {
		ox, oy := (w-st.W)/2, (h-st.H)/2
		for y := 0; y < st.H; y++ {
			for x := 0; x < st.W; x++ {
				if m := st.Mask[y*st.W+x]; m != 0 {
					mixIn(dst, ((oy+y)*w+ox+x)*4, pal.label, float64(m)/255*0.38, a)
				}
			}
		}
	}
	// layer 6: rounded corners of a Windows 11 window (outside the arc is not part of the window)
	r := int(math.Round(8 * scale))
	for i, on := range sp.Round {
		if on && r > 0 && r*2 <= min(w, h) {
			roundCorner(dst, w, h, r, i, a)
		}
	}
}

func clamp8(v int32) int32 { return min(max(v, 0), 255) }

// mixIn moves the colour of the pixel toward col by the weight wgt, keeping its opacity a.
func mixIn(dst []byte, i int, col rgb, wgt float64, a uint32) {
	q := uint32(wgt*256 + 0.5)
	if q > 256 {
		q = 256
	}
	mix := func(premult byte, c uint8) byte {
		cur := uint32(premult) * 255 / max(a, 1) // back to straight colour
		return byte((cur*(256-q) + uint32(c)*q) / 256 * a / 255)
	}
	dst[i], dst[i+1], dst[i+2] = mix(dst[i], col[2]), mix(dst[i+1], col[1]), mix(dst[i+2], col[0])
}

// roundCorner makes the pixels outside the arc of a corner transparent (soft edge).
// corner: 0 top left, 1 top right, 2 bottom left, 3 bottom right.
func roundCorner(dst []byte, w, h, r, corner int, a uint32) {
	x0, y0 := 0, 0
	if corner&1 != 0 {
		x0 = w - r
	}
	if corner&2 != 0 {
		y0 = h - r
	}
	cx, cy := float64(r), float64(r) // centre of the arc inside the r x r square
	if corner&1 != 0 {
		cx = 0
	}
	if corner&2 != 0 {
		cy = 0
	}
	for y := 0; y < r; y++ {
		for x := 0; x < r; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			cov := min(max(float64(r)-d+0.5, 0), 1)
			if cov >= 1 {
				continue
			}
			i := ((y0+y)*w + x0 + x) * 4
			q := uint32(cov*256 + 0.5)
			for k := 0; k < 4; k++ {
				dst[i+k] = byte(uint32(dst[i+k]) * q / 256)
			}
		}
	}
	_ = a
}

// ---- the strip that opens in the list ----

// HoleRows is the range of rows a strip with this feather touches: from top-feather to
// bottom+feather, inside 0..h.
func HoleRows(top, bottom, feather, h int) (y0, y1 int) {
	return max(top-feather, 0), min(bottom+feather, h)
}

// HoleFactor is how much of the curtain is left at row y for a strip [top, bottom) whose
// edges are feathered over `feather` rows: 0 inside, 1 beyond the feather, a smooth ramp in
// between. depth (0..1) is how far the strip is open (the fade): 0 = closed, 1 = fully open.
func HoleFactor(y, top, bottom, feather int, depth float64) float64 {
	d := 0
	switch {
	case y < top:
		d = top - y
	case y >= bottom:
		d = y - bottom + 1
	default:
		return 1 - depth
	}
	if feather <= 0 || d > feather {
		return 1
	}
	t := float64(d) / float64(feather+1)
	f := t * t * (3 - 2*t) // smoothstep
	return 1 - depth*(1-f)
}

// ApplyHole scales the rows of the strip in bits by their HoleFactor. It reads the colours
// from base (the curtain as drawn, same size) so that moving the strip never wears the
// curtain down: the rows from y0 to y1 are first restored, then cut. Both are w*h*4 bytes.
func ApplyHole(bits, base []byte, w, h, y0, y1, top, bottom, feather int, depth float64) {
	y0, y1 = max(y0, 0), min(y1, h)
	for y := y0; y < y1; y++ {
		f := 256
		if depth > 0 && bottom > top {
			f = int(HoleFactor(y, top, bottom, feather, depth)*256 + 0.5)
		}
		row := y * w * 4
		if f >= 256 {
			copy(bits[row:row+w*4], base[row:row+w*4])
			continue
		}
		for i := row; i < row+w*4; i++ {
			bits[i] = byte(uint32(base[i]) * uint32(f) / 256)
		}
	}
}
