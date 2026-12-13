package music

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAnnouncerDebounce(t *testing.T) {
	var a Announcer
	t0 := time.Unix(1000, 0)
	if a.Ready(t0) {
		t.Fatal("nothing pending")
	}
	a.Note(t0)
	if a.Ready(t0.Add(500 * time.Millisecond)) {
		t.Fatal("too soon")
	}
	a.Note(t0.Add(600 * time.Millisecond)) // a quick /skip
	if a.Ready(t0.Add(1100 * time.Millisecond)) {
		t.Fatal("the second change restarts the wait")
	}
	if !a.Ready(t0.Add(1700 * time.Millisecond)) {
		t.Fatal("not ready after one second")
	}
	if a.Ready(t0.Add(5 * time.Second)) {
		t.Fatal("announced twice")
	}
}

func TestMayAnnounce(t *testing.T) {
	for _, tc := range []struct {
		mode                       string
		dnd, focus, full, other, w bool
	}{
		{"auto", false, false, false, false, true},
		{"off", false, false, false, false, false},
		{"auto", true, false, false, false, false},
		{"auto", false, true, false, false, false},
		{"auto", false, false, true, false, false},
		{"auto", false, false, false, true, false},
		{"", false, false, false, false, false},
	} {
		if got := MayAnnounce(tc.mode, tc.dnd, tc.focus, tc.full, tc.other); got != tc.w {
			t.Errorf("%+v = %v", tc, got)
		}
	}
}

func TestTrackChangeAnnouncesOnceAfterTheDebounce(t *testing.T) {
	s, _, _, _ := newSvc(t)
	s.state = Siap
	var mu sync.Mutex
	var got []NowPlaying
	s.OnTrack = func(np NowPlaying) { mu.Lock(); got = append(got, np); mu.Unlock() }
	for _, n := range []string{"a", "b", "c"} { // three quick skips
		post(s, "state", map[string]any{"paused": false, "has_track": true, "title": "T" + n, "uri": "spotify:track:" + n})
		time.Sleep(50 * time.Millisecond)
	}
	post(s, "state", map[string]any{"paused": false, "has_track": true, "title": "Tc", "uri": "spotify:track:c", "position": 5000}) // the same song again: no change
	time.Sleep(AnnounceDelay + 400*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].Title != "Tc" {
		t.Fatalf("announced %d times: %+v", len(got), got)
	}
}

func TestConnLineEveryStateHasTextAndShape(t *testing.T) {
	cases := []struct {
		st    Status
		text  string
		kind  ConnKind
		login bool
	}{
		{Status{State: Mati}, "Terputus", ConnOff, false},
		{Status{State: Mulai}, "Menghubungkan", ConnConnecting, false},
		{Status{State: Siap}, "Terhubung", ConnOn, false},
		{Status{State: Memutar}, "Terhubung", ConnOn, false},
		{Status{State: Jeda}, "Terhubung", ConnOn, false},
		{Status{State: Galat, Code: ErrAuth, NeedLogin: true}, "Perlu masuk", ConnLogin, true},
		{Status{State: Galat, Code: ErrNetwork}, "Galat: Jaringan putus", ConnError, false},
	}
	kinds := map[ConnKind]bool{}
	for _, c := range cases {
		l := ConnLine(c.st)
		if !strings.HasPrefix(l.Text, c.text) || l.Kind != c.kind || l.Login != c.login {
			t.Errorf("%+v → %+v", c.st, l)
		}
		kinds[l.Kind] = true
	}
	if !ConnLine(Status{State: Mulai}).Connecting || ConnLine(Status{State: Siap}).Connecting {
		t.Error("connecting flag")
	}
	if len(kinds) != 5 {
		t.Errorf("the states share shapes: %v", kinds)
	}
}

func rowsOf(n int) []Track {
	var r []Track
	for i := 1; i <= n; i++ {
		r = append(r, Track{Title: fmt.Sprintf("L%d", i), Artist: "A"})
	}
	return r
}

