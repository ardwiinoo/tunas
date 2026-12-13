package music

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSpotify answers the endpoints of the remote mode and records the calls that change the player.
type fakeSpotify struct {
	mu      sync.Mutex
	player  string // body of GET /me/player ("" = 204)
	devices string
	calls   []string
}

func (f *fakeSpotify) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == "GET" && r.URL.Path == "/me/player":
		if f.player == "" {
			w.WriteHeader(204)
			return
		}
		_, _ = w.Write([]byte(f.player))
	case r.Method == "GET" && r.URL.Path == "/me/player/devices":
		_, _ = w.Write([]byte(f.devices))
	default:
		f.calls = append(f.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		w.WriteHeader(204)
	}
}

func (f *fakeSpotify) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

const playingJSON = `{"is_playing":true,"progress_ms":41000,"shuffle_state":true,"repeat_state":"track",
"device":{"id":"app1","volume_percent":35},
"item":{"name":"Judul Rahasia","uri":"spotify:track:1","duration_ms":200000,"artists":[{"name":"Artis Rahasia"}],
"album":{"images":[{"url":"https://i.scdn.co/big","width":640},{"url":"https://i.scdn.co/small","width":64}]}}}`

func remoteRig(t *testing.T) (*Service, *fakeSpotify, *safeLog) {
	t.Helper()
	fs := &fakeSpotify{devices: `{"devices":[{"id":"app1","type":"Computer","is_active":false,"is_restricted":false,"name":"NAMA PERANGKAT"}]}`}
	ts := httptest.NewServer(fs)
	t.Cleanup(ts.Close)
	s, logs, _, _ := newSvc(t)
	s.remote = true
	s.api = ts.URL
	s.Notify = func(string) {}
	s.auth.tok = tokens{Access: "TOK", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	s.state = Mulai
	return s, fs, &safeLog{logs: logs}
}

type safeLog struct{ logs interface{ String() string } }

func (l *safeLog) String() string { return l.logs.String() }

func TestRemotePollTurnsThePlayerIntoTheStateOfTheCard(t *testing.T) {
	s, fs, logs := remoteRig(t)
	fs.player = playingJSON
	if wait, again := s.remotePoll(); !again || wait != pollPlaying {
		t.Fatalf("wait %v again %v", wait, again)
	}
	np, ok := s.Now()
	if !ok || np.Title != "Judul Rahasia" || np.Artist != "Artis Rahasia" || np.Paused || np.Dur != 200*time.Second ||
		np.Position != 41*time.Second || !np.Shuffle || np.Repeat != RepeatTrack || np.Cover != "https://i.scdn.co/small" {
		t.Fatalf("np %+v", np)
	}
	if st := s.Status().State; st != Memutar {
		t.Fatalf("state %v", st)
	}
	if s.Volume() != 35 {
		t.Fatalf("volume %d: the card shows what the device has", s.Volume())
	}
	if l := logs.String(); strings.Contains(l, "Rahasia") || strings.Contains(l, "scdn") || strings.Contains(l, "music api") {
		t.Fatalf("the poll is not logged, and nothing about a song is: %s", l)
	}
}

func TestRemoteNoActiveDeviceIsReadyNotAnError(t *testing.T) {
	s, _, _ := remoteRig(t)
	if _, again := s.remotePoll(); !again {
		t.Fatal("stopped")
	}
	if st := s.Status().State; st != Siap {
		t.Fatalf("state %v, want ready", st)
	}
	if id := s.deviceNow(); id != "app1" {
		t.Fatalf("device %q: the computer is chosen when nothing is active", id)
	}
}

// Play with no device in the account starts the Spotify app and waits for it.
func TestRemotePlayStartsTheSpotifyApp(t *testing.T) {
	s, fs, _ := remoteRig(t)
	fs.devices = `{"devices":[]}`
	var launched atomic.Int32
	s.launch = func() {
		launched.Add(1)
		fs.mu.Lock()
		fs.devices = `{"devices":[{"id":"app1","type":"Computer","is_active":false,"is_restricted":false}]}`
		fs.mu.Unlock()
	}
	s.state = Siap
	if m := s.Play(t.Context(), "spotify:track:1"); m != "" {
		t.Fatalf("play: %q", m)
	}
	if launched.Load() != 1 {
		t.Fatalf("launched %d", launched.Load())
	}
	c := fs.called()
	if len(c) != 1 || !strings.Contains(c[0], "PUT /me/player/play?device_id=app1") {
		t.Fatalf("calls %v", c)
	}
}

func TestRemoteControlsUseTheWebAPI(t *testing.T) {
	s, fs, _ := remoteRig(t)
	fs.player = playingJSON
	s.remotePoll()
	s.Toggle() // playing: pause
	s.Next()
	s.Previous()
	s.SetVolume(0.5)
	waitFor(t, "four calls", func() bool { return len(fs.called()) == 4 })
	got := strings.Join(fs.called(), " | ")
	for _, want := range []string{"PUT /me/player/pause?device_id=app1", "POST /me/player/next", "POST /me/player/previous", "PUT /me/player/volume?device_id=app1&volume_percent=50"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	// the volume just set is not overwritten by the next read for a moment
	s.remotePoll()
	if s.Volume() != 50 {
		t.Fatalf("volume %d jumped back", s.Volume())
	}
}

func TestRemoteToggleWhilePausedPlays(t *testing.T) {
	s, fs, _ := remoteRig(t)
	fs.player = strings.Replace(playingJSON, `"is_playing":true`, `"is_playing":false`, 1)
	s.remotePoll()
	if st := s.Status().State; st != Jeda {
		t.Fatalf("state %v", st)
	}
	s.Toggle()
	waitFor(t, "a call", func() bool { return len(fs.called()) == 1 })
	if c := fs.called()[0]; !strings.Contains(c, "PUT /me/player/play?device_id=app1") {
		t.Fatal(c)
	}
}

// Another device of the account may play (the phone, the app): there is no "taken over", Tunas just shows and controls it.
func TestRemoteNeverTakesOver(t *testing.T) {
	s, fs, _ := remoteRig(t)
	fs.player = playingJSON
	s.remotePoll()
	fs.mu.Lock()
	fs.player = strings.Replace(playingJSON, `"id":"app1"`, `"id":"phone"`, 1)
	fs.mu.Unlock()
	s.remotePoll()
	if st := s.Status().State; st != Memutar {
		t.Fatalf("state %v", st)
	}
}
