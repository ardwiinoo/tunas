package agent

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/jokes"
)

func pngBytes(w, h int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

type jokeFake struct {
	API   // the rest of the API is never called
	mu    sync.Mutex
	reply JokeReply
	err   error
	asked []string
	wait  time.Duration
}

func (f *jokeFake) PostActivity(context.Context, []Bucket) error { return nil }

func (f *jokeFake) Joke(ctx context.Context, kind string) (JokeReply, error) {
	f.mu.Lock()
	f.asked = append(f.asked, kind)
	r, err, wait := f.reply, f.err, f.wait
	f.mu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return JokeReply{}, ctx.Err()
		}
	}
	return r, err
}

func (f *jokeFake) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

type jokeRig struct {
	a     *Agent
	api   *jokeFake
	fn    *fakeNotify
	now   time.Time
	shown []Joke
	logs  *bytes.Buffer
}

// Monday 2026-11-30 10:00, no quiet hours, nothing running.
func newJokeRig(t *testing.T) *jokeRig {
	t.Helper()
	r := &jokeRig{api: &jokeFake{reply: JokeReply{Text: "Kenapa ayam menyeberang?"}}, fn: &fakeNotify{st: NotifAccepts},
		now: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC), logs: &bytes.Buffer{}}
	r.a = &Agent{Cfg: testCfg(), Buf: openBuf(t), API: r.api, Notify: r.fn, Log: slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	r.a.init()
	r.a.Now = func() time.Time { return r.now }
	r.a.OnJoke = func(j Joke) { r.shown = append(r.shown, j) }
	r.a.JokeGo = func(f func()) { f() }
	r.a.JokeRand = func(int) int { return 0 }
	return r
}

func (r *jokeRig) next() (Joke, bool) { return r.a.NextJoke(context.Background(), r.now) }

func isDefault(s string) bool {
	for _, d := range jokes.Defaults() {
		if PlainText(d) == s {
			return true
		}
	}
	return false
}

func TestTextJokeIsShown(t *testing.T) {
	r := newJokeRig(t)
	j, ok := r.next()
	if !ok || j.Text != "Kenapa ayam menyeberang?" || len(j.Image) != 0 {
		t.Fatalf("joke = %+v %v", j, ok)
	}
	if got := r.api.calls(); len(got) != 1 || got[0] != "teks" {
		t.Fatalf("asked %v", got)
	}
	r.api.reply = JokeReply{Text: "Tunas 🌱 tumbuh ✅"} // the bubble font has no emoji
	if j, _ := r.next(); strings.ContainsAny(j.Text, "🌱✅") || !strings.HasPrefix(j.Text, "Tunas") {
		t.Fatalf("joke = %q", j.Text)
	}
}

func TestEveryFailureIsADefaultSentenceWithoutAnError(t *testing.T) {
	big := pngBytes(2001, 2000) // just over 4 million pixels: more than the laptop decodes
	tests := []struct {
		name  string
		reply JokeReply
		err   error
		wait  time.Duration
		kind  string
	}{
		{"no joke (204)", JokeReply{}, ErrNoJoke, 0, "teks"},
		{"HTTP 500", JokeReply{}, &StatusError{Code: 500}, 0, "teks"},
		{"HTTP 401", JokeReply{}, &StatusError{Code: 401, Reason: "unauthorized"}, 0, "teks"},
		{"network down", JokeReply{}, errors.New("connection refused to http://secret-host:1234"), 0, "teks"},
		{"too slow", JokeReply{Text: "late"}, nil, 10 * time.Second, "teks"},
		{"an empty text", JokeReply{Text: ""}, nil, 0, "teks"},
		{"a blank text", JokeReply{Text: "  \n "}, nil, 0, "teks"},
		{"a text over 200 characters", JokeReply{Text: strings.Repeat("a", 201)}, nil, 0, "teks"},
		{"a text with a control character", JokeReply{Text: "a\x07b"}, nil, 0, "teks"},
		{"a text of nothing but emoji", JokeReply{Text: "🌱🌱"}, nil, 0, "teks"},
		{"a picture request that fails", JokeReply{}, ErrNoJoke, 0, "gambar"},
		{"a picture without bytes", JokeReply{Type: "image/png"}, nil, 0, "gambar"},
		{"a picture that is not one", JokeReply{Image: []byte("<html>hi</html>"), Type: "image/png"}, nil, 0, "gambar"},
		{"a GIF", JokeReply{Image: []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), Type: "image/gif"}, nil, 0, "gambar"},
		{"a picture with too many pixels", JokeReply{Image: big, Type: "image/png"}, nil, 0, "gambar"},
		{"a picture over 4000 pixels wide", JokeReply{Image: pngBytes(4001, 1), Type: "image/png"}, nil, 0, "gambar"},
		{"a text where a picture was asked", JokeReply{Text: "x"}, nil, 0, "gambar"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newJokeRig(t)
			r.a.setJokesMode(map[string]string{"teks": "teks", "gambar": "gambar"}[tt.kind])
			r.api.reply, r.api.err, r.api.wait = tt.reply, tt.err, tt.wait
			start := time.Now()
			j, ok := r.next()
			if time.Since(start) > jokeTimeout+time.Second {
				t.Fatalf("took %v", time.Since(start))
			}
			if tt.name == "a text where a picture was asked" {
				// the server sends the right kind; a text answer to a picture request is still a default sentence
				if !ok || len(j.Image) != 0 {
					t.Fatalf("joke = %+v %v", j, ok)
				}
			}
			if !ok || len(j.Image) != 0 || !isDefault(j.Text) {
				t.Fatalf("joke = %+v ok=%v: not a default sentence", j, ok)
			}
			low := strings.ToLower(j.Text)
			for _, bad := range []string{"galat", "error", "gagal", "secret-host", "refused", "500", "401"} {
				if strings.Contains(low, bad) {
					t.Fatalf("the sentence mentions %q: %q", bad, j.Text)
				}
			}
			if r.a.JokesToday(r.now) != 1 {
				t.Fatalf("a default sentence counts as a joke: %d", r.a.JokesToday(r.now))
			}
		})
	}
}

