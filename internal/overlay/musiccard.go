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
	MuH        = 398.0
	muPad      = 10.0
	muResults  = 4 // rows of search results
	muQueue    = 4 // rows of the queue
	muResultH  = 20.0
	muQueueH   = 18.0
	muMaxDraft = 80
)

// MusicRow is a song in a list (a result or a queue row). It lives in memory only.
type MusicRow struct {
	Title, Artist, URI string
	Locked             bool // handed to Spotify: cannot be removed
	FromSpotify        bool // in the queue of Spotify but not put there by Tunas
}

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
	Shuffle   bool   // the real state of the player
	Repeat    string // music.RepeatOff, RepeatContext or RepeatTrack
	Modes     bool   // Spotify lets this app set them: the two buttons show
	Taken     bool   // another device plays: Tunas stopped (Fase 22g, C)
	Silent    bool   // playing but no sound (Fase 22g, A)
	GaveUp    bool   // the repairs of the sound did not help: "Sambungkan ulang"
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
	MuFocusQueue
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
	MuDelete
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
	MuShuffle
	MuRepeat
	MuReclaim
	MuRemove // Pct: the row of the queue
	MuClear
	MuUndo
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

	dragVol  bool
	q        muQueueUI
	pressed  MuReq // the button held down, until the mouse button goes up
	busyKind MuReqKind
	busyURI  string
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
		if c.q.swipe.Active() { // Esc cancels the drag that is going on, and nothing else
			c.q.swipe.Cancel()
			return MuReq{}
		}
		return MuReq{Kind: MuClose}
	case MuDelete:
		if c.Typing() {
			return MuReq{}
		}
		return c.removeSel()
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
		if c.Focus == MuFocusQueue {
			c.q.sel, c.q.hover = max(c.q.sel-1, 1), 0
			return MuReq{}
		}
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
		if c.Focus == MuFocusQueue {
			c.q.sel, c.q.hover = min(c.q.sel+1, max(min(len(c.Snap.Queue), muQueue), 1)), 0
			return MuReq{}
		}
		if len(c.Results) == 0 {
			return MuReq{}
		}
		if c.Focus == MuFocusSearch {
			c.Focus, c.Sel = MuFocusList, 0
		} else if c.Sel < len(c.Results)-1 {
			c.Sel++
		}
	case MuTab:
		n := min(len(c.Snap.Queue), muQueue)
		switch {
		case c.Focus == MuFocusSearch && len(c.Results) > 0:
			c.Focus = MuFocusList
		case (c.Focus == MuFocusSearch || c.Focus == MuFocusList) && n > 0:
			c.Focus = MuFocusQueue
			if c.q.sel == 0 {
				c.q.sel = 1
			}
		default:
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
	Shuffle, Repeat      Rect
	ModeText             Rect // "Acak: nyala · Ulang: lagu", on the line of the queue label
	VolIcon, VolBar      Rect
	Alert                Rect // the box that takes the place of the cover and the song while another device plays or nothing is heard
	NoticeBtn            Rect // the button of the notice that takes the place of the song: reclaim, reconnect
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
	l.Alert = Rect{X: muPad, Y: y, W: inner, H: 72}
	l.NoticeBtn = Rect{X: MuW - muPad - 6 - 146, Y: y + 8, W: 146, H: 26}
	l.TimeL = Rect{X: tx, Y: y + 56, W: 50, H: 16}
	l.TimeR = Rect{X: MuW - muPad - 50, Y: y + 56, W: 50, H: 16}
	y += 72 + 8
	l.Prev = Rect{X: muPad, Y: y, W: 32, H: 30}
	l.Toggle = Rect{X: muPad + 34, Y: y, W: 32, H: 30}
	l.Next = Rect{X: muPad + 68, Y: y, W: 32, H: 30}
	l.Shuffle = Rect{X: muPad + 104, Y: y, W: 32, H: 30}
	l.Repeat = Rect{X: muPad + 138, Y: y, W: 32, H: 30}
	l.VolIcon = Rect{X: muPad + 180, Y: y + 7, W: 18, H: 16}
	l.VolBar = Rect{X: muPad + 206, Y: y + 11, W: MuW - muPad - (muPad + 206), H: 8}
	y += 38
	l.QueueLabel = Rect{X: muPad, Y: y, W: inner, H: LineHeight}
	l.ModeText = Rect{X: MuW - muPad - 200, Y: y, W: 200, H: LineHeight}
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

// muHit is what a point on the card means: the request, and what the click does to the focus.
type muHit struct {
	Req      MuReq
	Focus    MuFocus
	Sel      int
	SetFocus bool
	Drag     bool // the volume bar: it acts on the press and follows the pointer
	SwipeRow int  // 1 + the row of the queue that is pressed (a drag may remove it), 0 for none
}

// hit says what the point (x, y) of the card means. It changes nothing.
func (c *MusicCard) hit(x, y float64) muHit {
	l := c.Layout()
	conn := c.Snap.Conn
	off := c.Snap.Taken // another device plays: the controls of the song do nothing and are drawn faint
	switch {
	case l.CloseBtn.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuClose}}
	case c.Snap.Taken && l.NoticeBtn.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuReclaim}}
	case c.Snap.GaveUp && !c.Snap.Taken && l.NoticeBtn.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuConnect}}
	case off && (l.Prev.Contains(x, y) || l.Toggle.Contains(x, y) || l.Next.Contains(x, y) || l.Shuffle.Contains(x, y) || l.Repeat.Contains(x, y)):
		return muHit{}
	case l.ConnectBtn.Contains(x, y):
		if conn.Kind == music.ConnOn || conn.Kind == music.ConnConnecting {
			return muHit{} // connected: there is nothing to press here (the tray has Putuskan)
		}
		return muHit{Req: MuReq{Kind: MuConnect}}
	case l.SearchBox.Contains(x, y):
		return muHit{Focus: MuFocusSearch, SetFocus: true}
	case l.SearchBtn.Contains(x, y):
		h := muHit{Focus: MuFocusSearch, SetFocus: true}
		if t := strings.TrimSpace(c.Draft); t != "" {
			h.Req = MuReq{Kind: MuSearch, Text: t}
		}
		return h
	case l.Prev.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuPrev}}
	case l.Toggle.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuToggle}}
	case l.Next.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuNext}}
	case c.Snap.Modes && l.Shuffle.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuShuffle}}
	case c.Snap.Modes && l.Repeat.Contains(x, y):
		return muHit{Req: MuReq{Kind: MuRepeat}}
	case l.VolBar.Contains(x, y) || (Rect{X: l.VolBar.X - 4, Y: l.VolBar.Y - 8, W: l.VolBar.W + 8, H: l.VolBar.H + 16}).Contains(x, y):
		return muHit{Req: MuReq{Kind: MuVolume, Pct: l.VolumeAt(x)}, Drag: true}
	}
	if c.UndoShowing() && l.UndoBtn().Contains(x, y) {
		return muHit{Req: MuReq{Kind: MuUndo}}
	}
	if c.hasRemovable() && l.ClearBtn().Contains(x, y) {
		return muHit{Req: MuReq{Kind: MuClear}}
	}
	if i := c.queueRowAt(l, x, y); i >= 0 {
		if l.QueueDel(i).Contains(x, y) && c.Removable(i) {
			return muHit{Req: MuReq{Kind: MuRemove, Pct: i}}
		}
		return muHit{SwipeRow: i + 1}
	}
	for i, row := range c.Results {
		if i >= muResults {
			break
		}
		if l.AddBtns[i].Contains(x, y) {
			return muHit{Req: MuReq{Kind: MuAdd, Row: row}, Focus: MuFocusList, Sel: i, SetFocus: true}
		}
		if l.Rows[i].Contains(x, y) {
			return muHit{Req: MuReq{Kind: MuPlay, Row: row}, Focus: MuFocusList, Sel: i, SetFocus: true}
		}
	}
	if c.State == MuLogin && l.ConnText.Contains(x, y) {
		return muHit{Req: MuReq{Kind: MuConnect}}
	}
	return muHit{}
}

