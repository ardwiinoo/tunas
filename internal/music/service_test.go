package music

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/secret"
)

type idProt struct{}

func (idProt) Protect(b []byte) ([]byte, error)   { return b, nil }
func (idProt) Unprotect(b []byte) ([]byte, error) { return b, nil }

// lockedBuf is a log buffer that the poll goroutine and the test may both touch.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func newSvc(t *testing.T) (*Service, *lockedBuf) {
	t.Helper()
	logs := &lockedBuf{}
	a := newAuth("cid", "http://"+Addr+"/callback", secret.Store{Path: filepath.Join(t.TempDir(), "t.bin"), P: idProt{}})
	a.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s := New(Config{ClientID: "cid"}, a, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err := a.save(); err != nil { // so that Connect finds the login on the disk
		t.Fatal(err)
	}
	s.Notify = func(string) {}
	s.openURL = func(string) {}                      // a test never opens a browser
	s.retrySleep = func(time.Duration) { select {} } // no automatic reconnect unless a test asks for it
	return s, logs
}

type fakeSpotify struct {
	mu     sync.Mutex
	player string // body of GET /me/player ("" = 204)
	status int    // when not 0: the answer for GET /me/player
	calls  []string
}

func (f *fakeSpotify) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if r.Method != "GET" || r.URL.Path != "/me/player" {
		w.WriteHeader(500) // Tunas reads the player and nothing else
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	if f.player == "" {
		w.WriteHeader(204)
		return
	}
	_, _ = w.Write([]byte(f.player))
}

func (f *fakeSpotify) set(body string) { f.mu.Lock(); f.player = body; f.mu.Unlock() }
func (f *fakeSpotify) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func song(uri, title string, playing bool) string {
	p := "false"
	if playing {
		p = "true"
	}
	return `{"is_playing":` + p + `,"progress_ms":41000,"item":{"name":"` + title + `","uri":"` + uri + `","duration_ms":200000,"artists":[{"name":"Artis Rahasia"}],` +
		`"album":{"images":[{"url":"https://i.scdn.co/big","width":640},{"url":"https://i.scdn.co/small","width":64}]}}}`
}

func rig(t *testing.T) (*Service, *fakeSpotify, *lockedBuf) {
	t.Helper()
	fs := &fakeSpotify{}
	ts := httptest.NewServer(fs)
	t.Cleanup(ts.Close)
	s, logs := newSvc(t)
	s.api = ts.URL
	return s, fs, logs
}

func TestPollTurnsThePlayerIntoTheNowPlayingState(t *testing.T) {
	s, fs, logs := rig(t)
	fs.set(song("spotify:track:1", "Judul Rahasia", true))
	if wait, again := s.poll(); !again || wait != pollPlaying {
		t.Fatalf("wait %v again %v", wait, again)
	}
	np, ok := s.Now()
	if !ok || np.Title != "Judul Rahasia" || np.Artist != "Artis Rahasia" || np.Paused || np.Dur != 200*time.Second ||
		np.Position != 41*time.Second || np.Cover != "https://i.scdn.co/small" {
		t.Fatalf("np %+v", np)
	}
	if !s.Playing() || s.Status().State != Memutar {
		t.Fatalf("state %v", s.Status().State)
	}
	if l := logs.String(); strings.Contains(l, "Rahasia") || strings.Contains(l, "scdn") || strings.Contains(l, "music api") {
		t.Fatalf("the poll is not logged, and nothing about a song is: %s", l)
	}
	fs.set(song("spotify:track:1", "Judul Rahasia", false))
	if wait, _ := s.poll(); wait != pollIdle || s.Status().State != Jeda {
		t.Fatalf("paused: wait %v state %v", wait, s.Status().State)
	}
}

func TestNothingPlayingIsReadyNotAnError(t *testing.T) {
	s, _, _ := rig(t)
	s.setState(Mulai, "")
	if _, again := s.poll(); !again || s.Status().State != Siap {
		t.Fatalf("state %v", s.Status().State)
	}
	if _, ok := s.Now(); ok {
		t.Fatal("a song with nothing playing")
	}
}

// Tunas only reads: the only call it ever makes is GET /me/player.
func TestTheOnlyCallIsReadingThePlayer(t *testing.T) {
	s, fs, _ := rig(t)
	fs.set(song("spotify:track:1", "A", true))
	s.poll()
	s.poll()
	for _, c := range fs.all() {
		if c != "GET /me/player" {
			t.Fatalf("a call that is not a read: %s", c)
		}
	}
}

