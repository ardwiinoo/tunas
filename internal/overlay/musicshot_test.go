package overlay

import (
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/music"
)

// TestMusicCardScreenshot writes the card to a PNG (set TUNAS_SHOT=dir) to look at it.
func TestMusicCardScreenshot(t *testing.T) {
	dir := os.Getenv("TUNAS_SHOT")
	if dir == "" {
		t.Skip("set TUNAS_SHOT=<dir> to write PNG files")
	}
	for _, s := range []float64{1, 2} {
		f, _ := NewFace(testFontPx * s)
		f1, _ := NewFace(testFontPx)
		w, h := MusicNeed()
		cv := NewCanvas(int(float64(w)*s), int(float64(h)*s))
		card := NewMusicCard()
		card.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Memutar}), HasTrack: true, Title: "Judul lagu yang cukup panjang sampai harus dipotong di sini",
			Artist: "Nama Artis", Pos: 41 * time.Second, Dur: 213 * time.Second, At: time.Unix(100, 0), Volume: 60, Modes: true, Shuffle: true, Repeat: music.RepeatTrack,
			Queue: []MusicRow{{Title: "Lagu Berikut Satu", Artist: "Artis A", URI: ""}, {Title: "Dua", Artist: "B", URI: "", Locked: true}, {Title: "Tiga", Artist: "C", URI: "", FromSpotify: true}, {Title: "Empat", Artist: "D", URI: ""}, {Title: "Lima", Artist: "E", URI: ""}, {Title: "Enam", Artist: "F", URI: ""}, {Title: "Tujuh", Artist: "G", URI: ""}}})
		card.Type([]rune("kopi senja"))
		card.SetResults([]MusicRow{{Title: "Kopi Senja", Artist: "Penyanyi", URI: ""}, {Title: "Senja di Kota", Artist: "Band", URI: ""}, {Title: "Kopi", Artist: "Lain", URI: ""}}, "")
		card.Key(MuDown)
		card.ShowUndo()
		card.q.hover = 1
		DrawMusic(cv, card, nil, f, Measurer(f1), s, time.Unix(100, 0))
		out, _ := os.Create(dir + "/card" + map[float64]string{1: "1", 2: "2"}[s] + ".png")
		_ = png.Encode(out, cv.Img)
		out.Close()
	}
}
