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

// TestNoticeCardScreenshot writes the two notice boxes (set TUNAS_SHOT=dir).
func TestNoticeCardScreenshot(t *testing.T) {
	dir := os.Getenv("TUNAS_SHOT")
	if dir == "" {
		t.Skip("set TUNAS_SHOT=<dir> to write PNG files")
	}
	f, _ := NewFace(testFontPx)
	for name, snap := range map[string]MusicSnap{"taken": {Taken: true}, "silent": {Silent: true, GaveUp: true}} {
		w, h := MusicNeed()
		cv := NewCanvas(w, h)
		card := NewMusicCard()
		snap.Conn, snap.Volume = music.ConnLine(music.Status{State: music.Memutar}), 60
		card.Update(snap)
		DrawMusic(cv, card, nil, f, Measurer(f), 1, time.Unix(100, 0))
		out, _ := os.Create(dir + "/notice-" + name + ".png")
		_ = png.Encode(out, cv.Img)
		out.Close()
	}
}

// The words of a notice are wrapped, not cut: they must fit the box in two lines.
func TestNoticeWordsFitTheBoxInTwoLines(t *testing.T) {
	f, _ := NewFace(testFontPx)
	m := Measurer(f)
	l := NewMusicCard().Layout()
	for _, body := range []string{muTxtTaken1 + " " + muTxtTaken2, muTxtSilentHint} {
		if n := len(Wrap(body, l.Alert.W-24, m)); n > 2 {
			t.Errorf("%q needs %d lines", body, n)
		}
	}
	for _, head := range []string{muTxtTakenHead, muTxtSilent} {
		if m(head) > l.NoticeBtn.X-l.Alert.X-40 {
			t.Errorf("%q is too wide beside the button", head)
		}
	}
	if m(muTxtReclaim) > l.NoticeBtn.W-10 || m(muTxtReconnect) > l.NoticeBtn.W-10 {
		t.Error("a button label would be cut")
	}
}
