package overlay

import (
	"strings"
	"testing"

	"github.com/ardwiinoo/tunas/modes"
)

func TestBatteryTextsHaveGlyphs(t *testing.T) {
	face, err := NewFace(14)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := modes.Load()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ls := range ms["baterai"].Lines {
		for _, l := range ls {
			n++
			for _, r := range strings.ReplaceAll(l, "{n}", "20") {
				if _, ok := face.GlyphAdvance(r); !ok {
					t.Errorf("font has no glyph for %q in %q", r, l)
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("modes/baterai.yaml has no lines")
	}
}
