package bot

import (
	"context"
	"errors"
	"regexp"
	"unicode/utf8"

	tg "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// MenuCommand is one entry of the list that Telegram shows when "/" is typed.
type MenuCommand struct {
	Name string // 1 to 32 characters of a-z 0-9 _
	Desc string // 3 to 256 characters, one line
}

// MenuCommands are the commands the bot knows, for setMyCommands: the ones the
// owner types most (the help text lists every form). They hold no secret.
var MenuCommands = []MenuCommand{
	{"help", "Daftar perintah"},
	{"status", "Ringkasan: laptop, server, VPS, LLM"},
	{"task", "Tambah tugas"},
	{"tasks", "Daftar tugas"},
	{"done", "Tandai tugas selesai"},
	{"remind", "Pengingat (pilih waktu dengan tombol)"},
	{"reminders", "Daftar pengingat"},
	{"cancel", "Batalkan pengingat"},
	{"today", "Ringkasan hari ini"},
	{"tanya", "Tanya Tunas"},
	{"cari", "Cari di web (dengan sumber)"},
	{"log", "Catat worklog"},
	{"cal", "Kalender worklog"},
	{"rekap", "Rekap worklog bulanan"},
	{"lembur", "Catat atau lihat lembur"},
	{"fokus", "Timer fokus"},
	{"dnd", "Jangan ganggu"},
	{"solusi", "Simpan error dan solusinya"},
	{"kb", "Cari atau lihat catatan solusi"},
	{"jokes", "Candaan harian"},
	{"tunas", "Permainan Tunas tumbuh"},
	{"apps", "Aplikasi yang dipakai"},
	{"domain", "Waktu per situs"},
	{"proyek", "Waktu per proyek coding"},
	{"laporan", "Laporan akhir hari"},
	{"devices", "Perangkat terdaftar"},
	{"settings", "Pengaturan"},
	{"export", "Unduh semua data"},
	{"ping", "Cek hidup"},
}

var reMenuName = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// ValidMenu checks the list against Telegram's rules (names, descriptions, no duplicates).
func ValidMenu(cmds []MenuCommand) error {
	seen := map[string]bool{}
	for _, c := range cmds {
		if !reMenuName.MatchString(c.Name) {
			return errors.New("bad command name " + c.Name)
		}
		if n := utf8.RuneCountInString(c.Desc); n < 3 || n > 256 {
			return errors.New("bad description of " + c.Name)
		}
		if seen[c.Name] {
			return errors.New("duplicate command " + c.Name)
		}
		seen[c.Name] = true
	}
	if len(cmds) == 0 || len(cmds) > 100 {
		return errors.New("a menu has 1 to 100 commands")
	}
	return nil
}

// menuSetter is the part of the Telegram client that sets the menu.
type menuSetter interface {
	SetMyCommands(ctx context.Context, params *tg.SetMyCommandsParams) (bool, error)
}

// RegisterMenu sets the list of commands that Telegram shows (setMyCommands). It is
// called once when the server starts; a failure is reported to the caller, which only
// logs it (the bot works without the menu).
func (t *Telegram) RegisterMenu(ctx context.Context) error {
	var s menuSetter = t.bot
	return registerMenu(ctx, s, MenuCommands)
}

func registerMenu(ctx context.Context, s menuSetter, cmds []MenuCommand) error {
	if err := ValidMenu(cmds); err != nil {
		return err
	}
	list := make([]models.BotCommand, len(cmds))
	for i, c := range cmds {
		list[i] = models.BotCommand{Command: c.Name, Description: c.Desc}
	}
	_, err := s.SetMyCommands(ctx, &tg.SetMyCommandsParams{Commands: list})
	return err
}
