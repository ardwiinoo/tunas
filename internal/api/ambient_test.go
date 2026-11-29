package api

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

// /dnd and /cerewet reach the laptop in GET /v1/agent/state.
func TestStateCarriesDNDAndLevel(t *testing.T) {
	h := newHarness(t)
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	until := time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC)
	var on = true
	h.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db,
		Ambient: func(context.Context) (*time.Time, string, error) {
			if on {
				return &until, "rendah", nil
			}
			return nil, "sedang", nil
		}}))
	t.Cleanup(h.srv.Close)
	code, out := h.do("GET", "/v1/agent/state", token, nil)
	if code != 200 || out["dnd_until"] != "2026-11-27T15:00:00Z" || out["ambient_level"] != "rendah" {
		t.Fatalf("state %d %v", code, out)
	}
	on = false
	code, out = h.do("GET", "/v1/agent/state", token, nil)
	if code != 200 || out["dnd_until"] != nil || out["ambient_level"] != "sedang" {
		t.Fatalf("state without dnd %d %v", code, out)
	}
}

func TestStateWithoutAmbientSourceStillWorks(t *testing.T) {
	h := newHarness(t)
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	h.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db}))
	t.Cleanup(h.srv.Close)
	code, out := h.do("GET", "/v1/agent/state", token, nil)
	if code != 200 || out["dnd_until"] != nil || out["ambient_level"] != "sedang" {
		t.Fatalf("state %d %v", code, out)
	}
}

func TestDayEndpoint(t *testing.T) {
	h := newHarness(t)
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	h.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db,
		Day: func(context.Context) (any, error) { return map[string]any{"tasks": 2, "active_minutes": 440}, nil }}))
	t.Cleanup(h.srv.Close)
	if code, out := h.do("GET", "/v1/agent/day", token, nil); code != 200 || out["tasks"] != float64(2) || out["active_minutes"] != float64(440) {
		t.Fatalf("day %d %v", code, out)
	}
	if code, _ := h.do("GET", "/v1/agent/day", "", nil); code != 401 {
		t.Fatal("the day numbers need the device token")
	}
	h2 := newHarness(t)
	h2.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db}))
	t.Cleanup(h2.srv.Close)
	if code, _ := h2.do("GET", "/v1/agent/day", token, nil); code != 404 {
		t.Fatal("no source configured must be 404, not a crash")
	}
}

func TestFocusEndpoint(t *testing.T) {
	h := newHarness(t)
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	var got []FocusReport
	h.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db,
		Focus: func(_ context.Context, r FocusReport) error {
			if r.Minutes < 5 {
				return &WorklogInputError{Reason: "lama sesi 5 sampai 120 menit"}
			}
			got = append(got, r)
			return nil
		}}))
	t.Cleanup(h.srv.Close)
	ok := map[string]any{"client_id": "6f0f2f3e-0000-4000-8000-000000000001", "started_at": "2026-11-30T10:00:00Z", "minutes": 25,
		"ended_at": "2026-11-30T10:25:00Z", "completed": true}
	if code, out := h.do("POST", "/v1/agent/focus", token, ok); code != 200 || out["ok"] != true {
		t.Fatalf("focus %d %v", code, out)
	}
	if len(got) != 1 || !got[0].Completed || got[0].EndedAt == nil || got[0].Minutes != 25 {
		t.Fatalf("report = %+v", got)
	}
	if code, out := h.do("POST", "/v1/agent/focus", token, map[string]any{"client_id": "x", "started_at": "2026-11-30T10:00:00Z", "minutes": 2}); code != 400 || out["error"] != "lama sesi 5 sampai 120 menit" {
		t.Fatalf("invalid %d %v", code, out)
	}
	if code, _ := h.do("POST", "/v1/agent/focus", token, map[string]any{"started_at": "bukan waktu", "minutes": 25}); code != 400 {
		t.Fatal("a bad timestamp is 400")
	}
	if code, _ := h.do("POST", "/v1/agent/focus", "", ok); code != 401 {
		t.Fatal("needs the device token")
	}
	h2 := newHarness(t)
	h2.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db}))
	t.Cleanup(h2.srv.Close)
	if code, _ := h2.do("POST", "/v1/agent/focus", token, ok); code != 404 {
		t.Fatal("no source configured must be 404")
	}
}

type fakePet struct {
	off   bool
	water map[string]int
}

func (f *fakePet) State(context.Context) (any, error) {
	return map[string]any{"on": !f.off, "stage": 3, "water": 72, "thirsty": false}, nil
}

func (f *fakePet) Water(_ context.Context, id string) (any, error) {
	if f.off {
		return nil, ErrPetOff
	}
	f.water[id]++
	return map[string]any{"duplicate": f.water[id] > 1, "xp": 5}, nil
}

func TestPetEndpointsAndState(t *testing.T) {
	h := newHarness(t)
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	fp := &fakePet{water: map[string]int{}}
	h.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db, Pet: fp}))
	t.Cleanup(h.srv.Close)
	id := "6f0f2f3e-0000-4000-8000-000000000001"
	if code, out := h.do("POST", "/v1/agent/pet/water", token, map[string]string{"client_id": id}); code != 200 || out["duplicate"] != false || out["xp"] != float64(5) {
		t.Fatalf("water %d %v", code, out)
	}
	if code, out := h.do("POST", "/v1/agent/pet/water", token, map[string]string{"client_id": id}); code != 200 || out["duplicate"] != true {
		t.Fatalf("resend %d %v", code, out)
	}
	for _, bad := range []string{"", "abc", "6f0f2f3e-0000-4000-8000-00000000000g"} {
		if code, _ := h.do("POST", "/v1/agent/pet/water", token, map[string]string{"client_id": bad}); code != 400 {
			t.Errorf("client id %q = %d, want 400", bad, code)
		}
	}
	if code, _ := h.do("POST", "/v1/agent/pet/water", "", map[string]string{"client_id": id}); code != 401 {
		t.Fatal("needs the device token")
	}
	if code, out := h.do("GET", "/v1/agent/state", token, nil); code != 200 {
		t.Fatalf("state %d", code)
	} else if p, _ := out["pet"].(map[string]any); p["stage"] != float64(3) || p["water"] != float64(72) {
		t.Fatalf("state has no pet part: %v", out)
	}
	fp.off = true
	if code, out := h.do("POST", "/v1/agent/pet/water", token, map[string]string{"client_id": "6f0f2f3e-0000-4000-8000-000000000002"}); code != 409 || out["error"] != "permainan mati" {
		t.Fatalf("game off %d %v", code, out)
	}
	h2 := newHarness(t)
	h2.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db}))
	t.Cleanup(h2.srv.Close)
	if code, _ := h2.do("POST", "/v1/agent/pet/water", token, map[string]string{"client_id": id}); code != 404 {
		t.Fatal("no game configured must be 404")
	}
	if code, out := h2.do("GET", "/v1/agent/state", token, nil); code != 200 || out["pet"] != nil {
		t.Fatalf("state without the game %d %v", code, out["pet"])
	}
}
