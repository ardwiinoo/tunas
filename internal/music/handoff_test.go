package music

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type handRig struct {
	s     *Service
	clk   *clockBox
	posts *atomic.Int32
	mu    *sync.Mutex
	sent  *[]string // the uri of each POST
	done  func()
}

// handRig plays a 200 s song that started at the beginning, with a fake clock.
func newHandRig(t *testing.T) *handRig {
	t.Helper()
	var posts atomic.Int32
	var mu sync.Mutex
	var sent []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/me/player/queue" && r.Method == "POST" {
			posts.Add(1)
			mu.Lock()
			sent = append(sent, r.URL.Query().Get("uri"))
			mu.Unlock()
		}
		w.WriteHeader(204)
	}))
	s, _, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.deviceID = "dev1"
	clk := &clockBox{t: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)}
	s.now = clk.Now
	post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "now", "position": float64(0), "duration": float64(200000)})
	return &handRig{s: s, clk: clk, posts: &posts, mu: &mu, sent: &sent, done: ts.Close}
}

func (r *handRig) sentList() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), *r.sent...)
}

func (r *handRig) waitPosts(n int32) bool {
	for i := 0; i < 200 && r.posts.Load() < n; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	return r.posts.Load() == n
}

func TestHandoffNotBeforeTheLastTwelveSecondsAndExactlyOnce(t *testing.T) {
	r := newHandRig(t)
	defer r.done()
	ctx := context.Background()
	r.s.Queue(ctx, Track{Title: "A", URI: "uA"})
	r.s.Queue(ctx, Track{Title: "B", URI: "uB"})
	r.clk.Add(100 * time.Second)
	r.s.queueTick()
	r.clk.Add(87 * time.Second) // 13 s left
	r.s.queueTick()
	time.Sleep(30 * time.Millisecond)
	if r.posts.Load() != 0 {
		t.Fatalf("handed over with 13 s left: %d", r.posts.Load())
	}
	r.clk.Add(time.Second) // 12 s left
	r.s.queueTick()
	if !r.waitPosts(1) {
		t.Fatal("not handed over with 12 s left")
	}
	for i := 0; i < 5; i++ { // the next seconds: no second call, and B waits for its own turn
		r.clk.Add(time.Second)
		r.s.queueTick()
	}
	time.Sleep(50 * time.Millisecond)
	if r.posts.Load() != 1 || r.sentList()[0] != "uA" {
		t.Fatalf("posts %d %v", r.posts.Load(), r.sentList())
	}
	items := r.s.tq.Items()
	if !items[0].Handed || items[1].Handed {
		t.Fatalf("only the first song is locked: %+v", items)
	}
}

func TestRemovingBeforeTheHandoffMeansItIsNeverSent(t *testing.T) {
	r := newHandRig(t)
	defer r.done()
	ctx := context.Background()
	r.s.Queue(ctx, Track{Title: "A", URI: "uA"})
	r.s.Queue(ctx, Track{Title: "B", URI: "uB"})
	if out := r.s.Remove(1); !strings.HasPrefix(out, "Dihapus") {
		t.Fatal(out)
	}
	r.clk.Add(190 * time.Second)
	r.s.queueTick()
	if !r.waitPosts(1) || r.sentList()[0] != "uB" {
		t.Fatalf("what was handed: %v", r.sentList())
	}
}

func TestALockedSongCannotBeRemovedAndSaysWhy(t *testing.T) {
	r := newHandRig(t)
	defer r.done()
	r.s.Queue(context.Background(), Track{Title: "A", URI: "uA"})
	r.clk.Add(195 * time.Second)
	r.s.queueTick()
	r.waitPosts(1)
	time.Sleep(30 * time.Millisecond)
	if out := r.s.Remove(1); !strings.Contains(out, "sudah diserahkan ke Spotify") {
		t.Fatalf("%q", out)
	}
	if r.s.tq.Len() != 1 {
		t.Fatal("a locked song was removed")
	}
	if out := r.s.QueueView(context.Background()); !strings.Contains(out, "1. A") || !strings.Contains(out, "sudah diserahkan ke Spotify") {
		t.Fatalf("%q", out)
	}
	// the song starts to play: it leaves the queue and the next one moves up
	r.s.Queue(context.Background(), Track{Title: "B", URI: "uB"})
	post(r.s, "state", map[string]any{"paused": false, "has_track": true, "uri": "uA", "position": float64(0), "duration": float64(100000)})
	if items := r.s.tq.Items(); len(items) != 1 || items[0].URI != "uB" {
		t.Fatalf("after the song changed: %+v", items)
	}
}

