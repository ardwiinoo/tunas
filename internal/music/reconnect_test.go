package music

import (
	"github.com/ardwiinoo/tunas/internal/secret"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// hangHost is a host whose page never connects: every start ends in the hang error.
type hangHost struct {
	s      *Service
	starts atomic.Int32
	hang   bool
}

func (h *hangHost) Start(string, bool) error {
	h.starts.Add(1)
	if h.hang {
		h.s.setState(Galat, ErrConnectHang)
	}
	return nil
}
func (h *hangHost) Stop()       {}
func (h *hangHost) Dir() string { return "" }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}

func reconnectRig(t *testing.T, hang bool) (*Service, *hangHost, func() []time.Duration) {
	old := Addr
	Addr = "127.0.0.1:18899" // the real agent may hold 8888
	s, _, _, _ := newSvc(t)
	t.Cleanup(func() { s.Close(); Addr = old })
	h := &hangHost{s: s, hang: hang}
	s.mk = func() host { return h }
	s.auth = newAuth("cid", "http://"+Addr+"/callback", secret.Store{Path: filepath.Join(t.TempDir(), "t.bin"), P: idProt{}})
	s.auth.tok = tokens{Access: "A", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	if err := s.auth.save(); err != nil {
		t.Fatal(err)
	}
	s.Notify = func(string) {}
	s.online = func() bool { return true }
	var mu sync.Mutex
	var waits []time.Duration
	s.retrySleep = func(d time.Duration) {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		if d == 25*time.Second {
			time.Sleep(60 * time.Millisecond) // the page of the host takes its time to answer
		}
	}
	return s, h, func() []time.Duration { mu.Lock(); defer mu.Unlock(); return append([]time.Duration(nil), waits...) }
}

// The connect hung: Tunas tries again by itself, once the network is up, and stops being in the error state when it works.
func TestConnectHangReconnectsByItself(t *testing.T) {
	s, h, _ := reconnectRig(t, false)
	s.setState(Galat, ErrConnectHang)
	waitFor(t, "a new host start", func() bool { return h.starts.Load() == 1 })
	waitFor(t, "state left the error", func() bool { return s.Status().State != Galat })
}

// A host that keeps hanging is tried a limited number of times with growing waits, then left alone.
func TestReconnectIsLimitedAndBacksOff(t *testing.T) {
	s, h, waits := reconnectRig(t, true)
	s.setState(Galat, ErrConnectHang)
	waitFor(t, "all attempts", func() bool { return int(h.starts.Load()) == len(ReconnectDelays) })
	waitFor(t, "the loop ended", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.retrying })
	if h.starts.Load() != int32(len(ReconnectDelays)) {
		t.Fatalf("%d starts, want %d", h.starts.Load(), len(ReconnectDelays))
	}
	var growing []time.Duration
	for _, w := range waits() {
		if w != 25*time.Second {
			growing = append(growing, w)
		}
	}
	for i := 1; i < len(growing); i++ {
		if growing[i] <= growing[i-1] {
			t.Fatalf("waits %v do not grow", growing)
		}
	}
	if s.Status().State != Galat {
		t.Fatal("after giving up the state stays an error, so the card says so")
	}
}

// What needs the owner (login, Premium, Widevine) is never retried by itself.
func TestReconnectIgnoresErrorsThatNeedTheOwner(t *testing.T) {
	s, h, waits := reconnectRig(t, false)
	for _, code := range []string{ErrAuth, ErrNoPremium, ErrNoWidevine, ErrPlayback} {
		s.setState(Galat, code)
	}
	time.Sleep(100 * time.Millisecond)
	if h.starts.Load() != 0 || len(waits()) != 0 {
		t.Fatal("it reconnected on an error that needs the owner")
	}
}

// idProt keeps the bytes as they are: the token file of a test can be read back.
type idProt struct{}

func (idProt) Protect(b []byte) ([]byte, error)   { return b, nil }
func (idProt) Unprotect(b []byte) ([]byte, error) { return b, nil }
