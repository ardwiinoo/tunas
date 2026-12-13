package music

import (
	"os"
	"testing"
	"time"
)

// TestRealEdgeWithAFakeToken runs the real page in a real Edge window (set TUNAS_REAL_MUSIC=1):
// the SDK loads, Widevine is checked, and Spotify refuses the made-up token, so the whole way
// from the page to the state and the message is walked without an account.
func TestRealEdgeWithAFakeToken(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1 to open a real Edge window")
	}
	s, logs, _, said := newSvc(t)
	s.mk = func() host { return &edgeHost{} }
	s.auth.tok = tokens{Access: "not-a-real-token", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	if err := s.serve(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.setState(Mulai, "")
	s.startHost(false)
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) && s.Status().State != Galat {
		time.Sleep(500 * time.Millisecond)
	}
	st := s.Status()
	t.Logf("state=%v code=%q said=%v", st.State, st.Code, *said)
	t.Logf("log:\n%s", logs.String())
	if st.State != Galat || st.Code != ErrAuth {
		t.Fatalf("the refused token did not end as 'perlu masuk' (state %v code %q)", st.State, st.Code)
	}
	mem, n := s.HostMemory(t.Context())
	t.Logf("host window: %d MB in %d processes", mem, n)
}
