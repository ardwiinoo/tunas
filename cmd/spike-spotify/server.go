package main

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
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed player.html
var playerHTML string

// apiStats counts the calls to the Web API (not the token endpoint, not the SDK, which talks
// to Spotify by itself) so that H of the PRD has a number.
type apiStats struct {
	mu    sync.Mutex
	calls []time.Time
	by    map[string]int
	n429  int
	now   func() time.Time
}

func newAPIStats() *apiStats { return &apiStats{by: map[string]int{}, now: time.Now} }

func (s *apiStats) add(endpoint string, status int) (lastHour int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.calls = append(s.calls, now)
	s.by[endpoint]++
	if status == http.StatusTooManyRequests {
		s.n429++
	}
	return s.lastHourLocked(now)
}

func (s *apiStats) lastHourLocked(now time.Time) int {
	cut := 0
	for cut < len(s.calls) && now.Sub(s.calls[cut]) > time.Hour {
		cut++
	}
	s.calls = s.calls[cut:]
	return len(s.calls)
}

func (s *apiStats) LastHour() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastHourLocked(s.now())
}

// server is the local page host and the small Web API client.
type server struct {
	addr  string // 127.0.0.1:8888
	key   string // random per run: the page and the commands must show it
	probe bool   // no login: only checks what the browser can do
	auth  *auth
	log   *slog.Logger
	stats *apiStats
	api   string // the Web API base (replaceable for tests)

	mu       sync.Mutex
	deviceID string
	events   chan event
	cmds     map[chan string]bool
	loggedIn chan struct{}
}

type event struct {
	Name string         `json:"name"`
	Data map[string]any `json:"data"`
	At   time.Time      `json:"-"`
}

func newServer(addr string, a *auth, log *slog.Logger, probe bool) *server {
	return &server{addr: addr, key: randomString(24), probe: probe, auth: a, log: log, stats: newAPIStats(), api: "https://api.spotify.com/v1",
		events: make(chan event, 256), cmds: map[chan string]bool{}, loggedIn: make(chan struct{}, 1)}
}

