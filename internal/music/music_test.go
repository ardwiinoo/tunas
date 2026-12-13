package music

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/secret"
)

var t0 = time.Unix(1000, 0)

func TestApplyStateMachine(t *testing.T) {
	cases := []struct {
		cur         State
		name        string
		paused, trk bool
		want        State
		wantCode    string
	}{
		{Mulai, "ready", false, false, Siap, ""},
		{Memutar, "ready", false, false, Memutar, ""}, // a reconnect does not stop the music
		{Siap, "state", false, true, Memutar, ""},
		{Memutar, "state", true, true, Jeda, ""},
		{Jeda, "state", false, true, Memutar, ""},
		{Memutar, "state", false, false, Siap, ""}, // the queue ended
		{Siap, "state", false, false, Siap, ""},
		{Memutar, "not_ready", false, false, Mulai, ""},
		{Mulai, "account_error", false, false, Galat, ErrNoPremium},
		{Mulai, "initialization_error", false, false, Galat, ErrNoWidevine},
		{Memutar, "authentication_error", false, false, Galat, ErrAuth},
		{Memutar, "playback_error", false, false, Galat, ErrPlayback},
		{Mulai, "connect_hang", false, false, Galat, ErrConnectHang},
		{Mulai, "sdk_load_failed", false, false, Galat, ErrNetwork},
		{Jeda, "beat", false, false, Jeda, ""},
		{Jeda, "unknown_thing", false, false, Jeda, ""},
	}
	for _, c := range cases {
		st, code := Apply(c.cur, c.name, c.paused, c.trk, "")
		if st != c.want || code != c.wantCode {
			t.Errorf("%v + %s: got %v %q, want %v %q", c.cur, c.name, st, code, c.want, c.wantCode)
		}
	}
}

func TestEveryErrorHasAMessageInIndonesian(t *testing.T) {
	for _, c := range []string{ErrNoPremium, ErrNoWidevine, ErrAuth, ErrConnectHang, ErrNetwork, ErrPlayback, ErrHost, ErrPort, ErrQuota, ErrNoDevice} {
		m := Message(c)
		if m == Message("nope") || len(m) < 20 || strings.Contains(strings.ToLower(m), "error") {
			t.Errorf("%s: %q", c, m)
		}
	}
	if !strings.Contains(Message(ErrAuth), "Perlu masuk Spotify lagi") {
		t.Error("the sentence of the PRD")
	}
}

func TestCloseDue(t *testing.T) {
	idle := 15 * time.Minute
	if closeDue(Memutar, t0, t0.Add(time.Hour), idle) || closeDue(Mati, t0, t0.Add(time.Hour), idle) {
		t.Fatal("never while playing or already closed")
	}
	if closeDue(Jeda, t0, t0.Add(14*time.Minute), idle) {
		t.Fatal("too soon")
	}
	if !closeDue(Jeda, t0, t0.Add(15*time.Minute), idle) || !closeDue(Siap, t0, t0.Add(20*time.Minute), idle) {
		t.Fatal("not closed after the idle time")
	}
}

type fakeHost struct{ started, stopped int }

func (f *fakeHost) Start(string, bool) error { f.started++; return nil }
func (f *fakeHost) Stop()                    { f.stopped++ }
func (f *fakeHost) Dir() string              { return "" }
func (f *fakeHost) Pids() []uint32           { return []uint32{1} } // a Job with one process

type fakeProt struct{}

func (fakeProt) Protect(b []byte) ([]byte, error) {
	out := make([]byte, len(b))
	for i := range b {
		out[len(b)-1-i] = b[i] ^ 0x55
	}
	return out, nil
}
func (fakeProt) Unprotect(b []byte) ([]byte, error) { return nil, errors.New("unused") }

