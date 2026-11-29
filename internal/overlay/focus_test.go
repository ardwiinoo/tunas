package overlay

import (
	"image/color"
	"testing"
)

func TestFocusPhrasesWorkWithoutASlash(t *testing.T) {
	for in, want := range map[string][2]string{
		"fokus":            {"fokus", ""},
		"Fokus":            {"fokus", ""},
		"fokus 25":         {"fokus", "25"},
		"fokus   50":       {"fokus", "50"},
		"fokus 25 menit":   {"fokus", "25 menit"},
		"fokus 25m":        {"fokus", "25m"},
		"fokus batal":      {"fokus", "batal"},
		"FOKUS STOP":       {"fokus", "stop"},
		"/fokus 40":        {"fokus", "40"},
		"/fokus batal":     {"fokus", "batal"},
		"  fokus 30  ":     {"fokus", "30"},
		"/lembur 19:00-20": {"lembur", "19:00-20"},
	} {
		name, args, ok := SlashCommand(in)
		if !ok || name != want[0] || args != want[1] {
			t.Errorf("%q = %q %q %v, want %q %q", in, name, args, ok, want[0], want[1])
		}
	}
	// ordinary chat that starts with the word is not a command
	for _, in := range []string{"fokus kerja dulu ya", "fokus 25 menit lagi aja", "fokusnya gimana", "tolong fokus 25", "fokus 1234", "fokus -5"} {
		if name, _, ok := SlashCommand(in); ok {
			t.Errorf("%q was taken as the command %q", in, name)
		}
	}
}

func TestFocusMenuItems(t *testing.T) {
	has := func(items []MenuItem, id int) bool {
		for _, it := range items {
			if it.ID == id {
				return true
			}
		}
		return false
	}
	idle := QuickMenu(MenuInfo{FocusAvailable: true})
	if !has(idle, CmdFocus) || has(idle, CmdFocusCancel) {
		t.Fatalf("idle quick menu = %v", texts(idle))
	}
	running := QuickMenu(MenuInfo{FocusAvailable: true, FocusRunning: true})
	if !has(running, CmdFocus) || !has(running, CmdFocusCancel) {
		t.Fatalf("running quick menu = %v", texts(running))
	}
	tray := TrayMenu(MenuInfo{Status: "Tunas", FocusAvailable: true, FocusRunning: true})
	if !has(tray, CmdFocus) || !has(tray, CmdFocusCancel) {
		t.Fatalf("tray menu = %v", texts(tray))
	}
}

func TestProgressBarIsDrawnInsideTheCharacterBox(t *testing.T) {
	const s = 1.0
	char := Rect{X: 100, Y: 100, W: CharW, H: CharH}
	alpha := func(c *Canvas) (n int, minX, maxX int) {
		minX, maxX = 1<<30, -1
		b := c.Img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if _, _, _, a := c.Img.At(x, y).RGBA(); a > 0 {
					n++
					minX, maxX = min(minX, x), max(maxX, x)
				}
			}
		}
		return
	}
	c := NewCanvas(WindowW, WindowH)
	DrawProgress(c, char, 0.0001, s)
	trackOnly, _, _ := alpha(c)
	if trackOnly == 0 {
		t.Fatal("nothing drawn: the track is missing")
	}
	half := NewCanvas(WindowW, WindowH)
	DrawProgress(half, char, 0.5, s)
	full := NewCanvas(WindowW, WindowH)
	DrawProgress(full, char, 1, s)
	nh, _, _ := alpha(half)
	nf, minX, maxX := alpha(full)
	if nh != nf || nf != trackOnly {
		t.Fatalf("the bar must sit on its track: track %d, half %d, full %d pixels", trackOnly, nh, nf)
	}
	if float64(minX) < char.X || float64(maxX) >= char.X+char.W {
		t.Fatalf("bar spans x %d..%d, outside the character box %v..%v", minX, maxX, char.X, char.X+char.W)
	}
	// more progress means more of the bar in the solid colour
	solid := func(cv *Canvas) int {
		n := 0
		b := cv.Img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if cv.Img.At(x, y) == (color.RGBA{ColLeaf.R, ColLeaf.G, ColLeaf.B, 255}) {
					n++
				}
			}
		}
		return n
	}
	if !(solid(c) < solid(half) && solid(half) < solid(full)) {
		t.Fatalf("progress does not show: %d < %d < %d", solid(c), solid(half), solid(full))
	}
	// the bar goes into the window rect (nothing outside it)
	if float64(WindowH) < char.Y+char.H {
		t.Fatal("test geometry")
	}
}
