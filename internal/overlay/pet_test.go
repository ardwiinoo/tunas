package overlay

import (
	"crypto/sha256"
	"image"
	"image/color"
	xdraw "image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
	"github.com/ardwiinoo/tunas/modes"
)

func petScene() Scene {
	return ComputeScene("bottom-right", "", func(s string) float64 { return float64(len(s)) * 7 })
}

func drawChar(f forms.Form, a Anim) (*Canvas, [32]byte) {
	c := NewCanvas(WindowW, WindowH)
	Procedural{}.DrawCharacter(c, f, petScene().Char, a, 1)
	return c, sha256.Sum256(c.Img.Pix)
}

func TestSixStagesLookDifferentAndTheDefaultIsTunas(t *testing.T) {
	seen := map[[32]byte]int{}
	for stage := StageSeed; stage <= StageFlowering; stage++ {
		_, h := drawChar(forms.Biasa, Anim{T: 10, Stage: stage})
		if prev, dup := seen[h]; dup {
			t.Errorf("stage %d looks the same as stage %d", stage, prev)
		}
		seen[h] = stage
	}
	_, plain := drawChar(forms.Biasa, Anim{T: 10})
	_, three := drawChar(forms.Biasa, Anim{T: 10, Stage: StageTunas})
	if plain != three {
		t.Fatal("stage 3 is the character as it was before the game; stage 0 (game off) must look the same")
	}
	_, odd := drawChar(forms.Biasa, Anim{T: 10, Stage: 99})
	if odd != plain {
		t.Fatal("an unknown stage must fall back to the plain look")
	}
}

func TestStagesStayInsideTheirSpace(t *testing.T) {
	sc := petScene()
	for stage := StageSeed; stage <= StageFlowering; stage++ {
		for _, f := range []forms.Form{forms.Biasa, forms.Haus, forms.Senang, forms.Fokus} {
			c, _ := drawChar(f, Anim{T: 3, Stage: stage})
			top, bottom := WindowH, 0
			b := c.Img.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					if _, _, _, a := c.Img.At(x, y).RGBA(); a > 0 {
						top, bottom = min(top, y), max(bottom, y)
					}
				}
			}
			if bottom == 0 {
				t.Errorf("stage %d %v: nothing drawn", stage, f)
				continue
			}
			if float64(top) < sc.Char.Y-40 { // the crown and flower may rise a little above the box, not into the bubble above it
				t.Errorf("stage %d %v: drawn up to y=%d, box starts at %v", stage, f, top, sc.Char.Y)
			}
			if float64(bottom) > sc.Char.Y+sc.Char.H+2 {
				t.Errorf("stage %d %v: drawn down to y=%d, box ends at %v", stage, f, bottom, sc.Char.Y+sc.Char.H)
			}
		}
	}
}

func TestThirstyFormLooksWilted(t *testing.T) {
	_, biasa := drawChar(forms.Biasa, Anim{T: 10})
	_, haus := drawChar(forms.Haus, Anim{T: 10})
	_, sedih := drawChar(forms.Sedih, Anim{T: 10})
	if haus == biasa {
		t.Fatal("thirsty looks like normal")
	}
	if haus == sedih {
		t.Fatal("thirsty looks exactly like sad: the leaf must hang differently")
	}
	if leafWilt(0) < 1 || leafWilt(0) > 1.5 {
		t.Fatalf("the wilted leaf angle %v", leafWilt(0))
	}
	for stage := StageSeed; stage <= StageFlowering; stage++ {
		_, h := drawChar(forms.Haus, Anim{T: 10, Stage: stage})
		_, b := drawChar(forms.Biasa, Anim{T: 10, Stage: stage})
		if stage != StageSeed && h == b {
			t.Errorf("stage %d: thirsty looks the same as normal", stage)
		}
	}
}

