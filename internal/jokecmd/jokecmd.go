// Package jokecmd is /jokes (PRD Fase 14b): the owner picks the mode of the
// daily joke and can ask for one sample. The only thing stored is the setting
// jokes.mode (done by the jokes package); a sample passes through memory to
// Telegram and is not kept.
package jokecmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/jokes"
)

// Callback data of the mode buttons: "jk:<mode>" (well under 64 bytes).
const callbackPrefix = "jk:"

// Usage is the text for an unknown argument.
const Usage = "Pakai: /jokes [mati|teks|gambar|campur|tes]\n" +
	"/jokes lama cepat|normal|lama (lama tampil)\n" +
	"/jokes pagi nyala|mati (candaan setelah sapaan pagi)\n" +
	"/jokes jam 10:30 15:00 (sampai 3 jam) atau /jokes jam mati\n" +
	"/jokes klik 0..100 (satu candaan tiap N klik; 0 = tidak ada)\n" +
	"/jokes batas 1..50 (candaan per hari)"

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

var showLabels = map[string]string{
	jokes.ShowFast:   "🐇 Cepat",
	jokes.ShowNormal: "🙂 Normal",
	jokes.ShowSlow:   "🐢 Lama",
}

func keyboard(current, show string) [][]bot.Button {
	row := make([]bot.Button, 0, len(jokes.Modes))
	for _, m := range jokes.Modes {
		text := labels[m]
		if m == current {
			text = "• " + text
		}
		row = append(row, bot.Button{Text: text, Data: callbackPrefix + m})
	}
	speeds := make([]bot.Button, 0, len(jokes.Shows))
	for _, sp := range jokes.Shows {
		text := showLabels[sp]
		if sp == show {
			text = "• " + text
		}
		speeds = append(speeds, bot.Button{Text: text, Data: callbackPrefix + "s:" + sp})
	}
	return [][]bot.Button{row[:2], row[2:], speeds}
}

// Describe writes the settings as the owner reads them: what was set, and for what
// was not set what the laptop uses instead (the default, or its own config.yaml).
func Describe(st jokes.State) string {
	show := st.Show
	if show == "" {
		show = jokes.ShowNormal
	}
	var b strings.Builder
	b.WriteString("Candaan harian: " + descriptions[st.Mode] + ".\n")
	fmt.Fprintf(&b, "Lama tampil: %s (teks %s, gambar %d dtk)%s\n", show, textRange(show), int(jokes.ImageShowFor(show)/time.Second), unsetMark(st.Show == ""))
	morning := "nyala"
	if st.Morning != nil && !*st.Morning {
		morning = "mati"
	}
	fmt.Fprintf(&b, "Setelah sapaan pagi: %s%s\n", morning, unsetMark(st.Morning == nil))
	if len(st.Times) == 0 {
		b.WriteString("Jam tambahan: tidak ada\n")
	} else {
		b.WriteString("Jam tambahan: " + strings.Join(st.Times, ", ") + "\n")
	}
	switch {
	case st.Click == nil:
		fmt.Fprintf(&b, "Klik karakter: 1 dari %d klik (bawaan; config.yaml laptop bisa mengubahnya)\n", jokes.DefaultClick)
	case *st.Click == 0:
		b.WriteString("Klik karakter: tidak ada candaan\n")
	default:
		fmt.Fprintf(&b, "Klik karakter: 1 dari %d klik\n", *st.Click)
	}
	if st.Limit == nil {
		fmt.Fprintf(&b, "Batas per hari: %d (bawaan; config.yaml laptop bisa mengubahnya)", jokes.DefaultLimit)
	} else {
		fmt.Fprintf(&b, "Batas per hari: %d", *st.Limit)
	}
	return b.String()
}

func unsetMark(unset bool) string {
	if unset {
		return " (bawaan)"
	}
	return ""
}

func textRange(show string) string {
	lo, hi := jokes.TextShowFor("", show), jokes.TextShowFor(strings.Repeat("a", 1000), show)
	return fmt.Sprintf("%d-%d dtk", int(lo/time.Second), int(hi/time.Second))
}

func (s *Service) status(ctx context.Context, lead string) bot.Reply {
	st := s.Jokes.State(ctx)
	text := Describe(st)
	if lead != "" {
		text = lead + "\n" + text
	}
	if len(st.Times) > 0 {
		text += "\nCatatan: jam yang jatuh di jam tenang laptop (ambient.quiet_start sampai quiet_end, bawaan 22:00-06:00) tidak akan tampil."
	}
	text += "\nTunas tidak menyimpan isi candaan sama sekali. /jokes tes mengirim satu contoh ke sini. /jokes menampilkan pengaturan ini."
	show := st.Show
	if show == "" {
		show = jokes.ShowNormal
	}
	return bot.Reply{Text: text, Rows: keyboard(st.Mode, show)}
}

