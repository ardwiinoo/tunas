package music

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	s, logs := newSvc(t)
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
