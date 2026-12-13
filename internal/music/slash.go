package music

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The slash commands of the music player (Fase 22d). Only the command NAMES are English, in line
// with the other commands of the bubble; every text shown to the owner is Indonesian. "/musik"
// keeps the commands of 22b (ParseCommand) as aliases.

// SlashNames is every command name the player takes from the chat box. A test checks that none
// of them is the name of another command of the agent or the bot.
var SlashNames = []string{
	"musik", "music", "play", "search", "add", "queue", "np", "nowplaying", "pause", "resume",
	"skip", "next", "prev", "previous", "volume", "shuffle", "repeat", "connect", "disconnect",
}

// IsSlash reports whether name (lower case) is a command of the player.
func IsSlash(name string) bool {
	for _, n := range SlashNames {
		if n == name {
			return true
		}
	}
	return false
}

// The kinds that only the slash commands of 22d use.
const (
	KUsage      Kind = iota + 100 // Cmd.Text is the line to show (usage or a refusal)
	KPlayText                     // play the first result of a search text
	KAdd                          // add the first result of a search text to the queue
	KQueueView                    // show the queue
	KRemove                       // N: the number in the queue of Tunas
	KClear                        // N: 1 when confirmed ("/clear ya")
	KUndo                         // take back the last removal
	KVolumeShow                   // show the volume
	KShuffle                      // N: 1 on, 0 off, -1 toggle
	KRepeat                       // Mode: off | track | context
	KDisconnect                   // close the player and let go of the device
)

var (
	reTrackLink = regexp.MustCompile(`^https://open\.spotify\.com/(?:intl-[a-z]{2,5}(?:-[A-Za-z]{2,4})?/)?(track|album|playlist|artist|episode|show)/([A-Za-z0-9]{22})(?:[?#].*)?$`)
	reTrackURI  = regexp.MustCompile(`^spotify:(track|album|playlist|artist|episode|show):([A-Za-z0-9]{22})$`)
)

// SpotifyURI turns a Spotify link ("https://open.spotify.com/track/...") or a URI into the track URI.
// isLink is true when the text is a Spotify link of any kind; ok is false when it is not a track.
func SpotifyURI(s string) (uri string, isLink, ok bool) {
	m := reTrackLink.FindStringSubmatch(s)
	if m == nil {
		m = reTrackURI.FindStringSubmatch(s)
	}
	if m == nil {
		return "", false, false
	}
	if m[1] != "track" {
		return "", true, false
	}
	return "spotify:track:" + m[2], true, true
}

func squeeze(s string) string { return strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ") }

func usage(s string) Cmd { return Cmd{Kind: KUsage, Text: s} }

// ParseSlash reads "/name args" of the chat box. name is the lower-case command name. A command
// with a missing or wrong argument gives a KUsage with the one line to show.
func ParseSlash(name, args string) Cmd {
	name, args = strings.ToLower(name), squeeze(args)
	num := func() (int, bool) {
		n, err := strconv.Atoi(args)
		return n, err == nil
	}
	switch name {
	case "musik", "music":
		return ParseCommand(args)
	case "play":
		if args == "" {
			return usage("Pakai: /play <judul atau tautan Spotify>, atau /play <nomor> setelah /search.")
		}
		if n, ok := num(); ok {
			if n < 1 || n > maxResults {
				return usage("Nomor hasil harus 1 sampai 5.")
			}
			return Cmd{Kind: KPlay, N: n}
		}
		if uri, link, ok := SpotifyURI(args); link {
			if !ok {
				return usage("Baru lagu (track) yang bisa diputar dari tautan.")
			}
			return Cmd{Kind: KPlay, N: 0, Text: uri}
		}
		return Cmd{Kind: KPlayText, Text: args}
	case "search":
		if args == "" {
			return usage("Pakai: /search <judul atau artis>.")
		}
		return Cmd{Kind: KSearch, Text: args}
	case "add":
		if args == "" {
			return usage("Pakai: /add <judul atau tautan>, atau /add <nomor> setelah /search.")
		}
		if n, ok := num(); ok {
			if n < 1 || n > maxResults {
				return usage("Nomor hasil harus 1 sampai 5.")
			}
			return Cmd{Kind: KQueue, N: n}
		}
		if uri, link, ok := SpotifyURI(args); link {
			if !ok {
				return usage("Baru lagu (track) yang bisa ditambah dari tautan.")
			}
			return Cmd{Kind: KQueue, Text: uri}
		}
		return Cmd{Kind: KAdd, Text: args}
	case "queue":
		return Cmd{Kind: KQueueView}
	case "remove", "hapus":
		n, err := strconv.Atoi(strings.TrimSpace(args))
		if err != nil || n < 1 {
			return usage("Pakai: /remove <nomor>, nomor dari /queue.")
		}
		return Cmd{Kind: KRemove, N: n}
	case "clear", "kosongkan":
		switch strings.ToLower(strings.TrimSpace(args)) {
		case "":
			return Cmd{Kind: KClear}
		case "ya", "yes":
			return Cmd{Kind: KClear, N: 1}
		}
		return usage("Pakai: /clear, lalu /clear ya untuk mengonfirmasi.")
	case "undo", "urungkan":
		return Cmd{Kind: KUndo}
	case "np", "nowplaying":
		return Cmd{Kind: KNow}
	case "pause":
		return Cmd{Kind: KPause}
	case "resume":
		return Cmd{Kind: KResume}
	case "skip", "next":
		return Cmd{Kind: KNext}
	case "prev", "previous":
		return Cmd{Kind: KPrev}
	case "volume":
		if args == "" {
			return Cmd{Kind: KVolumeShow}
		}
		n, err := strconv.Atoi(strings.TrimSuffix(args, "%"))
		if err != nil || n < 0 || n > 100 {
			return usage("Volume harus angka 0 sampai 100, contoh: /volume 40.")
		}
		return Cmd{Kind: KVolume, N: n}
	case "shuffle":
		switch strings.ToLower(args) {
		case "":
			return Cmd{Kind: KShuffle, N: -1}
		case "on", "aktif", "nyala":
			return Cmd{Kind: KShuffle, N: 1}
		case "off", "mati":
			return Cmd{Kind: KShuffle, N: 0}
		}
		return usage("Pakai: /shuffle, /shuffle on, atau /shuffle off.")
	case "repeat":
		switch m := strings.ToLower(args); m {
		case "off", "track", "context":
			return Cmd{Kind: KRepeat, Text: m}
		}
		return usage("Pakai: /repeat off, /repeat track, atau /repeat context.")
	case "connect":
		return Cmd{Kind: KConnect}
	case "disconnect":
		return Cmd{Kind: KDisconnect}
	}
	return usage(Help)
}