func TestWateringAnimationDrawsTheCanAndTheDrops(t *testing.T) {
	_, none := drawChar(forms.Biasa, Anim{T: 10, Stage: StageTunas})
	for _, p := range []float64{0, 0.03, 0.92, 0.97, 1} {
		if _, h := drawChar(forms.Biasa, Anim{T: 10, Stage: StageTunas, Water: p}); h != none {
			t.Errorf("p=%v draws something outside the animation", p)
		}
	}
	hashes := map[[32]byte]float64{}
	for _, p := range []float64{0.1, 0.25, 0.45, 0.6, 0.75, 0.85} {
		_, h := drawChar(forms.Biasa, Anim{T: 10, Stage: StageTunas, Water: p})
		if h == none {
			t.Errorf("p=%v draws nothing", p)
		}
		if prev, dup := hashes[h]; dup {
			t.Errorf("p=%v looks the same as p=%v: the animation does not move", p, prev)
		}
		hashes[h] = p
	}
	// drops are blue: count them while pouring (and not before the pour starts)
	blue := func(p float64) int {
		c, _ := drawChar(forms.Biasa, Anim{T: 10, Stage: StageTunas, Water: p})
		n := 0
		b := c.Img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if c.Img.At(x, y) == ColWater {
					n++
				}
			}
		}
		return n
	}
	if blue(0.1) != 0 || blue(0.6) == 0 || blue(0.85) != 0 {
		t.Fatalf("drops: before the pour %d, during %d, after %d", blue(0.1), blue(0.6), blue(0.85))
	}
	// it works on the seed and on the other side of the window too
	for stage := StageSeed; stage <= StageFlowering; stage++ {
		if _, h := drawChar(forms.Biasa, Anim{T: 10, Stage: stage, Water: 0.5}); h == [32]byte{} {
			t.Fatal("empty")
		}
	}
	if canSide(Rect{X: 0, W: CharW}) != 1 || canSide(Rect{X: WindowW - CharW, W: CharW}) != -1 {
		t.Fatal("the can must come from the side with room")
	}
}

func TestWaterPoseFollowsTheAnimation(t *testing.T) {
	p := &Presenter{Form: forms.Haus}
	p.StartWater(tNow)
	if !p.Watering(tNow) || !p.Watering(tNow.Add(WaterFor-time.Millisecond)) || p.Watering(tNow.Add(WaterFor)) {
		t.Fatal("the animation window")
	}
	l, ok := p.Look(tNow.Add(WaterFor/10)), true
	if !ok || l.Water <= 0 || l.Form != forms.Haus {
		t.Fatalf("early look = %+v", l)
	}
	if l := p.Look(tNow.Add(WaterFor * 6 / 10)); l.Form != forms.Biasa || l.Water < 0.5 {
		t.Fatalf("the leaf is still wilted after the pour: %+v", l)
	}
	end := p.Look(tNow.Add(WaterFor - HopFor/2))
	if end.Form != forms.Senang || end.Hop <= 0 {
		t.Fatalf("no happy hop at the end: %+v", end)
	}
	if after := p.Look(tNow.Add(WaterFor + time.Second)); after.Water != 0 || after.Form != forms.Haus {
		t.Fatalf("after the animation: %+v", after)
	}
	// static characters skip it
	q := &Presenter{NoAnimations: true}
	q.StartWater(tNow)
	if q.Watering(tNow) {
		t.Fatal("watering animation with animations off")
	}
	// the stage
	p.SetStage(5)
	p.SetStage(9)
	if p.Stage != 0 {
		t.Fatalf("a bad stage was kept: %d", p.Stage)
	}
	p.SetStage(6)
	if p.Stage != 6 {
		t.Fatal("stage not set")
	}
}

func TestSiramWorksWithoutASlash(t *testing.T) {
	for _, in := range []string{"siram", "Siram", "/siram", "  siram "} {
		if name, args, ok := SlashCommand(in); !ok || name != "siram" || args != "" {
			t.Errorf("%q = %q %q %v", in, name, args, ok)
		}
	}
	for _, in := range []string{"siram tanaman", "tolong siram", "siramkan"} {
		if name, _, ok := SlashCommand(in); ok {
			t.Errorf("%q was taken as %q", in, name)
		}
	}
}