func newSvc(t *testing.T) (*Service, *bytes.Buffer, *fakeHost, *[]string) {
	t.Helper()
	var logs bytes.Buffer
	a := newAuth("cid", "http://"+Addr+"/callback", secret.Store{Path: filepath.Join(t.TempDir(), "t.bin"), P: fakeProt{}})
	s := New(Config{ClientID: "cid", IdleClose: time.Minute, Mode: ModeBrowser}, a, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	fh := &fakeHost{}
	s.mk = func() host { return fh }
	s.key = "K"
	s.retrySleep = func(time.Duration) { select {} } // no automatic reconnect unless a test asks for it
	var said []string
	s.Notify = func(m string) { said = append(said, m) }
	return s, &logs, fh, &said
}

func post(s *Service, name string, data map[string]any) int {
	b, _ := json.Marshal(pageEvent{Name: name, Data: data})
	r := httptest.NewRequest("POST", "http://"+Addr+"/event", bytes.NewReader(b))
	r.Header.Set("X-Spike-Key", "K")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w.Code
}

func TestPageEventsDriveTheStateAndTheMessages(t *testing.T) {
	s, _, _, said := newSvc(t)
	s.state = Mulai
	post(s, "ready", map[string]any{"device_id": "dev1"})
	if s.Status().State != Siap || s.deviceID != "dev1" {
		t.Fatalf("%+v", s.Status())
	}
	post(s, "state", map[string]any{"paused": false, "has_track": true})
	if s.Status().State != Memutar {
		t.Fatal("not playing")
	}
	post(s, "state", map[string]any{"paused": true, "has_track": true})
	if s.Status().State != Jeda {
		t.Fatal("not paused")
	}
	post(s, "account_error", map[string]any{"message": "x"})
	if st := s.Status(); st.State != Galat || st.Code != ErrNoPremium || len(*said) != 1 || !strings.Contains((*said)[0], "Premium") {
		t.Fatalf("%+v %v", st, *said)
	}
	post(s, "authentication_error", nil)
	if !s.Status().NeedLogin {
		t.Fatal("the owner is not asked to log in again")
	}
	post(s, "widevine", map[string]any{"ok": false})
	if s.Status().Code != ErrNoWidevine {
		t.Fatal("widevine")
	}
}

func TestLocalServerRefusesForeignRequests(t *testing.T) {
	s, _, _, _ := newSvc(t)
	do := func(method, host, origin, key, path string) int {
		r := httptest.NewRequest(method, "http://"+host+path, nil)
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if key != "" {
			r.Header.Set("X-Spike-Key", key)
		}
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		return w.Code
	}
	for _, c := range []struct {
		name                      string
		method, host, origin, key string
		path                      string
		want                      int
	}{
		{"no key", "GET", Addr, "", "", "/token", 403},
		{"wrong key", "GET", Addr, "", "nope", "/token", 403},
		{"foreign origin", "GET", Addr, "https://evil.example", "K", "/token", 403},
		{"rebinding host", "GET", "evil.example:8888", "", "K", "/token", 403},
		{"localhost", "GET", "localhost:8888", "", "K", "/token", 403},
		{"wrong method on event", "GET", Addr, "", "K", "/event", 403},
		{"wrong method on token", "POST", Addr, "", "K", "/token", 403},
		{"cmds without key", "GET", Addr, "", "", "/cmds", 403},
		{"good token request reaches the login check", "GET", Addr, "http://" + Addr, "K", "/token", 401},
	} {
		if got := do(c.method, c.host, c.origin, c.key, c.path); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// the page itself shows no key to a foreign host
	if do("GET", "evil.example:8888", "", "", "/player") != 403 {
		t.Error("the page was served to a foreign host")
	}
}

func TestLogNeverHoldsATitleOrAToken(t *testing.T) {
	s, logs, _, _ := newSvc(t)
	post(s, "state", map[string]any{"paused": false, "has_track": true, "position": 5,
		"track_name": "Lagu Rahasia", "artist": "Penyanyi", "access_token": "BQD-secret", "title": "Judul Jendela", "query": "kopi"})
	s.auth.tok = tokens{Access: "ACCESSVALUE", Refresh: "REFRESHVALUE", Expires: time.Now().Add(time.Hour)}
	s.setState(Galat, ErrAuth)
	out := logs.String()
	for _, bad := range []string{"Lagu Rahasia", "Penyanyi", "BQD-secret", "Judul Jendela", "kopi", "ACCESSVALUE", "REFRESHVALUE"} {
		if strings.Contains(out, bad) {
			t.Fatalf("the log has %q:\n%s", bad, out)
		}
	}
}

func TestConnectAndCloseLeaveNothingRunning(t *testing.T) {
	s, _, fh, _ := newSvc(t)
	s.startHost(false)
	if fh.started != 1 || s.host == nil {
		t.Fatal("not started")
	}
	s.Close()
	if fh.stopped != 1 || s.Status().State != Mati || s.srv != nil || s.deviceID != "" {
		t.Fatalf("%+v stopped=%d", s.Status(), fh.stopped)
	}
	s.Close() // twice is fine
}

func TestIdleCloseUsesTheTimeOfTheLastMusic(t *testing.T) {
	s, _, _, _ := newSvc(t)
	now := t0
	s.now = func() time.Time { return now }
	s.state = Memutar
	s.setState(Jeda, "") // paused at t0
	now = t0.Add(30 * time.Second)
	s.mu.Lock()
	due := closeDue(s.state, s.idleSince, s.now(), s.cfg.IdleClose)
	s.mu.Unlock()
	if due {
		t.Fatal("closed after 30 s")
	}
	now = t0.Add(61 * time.Second)
	s.mu.Lock()
	due = closeDue(s.state, s.idleSince, s.now(), s.cfg.IdleClose)
	s.mu.Unlock()
	if !due {
		t.Fatal("not closed after the idle time")
	}
	s.setState(Memutar, "")
	s.mu.Lock()
	due = closeDue(s.state, s.idleSince, now.Add(time.Hour), s.cfg.IdleClose)
	s.mu.Unlock()
	if due {
		t.Fatal("closed while playing")
	}
}

func TestControlsGoToThePageAsCommands(t *testing.T) {
	s, _, _, _ := newSvc(t)
	ch := make(chan string, 4)
	s.cmds[ch] = true
	s.state = Memutar
	s.Toggle()
	s.Next()
	s.SetVolume(2)
	got := []string{<-ch, <-ch, <-ch}
	if got[0] != `{"cmd":"toggle"}` || got[1] != `{"cmd":"next"}` || got[2] != `{"cmd":"vol","value":1}` {
		t.Fatalf("%v", got)
	}
}

func TestContinueNeedsAReadyDevice(t *testing.T) {
	s, _, _, said := newSvc(t)
	s.Continue(context.Background())
	if len(*said) != 1 || *said == nil || !strings.Contains((*said)[0], "belum terbuka") {
		t.Fatalf("%v", *said)
	}
}

func TestContinueCallsTransferOnceAndCountsIt(t *testing.T) {
	var calls int
	var gotBody string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(r.Body)
		gotBody = b.String()
		if r.Method != "PUT" || r.URL.Path != "/me/player" || r.Header.Get("Authorization") != "Bearer TOK" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(204)
	}))
	defer ts.Close()
	s, logs, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Siap, "dev9"
	s.Continue(context.Background())
	if calls != 1 || !strings.Contains(gotBody, `"play":true`) || !strings.Contains(gotBody, "dev9") {
		t.Fatalf("calls %d body %s", calls, gotBody)
	}
	if s.Status().APICalls != 1 {
		t.Fatal("not counted")
	}
	if strings.Contains(logs.String(), "TOK") {
		t.Fatal("token in the log")
	}
}

