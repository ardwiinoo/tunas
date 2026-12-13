package overlay

import (
	"os"
	"sort"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/music"
)

func pct(d []time.Duration, p float64) time.Duration {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[int(float64(len(d)-1)*p)]
}

// TestMusicCardTiming measures, for the owner's report "typing in the search box lags", the time of a
// whole drawing of the card and of its parts (set TUNAS_TIMING=1). It changes nothing.
func TestMusicCardTiming(t *testing.T) {
	if testing.Short() || envOff("TUNAS_TIMING") {
		t.Skip("set TUNAS_TIMING=1")
	}
	for _, s := range []float64{1, 1.5} {
		f, _ := NewFace(testFontPx * s)
		f1, _ := NewFace(testFontPx)
		w, h := MusicNeed()
		cv := NewCanvas(int(float64(w)*s), int(float64(h)*s))
		card := NewMusicCard()
		card.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Memutar}), HasTrack: true, Title: "Judul", Artist: "Artis", Dur: 200 * time.Second,
			Volume: 50, Queue: rows(7)})
		card.SetResults(rows(5), "")
		m := Measurer(f1)
		var all, typ []time.Duration
		for i := 0; i < 60; i++ {
			t0 := time.Now()
			card.Type([]rune("a"))
			DrawMusic(cv, card, nil, f, m, s, time.Unix(100, 0))
			typ = append(typ, time.Since(t0))
			t1 := time.Now()
			DrawMusic(cv, card, nil, f, m, s, time.Unix(100, 0))
			all = append(all, time.Since(t1))
		}
		t.Logf("scale %.1f: card %dx%d px; keystroke->drawn p50=%v p95=%v", s, cv.Img.Bounds().Dx(), cv.Img.Bounds().Dy(), pct(typ, .5), pct(typ, .95))
		// parts
		part := func(name string, fn func()) {
			var d []time.Duration
			for i := 0; i < 40; i++ {
				t0 := time.Now()
				fn()
				d = append(d, time.Since(t0))
			}
			t.Logf("   %-22s p50=%v p95=%v", name, pct(d, .5), pct(d, .95))
		}
		l := card.Layout()
		fl := func(v float64) float32 { return float32(v * s) }
		part("clear", func() { cv.Clear() })
		part("background fill+stroke", func() {
			bg := roundRectPath(fl(8), fl(8), fl(MuW), fl(MuH), fl(BubbleRadius))
			cv.Fill(bg, ColBubble)
			cv.Stroke(bg, fl(1.5), muInk)
		})
		part("one icon (play)", func() { iconPlay(cv, fl(l.Toggle.X), fl(l.Toggle.Y), fl(l.Toggle.W), fl(l.Toggle.H), s, muInk) })
		part("one stroke icon (close)", func() {
			iconClose(cv, fl(l.CloseBtn.X), fl(l.CloseBtn.Y), fl(l.CloseBtn.W), fl(l.CloseBtn.H), s, muInk)
		})
		part("text row", func() { text(cv, f, s, "Kopi Senja Penyanyi", 20, 100, muInk) })
		part("bars (pixel fill)", func() { DrawMusicBar(cv.Img, card, s, time.Unix(100, 0)) })
	}
}

func envOff(k string) bool { return os.Getenv(k) == "" }