func TestThirstAndLevelUpTextsHaveGlyphs(t *testing.T) {
	face, err := NewFace(14)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := modes.Load()
	if err != nil {
		t.Fatal(err)
	}
	h := ms["haus"].Lines
	if len(h["haus"]) < 4 || len(h["naik"]) < 4 {
		t.Fatalf("modes/haus.yaml needs at least 4 lines of each kind: %d, %d", len(h["haus"]), len(h["naik"]))
	}
	for _, l := range h["naik"] {
		if !strings.Contains(l, "{name}") {
			t.Errorf("%q has no {name}", l)
		}
	}
	for _, name := range []string{"Biji", "Kecambah", "Tunas", "Semai", "Pohon kecil", "Berbunga"} {
		for _, l := range h["naik"] {
			for _, r := range strings.ReplaceAll(l, "{name}", name) {
				if _, ok := face.GlyphAdvance(r); !ok {
					t.Errorf("font has no glyph for %q in %q", r, l)
				}
			}
		}
	}
	for _, l := range h["haus"] {
		for _, r := range l {
			if _, ok := face.GlyphAdvance(r); !ok {
				t.Errorf("font has no glyph for %q in %q", r, l)
			}
		}
	}
}

func TestWaterItemInTheMenusOnlyWhileTheGameIsOn(t *testing.T) {
	has := func(items []MenuItem) bool {
		for _, it := range items {
			if it.ID == CmdWater && it.Text == "Siram" {
				return true
			}
		}
		return false
	}
	if has(QuickMenu(MenuInfo{})) || has(TrayMenu(MenuInfo{Status: "Tunas"})) {
		t.Fatal("Siram offered with the game off")
	}
	if !has(QuickMenu(MenuInfo{GameOn: true})) || !has(TrayMenu(MenuInfo{Status: "Tunas", GameOn: true})) {
		t.Fatal("Siram missing with the game on")
	}
}

// With TUNAS_RENDER_DIR set, the stages, the thirsty form and the watering are
// written as one PNG strip for a look by eye (nothing is asserted).
func TestDumpStagesForReview(t *testing.T) {
	dir := os.Getenv("TUNAS_RENDER_DIR")
	if dir == "" {
		t.Skip("TUNAS_RENDER_DIR not set")
	}
	cells := []Anim{
		{T: 3, Stage: 1}, {T: 3, Stage: 2}, {T: 3, Stage: 3}, {T: 3, Stage: 4}, {T: 3, Stage: 5}, {T: 3, Stage: 6},
	}
	forms3 := []forms.Form{forms.Biasa, forms.Biasa, forms.Biasa, forms.Biasa, forms.Biasa, forms.Biasa}
	cells = append(cells, Anim{T: 3, Stage: 3}, Anim{T: 3, Stage: 4}, Anim{T: 3, Stage: 3, Water: 0.2}, Anim{T: 3, Stage: 3, Water: 0.6}, Anim{T: 3, Stage: 6, Water: 0.6})
	forms3 = append(forms3, forms.Haus, forms.Haus, forms.Biasa, forms.Biasa, forms.Biasa)
	w, h := 160, 140
	strip := image.NewRGBA(image.Rect(0, 0, w*6, h*2))
	xdraw.Draw(strip, strip.Bounds(), &image.Uniform{C: color.RGBA{0xE8, 0xEC, 0xE0, 0xFF}}, image.Point{}, xdraw.Src)
	for i, a := range cells {
		c, _ := drawChar(forms3[i], a)
		cell := image.Rect((i%6)*w, (i/6)*h, (i%6+1)*w, (i/6+1)*h)
		src := image.Rect(int(petScene().Char.X)-36, int(petScene().Char.Y)-30, int(petScene().Char.X)-36+w, int(petScene().Char.Y)-30+h)
		xdraw.Draw(strip, cell, c.Img, src.Min, xdraw.Over)
	}
	f, err := os.Create(filepath.Join(dir, "pet-stages.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, strip); err != nil {
		t.Fatal(err)
	}
}
