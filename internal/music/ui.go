package music

import (
	"container/list"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ---- the announcement of a song (PRD 22d): one per change, after a debounce of one second ----

// AnnounceDelay is how long the song must stay before it is announced: a quick run of /skip
// gives one card for the song it ends on.
const AnnounceDelay = time.Second

// Announcer decides which change of song is announced. It holds no title, only that a change is pending.
type Announcer struct {
	mu      sync.Mutex
	pending bool
	at      time.Time
}

// Note records a change at now.
func (a *Announcer) Note(now time.Time) {
	a.mu.Lock()
	a.pending, a.at = true, now
	a.mu.Unlock()
}

// Ready reports (once) that the last change is old enough to be announced.
func (a *Announcer) Ready(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.pending || now.Sub(a.at) < AnnounceDelay {
		return false
	}
	a.pending = false
	return true
}

// MayAnnounce is the rule of the automatic card: the setting is "auto", and no do-not-disturb,
// focus session or full-screen application holds it back, and no other bubble is up (a skipped
// announcement is not queued).
func MayAnnounce(mode string, dnd, focus, fullScreen, otherBubble bool) bool {
	return mode == "auto" && !dnd && !focus && !fullScreen && !otherBubble
}

// trackChanged starts the debounce; OnTrack runs when the song has stayed for AnnounceDelay.
func (s *Service) trackChanged() {
	if s.OnTrack == nil {
		return
	}
	s.annc.Note(s.now())
	time.AfterFunc(AnnounceDelay+20*time.Millisecond, func() {
		if !s.annc.Ready(s.now()) {
			return
		}
		s.mu.Lock()
		np, has := s.np, s.hasNP
		s.mu.Unlock()
		if has {
			s.OnTrack(np)
		}
	})
}

// ---- the connection line of the panel and the tray (text and icon, not a colour alone) ----

// ConnKind is the state of the connection as the card draws it: each kind has its own shape (a
// filled dot, a ring, three dots, a warning, a key), so the state is never told by a colour alone.
type ConnKind int

// The kinds of connection.
const (
	ConnOff ConnKind = iota
	ConnConnecting
	ConnOn
	ConnLogin
	ConnError
)

// Conn is the head of the card: a kind (drawn as a shape by the card) and a text, and whether the
// button "Masuk ke Spotify" goes with it.
type Conn struct {
	Kind       ConnKind
	Text       string
	Login      bool
	Connecting bool
}

// ConnLine maps the state of the player to its line.
func ConnLine(st Status) Conn {
	switch st.State {
	case Mati:
		return Conn{Kind: ConnOff, Text: "Terputus"}
	case Mulai:
		return Conn{Kind: ConnConnecting, Text: "Menghubungkan", Connecting: true}
	case Siap, Memutar, Jeda, DiambilAlih:
		return Conn{Kind: ConnOn, Text: "Terhubung"}
	case Galat:
		if st.NeedLogin || st.Code == ErrAuth {
			return Conn{Kind: ConnLogin, Text: "Perlu masuk", Login: true}
		}
		return Conn{Kind: ConnError, Text: "Galat: " + Message(st.Code)}
	}
	return Conn{Kind: ConnOff, Text: "Terputus"}
}

// String is the text of the state.
func (c Conn) String() string { return c.Text }

// ---- the queue (at most eight rows) ----

// MaxQueueRows is how many rows the queue shows.
const MaxQueueRows = 8

// QueueNote is the sentence shown when Spotify's own queue cannot be read.
const QueueNote = "Antrean Spotify tidak bisa dibaca; ini hanya lagu yang kamu tambahkan lewat Tunas."

// FormatQueue is the text of /queue. cur (may be empty) is the song playing, put first;
// rows are the songs after it; note (may be empty) is a line put first. At most eight rows
// show, with "dan N lagi" for the rest.
func FormatQueue(cur *Track, rows []Track, note string) string {
	var b strings.Builder
	if note != "" {
		b.WriteString(note + "\n")
	}
	if cur != nil {
		fmt.Fprintf(&b, "Sekarang: %s · %s\n", cur.Title, cur.Artist)
	}
	if len(rows) == 0 {
		b.WriteString("Antrean kosong. Tambah lagu dengan /add <judul>.")
		return b.String()
	}
	for i, r := range rows {
		if i == MaxQueueRows {
			fmt.Fprintf(&b, "dan %d lagi", len(rows)-MaxQueueRows)
			break
		}
		fmt.Fprintf(&b, "%d. %s · %s\n", i+1, r.Title, r.Artist)
	}
	return strings.TrimRight(b.String(), "\n")
}

// ---- the cover: a small cache in memory, never on the disk ----

// MaxCovers is how many covers stay in memory.
const MaxCovers = 10

// CoverHost is the one host the covers may come from: the image host that the Spotify Web API
// documentation shows in its examples. A cover from another host is not fetched (the card shows a
// note icon instead).
const CoverHost = "i.scdn.co"

// CoverHostAllowed is the allow-list of the safe picture fetcher.
func CoverHostAllowed(host string) bool { return strings.EqualFold(host, CoverHost) }

// Covers is a least-recently-used cache of cover pictures (the bytes of a checked JPEG or PNG).
type Covers struct {
	mu  sync.Mutex
	max int
	ll  *list.List
	m   map[string]*list.Element
}

type coverItem struct {
	url  string
	data []byte
}

// NewCovers makes a cache of MaxCovers pictures.
func NewCovers() *Covers {
	return &Covers{max: MaxCovers, ll: list.New(), m: map[string]*list.Element{}}
}

// Get returns a cached cover and marks it as used.
func (c *Covers) Get(url string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[url]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*coverItem).data, true
	}
	return nil, false
}

// Put stores a cover, dropping the one used longest ago when there are more than ten.
func (c *Covers) Put(url string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[url]; ok {
		e.Value.(*coverItem).data = data
		c.ll.MoveToFront(e)
		return
	}
	c.m[url] = c.ll.PushFront(&coverItem{url, data})
	for c.ll.Len() > c.max {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.m, last.Value.(*coverItem).url)
	}
}

// Len is the number of covers held.
func (c *Covers) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// Clear lets go of every cover.
func (c *Covers) Clear() {
	c.mu.Lock()
	c.ll.Init()
	clear(c.m)
	c.mu.Unlock()
}