func TestPictureJoke(t *testing.T) {
	r := newJokeRig(t)
	r.a.setJokesMode("gambar")
	png := pngBytes(200, 120)
	r.api.reply = JokeReply{Image: png, Type: "image/png"}
	j, ok := r.next()
	if !ok || j.Text != "" || !bytes.Equal(j.Image, png) {
		t.Fatalf("joke = %d bytes, text %q, ok %v", len(j.Image), j.Text, ok)
	}
	if got := r.api.calls(); len(got) != 1 || got[0] != "gambar" {
		t.Fatalf("asked %v", got)
	}
}

func TestModes(t *testing.T) {
	// mati: nothing, and the server is not asked
	r := newJokeRig(t)
	r.a.setJokesMode("mati")
	if _, ok := r.next(); ok || len(r.api.calls()) != 0 || r.a.JokesToday(r.now) != 0 {
		t.Fatal("a joke in mode mati")
	}
	if r.a.JokeOnClick(r.now, func(int) int { return 0 }) || len(r.shown) != 0 {
		t.Fatal("a click brought a joke in mode mati")
	}
	// default teks until the server says
	r = newJokeRig(t)
	if r.a.JokesMode() != "teks" {
		t.Fatalf("default mode %q", r.a.JokesMode())
	}
	r.a.setJokesMode("")
	r.a.setJokesMode("naga")
	if r.a.JokesMode() != "teks" {
		t.Fatalf("a bad mode was taken: %q", r.a.JokesMode())
	}
	// teks never asks for a picture
	for i := 0; i < 5; i++ {
		r.next()
		r.a.releaseJoke()
	}
	for _, k := range r.api.calls() {
		if k != "teks" {
			t.Fatalf("asked for %q in mode teks", k)
		}
	}
	// campur: the coin picks
	r = newJokeRig(t)
	r.a.setJokesMode("campur")
	for _, coin := range []int{0, 1, 1, 0} {
		c := coin
		r.a.JokeRand = func(n int) int {
			if n == 2 {
				return c
			}
			return 0
		}
		r.next()
	}
	if got := strings.Join(r.api.calls(), ","); got != "teks,gambar,gambar,teks" {
		t.Fatalf("campur asked %s", got)
	}
}

func TestDailyLimit(t *testing.T) {
	r := newJokeRig(t)
	r.a.Cfg.Jokes.MaxPerDay = 3
	for i := 0; i < 3; i++ {
		if _, ok := r.next(); !ok {
			t.Fatalf("joke %d refused", i+1)
		}
	}
	if _, ok := r.next(); ok {
		t.Fatal("a fourth joke")
	}
	if got := len(r.api.calls()); got != 3 {
		t.Fatalf("the server was asked %d times", got)
	}
	if r.a.JokesToday(r.now) != 3 {
		t.Fatalf("count %d", r.a.JokesToday(r.now))
	}
	r.now = r.now.Add(14 * time.Hour) // still the same day, 00:00 is 14 h later at 10:00
	r.now = time.Date(2026, 11, 30, 23, 59, 0, 0, time.UTC)
	if _, ok := r.next(); ok {
		t.Fatal("a joke at 23:59 of the same day")
	}
	r.now = time.Date(2026, 12, 1, 0, 1, 0, 0, time.UTC)
	if _, ok := r.next(); !ok {
		t.Fatal("the count did not reset the next day")
	}
	if r.a.JokesToday(r.now) != 1 {
		t.Fatalf("count after reset %d", r.a.JokesToday(r.now))
	}
	// the default limit is 8
	r2 := newJokeRig(t)
	if r2.a.Cfg.Jokes.MaxPerDay != 8 || r2.a.Cfg.Jokes.ClickOneIn != 4 {
		t.Fatalf("defaults %+v", r2.a.Cfg.Jokes)
	}
}