// sameAction tells whether two requests are the same button of the same row.
func sameAction(a, b MuReq) bool {
	return a.Kind == b.Kind && a.Row.URI == b.Row.URI && a.Text == b.Text && a.Pct == b.Pct
}

// Click is the press of the button at (x, y) in logical px (the glue divides device px by the scale).
// Only the volume bar acts on the press; every other button acts when the button is released over the
// same place (ClickUp), so one click is one action (Fase 22f).
func (c *MusicCard) Click(x, y float64) MuReq {
	h := c.hit(x, y)
	if h.SetFocus {
		c.Focus = h.Focus
		if h.Focus == MuFocusList {
			c.Sel = h.Sel
		}
	}
	if h.Drag {
		c.dragVol = true
		c.pressed = MuReq{}
		return h.Req
	}
	if h.SwipeRow > 0 {
		i := h.SwipeRow - 1
		c.pressed = MuReq{}
		c.q.sel = i + 1
		c.Focus = MuFocusQueue
		if !c.Removable(i) { // a song that was handed over, or that is not ours: it shakes a little and says why
			c.shake(i)
			c.Say(lockedSay(c.Snap.Queue[i]))
			return MuReq{}
		}
		c.q.swipe.Begin(i, x, y, c.Layout().QueueRows[i].W)
		return MuReq{}
	}
	c.pressed = h.Req
	return MuReq{}
}

