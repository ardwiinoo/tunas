package main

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
	"sync"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/secret"
)

type fakeProt struct{}

func (fakeProt) Protect(b []byte) ([]byte, error) {
	out := make([]byte, len(b)) // reversed: not readable as it was
	for i := range b {
		out[len(b)-1-i] = b[i] ^ 0x55
	}
	return out, nil
}
func (fakeProt) Unprotect(b []byte) ([]byte, error) { return nil, errors.New("not needed") }

func TestPKCEChallengeMatchesRFC7636(t *testing.T) {
	// the example of RFC 7636, appendix B
	if got := challengeOf("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("challenge %s", got)
	}
	v, c, err := pkcePair()
	if err != nil || len(v) < 43 || len(v) > 128 || c != challengeOf(v) {
		t.Fatalf("verifier %d chars, err %v", len(v), err)
	}
}

func TestOnlyTheFiveScopes(t *testing.T) {
	want := "streaming user-read-email user-read-private user-read-playback-state user-modify-playback-state"
	if strings.Join(scopes, " ") != want {
		t.Fatalf("scopes: %v", scopes)
	}
	a := newAuth("cid", "http://127.0.0.1:8888/callback", secret.Store{})
	u, _ := a.loginURL()
	if !strings.Contains(u, "code_challenge_method=S256") || strings.Contains(u, "client_secret") || !strings.Contains(u, "client_id=cid") {
		t.Fatalf("login url: %s", u)
	}
}

