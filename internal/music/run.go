package music

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/jokes"
)

// safeCover is the picture fetcher of Fase 14 with the host allow-list of the covers: https
// only, no private address, at most 1 MB and 4000 px, a short timeout, nothing on the disk.
func safeCover(ctx context.Context, rawURL string) ([]byte, error) {
	f := jokes.NewFetcher()
	f.AllowHost = CoverHostAllowed
	img, err := f.Fetch(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	if _, err := jokes.CheckDecodable(img.Data); err != nil {
		return nil, err
	}
	return img.Data, nil
}

// Cover returns the cover picture of url from the memory cache or the safe fetcher. A cover that
// fails to come in time is not waited for: the caller shows the card without it. The address is
// never logged.
func (s *Service) Cover(ctx context.Context, rawURL string) ([]byte, bool) {
	if rawURL == "" {
		return nil, false
	}
	if b, ok := s.covers.Get(rawURL); ok {
		return b, true
	}
	b, err := s.fetch(ctx, rawURL)
	if err != nil {
		s.log.Debug("music cover not used") // no address, no reason text
		return nil, false
	}
	s.covers.Put(rawURL, b)
	return b, true
}

// Now is the song that plays or is paused (ok false when none). It lives in memory only.
func (s *Service) Now() (NowPlaying, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.np, s.hasNP && (s.state == Memutar || s.state == Jeda)
}

// Command runs a line of /musik (the commands of 22b, kept as aliases) and returns the text for the bubble.
func (s *Service) Command(ctx context.Context, args string) string {
	return s.Run(ctx, ParseCommand(args))
}

// Slash runs "/name args" of the chat box.
func (s *Service) Slash(ctx context.Context, name, args string) string {
	return s.Run(ctx, ParseSlash(name, args))
}

func (s *Service) connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == Siap || s.state == Memutar || s.state == Jeda
}

const notConnected = "Musik belum tersambung. Ketik /connect dulu."

// firstResult is the first hit of a search text.
func (s *Service) firstResult(ctx context.Context, text string) (Track, string) {
	if _, ok := s.device(); !ok {
		s.Connect(false)
		return Track{}, "Menyambung ke Spotify dulu. Ulangi perintahnya sebentar lagi."
	}
	rs, msg := s.Search(ctx, text)
	switch {
	case msg != "":
		return Track{}, msg
	case len(rs) == 0:
		return Track{}, "Tidak ada hasil."
	}
	return rs[0], ""
}