// allowed checks what keeps another web page of the browser from driving the player: the
// Host must be the loopback address and port, an Origin (when sent) must be the same, and the
// key of this run must be shown.
func (s *server) allowed(r *http.Request, needKey bool) bool {
	if r.Host != s.addr {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+s.addr {
		return false
	}
	if needKey {
		k := r.Header.Get("X-Spike-Key")
		if k == "" {
			k = r.URL.Query().Get("k")
		}
		if k != s.key {
			return false
		}
	}
	return true
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	guard := func(key bool, h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.allowed(r, key) {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/login", guard(false, s.login))
	mux.HandleFunc("/callback", guard(false, s.callback))
	mux.HandleFunc("/player", guard(false, s.player))
	mux.HandleFunc("/token", guard(true, s.token))
	mux.HandleFunc("/event", guard(true, s.event))
	mux.HandleFunc("/cmds", guard(true, s.cmdStream))
	return mux
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	u, err := s.auth.loginURL()
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		s.log.Warn("login refused", "error", e)
		http.Error(w, "Login ditolak: "+template.HTMLEscapeString(e), 400)
		return
	}
	if err := s.auth.finish(r.Context(), q.Get("code"), q.Get("state")); err != nil {
		s.log.Warn("login failed", "err", err.Error())
		http.Error(w, "Login gagal.", 400)
		return
	}
	s.log.Info("login ok")
	select {
	case s.loggedIn <- struct{}{}:
	default:
	}
	fmt.Fprint(w, "Login berhasil. Jendela ini boleh ditutup.")
}

func (s *server) player(w http.ResponseWriter, r *http.Request) {
	t := template.Must(template.New("p").Parse(playerHTML))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = t.Execute(w, map[string]any{"Key": s.key, "Probe": s.probe})
}

func (s *server) token(w http.ResponseWriter, r *http.Request) {
	if s.probe {
		http.Error(w, "probe", 404)
		return
	}
	tok, err := s.auth.Token(r.Context())
	if err != nil {
		s.log.Warn("token refresh failed", "err", err.Error())
		http.Error(w, "token", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"token": tok})
}

// event takes what the page reports and writes the log line. Only the fields the page is
// known to send are kept; a title could not get into the log through here.
func (s *server) event(w http.ResponseWriter, r *http.Request) {
	var e event
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&e); err != nil {
		http.Error(w, "bad", 400)
		return
	}
	e.At = time.Now()
	if id, ok := e.Data["device_id"].(string); ok && e.Name == "ready" {
		s.mu.Lock()
		s.deviceID = id
		s.mu.Unlock()
		delete(e.Data, "device_id") // an id is not a secret, but nothing needs it in the log
	}
	attrs := []any{"event", e.Name}
	for _, k := range safeFields {
		if v, ok := e.Data[k]; ok {
			attrs = append(attrs, k, v)
		}
	}
	s.log.Info("page", attrs...)
	select {
	case s.events <- e:
	default:
	}
}

// safeFields are the only fields of a page report that reach the log.
var safeFields = []string{"ms", "ok", "err", "ua", "hidden", "visibility", "paused", "position", "duration", "has_track", "loading", "null", "present", "state", "message", "after_ms", "pos"}

func (s *server) cmdStream(w http.ResponseWriter, r *http.Request) {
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

// send gives a command to the page(s).
func (s *server) send(cmd map[string]any) int {
	b, _ := json.Marshal(cmd)
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.cmds {
		select {
		case ch <- string(b):
		default:
		}
	}
	return len(s.cmds)
}

// ---- the Web API (counted) ----

// call makes one Web API call and counts it. The log gets the path, the status, and the
// counter; never the query (a search text) nor the answer.
func (s *server) call(ctx context.Context, method, path string, q url.Values, body io.Reader) (int, []byte, http.Header, error) {
	tok, err := s.auth.Token(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	u := s.api + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.auth.client.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("api: %w", errUnwrapURL(err))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	n := s.stats.add(method+" "+path, resp.StatusCode)
	attrs := []any{"endpoint", method + " " + path, "status", resp.StatusCode, "calls_last_hour", n}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		attrs = append(attrs, "retry_after", ra)
	}
	s.log.Info("api", attrs...)
	return resp.StatusCode, b, resp.Header, nil
}

// errUnwrapURL drops the URL from a transport error (it may hold a search text).
func errUnwrapURL(err error) error {
	if ue, ok := err.(*url.Error); ok {
		return ue.Err
	}
	return err
}

func (s *server) device() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceID
}

// devices asks whether the device "Tunas" is among the devices (A of the PRD).
func (s *server) devices(ctx context.Context) (found bool, n int, err error) {
	st, b, _, err := s.call(ctx, http.MethodGet, "/me/player/devices", nil, nil)
	if err != nil {
		return false, 0, err
	}
	if st != 200 {
		return false, 0, fmt.Errorf("status %d", st)
	}
	var r struct {
		Devices []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return false, 0, err
	}
	for _, d := range r.Devices {
		if d.Name == "Tunas" {
			found = true
			s.mu.Lock()
			if s.deviceID == "" {
				s.deviceID = d.ID
			}
			s.mu.Unlock()
		}
	}
	return found, len(r.Devices), nil
}

// search is one search (I of the PRD); only the count of results is logged.
func (s *server) search(ctx context.Context, text string) (status, items int, err error) {
	st, b, _, err := s.call(ctx, http.MethodGet, "/search", url.Values{"q": {text}, "type": {"track"}, "limit": {"5"}}, nil)
	if err != nil {
		return 0, 0, err
	}
	var r struct {
		Tracks struct {
			Items []json.RawMessage `json:"items"`
		} `json:"tracks"`
	}
	_ = json.Unmarshal(b, &r)
	return st, len(r.Tracks.Items), nil
}

func (s *server) transfer(ctx context.Context, play bool) (int, error) {
	body := fmt.Sprintf(`{"device_ids":[%q],"play":%v}`, s.device(), play)
	st, _, _, err := s.call(ctx, http.MethodPut, "/me/player", nil, strings.NewReader(body))
	return st, err
}

func (s *server) playURI(ctx context.Context, uri string) (int, error) {
	body := fmt.Sprintf(`{"uris":[%q]}`, uri)
	st, _, _, err := s.call(ctx, http.MethodPut, "/me/player/play", url.Values{"device_id": {s.device()}}, strings.NewReader(body))
	return st, err
}

// listen binds the loopback address only.
func (s *server) listen() (net.Listener, error) { return net.Listen("tcp", s.addr) }

func atoiOr(s string, d int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return v
	}
	return d
}

var _ = bufio.NewReader
