package music

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func takeoverRig(t *testing.T) (*Service, *[]string, *atomic.Int32, *clockBox, func()) {
	t.Helper()
	var puts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			puts.Add(1)
		}
		w.WriteHeader(204)
	}))
	s, _, _, said := newSvc(t)
	s.api = ts.URL
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.deviceID = "dev1"
	clk := &clockBox{t: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)}
	s.now = clk.Now
	return s, said, &puts, clk, ts.Close
}

type clockBox struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clockBox) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clockBox) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func playing(s *Service) {
	post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u1", "position": float64(1000), "duration": float64(200000)})
}

// Another device starts to play: the SDK gives an empty state. Tunas is "diambil_alih", says it once, and
// does nothing else: no sound check, no transfer, no command to the page.
func TestAnEmptyStateWhilePlayingIsATakeoverAndTunasStaysQuiet(t *testing.T) {
	s, said, puts, _, done := takeoverRig(t)
	defer done()
	playing(s)
	if s.Status().State != Memutar {
		t.Fatal("setup")
	}
	post(s, "state", map[string]any{"null": true})
	if s.Status().State != DiambilAlih {
		t.Fatalf("state %v", s.Status().State)
	}
	if len(*said) != 1 || (*said)[0] != TakenOverBubble {
		t.Fatalf("said %v", *said)
	}
	post(s, "state", map[string]any{"null": true}) // a second empty state is no second takeover
	post(s, "ready", map[string]any{"device_id": "dev1"})
	post(s, "state", map[string]any{"paused": true, "has_track": false})
	if s.Status().State != DiambilAlih || len(*said) != 1 {
		t.Fatalf("state %v said %v", s.Status().State, *said)
	}
	// the controls do nothing and never take the music back
	s.Toggle()
	s.Next()
	time.Sleep(20 * time.Millisecond)
	if puts.Load() != 0 {
		t.Fatalf("%d transfers without a command from the owner", puts.Load())
	}
}

func TestTakeoverAfterNotReadyOrAnErrorKeepsTheRightState(t *testing.T) {
	s, _, _, _, done := takeoverRig(t)
	defer done()
	playing(s)
	post(s, "state", map[string]any{"null": true})
	post(s, "not_ready", map[string]any{}) // the device went offline: connect again, not "taken over"
	if s.Status().State != Mulai {
		t.Fatalf("not_ready: %v", s.Status().State)
	}
	post(s, "ready", map[string]any{"device_id": "dev1"})
	if s.Status().State != Siap {
		t.Fatalf("ready: %v", s.Status().State)
	}
	playing(s)
	post(s, "state", map[string]any{"null": true})
	post(s, "playback_error", map[string]any{"message": "x"})
	if s.Status().State != Galat {
		t.Fatal("an error must show as an error")
	}
}

func TestReclaimOnlyOnCommandAndNotTwiceWithinFiveSeconds(t *testing.T) {
	s, said, puts, clk, done := takeoverRig(t)
	defer done()
	ctx := context.Background()
	playing(s)
	post(s, "state", map[string]any{"null": true})
	clk.Add(time.Minute) // a long time passes: nothing happens by itself
	if puts.Load() != 0 {
		t.Fatal("Tunas moved the music by itself")
	}
	s.Reclaim(ctx)
	if puts.Load() != 1 || (*said)[len(*said)-1] != ReclaimedBubble {
		t.Fatalf("puts %d said %v", puts.Load(), *said)
	}
	clk.Add(2 * time.Second)
	s.Reclaim(ctx) // too soon: ignored
	if puts.Load() != 1 {
		t.Fatalf("a second takeover within 5 s: %d", puts.Load())
	}
	clk.Add(4 * time.Second)
	s.Reclaim(ctx)
	if puts.Load() != 2 {
		t.Fatalf("after 5 s: %d", puts.Load())
	}
	// the page confirms: the device is active again
	playing(s)
	if s.Status().State != Memutar {
		t.Fatalf("state %v", s.Status().State)
	}
}