// Pressed says that the button of this request is held down (it is drawn as pressed).
func (c *MusicCard) Pressed() MuReq { return c.pressed }

// ClickUp is the release of the mouse button. It returns the request only when the pointer is still on
// the button that was pressed.
func (c *MusicCard) ClickUp(x, y float64) MuReq {
	if c.q.swipe.Active() {
		row := c.q.swipe.Row()
		if remove, _ := c.q.swipe.End(x, y); remove && c.Removable(row) {
			return MuReq{Kind: MuRemove, Pct: row}
		}
		return MuReq{}
	}
	p := c.pressed
	c.pressed = MuReq{}
	if p.Kind == MuNone {
		return MuReq{}
	}
	h := c.hit(x, y)
	if !sameAction(p, h.Req) {
		return MuReq{}
	}
	if h.Req.Kind == MuSearch {
		c.State, c.Msg = MuSearching, ""
	}
	if h.Req.Kind == MuClear { // two steps: the first click asks, the second within three seconds does it
		if !c.ClearAsking() {
			c.q.clearUntil = c.now().Add(muClearAsk)
			return MuReq{}
		}
		c.q.clearUntil = time.Time{}
	}
	return h.Req
}

// Busy says that the request of this row is out and its answer has not come: the button shows it and a
// second click on it does nothing.
func (c *MusicCard) Busy(k MuReqKind, uri string) bool {
	return c.busyKind == k && c.busyURI == uri && k != MuNone
}

// SetBusy marks the request of a row as out; ClearBusy when its answer came.
func (c *MusicCard) SetBusy(k MuReqKind, uri string) { c.busyKind, c.busyURI = k, uri }

// ClearBusy ends the busy state.
func (c *MusicCard) ClearBusy() { c.busyKind, c.busyURI = MuNone, "" }

// Drag follows the pointer while the volume bar is held.
func (c *MusicCard) Drag(x, y float64) MuReq {
	if c.q.swipe.Active() {
		c.q.swipe.Move(x, y)
		return MuReq{}
	}
	if !c.dragVol {
		return MuReq{}
	}
	return MuReq{Kind: MuVolume, Pct: c.Layout().VolumeAt(x)}
}

// Release ends a drag of the volume bar.
func (c *MusicCard) Release() { c.dragVol = false; c.q.swipe.Cancel() }

// Dragging reports whether the volume bar is held.
func (c *MusicCard) Dragging() bool { return c.dragVol || c.q.swipe.Active() }

// Strings is every text the card can show, for the check that the font has all of their characters.
func MusicCardStrings() []string {
	out := []string{"Cari lagu", "Ketik judul lalu Enter", "Tidak ada hasil.", "Mencari…", "Antrean", "Antrean kosong", "Masuk ke Spotify",
		"Connect", "Disconnect", "Putuskan", "Sambungkan", "Belum ada lagu yang diputar", "dan 99 lagi", "0:00", "9:59",
		"Antrean Spotify tidak bisa dibaca; ini hanya lagu yang kamu tambahkan lewat Tunas.", "Tambah ke antrean", "Volume", music.TakenOverCard1, music.TakenOverCard2, "Ambil alih kembali", muTxtTakenHead, "Senyap", "Cek perangkat keluaran dan mixer volume Windows.", "Sambungkan ulang", muTxtFromSpotify, muTxtUndo, muTxtClear, muTxtSure, lockedSay(MusicRow{}), lockedSay(MusicRow{FromSpotify: true}), music.RepeatText(music.RepeatOff), music.RepeatText(music.RepeatContext), music.RepeatText(music.RepeatTrack), music.ShuffleText(true), music.ShuffleText(false), " · "}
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

// muGate is the key of one action: the same action twice within muSameAction is one action. It guards
// against a double event (key repeat, a double press) as well as a hand that is quick (Fase 22f).
const muSameAction = 400 * time.Millisecond

// ActionGate lets an action through once per muSameAction.
type ActionGate struct {
	last MuReq
	at   time.Time
}

// Allow says whether the request may run now. The volume and the close button always may.
func (g *ActionGate) Allow(r MuReq, now time.Time) bool {
	if r.Kind == MuNone {
		return false
	}
	if r.Kind == MuVolume || r.Kind == MuClose || r.Kind == MuRemove { // a removal is its own event: a held key never repeats it
		return true
	}
	if sameAction(g.last, r) && now.Sub(g.at) < muSameAction && !now.Before(g.at) {
		return false
	}
	g.last, g.at = r, now
	return true
}
