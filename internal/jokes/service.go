package jokes

import (
	"context"
	"errors"
	"math/rand/v2"
)

// jokesDefault is what Tunas says when the source fails (a timeout, a bad
// status, a broken answer, a bad picture): short, neutral sentences about
// puns, coffee, work and code. The owner never sees an error message.
var jokesDefault = []string{
	"Kenapa komputer nggak pernah kedinginan? Karena banyak Windows-nya.",
	"Kopi itu bukan minuman, itu bahan bakar kompilasi.",
	"Tidur itu mirip commit: kalau ditunda, numpuk.",
	"Bug itu bukan salah kamu. Cuma belum ketemu siapa yang salah.",
	"Debug itu seperti detektif, tapi pelakunya kamu juga.",
	"Kalau kode jalan di laptopku, berarti laptopku perlu dijual bersama kodenya.",
	"Rapat yang bisa jadi email itu seperti sinyal yang bisa jadi tetangga: sama-sama bikin capek.",
	"Satu kopi lagi, baru aku janji fokus. Mungkin.",
	"Tunas kecil juga butuh air, kamu juga butuh minum.",
	"Kerjaan itu seperti WiFi: makin dibutuhkan, makin lemot.",
	"Tab browser kamu banyak? Tenang, aku juga punya banyak daun.",
	"Naskah rapi itu mitos. Naskah yang jalan itu kenyataan.",
	"Hari Senin itu cuma Minggu yang sedang menyamar.",
	"Kalau gagal, ulangi. Kalau gagal lagi, ganti nama variabelnya.",
	"Ctrl+S itu bentuk cinta paling sederhana.",
	"Komentar kode itu surat untuk diri sendiri di masa depan yang pelupa.",
	"Es teh manis itu solusi untuk hampir semua masalah, kecuali yang ada di production.",
	"Jangan lupa istirahat. Layar tidak akan kabur kok.",
	"Deadline itu seperti hujan: datangnya tiba-tiba, basahnya lama.",
	"Satu tarikan napas dulu, baru lanjut ngoding.",
	"Kenapa programmer suka gelap? Karena mode gelap itu hemat mata dan hemat harga diri.",
	"Rebahan itu bukan malas, itu mode hemat daya.",
	"Roti tawar itu punya hidup yang berat: selalu dipanggang.",
	"Print dulu, mikir belakangan. Itulah debugging.",
	"Kalau kamu lelah, tunas juga pernah tumbuh pelan-pelan.",
}

// Default returns a default sentence; n picks it (use rand.IntN).
func Default(n func(int) int) string {
	if n == nil {
		n = rand.IntN
	}
	return jokesDefault[n(len(jokesDefault))]
}

// Defaults returns a copy of the default sentences (for tests and checks).
func Defaults() []string { return append([]string(nil), jokesDefault...) }

var errInvalidMode = errors.New("unknown joke mode")

// Settings is the part of the database the service needs: the setting
// jokes.mode, and nothing else.
type Settings interface {
	GetSetting(ctx context.Context, key string, dst any) (bool, error)
	SetSetting(ctx context.Context, key string, value any) error
}

// Service gives jokes under the mode the owner chose.
type Service struct {
	Source   Source
	Settings Settings
}

// Mode is the current mode (the default when none is set or the setting is unreadable).
func (s *Service) Mode(ctx context.Context) string {
	var m string
	if ok, err := s.Settings.GetSetting(ctx, ModeKey, &m); err != nil || !ok || !ValidMode(m) {
		return DefaultMode
	}
	return m
}

// SetMode stores the mode: the only write jokes ever make.
func (s *Service) SetMode(ctx context.Context, mode string) error {
	if !ValidMode(mode) {
		return errInvalidMode
	}
	return s.Settings.SetSetting(ctx, ModeKey, mode)
}

// Result is one joke: a sentence or a picture.
type Result struct {
	Kind  string // KindText or KindPhoto
	Text  string
	Image Image
}

// Joke fetches a joke of the given kind when the mode allows it. ok is false
// when it does not (the mode is off, or a picture was not chosen) or the source
// failed: the caller then shows a default sentence, with no error to anybody.
func (s *Service) Joke(ctx context.Context, kind string) (Result, bool) {
	if !AllowsKind(s.Mode(ctx), kind) {
		return Result{}, false
	}
	switch kind {
	case KindText:
		text, outcome := s.Source.Text(ctx)
		return Result{Kind: KindText, Text: text}, outcome == OK
	case KindPhoto:
		img, outcome := s.Source.Image(ctx)
		return Result{Kind: KindPhoto, Image: img}, outcome == OK
	}
	return Result{}, false
}

// Sample is a joke for /jokes tes: the mode picks the kind (a mix picks one at
// random); a failure gives a default sentence. A picture only comes when the
// mode is gambar or campur. In mode mati there is no joke at all.
func (s *Service) Sample(ctx context.Context, n func(int) int) (Result, bool) {
	if n == nil {
		n = rand.IntN
	}
	mode := s.Mode(ctx)
	kind := KindText
	switch mode {
	case ModeOff:
		return Result{}, false
	case ModePhoto:
		kind = KindPhoto
	case ModeMix:
		if n(2) == 1 {
			kind = KindPhoto
		}
	}
	if r, ok := s.Joke(ctx, kind); ok {
		return r, true
	}
	return Result{Kind: KindText, Text: Default(n)}, true
}