func TestPlayWhileTakenOverMovesTheMusicBackOnPurpose(t *testing.T) {
	s, _, puts, clk, done := takeoverRig(t)
	defer done()
	playing(s)
	post(s, "state", map[string]any{"null": true})
	clk.Add(10 * time.Second)
	if out := s.Play(context.Background(), "spotify:track:1"); out != "" {
		t.Fatalf("play: %q", out)
	}
	if puts.Load() != 1 {
		t.Fatal("the play command did not move the music")
	}
	if out := s.Play(context.Background(), "spotify:track:2"); !strings.Contains(out, "Tunggu") && s.Status().State == DiambilAlih {
		t.Fatalf("a second play within 5 s while still taken over: %q", out)
	}
}

func TestTheLogOfATakeoverHasNoNamesAndNoTitles(t *testing.T) {
	s, logs, _, _ := newSvc(t)
	s.api = "http://127.0.0.1:1"
	post(s, "state", map[string]any{"paused": false, "has_track": true, "uri": "u1", "title": "Judul Rahasia", "artist": "Artis Rahasia", "device": "Kamar HP"})
	post(s, "state", map[string]any{"null": true})
	out := logs.String()
	if !strings.Contains(out, "music taken over") {
		t.Fatalf("no event: %s", out)
	}
	for _, bad := range []string{"Rahasia", "Kamar", "HP"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%q in the log: %s", bad, out)
		}
	}
}

// Fase 22g, C with A: a takeover must never look like "Senyap" and must never start a repair of the sound.
func TestTakenOverNeverTriggersSilentOrARepair(t *testing.T) {
	s, _, _, clk, done := takeoverRig(t)
	defer done()
	fa := &fakeAudio{vol: 1, muted: true}
	s.audio = &AudioWatch{Sess: fa}
	playing(s)
	post(s, "state", map[string]any{"null": true})
	for i := 0; i < 90; i++ {
		clk.Add(time.Second)
		s.audioTick()
	}
	if fa.reads != 0 || len(fa.repaired) != 0 || s.Status().Audio != AudioUnknown || AudioLine(s.Status().Audio) != "" {
		t.Fatalf("reads %d repaired %v audio %v", fa.reads, fa.repaired, s.Status().Audio)
	}
}

func TestStatusLineSaysAudioOutOrSilent(t *testing.T) {
	s, _, _, clk, done := takeoverRig(t)
	defer done()
	fa := &fakeAudio{vol: 1, peak: 0.4}
	s.audio = &AudioWatch{Sess: fa}
	s.mu.Lock()
	s.host = &fakeHost{}
	s.mu.Unlock()
	playing(s)
	clk.Add(time.Second)
	s.audioTick()
	if got := s.StatusLine(context.Background()); !strings.Contains(got, "audio: keluar") {
		t.Fatalf("%q", got)
	}
	fa.peak = 0
	for i := 0; i < 7; i++ {
		clk.Add(time.Second)
		s.audioTick()
	}
	if got := s.StatusLine(context.Background()); !strings.Contains(got, "audio: senyap") {
		t.Fatalf("%q", got)
	}
}

func TestDiagAttrsKeepOnlyNumbersFlagsAndKeyStatuses(t *testing.T) {
	got := diagAttrs(map[string]any{"vol": 100.0, "muted": false, "statuses": "usable,output-restricted", "title": "Some Song 1", "url": "https://x/y"})
	s := fmt.Sprint(got)
	if strings.Contains(s, "Some") || strings.Contains(s, "https") || !strings.Contains(s, "output-restricted") || !strings.Contains(s, "vol") {
		t.Fatalf("%v", got)
	}
}

// The card shows the volume of the player: the page reports what the SDK has (it starts at 50).
func TestVolumeEventSyncsTheCard(t *testing.T) {
	s, _, _, _ := newSvc(t)
	if s.Volume() != -1 {
		t.Fatalf("volume %d before the report", s.Volume())
	}
	post(s, "volume", map[string]any{"pct": 50})
	if s.Volume() != 50 {
		t.Fatalf("volume %d, want 50", s.Volume())
	}
}
