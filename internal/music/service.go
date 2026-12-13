package music

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Addr is where the local login server listens, only while a login runs: the redirect address of Spotify.
var Addr = "127.0.0.1:8888" // only tests change it

// Config is what the service needs from config.yaml.
type Config struct {
	ClientID string
}

// Service watches what plays on the Spotify account of the owner (Fase 22i). It reads the player through the
// Web API every few seconds and tells the overlay when the song changes. It never plays, controls or queues,
// and it keeps a title, an artist or a cover only in memory. All methods may be called from any goroutine.
type Service struct {
	Notify func(text string) // a line for the owner (a bubble); never a title
	// OnTrack is called once per change of song, after the debounce of one second. The song is in memory only;
	// the receiver decides whether the card may show (do-not-disturb, focus, full screen).
	OnTrack func(NowPlaying)

	cfg   Config
	log   *slog.Logger
	auth  *auth
	now   func() time.Time
	api   string
	fetch func(ctx context.Context, url string) ([]byte, error) // the safe picture fetcher (a fake in tests)

	mu       sync.Mutex
	state    State
	code     string
	np       NowPlaying
	hasNP    bool
	lastURI  string
	srv      *http.Server // the login server, only while a login runs
	key      string
	stopPoll chan struct{}
	holdTil  time.Time // after a 429: no Web API call before this
	covers   *Covers
	annc     Announcer
	stats    *apiStats

	retrying   bool
	retrySleep func(time.Duration) // tests: no real waiting
	online     func() bool         // tests: is the network up
	openURL    func(string)        // opens the login page in the default browser (a fake in tests)
}

// New makes the service; nothing runs until Connect.
func New(cfg Config, a *auth, log *slog.Logger) *Service {
	return &Service{cfg: cfg, log: log, auth: a, now: time.Now, api: "https://api.spotify.com/v1", stats: newAPIStats(),
		covers: NewCovers(), fetch: safeCover, openURL: openBrowser}
}

func openBrowser(u string) { _ = exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start() }

// Status is the snapshot for the menu.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, _, _ := s.auth.Status()
	return Status{State: s.state, LoggedIn: in, Code: s.code, APICalls: s.stats.LastHour(), NeedLogin: s.code == ErrAuth}
}

// StatusLine is the line of /status.
func (s *Service) StatusLine(ctx context.Context) string {
	st := s.Status()
	return fmt.Sprintf("Spotify: %d panggilan/jam · %s", st.APICalls, st.State)
}

// Now is the song that plays or is paused (ok false when none). It lives in memory only.
func (s *Service) Now() (NowPlaying, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.np, s.hasNP && (s.state == Memutar || s.state == Jeda)
}

// Playing says that a song is playing now (for the character).
func (s *Service) Playing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == Memutar
}

// Cover returns the cover picture of url from the memory cache or the safe fetcher. A cover that fails to come
// in time is not waited for: the caller shows the card without it. The address is never logged.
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

func (s *Service) say(text string) {
	if s.Notify != nil {
		s.Notify(text)
	}
}

func (s *Service) setState(st State, code string) {
	s.mu.Lock()
	changed := s.state != st || s.code != code
	s.state, s.code = st, code
	s.mu.Unlock()
	if changed {
		s.log.Info("music state", "state", st.String(), "code", code) // events only
		if st == Galat {
			s.maybeRetry(code)
		}
	}
}

// ReconnectDelays are the waits before each automatic reconnect after the network was down. After the last one
// Tunas stops and the menu says so: no endless loop.
var ReconnectDelays = []time.Duration{10 * time.Second, 30 * time.Second, 90 * time.Second, 3 * time.Minute, 5 * time.Minute}

// maybeRetry reconnects by itself after the network was down: when it is back, with a backoff and a limit. It
// never runs for a failure that needs the owner (login).
func (s *Service) maybeRetry(code string) {
	if code != ErrNetwork {
		return
	}
	s.mu.Lock()
	if s.retrying {
		s.mu.Unlock()
		return
	}
	s.retrying = true
	s.mu.Unlock()
	sleep, online := s.retrySleep, s.online
	if sleep == nil {
		sleep = time.Sleep
	}
	if online == nil {
		online = networkUp
	}
	go func() {
		defer func() { s.mu.Lock(); s.retrying = false; s.mu.Unlock() }()
		for i, d := range ReconnectDelays {
			sleep(d)
			for w := 0; !online() && w < 40; w++ { // wait for the network (up to about ten minutes), without using an attempt
				sleep(15 * time.Second)
			}
			s.mu.Lock()
			st, c := s.state, s.code
			s.mu.Unlock()
			if st != Galat || c != code {
				return // it works now, or the owner did something else
			}
			s.log.Info("music reconnect", "attempt", i+1, "of", len(ReconnectDelays))
			s.Connect()
			sleep(8 * time.Second) // the first read answers within a few seconds
			s.mu.Lock()
			st = s.state
			s.mu.Unlock()
			if st != Galat {
				return
			}
		}
		s.log.Info("music reconnect gave up")
	}()
}