func TestTheFiveScopesAndPKCE(t *testing.T) {
	if strings.Join(scopes, " ") != "streaming user-read-email user-read-private user-read-playback-state user-modify-playback-state" {
		t.Fatalf("%v", scopes)
	}
	if challengeOf("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk") != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatal("PKCE challenge")
	}
}

func TestInvalidRefreshTokenAsksForALoginAgain(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	defer ts.Close()
	s, _, _, said := newSvc(t)
	s.auth.endpoint = ts.URL
	s.auth.tok = tokens{Access: "x", Refresh: "R", Expires: time.Now().Add(-time.Hour)}
	r := httptest.NewRequest("GET", "http://"+Addr+"/token", nil)
	r.Header.Set("X-Spike-Key", "K")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 401 || !s.Status().NeedLogin || len(*said) == 0 || !strings.Contains((*said)[0], "Perlu masuk Spotify lagi") {
		t.Fatalf("%d %+v %v", w.Code, s.Status(), *said)
	}
}

func TestTokenFileIsNotPlain(t *testing.T) {
	dir := t.TempDir()
	a := newAuth("c", "r", secret.Store{Path: filepath.Join(dir, "t.bin"), P: fakeProt{}})
	a.tok = tokens{Access: "SECRETACCESS", Refresh: "SECRETREFRESH"}
	if err := a.save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "t.bin"))
	if bytes.Contains(b, []byte("SECRET")) {
		t.Fatal("token in clear")
	}
}

