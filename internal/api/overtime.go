package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"
)

// Overtime is the server side of the overtime endpoints (PRD 6.12, 6.13).
type Overtime interface {
	// Do runs a write (add, mulai, selesai, batal, laporan, ingatkan);
	// clientID makes a resend a no-op. A rejection is a *WorklogInputError.
	Do(ctx context.Context, clientID, text, date string, at time.Time) (OvertimeSaved, error)
	// Month is the summary of "YYYY-MM".
	Month(ctx context.Context, month string) (any, error)
	// Edit changes a note's time range and/or note; Delete removes it
	// (ErrCalendarGone when it does not exist).
	Edit(ctx context.Context, id int64, text string) (string, error)
	Delete(ctx context.Context, id int64) error
	// State is the "overtime" part of GET /v1/agent/state (work hours, whether
	// the laptop should ask, the running overtime).
	State(ctx context.Context) (any, error)
}

// OvertimeSaved is the reply of POST /v1/agent/overtime.
type OvertimeSaved struct {
	ID        int64  `json:"id"`
	Text      string `json:"text"`
	Duplicate bool   `json:"duplicate"`
}

func (s *Server) registerOvertimeRoutes(mux *http.ServeMux) {
	if s.db == nil || s.overtime == nil {
		return
	}
	mux.Handle("POST /v1/agent/overtime", s.auth(s.postOvertime))
	mux.Handle("GET /v1/agent/overtime/month", s.auth(s.getOvertimeMonth))
	mux.Handle("PATCH /v1/agent/overtime/{id}", s.auth(s.patchOvertime))
	mux.Handle("DELETE /v1/agent/overtime/{id}", s.auth(s.deleteOvertime))
}

func (s *Server) overtimeFail(w http.ResponseWriter, what string, err error) {
	var bad *WorklogInputError
	switch {
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, bad.Reason)
	case errors.Is(err, ErrCalendarGone):
		writeError(w, http.StatusNotFound, "overtime entry not found")
	default:
		s.log.Error(what+" failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
	}
}

func (s *Server) postOvertime(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID string    `json:"client_id"`
		Text     string    `json:"text"`
		Date     string    `json:"date"`
		At       time.Time `json:"at"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Text) > 1200 {
		writeError(w, http.StatusBadRequest, "text too long")
		return
	}
	res, err := s.overtime.Do(r.Context(), req.ClientID, req.Text, req.Date, req.At)
	if err != nil {
		s.overtimeFail(w, "overtime save", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) getOvertimeMonth(w http.ResponseWriter, r *http.Request) {
	m := r.URL.Query().Get("m")
	if !reMonth.MatchString(m) {
		writeError(w, http.StatusBadRequest, "m must be YYYY-MM")
		return
	}
	v, err := s.overtime.Month(r.Context(), m)
	if err != nil {
		s.overtimeFail(w, "overtime month", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) patchOvertime(w http.ResponseWriter, r *http.Request) {
	id, ok := entryID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	text, err := s.overtime.Edit(r.Context(), id, req.Text)
	if err != nil {
		s.overtimeFail(w, "overtime edit", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

func (s *Server) deleteOvertime(w http.ResponseWriter, r *http.Request) {
	id, ok := entryID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	if err := s.overtime.Delete(r.Context(), id); err != nil {
		s.overtimeFail(w, "overtime delete", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// FocusReport is the body of POST /v1/agent/focus: a focus session that
// started, or (EndedAt set) one that ended.
type FocusReport struct {
	ClientID  string     `json:"client_id"`
	StartedAt time.Time  `json:"started_at"`
	Minutes   int        `json:"minutes"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Completed bool       `json:"completed"`
}

func (s *Server) postFocus(w http.ResponseWriter, r *http.Request) {
	var req FocusReport
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.focus(r.Context(), req); err != nil {
		s.overtimeFail(w, "focus report", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Pet serves the watering game to the laptop (Fase 12f).
type Pet interface {
	// State is the "pet" part of GET /v1/agent/state.
	State(ctx context.Context) (any, error)
	// Water waters Tunas (a resend with the same client id is a no-op). A game
	// that is off is ErrPetOff.
	Water(ctx context.Context, clientID string) (any, error)
}

// ErrPetOff means the watering game is switched off (409).
var ErrPetOff = errors.New("pet game off")

var reClientUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (s *Server) postPetWater(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID string `json:"client_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !reClientUUID.MatchString(req.ClientID) {
		writeError(w, http.StatusBadRequest, "client_id harus UUID")
		return
	}
	res, err := s.pet.Water(r.Context(), req.ClientID)
	switch {
	case errors.Is(err, ErrPetOff):
		writeError(w, http.StatusConflict, "permainan mati")
	case err != nil:
		s.log.Error("pet water failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
	default:
		writeJSON(w, http.StatusOK, res)
	}
}