func TestOnlyOneJokeOnItsWay(t *testing.T) {
	r := newJokeRig(t)
	r.api.wait = 300 * time.Millisecond
	done := make(chan bool)
	go func() { _, ok := r.next(); done <- ok }()
	for i := 0; i < 100 && len(r.api.calls()) == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := r.next(); ok {
		t.Fatal("a second joke while the first is on its way")
	}
	if !<-done {
		t.Fatal("the first joke failed")
	}
	if _, ok := r.next(); !ok {
		t.Fatal("no joke after the first arrived")
	}
}

func TestJokesWaitForDoNotDisturb(t *testing.T) {
	cases := []struct {
		name string
		set  func(*jokeRig)
	}{
		{"manual /dnd", func(r *jokeRig) { u := r.now.Add(time.Hour); r.a.setAmbient(&u, "") }},
		{"a full screen", func(r *jokeRig) { r.fn.st = NotifBusy }},
		{"a full screen game", func(r *jokeRig) { r.fn.st = NotifD3DFullScr }},
		{"a presentation", func(r *jokeRig) { r.fn.st = NotifPresentation }},
		{"a locked screen", func(r *jokeRig) { r.fn.st = NotifNotPresent }},
		{"a video call app (Zoom)", func(r *jokeRig) { r.a.noteForeground("Zoom.exe") }},
		{"Teams", func(r *jokeRig) { r.a.noteForeground("ms-teams.exe") }},
		{"screen recording (OBS)", func(r *jokeRig) { r.a.noteForeground("obs64.exe") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newJokeRig(t)
			c.set(r)
			if _, ok := r.next(); ok {
				t.Fatal("a joke while the owner must not be disturbed")
			}
			if r.a.JokeOnClick(r.now, func(int) int { return 0 }); len(r.shown) != 0 {
				t.Fatal("a click brought a joke")
			}
			if len(r.api.calls()) != 0 || r.a.JokesToday(r.now) != 0 {
				t.Fatalf("the server was asked (%v) or it counted (%d)", r.api.calls(), r.a.JokesToday(r.now))
			}
		})
	}
	// and it is back as soon as the reason is gone
	r := newJokeRig(t)
	r.fn.st = NotifBusy
	r.next()
	r.fn.st = NotifAccepts
	if _, ok := r.next(); !ok {
		t.Fatal("no joke after the full screen ended")
	}
}

func TestClickChance(t *testing.T) {
	r := newJokeRig(t)
	for _, tt := range []struct {
		roll int
		want bool
	}{{0, true}, {1, false}, {2, false}, {3, false}} {
		before := len(r.shown)
		got := r.a.JokeOnClick(r.now, func(n int) int {
			if n != 4 {
				t.Fatalf("the chance is 1 in %d", n)
			}
			return tt.roll
		})
		if got != tt.want || (len(r.shown) > before) != tt.want {
			t.Fatalf("roll %d: got %v shown %d", tt.roll, got, len(r.shown)-before)
		}
		if tt.want {
			r.shown = nil
		}
	}
	// 1 click in 4 over many clicks (a fair roll)
	r = newJokeRig(t)
	r.a.Cfg.Jokes.MaxPerDay = 50
	n := 0
	for i := 0; i < 400; i++ {
		if r.a.JokeOnClick(r.now, func(m int) int { return i % m }) {
			n++
		}
	}
	if n != 50 { // capped at 50 a day: 100 rolls came up, 50 jokes showed
		if r.a.JokesToday(r.now) != 50 {
			t.Fatalf("%d jokes over 400 clicks", r.a.JokesToday(r.now))
		}
	}
	// the chance is a setting
	r = newJokeRig(t)
	r.a.Cfg.Jokes.ClickOneIn = 1
	if !r.a.JokeOnClick(r.now, func(m int) int { return m - 1 }) {
		t.Fatal("1 in 1 must always bring a joke")
	}
}