// A change of song is announced once, after the debounce; the first read at start only learns the song; a song that
// goes on is not announced again.
func TestSongChangeIsAnnouncedOnce(t *testing.T) {
	s, fs, _ := rig(t)
	var mu sync.Mutex
	var got []NowPlaying
	s.OnTrack = func(np NowPlaying) { mu.Lock(); got = append(got, np); mu.Unlock() }
	fs.set(song("spotify:track:1", "Satu", true))
	s.poll()                               // start: no card
	s.poll()                               // the same song goes on: no card
	for _, n := range []string{"2", "3"} { // two quick changes
		fs.set(song("spotify:track:"+n, "Lagu"+n, true))
		s.poll()
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(AnnounceDelay + 400*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].Title != "Lagu3" {
		t.Fatalf("announced %d times: %+v", len(got), got)
	}
}

func TestExpiredLoginStopsTheWatchAndAsksToLogInAgain(t *testing.T) {
	s, fs, _ := rig(t)
	fs.mu.Lock()
	fs.status = 401
	fs.mu.Unlock()
	var said []string
	s.Notify = func(m string) { said = append(said, m) }
	if _, again := s.poll(); again {
		t.Fatal("it went on with a login that does not work")
	}
	if st := s.Status(); st.State != Galat || !st.NeedLogin || len(said) != 1 {
		t.Fatalf("%+v %v", st, said)
	}
}

func TestRateLimitIsWaitedForNotAnError(t *testing.T) {
	s, fs, _ := rig(t)
	fs.mu.Lock()
	fs.status = 429
	fs.mu.Unlock()
	if wait, again := s.poll(); !again || wait < 30*time.Second {
		t.Fatalf("wait %v again %v", wait, again)
	}
	if s.Status().State == Galat {
		t.Fatal("a 429 is not an error state")
	}
}

func TestCloseForgetsTheSong(t *testing.T) {
	s, fs, _ := rig(t)
	fs.set(song("spotify:track:1", "Satu", true))
	s.poll()
	s.Close()
	if _, ok := s.Now(); ok || s.Status().State != Mati {
		t.Fatal("the song stayed")
	}
}

// The login server answers only this computer's own page, needs the key of the run on /login, and /callback does
// nothing unless a login is waiting.
func TestLoginServerIsClosedToOtherPages(t *testing.T) {
	old := Addr
	Addr = "127.0.0.1:18898"
	defer func() { Addr = old }()
	s, _ := newSvc(t)
	if err := s.serve(); err != nil {
		t.Fatal(err)
	}
	defer s.stopServer()
	s.mu.Lock()
	key := s.key
	s.mu.Unlock()
	get := func(path, host string) int {
		r := httptest.NewRequest("GET", "http://"+host+path, nil)
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		return w.Code
	}
	for path, want := range map[string]int{"/login": 403, "/login?k=wrong": 403, "/login?k=" + key: 302, "/callback?state=nobody&code=x": 400, "/player": 404} {
		if got := get(path, Addr); got != want {
			t.Errorf("%s = %d, want %d", path, got, want)
		}
	}
	if got := get("/login?k="+key, "evil.example"); got != 403 {
		t.Errorf("another host = %d", got)
	}
}

// The network was down: Tunas connects again by itself, with a limit; a login problem is not retried.
func TestReconnectAfterTheNetworkWasDown(t *testing.T) {
	s, fs, _ := rig(t)
	fs.set(song("spotify:track:1", "Satu", true))
	var mu sync.Mutex
	var waits []time.Duration
	s.online = func() bool { return true }
	s.retrySleep = func(d time.Duration) {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		if d == 8*time.Second {
			time.Sleep(100 * time.Millisecond) // the first read of the new watch
		}
	}
	s.setState(Galat, ErrNetwork)
	waitFor(t, "connected again", func() bool { return s.Status().State == Memutar })
	s.Close()
}

func TestReconnectIgnoresALoginProblem(t *testing.T) {
	s, _ := newSvc(t)
	var n int
	var mu sync.Mutex
	s.retrySleep = func(time.Duration) { mu.Lock(); n++; mu.Unlock() }
	s.setState(Galat, ErrAuth)
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if n != 0 {
		t.Fatal("it retried a login problem")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}

var _ = context.Background
