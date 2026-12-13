package music

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ---- the search cache and its pace (PRD: debounce 400 ms, at least 3 characters, a cache of 60 s, at most 5 results) ----

const (
	minQuery    = 3
	maxResults  = 5
	cacheFor    = 60 * time.Second
	searchPause = 400 * time.Millisecond
)

// Track is one search result. It lives in memory only, for the list on the screen: it is never
// logged, never written to disk, never sent anywhere.
type Track struct {
	Title, Artist, URI string
}

// NormalizeQuery is the form of a query used for the cache and the check of its length.
func NormalizeQuery(q string) (string, bool) {
	q = strings.ToLower(strings.Join(strings.FieldsFunc(q, unicode.IsSpace), " "))
	return q, len([]rune(q)) >= minQuery
}

type searchCache struct {
	entries map[string]cacheEntry
	last    time.Time // the last call that went out to Spotify
}

type cacheEntry struct {
	at      time.Time
	results []Track
}

func (c *searchCache) get(q string, now time.Time) ([]Track, bool) {
	e, ok := c.entries[q]
	if !ok || now.Sub(e.at) >= cacheFor {
		delete(c.entries, q)
		return nil, false
	}
	return e.results, true
}

func (c *searchCache) put(q string, r []Track, now time.Time) {
	if c.entries == nil {
		c.entries = map[string]cacheEntry{}
	}
	c.entries[q] = cacheEntry{now, r}
	for k, e := range c.entries { // the cache stays small
		if now.Sub(e.at) >= cacheFor {
			delete(c.entries, k)
		}
	}
}

// wait is how long to hold a call that would follow the last one too soon.
func (c *searchCache) wait(now time.Time) time.Duration {
	if d := searchPause - now.Sub(c.last); d > 0 && !c.last.IsZero() {
		return d
	}
	return 0
}

// ---- the commands of /musik ----

// Kind is what a /musik line asks for.
type Kind int

// The kinds of command.
const (
	KHelp Kind = iota
	KNow
	KSearch
	KPlay  // play result N (0 = the first)
	KQueue // queue result N
	KPause
	KResume
	KNext
	KPrev
	KVolume // N percent
	KConnect
	KClose
	KContinue
	KPanel // "/musik" alone: the summary panel (Fase 22d)
)

// Cmd is a parsed /musik line.
type Cmd struct {
	Kind Kind
	N    int    // the result number (1..5) or the volume
	Text string // the search text
}

// ParseCommand reads what follows "/musik". A bare number plays that result; any other text is a search.
func ParseCommand(args string) Cmd {
	args = strings.TrimSpace(args)
	if args == "" {
		return Cmd{Kind: KPanel}
	}
	head, rest, _ := strings.Cut(args, " ")
	rest = strings.TrimSpace(rest)
	num := func(s string) (int, bool) {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		return n, err == nil
	}
	if n, ok := num(head); ok && rest == "" {
		return Cmd{Kind: KPlay, N: n}
	}
	switch strings.ToLower(head) {
	case "bantuan", "help":
		return Cmd{Kind: KHelp}
	case "putar":
		if n, ok := num(rest); ok {
			return Cmd{Kind: KPlay, N: n}
		}
		if rest == "" {
			return Cmd{Kind: KPlay}
		}
	case "antre", "antri", "antrean":
		if n, ok := num(rest); ok {
			return Cmd{Kind: KQueue, N: n}
		}
		return Cmd{Kind: KQueue}
	case "jeda", "pause":
		return Cmd{Kind: KPause}
	case "lanjut", "lanjutkan":
		if rest == "" {
			return Cmd{Kind: KResume}
		}
	case "berikutnya", "next", "lagi":
		return Cmd{Kind: KNext}
	case "sebelumnya", "prev":
		return Cmd{Kind: KPrev}
	case "volume", "vol":
		if n, ok := num(rest); ok {
			return Cmd{Kind: KVolume, N: min(max(n, 0), 100)}
		}
	case "sambung", "sambungkan", "masuk":
		return Cmd{Kind: KConnect}
	case "tutup", "stop":
		return Cmd{Kind: KClose}
	case "pindah", "ambil":
		return Cmd{Kind: KContinue}
	}
	return Cmd{Kind: KSearch, Text: args}
}