func TestMorningJokeFollowsTheGreetingOncePerDay(t *testing.T) {
	g := newGreetRig(t)
	var shown []Joke
	api := &jokeFake{API: g.api, reply: JokeReply{Text: "satu candaan"}}
	g.a.API = &greetJokeAPI{day: g.api, joke: api}
	g.a.OnJoke = func(j Joke) { shown = append(shown, j) }
	g.a.JokeGo = func(f func()) { f() }
	g.a.JokeRand = func(int) int { return 0 }
	g.step(false)
	g.step(false)
	if len(g.said) != 1 || len(shown) != 1 || shown[0].Text != "satu candaan" {
		t.Fatalf("greetings %q, jokes %+v", g.said, shown)
	}
	for i := 0; i < 5; i++ {
		g.now = g.now.Add(time.Minute)
		g.step(false)
	}
	if len(shown) != 1 {
		t.Fatalf("%d jokes the same morning", len(shown))
	}
	// mode mati: the greeting still comes, the joke does not
	g2 := newGreetRig(t)
	var shown2 []Joke
	g2.a.API = &greetJokeAPI{day: g2.api, joke: &jokeFake{reply: JokeReply{Text: "x"}}}
	g2.a.OnJoke = func(j Joke) { shown2 = append(shown2, j) }
	g2.a.JokeGo = func(f func()) { f() }
	g2.a.setJokesMode("mati")
	g2.step(false)
	g2.step(false)
	if len(g2.said) != 1 || len(shown2) != 0 {
		t.Fatalf("mati: greetings %q jokes %+v", g2.said, shown2)
	}
	// no joke without a greeting: an idle laptop says nothing
	g3 := newGreetRig(t)
	var shown3 []Joke
	g3.a.API = &greetJokeAPI{day: g3.api, joke: &jokeFake{reply: JokeReply{Text: "x"}}}
	g3.a.OnJoke = func(j Joke) { shown3 = append(shown3, j) }
	g3.a.JokeGo = func(f func()) { f() }
	g3.step(true)
	g3.step(true)
	if len(g3.said) != 0 || len(shown3) != 0 {
		t.Fatalf("idle: greetings %q jokes %+v", g3.said, shown3)
	}
}

// greetJokeAPI answers both the day numbers and the jokes.
type greetJokeAPI struct {
	API  // the rest is never called
	day  *dayFake
	joke *jokeFake
}

func (g *greetJokeAPI) PostActivity(context.Context, []Bucket) error { return nil }
func (g *greetJokeAPI) Day(ctx context.Context) (DayInfo, error)     { return g.day.Day(ctx) }
func (g *greetJokeAPI) Joke(ctx context.Context, kind string) (JokeReply, error) {
	return g.joke.Joke(ctx, kind)
}

func TestJokeShowFor(t *testing.T) {
	if got := JokeShowFor("pendek"); got != JokeMinShow {
		t.Errorf("short = %v", got)
	}
	if got := JokeShowFor(strings.Repeat("a", 200)); got != JokeMaxShow {
		t.Errorf("long = %v", got)
	}
	mid := JokeShowFor(strings.Repeat("a", 100))
	if mid <= JokeMinShow || mid >= JokeMaxShow {
		t.Errorf("mid = %v", mid)
	}
}

// ---- nothing is stored, nothing is logged ----

func TestLogsHaveNoJokeContent(t *testing.T) {
	r := newJokeRig(t)
	const secret = "rahasia-candaan-jangan-dicatat"
	r.api.reply = JokeReply{Text: secret}
	r.next()
	r.api.err = errors.New("dial tcp 10.9.8.7:443: " + secret)
	r.next()
	r.api.err = nil
	r.api.reply = JokeReply{Text: secret + strings.Repeat("x", 300)}
	r.next()
	if out := r.logs.String(); strings.Contains(out, secret) || strings.Contains(out, "10.9.8.7") {
		t.Fatalf("the log has joke content:\n%s", out)
	}
}

func TestJokesAreNeverStored(t *testing.T) {
	r := newJokeRig(t)
	ctx := context.Background()
	before := dumpKV(t, r)
	r.a.Cfg.Jokes.MaxPerDay = 50
	r.api.reply = JokeReply{Text: "teks-yang-tidak-boleh-disimpan"}
	for i := 0; i < 6; i++ {
		r.a.NextJoke(ctx, r.now)
	}
	r.a.setJokesMode("gambar")
	r.api.reply = JokeReply{Image: pngBytes(40, 30), Type: "image/png"}
	r.a.NextJoke(ctx, r.now)
	if after := dumpKV(t, r); after != before {
		t.Fatalf("the buffer changed:\nbefore %s\nafter  %s", before, after)
	}
}

