package overlay

import (
	"testing"
	"time"
)

// The cost of drawing the curtain once, for the sizes of a real window. While a window is
// being resized the curtain is redrawn at every new size (as it was until Fase 21c).
func TestFrostCostPerSize(t *testing.T) {
	for _, sz := range [][2]int{{900, 600}, {1400, 900}, {1920, 1032}, {2560, 1400}} {
		buf := make([]byte, sz[0]*sz[1]*4)
		start := time.Now()
		const n = 5
		for i := 0; i < n; i++ {
			RenderFrost(buf, sz[0], sz[1], true, 0.94)
		}
		t.Logf("%dx%d: %v per drawing", sz[0], sz[1], (time.Since(start) / n).Round(100*time.Microsecond))
	}
}
