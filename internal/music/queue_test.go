package music

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueueStatsCountsWithoutTitles(t *testing.T) {
	cur := &Track{Title: "Now", URI: "u0"}
	rows := []Track{{Title: "A", URI: "u1"}, {Title: "A", URI: "u1"}, {Title: "A", URI: "u1"}, {Title: "A", URI: "u1"}, {Title: "A", URI: "u1"}, {Title: "B", URI: "u0"}}
	n, distinct, same := QueueStats(cur, rows)
	if n != 6 || distinct != 2 || same != 1 {
		t.Fatalf("got %d %d %d", n, distinct, same)
	}
	if n, d, s := QueueStats(nil, nil); n != 0 || d != 0 || s != 0 {
		t.Fatal("empty queue")
	}
}

// Defect 3 (PRD 22f) and Fase 22g, B: one click on "tambah" is one song in the queue of Tunas and no call to
// Spotify; the two reads of the queue that came 7 ms apart are one GET; the rows of Spotify are shown as
// it sent them (five identical rows stay five) and apart from the songs of Tunas.
func TestQueueAddIsLocalAndReadsShareOneCall(t *testing.T) {
	var posts, gets atomic.Int32
	body := `{"currently_playing":{"name":"Now","uri":"u0"},"queue":[` + strings.TrimSuffix(strings.Repeat(`{"name":"Same","uri":"u1","artists":[{"name":"X"}]},`, 5), ",") + `]}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/me/player/queue" && r.Method == "POST":
			posts.Add(1)
			w.WriteHeader(204)
		case r.URL.Path == "/me/player/queue":
			gets.Add(1)
			_, _ = w.Write([]byte(body))
		default:
			w.WriteHeader(204)
		}
	}))
	defer ts.Close()
	s, logs, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Siap, "dev1"
	ctx := context.Background()
	post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u0", "position": float64(1000), "duration": float64(200000)})

	if msg := s.Queue(ctx, Track{Title: "Same", URI: "u1"}); msg != "" {
		t.Fatal(msg)
	}
	rows, ok := s.QueueList(ctx)
	if posts.Load() != 0 || gets.Load() != 1 {
		t.Fatalf("one click: %d POST, %d GET", posts.Load(), gets.Load())
	}
	spotify := 0
	for _, r := range rows {
		if r.FromSpotify {
			spotify++
		}
	}
	if !ok || len(rows) != 6 || spotify != 5 || rows[0].FromSpotify {
		t.Fatalf("rows %d (from Spotify %d) ok=%v", len(rows), spotify, ok)
	}
	time.Sleep(7 * time.Millisecond)
	if rows2, _ := s.QueueList(ctx); len(rows2) != 6 || gets.Load() != 1 {
		t.Fatalf("a read 7 ms later made a call: %d GET", gets.Load())
	}
	out := logs.String()
	if !strings.Contains(out, "items=5") || !strings.Contains(out, "distinct=1") {
		t.Fatalf("no counts in the log: %s", out)
	}
	if strings.Contains(out, "Same") || strings.Contains(out, "Now") {
		t.Fatalf("a title in the log: %s", out)
	}
}

func TestQueueReadsTogetherShareOneCall(t *testing.T) {
	var gets atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		time.Sleep(30 * time.Millisecond)
		_, _ = w.Write([]byte(`{"queue":[]}`))
	}))
	defer ts.Close()
	s, _, _, _ := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state, s.deviceID = Siap, "dev1"
	done := make(chan struct{}, 3)
	for i := 0; i < 3; i++ {
		go func() { s.spotifyQueue(context.Background()); done <- struct{}{} }()
	}
	for i := 0; i < 3; i++ {
		<-done
	}
	if gets.Load() != 1 {
		t.Fatalf("three reads together made %d calls", gets.Load())
	}
}

// The owner's log: a queue of ten copies of the song that plays. The cause is asked of the account; the copies
// are folded into "Mengulang lagu" only when repeat is "track", and kept as they are when it is not.
func TestTenCopiesOfTheSongAreExplainedOnlyWhenRepeatIsTrack(t *testing.T) {
	for _, tc := range []struct {
		repeat   string
		wantRows int
		wantNote bool
	}{{"track", 0, true}, {"off", 0, false}} {
		body := `{"currently_playing":{"name":"Now","uri":"u0"},"queue":[` + strings.TrimSuffix(strings.Repeat(`{"name":"Now","uri":"u0","artists":[{"name":"X"}]},`, 10), ",") + `]}`
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/me/player/queue":
				_, _ = w.Write([]byte(body))
			case "/me/player":
				_, _ = w.Write([]byte(`{"repeat_state":"` + tc.repeat + `","shuffle_state":false,"item":{"name":"SECRET TITLE"}}`))
			default:
				w.WriteHeader(204)
			}
		}))
		s, logs, _, _ := newSvc(t)
		s.api = ts.URL
		s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
		s.state, s.deviceID = Siap, "dev1"
		post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u0", "position": float64(1000), "duration": float64(200000)})
		rows, ok := s.QueueList(context.Background())
		spotify := 0
		for _, r := range rows {
			if r.FromSpotify {
				spotify++
			}
		}
		if !ok || spotify != tc.wantRows || s.RepeatingTrack() != tc.wantNote || s.NoNextSong() != !tc.wantNote {
			t.Fatalf("repeat=%s: rows=%d note=%v ok=%v", tc.repeat, spotify, s.RepeatingTrack(), ok)
		}
		if l := logs.String(); !strings.Contains(l, "repeat_state="+tc.repeat) || !strings.Contains(l, "same_as_playing=10") || strings.Contains(l, "SECRET") || strings.Contains(l, "Now") {
			t.Fatalf("log: %s", l)
		}
		ts.Close()
	}
}