// Help is the one text that lists the commands.
const Help = "Musik: /play <judul|tautan|nomor> · /search <kata> · /add <judul> · /queue · /remove <nomor> · /clear · /undo · /np · /pause · /resume · /skip · /prev · /volume 0-100 · /shuffle · /repeat off|track|context · /connect · /disconnect. /musik membuka ringkasan; perintah lama /musik <kata> tetap bisa."

// FormatResults is the numbered list for the bubble.
func FormatResults(rs []Track) string {
	var b strings.Builder
	for i, r := range rs {
		fmt.Fprintf(&b, "%d. %s · %s\n", i+1, r.Title, r.Artist)
	}
	b.WriteString("Ketik /play 1 untuk memutar, atau /add 1 untuk menambah ke antrean.")
	return b.String()
}

// NowPlaying is what the bubble shows of the song: kept in memory, never logged.
type NowPlaying struct {
	Title, Artist string
	URI, Cover    string // the track and its small cover; memory only, never logged
	Position, Dur time.Duration
	Paused        bool
	At            time.Time // when Position was reported
	Shuffle       bool      // the real state of the player, from the page (never a guess)
	Repeat        string    // RepeatOff, RepeatContext or RepeatTrack, from the page
}

// Format is "Judul - Artis  [=====-----] 1:23/3:45" and "(jeda)" while paused.
func (n NowPlaying) Format(now time.Time) string {
	pos := n.Position
	if !n.Paused && !n.At.IsZero() {
		pos += now.Sub(n.At)
	}
	pos = min(max(pos, 0), n.Dur)
	const w = 12
	filled := 0
	if n.Dur > 0 {
		filled = int(float64(w) * float64(pos) / float64(n.Dur))
	}
	bar := strings.Repeat("=", filled) + strings.Repeat("-", w-filled)
	s := fmt.Sprintf("%s · %s  [%s] %s/%s", n.Title, n.Artist, bar, clock(pos), clock(n.Dur))
	if n.Paused {
		s += " (jeda)"
	}
	return s
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// StatusCode maps the HTTP status of a Web API call to an error code ("" = fine).
func StatusCode(status int) string {
	switch {
	case status >= 200 && status < 300:
		return ""
	case status == 401:
		return ErrAuth
	case status == 403:
		return ErrNoPremium
	case status == 404:
		return ErrNoDevice
	case status == 429:
		return ErrQuota
	}
	return ErrNetwork
}

// wokeUp says that the computer slept: the timer that should have come every `every` came
// much later. The device has to be connected again.
func wokeUp(last, now time.Time, every time.Duration) bool {
	return !last.IsZero() && now.Sub(last) > 3*every
}

// The repeat modes of Spotify, as the Web API names them.
const (
	RepeatOff     = "off"
	RepeatContext = "context"
	RepeatTrack   = "track"
)

// NextRepeat is the mode after a press of the repeat button: off, then the playlist or album, then the
// song, then off again.
func NextRepeat(cur string) string {
	switch cur {
	case RepeatOff, "":
		return RepeatContext
	case RepeatContext:
		return RepeatTrack
	}
	return RepeatOff
}

// RepeatFromSDK turns repeat_mode of the Web Playback SDK (0 off, 1 context, 2 track) into a mode.
func RepeatFromSDK(n int) string {
	switch n {
	case 1:
		return RepeatContext
	case 2:
		return RepeatTrack
	}
	return RepeatOff
}

// RepeatText and ShuffleText are the short words of the card and of the answers of /repeat and /shuffle.
func RepeatText(mode string) string {
	switch mode {
	case RepeatContext:
		return "Ulang: daftar"
	case RepeatTrack:
		return "Ulang: lagu"
	}
	return "Ulang: mati"
}

// ShuffleText says the state of shuffle in two words.
func ShuffleText(on bool) string {
	if on {
		return "Acak: nyala"
	}
	return "Acak: mati"
}

// ModesDenied is what the owner reads when Spotify does not let this app set repeat or shuffle.
const ModesDenied = "Spotify tidak mengizinkan aplikasi ini mengatur ulang dan acak (batasan Mode Pengembangan). Atur dari aplikasi Spotify di ponsel; tombolnya disembunyikan di sini."
