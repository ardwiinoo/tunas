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
