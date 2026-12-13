package music

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed page.html
var pageHTML string

// Addr is the loopback address registered as the Redirect URI in the Spotify dashboard.
var Addr = "127.0.0.1:8888" // only tests change it

// Config is what the service needs.
type Config struct {
	ClientID  string
	IdleClose time.Duration
	Animate   bool
	Handoff   time.Duration // the last seconds of a song in which the next one goes to Spotify (default 12 s)
	WhenEmpty string        // WhenEmptyStop (default) or WhenEmptyContinue: what happens when the queue of Tunas is empty
	// Mode is ModeApp (default: Tunas controls the Spotify app through the Web API) or ModeBrowser (the Web Playback
	// SDK in a window of Edge, the way of 22a-22g).
	Mode string
}

// Service is the player. All of its methods may be called from any goroutine.
type Service struct {
	remote       bool          // ModeApp: no browser host, the Web API controls the Spotify app
	stopRemote   chan struct{} // ends remoteLoop
	nudge        chan struct{} // ask remoteLoop to read the player now
	volHold      time.Time     // until then the volume read from Spotify does not overwrite the one just set here
	devAt        time.Time     // the last read of the device list
	launched     time.Time     // when the Spotify app was last started by Tunas
	launch       func()        // starts the Spotify app (tests: a fake)
	qNoNext      bool          // the queue read was only copies of the playing song (guarded by qmu)
	qRepeatTrack bool          // the queue read was the repeat of one song (guarded by qmu)
	repeatAt     time.Time     // the last GET /me/player for repeat (guarded by qmu)
	repeatWas    bool
	retrying     bool                // an automatic reconnect is waiting (maybeRetry)
	retrySleep   func(time.Duration) // tests: no real waiting
	online       func() bool         // tests: is the network up
	Notify       func(text string)   // a line for the owner (a bubble); never a title
	// OnTrack is called once per change of song, after the debounce of one second (Fase 22d). The
	// song is in memory only; the receiver decides whether the card may show.
	OnTrack func(NowPlaying)

	cfg  Config
	log  *slog.Logger
	auth *auth
	now  func() time.Time
	mk   func() host // makes the host (a fake in tests)
	api  string

	key   string
	stats *apiStats

	mu        sync.Mutex
	state     State
	code      string
	srv       *http.Server
	host      host
	showing   bool
	deviceID  string
	idleSince time.Time
	cmds      map[chan string]bool
	stopIdle  chan struct{}
	autoPlay  bool // play when the device is ready (the owner asked to continue)

	cache        searchCache
	results      []Track // the last search, for "/play 2"; memory only
	audio        *AudioWatch
	lastTakeover time.Time // when Tunas last moved the music to itself (the 5 s gap between takeovers)
	takenAt      time.Time
	modesDenied  bool       // Spotify answered 403 to repeat or shuffle: the buttons are hidden
	qmu          sync.Mutex // one read of the queue at a time; see QueueRows
	qcache       queueCache
	tq           TunasQueue // the queue that Tunas owns (memory only)
	pmu          sync.Mutex // the calls that change the player go one at a time
	handing      bool       // a song is on its way to Spotify
	stoppedFor   string     // the song that was stopped at its end (when_empty = stop)
	clearAsk     time.Time  // when /clear asked "sure?"
	vol          int        // the last volume set from here (percent), -1 unknown
	annc         Announcer
	shuf         bool // what /shuffle set last (Spotify's state is not read back)
	covers       *Covers
	fetch        func(ctx context.Context, url string) ([]byte, error) // the safe picture fetcher (a fake in tests)
	np           NowPlaying                                            // memory only
	hasNP        bool
	holdTil      time.Time // after a 429: no Web API call before this
	lastTick     time.Time
}

