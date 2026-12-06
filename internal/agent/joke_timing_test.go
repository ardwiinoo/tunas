package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/jokes"
)

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestJokesStateFromTheServer(t *testing.T) {
	r := newJokeRig(t)
	a := r.a
	a.setJokesState(raw(`{"mode":"campur","show":"lama","morning":false,"times":["15:00","10:30"],"click":0,"limit":12}`))
	if a.JokesMode() != "campur" || a.JokeShow() != "lama" || a.JokeMorning() || a.JokeClickOneIn() != 0 || a.JokeLimit() != 12 ||
		!reflect.DeepEqual(a.JokeTimes(), []string{"10:30", "15:00"}) {
		t.Fatalf("state: mode %s show %s morning %v click %d limit %d times %v", a.JokesMode(), a.JokeShow(), a.JokeMorning(), a.JokeClickOneIn(), a.JokeLimit(), a.JokeTimes())
	}
	// a field the server left out was never set in the database: it goes back to its default
	a.setJokesState(raw(`{"mode":"teks"}`))
	if a.JokeShow() != "normal" || !a.JokeMorning() || a.JokeClickOneIn() != 4 || a.JokeLimit() != 8 || len(a.JokeTimes()) != 0 {
		t.Fatalf("defaults: show %s morning %v click %d limit %d times %v", a.JokeShow(), a.JokeMorning(), a.JokeClickOneIn(), a.JokeLimit(), a.JokeTimes())
	}
	// a field that is there but wrong is ignored: the last valid value stays
	a.setJokesState(raw(`{"mode":"gambar","show":"cepat","morning":false,"times":["10:30"],"click":3,"limit":5}`))
	a.setJokesState(raw(`{"mode":"naga","show":"kilat","morning":"ya","times":["25:00"],"click":-4,"limit":99}`))
	if a.JokesMode() != "gambar" || a.JokeShow() != "cepat" || a.JokeMorning() || a.JokeClickOneIn() != 3 || a.JokeLimit() != 5 || !reflect.DeepEqual(a.JokeTimes(), []string{"10:30"}) {
		t.Fatalf("invalid fields changed the state: %s %s %v %d %d %v", a.JokesMode(), a.JokeShow(), a.JokeMorning(), a.JokeClickOneIn(), a.JokeLimit(), a.JokeTimes())
	}
	// wrong types, unknown fields, nulls, garbage: nothing breaks as a whole
	a.setJokesState(raw(`{"mode":5,"show":[1],"morning":1,"times":"10:30","click":"x","limit":{"a":1},"extra":true,"nested":{"x":[1,2]}}`))
	if a.JokesMode() != "gambar" || a.JokeShow() != "cepat" || a.JokeClickOneIn() != 3 || a.JokeLimit() != 5 {
		t.Fatal("wrong types changed the state")
	}
	for _, g := range []string{`[]`, `"x"`, `5`, `{`, `{"mode":`} {
		a.setJokesState(raw(g))
		if a.JokesMode() != "gambar" || a.JokeShow() != "cepat" || a.JokeClickOneIn() != 3 || a.JokeLimit() != 5 {
			t.Fatalf("garbage %q changed the state", g)
		}
	}
	// a valid value that is out of range is ignored too (an older rule on the server)
	a.setJokesState(raw(`{"click":101,"limit":0,"times":["10:00","10:10"]}`))
	if a.JokeClickOneIn() != 3 || a.JokeLimit() != 5 {
		t.Fatal("out of range values were taken")
	}
	// no object at all (an old server, or none): defaults, and the mode stays
	a.setJokesState(nil)
	if a.JokesMode() != "gambar" || a.JokeShow() != "normal" || a.JokeClickOneIn() != 4 || a.JokeLimit() != 8 || len(a.JokeTimes()) != 0 {
		t.Fatal("no object did not give the defaults")
	}
	a.setJokesState(raw(`null`))
	if a.JokeShow() != "normal" {
		t.Fatal("null")
	}
}