// Run executes a parsed command. The result is the text for the bubble; it holds titles, which
// are shown but never logged.
func (s *Service) Run(ctx context.Context, c Cmd) string {
	pick := func() (Track, string) {
		if c.Text != "" && strings.HasPrefix(c.Text, "spotify:track:") { // a link: no search
			return Track{Title: "lagu dari tautan", URI: c.Text}, ""
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		n := max(c.N, 1)
		if len(s.results) == 0 {
			return Track{}, "Cari dulu: /search <kata>."
		}
		if n > len(s.results) {
			return Track{}, fmt.Sprintf("Pilih nomor 1 sampai %d.", len(s.results))
		}
		return s.results[n-1], ""
	}
	played := func(tr Track) string {
		if m := s.Play(ctx, tr.URI); m != "" {
			return m
		}
		return "Memutar: " + tr.Title + " · " + tr.Artist
	}
	switch c.Kind {
	case KUsage:
		return c.Text
	case KHelp:
		return Help
	case KNow:
		return s.nowText()
	case KPanel: // the card opens in the overlay; a caller without a card gets the song
		return s.nowText()
	case KSearch:
		if _, ok := s.device(); !ok {
			s.Connect(false)
			return "Menyambung ke Spotify dulu. Ulangi pencarian sebentar lagi."
		}
		rs, msg := s.Search(ctx, c.Text)
		switch {
		case msg != "":
			return msg
		case len(rs) == 0:
			return "Tidak ada hasil."
		}
		return FormatResults(rs)
	case KPlay:
		tr, msg := pick()
		if msg != "" {
			return msg
		}
		return played(tr)
	case KPlayText:
		tr, msg := s.firstResult(ctx, c.Text)
		if msg != "" {
			return msg
		}
		return played(tr)
	case KQueue:
		tr, msg := pick()
		if msg != "" {
			return msg
		}
		if m := s.Queue(ctx, tr); m != "" {
			return m
		}
		return "Ditambah ke antrean: " + tr.Title
	case KAdd:
		tr, msg := s.firstResult(ctx, c.Text)
		if msg != "" {
			return msg
		}
		if m := s.Queue(ctx, tr); m != "" {
			return m
		}
		return "Ditambah ke antrean: " + tr.Title + " · " + tr.Artist
	case KQueueView:
		return s.QueueView(ctx)
	case KPause, KResume, KNext, KPrev, KVolume:
		if !s.connected() {
			return notConnected
		}
		switch c.Kind {
		case KPause:
			s.send(map[string]any{"cmd": "pause"})
			return "Dijeda."
		case KResume:
			s.send(map[string]any{"cmd": "resume"})
			return "Dilanjutkan."
		case KNext:
			s.Next()
			return "Berikutnya."
		case KPrev:
			s.Previous()
			return "Sebelumnya."
		}
		s.SetVolume(float64(c.N) / 100)
		return fmt.Sprintf("Volume %d%%.", c.N)
	case KVolumeShow:
		s.mu.Lock()
		v := s.vol
		s.mu.Unlock()
		if v < 0 {
			return "Volume belum diatur dari Tunas. Pakai /volume <0-100>."
		}
		return fmt.Sprintf("Volume %d%%.", v)
	case KShuffle:
		return s.shuffle(ctx, c.N)
	case KRepeat:
		return s.repeat(ctx, c.Text)
	case KConnect:
		if s.connected() {
			return "Sudah terhubung ke Spotify."
		}
		s.Connect(false)
		return "Menyambung ke Spotify…"
	case KContinue:
		s.Continue(ctx)
		return "Memindahkan musikmu ke Tunas…"
	case KClose, KDisconnect:
		go s.Close()
		return "Pemutar ditutup. Musik berhenti dan perangkat Tunas lepas dari Spotify."
	}
	return Help
}

func (s *Service) nowText() string {
	np, ok := s.Now()
	if ok {
		return np.Format(s.now())
	}
	switch st := s.Status(); st.State {
	case Mati:
		return "Musik mati. Ketik /connect, atau cari: /search <kata>."
	case Mulai:
		return "Musik sedang menyambung. Tunggu sebentar."
	case Galat:
		return Message(st.Code)
	}
	return "Tunas siap, belum ada lagu. Cari lagu: /search <kata>."
}

// ModesAvailable says whether the repeat and shuffle buttons may show: they do until Spotify refuses.
func (s *Service) ModesAvailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.modesDenied
}

// modeCall sets repeat or shuffle through the Web API (the SDK has no method for them). A 403 means
// that Spotify does not give these two to this app: it is remembered and the buttons go away.
func (s *Service) modeCall(ctx context.Context, path string, q url.Values) string {
	status, _, err := s.call(ctx, http.MethodPut, path, q, nil)
	if err == nil && status == http.StatusForbidden {
		s.mu.Lock()
		s.modesDenied = true
		s.mu.Unlock()
		return ModesDenied
	}
	return s.reply(status, err)
}

// ToggleShuffle turns shuffle on when the player has it off and the other way round; the state it
// reads is the one the page reported, not a copy kept here.
func (s *Service) ToggleShuffle(ctx context.Context) string {
	np, _ := s.Now()
	return s.shuffle(ctx, map[bool]int{true: 0, false: 1}[np.Shuffle])
}

// CycleRepeat moves repeat to the next mode: off, context, track, off.
func (s *Service) CycleRepeat(ctx context.Context) string {
	np, _ := s.Now()
	return s.repeat(ctx, NextRepeat(np.Repeat))
}

func (s *Service) shuffle(ctx context.Context, n int) string {
	id, ok := s.device()
	if !ok {
		return notConnected
	}
	on := n == 1
	if n < 0 { // a toggle: the state is the one the page reported
		np, _ := s.Now()
		on = !np.Shuffle
	}
	if m := s.modeCall(ctx, "/me/player/shuffle", url.Values{"state": {fmt.Sprint(on)}, "device_id": {id}}); m != "" {
		return m
	}
	s.mu.Lock()
	s.shuf = on
	s.mu.Unlock()
	return ShuffleText(on) + "."
}

func (s *Service) repeat(ctx context.Context, mode string) string {
	id, ok := s.device()
	if !ok {
		return notConnected
	}
	if m := s.modeCall(ctx, "/me/player/repeat", url.Values{"state": {mode}, "device_id": {id}}); m != "" {
		return m
	}
	return map[string]string{RepeatOff: "Ulangi: mati.", RepeatTrack: "Ulangi: lagu ini.", RepeatContext: "Ulangi: daftar putar atau album."}[mode]
}