func TestLocalServerRefusesForeignRequests(t *testing.T) {
	s := newServer("127.0.0.1:8888", newAuth("c", "r", secret.Store{}), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), false)
	h := s.handler()
	do := func(host, origin, key, path string) int {
		r := httptest.NewRequest("GET", "http://"+host+path, nil)
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if key != "" {
			r.Header.Set("X-Spike-Key", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := do("127.0.0.1:8888", "", "", "/token"); c != 403 {
		t.Fatalf("no key: %d", c)
	}
	if c := do("127.0.0.1:8888", "https://evil.example", s.key, "/token"); c != 403 {
		t.Fatalf("foreign origin: %d", c)
	}
	if c := do("evil.example:8888", "", s.key, "/token"); c != 403 {
		t.Fatalf("DNS rebinding host: %d", c)
	}
	if c := do("localhost:8888", "", s.key, "/token"); c != 403 {
		t.Fatalf("localhost host: %d", c)
	}
	if c := do("127.0.0.1:8888", "http://127.0.0.1:8888", s.key, "/token"); c != 401 {
		t.Fatalf("a good request reaches the token step (no login here): %d", c)
	}
}

func TestLogNeverHoldsATitleOrAToken(t *testing.T) {
	var logs bytes.Buffer
	s := newServer("127.0.0.1:8888", newAuth("c", "r", secret.Store{}), slog.New(slog.NewTextHandler(&logs, nil)), false)
	body, _ := json.Marshal(map[string]any{"name": "state", "data": map[string]any{
		"paused": false, "position": 1234, "track_name": "Lagu Rahasia", "artist": "Penyanyi", "access_token": "BQD-secret", "title": "Window Title"}})
	r := httptest.NewRequest("POST", "http://127.0.0.1:8888/event", bytes.NewReader(body))
	r.Header.Set("X-Spike-Key", s.key)
	s.handler().ServeHTTP(httptest.NewRecorder(), r)
	out := logs.String()
	for _, bad := range []string{"Lagu Rahasia", "Penyanyi", "BQD-secret", "Window Title", "track_name"} {
		if strings.Contains(out, bad) {
			t.Fatalf("the log has %q: %s", bad, out)
		}
	}
	if !strings.Contains(out, "position=1234") {
		t.Fatalf("the numbers are missing: %s", out)
	}
}

func authAgainst(t *testing.T, h http.HandlerFunc) (*auth, *time.Time, string) {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	dir := t.TempDir()
	a := newAuth("cid", "r", secret.Store{Path: filepath.Join(dir, "t.bin"), P: fakeProt{}})
	a.endpoint = ts.URL
	now := time.Unix(1_000_000, 0)
	a.now = func() time.Time { return now }
	return a, &now, dir
}

func TestRefreshRotatesAndKeepsTheOldWhenNoneIsSent(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	a, now, _ := authAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		seen = append(seen, r.Form.Get("refresh_token"))
		n := len(seen)
		mu.Unlock()
		if r.Form.Get("client_secret") != "" || r.Header.Get("Authorization") != "" {
			t.Error("a secret was sent")
		}
		resp := map[string]any{"access_token": "A" + string(rune('0'+n)), "expires_in": 3600}
		if n == 1 {
			resp["refresh_token"] = "R2" // rotated
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	a.tok = tokens{Access: "old", Refresh: "R1", Expires: now.Add(-time.Hour)}
	if tok, err := a.Token(context.Background()); err != nil || tok != "A1" {
		t.Fatalf("%v %v", tok, err)
	}
	if tok, _ := a.Token(context.Background()); tok != "A1" || len(seen) != 1 {
		t.Fatal("a fresh token was refreshed again")
	}
	*now = now.Add(2 * time.Hour)
	if tok, err := a.Token(context.Background()); err != nil || tok != "A2" {
		t.Fatalf("%v %v", tok, err)
	}
	if seen[0] != "R1" || seen[1] != "R2" {
		t.Fatalf("the rotated refresh token was not used: %v", seen)
	}
	if a.tok.Refresh != "R2" {
		t.Fatal("refresh token lost")
	}
}

func TestInvalidRefreshTokenAsksForANewLoginAndClearsTheStore(t *testing.T) {
	a, now, dir := authAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	})
	a.tok = tokens{Access: "x", Refresh: "R", Expires: now.Add(-time.Hour)}
	_, err := a.Token(context.Background())
	if !errors.Is(err, ErrReauth) {
		t.Fatalf("%v", err)
	}
	if a.tok.Refresh != "" {
		t.Fatal("the dead refresh token is still kept")
	}
	if _, err := a.Token(context.Background()); !errors.Is(err, ErrReauth) {
		t.Fatal("second call must ask for a login without calling out")
	}
	_ = dir
}

func TestAServerErrorKeepsTheTokens(t *testing.T) {
	a, now, _ := authAgainst(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	a.tok = tokens{Access: "x", Refresh: "R", Expires: now.Add(-time.Hour)}
	if _, err := a.Token(context.Background()); err == nil || errors.Is(err, ErrReauth) {
		t.Fatalf("%v", err)
	}
	if a.tok.Refresh != "R" {
		t.Fatal("tokens dropped for a 503")
	}
}

func TestTokenFileIsNotPlain(t *testing.T) {
	a, now, dir := authAgainst(t, func(w http.ResponseWriter, r *http.Request) {})
	a.tok = tokens{Access: "SECRETACCESS", Refresh: "SECRETREFRESH", Expires: now.Add(time.Hour)}
	if err := a.save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "t.bin"))
	if bytes.Contains(b, []byte("SECRETACCESS")) || bytes.Contains(b, []byte("secretaccess")) {
		t.Fatal("token in clear in the file")
	}
}

func TestAPIStatsCountThePastHourAnd429(t *testing.T) {
	s := newAPIStats()
	now := time.Unix(0, 0)
	s.now = func() time.Time { return now }
	s.add("GET /search", 200)
	now = now.Add(30 * time.Minute)
	s.add("GET /search", 429)
	if n := s.LastHour(); n != 2 || s.n429 != 1 {
		t.Fatalf("%d %d", n, s.n429)
	}
	now = now.Add(45 * time.Minute)
	if n := s.LastHour(); n != 1 {
		t.Fatalf("%d", n)
	}
}

// The rules: no librespot, no recording of audio, no display affinity, no window titles.
func TestNoForbiddenWays(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, bad := range []string{"librespot", "SetWindowDisplayAffinity", "GetWindowText", "loopback capture", "MediaRecorder", "captureStream", "youtube"} {
			if strings.Contains(strings.ToLower(string(b)), strings.ToLower(bad)) {
				t.Errorf("%s has %q", f, bad)
			}
		}
	}
	html, _ := os.ReadFile("player.html")
	if strings.Contains(string(html), "track_window.current_track.name") || strings.Contains(string(html), "artists") {
		t.Error("the page reads a title or an artist")
	}
}
