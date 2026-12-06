package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	Text    string
	Image   []byte        // a JPEG or PNG that passed jokes.CheckDecodable
	ShowFor time.Duration // how long it stays up (jokes.show: cepat, normal, lama)
}

// Timing of the daily joke.
const (
	jokeTimeout = 4 * time.Second // the server gives up on its source after 3 s
	// morningJokeGap is the wait after the morning greeting before its joke
	// (so the greeting is read first).
	morningJokeGap = 2 * time.Second
)

type jokeState struct {
	mu       sync.Mutex
	mode     string // "" until the server says: then jokes.DefaultMode
	day      string
	used     int
	inFlight bool

	// The timing settings from the server (Fase 16). A nil or empty value means the
	// database has none: then config.yaml counts, then the default.
	show    string // jokes.show
	morning *bool  // jokes.pagi
	times   []string
	click   *int // jokes.klik
	limit   *int // jokes.batas

	sched jokeSchedule
}

// jokeSchedule is the memory of the scheduled jokes of one day.
type jokeSchedule struct {
	day     string
	done    map[string]bool      // times that were shown, or passed
	lastTry map[string]time.Time // the last attempt per time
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
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	max := a.jokeLimitLocked()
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
	show := a.JokeShow()
	fallback := Joke{Text: PlainText(jokes.Default(a.jokeRand()))}
	fallback.ShowFor = jokes.TextShowFor(fallback.Text, show)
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
		return Joke{Image: r.Image, ShowFor: jokes.ImageShowFor(show)}
	}
	text, ok := jokes.CleanText(r.Text)
	if !ok {
		return fallback
	}
	if text = PlainText(text); text == "" {
		return fallback
	}
	return Joke{Text: text, ShowFor: jokes.TextShowFor(text, show)}
}

// startJoke reserves a joke (see reserveJoke) and fetches it in the background; the
// overlay gets it through OnJoke. It reports whether a joke was started.
func (a *Agent) startJoke(now time.Time) bool {
	kind, ok := a.reserveJoke(now)
	if !ok {
		return false
	}
	run := func() {
		defer a.releaseJoke()
		ctx, cancel := context.WithTimeout(context.Background(), jokeTimeout+time.Second)
		defer cancel()
		if j := a.fetchJoke(ctx, kind); a.OnJoke != nil {
			a.OnJoke(j)
		}
	}
	if a.JokeGo != nil {
		a.JokeGo(run)
		return true
	}
	go run()
	return true
}

// deliverJoke starts a joke when one may show (a click, the morning).
func (a *Agent) deliverJoke(now time.Time) { a.startJoke(now) }

// JokeOnClick is called when the owner clicks the character (a reaction was
// made): one time in jokes.click_one_in a joke follows. rnd(n) is in [0, n).
func (a *Agent) JokeOnClick(now time.Time, rnd func(int) int) bool {
	n := a.JokeClickOneIn()
	if n == 0 || a.JokesMode() == jokes.ModeOff || rnd(n) != 0 { // 0: no joke from clicks
		return false
	}
	return a.startJoke(now)
}

// morningJoke follows the morning greeting (once a day, like the greeting).
func (a *Agent) morningJoke(now time.Time) {
	if a.OnJoke == nil || a.JokesMode() == jokes.ModeOff || !a.JokeMorning() {
		return
	}
	wait := morningJokeGap + MorningShowFor
	if a.JokeGo != nil { // tests run it at once
		a.deliverJoke(now)
		return
	}
	time.AfterFunc(wait, func() { a.deliverJoke(a.Now()) })
}

// JokeShow is how long jokes stay up: jokes.show, else normal.
func (a *Agent) JokeShow() string {
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	if jokes.ValidShow(a.joke.show) {
		return a.joke.show
	}
	return jokes.ShowNormal
}

// JokeMorning reports whether a joke follows the morning greeting: jokes.pagi, else on.
func (a *Agent) JokeMorning() bool {
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	return a.joke.morning == nil || *a.joke.morning
}

// JokeClickOneIn is the click chance as "one joke in N clicks" (0 = none):
// jokes.klik from the database, else click_one_in of config.yaml, else 4.
func (a *Agent) JokeClickOneIn() int {
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	if a.joke.click != nil {
		return *a.joke.click
	}
	if n := a.Cfg.Jokes.ClickOneIn; n > 0 {
		return n
	}
	return jokes.DefaultClick
}

// JokeLimit is the number of jokes a day: jokes.batas, else max_per_day, else 8.
func (a *Agent) JokeLimit() int {
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	return a.jokeLimitLocked()
}