func TestNothingIsHandedWhilePausedOrTakenOverAndItResumesAfter(t *testing.T) {
	r := newHandRig(t)
	defer r.done()
	r.s.Queue(context.Background(), Track{Title: "A", URI: "uA"})
	r.clk.Add(195 * time.Second)
	post(r.s, "state", map[string]any{"paused": true, "has_track": true, "uri": "now", "position": float64(195000), "duration": float64(200000)})
	r.s.queueTick()
	time.Sleep(30 * time.Millisecond)
	if r.posts.Load() != 0 {
		t.Fatal("handed over while paused")
	}
	post(r.s, "state", map[string]any{"paused": false, "has_track": true, "uri": "now", "position": float64(195000), "duration": float64(200000)})
	post(r.s, "state", map[string]any{"null": true}) // another device took the music
	r.s.queueTick()
	time.Sleep(30 * time.Millisecond)
	if r.posts.Load() != 0 || r.s.tq.Len() != 1 {
		t.Fatal("handed over to another device's queue, or the queue was lost")
	}
	// the owner takes it back: the schedule goes on
	post(r.s, "state", map[string]any{"paused": false, "has_track": true, "uri": "now", "position": float64(195000), "duration": float64(200000)})
	r.s.queueTick()
	if !r.waitPosts(1) {
		t.Fatal("the handoff did not continue after the owner took the music back")
	}
}

func TestEmptyQueueStopsAtTheEndOnlyWhenWhenEmptyIsStop(t *testing.T) {
	for _, mode := range []string{WhenEmptyStop, WhenEmptyContinue} {
		r := newHandRig(t)
		r.s.cfg.WhenEmpty = mode
		ch := make(chan string, 4)
		r.s.cmds[ch] = true
		r.clk.Add(199500 * time.Millisecond)
		r.s.queueTick()
		r.s.queueTick() // once per song
		got := len(ch)
		if mode == WhenEmptyStop && got != 1 {
			t.Errorf("stop: %d commands", got)
		}
		if mode == WhenEmptyContinue && got != 0 {
			t.Errorf("continue: %d commands", got)
		}
		r.done()
	}
}

// the calls that change the player go one at a time, because Spotify does not promise their order
func TestPlayerCallsAreSerialized(t *testing.T) {
	var cur, peak atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		cur.Add(-1)
		w.WriteHeader(204)
	}))
	defer ts.Close()
	s, _, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Memutar, "dev1"
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			switch i % 3 {
			case 0:
				s.Play(context.Background(), "spotify:track:1")
			case 1:
				s.CycleRepeat(context.Background())
			default:
				s.ToggleShuffle(context.Background())
			}
		}(i)
	}
	wg.Wait()
	if peak.Load() != 1 {
		t.Fatalf("%d calls ran together", peak.Load())
	}
}

func TestClearAsksTwiceUndoAndOutOfRange(t *testing.T) {
	r := newHandRig(t)
	defer r.done()
	ctx := context.Background()
	for _, n := range []string{"a", "b", "c"} {
		r.s.Queue(ctx, Track{Title: n, URI: "u" + n})
	}
	if out := r.s.Slash(ctx, "clear", ""); !strings.Contains(out, "Yakin") || r.s.tq.Len() != 3 {
		t.Fatalf("first step: %q", out)
	}
	r.clk.Add(20 * time.Second)
	if out := r.s.Slash(ctx, "clear", "ya"); !strings.Contains(out, "dulu") || r.s.tq.Len() != 3 {
		t.Fatalf("too late: %q", out)
	}
	r.s.Slash(ctx, "clear", "")
	r.clk.Add(3 * time.Second)
	if out := r.s.Slash(ctx, "clear", "ya"); !strings.Contains(out, "3 lagu dihapus") || r.s.tq.Len() != 0 {
		t.Fatalf("second step: %q", out)
	}
	r.s.Queue(ctx, Track{Title: "a", URI: "ua"})
	if out := r.s.Slash(ctx, "remove", "5"); !strings.Contains(out, "tidak ada") {
		t.Fatalf("out of range: %q", out)
	}
	if out := r.s.Slash(ctx, "remove", "x"); !strings.Contains(out, "Pakai: /remove") {
		t.Fatalf("usage: %q", out)
	}
	r.s.Slash(ctx, "remove", "1")
	if out := r.s.Slash(ctx, "undo", ""); out != "Dikembalikan." || r.s.tq.Len() != 1 {
		t.Fatalf("undo: %q", out)
	}
	r.s.Slash(ctx, "remove", "1")
	r.clk.Add(6 * time.Second)
	if out := r.s.Slash(ctx, "undo", ""); !strings.Contains(out, "Tidak ada") {
		t.Fatalf("undo too late: %q", out)
	}
}

func TestTheQueueNeverReachesTheDiskOrTheLog(t *testing.T) {
	r := newHandRig(t)
	defer r.done()
	r.s.Queue(context.Background(), Track{Title: "Judul Rahasia", Artist: "Artis Rahasia", URI: "uA"})
	r.clk.Add(195 * time.Second)
	r.s.queueTick()
	r.waitPosts(1)
	// the queue and its file: the package must not write one (a static check of the sources)
	for _, f := range []string{"tqueue.go"} {
		b, err := readSource(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"os.WriteFile", "os.Create", "ioutil", "sql.", "json.Marshal"} {
			if strings.Contains(b, bad) {
				t.Errorf("%s uses %s", f, bad)
			}
		}
	}
}

func readSource(name string) (string, error) {
	b, err := os.ReadFile(name)
	return string(b), err
}