// New makes the service; nothing runs until Connect.
func New(cfg Config, a *auth, log *slog.Logger) *Service {
	if cfg.IdleClose <= 0 {
		cfg.IdleClose = 15 * time.Minute
	}
	if cfg.Handoff <= 0 {
		cfg.Handoff = DefaultHandoff * time.Second
	}
	if cfg.WhenEmpty == "" {
		cfg.WhenEmpty = WhenEmptyStop
	}
	return &Service{remote: cfg.Mode != ModeBrowser, nudge: make(chan struct{}, 1), launch: launchSpotify, cfg: cfg, log: log, auth: a, now: time.Now, vol: -1, mk: func() host { return &edgeHost{} },
		api: "https://api.spotify.com/v1", audio: newAudioWatch(), stats: newAPIStats(), cmds: map[chan string]bool{}, covers: NewCovers(), fetch: safeCover}
}

// Status is the snapshot for the menu.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, _, _ := s.auth.Status()
	st := Status{State: s.state, LoggedIn: in, Code: s.code, APICalls: s.stats.LastHour(), WindowOn: s.showing, NeedLogin: s.code == ErrAuth}
	if s.audio != nil {
		st.Audio, st.AudioGaveUp = s.audio.State(), s.audio.GaveUp()
	}
	return st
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
	if st != Memutar {
		if changed || s.idleSince.IsZero() {
			s.idleSince = s.now()
		}
	}
	s.mu.Unlock()
	if changed {
		s.log.Info("music state", "state", st.String(), "code", code) // events only
		if st == Galat {
			s.maybeRetry(code)
		}
	}
}

// ReconnectDelays are the waits before each automatic reconnect after a transient failure (the connect hung, the
// network was down). After the last one Tunas stops and the card says so: no endless loop.
var ReconnectDelays = []time.Duration{10 * time.Second, 30 * time.Second, 90 * time.Second, 3 * time.Minute, 5 * time.Minute}

// maybeRetry reconnects by itself after a connect that hung or a network that was down: when the network is back,
// with a backoff and a limit. It never runs for a failure that needs the owner (login, Premium, Widevine).
func (s *Service) maybeRetry(code string) {
	if code != ErrConnectHang && code != ErrNetwork {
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
			s.Connect(false)
			sleep(25 * time.Second) // the connect check of the page takes 20 s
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

// networkUp says whether the SDK host of Spotify can be reached at all.
func networkUp() bool {
	c, err := net.DialTimeout("tcp", "sdk.scdn.co:443", 3*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Connect opens the player: it logs in first when there are no tokens (the browser opens),
// starts the local server and the host window. It returns at once; progress is in Status.
func (s *Service) Connect(resume bool) {
	s.mu.Lock()
	if s.state != Mati && s.state != Galat {
		s.mu.Unlock()
		return
	}
	s.autoPlay = resume
	s.mu.Unlock()
	s.setState(Mulai, "")
	go s.run()
}

func (s *Service) run() {
	if err := s.serve(); err != nil {
		s.setState(Galat, ErrPort)
		s.say(Message(ErrPort))
		return
	}
	if !s.auth.load() {
		s.log.Info("music: login needed")
		s.openLogin()
		s.say("Selesaikan login Spotify di jendela yang terbuka, satu kali saja.")
		return // the callback starts the host
	}
	s.startHost(false)
}

func (s *Service) serve() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		return nil
	}
	ln, err := net.Listen("tcp", Addr) // loopback only
	if err != nil {
		return err
	}
	s.key = randomString(24)
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	s.srv = srv
	go func() { _ = srv.Serve(ln) }() // not s.srv: Close sets it to nil
	s.stopIdle = make(chan struct{})
	go s.idleLoop(s.stopIdle)
	go s.audioLoop(s.stopIdle)
	return nil
}

func (s *Service) startHost(show bool) {
	if s.remote {
		s.startRemote()
		return
	}
	s.mu.Lock()
	old := s.host
	s.host = nil
	s.mu.Unlock()
	if old != nil {
		old.Stop() // a slow stop (it looks for the processes of the profile) must not hold the lock the card reads
	}
	s.mu.Lock()
	h := s.mk()
	if g, ok := h.(interface{ SetHideLog(func()) }); ok {
		g.SetHideLog(func() { s.log.Info("host window hidden") }) // no title, nothing about the window
	}
	s.host, s.showing = h, show
	s.mu.Unlock()
	if err := h.Start("http://"+Addr+"/player", show); err != nil {
		s.log.Warn("music host failed", "err", err.Error())
		s.setState(Galat, ErrHost)
		s.say(Message(ErrHost))
		return
	}
	s.log.Info("music host started", "show", show)
}

// Close shuts the host and the server: the agent is back to what it was before music.
func (s *Service) Close() {
	s.mu.Lock()
	h, srv, stop, rstop := s.host, s.srv, s.stopIdle, s.stopRemote
	s.host, s.srv, s.stopIdle, s.stopRemote, s.showing = nil, nil, nil, nil, false
	s.deviceID = ""
	s.results, s.hasNP, s.np = nil, false, NowPlaying{} // nothing about songs is kept
	s.tq.Reset()
	s.modesDenied = false
	s.cache = searchCache{} // results hold titles: nothing about songs is kept
	s.covers.Clear()
	s.mu.Unlock()
	s.qmu.Lock()
	s.qcache = queueCache{} // after the lock of the state: a read in flight cannot put its rows back
	s.qmu.Unlock()
	if stop != nil {
		close(stop)
	}
	if rstop != nil {
		close(rstop)
	}
	if h != nil {
		h.Stop()
	}
	if srv != nil {
		_ = srv.Close()
	}
	s.setState(Mati, "")
}

// Show puts the host window on the screen (for the one click the browser may ask for) or away.
func (s *Service) Show(on bool) {
	s.mu.Lock()
	running := s.host != nil
	s.mu.Unlock()
	if running {
		s.startHost(on)
		s.setState(Mulai, "")
	}
}

// audioLoop looks at the sound once a second, but only reads anything while Tunas is the active device and
// a song plays: paused, closed or taken over by another device, it does nothing at all.
func (s *Service) audioLoop(stop chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.audioTick()
			s.queueTick()
		case <-stop:
			return
		}
	}
}

