package overlay

import (
	"strings"
	"time"
	"unicode"

	"github.com/ardwiinoo/tunas/internal/music"
)

// The music card (PRD Fase 22e) follows the calendar card: a model with no window in it (this
// file), a drawing (musicdraw.go) and the Windows glue (overlay_music_windows.go). The model
// turns keys, typed characters and clicks into requests; the glue carries the requests out off
// the UI thread. Everything on the card is drawn with Path (no Unicode icon, no emoji) and its
// texts are Indonesian.

// Card geometry, in logical px: it is drawn at the device scale and every click is turned back
// into these units before it is tested.
const (
	MuW        = 330.0
	MuH        = 436.0
	muPad      = 10.0
	muResults  = 5 // rows of search results
	muQueue    = 5 // rows of the queue
	muResultH  = 20.0
	muQueueH   = 18.0
	muMaxDraft = 80
)

// MusicRow is a song in a list (a result or a queue row). It lives in memory only.
type MusicRow struct{ Title, Artist, URI string }

// MusicSnap is what the card shows of the player, taken in memory (no call to Spotify).
type MusicSnap struct {
	Conn      music.Conn
	HasTrack  bool
	Paused    bool
	Title     string
	Artist    string
	CoverURL  string // not drawn: the glue fetches the picture
	Pos, Dur  time.Duration
	At        time.Time // when Pos was reported
	Volume    int       // percent; -1 = not set from here
	Queue     []MusicRow
	QueueNote string // "Antrean Spotify tidak bisa dibaca..." when the queue is the local list
}

// Position is where the song is at now: it moves on only while it plays.
func (s MusicSnap) Position(now time.Time) time.Duration {
	p := s.Pos
	if !s.Paused && !s.At.IsZero() {
		p += now.Sub(s.At)
	}
	return min(max(p, 0), s.Dur)
}

// Fraction is the progress of the song, 0..1.
func (s MusicSnap) Fraction(now time.Time) float64 {
	if s.Dur <= 0 {
		return 0
	}
	return float64(s.Position(now)) / float64(s.Dur)
}

// MuState is what the card is doing.
type MuState int

// The states of the card. A closed card is no card at all (nil).
const (
	MuOpen      MuState = iota // open, nothing searched
	MuSearching                // a search is out
	MuResults                  // the list of results is up
	MuError                    // a line of trouble is shown
	MuLogin                    // the owner has to log in to Spotify again
)

// MuFocus is where the keys go.
type MuFocus int

// The places of focus.
const (
	MuFocusSearch MuFocus = iota
	MuFocusList
)

// MuKey is a key the card knows.
type MuKey int

// The keys of the card.
const (
	MuEsc MuKey = iota
	MuEnter
	MuUp
	MuDown
	MuTab
	MuSpace
	MuBackspace
)

// MuReqKind is what the glue has to do.
type MuReqKind int

// The requests of the card.
const (
	MuNone MuReqKind = iota
	MuClose
	MuSearch
	MuPlay
	MuAdd
	MuToggle
	MuNext
	MuPrev
	MuConnect
	MuDisconnect
	MuVolume
)

// MuReq is one request.
type MuReq struct {
	Kind MuReqKind
	Text string   // the search text
	Row  MusicRow // the song to play or add
	Pct  int      // the volume
}

// MusicCard is the model.
type MusicCard struct {
	State   MuState
	Focus   MuFocus
	Draft   string
	Results []MusicRow
	Sel     int
	Msg     string // a line of trouble or "Tidak ada hasil."
	Snap    MusicSnap

	// OX and OY are where the card stands in its window (logical px); the glue sets them from the size
	// of the window, the drawing and the clicks use the same ones.
	OX, OY float64

	dragVol bool
}

// PointerAt turns a pointer position in device px of the window into the logical px of the card.
func (c *MusicCard) PointerAt(devX, devY, s float64) (x, y float64) {
	return devX/s - c.OX, devY/s - c.OY
}

// NewMusicCard opens a card with the keys going to the search box.
func NewMusicCard() *MusicCard { return &MusicCard{Focus: MuFocusSearch, OX: muMargin, OY: muMargin} }

