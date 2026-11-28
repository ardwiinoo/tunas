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