// The rules of the PRD, checked on the source.
func TestNoForbiddenWays(t *testing.T) {
	files, _ := filepath.Glob("*")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		low := strings.ToLower(string(b))
		for _, bad := range []string{"librespot", "setwindowdisplayaffinity", "getwindowtext", "mediarecorder", "capturestream", "youtube"} {
			if strings.Contains(low, bad) {
				t.Errorf("%s has %q", f, bad)
			}
		}
	}
	html, _ := os.ReadFile("page.html")
	for _, bad := range []string{"localStorage", "sessionStorage", "console.log", "indexedDB", "document.cookie"} {
		if strings.Contains(string(html), bad) {
			t.Errorf("the page keeps or prints data: %s", bad)
		}
	}
}

// ---- search, commands, the bubble ----

func TestParseCommand(t *testing.T) {
	cases := []struct {
		in   string
		want Cmd
	}{
		{"", Cmd{Kind: KPanel}},
		{"kopi senja", Cmd{Kind: KSearch, Text: "kopi senja"}},
		{"3", Cmd{Kind: KPlay, N: 3}},
		{"putar 2", Cmd{Kind: KPlay, N: 2}},
		{"putar", Cmd{Kind: KPlay}},
		{"antre 4", Cmd{Kind: KQueue, N: 4}},
		{"jeda", Cmd{Kind: KPause}},
		{"lanjut", Cmd{Kind: KResume}},
		{"lanjut tidur", Cmd{Kind: KSearch, Text: "lanjut tidur"}},
		{"berikutnya", Cmd{Kind: KNext}},
		{"sebelumnya", Cmd{Kind: KPrev}},
		{"volume 40", Cmd{Kind: KVolume, N: 40}},
		{"volume 400", Cmd{Kind: KVolume, N: 100}},
		{"vol abc", Cmd{Kind: KSearch, Text: "vol abc"}},
		{"tutup", Cmd{Kind: KClose}},
		{"pindah", Cmd{Kind: KContinue}},
		{"bantuan", Cmd{Kind: KHelp}},
	}
	for _, c := range cases {
		if got := ParseCommand(c.in); got != c.want {
			t.Errorf("%q: got %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestQueryRules(t *testing.T) {
	if _, ok := NormalizeQuery("ab"); ok {
		t.Fatal("two letters are enough?")
	}
	a, _ := NormalizeQuery("  Kopi   SENJA ")
	if a != "kopi senja" {
		t.Fatal(a)
	}
}

func TestSearchCacheAndPace(t *testing.T) {
	var c searchCache
	now := t0
	if _, ok := c.get("kopi", now); ok {
		t.Fatal("empty cache hit")
	}
	c.put("kopi", []Track{{Title: "x"}}, now)
	if r, ok := c.get("kopi", now.Add(59*time.Second)); !ok || len(r) != 1 {
		t.Fatal("cache miss inside 60 s")
	}
	if _, ok := c.get("kopi", now.Add(60*time.Second)); ok {
		t.Fatal("cache hit after 60 s")
	}
	c.last = now
	if w := c.wait(now.Add(100 * time.Millisecond)); w != 300*time.Millisecond {
		t.Fatalf("wait %v", w)
	}
	if c.wait(now.Add(400*time.Millisecond)) != 0 {
		t.Fatal("waits after the pause")
	}
}

func searchServer(t *testing.T, calls *int, status int, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		if r.URL.Path == "/search" && (r.URL.Query().Get("limit") != "5" || r.URL.Query().Get("type") != "track") {
			t.Errorf("query: %s", r.URL.RawQuery)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

const searchBody = `{"tracks":{"items":[
 {"name":"Satu","uri":"spotify:track:1","artists":[{"name":"A"}]},
 {"name":"Dua","uri":"spotify:track:2","artists":[{"name":"B"}]},
 {"name":"Tiga","uri":"spotify:track:3","artists":[]},
 {"name":"Empat","uri":"spotify:track:4","artists":[{"name":"D"}]},
 {"name":"Lima","uri":"spotify:track:5","artists":[{"name":"E"}]},
 {"name":"Enam","uri":"spotify:track:6","artists":[{"name":"F"}]}]}}`

func TestSearchGivesFiveAtMostAndUsesTheCache(t *testing.T) {
	var calls int
	ts := searchServer(t, &calls, 200, searchBody)
	defer ts.Close()
	s, logs, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	rs, msg := s.Search(context.Background(), "Kopi  Senja")
	if msg != "" || len(rs) != 5 || rs[0].URI != "spotify:track:1" {
		t.Fatalf("%v %q", rs, msg)
	}
	if rs2, _ := s.Search(context.Background(), "kopi senja"); len(rs2) != 5 || calls != 1 {
		t.Fatalf("the second search was not served from the cache (%d calls)", calls)
	}
	if _, msg := s.Search(context.Background(), "ab"); !strings.Contains(msg, "3 huruf") || calls != 1 {
		t.Fatalf("short query: %q, calls %d", msg, calls)
	}
	out := logs.String()
	for _, bad := range []string{"kopi", "Kopi", "Satu", "Dua"} {
		if strings.Contains(out, bad) {
			t.Fatalf("the log has %q:\n%s", bad, out)
		}
	}
}

func TestA429HoldsTheNextCalls(t *testing.T) {
	var calls int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	}))
	defer ts.Close()
	s, _, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	now := time.Now()
	s.now = func() time.Time { return now }
	if _, msg := s.Search(context.Background(), "kopi senja"); !strings.Contains(msg, "Kuota") {
		t.Fatalf("%q", msg)
	}
	now = now.Add(20 * time.Second)
	if _, msg := s.Search(context.Background(), "jazz malam"); !strings.Contains(msg, "Kuota") || calls != 1 {
		t.Fatalf("a call went out during the hold (%d calls) %q", calls, msg)
	}
	now = now.Add(2 * time.Minute)
	s.Search(context.Background(), "jazz malam")
	if calls != 2 {
		t.Fatalf("no call after the hold: %d", calls)
	}
}

func TestCommandFlowSearchPlayQueue(t *testing.T) {
	var paths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/search" {
			_, _ = w.Write([]byte(searchBody))
			return
		}
		if r.URL.Query().Get("device_id") != "dev1" {
			t.Errorf("device: %s", r.URL.RawQuery)
		}
		w.WriteHeader(204)
	}))
	defer ts.Close()
	s, _, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Siap, "dev1"
	ctx := context.Background()
	if out := s.Command(ctx, "3"); !strings.Contains(out, "Cari dulu") {
		t.Fatalf("play before a search: %q", out)
	}
	out := s.Command(ctx, "kopi senja")
	if !strings.HasPrefix(out, "1. Satu · A\n2. Dua · B") || strings.Contains(out, "Enam") {
		t.Fatalf("%q", out)
	}
	if out := s.Command(ctx, "2"); out != "Memutar: Dua · B" {
		t.Fatalf("%q", out)
	}
	post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u", "position": float64(1000), "duration": float64(200000)})
	if out := s.Command(ctx, "antre 4"); !strings.Contains(out, "Empat") {
		t.Fatalf("%q", out)
	}
	if out := s.Command(ctx, "putar 9"); !strings.Contains(out, "Pilih nomor 1 sampai 5") {
		t.Fatalf("%q", out)
	}
	if strings.Join(paths, ",") != "GET /search,PUT /me/player/play" {
		t.Fatalf("%v", paths)
	}
	if s.Status().APICalls != 2 {
		t.Fatalf("%d calls counted", s.Status().APICalls)
	}
}