// Typing says that the owner is writing in the search box: it has text. Space then is a space of
// the text and not "pause".
func (c *MusicCard) Typing() bool { return c.Focus == MuFocusSearch && c.Draft != "" }

// Update takes the newest snapshot of the player. A login problem shows the login state.
func (c *MusicCard) Update(s MusicSnap) {
	c.Snap = s
	switch {
	case s.Conn.Login && c.State != MuSearching:
		c.State, c.Msg = MuLogin, ""
	case !s.Conn.Login && c.State == MuLogin:
		c.State = MuOpen
	}
}

// SetResults shows the answer of a search (at most five rows) or its message.
func (c *MusicCard) SetResults(rows []MusicRow, msg string) {
	if len(rows) > muResults {
		rows = rows[:muResults]
	}
	c.Results, c.Sel = rows, 0
	switch {
	case msg != "":
		c.State, c.Msg = MuError, msg
	case len(rows) == 0:
		c.State, c.Msg = MuError, "Tidak ada hasil."
	default:
		c.State, c.Msg = MuResults, ""
	}
}

// Say shows a line of trouble (the answer of a play or add that failed).
func (c *MusicCard) Say(msg string) {
	if msg != "" && c.State != MuLogin {
		c.Msg = msg
		if c.State == MuOpen || c.State == MuSearching {
			c.State = MuError
		}
	}
}

// Type adds characters to the search box (the focus comes back to it).
func (c *MusicCard) Type(rs []rune) {
	for _, r := range rs {
		if unicode.IsControl(r) || len([]rune(c.Draft)) >= muMaxDraft {
			continue
		}
		c.Draft += string(r)
	}
	c.Focus = MuFocusSearch
	c.clearMsg()
}

func (c *MusicCard) clearMsg() {
	if c.State == MuError {
		c.State, c.Msg = MuOpen, ""
		if len(c.Results) > 0 {
			c.State = MuResults
		}
	}
}

// Paste adds the text of the clipboard (one line).
func (c *MusicCard) Paste(text string) {
	c.Type([]rune(strings.Join(strings.Fields(text), " ")))
}

// Key is the keyboard map: Esc closes; Enter searches (box) or plays the one marked (list);
// Up and Down choose a result; Tab moves between the box and the list; Space pauses or resumes
// only when the owner is not writing.
func (c *MusicCard) Key(k MuKey) MuReq {
	switch k {
	case MuEsc:
		return MuReq{Kind: MuClose}
	case MuBackspace:
		if c.Focus == MuFocusList {
			c.Focus = MuFocusSearch
		}
		if r := []rune(c.Draft); len(r) > 0 {
			c.Draft = string(r[:len(r)-1])
		}
		c.clearMsg()
	case MuSpace:
		if c.Typing() {
			c.Draft += " "
			return MuReq{}
		}
		if c.Focus == MuFocusList && len(c.Results) > 0 {
			return MuReq{Kind: MuToggle}
		}
		return MuReq{Kind: MuToggle}
	case MuEnter:
		if c.Focus == MuFocusList && c.Sel < len(c.Results) {
			return MuReq{Kind: MuPlay, Row: c.Results[c.Sel]}
		}
		if t := strings.TrimSpace(c.Draft); t != "" {
			c.State, c.Msg = MuSearching, ""
			return MuReq{Kind: MuSearch, Text: t}
		}
		if len(c.Results) > 0 && c.Sel < len(c.Results) {
			return MuReq{Kind: MuPlay, Row: c.Results[c.Sel]}
		}
	case MuUp:
		if len(c.Results) == 0 {
			return MuReq{}
		}
		if c.Focus == MuFocusSearch {
			return MuReq{}
		}
		if c.Sel > 0 {
			c.Sel--
		} else {
			c.Focus = MuFocusSearch
		}
	case MuDown:
		if len(c.Results) == 0 {
			return MuReq{}
		}
		if c.Focus == MuFocusSearch {
			c.Focus, c.Sel = MuFocusList, 0
		} else if c.Sel < len(c.Results)-1 {
			c.Sel++
		}
	case MuTab:
		if c.Focus == MuFocusSearch && len(c.Results) > 0 {
			c.Focus = MuFocusList
		} else {
			c.Focus = MuFocusSearch
		}
	}
	return MuReq{}
}