func (s *Service) audioTick() {
	if s.audio == nil || s.audio.Sess == nil {
		return
	}
	s.mu.Lock()
	playing := s.state == Memutar && s.hasNP && !s.np.Paused
	h := s.host
	s.mu.Unlock()
	if h != nil {
		s.audio.Pids = func() map[uint32]bool {
			m := map[uint32]bool{}
			if p, ok := h.(interface{ Pids() []uint32 }); ok {
				for _, pid := range p.Pids() {
					m[pid] = true
				}
			}
			return m
		}
	} else {
		playing = false
	}
	s.audio.Tick(s.now(), playing, AudioActions{
		Resume: func() {
			if p, ok := h.(interface{ Probe() []string }); ok {
				go func() {
					for _, l := range p.Probe() {
						s.log.Info("music cdp " + l)
					}
				}()
			}
			s.send(map[string]any{"cmd": "diag"}) // what the page sees, before it is resumed
			s.send(map[string]any{"cmd": "audio"})
		},
		Say: s.say,
		Log: func(ev string) { s.log.Info("music " + ev) },
	})
}

// idleLoop closes the host when no music has played for the idle time.
func (s *Service) idleLoop(stop chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			now := s.now()
			s.mu.Lock()
			woke := wokeUp(s.lastTick, now, 30*time.Second)
			s.lastTick = now
			if woke { // the laptop slept: the idle time did not run, and the device must be connected again
				s.idleSince = now
			}
			due := closeDue(s.state, s.idleSince, now, s.cfg.IdleClose)
			showing := s.showing
			s.mu.Unlock()
			if woke {
				s.log.Info("music: woke from sleep, connecting the player again")
				s.setState(Mulai, "")
				s.startHost(showing)
				continue
			}
			if due {
				s.log.Info("music host closed: idle")
				go s.Close()
				return
			}
		case <-stop:
			return
		}
	}
}

