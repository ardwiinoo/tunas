package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ardwiinoo/tunas/internal/jokes"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

type fakeJokes struct {
	mode  string
	state jokes.State
	res   jokes.Result
	ok    bool
	asked []string
}

func (f *fakeJokes) Mode(context.Context) string { return f.mode }
func (f *fakeJokes) State(context.Context) jokes.State {
	st := f.state
	if st.Mode == "" {
		st.Mode = f.mode
	}
	return st
}
func (f *fakeJokes) Joke(_ context.Context, kind string) (jokes.Result, bool) {
	f.asked = append(f.asked, kind)
	return f.res, f.ok
}

func jokeServer(t *testing.T, fj *fakeJokes) (*httptest.Server, string) {
	t.Helper()
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	srv := httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db, Jokes: fj}))
	t.Cleanup(srv.Close)
	return srv, token
}

func getRaw(t *testing.T, url, token string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestJokeEndpoint(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 1, 2, 3}
	fj := &fakeJokes{mode: "campur", ok: true, res: jokes.Result{Kind: jokes.KindText, Text: "satu candaan"}}
	srv, token := jokeServer(t, fj)

	resp, body := getRaw(t, srv.URL+"/v1/agent/joke?type=teks", token)
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || string(body) != "{\"kind\":\"teks\",\"text\":\"satu candaan\"}\n" {
		t.Fatalf("text: %d %q %v", resp.StatusCode, body, resp.Header)
	}

	fj.res = jokes.Result{Kind: jokes.KindPhoto, Image: jokes.Image{Data: png, Type: "image/png"}}
	resp, body = getRaw(t, srv.URL+"/v1/agent/joke?type=gambar", token)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || !bytes.Equal(body, png) || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("picture: %d %v %q", resp.StatusCode, resp.Header, body)
	}

	// not allowed or failed: 204 and nothing in the body
	fj.ok = false
	for _, typ := range []string{"teks", "gambar"} {
		resp, body = getRaw(t, srv.URL+"/v1/agent/joke?type="+typ, token)
		if resp.StatusCode != 204 || len(body) != 0 {
			t.Fatalf("%s failure: %d %q", typ, resp.StatusCode, body)
		}
	}

	// a picture answer without usable bytes or with a wrong type is never forwarded
	fj.ok = true
	for _, bad := range []jokes.Image{{}, {Data: png, Type: "text/html"}, {Data: png, Type: "image/gif"}, {Data: png}} {
		fj.res = jokes.Result{Kind: jokes.KindPhoto, Image: bad}
		if resp, body = getRaw(t, srv.URL+"/v1/agent/joke?type=gambar", token); resp.StatusCode != 204 || len(body) != 0 {
			t.Fatalf("bad picture %+v: %d %q", bad, resp.StatusCode, body)
		}
	}

	// the type is checked before anything is fetched
	n := len(fj.asked)
	for _, typ := range []string{"", "video", "TEKS", "teks,gambar", "../x"} {
		if resp, _ = getRaw(t, srv.URL+"/v1/agent/joke?type="+typ, token); resp.StatusCode != 400 {
			t.Errorf("type %q: %d", typ, resp.StatusCode)
		}
	}
	if len(fj.asked) != n {
		t.Fatal("the source was asked for an invalid type")
	}

	// needs a device token
	for _, tok := range []string{"", "wrong"} {
		if resp, _ = getRaw(t, srv.URL+"/v1/agent/joke?type=teks", tok); resp.StatusCode != 401 {
			t.Errorf("token %q: %d", tok, resp.StatusCode)
		}
	}
}

func TestStateCarriesTheJokeMode(t *testing.T) {
	fj := &fakeJokes{mode: "gambar"}
	srv, token := jokeServer(t, fj)
	h := &harness{t: t, srv: srv}
	if code, out := h.do("GET", "/v1/agent/state", token, nil); code != 200 || out["jokes_mode"] != "gambar" {
		t.Fatalf("state %d %v", code, out)
	}
	// without a joke source the field is empty and the endpoint does not exist
	h2 := newHarness(t)
	if code, out := h2.do("GET", "/v1/agent/state", h2.token, nil); code != 200 || out["jokes_mode"] != "" {
		t.Fatalf("state %d %v", code, out)
	}
	if resp, _ := getRaw(t, h2.srv.URL+"/v1/agent/joke?type=teks", h2.token); resp.StatusCode != 404 && resp.StatusCode != 405 {
		t.Fatalf("no source: %d", resp.StatusCode)
	}
}

func TestJokesAreOnTheBubbleWhitelist(t *testing.T) {
	if !laptopCommands["jokes"] {
		t.Fatal("jokes is not a bubble command")
	}
}

func TestStateCarriesTheTimingSettingsAndStillTheOldMode(t *testing.T) {
	click, limit, morning := 0, 12, false
	fj := &fakeJokes{state: jokes.State{Mode: "campur", Show: "lama", Morning: &morning, Times: []string{"10:30", "15:00"}, Click: &click, Limit: &limit}}
	srv, token := jokeServer(t, fj)
	h := &harness{t: t, srv: srv}
	code, out := h.do("GET", "/v1/agent/state", token, nil)
	if code != 200 || out["jokes_mode"] != "campur" {
		t.Fatalf("an older laptop reads jokes_mode: %d %v", code, out["jokes_mode"])
	}
	j, _ := out["jokes"].(map[string]any)
	if j["mode"] != "campur" || j["show"] != "lama" || j["morning"] != false || j["click"] != float64(0) || j["limit"] != float64(12) {
		t.Fatalf("jokes = %v", j)
	}
	if ts, _ := j["times"].([]any); len(ts) != 2 || ts[0] != "10:30" || ts[1] != "15:00" {
		t.Fatalf("times = %v", j["times"])
	}
	// nothing set: only the mode is sent (the laptop then uses its yaml and the defaults)
	fj2 := &fakeJokes{mode: "teks"}
	srv2, token2 := jokeServer(t, fj2)
	h2 := &harness{t: t, srv: srv2}
	_, out = h2.do("GET", "/v1/agent/state", token2, nil)
	j, _ = out["jokes"].(map[string]any)
	if len(j) != 1 || j["mode"] != "teks" || out["jokes_mode"] != "teks" {
		t.Fatalf("unset settings were sent: %v", j)
	}
	// a server without a joke source sends neither
	h3 := newHarness(t)
	_, out = h3.do("GET", "/v1/agent/state", h3.token, nil)
	if out["jokes"] != nil || out["jokes_mode"] != "" {
		t.Fatalf("no source: %v %v", out["jokes"], out["jokes_mode"])
	}
}