func TestPriorityDatabaseThenYamlThenDefault(t *testing.T) {
	r := newJokeRig(t)
	a := r.a
	// the default config.yaml values are 4 and 8
	if a.JokeClickOneIn() != 4 || a.JokeLimit() != 8 {
		t.Fatalf("defaults %d %d", a.JokeClickOneIn(), a.JokeLimit())
	}
	a.Cfg.Jokes.ClickOneIn, a.Cfg.Jokes.MaxPerDay = 7, 3 // the owner edited config.yaml
	if a.JokeClickOneIn() != 7 || a.JokeLimit() != 3 {
		t.Fatalf("yaml %d %d", a.JokeClickOneIn(), a.JokeLimit())
	}
	a.setJokesState(raw(`{"mode":"teks","click":2,"limit":20}`)) // the database wins
	if a.JokeClickOneIn() != 2 || a.JokeLimit() != 20 {
		t.Fatalf("database %d %d", a.JokeClickOneIn(), a.JokeLimit())
	}
	a.setJokesState(raw(`{"mode":"teks","click":0}`)) // 0 from the database is a real value, not "unset"
	if a.JokeClickOneIn() != 0 || a.JokeLimit() != 3 {
		t.Fatalf("click 0 / limit back to yaml: %d %d", a.JokeClickOneIn(), a.JokeLimit())
	}
	a.setJokesState(raw(`{"mode":"teks"}`)) // the database has nothing: yaml again
	if a.JokeClickOneIn() != 7 || a.JokeLimit() != 3 {
		t.Fatalf("yaml again %d %d", a.JokeClickOneIn(), a.JokeLimit())
	}
	a.Cfg.Jokes.ClickOneIn, a.Cfg.Jokes.MaxPerDay = 0, 0 // a yaml without usable values: the default
	if a.JokeClickOneIn() != 4 || a.JokeLimit() != 8 {
		t.Fatalf("default %d %d", a.JokeClickOneIn(), a.JokeLimit())
	}
	// the limit really is used
	a.setJokesState(raw(`{"mode":"teks","limit":2}`))
	for i := 0; i < 2; i++ {
		if _, ok := r.next(); !ok {
			t.Fatalf("joke %d refused", i+1)
		}
	}
	if _, ok := r.next(); ok {
		t.Fatal("a third joke over the database limit of 2")
	}
}

func TestClickSetting(t *testing.T) {
	r := newJokeRig(t)
	a := r.a
	a.setJokesState(raw(`{"mode":"teks","click":0}`))
	rolled := false
	if a.JokeOnClick(r.now, func(int) int { rolled = true; return 0 }) || rolled || len(r.shown) != 0 {
		t.Fatal("click 0 must bring no joke and not even roll")
	}
	a.setJokesState(raw(`{"mode":"teks","click":1}`))
	for i := 0; i < 3; i++ {
		if !a.JokeOnClick(r.now, func(n int) int {
			if n != 1 {
				t.Fatalf("1 in %d", n)
			}
			return 0
		}) {
			t.Fatalf("click %d: no joke with klik 1", i+1)
		}
	}
	if len(r.shown) != 3 {
		t.Fatalf("%d jokes", len(r.shown))
	}
	a.setJokesState(raw(`{"mode":"teks","click":1,"limit":3}`)) // the daily limit still applies
	if a.JokeOnClick(r.now, func(int) int { return 0 }) {
		t.Fatal("a joke over the daily limit")
	}
}

func TestMorningSetting(t *testing.T) {
	for _, tt := range []struct {
		name string
		json string
		want int
	}{
		{"on", `{"mode":"teks","morning":true}`, 1},
		{"default", `{"mode":"teks"}`, 1},
		{"off", `{"mode":"teks","morning":false}`, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newGreetRig(t)
			var shown []Joke
			g.a.API = &greetJokeAPI{day: g.api, joke: &jokeFake{reply: JokeReply{Text: "satu candaan"}}}
			g.a.OnJoke = func(j Joke) { shown = append(shown, j) }
			g.a.JokeGo = func(f func()) { f() }
			g.a.JokeRand = func(int) int { return 0 }
			g.a.setJokesState(raw(tt.json))
			g.step(false)
			g.step(false)
			if len(g.said) != 1 { // the greeting always comes
				t.Fatalf("greetings %q", g.said)
			}
			if len(shown) != tt.want {
				t.Fatalf("%d jokes after the greeting, want %d", len(shown), tt.want)
			}
		})
	}
}