// Wheel moves the mark in the list of results (delta > 0 is up).
func (c *MusicCard) Wheel(delta int) {
	if len(c.Results) == 0 || delta == 0 {
		return
	}
	c.Focus = MuFocusList
	if delta > 0 {
		c.Sel = max(c.Sel-1, 0)
	} else {
		c.Sel = min(c.Sel+1, len(c.Results)-1)
	}
}

// ---- the layout ----

// MuLayout is where everything is, in logical px.
type MuLayout struct {
	Card                 Rect
	ConnIcon, ConnText   Rect
	ConnectBtn, CloseBtn Rect
	SearchBox, SearchBtn Rect
	Rows                 [muResults]Rect
	AddBtns              [muResults]Rect
	Cover, Title, Artist Rect
	Bar                  Rect
	TimeL, TimeR         Rect
	Prev, Toggle, Next   Rect
	VolIcon, VolBar      Rect
	QueueLabel           Rect
	QueueRows            [muQueue]Rect
	QueueMore            Rect
}

// Layout computes the geometry; it does not depend on the state, so the card keeps one size.
func (c *MusicCard) Layout() MuLayout {
	var l MuLayout
	l.Card = Rect{X: 0, Y: 0, W: MuW, H: MuH}
	inner := MuW - 2*muPad
	y := muPad
	l.ConnIcon = Rect{X: muPad, Y: y + 4, W: 16, H: 16}
	l.CloseBtn = Rect{X: MuW - muPad - 24, Y: y, W: 24, H: 24}
	l.ConnectBtn = Rect{X: l.CloseBtn.X - 6 - 104, Y: y, W: 104, H: 24}
	l.ConnText = Rect{X: muPad + 22, Y: y + 2, W: l.ConnectBtn.X - 6 - (muPad + 22), H: LineHeight}
	y += 34
	l.SearchBox = Rect{X: muPad, Y: y, W: inner - 32, H: 26}
	l.SearchBtn = Rect{X: MuW - muPad - 26, Y: y, W: 26, H: 26}
	y += 32
	for i := range l.Rows {
		l.Rows[i] = Rect{X: muPad, Y: y + float64(i)*muResultH, W: inner - 24, H: muResultH}
		l.AddBtns[i] = Rect{X: MuW - muPad - 22, Y: y + float64(i)*muResultH + 1, W: 22, H: muResultH - 2}
	}
	y += muResults*muResultH + 10
	l.Cover = Rect{X: muPad, Y: y, W: 72, H: 72}
	tx := muPad + 72 + 10
	tw := MuW - muPad - tx
	l.Title = Rect{X: tx, Y: y, W: tw, H: LineHeight}
	l.Artist = Rect{X: tx, Y: y + 22, W: tw, H: LineHeight}
	l.Bar = Rect{X: tx, Y: y + 50, W: tw, H: 6}
	l.TimeL = Rect{X: tx, Y: y + 56, W: 50, H: 16}
	l.TimeR = Rect{X: MuW - muPad - 50, Y: y + 56, W: 50, H: 16}
	y += 72 + 8
	l.Prev = Rect{X: muPad, Y: y, W: 36, H: 30}
	l.Toggle = Rect{X: muPad + 42, Y: y, W: 36, H: 30}
	l.Next = Rect{X: muPad + 84, Y: y, W: 36, H: 30}
	l.VolIcon = Rect{X: muPad + 134, Y: y + 7, W: 18, H: 16}
	l.VolBar = Rect{X: muPad + 160, Y: y + 11, W: MuW - muPad - (muPad + 160), H: 8}
	y += 38
	l.QueueLabel = Rect{X: muPad, Y: y, W: inner, H: LineHeight}
	y += 22
	for i := range l.QueueRows {
		l.QueueRows[i] = Rect{X: muPad, Y: y + float64(i)*muQueueH, W: inner, H: muQueueH}
	}
	l.QueueMore = Rect{X: muPad, Y: y + muQueue*muQueueH, W: inner, H: muQueueH}
	return l
}

