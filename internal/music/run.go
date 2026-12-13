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
	if _, ok := s.device(); !ok && !(s.remote && s.wakeOK(ctx)) {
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
	case KRemove:
		return s.Remove(c.N)
	case KClear:
		return s.Clear(c.N == 1)
	case KUndo:
		return s.Undo()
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

// QueueRow is one row of the queue as the card and /queue show it.
type QueueRow struct {
	Track
	Locked      bool // handed to Spotify: it cannot be removed
	FromSpotify bool // in the queue of Spotify but not put there by Tunas (for example from the phone): it cannot be removed
}

// QueueList is the queue: first the songs of Tunas (the locked ones marked), then, apart, what Spotify
// has in its own queue that did not come from Tunas. spotifyOK is false when Spotify's queue cannot be read.
func (s *Service) QueueList(ctx context.Context) (rows []QueueRow, spotifyOK bool) {
	items := s.tq.Items()
	handed := 0
	for _, it := range items {
		rows = append(rows, QueueRow{Track: it.Track, Locked: it.Handed})
		if it.Handed {
			handed++
		}
	}
	if !s.connected() {
		return rows, false
	}
	sp, ok := s.spotifyQueue(ctx)
	if !ok {
		return rows, false
	}
	// the songs that Tunas handed over are the first ones of Spotify's queue: they are shown above, as locked
	skip := 0
	for skip < len(sp) && skip < handed {
		skip++
	}
	for _, t := range sp[skip:] {
		rows = append(rows, QueueRow{Track: t, Locked: true, FromSpotify: true})
	}
	return rows, true
}

// QueueView is the text of /queue: the numbered songs of Tunas, and apart the ones that come from Spotify.
func (s *Service) QueueView(ctx context.Context) string {
	if !s.connected() {
		return notConnected
	}
	rows, ok := s.QueueList(ctx)
	var b strings.Builder
	n := 0
	for _, r := range rows {
		if r.FromSpotify {
			continue
		}
		n++
		if n == 1 {
			b.WriteString("Antrean Tunas:\n")
		}
		if n > MaxQueueRows {
			continue
		}
		lock := ""
		if r.Locked {
			lock = " (sudah diserahkan ke Spotify)"
		}
		fmt.Fprintf(&b, "%d. %s · %s%s\n", n, r.Title, r.Artist, lock)
	}
	if n > MaxQueueRows {
		fmt.Fprintf(&b, "dan %d lagi\n", n-MaxQueueRows)
	}
	if n == 0 {
		b.WriteString("Antrean Tunas kosong. Tambah lagu dengan /add <judul>.\n")
	} else {
		b.WriteString("Hapus dengan /remove <nomor> atau /clear.\n")
	}
	if !ok {
		b.WriteString("Antrean Spotify tidak bisa dibaca; hanya antrean Tunas yang tampil.")
		return strings.TrimRight(b.String(), "\n")
	}
	first := true
	for _, r := range rows {
		if !r.FromSpotify {
			continue
		}
		if first {
			b.WriteString("Dari Spotify (tidak bisa dihapus dari sini):\n")
			first = false
		}
		fmt.Fprintf(&b, "- %s · %s\n", r.Title, r.Artist)
	}
	return strings.TrimRight(b.String(), "\n")
}

// Remove takes out song number n (from 1) of the queue of Tunas. A locked song is explained, not an error.
func (s *Service) Remove(n int) string {
	if n < 1 || n > s.tq.Len() {
		return fmt.Sprintf("Nomor %d tidak ada. Lihat /queue (1 sampai %d).", n, s.tq.Len())
	}
	if _, err := s.tq.Remove(n-1, s.now()); err != nil {
		if err == ErrHandedOff {
			return "Lagu itu sudah diserahkan ke Spotify dan tidak bisa dihapus lagi."
		}
		return err.Error()
	}
	return fmt.Sprintf("Dihapus. /undo dalam %d detik untuk mengembalikannya.", int(UndoFor/time.Second))
}

// RemoveRow removes the song the card shows at row i (from 0). The card may be a moment behind the queue, so the
// song is found by its URI when the row moved; a click never removes another song.
func (s *Service) RemoveRow(i int, uri string) string {
	if _, err := s.tq.RemoveURI(i, uri, s.now()); err != nil {
		if err == ErrHandedOff {
			return "Lagu itu sudah diserahkan ke Spotify dan tidak bisa dihapus lagi."
		}
		return "Antrean sudah berubah. Coba lagi."
	}
	return "Dihapus. /undo dalam 5 detik untuk mengembalikannya."
}

// Clear empties the queue of Tunas in two steps: the first call asks, the second within 15 s does it.
func (s *Service) Clear(confirm bool) string {
	n := s.tq.Len()
	if n == 0 {
		return "Antrean Tunas sudah kosong."
	}
	s.mu.Lock()
	asked := s.clearAsk
	if !confirm {
		s.clearAsk = s.now()
		s.mu.Unlock()
		return fmt.Sprintf("Yakin mengosongkan %d lagu? Ketik /clear ya dalam 15 detik.", n)
	}
	s.clearAsk = time.Time{}
	ok := !asked.IsZero() && s.now().Sub(asked) <= 15*time.Second
	s.mu.Unlock()
	if !ok {
		return "Ketik /clear dulu, lalu /clear ya."
	}
	return fmt.Sprintf("%d lagu dihapus dari antrean Tunas.", s.tq.Clear())
}

// ClearNow empties the queue of Tunas at once: the card asked twice before it calls this.
func (s *Service) ClearNow() int { return s.tq.Clear() }

// Undo takes back the last removal (within UndoFor).
func (s *Service) Undo() string {
	if err := s.tq.Undo(s.now()); err != nil {
		return "Tidak ada hapus yang bisa diurungkan."
	}
	return "Dikembalikan."
}

// queueFresh is how long a read of the queue is reused. The card asked for the queue twice within
// 7 ms (the song changed and the add finished); the second read is the same answer.
const queueFresh = 1500 * time.Millisecond

type queueCache struct {
	at   time.Time
	rows []Track
	ok   bool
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

// spotifyQueue is the queue of Spotify, as it answered: the songs after the one playing. Reads that come
// together or within queueFresh share one call; a song handed over makes the next read go out again.
func (s *Service) spotifyQueue(ctx context.Context) ([]Track, bool) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if c := s.qcache; !c.at.IsZero() && s.now().Sub(c.at) < queueFresh && s.now().Sub(c.at) >= 0 {
		return append([]Track(nil), c.rows...), c.ok
	}
	status, b, err := s.call(ctx, http.MethodGet, "/me/player/queue", nil, nil)
	var rows []Track
	ok := false
	if err == nil && status == http.StatusOK {
		if cur, r, parsed := ParseQueue(b); parsed {
			n, distinct, same := QueueStats(cur, r)
			s.mu.Lock()
			rep, shuf := s.np.Repeat, s.np.Shuffle // what the player says (the SDK), as an enum and a flag
			s.mu.Unlock()
			s.log.Info("music queue read", "items", n, "distinct", distinct, "same_as_playing", same, "repeat", rep, "shuffle", shuf)
			s.qRepeatTrack, s.qNoNext = false, false
			if n > 1 && distinct == 1 && same == n {
				// Only copies of the song that plays. Tunas sends one uri and never adds to the queue of Spotify
				// (log: no POST /me/player/queue), repeat is off (repeat probe): it is the filler of Spotify for a
				// song that plays without a list, not a queue. It is folded, and the log line above keeps the evidence.
				if s.repeatProbe(ctx) {
					s.qRepeatTrack = true
				} else {
					s.qNoNext = true
				}
				r = nil
			}
			rows, ok = r, true
		}
	}
	s.qcache = queueCache{at: s.now(), rows: append([]Track(nil), rows...), ok: ok}
	return rows, ok
}

// repeatProbe asks the account (GET /me/player) what repeat and shuffle are, only when the queue showed the same
// song many times, and at most once a minute. It logs enums only. It returns true when repeat is "track": then the
// copies are explained.
func (s *Service) repeatProbe(ctx context.Context) bool {
	if now := s.now(); !s.repeatAt.IsZero() && now.Sub(s.repeatAt) < time.Minute {
		return s.repeatWas
	}
	s.repeatAt = s.now()
	status, b, err := s.call(ctx, http.MethodGet, "/me/player", nil, nil)
	if err != nil || status != http.StatusOK {
		return false
	}
	var p struct {
		Repeat  string `json:"repeat_state"`
		Shuffle bool   `json:"shuffle_state"`
	}
	if json.Unmarshal(b, &p) != nil {
		return false
	}
	switch p.Repeat {
	case "off", "track", "context":
	default:
		p.Repeat = "?"
	}
	s.log.Info("music repeat probe", "repeat_state", p.Repeat, "shuffle_state", p.Shuffle)
	s.repeatWas = p.Repeat == "track"
	return s.repeatWas
}

// RepeatingTrack says that the queue of Spotify is only the repeat of the song that plays ("Mengulang lagu").
func (s *Service) RepeatingTrack() bool {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	return s.qRepeatTrack
}

// NoNextSong says that Spotify listed only copies of the playing song: there is no song after it.
func (s *Service) NoNextSong() bool {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	return s.qNoNext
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
