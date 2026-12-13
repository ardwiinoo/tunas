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

// Defect 3 (PRD 22f), counted: one click on "tambah" is one POST, and the two reads of the queue that
// came 7 ms apart (the song changed and the add finished) are one GET. The rows are shown as Spotify
// sent them: five identical rows stay five identical rows (the card never hides duplicates).
func TestQueueCallsPerClickAndRowsAsSent(t *testing.T) {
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

	// the add of a click: one POST, then one read
	if msg := s.Queue(ctx, Track{Title: "Same", URI: "u1"}); msg != "" {
		t.Fatal(msg)
	}
	rows, local, ok := s.QueueRows(ctx)
	if posts.Load() != 1 || gets.Load() != 1 {
		t.Fatalf("one click: %d POST, %d GET", posts.Load(), gets.Load())
	}
	if local || !ok || len(rows) != 5 {
		t.Fatalf("rows as sent: %d local=%v ok=%v", len(rows), local, ok)
	}
	// the song-change read, 7 ms later: the same answer, no second call
	time.Sleep(7 * time.Millisecond)
	if rows2, _, _ := s.QueueRows(ctx); len(rows2) != 5 || gets.Load() != 1 {
		t.Fatalf("a read 7 ms later made a call: %d GET", gets.Load())
	}
	// a later add makes the next read go out again
	_ = s.Queue(ctx, Track{Title: "Other", URI: "u2"})
	_, _, _ = s.QueueRows(ctx)
	if gets.Load() != 2 {
		t.Fatalf("after an add the queue must be read again: %d GET", gets.Load())
	}
	// the log has counts and no title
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
		go func() { s.QueueRows(context.Background()); done <- struct{}{} }()
	}
	for i := 0; i < 3; i++ {
		<-done
	}
	if gets.Load() != 1 {
		t.Fatalf("three reads together made %d calls", gets.Load())
	}
}