func TestShowDurationFollowsTheSpeed(t *testing.T) {
	text := strings.Repeat("a", 100)
	for _, tt := range []struct {
		show  string
		text  time.Duration
		image time.Duration
	}{
		{"cepat", 9900 * time.Millisecond, 7 * time.Second},
		{"normal", 12 * time.Second, 10 * time.Second},
		{"lama", 17600 * time.Millisecond, 18 * time.Second},
	} {
		r := newJokeRig(t)
		r.a.setJokesState(raw(`{"mode":"teks","show":"` + tt.show + `"}`))
		r.api.reply = JokeReply{Text: text}
		if j := r.a.fetchJoke(context.Background(), "teks"); j.ShowFor != tt.text || j.Text != text {
			t.Errorf("%s text: %v (%q)", tt.show, j.ShowFor, j.Text)
		}
		r.api.reply = JokeReply{Image: pngBytes(40, 30), Type: "image/png"}
		if j := r.a.fetchJoke(context.Background(), "gambar"); j.ShowFor != tt.image || len(j.Image) == 0 {
			t.Errorf("%s picture: %v", tt.show, j.ShowFor)
		}
		// a default sentence (the source failed) follows the speed as well
		r.api.err = ErrNoJoke
		j := r.a.fetchJoke(context.Background(), "teks")
		if want := jokes.TextShowFor(j.Text, tt.show); j.ShowFor != want || !isDefault(j.Text) {
			t.Errorf("%s default sentence: %v want %v", tt.show, j.ShowFor, want)
		}
		r.api.err = nil
	}
	// unset: normal
	r := newJokeRig(t)
	r.api.reply = JokeReply{Text: "pendek"}
	if j := r.a.fetchJoke(context.Background(), "teks"); j.ShowFor != 7*time.Second {
		t.Errorf("default speed: %v", j.ShowFor)
	}
}

// ---- scheduled jokes ----

type schedRig struct {
	*jokeRig
	t0 time.Time // the day the rig starts: Monday 2026-11-30
}

func newSchedRig(t *testing.T, times ...string) *schedRig {
	t.Helper()
	r := newJokeRig(t)
	q := `["` + strings.Join(times, `","`) + `"]`
	r.a.setJokesState(raw(`{"mode":"teks","times":` + q + `}`))
	return &schedRig{jokeRig: r, t0: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)}
}

func (r *schedRig) at(h, m, s int) time.Time {
	return r.t0.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
}

// run steps the schedule every 10 s from a to b with the owner idle for idle.
func (r *schedRig) run(a, b time.Time, idle time.Duration) {
	for now := a; !now.After(b); now = now.Add(10 * time.Second) {
		r.now = now
		r.a.stepJokeSchedule(now, idle)
	}
}

func TestScheduledJokeComesOnTimeOncePerDay(t *testing.T) {
	r := newSchedRig(t, "10:30")
	r.run(r.at(10, 0, 0), r.at(10, 29, 50), 0)
	if len(r.shown) != 0 {
		t.Fatal("a joke before the time")
	}
	r.run(r.at(10, 30, 0), r.at(11, 30, 0), 0)
	if len(r.shown) != 1 || r.a.JokesToday(r.now) != 1 {
		t.Fatalf("%d jokes, count %d", len(r.shown), r.a.JokesToday(r.now))
	}
	if first := r.shown[0]; first.Text == "" || first.ShowFor == 0 {
		t.Fatalf("joke = %+v", first)
	}
	if got := r.api.calls(); len(got) != 1 || got[0] != "teks" {
		t.Fatalf("asked %v", got)
	}
	// it does not use the bubble budget
	if r.a.AmbientUsed(r.now) != 0 {
		t.Fatal("a scheduled joke used the ambient budget")
	}
	// the next day it comes again
	r.run(r.at(24+10, 29, 0), r.at(24+10, 40, 0), 0)
	if len(r.shown) != 2 {
		t.Fatalf("%d jokes after the second day", len(r.shown))
	}
}

