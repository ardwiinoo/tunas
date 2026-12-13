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
	"strings"
	"sync"
	"time"
)

//go:embed page.html
var pageHTML string

// Addr is the loopback address registered as the Redirect URI in the Spotify dashboard.
const Addr = "127.0.0.1:8888"

// Config is what the service needs.
type Config struct {
	ClientID  string
	IdleClose time.Duration
	Animate   bool
}

// Service is the player. All of its methods may be called from any goroutine.
type Service struct {
	Notify func(text string) // a line for the owner (a bubble); never a title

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
}

// New makes the service; nothing runs until Connect.
func New(cfg Config, a *auth, log *slog.Logger) *Service {
	if cfg.IdleClose <= 0 {
		cfg.IdleClose = 15 * time.Minute
	}
	return &Service{cfg: cfg, log: log, auth: a, now: time.Now, mk: func() host { return &edgeHost{} },
		api: "https://api.spotify.com/v1", stats: newAPIStats(), cmds: map[chan string]bool{}}
}

// Status is the snapshot for the menu.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, _, _ := s.auth.Status()
	return Status{State: s.state, LoggedIn: in, Code: s.code, APICalls: s.stats.LastHour(), WindowOn: s.showing, NeedLogin: s.code == ErrAuth}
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
	}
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
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", "http://"+Addr+"/login").Start()
		s.say("Selesaikan login Spotify di browser, satu kali saja.")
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
	s.srv = &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	s.stopIdle = make(chan struct{})
	go s.idleLoop(s.stopIdle)
	return nil
}

func (s *Service) startHost(show bool) {
	s.mu.Lock()
	if s.host != nil {
		s.host.Stop()
	}
	h := s.mk()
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
	h, srv, stop := s.host, s.srv, s.stopIdle
	s.host, s.srv, s.stopIdle, s.showing = nil, nil, nil, false
	s.deviceID = ""
	s.mu.Unlock()
	if stop != nil {
		close(stop)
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

// idleLoop closes the host when no music has played for the idle time.
func (s *Service) idleLoop(stop chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.mu.Lock()
			due := closeDue(s.state, s.idleSince, s.now(), s.cfg.IdleClose)
			s.mu.Unlock()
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
	s.send(map[string]any{"cmd": cmd})
}

// SetVolume is 0..1.
func (s *Service) SetVolume(v float64) {
	s.send(map[string]any{"cmd": "vol", "value": min(max(v, 0), 1)})
}

// Continue moves what plays on the owner's account to Tunas (one Web API call), or starts the
// last context there. It needs the device to be ready.
func (s *Service) Continue(ctx context.Context) {
	s.mu.Lock()
	id, st := s.deviceID, s.state
	s.mu.Unlock()
	if id == "" || st == Mulai || st == Mati {
		s.say(Message(ErrNoDevice))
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
	}
}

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
	mux.HandleFunc("/login", guard(false, true, s.login))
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
var safeFields = []string{"ms", "ok", "err", "paused", "position", "duration", "has_track", "loading", "null", "message", "after_ms"}

func (s *Service) event(w http.ResponseWriter, r *http.Request) {
	var e pageEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&e); err != nil {
		http.Error(w, "bad", 400)
		return
	}
	attrs := []any{"event", e.Name}
	for _, k := range safeFields {
		if v, ok := e.Data[k]; ok {
			attrs = append(attrs, k, v)
		}
	}
	s.log.Debug("music page", attrs...)
	if e.Name == "widevine" {
		if ok, _ := e.Data["ok"].(bool); !ok {
			s.setState(Galat, ErrNoWidevine)
			s.say(Message(ErrNoWidevine))
		}
		return
	}
	paused, _ := e.Data["paused"].(bool)
	hasTrack, _ := e.Data["has_track"].(bool)
	msg, _ := e.Data["message"].(string)
	s.mu.Lock()
	cur, curCode := s.state, s.code
	s.mu.Unlock()
	if e.Name == "token_fetch_failed" && curCode == ErrAuth {
		return // the cause is already known: the owner must log in again
	}
	st, code := Apply(cur, e.Name, paused, hasTrack, msg)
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
	s.log.Info("music api", "endpoint", method+" "+path, "status", resp.StatusCode, "calls_last_hour", n)
	return resp.StatusCode, b, nil
}

var _ = bufio.NewReader