func dumpKV(t *testing.T, r *jokeRig) string {
	t.Helper()
	var b strings.Builder
	for _, k := range []string{"greet.day", "ambient.state", "focus.cur", "pet.haus", "last_event_id", "categories", "jokes", "joke", "jokes.mode", "joke.count"} {
		v, err := r.a.Buf.GetKV(context.Background(), k)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(k + "=" + v + ";")
	}
	return b.String()
}

// joke.go never writes to the buffer or to a file and logs only fixed words.
func TestJokeCodeHasNoStorage(t *testing.T) {
	b, err := os.ReadFile("joke.go")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := regexp.MustCompile(`a\.Buf|\.SetKV|\.GetKV|os\.(Create|WriteFile|OpenFile|Mkdir)|ioutil\.|database/sql|net/http\.Get|http\.Get\(|http\.Post|net\.Dial`)
	for _, loc := range forbidden.FindAllIndex(b, -1) {
		line := bytes.Count(b[:loc[0]], []byte("\n")) + 1
		t.Errorf("joke.go:%d: %q", line, b[loc[0]:loc[1]])
	}
	// the log calls carry no variable text
	for _, m := range regexp.MustCompile(`a\.Log\.\w+\(([^)]*)\)`).FindAllSubmatch(b, -1) {
		if strings.Contains(string(m[1]), "err") || strings.Contains(string(m[1]), "text") || strings.Contains(string(m[1]), "r.") {
			t.Errorf("a log call with variable content: %s", m[0])
		}
	}
}

// ---- the client ----

func TestClientJoke(t *testing.T) {
	png := pngBytes(30, 20)
	var hosts []string
	var paths []string
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hosts = append(hosts, r.Host)
		paths = append(paths, r.URL.RequestURI())
		auth = r.Header.Get("Authorization")
		switch r.URL.Query().Get("type") {
		case "teks":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"kind":"teks","text":"satu candaan"}`))
		case "gambar":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		case "kosong":
			w.WriteHeader(204)
		case "rusak":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"kind":`))
		case "html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>"))
		case "besar":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(append(png, make([]byte, jokes.MaxImageBytes)...))
		default:
			http.Error(w, "x", 500)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tnd_secret")
	ctx := context.Background()
	r, err := c.Joke(ctx, "teks")
	if err != nil || r.Text != "satu candaan" || auth != "Bearer tnd_secret" || paths[0] != "/v1/agent/joke?type=teks" {
		t.Fatalf("text: %+v %v %q %v", r, err, auth, paths)
	}
	r, err = c.Joke(ctx, "gambar")
	if err != nil || r.Type != "image/png" || !bytes.Equal(r.Image, png) {
		t.Fatalf("picture: %+v %v", r, err)
	}
	// a kind outside teks and gambar is not even sent
	n := len(paths)
	for _, k := range []string{"", "kosong", "video", "teks&x=1", "../x"} {
		if _, err := c.Joke(ctx, k); !errors.Is(err, ErrNoJoke) {
			t.Errorf("kind %q: %v", k, err)
		}
	}
	if len(paths) != n {
		t.Fatalf("requests for invalid kinds: %v", paths[n:])
	}
	// every answer that is not a joke is an error (the caller turns it into a default sentence)
	for name, h := range map[string]http.HandlerFunc{
		"204": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) },
		"broken JSON": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"kind":`))
		},
		"html": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>"))
		},
		"over 1 MB": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(append(png, make([]byte, jokes.MaxImageBytes)...))
		},
		"500": func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", 500) },
	} {
		s2 := httptest.NewServer(h)
		_, err := NewClient(s2.URL, "t").Joke(ctx, "gambar")
		s2.Close()
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// only the server of the client is ever contacted
	for _, h := range hosts {
		if h != strings.TrimPrefix(srv.URL, "http://") {
			t.Errorf("a request to %q", h)
		}
	}
}

// The laptop asks the Tunas server for a joke and never contacts the source or
// any picture host: no Candaan address, no joke client or fetcher in the agent,
// the overlay or the agent binary.
func TestAgentNeverTalksToTheJokeSource(t *testing.T) {
	forbidden := regexp.MustCompile(`candaan|jokes\.NewClient|jokes\.NewFetcher|jokes\.Fetcher|jokes\.Client|jokes\.DefaultBase`)
	for _, dir := range []string{".", "../overlay", "../../cmd/agent"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			b, _ := os.ReadFile(dir + "/" + name)
			if loc := forbidden.FindIndex(b); loc != nil {
				t.Errorf("%s/%s mentions %q", dir, name, b[loc[0]:loc[1]])
			}
		}
	}
}