func TestPlayWithoutADeviceAndMappedErrors(t *testing.T) {
	s, _, _, _ := newSvc(t)
	if m := s.Play(context.Background(), "spotify:track:1"); !strings.Contains(m, "belum terbuka") {
		t.Fatalf("%q", m)
	}
	for status, code := range map[int]string{200: "", 204: "", 401: ErrAuth, 403: ErrNoPremium, 404: ErrNoDevice, 429: ErrQuota, 500: ErrNetwork} {
		if got := StatusCode(status); got != code {
			t.Errorf("%d: %q want %q", status, got, code)
		}
	}
}

func TestNowPlayingBubbleHoldsTheTitleOnlyInMemory(t *testing.T) {
	s, logs, _, _ := newSvc(t)
	s.state = Siap
	post(s, "state", map[string]any{"paused": false, "has_track": true, "position": 83000, "duration": 225000, "title": "Lagu Rahasia", "artist": "Penyanyi"})
	out := s.Slash(context.Background(), "np", "")
	if !strings.Contains(out, "Lagu Rahasia · Penyanyi") || !strings.Contains(out, "1:23/3:45") {
		t.Fatalf("%q", out)
	}
	if strings.Contains(logs.String(), "Rahasia") || strings.Contains(logs.String(), "Penyanyi") {
		t.Fatal("the title is in the log")
	}
	post(s, "state", map[string]any{"paused": true, "has_track": true, "position": 90000, "duration": 225000, "title": "Lagu Rahasia", "artist": "Penyanyi"})
	if !strings.HasSuffix(s.Slash(context.Background(), "np", ""), "(jeda)") {
		t.Fatal("paused is not shown")
	}
	s.Close()
	if s.hasNP || s.np.Title != "" || len(s.results) != 0 {
		t.Fatal("song data kept after close")
	}
}

func TestProgressBarMovesWhilePlaying(t *testing.T) {
	n := NowPlaying{Title: "x", Artist: "y", Position: 0, Dur: 120 * time.Second, At: t0}
	if !strings.Contains(n.Format(t0), "[------------] 0:00/2:00") || !strings.Contains(n.Format(t0.Add(60*time.Second)), "[======------] 1:00/2:00") {
		t.Fatalf("%s | %s", n.Format(t0), n.Format(t0.Add(60*time.Second)))
	}
	n.Paused = true
	if !strings.Contains(n.Format(t0.Add(60*time.Second)), "0:00/2:00") {
		t.Fatal("moves while paused")
	}
}

func TestWokeUpIsADelayedTimer(t *testing.T) {
	every := 30 * time.Second
	if wokeUp(time.Time{}, t0, every) || wokeUp(t0, t0.Add(31*time.Second), every) || wokeUp(t0, t0.Add(90*time.Second), every) {
		t.Fatal("false alarm")
	}
	if !wokeUp(t0, t0.Add(10*time.Minute), every) {
		t.Fatal("a 10 minute gap is a sleep")
	}
}