// networkUp says whether the API of Spotify can be reached at all.
func networkUp() bool {
	c, err := net.DialTimeout("tcp", "api.spotify.com:443", 3*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Connect starts watching: it logs in first when there are no tokens (the default browser opens), then reads
// the player. It returns at once; progress is in Status.
func (s *Service) Connect() {
	s.mu.Lock()
	if s.state != Mati && s.state != Galat {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.setState(Mulai, "")
	go s.run()
}

func (s *Service) run() {
	if !s.auth.load() {
		if err := s.serve(); err != nil {
			s.setState(Galat, ErrPort)
			s.say(Message(ErrPort))
			return
		}
		s.log.Info("music: login needed")
		s.mu.Lock()
		key := s.key
		s.mu.Unlock()
		s.openURL("http://" + Addr + "/login?k=" + key) // the key of this run: another web page cannot restart a login
		s.say("Selesaikan login Spotify di browser yang terbuka, satu kali saja.")
		return // the callback starts the watching
	}
	s.startPoll()
}

// serve starts the login server (loopback only). It runs only while a login is waiting.
func (s *Service) serve() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		return nil
	}
	ln, err := net.Listen("tcp", Addr)
	if err != nil {
		return err
	}
	s.key = randomString(24)
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	s.srv = srv
	go func() { _ = srv.Serve(ln) }() // not s.srv: stopServer sets it to nil
	return nil
}

func (s *Service) stopServer() {
	s.mu.Lock()
	srv := s.srv
	s.srv = nil
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// Close stops watching and forgets the song: the agent is back to what it was before music.
func (s *Service) Close() {
	s.mu.Lock()
	stop := s.stopPoll
	s.stopPoll = nil
	s.hasNP, s.np, s.lastURI = false, NowPlaying{}, "" // nothing about songs is kept
	s.covers.Clear()
	s.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	s.stopServer()
	s.setState(Mati, "")
}

type apiStats struct {
	mu    sync.Mutex
	calls []time.Time
	n429  int
}

func newAPIStats() *apiStats { return &apiStats{} }

func (a *apiStats) add(status int, now time.Time) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, now)
	if status == http.StatusTooManyRequests {
		a.n429++
	}
	return a.trim(now)
}

func (a *apiStats) trim(now time.Time) int {
	cut := 0
	for cut < len(a.calls) && now.Sub(a.calls[cut]) > time.Hour {
		cut++
	}
	a.calls = a.calls[cut:]
	return len(a.calls)
}

func (a *apiStats) LastHour() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.trim(time.Now())
}

// ---- the login server ----