func TestFormatQueueRows(t *testing.T) {
	cur := &Track{Title: "Now", Artist: "X"}
	for n, want := range map[int]struct {
		lines int
		more  string
	}{0: {2, ""}, 1: {2, ""}, 8: {9, ""}, 9: {10, "dan 1 lagi"}, 50: {10, "dan 42 lagi"}} {
		out := FormatQueue(cur, rowsOf(n), "")
		if n == 0 {
			if !strings.Contains(out, "Antrean kosong") {
				t.Errorf("0 rows: %q", out)
			}
			continue
		}
		if got := len(strings.Split(out, "\n")); got != want.lines {
			t.Errorf("%d rows: %d lines\n%s", n, got, out)
		}
		if want.more != "" && !strings.HasSuffix(out, want.more) {
			t.Errorf("%d rows: %q", n, out)
		}
		if want.more == "" && strings.Contains(out, "dan ") {
			t.Errorf("%d rows: %q", n, out)
		}
		if !strings.HasPrefix(out, "Sekarang: Now · X") || strings.Contains(out, "L9") {
			t.Errorf("%d rows: %q", n, out)
		}
	}
	if out := FormatQueue(nil, rowsOf(1), QueueNote); !strings.HasPrefix(out, "Antrean Spotify tidak bisa dibaca") {
		t.Errorf("%q", out)
	}
}

// the queue endpoint: used when Spotify answers; the local list with the note when it does not
func TestQueueViewUsesSpotifyOrTheLocalList(t *testing.T) {
	status := 200
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/me/player/queue" && r.Method == "GET":
			if status != 200 {
				w.WriteHeader(status)
				return
			}
			_, _ = w.Write([]byte(`{"currently_playing":{"name":"Sekarang","artists":[{"name":"P"}]},"queue":[{"name":"Satu","artists":[{"name":"Q"}]},{"name":"Dua","artists":[]}]}`))
		case r.URL.Path == "/me/player/queue":
			w.WriteHeader(204)
		case r.URL.Path == "/search":
			_, _ = w.Write([]byte(searchBody))
		default:
			w.WriteHeader(204)
		}
	}))
	defer ts.Close()
	s, _, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Siap, "dev1"
	ctx := context.Background()
	out := s.Slash(ctx, "queue", "")
	if !strings.Contains(out, "Antrean Tunas kosong") || !strings.Contains(out, "Dari Spotify") || !strings.Contains(out, "- Satu · Q") || strings.Contains(out, "tidak bisa dibaca") {
		t.Fatalf("api queue: %q", out)
	}
	post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u", "position": float64(1000), "duration": float64(200000)})
	s.Slash(ctx, "search", "kopi senja")
	s.Slash(ctx, "add", "2") // goes to the queue of Tunas
	for _, st := range []int{403, 404, 500} {
		status = st
		s.qmu.Lock()
		s.qcache = queueCache{}
		s.qmu.Unlock()
		out := s.Slash(ctx, "queue", "")
		if !strings.HasPrefix(out, "Antrean Tunas:\n1. Dua · B") || !strings.HasSuffix(out, "hanya antrean Tunas yang tampil.") {
			t.Fatalf("status %d: %q", st, out)
		}
	}
	s.mu.Lock()
	s.holdTil = time.Time{}
	s.mu.Unlock()
	s.Close()
	if out := s.Slash(ctx, "queue", ""); !strings.Contains(out, "/connect") {
		t.Fatalf("closed: %q", out)
	}
}

func TestPlayNumberWithoutSearchAndRangeRefused(t *testing.T) {
	s, _, _, _ := newSvc(t)
	s.state, s.deviceID = Siap, "dev1"
	if out := s.Slash(context.Background(), "play", "2"); !strings.Contains(out, "Cari dulu: /search") {
		t.Fatalf("%q", out)
	}
	if out := s.Slash(context.Background(), "play", "9"); !strings.Contains(out, "1 sampai 5") {
		t.Fatalf("%q", out)
	}
	if out := s.Slash(context.Background(), "play", ""); !strings.HasPrefix(out, "Pakai: /play") {
		t.Fatalf("%q", out)
	}
	if out := s.Slash(context.Background(), "pause", ""); !strings.Contains(out, "Dijeda") {
		t.Fatalf("%q", out) // a page may be connected: the command is sent
	}
	s.Close()
	for _, n := range []string{"pause", "resume", "skip", "prev"} {
		if out := s.Slash(context.Background(), n, ""); out != notConnected {
			t.Errorf("/%s closed: %q", n, out)
		}
	}
}