func (a *Agent) jokeLimitLocked() int {
	if a.joke.limit != nil {
		return *a.joke.limit
	}
	if n := a.Cfg.Jokes.MaxPerDay; n > 0 {
		return n
	}
	return jokes.DefaultLimit
}

// JokeTimes are the scheduled times ("HH:MM", sorted), none by default.
func (a *Agent) JokeTimes() []string {
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	return append([]string(nil), a.joke.times...)
}

// setJokesState applies the "jokes" object of the server's state (raw JSON; nil =
// the server sent none). It is read field by field and never fails as a whole:
// a field that is missing was not set in the database and goes back to its default;
// one that is present but not valid is ignored and the last valid value stays.
func (a *Agent) setJokesState(raw json.RawMessage) {
	var m map[string]json.RawMessage
	if len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &m) != nil {
			return // not an object: nothing in it can be trusted
		}
	}
	a.joke.mu.Lock()
	defer a.joke.mu.Unlock()
	field := func(name string, dst any) (present, valid bool) {
		v, ok := m[name]
		if !ok || string(v) == "null" {
			return false, false
		}
		return true, json.Unmarshal(v, dst) == nil
	}
	var mode string
	if p, ok := field("mode", &mode); p && ok && jokes.ValidMode(mode) {
		a.joke.mode = mode
	}
	var show string
	switch p, ok := field("show", &show); {
	case !p:
		a.joke.show = ""
	case ok && jokes.ValidShow(show):
		a.joke.show = show
	}
	var morning bool
	switch p, ok := field("morning", &morning); {
	case !p:
		a.joke.morning = nil
	case ok:
		a.joke.morning = &morning
	}
	var times []string
	switch p, ok := field("times", &times); {
	case !p:
		a.joke.times = nil
	case ok:
		if t, err := jokes.ParseTimes(times); err == nil {
			a.joke.times = t
		}
	}
	var click int
	switch p, ok := field("click", &click); {
	case !p:
		a.joke.click = nil
	case ok && click >= 0 && click <= jokes.MaxClick:
		a.joke.click = &click
	}
	var limit int
	switch p, ok := field("limit", &limit); {
	case !p:
		a.joke.limit = nil
	case ok && limit >= 1 && limit <= jokes.MaxLimit:
		a.joke.limit = &limit
	}
}

// scheduleWindow is how long after a scheduled time the joke may still come.
const (
	scheduleWindow = 10 * time.Minute
	scheduleRetry  = 60 * time.Second
	scheduleActive = 2 * time.Minute // the owner must have been active this recently
)

// stepJokeSchedule feeds one sample. At each scheduled time T (local time) one joke
// is asked, once a day, with all the gates of a joke (mode, do-not-disturb, full
// screen, share screen apps, locked screen, quiet hours, the daily limit) and only
// when the owner was active in the last 2 minutes. When it is held back it is tried
// again every minute until T+10 minutes, then that time is skipped for today. The
// memory is only in RAM: an agent that starts after T+10 minutes skips that time.
func (a *Agent) stepJokeSchedule(now time.Time, idle time.Duration) {
	times := a.JokeTimes()
	if len(times) == 0 || a.JokesMode() == jokes.ModeOff {
		return
	}
	day := now.Format(time.DateOnly)
	a.joke.mu.Lock()
	sc := &a.joke.sched
	if sc.day != day || sc.done == nil {
		sc.day, sc.done, sc.lastTry = day, map[string]bool{}, map[string]time.Time{}
	}
	a.joke.mu.Unlock()
	for _, hm := range times {
		var h, m int
		if _, err := fmt.Sscanf(hm, "%d:%d", &h, &m); err != nil {
			continue
		}
		at := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
		a.joke.mu.Lock()
		done, last := sc.done[hm], sc.lastTry[hm]
		a.joke.mu.Unlock()
		switch {
		case done || now.Before(at):
			continue
		case !now.Before(at.Add(scheduleWindow)): // too late: not today
			a.joke.mu.Lock()
			sc.done[hm] = true
			a.joke.mu.Unlock()
			continue
		case idle >= scheduleActive:
			continue // nobody is there: the quota is not spent on an empty room
		case !last.IsZero() && now.Sub(last) < scheduleRetry:
			continue
		}
		a.joke.mu.Lock()
		sc.lastTry[hm] = now
		a.joke.mu.Unlock()
		if a.quietNow(now) {
			continue
		}
		if a.startJoke(now) {
			a.joke.mu.Lock()
			sc.done[hm] = true
			a.joke.mu.Unlock()
		}
	}
}
