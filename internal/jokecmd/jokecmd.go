// Package jokecmd is /jokes (PRD Fase 14b): the owner picks the mode of the
// daily joke and can ask for one sample. The only thing stored is the setting
// jokes.mode (done by the jokes package); a sample passes through memory to
// Telegram and is not kept.
package jokecmd

import (
	"context"
	"strings"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/jokes"
)

// Callback data of the mode buttons: "jk:<mode>" (well under 64 bytes).
const callbackPrefix = "jk:"

// Usage is the text for an unknown argument.
const Usage = "Pakai: /jokes [mati|teks|gambar|campur|tes]"

// Service is /jokes.
type Service struct {
	Jokes *jokes.Service
	// Pick returns a number in [0, n); nil uses math/rand.
	Pick func(n int) int
}

var labels = map[string]string{
	jokes.ModeOff:   "🚫 Mati",
	jokes.ModeText:  "💬 Teks",
	jokes.ModePhoto: "🖼 Gambar",
	jokes.ModeMix:   "🎲 Campur",
}

var descriptions = map[string]string{
	jokes.ModeOff:   "mati: tidak ada candaan",
	jokes.ModeText:  "teks: satu candaan teks di sapaan pagi dan kadang saat karakter diklik",
	jokes.ModePhoto: "gambar: candaan berupa gambar (dari situs lain; isinya tidak dikurasi)",
	jokes.ModeMix:   "campur: kadang teks, kadang gambar (gambar dari situs lain; isinya tidak dikurasi)",
}

func keyboard(current string) [][]bot.Button {
	row := make([]bot.Button, 0, len(jokes.Modes))
	for _, m := range jokes.Modes {
		text := labels[m]
		if m == current {
			text = "• " + text
		}
		row = append(row, bot.Button{Text: text, Data: callbackPrefix + m})
	}
	return [][]bot.Button{row[:2], row[2:]}
}

func (s *Service) status(ctx context.Context, lead string) bot.Reply {
	mode := s.Jokes.Mode(ctx)
	text := "Candaan harian: " + descriptions[mode] + "."
	if lead != "" {
		text = lead + "\n" + text
	}
	text += "\nTunas tidak menyimpan isi candaan sama sekali. /jokes tes mengirim satu contoh ke sini."
	return bot.Reply{Text: text, Rows: keyboard(mode)}
}

// Command handles /jokes <args> from Telegram.
func (s *Service) Command(ctx context.Context, args string) bot.Reply {
	arg := strings.ToLower(strings.TrimSpace(args))
	switch {
	case arg == "":
		return s.status(ctx, "")
	case arg == "tes":
		return s.sample(ctx)
	case jokes.ValidMode(arg):
		return s.set(ctx, arg)
	}
	return bot.Reply{Text: Usage}
}

func (s *Service) set(ctx context.Context, mode string) bot.Reply {
	if err := s.Jokes.SetMode(ctx, mode); err != nil {
		return bot.Reply{Text: "Maaf, ada gangguan di server. Coba lagi sebentar."}
	}
	return s.status(ctx, "Mode candaan diubah.")
}

// sample sends one joke, or a default sentence when the source fails (never an error).
func (s *Service) sample(ctx context.Context) bot.Reply {
	res, ok := s.Jokes.Sample(ctx, s.Pick)
	if !ok {
		return bot.Reply{Text: "Candaan sedang mati. Nyalakan dengan /jokes teks."}
	}
	if res.Kind == jokes.KindPhoto && len(res.Image.Data) > 0 {
		return bot.Reply{Photo: res.Image.Data, Text: "Candaan gambar"}
	}
	return bot.Reply{Text: res.Text}
}

// Callback handles the mode buttons (ok=false: not a joke button).
func (s *Service) Callback(ctx context.Context, data string) (bot.Reply, bool) {
	mode, ok := strings.CutPrefix(data, callbackPrefix)
	if !ok {
		return bot.Reply{}, false
	}
	if !jokes.ValidMode(mode) {
		return bot.Reply{Toast: "Mode tidak dikenal.", Keep: true}, true
	}
	r := s.set(ctx, mode)
	r.Toast = "Mode " + mode
	return r, true
}

// Text is /jokes from the laptop's bubble: plain text, no buttons. A sample
// goes to Telegram only (the bubble has its own joke).
func (s *Service) Text(ctx context.Context, args string) string {
	arg := strings.ToLower(strings.TrimSpace(args))
	switch {
	case arg == "":
		return "Candaan harian: " + descriptions[s.Jokes.Mode(ctx)] + "."
	case arg == "tes":
		return "Untuk /jokes tes, pakai Telegram."
	case jokes.ValidMode(arg):
		if err := s.Jokes.SetMode(ctx, arg); err != nil {
			return "Maaf, ada gangguan di server. Coba lagi sebentar."
		}
		return "Mode candaan: " + descriptions[arg] + "."
	}
	return Usage
}
