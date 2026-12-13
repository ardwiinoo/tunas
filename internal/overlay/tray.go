package overlay

import (
	"context"
	"image/color"

	"github.com/ardwiinoo/tunas/internal/agent"
)

// Tray texts and colours (platform-independent so they can be tested).

// TrayTip is the tray tooltip for a connection state.
func TrayTip(s agent.ConnState, paused bool, dndUntil string) string {
	t := "Tunas: "
	switch s {
	case agent.ConnOnline:
		t += "tersambung"
	case agent.ConnOnlineWarn:
		t += "tersambung, sertifikat klien segera kedaluwarsa"
	case agent.ConnConnecting:
		t += "menyambung ulang…"
	default:
		t += "offline"
	}
	if paused {
		t += " (pelacakan dijeda)"
	}
	if dndUntil != "" {
		t += " · jangan ganggu sampai " + dndUntil
	}
	return t
}

// TrayColor is the status dot colour: green, yellow, red.
func TrayColor(s agent.ConnState) color.RGBA {
	switch s {
	case agent.ConnOnline:
		return color.RGBA{0x3F, 0xB9, 0x50, 0xFF}
	case agent.ConnConnecting, agent.ConnOnlineWarn:
		return color.RGBA{0xE3, 0xB3, 0x41, 0xFF}
	}
	return color.RGBA{0xE5, 0x53, 0x4B, 0xFF}
}

// Tray menu items.
const (
	MenuPause = "Jeda pelacakan"
	MenuLog   = "Buka log"
	MenuQuit  = "Keluar"
)

// ColPaused is the icon while tracking is paused.
var ColPaused = color.RGBA{0x9A, 0xA0, 0xA6, 0xFF}

// TrayIcon draws the status dot as straight-alpha BGRA pixels (the layout
// CreateIconIndirect expects for a 32-bit icon), size×size.
func TrayIcon(s agent.ConnState, size int) []byte { return TrayIconColor(TrayColor(s), size) }

// TrayIconColor draws the dot in any colour (grey when paused).
func TrayIconColor(col color.RGBA, size int) []byte { return TrayIconMarked(col, size, false) }

// TrayIconMarked is the dot, with a white bar across it while do-not-disturb is on.
func TrayIconMarked(col color.RGBA, size int, dnd bool) []byte {
	c := NewCanvas(size, size)
	r := float32(size) * 0.36
	cx := float32(size) / 2
	var p Path
	p.Ellipse(cx, cx, r, r)
	c.Fill(&p, col)
	c.Stroke(&p, max(1, float32(size)/16), color.RGBA{0x20, 0x20, 0x20, 0xFF})
	if dnd {
		var bar Path
		h := float32(size) * 0.09
		bar.MoveTo(cx-r*0.7, cx-h)
		bar.LineTo(cx+r*0.7, cx-h)
		bar.LineTo(cx+r*0.7, cx+h)
		bar.LineTo(cx-r*0.7, cx+h)
		bar.Close()
		c.Fill(&bar, color.RGBA{0xFF, 0xFF, 0xFF, 0xFF})
	}
	src := c.Img.Pix
	out := make([]byte, len(src))
	for i := 0; i+3 < len(src); i += 4 {
		a := src[i+3]
		if a == 0 {
			continue
		}
		un := func(v byte) byte { return byte(min(255, int(v)*255/int(a))) } // un-premultiply
		out[i], out[i+1], out[i+2], out[i+3] = un(src[i+2]), un(src[i+1]), un(src[i]), a
	}
	return out
}

// Tray menu commands.
const (
	CmdNone = iota
	CmdAutostart
	CmdAutostartFix
	CmdPause
	CmdWorklogBubbles
	CmdProjects
	CmdDomains
	CmdCopyToken
	CmdWriteWorklog
	CmdWriteOvertime
	CmdDND30
	CmdDND60
	CmdDNDTomorrow
	CmdDNDOff
	CmdFocus
	CmdFocusCancel
	CmdWater
	CmdAlwaysVisible
	CmdCalendar
	CmdClipboard
	CmdMuteWorklog
	CmdStatus
	CmdBubbleSize
	CmdPosBR
	CmdPosBL
	CmdPosTR
	CmdPosTL
	CmdPosBC
	CmdMonitorNext
	CmdMoveKeys
	CmdPosReset
	CmdPrivEnabled
	CmdPrivPause
	CmdPrivZoneAll
	CmdPrivZoneList
	CmdPrivZoneChat
	CmdPrivRevealHover
	CmdPrivRevealClick
	CmdPrivRevealHotkey
	CmdPrivAdd
	CmdPrivStyleFrost
	CmdPrivLookAurora
	CmdPrivLookMono
	CmdPrivLookNoir
	CmdPrivCalibrate
	CmdMusicConnect
	CmdMusicSearch
	CmdMusicContinue
	CmdMusicToggle
	CmdMusicNext
	CmdMusicPrev
	CmdMusicWindow
	CmdMusicNow
	CmdMusicPanel
	CmdMusicAnnounce
	CmdMusicArtwork
	CmdMusicClose
	CmdMusicShuffle
	CmdMusicRepeat
	CmdMusicReclaim
	CmdCharacter
	CmdLog
	CmdConfigDir
	CmdQuit
)