// QueueView is the text of /queue. The Web API queue is read when Spotify lets the app; when it
// does not (the endpoint is not available to the app, or it answers with an error other than a
// login or quota problem), the list of what was added through /add is shown with a clear note.
func (s *Service) QueueView(ctx context.Context) string {
	if !s.connected() {
		return notConnected
	}
	status, b, err := s.call(ctx, http.MethodGet, "/me/player/queue", nil, nil)
	if err != nil {
		if isReauth(err) {
			s.setState(Galat, ErrAuth)
			return Message(ErrAuth)
		}
		return s.localQueue()
	}
	switch status {
	case http.StatusUnauthorized:
		return Message(ErrAuth)
	case http.StatusTooManyRequests:
		return Message(ErrQuota)
	}
	if status != http.StatusOK {
		return s.localQueue()
	}
	cur, rows, ok := ParseQueue(b)
	if !ok {
		return s.localQueue()
	}
	return FormatQueue(cur, rows, "")
}

// queueFresh is how long a read of the queue is reused. The card asked for the queue twice within
// 7 ms (the song changed and the add finished); the second read is the same answer.
const queueFresh = 1500 * time.Millisecond

type queueCache struct {
	at    time.Time
	rows  []Track
	local bool
	ok    bool
}

// QueueStats counts a queue without showing any of it: how many items, how many different URIs, and how
// many are the song that plays now. These three numbers are what goes in the log (never a title).
func QueueStats(cur *Track, rows []Track) (n, distinct, sameAsCurrent int) {
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.URI] = true
		if cur != nil && cur.URI != "" && r.URI == cur.URI {
			sameAsCurrent++
		}
	}
	return len(rows), len(seen), sameAsCurrent
}

// QueueRows is the queue for the card: the songs after the one playing (never the one playing), from
// Spotify when it lets the app read it, else the local list of /add with local true. The rows are what
// Spotify answered, as they are: a repeated song is shown repeated. Reads that come together or within
// queueFresh share one call; a song added through Queue makes the next read go out again.
func (s *Service) QueueRows(ctx context.Context) (rows []Track, local bool, ok bool) {
	if !s.connected() {
		return nil, false, false
	}
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if c := s.qcache; !c.at.IsZero() && s.now().Sub(c.at) < queueFresh && s.now().Sub(c.at) >= 0 {
		return append([]Track(nil), c.rows...), c.local, c.ok
	}
	rows, local, ok = s.readQueue(ctx)
	s.qcache = queueCache{at: s.now(), rows: append([]Track(nil), rows...), local: local, ok: ok}
	return rows, local, ok
}

func (s *Service) readQueue(ctx context.Context) (rows []Track, local bool, ok bool) {
	status, b, err := s.call(ctx, http.MethodGet, "/me/player/queue", nil, nil)
	if err == nil && status == http.StatusOK {
		if cur, r, parsed := ParseQueue(b); parsed {
			n, distinct, same := QueueStats(cur, r)
			s.log.Info("music queue read", "items", n, "distinct", distinct, "same_as_playing", same)
			return r, false, true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Track(nil), s.added...), true, true
}

func (s *Service) localQueue() string {
	s.mu.Lock()
	rows := append([]Track(nil), s.added...)
	np, has := s.np, s.hasNP
	s.mu.Unlock()
	var cur *Track
	if has {
		cur = &Track{Title: np.Title, Artist: np.Artist}
	}
	return FormatQueue(cur, rows, QueueNote)
}

// ParseQueue reads the answer of GET /me/player/queue: the song playing and the songs after it.
func ParseQueue(b []byte) (cur *Track, rows []Track, ok bool) {
	type item struct {
		Name    string `json:"name"`
		URI     string `json:"uri"`
		Artists []struct {
			Name string `json:"name"`
		} `json:"artists"`
	}
	var r struct {
		Current *item  `json:"currently_playing"`
		Queue   []item `json:"queue"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, nil, false
	}
	conv := func(i item) Track {
		a := ""
		if len(i.Artists) > 0 {
			a = i.Artists[0].Name
		}
		return Track{Title: i.Name, Artist: a, URI: i.URI}
	}
	if r.Current != nil && r.Current.Name != "" {
		t := conv(*r.Current)
		cur = &t
	}
	for _, i := range r.Queue {
		rows = append(rows, conv(i))
	}
	return cur, rows, true
}