func TestScheduledJokeIsHeldByDNDAndComesWithinTenMinutes(t *testing.T) {
	r := newSchedRig(t, "10:30")
	r.fn.st = NotifBusy // a full screen
	r.run(r.at(10, 30, 0), r.at(10, 33, 30), 0)
	if len(r.shown) != 0 || len(r.api.calls()) != 0 || r.a.JokesToday(r.now) != 0 {
		t.Fatal("a joke through a full screen")
	}
	r.fn.st = NotifAccepts
	r.run(r.at(10, 33, 40), r.at(10, 34, 50), 0) // the retry is every minute
	if len(r.shown) != 1 {
		t.Fatalf("the joke did not come within a minute of the screen being free (%d)", len(r.shown))
	}
	// other gates hold it too: a video call app, the manual do-not-disturb
	for _, hold := range []func(*schedRig){
		func(r *schedRig) { r.a.noteForeground("Zoom.exe") },
		func(r *schedRig) { u := r.at(10, 40, 0); r.a.setAmbient(&u, "") },
	} {
		r := newSchedRig(t, "10:30")
		hold(r)
		r.run(r.at(10, 30, 0), r.at(10, 38, 0), 0)
		if len(r.shown) != 0 {
			t.Fatal("a joke while the owner must not be disturbed")
		}
	}
}

func TestScheduledJokePassedTenMinutesIsSkipped(t *testing.T) {
	r := newSchedRig(t, "10:30")
	r.fn.st = NotifBusy
	r.run(r.at(10, 30, 0), r.at(10, 40, 50), 0) // held for ten minutes
	r.fn.st = NotifAccepts
	r.run(r.at(10, 41, 0), r.at(12, 0, 0), 0)
	if len(r.shown) != 0 {
		t.Fatal("the joke came after T+10 minutes")
	}
	// the agent starts after T+10 minutes: that time is skipped, the next day is fine
	r2 := newSchedRig(t, "10:30")
	r2.run(r2.at(10, 41, 0), r2.at(11, 0, 0), 0)
	if len(r2.shown) != 0 {
		t.Fatal("a joke after a restart past T+10")
	}
	// started within the window: it comes
	r3 := newSchedRig(t, "10:30")
	r3.run(r3.at(10, 38, 0), r3.at(10, 39, 0), 0)
	if len(r3.shown) != 1 {
		t.Fatal("no joke after a restart within the window")
	}
}

func TestScheduledJokeNeedsTheOwnerToBeThere(t *testing.T) {
	r := newSchedRig(t, "10:30")
	r.run(r.at(10, 30, 0), r.at(10, 34, 50), 5*time.Minute) // idle for 5 minutes
	if len(r.shown) != 0 || r.a.JokesToday(r.now) != 0 || len(r.api.calls()) != 0 {
		t.Fatal("a joke for an empty room (the quota was spent)")
	}
	r.run(r.at(10, 35, 0), r.at(10, 36, 0), 119*time.Second) // back: idle just under 2 minutes
	if len(r.shown) != 1 {
		t.Fatalf("no joke when the owner is back (%d)", len(r.shown))
	}
	r2 := newSchedRig(t, "10:30")
	r2.run(r2.at(10, 30, 0), r2.at(10, 39, 0), 2*time.Minute) // exactly 2 minutes idle: not active
	if len(r2.shown) != 0 {
		t.Fatal("a joke at 2 minutes of idle")
	}
}

func TestTwoScheduledTimesAreEachOnce(t *testing.T) {
	r := newSchedRig(t, "10:00", "10:30")
	r.run(r.at(9, 59, 0), r.at(11, 0, 0), 0)
	if len(r.shown) != 2 || r.a.JokesToday(r.now) != 2 {
		t.Fatalf("%d jokes", len(r.shown))
	}
	r2 := newSchedRig(t, "09:00", "12:00", "15:00")
	r2.run(r2.at(8, 59, 0), r2.at(16, 0, 0), 0)
	if len(r2.shown) != 3 {
		t.Fatalf("three times gave %d jokes", len(r2.shown))
	}
}