// allowed says that a request comes from this computer's own page: the loopback address and port, an Origin
// (when sent) that is the same, and the key of this run where the route asks for it.
func (s *Service) allowed(r *http.Request, needKey bool) bool {
	if r.Host != Addr {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+Addr {
		return false
	}
	if needKey {
		k := r.URL.Query().Get("k")
		s.mu.Lock()
		ok := k != "" && k == s.key
		s.mu.Unlock()
		return ok
	}
	return true
}

func (s *Service) handler() http.Handler {
	mux := http.NewServeMux()
	guard := func(key bool, h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.allowed(r, key) || r.Method != http.MethodGet {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/login", guard(true, s.login))
	mux.HandleFunc("/callback", guard(false, s.callback))
	return mux
}

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	u, err := s.auth.loginURL()
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !s.auth.pending(q.Get("state")) { // no login is waiting for this: another page cannot mark the watcher as logged out
		http.Error(w, "Login tidak sedang berjalan.", 400)
		return
	}
	if e := q.Get("error"); e != "" {
		s.log.Warn("music login refused", "error", e)
		s.setState(Galat, ErrAuth)
		http.Error(w, "Login ditolak.", 400)
		return
	}
	if err := s.auth.finish(r.Context(), q.Get("code"), q.Get("state")); err != nil {
		s.log.Warn("music login failed", "err", err.Error())
		s.setState(Galat, ErrAuth)
		http.Error(w, "Login gagal.", 400)
		return
	}
	s.log.Info("music login ok")
	fmt.Fprint(w, "Login berhasil. Jendela ini boleh ditutup; Tunas mulai membaca lagu yang diputar.")
	go func() {
		time.Sleep(time.Second) // the answer above must reach the browser before the server is closed
		s.stopServer()
		s.startPoll()
	}()
}

// ---- the Web API ----

// call is one request to the Web API with the bearer token. A 429 holds every call until Retry-After.
func (s *Service) call(ctx context.Context, method, path string, q url.Values, body io.Reader) (int, []byte, error) {
	s.mu.Lock()
	held := s.now().Before(s.holdTil)
	s.mu.Unlock()
	if held {
		return http.StatusTooManyRequests, nil, nil // not sent: Spotify asked us to wait
	}
	tok, err := s.auth.Token(ctx)
	if err != nil {
		return 0, nil, err
	}
	u := s.api + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.auth.client.Do(req)
	if err != nil {
		if ue, ok := err.(*url.Error); ok {
			err = ue.Err
		}
		return 0, nil, fmt.Errorf("api: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	s.stats.add(resp.StatusCode, s.now())
	if resp.StatusCode == http.StatusTooManyRequests { // hold: no new call until Retry-After has passed
		wait := 30 * time.Second
		if v, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && v > 0 {
			wait = time.Duration(min(v, 3600)) * time.Second
		}
		s.mu.Lock()
		s.holdTil = s.now().Add(wait)
		s.mu.Unlock()
		s.log.Info("music api", "endpoint", method+" "+path, "status", resp.StatusCode)
	}
	return resp.StatusCode, b, nil
}

// ---- the watch ----

const (
	pollPlaying = 3 * time.Second
	pollIdle    = 8 * time.Second
)

// startPoll starts reading the player.
func (s *Service) startPoll() {
	s.mu.Lock()
	if s.stopPoll != nil {
		close(s.stopPoll)
	}
	stop := make(chan struct{})
	s.stopPoll = stop
	s.mu.Unlock()
	s.log.Info("music watching started")
	go func() {
		for {
			wait, again := s.poll()
			if !again {
				return
			}
			select {
			case <-stop:
				return
			case <-time.After(wait):
			}
		}
	}()
}

type player struct {
	IsPlaying  bool    `json:"is_playing"`
	ProgressMs float64 `json:"progress_ms"`
	Item       *struct {
		Name       string  `json:"name"`
		URI        string  `json:"uri"`
		DurationMs float64 `json:"duration_ms"`
		Artists    []struct {
			Name string `json:"name"`
		} `json:"artists"`
		Album struct {
			Images []struct {
				URL   string `json:"url"`
				Width int    `json:"width"`
			} `json:"images"`
		} `json:"album"`
	} `json:"item"`
}

// poll reads GET /me/player once. It returns how long to wait and whether to go on. The read is not logged.
func (s *Service) poll() (time.Duration, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	status, b, err := s.call(ctx, http.MethodGet, "/me/player", nil, nil)
	if err != nil {
		if isReauth(err) {
			s.setState(Galat, ErrAuth)
			s.say(Message(ErrAuth))
			return 0, false
		}
		s.setState(Galat, ErrNetwork) // maybeRetry connects again when the network is back
		return 0, false
	}
	switch status {
	case http.StatusOK:
		var p player
		if json.Unmarshal(b, &p) != nil {
			return pollIdle, true
		}
		s.apply(&p)
		if p.IsPlaying {
			return pollPlaying, true
		}
		return pollIdle, true
	case http.StatusNoContent: // no device is active: nothing plays
		s.apply(nil)
		return pollIdle, true
	case http.StatusTooManyRequests:
		return 30 * time.Second, true
	}
	if code := StatusCode(status); code == ErrAuth || code == ErrForbidden {
		s.setState(Galat, code)
		s.say(Message(code))
		return 0, false
	}
	return 15 * time.Second, true
}

// apply turns what Spotify says into the state and, when the song changed, into one announcement.
func (s *Service) apply(p *player) {
	if p == nil || p.Item == nil {
		s.mu.Lock()
		s.hasNP = false
		s.mu.Unlock()
		s.setState(Siap, "")
		return
	}
	it := p.Item
	np := NowPlaying{Title: it.Name, URI: it.URI, Cover: smallestCover(p), Position: time.Duration(p.ProgressMs) * time.Millisecond,
		Dur: time.Duration(it.DurationMs) * time.Millisecond, Paused: !p.IsPlaying, At: s.now()}
	if len(it.Artists) > 0 {
		np.Artist = it.Artists[0].Name
	}
	s.mu.Lock()
	changed := np.URI != "" && np.URI != s.lastURI && s.lastURI != "" // the first read only learns the song: no card at start
	if np.URI != "" {
		s.lastURI = np.URI
	}
	s.np, s.hasNP = np, true
	s.mu.Unlock()
	if p.IsPlaying {
		s.setState(Memutar, "")
	} else {
		s.setState(Jeda, "")
	}
	if changed && p.IsPlaying {
		s.trackChanged()
	}
}

// smallestCover is the smallest picture that is at least 64 px wide (the card shows 48 to 72); in memory only.
func smallestCover(p *player) string {
	imgs := p.Item.Album.Images
	if len(imgs) == 0 {
		return ""
	}
	sort.SliceStable(imgs, func(i, j int) bool { return imgs[i].Width < imgs[j].Width })
	for _, i := range imgs {
		if i.Width >= 64 {
			return i.URL
		}
	}
	return imgs[len(imgs)-1].URL
}
