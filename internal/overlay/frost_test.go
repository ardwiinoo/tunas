package overlay

import "testing"

func TestFrostIsNearlyOpaqueEverywhere(t *testing.T) {
	for _, dark := range []bool{true, false} {
		for _, sz := range [][2]int{{120, 80}, {640, 400}, {1200, 770}, {333, 701}} {
			w, h := sz[0], sz[1]
			buf := make([]byte, w*h*4)
			RenderFrost(buf, w, h, dark, 0.94)
			want := byte(240) // 0.94 * 255 rounded
			for i := 3; i < len(buf); i += 4 {
				if buf[i] != want {
					t.Fatalf("%dx%d dark=%v: alpha %d at pixel %d, want %d", w, h, dark, buf[i], i/4, want)
				}
			}
			// premultiplied: no channel above its alpha
			for i := 0; i < len(buf); i += 4 {
				if buf[i] > buf[i+3] || buf[i+1] > buf[i+3] || buf[i+2] > buf[i+3] {
					t.Fatalf("not premultiplied at %d", i/4)
				}
			}
		}
	}
}

func TestFrostIsStableAndHasBlobs(t *testing.T) {
	a, b := make([]byte, 400*300*4), make([]byte, 400*300*4)
	RenderFrost(a, 400, 300, true, 0.9)
	RenderFrost(b, 400, 300, true, 0.9)
	if string(a) != string(b) {
		t.Fatal("the same size gave another picture")
	}
	first := a[:4]
	var differ bool
	for i := 0; i < len(a); i += 4 {
		if string(a[i:i+4]) != string(first) {
			differ = true
			break
		}
	}
	if !differ {
		t.Fatal("no blobs: a flat colour")
	}
	// a stronger curtain is more opaque
	RenderFrost(b, 400, 300, true, 0.99)
	if b[3] <= a[3] {
		t.Fatal("strength does not change the opacity")
	}
}

func TestFrostIgnoresBadSizes(t *testing.T) {
	RenderFrost(nil, 10, 10, true, 0.9)
	RenderFrost(make([]byte, 4), 10, 10, true, 0.9)
	RenderFrost(make([]byte, 4), 0, 0, true, 0.9)
}

func TestFrostDoesNotAllocate(t *testing.T) {
	buf := make([]byte, 800*500*4)
	if n := testing.AllocsPerRun(5, func() { RenderFrost(buf, 800, 500, false, 0.94) }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
}