// CmdPrivApp0 is the first of the commands that switch one app of the privacy curtain on
// or off (CmdPrivApp0 + the index in the list).
const CmdPrivApp0 = 1000

// PrivacyMenu is what the Privasi submenu shows (Fase 21).
type PrivacyMenu struct {
	Show         bool // the curtain exists (Windows, started)
	Enabled      bool
	Paused       bool
	Zone         string // all | list | chat
	Look         string // aurora | mono | noir
	Reveal       string // hover | click | hotkey
	Apps         []PrivacyAppItem
	HotkeyBroken bool   // the hotkey could not be registered
	Status       string // "Tirai: aktif, 1 jendela"
}

// MusicMenu is what the Musik submenu shows (Fase 22).
type MusicMenu struct {
	Show      bool
	Status    string // "Musik: memutar"
	Running   bool   // the player is open (any state but closed)
	Ready     bool   // the device is ready: Continue works
	NeedLogin bool
	WindowOn  bool
	Conn      string // the head with its icon: "✓ Terhubung" (Fase 22d)
	Announce  bool   // "Pengumuman" is on
	Artwork   bool   // "Sampul" is on
}

// MusicControl is the player the overlay drives (the agent gives it; tests use a fake).
type MusicControl interface {
	Menu() MusicMenu
	Do(cmd int)    // one of the CmdMusic* commands
	Playing() bool // a song plays now (the character sways)
	// Slash runs "/name args" of the chat box (the commands of music.SlashNames) and gives the
	// text for the bubble.
	Slash(ctx context.Context, name, args string) string

	// What the music card (Fase 22e) needs. Snapshot reads memory only.
	Snapshot() MusicSnap
	Search(ctx context.Context, text string) ([]MusicRow, string) // at most five; the second is a message
	PlayRow(ctx context.Context, r MusicRow) string               // "" = done, else a message
	AddRow(ctx context.Context, r MusicRow) string
	QueueRows(ctx context.Context) (rows []MusicRow, note string, ok bool)
	RemoveRow(i int, uri string) string // the queue of Tunas: the song shown at row i (from 0), found by its URI; the text is an explanation or ""
	ClearQueue() string                 // empties the queue of Tunas (the card already asked twice)
	UndoRemove() string                 // takes back the last removal
	SetVolume(pct int)
	Cover(ctx context.Context, url string) []byte // nil: no cover (the card shows a note)
}

// PrivacyAppItem is one app of the list.
type PrivacyAppItem struct {
	Name string
	On   bool
}

// MenuItem is one line of the tray menu.
type MenuItem struct {
	ID      int
	Text    string
	Checked bool
	Grayed  bool
	Sep     bool
	Sub     []MenuItem // a submenu (Text is its title; ID is not used)
}

// MenuInfo is what the menu shows, read when it opens.
type MenuInfo struct {
	Status          string // "Tunas · online · sinkron 12 d lalu"
	Queued          int    // worklog entries waiting to sync
	AutostartAvail  bool
	AutostartOn     bool
	AutostartStale  bool // the Run value points at another exe
	Paused          bool
	WorklogBubbles  bool
	Projects        bool // "Catat proyek editor"
	Domains         bool // "Catat domain situs"
	CharacterShown  bool
	HasLog          bool
	HasConfigDir    bool
	CharacterAlways bool   // "Karakter selalu tampil"
	FocusAvailable  bool   // the focus timer exists (Fase 12d)
	FocusRunning    bool   // a focus session is running
	GameOn          bool   // the watering game is on (Fase 12f)
	DNDUntil        string // "HH:MM" while do-not-disturb is on, else ""
	BubbleSize      string // "" for the default size, else "420×200"
	Privacy         PrivacyMenu
	Music           MusicMenu
}