// ---- controls: SDK methods, no Web API ----

func (s *Service) send(cmd map[string]any) bool {
	if s.remote {
		return s.remoteSend(cmd)
	}
	b, _ := json.Marshal(cmd)
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.cmds {
		select {
		case ch <- string(b):
		default:
		}
	}
	return len(s.cmds) > 0
}

// Toggle pauses or resumes. When the player is closed it opens it.
func (s *Service) Toggle() { s.control("toggle") }

// Next and Previous skip.
func (s *Service) Next()     { s.control("next") }
func (s *Service) Previous() { s.control("prev") }

func (s *Service) control(cmd string) {
	s.mu.Lock()
	st := s.state
	s.mu.Unlock()
	if st == Mati || st == Galat {
		s.Connect(false)
		return
	}
	if st == DiambilAlih {
		return // another device plays: the card says so, and Tunas does not take the music back on its own
	}
	s.send(map[string]any{"cmd": cmd})
}

// SetVolume is 0..1.
func (s *Service) SetVolume(v float64) {
	s.mu.Lock()
	s.vol = int(min(max(v, 0), 1)*100 + 0.5)
	s.mu.Unlock()
	s.send(map[string]any{"cmd": "vol", "value": min(max(v, 0), 1)})
}

// takeoverAllowed says whether Tunas may move the music to itself now: never twice within ReclaimGap, so
// that Tunas and the Spotify app cannot fight over the account.
func (s *Service) takeoverAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.lastTakeover.IsZero() && now.Sub(s.lastTakeover) >= 0 && now.Sub(s.lastTakeover) < ReclaimGap {
		return false
	}
	s.lastTakeover = now
	return true
}

// Continue moves what plays on the owner's account to Tunas (one Web API call), or starts the
// last context there. It needs the device to be ready. It runs only when the owner asked for it.
func (s *Service) Continue(ctx context.Context) {
	s.mu.Lock()
	id, st := s.deviceID, s.state
	s.mu.Unlock()
	if id == "" || st == Mulai || st == Mati {
		s.say(Message(ErrNoDevice))
		return
	}
	if !s.takeoverAllowed() {
		return
	}
	body := fmt.Sprintf(`{"device_ids":[%q],"play":true}`, id)
	status, _, err := s.call(ctx, http.MethodPut, "/me/player", nil, strings.NewReader(body))
	switch {
	case err != nil:
		s.say(Message(ErrNetwork))
	case status == http.StatusTooManyRequests:
		s.say(Message(ErrQuota))
	case status == 404 || status == 403:
		s.say("Belum ada yang bisa dilanjutkan. Putar sesuatu di Spotify, lalu pilih perangkat Tunas.")
	default:
		if st == DiambilAlih {
			s.log.Info("music reclaim sent")
			s.say(ReclaimedBubble)
		}
	}
}

// Reclaim is the button "Ambil alih kembali": the owner moves the music back to Tunas.
func (s *Service) Reclaim(ctx context.Context) { s.Continue(ctx) }

// ---- the local server ----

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