func TestScheduledJokeObeysTheLimitModeAndQuietHours(t *testing.T) {
	// the daily limit is reached by clicks: the scheduled joke does not come
	r := newSchedRig(t, "10:30")
	r.a.setJokesState(raw(`{"mode":"teks","times":["10:30"],"limit":2}`))
	r.now = r.at(9, 0, 0)
	r.a.deliverJoke(r.now)
	r.a.deliverJoke(r.now)
	r.shown = nil
	r.run(r.at(10, 30, 0), r.at(10, 45, 0), 0)
	if len(r.shown) != 0 {
		t.Fatal("a scheduled joke over the daily limit")
	}
	// it counts toward the limit: limit 2, one click joke, one scheduled, no third click joke
	r = newSchedRig(t, "10:30")
	r.a.setJokesState(raw(`{"mode":"teks","times":["10:30"],"limit":2}`))
	r.now = r.at(9, 0, 0)
	r.a.deliverJoke(r.now)
	r.run(r.at(10, 30, 0), r.at(10, 31, 0), 0)
	if len(r.shown) != 2 || r.a.JokeOnClick(r.now, func(int) int { return 0 }) {
		t.Fatalf("limit accounting: %d shown", len(r.shown))
	}
	// mode mati
	r = newSchedRig(t, "10:30")
	r.a.setJokesState(raw(`{"mode":"mati","times":["10:30"]}`))
	r.run(r.at(10, 30, 0), r.at(10, 45, 0), 0)
	if len(r.shown) != 0 || len(r.api.calls()) != 0 {
		t.Fatal("a scheduled joke in mode mati")
	}
	// quiet hours (22:00 to 06:00 by default)
	r = newSchedRig(t, "23:00", "05:30", "12:00")
	r.run(r.at(5, 29, 0), r.at(5, 50, 0), 0) // the day goes forward: early morning, noon, late evening
	if len(r.shown) != 0 {
		t.Fatalf("%d jokes in the quiet hours (05:30)", len(r.shown))
	}
	r.run(r.at(11, 59, 0), r.at(12, 20, 0), 0)
	if len(r.shown) != 1 {
		t.Fatalf("no joke at noon (%d)", len(r.shown))
	}
	r.run(r.at(22, 59, 0), r.at(23, 20, 0), 0)
	if len(r.shown) != 1 {
		t.Fatalf("%d jokes in the quiet hours (23:00)", len(r.shown))
	}
	// no times at all: nothing, whatever the time
	r = newSchedRig(t)
	r.run(r.at(8, 0, 0), r.at(20, 0, 0), 0)
	if len(r.shown) != 0 {
		t.Fatal("a joke without times")
	}
}

func TestScheduledJokeFailureIsADefaultSentence(t *testing.T) {
	r := newSchedRig(t, "10:30")
	r.api.err = ErrNoJoke
	r.run(r.at(10, 30, 0), r.at(10, 31, 0), 0)
	if len(r.shown) != 1 || !isDefault(r.shown[0].Text) {
		t.Fatalf("shown = %+v", r.shown)
	}
}

// ---- the state reaches the agent, old servers and new ----

func TestClientReadsTheTimingSettingsAndOldServersStillWork(t *testing.T) {
	bodies := map[string]string{
		"new": `{"categories_etag":"e","jokes_mode":"gambar","jokes":{"mode":"gambar","show":"lama","times":["10:30"],"click":2,"limit":9,"future_field":1}}`,
		"old": `{"categories_etag":"e","jokes_mode":"campur"}`,
		"bad": `{"categories_etag":"e","jokes_mode":"teks","jokes":{"show":7,"times":"x","click":"y"}}`,
	}
	for name, body := range bodies {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}))
		set, err := NewClient(srv.URL, "t").Categories(context.Background(), "e")
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r := newJokeRig(t)
		r.a.setJokesMode(set.JokesMode)
		r.a.setJokesState(set.Jokes)
		switch name {
		case "new":
			if r.a.JokesMode() != "gambar" || r.a.JokeShow() != "lama" || r.a.JokeClickOneIn() != 2 || r.a.JokeLimit() != 9 || !reflect.DeepEqual(r.a.JokeTimes(), []string{"10:30"}) {
				t.Errorf("new server not read")
			}
		case "old":
			if r.a.JokesMode() != "campur" || r.a.JokeShow() != "normal" || r.a.JokeClickOneIn() != 4 {
				t.Errorf("old server: mode %s", r.a.JokesMode())
			}
		case "bad":
			if r.a.JokesMode() != "teks" || r.a.JokeShow() != "normal" {
				t.Errorf("bad server fields broke the state")
			}
		}
	}
}