// Command handles /jokes <args> from Telegram.
func (s *Service) Command(ctx context.Context, args string) bot.Reply {
	f := strings.Fields(strings.ToLower(args))
	if len(f) == 0 {
		return s.status(ctx, "")
	}
	if len(f) == 1 {
		switch {
		case f[0] == "tes":
			return s.sample(ctx)
		case jokes.ValidMode(f[0]):
			return s.set(ctx, f[0])
		}
	}
	lead, err := s.apply(ctx, f)
	if err != nil {
		return bot.Reply{Text: err.Error()}
	}
	return s.status(ctx, lead)
}

// errSave is the answer when the database fails.
var errSave = errors.New("Maaf, ada gangguan di server. Coba lagi sebentar.")

// apply runs a timing subcommand ("lama cepat", "pagi mati", "jam 10:30", "klik 2",
// "batas 5"). A wrong argument gives a friendly message with an example and changes
// nothing.
func (s *Service) apply(ctx context.Context, f []string) (string, error) {
	arg := f[1:]
	save := func(err error, ok string) (string, error) {
		if err != nil {
			return "", errSave
		}
		return ok, nil
	}
	switch f[0] {
	case "lama":
		if len(arg) != 1 || !jokes.ValidShow(arg[0]) {
			return "", errors.New("Pakai: /jokes lama cepat|normal|lama")
		}
		return save(s.Jokes.SetShow(ctx, arg[0]), "Lama tampil diubah.")
	case "pagi":
		if len(arg) != 1 || (arg[0] != "nyala" && arg[0] != "mati") {
			return "", errors.New("Pakai: /jokes pagi nyala|mati")
		}
		return save(s.Jokes.SetMorning(ctx, arg[0] == "nyala"), "Candaan setelah sapaan pagi diubah.")
	case "jam":
		if len(arg) == 1 && arg[0] == "mati" {
			return save(s.Jokes.SetTimes(ctx, nil), "Jam tambahan dimatikan.")
		}
		if len(arg) == 0 {
			return "", errors.New("Pakai: /jokes jam 10:30 15:00 (sampai 3 jam, 24 jam, jarak 30 menit) atau /jokes jam mati")
		}
		if _, err := jokes.ParseTimes(arg); err != nil {
			return "", errors.New(capitalize(err.Error()) + ".\nContoh: /jokes jam 10:30 15:00")
		}
		return save(s.Jokes.SetTimes(ctx, arg), "Jam tambahan diubah.")
	case "klik":
		if len(arg) != 1 {
			return "", errors.New("Pakai: /jokes klik 0..100 (satu candaan tiap N klik; 0 = tidak ada)")
		}
		n, err := jokes.ParseClick(arg[0])
		if err != nil {
			return "", errors.New(capitalize(err.Error()) + ".\nContoh: /jokes klik 4")
		}
		return save(s.Jokes.SetClick(ctx, n), "Peluang klik diubah.")
	case "batas":
		if len(arg) != 1 {
			return "", errors.New("Pakai: /jokes batas 1..50 (candaan per hari)")
		}
		n, err := jokes.ParseLimit(arg[0])
		if err != nil {
			return "", errors.New(capitalize(err.Error()) + ".\nContoh: /jokes batas 8")
		}
		return save(s.Jokes.SetLimit(ctx, n), "Batas harian diubah.")
	}
	return "", errors.New(Usage)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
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
	if speed, isSpeed := strings.CutPrefix(mode, "s:"); isSpeed {
		if !jokes.ValidShow(speed) {
			return bot.Reply{Toast: "Pilihan tidak dikenal.", Keep: true}, true
		}
		if err := s.Jokes.SetShow(ctx, speed); err != nil {
			return bot.Reply{Toast: "Gagal.", Keep: true}, true
		}
		r := s.status(ctx, "Lama tampil diubah.")
		r.Toast = "Lama tampil: " + speed
		return r, true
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
	f := strings.Fields(strings.ToLower(args))
	switch {
	case len(f) == 0:
		return Describe(s.Jokes.State(ctx))
	case len(f) == 1 && f[0] == "tes":
		return "Untuk /jokes tes, pakai Telegram."
	case len(f) == 1 && jokes.ValidMode(f[0]):
		if err := s.Jokes.SetMode(ctx, f[0]); err != nil {
			return errSave.Error()
		}
		return "Mode candaan: " + descriptions[f[0]] + "."
	}
	if _, err := s.apply(ctx, f); err != nil {
		return err.Error()
	}
	return Describe(s.Jokes.State(ctx))
}