func TestDisconnectAndConnect(t *testing.T) {
	s, _, fh, _ := newSvc(t)
	s.state = Siap
	if out := s.Slash(context.Background(), "connect", ""); !strings.Contains(out, "Sudah terhubung") {
		t.Fatalf("%q", out)
	}
	s.host = fh
	if out := s.Slash(context.Background(), "disconnect", ""); !strings.Contains(out, "berhenti") {
		t.Fatalf("%q", out)
	}
	deadline := time.Now().Add(2 * time.Second)
	for s.Status().State != Mati && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.Status().State != Mati || fh.stopped == 0 {
		t.Fatalf("not closed: %+v %v", s.Status(), fh.stopped)
	}
}

func TestShuffleRepeatAndVolume(t *testing.T) {
	var got []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.Query().Get("state")+"&"+r.URL.Query().Get("device_id"))
		w.WriteHeader(204)
	}))
	defer ts.Close()
	s, _, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Siap, "dev1"
	ctx := context.Background()
	player := func(shuffle bool) { // what the page reports after Spotify changed the mode
		post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u", "shuffle": shuffle, "repeat_mode": float64(0)})
	}
	player(false)
	if o := s.Slash(ctx, "shuffle", ""); o != "Acak: nyala." {
		t.Fatal(o)
	}
	player(true) // the toggle follows the real player, not a copy kept in the program
	if o := s.Slash(ctx, "shuffle", ""); o != "Acak: mati." {
		t.Fatal(o)
	}
	if o := s.Slash(ctx, "shuffle", "on"); o != "Acak: nyala." {
		t.Fatal(o)
	}
	if o := s.Slash(ctx, "repeat", "track"); !strings.Contains(o, "lagu ini") {
		t.Fatal(o)
	}
	if strings.Join(got, "|") != "PUT /me/player/shuffle?true&dev1|PUT /me/player/shuffle?false&dev1|PUT /me/player/shuffle?true&dev1|PUT /me/player/repeat?track&dev1" {
		t.Fatalf("%v", got)
	}
	if o := s.Slash(ctx, "volume", ""); !strings.Contains(o, "belum diatur") {
		t.Fatal(o)
	}
	s.Slash(ctx, "volume", "40")
	if o := s.Slash(ctx, "volume", ""); o != "Volume 40%." {
		t.Fatal(o)
	}
}

func TestCoverCacheIsAnLRUOfTen(t *testing.T) {
	c := NewCovers()
	for i := 0; i < 10; i++ {
		c.Put(fmt.Sprint("u", i), []byte{byte(i)})
	}
	c.Get("u0") // u0 is used again; u1 is now the oldest
	c.Put("u10", []byte{10})
	if c.Len() != 10 {
		t.Fatalf("len %d", c.Len())
	}
	if _, ok := c.Get("u1"); ok {
		t.Fatal("the oldest stayed")
	}
	if _, ok := c.Get("u0"); !ok {
		t.Fatal("the used one went")
	}
	c.Clear()
	if c.Len() != 0 {
		t.Fatal("not cleared")
	}
}

func TestCoverHostAllowList(t *testing.T) {
	for h, want := range map[string]bool{"i.scdn.co": true, "I.SCDN.CO": true, "evil.scdn.co": false, "scdn.co": false, "i.scdn.co.evil.com": false, "127.0.0.1": false, "": false} {
		if CoverHostAllowed(h) != want {
			t.Errorf("%q", h)
		}
	}
}

func TestCoverFetchFailureMeansNoCoverAndNothingIsLogged(t *testing.T) {
	s, logs, _, _ := newSvc(t)
	calls := 0
	s.fetch = func(_ context.Context, u string) ([]byte, error) {
		calls++
		if strings.Contains(u, "bad") {
			return nil, errors.New("host not on the allow-list")
		}
		return []byte("PIC"), nil
	}
	ctx := context.Background()
	if _, ok := s.Cover(ctx, "https://evil.example/bad/cover-SECRET.png"); ok {
		t.Fatal("a failed fetch gave a cover")
	}
	if _, ok := s.Cover(ctx, ""); ok || calls != 1 {
		t.Fatal("an empty address went out")
	}
	for i := 0; i < 2; i++ {
		if b, ok := s.Cover(ctx, "https://i.scdn.co/image/abc"); !ok || string(b) != "PIC" {
			t.Fatal("no cover")
		}
	}
	if calls != 2 {
		t.Fatalf("the cache was not used: %d fetches", calls)
	}
	if strings.Contains(logs.String(), "SECRET") || strings.Contains(logs.String(), "scdn") || strings.Contains(logs.String(), "evil") {
		t.Fatalf("an address is in the log:\n%s", logs.String())
	}
}