// allowed keeps another web page of the browser from driving the player: the Host must be the
// loopback address and port, an Origin (when sent) must be the same, and the key of this run
// must be shown where the route asks for it.
func (s *Service) allowed(r *http.Request, needKey bool) bool {
	if r.Host != Addr {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+Addr {
		return false
	}
	if needKey {
		k := r.Header.Get("X-Spike-Key")
		if k == "" {
			k = r.URL.Query().Get("k")
		}
		s.mu.Lock()
		ok := k != "" && k == s.key
		s.mu.Unlock()
		return ok
	}
	return true
}

func (s *Service) handler() http.Handler {
	mux := http.NewServeMux()
	guard := func(key bool, get bool, h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.allowed(r, key) || (get && r.Method != http.MethodGet) || (!get && r.Method != http.MethodPost) {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/login", guard(true, true, s.login))
	mux.HandleFunc("/callback", guard(false, true, s.callback))
	mux.HandleFunc("/player", guard(false, true, s.page))
	mux.HandleFunc("/token", guard(true, true, s.token))
	mux.HandleFunc("/event", guard(true, false, s.event))
	mux.HandleFunc("/cmds", guard(true, true, s.cmdStream))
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
	if !s.auth.pending(q.Get("state")) { // no login is waiting for this: another page cannot mark the player as logged out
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
	fmt.Fprint(w, "Login berhasil. Jendela ini boleh ditutup; Tunas menyambung ke Spotify.")
	go s.startHost(false)
}

func (s *Service) page(w http.ResponseWriter, r *http.Request) {
	t := template.Must(template.New("p").Parse(pageHTML))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	s.mu.Lock()
	key := s.key
	s.mu.Unlock()
	_ = t.Execute(w, map[string]any{"Key": key, "Probe": false})
}

func (s *Service) token(w http.ResponseWriter, r *http.Request) {
	tok, err := s.auth.Token(r.Context())
	if err != nil {
		s.log.Warn("music token failed", "err", err.Error())
		if isReauth(err) {
			s.setState(Galat, ErrAuth)
			s.say(Message(ErrAuth))
		}
		http.Error(w, "token", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"token": tok})
}

type pageEvent struct {
	Name string         `json:"name"`
	Data map[string]any `json:"data"`
}

// safeFields are the only fields of a page report that reach the log.
var safeFields = []string{"ms", "ok", "err", "paused", "position", "duration", "has_track", "loading", "shuffle", "repeat_mode", "null", "message", "after_ms"}

func (s *Service) event(w http.ResponseWriter, r *http.Request) {
	var e pageEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&e); err != nil {
		http.Error(w, "bad", 400)
		return
	}
	s.handleEvent(e)
}

// handleEvent applies one report of the player: from the page of the browser host, or made by remoteLoop from the
// answer of the Web API (the same names and fields, so there is one state machine).
func (s *Service) handleEvent(e pageEvent) {
	attrs := []any{"event", e.Name}
	for _, k := range safeFields {
		if v, ok := e.Data[k]; ok {
			attrs = append(attrs, k, v)
		}
	}
	s.log.Debug("music page", attrs...)
	if e.Name == "playback_error" { // the SDK text is generic ("Playback error", "no list was loaded"); only plain words pass
		if m, _ := e.Data["message"].(string); len(m) <= 80 && plainText.MatchString(m) {
			s.log.Info("music playback_error", "message", m)
		}
	}
	if e.Name == "media_diag" || e.Name == "eme_status" { // evidence for a silent player: flags, numbers and key statuses only
		s.log.Info("music "+e.Name, diagAttrs(e.Data)...)
		return
	}
	if e.Name == "widevine" {
		if ok, _ := e.Data["ok"].(bool); !ok {
			s.setState(Galat, ErrNoWidevine)
			s.say(Message(ErrNoWidevine))
		}
		return
	}
	if e.Name == "volume" { // the volume the player really has: the card follows it
		if pct, ok := e.Data["pct"].(float64); ok && pct >= 0 && pct <= 100 {
			s.mu.Lock()
			s.vol = int(pct + 0.5)
			s.mu.Unlock()
		}
		return
	}
	paused, _ := e.Data["paused"].(bool)
	hasTrack, _ := e.Data["has_track"].(bool)
	if e.Name == "state" { // the title and artist stay in memory for the bubble; they are not in safeFields
		title, _ := e.Data["title"].(string)
		artist, _ := e.Data["artist"].(string)
		pos, _ := e.Data["position"].(float64)
		dur, _ := e.Data["duration"].(float64)
		uri, _ := e.Data["uri"].(string)
		cover, _ := e.Data["cover"].(string)
		shuf, _ := e.Data["shuffle"].(bool)
		rep, _ := e.Data["repeat_mode"].(float64)
		s.mu.Lock()
		prev := s.np.URI
		s.hasNP = hasTrack
		s.np = NowPlaying{Title: title, Artist: artist, URI: uri, Cover: cover, Position: time.Duration(pos) * time.Millisecond,
			Dur: time.Duration(dur) * time.Millisecond, Paused: paused, At: s.now(), Shuffle: shuf, Repeat: RepeatFromSDK(int(rep))}
		s.mu.Unlock()
		if hasTrack && uri != "" && uri != prev {
			s.tq.Advance(uri) // the song changed: the handed one that started leaves the queue of Tunas
			s.trackChanged()
		}
	}
	msg, _ := e.Data["message"].(string)
	s.mu.Lock()
	cur, curCode := s.state, s.code
	s.mu.Unlock()
	if e.Name == "token_fetch_failed" && curCode == ErrAuth {
		return // the cause is already known: the owner must log in again
	}
	st, code := Apply(cur, e.Name, paused, hasTrack, msg)
	if null, _ := e.Data["null"].(bool); e.Name == "state" && null && (cur == Memutar || cur == Jeda) {
		// the SDK gives an empty state when this device is no longer the active one: someone else plays
		st, code = DiambilAlih, ""
	} else if cur == DiambilAlih && e.Name == "state" && hasTrack && st != Galat {
		s.log.Info("music reclaimed") // the owner moved the music back (the button, /play or the device menu of Spotify)
	}
	if e.Name == "ready" {
		if id, ok := e.Data["device_id"].(string); ok {
			s.mu.Lock()
			s.deviceID = id
			resume := s.autoPlay
			s.autoPlay = false
			s.mu.Unlock()
			if resume {
				go s.Continue(context.Background())
			}
		}
	}
	if st != cur || code != "" {
		if st == DiambilAlih {
			s.mu.Lock()
			s.takenAt = s.now()
			s.mu.Unlock()
			s.log.Info("music taken over") // no device name, no title
			s.say(TakenOverBubble)
		}
		s.setState(st, code)
		if st == Galat {
			s.say(Message(code))
		}
	}
}

func (s *Service) cmdStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	ch := make(chan string, 8)
	s.mu.Lock()
	s.cmds[ch] = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.cmds, ch); s.mu.Unlock() }()
	fl.Flush()
	for {
		select {
		case c := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", c)
			fl.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// call is one counted Web API call. The log gets the path and the status, never a query.
func (s *Service) call(ctx context.Context, method, path string, q url.Values, body io.Reader) (int, []byte, error) {
	if method != http.MethodGet { // the order of the calls that change the player is not guaranteed by Spotify: one at a time
		s.pmu.Lock()
		defer s.pmu.Unlock()
	}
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
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.auth.client.Do(req)
	if err != nil {
		if ue, ok := err.(*url.Error); ok {
			err = ue.Err
		}
		return 0, nil, fmt.Errorf("api: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	n := s.stats.add(resp.StatusCode, s.now())
	if resp.StatusCode == http.StatusTooManyRequests { // hold: no new call until Retry-After has passed
		wait := 30 * time.Second
		if v, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && v > 0 {
			wait = time.Duration(min(v, 3600)) * time.Second
		}
		s.mu.Lock()
		s.holdTil = s.now().Add(wait)
		s.mu.Unlock()
	}
	if !(method == http.MethodGet && (path == "/me/player" || path == "/me/player/devices") && (resp.StatusCode == 200 || resp.StatusCode == 204)) {
		s.log.Info("music api", "endpoint", method+" "+path, "status", resp.StatusCode, "calls_last_hour", n) // the poll of the player is not logged
	}
	return resp.StatusCode, b, nil
}

var _ = bufio.NewReader

// ---- search, play, queue, and the /musik line ----

// Search finds up to five tracks. It is cached for 60 s and paced (one call per 400 ms); a
// text shorter than 3 characters is refused. The text is never logged.
func (s *Service) Search(ctx context.Context, text string) ([]Track, string) {
	q, ok := NormalizeQuery(text)
	if !ok {
		return nil, "Ketik minimal 3 huruf untuk mencari."
	}
	s.mu.Lock()
	if r, hit := s.cache.get(q, s.now()); hit {
		s.results = r
		s.mu.Unlock()
		return r, ""
	}
	wait := s.cache.wait(s.now())
	s.mu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ""
		}
	}
	s.mu.Lock()
	s.cache.last = s.now()
	s.mu.Unlock()
	status, b, err := s.call(ctx, http.MethodGet, "/search", url.Values{"q": {q}, "type": {"track"}, "limit": {strconv.Itoa(maxResults)}}, nil)
	if err != nil {
		if isReauth(err) {
			s.setState(Galat, ErrAuth)
			return nil, Message(ErrAuth)
		}
		return nil, Message(ErrNetwork)
	}
	if code := StatusCode(status); code != "" {
		return nil, Message(code)
	}
	var r struct {
		Tracks struct {
			Items []struct {
				Name    string `json:"name"`
				URI     string `json:"uri"`
				Artists []struct {
					Name string `json:"name"`
				} `json:"artists"`
			} `json:"items"`
		} `json:"tracks"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, Message(ErrNetwork)
	}
	var out []Track
	for _, it := range r.Tracks.Items {
		if len(out) == maxResults {
			break
		}
		a := ""
		if len(it.Artists) > 0 {
			a = it.Artists[0].Name
		}
		out = append(out, Track{Title: it.Name, Artist: a, URI: it.URI})
	}
	s.mu.Lock()
	s.cache.put(q, out, s.now())
	s.results = out
	s.mu.Unlock()
	return out, ""
}

// deviceOrTaken is device, and also the device that another one has taken the music from: /play and the
// button move the music back to it on purpose.
func (s *Service) deviceOrTaken() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceID, s.deviceID != "" && (s.state == Siap || s.state == Memutar || s.state == Jeda || s.state == DiambilAlih)
}

func (s *Service) device() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceID, s.deviceID != "" && (s.state == Siap || s.state == Memutar || s.state == Jeda)
}

// Play plays one track on Tunas. Returns the message for the owner ("" = done).
func (s *Service) Play(ctx context.Context, uri string) string {
	id, ok := s.deviceOrTaken()
	if !ok && s.remote {
		id, ok = s.wakeDevice(ctx)
	}
	if !ok {
		return Message(ErrNoDevice)
	}
	if s.Status().State == DiambilAlih && !s.takeoverAllowed() {
		return "Tunggu sebentar sebelum mengambil alih lagi."
	}
	status, _, err := s.call(ctx, http.MethodPut, "/me/player/play", url.Values{"device_id": {id}}, strings.NewReader(fmt.Sprintf(`{"uris":[%q]}`, uri)))
	return s.reply(status, err)
}

// Queue puts a song in the queue of Tunas. Nothing goes to Spotify now: the next song is handed over in the
// last seconds of the one that plays (see queueTick), so that everything before that can still be removed.
// When nothing plays and nothing waits there is no queue to wait in: the song starts at once.
func (s *Service) Queue(ctx context.Context, tr Track) string {
	if _, ok := s.device(); !ok && !(s.remote && s.wakeOK(ctx)) {
		return Message(ErrNoDevice)
	}
	s.mu.Lock()
	idle := !s.hasNP || s.state == Siap
	s.mu.Unlock()
	if idle && s.tq.Len() == 0 {
		return s.Play(ctx, tr.URI)
	}
	if err := s.tq.Add(tr); err != nil {
		return "Antrean penuh (100 lagu). Hapus beberapa dulu."
	}
	s.qmu.Lock()
	s.qcache = queueCache{}
	s.qmu.Unlock()
	return ""
}

// queueTick runs once a second. In the last Handoff seconds of the song it hands the next song of the queue to
// Spotify (one call, once); when the queue is empty and the song is about to end it stops, if when_empty says so.
// It does nothing while the song is paused or another device has the music.
func (s *Service) queueTick() {
	s.mu.Lock()
	st, np, has, now := s.state, s.np, s.hasNP, s.now()
	busy := s.handing
	s.mu.Unlock()
	if st != Memutar || !has || np.Paused || np.Dur <= 0 {
		return
	}
	rem := np.Dur - (np.Position + now.Sub(np.At))
	next, _, waiting := s.tq.NextToHand()
	if !waiting {
		if s.tq.Len() == 0 && s.cfg.WhenEmpty == WhenEmptyStop && rem > 0 && rem <= time.Second {
			s.mu.Lock()
			again := s.stoppedFor == np.URI
			s.stoppedFor = np.URI
			s.mu.Unlock()
			if !again {
				s.log.Info("music queue empty: stopped at the end of the song")
				s.send(map[string]any{"cmd": "pause"})
			}
		}
		return
	}
	if busy || !HandoffDue(rem, s.cfg.Handoff, true) {
		return
	}
	id, ok := s.device()
	if !ok {
		return
	}
	s.mu.Lock()
	s.handing = true
	s.mu.Unlock()
	s.tq.MarkHandedURI(next.URI) // locked before the call: the owner cannot remove a song that is on its way
	go func() {
		defer func() { s.mu.Lock(); s.handing = false; s.mu.Unlock() }()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		status, _, err := s.call(ctx, http.MethodPost, "/me/player/queue", url.Values{"uri": {next.URI}, "device_id": {id}}, nil)
		if err != nil || StatusCode(status) != "" {
			s.tq.Unhand(next.URI) // it did not reach Spotify: it can be removed again and is tried again
			return
		}
		{
			s.qmu.Lock()
			s.qcache = queueCache{} // Spotify's queue changed
			s.qmu.Unlock()
			s.log.Info("music queue: next song handed to Spotify")
		}
	}()
}

func (s *Service) reply(status int, err error) string {
	if err != nil {
		if isReauth(err) {
			s.setState(Galat, ErrAuth)
			return Message(ErrAuth)
		}
		return Message(ErrNetwork)
	}
	if code := StatusCode(status); code != "" {
		return Message(code)
	}
	return ""
}

// Playing says that a song is playing now (for the character).
func (s *Service) Playing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == Memutar
}

// openLogin shows the Spotify login in an app window of the player's own profile (no tabs, no
// favourites bar, not the owner's Edge profile); it is a window the owner is meant to use, once. The
// callback closes it and starts the hidden player. Without Edge the default browser is used.
func (s *Service) openLogin() {
	s.mu.Lock()
	old := s.host
	s.host = nil
	s.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	s.mu.Lock()
	h := s.mk()
	s.host, s.showing = h, true
	key := s.key
	s.mu.Unlock()
	loginURL := "http://" + Addr + "/login?k=" + key // the key of this run: another web page cannot restart a login
	if err := h.Start(loginURL, true); err != nil {
		s.log.Warn("music login window failed, the default browser is used", "err", err.Error())
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", loginURL).Start()
	}
}

// Volume is the last volume set from here, in percent (-1: not set yet).
func (s *Service) Volume() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vol
}

var diagWord = regexp.MustCompile(`^[a-z,-]{0,80}$`)

// diagAttrs turns the data of a diagnostic event into log attributes: numbers, flags and short key statuses
// (usable, output-restricted, ...). Anything else is dropped, so no title or address can pass.
func diagAttrs(data map[string]any) []any {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []any
	for _, k := range keys {
		switch v := data[k].(type) {
		case float64, bool:
			out = append(out, k, v)
		case string:
			if diagWord.MatchString(v) {
				out = append(out, k, v)
			}
		}
	}
	return out
}

var plainText = regexp.MustCompile(`^[A-Za-z .,;:'-]*$`)
