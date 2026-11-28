package api

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

type fakeOvertime struct{ seen map[string]int }

func (f *fakeOvertime) Do(_ context.Context, id, text, _ string, _ time.Time) (OvertimeSaved, error) {
	if text == "" {
		return OvertimeSaved{}, &WorklogInputError{Reason: "isi perintahnya kosong"}
	}
	f.seen[id]++
	return OvertimeSaved{ID: 3, Text: "ok", Duplicate: f.seen[id] > 1}, nil
}
func (f *fakeOvertime) Month(context.Context, string) (any, error) {
	return map[string]int{"count": 2}, nil
}
func (f *fakeOvertime) Edit(_ context.Context, id int64, _ string) (string, error) {
	if id == 99 {
		return "", ErrCalendarGone
	}
	return "Diubah", nil
}
func (f *fakeOvertime) Delete(_ context.Context, id int64) error {
	if id == 99 {
		return ErrCalendarGone
	}
	return nil
}
func (f *fakeOvertime) State(context.Context) (any, error) {
	return map[string]any{"work_end": "17:00", "remind": false}, nil
}

func TestOvertimeEndpoints(t *testing.T) {
	h := newHarness(t)
	db := storetest.New(t)
	_, token, _ := db.CreateDevice(context.Background(), "laptop")
	h.srv = httptest.NewServer(New(slog.New(slog.DiscardHandler), Options{DB: db, Overtime: &fakeOvertime{seen: map[string]int{}}}))
	t.Cleanup(h.srv.Close)
	h.token = token

	body := map[string]any{"client_id": "c1", "text": "19:00-22:30 deploy", "date": "2026-11-27", "at": "2026-11-27T20:00:00+07:00"}
	if code, out := h.do("POST", "/v1/agent/overtime", token, body); code != 200 || out["duplicate"] != false || out["id"] != float64(3) {
		t.Fatalf("save %d %v", code, out)
	}
	if code, out := h.do("POST", "/v1/agent/overtime", token, body); code != 200 || out["duplicate"] != true {
		t.Fatalf("resend %d %v", code, out)
	}
	if code, out := h.do("POST", "/v1/agent/overtime", token, map[string]any{"client_id": "c2", "text": ""}); code != 400 || out["error"] != "isi perintahnya kosong" {
		t.Fatalf("invalid %d %v", code, out)
	}
	if code, _ := h.do("POST", "/v1/agent/overtime", token, map[string]any{"text": "x", "at": "bukan waktu"}); code != 400 {
		t.Fatal("a bad timestamp is 400")
	}
	if code, _ := h.do("POST", "/v1/agent/overtime", "", body); code != 401 {
		t.Fatal("needs the device token")
	}
	long := make([]byte, 1300)
	for i := range long {
		long[i] = 'a'
	}
	if code, _ := h.do("POST", "/v1/agent/overtime", token, map[string]any{"client_id": "c3", "text": string(long)}); code != 400 {
		t.Fatal("a long text is 400")
	}
	if code, out := h.do("GET", "/v1/agent/overtime/month?m=2026-11", token, nil); code != 200 || out["count"] != float64(2) {
		t.Fatalf("month %d %v", code, out)
	}
	if code, _ := h.do("GET", "/v1/agent/overtime/month?m=2026-13", token, nil); code != 400 {
		t.Fatal("bad month")
	}
	if code, _ := h.do("PATCH", "/v1/agent/overtime/5", token, map[string]string{"text": "19:00-22:00"}); code != 200 {
		t.Fatal("edit")
	}
	if code, _ := h.do("PATCH", "/v1/agent/overtime/99", token, map[string]string{"text": "x"}); code != 404 {
		t.Fatal("edit of a missing entry is 404")
	}
	if code, _ := h.do("DELETE", "/v1/agent/overtime/99", token, nil); code != 404 {
		t.Fatal("delete of a missing entry is 404")
	}
	if code, _ := h.do("DELETE", "/v1/agent/overtime/5", token, nil); code != 200 {
		t.Fatal("delete")
	}
	if code, out := h.do("GET", "/v1/agent/state", token, nil); code != 200 {
		t.Fatalf("state %d", code)
	} else if ot, _ := out["overtime"].(map[string]any); ot["work_end"] != "17:00" {
		t.Fatalf("state has no overtime part: %v", out)
	}
}
