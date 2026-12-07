package overlay

// The look of the curtain (PRD Fase 21, style frost): a nearly opaque colour with soft
// blobs in it, drawn by the agent itself. It does not blur what lies behind it (a thin blur
// can still be read, a nearly opaque cover cannot). The pixels are written straight into
// the bitmap of the window: premultiplied BGRA, no allocation.

// FrostColors are the colours of the curtain: a dark base for the dark theme of Windows and
// a light one for the light theme, and the colour of the blobs.
func FrostColors(dark bool) (base, blob [3]uint8) {
	if dark {
		return [3]uint8{0x1E, 0x20, 0x26}, [3]uint8{0x3A, 0x42, 0x55}
	}
	return [3]uint8{0xE6, 0xE8, 0xEE}, [3]uint8{0xC4, 0xCC, 0xDC}
}

// RenderFrost fills dst (w*h*4 bytes, premultiplied BGRA) with the curtain at the opacity
// strength (0..1). The blobs are placed from the size alone, so the same size always gives
// the same picture.
func RenderFrost(dst []byte, w, h int, dark bool, strength float64) {
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}
	a := uint32(strength*255 + 0.5)
	base, blob := FrostColors(dark)
	put := func(i int, r, g, b uint32) {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = byte(b*a/255), byte(g*a/255), byte(r*a/255), byte(a)
	}
	for i := 0; i+3 < w*h*4; i += 4 {
		put(i, uint32(base[0]), uint32(base[1]), uint32(base[2]))
	}
	seed := uint32(w)*2654435761 ^ uint32(h)*40503 ^ 0x9E3779B9
	rnd := func(n int) int {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return int(seed % uint32(n))
	}
	count := min(max(w*h/60000, 6), 28)
	big := max(w, h)
	for k := 0; k < count; k++ {
		r := min(max(big/10+rnd(big/8+1), 40), 240)
		cx, cy := rnd(w), rnd(h)
		for y := max(cy-r, 0); y < min(cy+r, h); y++ {
			dy := y - cy
			for x := max(cx-r, 0); x < min(cx+r, w); x++ {
				dx := x - cx
				d2 := dx*dx + dy*dy
				if d2 >= r*r {
					continue
				}
				f := 1 - float64(d2)/float64(r*r) // 1 in the middle, 0 at the edge: a soft edge
				wgt := uint32(f * f * 150)        // at most 150/255 of the blob colour
				i := (y*w + x) * 4
				mix := func(c0, c1 uint8) uint32 { return (uint32(c0)*(255-wgt) + uint32(c1)*wgt) / 255 }
				// the alpha is kept: the curtain stays as opaque as the owner chose
				dst[i], dst[i+1], dst[i+2] = byte(mix(base[2], blob[2])*a/255), byte(mix(base[1], blob[1])*a/255), byte(mix(base[0], blob[0])*a/255)
			}
		}
	}
}