// Nothing the owner searched for, plays or sees on the card reaches the log.
func TestNoTitleArtistQueryOrCoverInTheLog(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			_, _ = w.Write([]byte(`{"tracks":{"items":[{"name":"JudulRahasia","uri":"spotify:track:x","artists":[{"name":"ArtisRahasia"}]}]}}`))
			return
		}
		if r.URL.Path == "/me/player/queue" && r.Method == "GET" {
			_, _ = w.Write([]byte(`{"currently_playing":{"name":"JudulRahasia","artists":[{"name":"ArtisRahasia"}]},"queue":[]}`))
			return
		}
		w.WriteHeader(204)
	}))
	defer ts.Close()
	s, logs, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Siap, "dev1"
	s.fetch = func(context.Context, string) ([]byte, error) { return nil, errors.New("x") }
	s.OnTrack = func(NowPlaying) {}
	ctx := context.Background()
	s.Slash(ctx, "search", "KueriRahasia")
	s.Slash(ctx, "play", "1")
	s.Slash(ctx, "add", "KueriRahasia")
	s.Slash(ctx, "queue", "")
	s.Slash(ctx, "play", "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC")
	post(s, "state", map[string]any{"paused": false, "has_track": true, "title": "JudulRahasia", "artist": "ArtisRahasia",
		"uri": "spotify:track:x", "cover": "https://i.scdn.co/image/COVERRAHASIA"})
	s.Cover(ctx, "https://i.scdn.co/image/COVERRAHASIA")
	time.Sleep(AnnounceDelay + 300*time.Millisecond)
	s.Slash(ctx, "np", "")
	out := logs.String()
	for _, secret := range []string{"Rahasia", "RAHASIA", "4uLU6hMCjMI75M1A2tKUQC", "scdn"} {
		if strings.Contains(out, secret) {
			t.Fatalf("%q is in the log:\n%s", secret, out)
		}
	}
}

func TestRepeatCyclesOffContextTrackOff(t *testing.T) {
	cur := RepeatOff
	var seen []string
	for i := 0; i < 4; i++ {
		cur = NextRepeat(cur)
		seen = append(seen, cur)
	}
	if strings.Join(seen, ",") != "context,track,off,context" {
		t.Fatalf("cycle %v", seen)
	}
	if NextRepeat("") != RepeatContext || NextRepeat("garbage") != RepeatOff {
		t.Fatal("unknown modes")
	}
	for n, want := range map[int]string{0: RepeatOff, 1: RepeatContext, 2: RepeatTrack, 9: RepeatOff} {
		if got := RepeatFromSDK(n); got != want {
			t.Errorf("sdk %d: %s", n, got)
		}
	}
	texts := map[string]bool{}
	for _, m := range []string{RepeatOff, RepeatContext, RepeatTrack} {
		texts[RepeatText(m)] = true
	}
	if len(texts) != 3 {
		t.Fatalf("the three modes need three different words: %v", texts)
	}
}

// the card mirrors the real player: the state comes from the page, and one press sends the next mode
func TestRepeatAndShuffleFollowThePlayerAndHideWhenSpotifyRefuses(t *testing.T) {
	var got []string
	status := 204
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.Query().Get("state"))
		w.WriteHeader(status)
	}))
	defer ts.Close()
	s, logs, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Memutar, "dev1"
	post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u", "shuffle": true, "repeat_mode": float64(1)})
	np, ok := s.Now()
	if !ok || !np.Shuffle || np.Repeat != RepeatContext {
		t.Fatalf("the page state was not kept: %+v", np)
	}
	ctx := context.Background()
	if o := s.CycleRepeat(ctx); !strings.Contains(o, "lagu ini") {
		t.Fatalf("context -> track: %q", o)
	}
	if o := s.ToggleShuffle(ctx); o != "Acak: mati." {
		t.Fatalf("shuffle on -> off: %q", o)
	}
	if strings.Join(got, "|") != "PUT /me/player/repeat?track|PUT /me/player/shuffle?false" {
		t.Fatalf("%v", got)
	}
	if !s.ModesAvailable() {
		t.Fatal("the buttons must show until Spotify refuses")
	}
	status = 403 // a Development Mode app that may not set them
	if o := s.CycleRepeat(ctx); o != ModesDenied {
		t.Fatalf("403: %q", o)
	}
	if s.ModesAvailable() {
		t.Fatal("the buttons must go away after a refusal")
	}
	if strings.Contains(logs.String(), "Same") {
		t.Fatal("a title in the log")
	}
}