// VolumeAt is the volume (0..100) that a click at x on the bar means.
func (l MuLayout) VolumeAt(x float64) int {
	return int(min(max((x-l.VolBar.X)/l.VolBar.W, 0), 1)*100 + 0.5)
}

// Click is a click at (x, y) in logical px (the glue divides device px by the scale).
func (c *MusicCard) Click(x, y float64) MuReq {
	l := c.Layout()
	conn := c.Snap.Conn
	switch {
	case l.CloseBtn.Contains(x, y):
		return MuReq{Kind: MuClose}
	case l.ConnectBtn.Contains(x, y):
		if conn.Kind == music.ConnOn || conn.Kind == music.ConnConnecting {
			return MuReq{Kind: MuDisconnect}
		}
		return MuReq{Kind: MuConnect}
	case l.SearchBox.Contains(x, y):
		c.Focus = MuFocusSearch
	case l.SearchBtn.Contains(x, y):
		c.Focus = MuFocusSearch
		if t := strings.TrimSpace(c.Draft); t != "" {
			c.State, c.Msg = MuSearching, ""
			return MuReq{Kind: MuSearch, Text: t}
		}
	case l.Prev.Contains(x, y):
		return MuReq{Kind: MuPrev}
	case l.Toggle.Contains(x, y):
		return MuReq{Kind: MuToggle}
	case l.Next.Contains(x, y):
		return MuReq{Kind: MuNext}
	case l.VolBar.Contains(x, y) || (Rect{X: l.VolBar.X - 4, Y: l.VolBar.Y - 8, W: l.VolBar.W + 8, H: l.VolBar.H + 16}).Contains(x, y):
		c.dragVol = true
		return MuReq{Kind: MuVolume, Pct: l.VolumeAt(x)}
	}
	for i, row := range c.Results {
		if i >= muResults {
			break
		}
		if l.AddBtns[i].Contains(x, y) {
			c.Focus, c.Sel = MuFocusList, i
			return MuReq{Kind: MuAdd, Row: row}
		}
		if l.Rows[i].Contains(x, y) {
			c.Focus, c.Sel = MuFocusList, i
			return MuReq{Kind: MuPlay, Row: row}
		}
	}
	if c.State == MuLogin && l.ConnText.Contains(x, y) {
		return MuReq{Kind: MuConnect}
	}
	return MuReq{}
}

// Drag follows the pointer while the volume bar is held.
func (c *MusicCard) Drag(x float64) MuReq {
	if !c.dragVol {
		return MuReq{}
	}
	return MuReq{Kind: MuVolume, Pct: c.Layout().VolumeAt(x)}
}

// Release ends a drag of the volume bar.
func (c *MusicCard) Release() { c.dragVol = false }

// Dragging reports whether the volume bar is held.
func (c *MusicCard) Dragging() bool { return c.dragVol }

// Strings is every text the card can show, for the check that the font has all of their characters.
func MusicCardStrings() []string {
	out := []string{"Cari lagu", "Ketik judul lalu Enter", "Tidak ada hasil.", "Mencari…", "Antrean", "Antrean kosong", "Masuk ke Spotify",
		"Connect", "Disconnect", "Putuskan", "Sambungkan", "Belum ada lagu yang diputar", "dan 99 lagi", "0:00", "9:59",
		"Antrean Spotify tidak bisa dibaca; ini hanya lagu yang kamu tambahkan lewat Tunas.", "Tambah ke antrean", "Volume"}
	out = append(out, music.QueueNote)
	for _, code := range []string{music.ErrNoPremium, music.ErrNoWidevine, music.ErrAuth, music.ErrConnectHang, music.ErrNetwork,
		music.ErrPlayback, music.ErrHost, music.ErrPort, music.ErrQuota, music.ErrNoDevice, "lain"} {
		out = append(out, music.Message(code))
	}
	for _, st := range []music.Status{{State: music.Mati}, {State: music.Mulai}, {State: music.Siap}, {State: music.Memutar}, {State: music.Jeda},
		{State: music.Galat, NeedLogin: true}, {State: music.Galat, Code: music.ErrNetwork}} {
		out = append(out, music.ConnLine(st).Text)
	}
	return out
}
