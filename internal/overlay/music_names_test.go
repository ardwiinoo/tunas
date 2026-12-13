package overlay

import (
	"strings"
	"testing"

	"github.com/ardwiinoo/tunas/internal/api"
	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/music"
)

// The commands of the music player (Fase 22d) must not take the name of another command of the
// agent or of the bot. This test fails when one does. A new command of the agent is added to
// agentOwn (the chat box), the server and the bot are read from their own lists.
var agentOwn = []string{
	"status", "log", "cal", "cari", "siram", "fokus", "start", "help", "ping", "export", "form",
	"proyek", "tanya", "tegur", "laporan", "kb", "solusi", "cancel", "done", "remind", "reminders",
	"settings", "task", "tasks", "today", "devices", "apps", "domain", "rekap", "lembur", "jamkerja",
	"dnd", "cerewet", "tunas", "jokes",
}

func TestMusicCommandNamesDoNotClash(t *testing.T) {
	others := map[string]string{}
	for _, n := range agentOwn {
		others[n] = "agent"
	}
	for _, c := range bot.MenuCommands {
		others[c.Name] = "bot menu"
	}
	for _, n := range api.LaptopCommandNames() {
		others[n] = "server whitelist"
	}
	seen := map[string]bool{}
	for _, n := range music.SlashNames {
		if from, ok := others[n]; ok {
			t.Errorf("music command /%s is also a command of the %s", n, from)
		}
		if seen[n] {
			t.Errorf("music command /%s is listed twice", n)
		}
		seen[n] = true
		// every name must be one the chat box reads as a command
		if name, _, ok := SlashCommand("/" + strings.ToUpper(n) + " x"); !ok || name != n {
			t.Errorf("the chat box does not read /%s (%q)", n, name)
		}
	}
	// the names of the PRD are all there
	for _, want := range []string{"play", "search", "add", "queue", "np", "nowplaying", "pause", "resume", "skip", "next", "prev", "previous", "volume", "shuffle", "repeat", "connect", "disconnect", "musik"} {
		if !seen[want] {
			t.Errorf("/%s is missing", want)
		}
	}
}

// a menu of every tray: the Musik submenu has the items of the PRD
func TestMusicTrayMenuItems(t *testing.T) {
	items := musicItems(MusicMenu{Show: true, Running: true, Ready: true, Conn: "✓ Terhubung", Announce: true})
	byID := map[int]MenuItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if items[0].Text != "✓ Terhubung" || !items[0].Grayed {
		t.Fatalf("head: %+v", items[0])
	}
	for _, id := range []int{CmdMusicConnect, CmdMusicClose, CmdMusicNow, CmdMusicPanel, CmdMusicAnnounce, CmdMusicArtwork} {
		if _, ok := byID[id]; !ok {
			t.Errorf("item %d missing", id)
		}
	}
	if !byID[CmdMusicAnnounce].Checked || byID[CmdMusicArtwork].Checked {
		t.Error("the check marks do not follow the settings")
	}
	if !byID[CmdMusicConnect].Grayed || byID[CmdMusicClose].Grayed || byID[CmdMusicNow].Grayed {
		t.Error("running: connect off, disconnect and now playing on")
	}
	closed := musicItems(MusicMenu{Show: true, Conn: "○ Terputus"})
	for _, it := range closed {
		if it.ID == CmdMusicConnect && it.Grayed {
			t.Error("closed: connect must work")
		}
		if (it.ID == CmdMusicClose || it.ID == CmdMusicNow) && !it.Grayed {
			t.Error("closed: disconnect and now playing are off")
		}
	}
}
