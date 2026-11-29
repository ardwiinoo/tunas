package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ardwiinoo/tunas/internal/jokes"
)

// The daily joke on the laptop (PRD Fase 14b). A joke is asked from the Tunas
// server only (GET /v1/agent/joke); the agent never talks to another host. Nothing
// of a joke is stored: not in the buffer, not on disk, not in the log. The only
// state kept here is a count of today's jokes, in memory.

// JokeReply is the server's answer: a sentence or the bytes of a picture.
type JokeReply struct {
	Text  string
	Image []byte
	Type  string // "image/jpeg" or "image/png" for a picture
}

// ErrNoJoke means the server has no joke to give (the mode does not allow it, or
// its source failed): the agent says a default sentence instead.
var ErrNoJoke = errors.New("no joke")

// Joke asks GET /v1/agent/joke?type=teks|gambar.
func (c *Client) Joke(ctx context.Context, kind string) (JokeReply, error) {
	if kind != jokes.KindText && kind != jokes.KindPhoto {
		return JokeReply{}, ErrNoJoke
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/agent/joke?type="+kind, nil)
	if err != nil {
		return JokeReply{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return JokeReply{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return JokeReply{}, ErrNoJoke
	case resp.StatusCode != http.StatusOK:
		return JokeReply{}, &StatusError{Code: resp.StatusCode}
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	switch ct {
	case "image/jpeg", "image/png":
		b, err := io.ReadAll(io.LimitReader(resp.Body, jokes.MaxImageBytes+1))
		if err != nil || len(b) > jokes.MaxImageBytes {
			return JokeReply{}, ErrNoJoke
		}
		return JokeReply{Image: b, Type: ct}, nil
	case "application/json":
		var out struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&out); err != nil {
			return JokeReply{}, ErrNoJoke
		}
		return JokeReply{Text: out.Text}, nil
	}
	return JokeReply{}, ErrNoJoke
}

// JokeAPI is the part of the client the jokes need.
type JokeAPI interface {
	Joke(ctx context.Context, kind string) (JokeReply, error)
}

// Joke is what the laptop shows: a sentence or a picture (exactly one is set).
type Joke struct {
	Text  string
	Image []byte // a JPEG or PNG that passed jokes.CheckDecodable
}

// Timing of the daily joke.
const (
	jokeTimeout = 4 * time.Second // the server gives up on its source after 3 s
	// JokeMinShow and JokeMaxShow bound how long a text joke stays up.
	JokeMinShow = 7 * time.Second
	JokeMaxShow = 15 * time.Second
	// morningJokeGap is the wait after the morning greeting before its joke
	// (so the greeting is read first).
	morningJokeGap = 2 * time.Second
)

// JokeShowFor is how long a text joke stays up: time to read it.
func JokeShowFor(text string) time.Duration {
	d := 5*time.Second + time.Duration(len([]rune(text)))*70*time.Millisecond
	return min(max(d, JokeMinShow), JokeMaxShow)
}

type jokeState struct {
	mu       sync.Mutex
	mode     string // "" until the server says: then jokes.DefaultMode
	day      string
	used     int
	inFlight bool
}

// setJokesMode applies the server's /jokes mode ("" or an unknown mode is ignored).
func (a *Agent) setJokesMode(m string) {
	if !jokes.ValidMode(m) {
		return
	}
	a.joke.mu.Lock()
	a.joke.mode = m
	a.joke.mu.Unlock()
}

// JokesMode is the current mode.
func (a *Agent) JokesMode() string {
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	if a.joke.mode == "" {
		return jokes.DefaultMode
	}
	return a.joke.mode
}

// JokesToday is how many jokes were shown today.
func (a *Agent) JokesToday(now time.Time) int {
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	if a.joke.day != now.Format(time.DateOnly) {
		return 0
	}
	return a.joke.used
}

// reserveJoke checks whether a joke may be shown now and, if so, counts it
// (before the request, so that a quick series of clicks cannot go over the
// daily limit while one is still on its way). A joke waits for the same
// things an ambient bubble does: the owner's do-not-disturb, a full screen or
// presentation, a locked screen, and the apps on the dnd_apps list (video
// calls and screen sharing). It does not use the bubble budget: the owner
// asked for it (a click) or it follows the morning greeting.
func (a *Agent) reserveJoke(now time.Time) (kind string, ok bool) {
	mode := a.JokesMode()
	if mode == jokes.ModeOff {
		return "", false
	}
	if why := a.DNDReason(now); why != "" {
		a.Log.Debug("joke held back", "why", "dnd:"+why)
		return "", false
	}
	max := a.Cfg.Jokes.MaxPerDay
	if max <= 0 {
		max = 8
	}
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	if day := now.Format(time.DateOnly); a.joke.day != day {
		a.joke.day, a.joke.used = day, 0
	}
	if a.joke.used >= max || a.joke.inFlight {
		return "", false
	}
	a.joke.used++
	a.joke.inFlight = true
	return pickKind(mode, a.jokeRand()), true
}

func (a *Agent) jokeRand() func(int) int {
	if a.JokeRand != nil {
		return a.JokeRand
	}
	return rand.IntN
}

func (a *Agent) releaseJoke() {
	a.joke.mu.Lock()
	a.joke.inFlight = false
	a.joke.mu.Unlock()
}

// pickKind turns a mode into the kind of this joke (a mix flips a coin).
func pickKind(mode string, rnd func(int) int) string {
	switch mode {
	case jokes.ModePhoto:
		return jokes.KindPhoto
	case jokes.ModeMix:
		if rnd(2) == 1 {
			return jokes.KindPhoto
		}
	}
	return jokes.KindText
}

// NextJoke fetches the joke of a trigger. ok is false when no joke may show
// now (mode mati, do-not-disturb, today's limit reached, one already on its
// way). Any failure - a timeout, no answer, a bad status, a broken or unsafe
// picture, an empty text - gives a default sentence and no error: the owner never
// sees one.
func (a *Agent) NextJoke(ctx context.Context, now time.Time) (Joke, bool) {
	kind, ok := a.reserveJoke(now)
	if !ok {
		return Joke{}, false
	}
	defer a.releaseJoke()
	return a.fetchJoke(ctx, kind), true
}

func (a *Agent) fetchJoke(ctx context.Context, kind string) Joke {
	fallback := Joke{Text: PlainText(jokes.Default(a.jokeRand()))}
	api, ok := a.API.(JokeAPI)
	if !ok {
		return fallback
	}
	ctx, cancel := context.WithTimeout(ctx, jokeTimeout)
	defer cancel()
	r, err := api.Joke(ctx, kind)
	if err != nil {
		a.Log.Debug("joke source failed, a default sentence is used") // no reason: it could carry a text
		return fallback
	}
	if kind == jokes.KindPhoto {
		if len(r.Image) == 0 {
			return fallback
		}
		if _, err := jokes.CheckDecodable(r.Image); err != nil {
			return fallback
		}
		return Joke{Image: r.Image}
	}
	text, ok := jokes.CleanText(r.Text)
	if !ok {
		return fallback
	}
	if text = PlainText(text); text == "" {
		return fallback
	}
	return Joke{Text: text}
}

// deliverJoke fetches a joke in the background and gives it to the overlay.
func (a *Agent) deliverJoke(now time.Time) {
	run := func() {
		ctx, cancel := context.WithTimeout(context.Background(), jokeTimeout+time.Second)
		defer cancel()
		j, ok := a.NextJoke(ctx, now)
		if !ok {
			return
		}
		if a.OnJoke != nil {
			a.OnJoke(j)
		}
	}
	if a.JokeGo != nil {
		a.JokeGo(run)
		return
	}
	go run()
}

// JokeOnClick is called when the owner clicks the character (a reaction was
// made): one time in jokes.click_one_in a joke follows. rnd(n) is in [0, n).
func (a *Agent) JokeOnClick(now time.Time, rnd func(int) int) bool {
	n := a.Cfg.Jokes.ClickOneIn
	if n <= 0 {
		n = 4
	}
	if a.JokesMode() == jokes.ModeOff || rnd(n) != 0 {
		return false
	}
	a.deliverJoke(now)
	return true
}

// morningJoke follows the morning greeting (once a day, like the greeting).
func (a *Agent) morningJoke(now time.Time) {
	if a.OnJoke == nil || a.JokesMode() == jokes.ModeOff {
		return
	}
	wait := morningJokeGap + MorningShowFor
	if a.JokeGo != nil { // tests run it at once
		a.deliverJoke(now)
		return
	}
	time.AfterFunc(wait, func() { a.deliverJoke(a.Now()) })
}
