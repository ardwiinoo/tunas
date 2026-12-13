package music

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The music module only reads what the official Web API says. These ways are forbidden (Fase 22):
// no window titles, no screen-capture exclusion, no unofficial player, no audio capture.
func TestNoForbiddenWays(t *testing.T) {
	banned := []string{"getwindowtext", "setwindowdisplayaffinity", "librespot", "mediarecorder", "capturestream", "youtube"}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		low := strings.ToLower(string(b))
		for _, w := range banned {
			if strings.Contains(low, w) {
				t.Errorf("%s mentions %q", f, w)
			}
		}
	}
}
