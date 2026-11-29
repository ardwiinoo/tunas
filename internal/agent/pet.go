package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ardwiinoo/tunas/internal/overtime"
)

// The laptop's side of the watering game (PRD Fase 12f). The server is the
// source of truth for water, XP, streak and stage (it arrives in the state the
// agent already fetches); the laptop shows it, asks for a drink when Tunas is
// thirsty, and sends the waterings (kept in a queue until the server has them).

// PetState is the "pet" part of GET /v1/agent/state.
type PetState struct {
	On              bool   `json:"on"`
	Stage           int    `json:"stage"`
	StageName       string `json:"stage_name"`
	XP              int    `json:"xp"`
	NextXP          int    `json:"next_xp"`
	Water           int    `json:"water"`
	Thirsty         bool   `json:"thirsty"`
	Streak          int    `json:"streak"`
	BestStreak      int    `json:"best_streak"`
	TotalWaterings  int    `json:"total_waterings"`
	ThirstBelow     int    `json:"thirst_below"`
	ThirstMaxPerDay int    `json:"thirst_max_per_day"`
}

// Rules of the thirst bubble.
const (
	kindAskHaus   = "haus"
	kvHaus        = "pet.haus"
	hausGap       = 45 * time.Minute // between two thirst bubbles
	waterTrust    = 10 * time.Minute // a stale "thirsty" from the server is ignored this long after a watering
	linesHaus     = "haus"
	linesLevelUp  = "naik"
	defaultHaus   = "Tunas haus..."
	defaultLevel  = "Tunas naik tahap: {name}!"
	defaultThirst = 3
)

type petState struct {
	mu        sync.Mutex
	st        PetState
	known     bool
	wateredAt time.Time // the last watering made on this laptop
	lines     map[string][]string
	picker    LinePicker
	levelPick LinePicker
	loaded    bool
	Day       string    `json:"day"`
	N         int       `json:"n"`       // thirst bubbles shown today
	LastAt    time.Time `json:"last_at"` // the last one
}

// SetPetLines gives the sentences of the thirst bubble and the level-up
// (modes/haus.yaml); "{name}" in a level-up line is the stage.
func (a *Agent) SetPetLines(lines map[string][]string) {
	a.pet.mu.Lock()
	a.pet.lines = lines
	a.pet.mu.Unlock()
}

// setPet applies the server's state.
func (a *Agent) setPet(s *PetState) {
	if s == nil {
		return
	}
	p := &a.pet
	p.mu.Lock()
	st := *s
	if st.Thirsty && !p.wateredAt.IsZero() && a.Now().Sub(p.wateredAt) < waterTrust {
		st.Thirsty, st.Water = false, 100 // we just watered; the server may not have it yet
	}
	p.st, p.known = st, true
	on := st.On
	stage := st.Stage
	streak := st.Streak
	p.mu.Unlock()
	if on {
		a.noteStreak(streak)
	}
	if a.OnPet != nil {
		a.OnPet(on, stage)
	}
}

// PetOn reports whether the watering game is on.
func (a *Agent) PetOn() bool {
	a.pet.mu.Lock()
	defer a.pet.mu.Unlock()
	return a.pet.known && a.pet.st.On
}

// PetThirsty reports whether Tunas needs water (the game is on).
func (a *Agent) PetThirsty() bool {
	a.pet.mu.Lock()
	defer a.pet.mu.Unlock()
	return a.pet.known && a.pet.st.On && a.pet.st.Thirsty
}

// PetOffError is returned when the game is off.
var ErrPetOff = errors.New("permainan Tunas tumbuh mati; nyalakan dengan /tunas game on")

// PetWaterReport is the body of POST /v1/agent/pet/water.
type PetWaterReport struct {
	ClientID string `json:"client_id"`
}

// PostPetWater tells the server about a watering (idempotent on ClientID).
func (c *Client) PostPetWater(ctx context.Context, r PetWaterReport) error {
	return c.do(ctx, http.MethodPost, "/v1/agent/pet/water", r, nil)
}

// PetAPI is the part of the client the watering queue needs.
type PetAPI interface {
	PostPetWater(ctx context.Context, r PetWaterReport) error
}

// QueuePetWater keeps a watering until the server has it.
func (b *Buffer) QueuePetWater(ctx context.Context, clientID string, at time.Time) error {
	_, err := b.db.ExecContext(ctx, `insert or ignore into pet_queue(client_id, at) values(?, ?)`, clientID, at.Unix())
	return err
}

// PendingPetWater lists the queued waterings, oldest first.
func (b *Buffer) PendingPetWater(ctx context.Context) ([]string, error) {
	rows, err := b.db.QueryContext(ctx, `select client_id from pet_queue order by at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DonePetWater removes a watering the server confirmed (or refused for good).
func (b *Buffer) DonePetWater(ctx context.Context, clientID string) error {
	_, err := b.db.ExecContext(ctx, `delete from pet_queue where client_id = ?`, clientID)
	return err
}

func (a *Agent) sendPetWater(ctx context.Context, id string) error {
	api, ok := a.API.(PetAPI)
	if !ok {
		return errors.New("pet not supported by this API")
	}
	err := api.PostPetWater(ctx, PetWaterReport{ClientID: id})
	var se *StatusError
	if errors.As(err, &se) && (se.Code == http.StatusBadRequest || se.Code == http.StatusConflict) {
		a.Log.Info("watering dropped by the server", "code", se.Code) // a 409: the game is off, it will never be accepted
		err = nil
	}
	if err != nil {
		return err
	}
	if err := a.Buf.DonePetWater(ctx, id); err != nil {
		return err
	}
	a.queueChanged(ctx)
	return nil
}

func (a *Agent) flushPet(ctx context.Context) (int, error) {
	ids, err := a.Buf.PendingPetWater(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if err := a.sendPetWater(ctx, id); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (a *Agent) queuedPet(ctx context.Context) int {
	ids, err := a.Buf.PendingPetWater(ctx)
	if err != nil {
		return 0
	}
	return len(ids)
}

// Water waters Tunas: it is kept in the queue (so it survives being offline),
// sent as soon as the server can be reached, and shown at once. It fails only
// when the game is off.
func (a *Agent) Water(ctx context.Context) error {
	a.init()
	p := &a.pet
	now := a.Now()
	p.mu.Lock()
	if !p.known || !p.st.On {
		p.mu.Unlock()
		return ErrPetOff
	}
	p.wateredAt = now
	p.st.Thirsty, p.st.Water = false, 100
	on, stage := p.st.On, p.st.Stage
	p.mu.Unlock()
	if a.Buf != nil {
		id := newClientID()
		if err := a.Buf.QueuePetWater(ctx, id, now); err != nil {
			return err
		}
		a.queueChanged(ctx)
		a.kickWorklog() // the resend loop sends it
	}
	if a.OnPet != nil {
		a.OnPet(on, stage)
	}
	if a.OnWater != nil {
		a.OnWater()
	}
	return nil
}

func (a *Agent) loadHaus(ctx context.Context) {
	p := &a.pet
	if p.loaded || a.Buf == nil {
		return
	}
	p.loaded = true
	if v, err := a.Buf.GetKV(ctx, kvHaus); err == nil && v != "" {
		var s struct {
			Day    string    `json:"day"`
			N      int       `json:"n"`
			LastAt time.Time `json:"last_at"`
		}
		if json.Unmarshal([]byte(v), &s) == nil {
			p.Day, p.N, p.LastAt = s.Day, s.N, s.LastAt
		}
	}
}

func (a *Agent) saveHaus(ctx context.Context) {
	if a.Buf == nil {
		return
	}
	b, _ := json.Marshal(struct {
		Day    string    `json:"day"`
		N      int       `json:"n"`
		LastAt time.Time `json:"last_at"`
	}{a.pet.Day, a.pet.N, a.pet.LastAt})
	if err := a.Buf.SetKV(ctx, kvHaus, string(b)); err != nil {
		a.Log.Debug("thirst bubble count not saved", "err", err)
	}
}

// stepPet feeds one sample: when Tunas is thirsty it asks for a drink, through
// the ambient gate: only in working hours on a working day, never during
// do-not-disturb, quiet hours or a focus session, at most thirst_max_per_day
// times and 45 minutes apart. The bubble takes no focus and no input; ignored,
// Tunas simply waits.
func (a *Agent) stepPet(ctx context.Context, now time.Time, idle bool) {
	p := &a.pet
	if idle {
		return
	}
	a.ovt.mu.Lock()
	ov, ovKnown := a.ovt.st, a.ovt.known
	a.ovt.mu.Unlock()
	if !ovKnown || !ov.Workday {
		return
	}
	start, err1 := overtime.ParseHM(ov.WorkStart)
	end, err2 := overtime.ParseHM(ov.WorkEnd)
	minute := now.Hour()*60 + now.Minute()
	if err1 != nil || err2 != nil || minute < start || minute >= end {
		return
	}
	p.mu.Lock()
	if !p.known || !p.st.On || !p.st.Thirsty {
		p.mu.Unlock()
		return
	}
	a.loadHaus(ctx)
	day := now.Format(time.DateOnly)
	if p.Day != day {
		p.Day, p.N = day, 0
	}
	limit := p.st.ThirstMaxPerDay
	if limit <= 0 {
		limit = defaultThirst
	}
	if p.N >= limit || (!p.LastAt.IsZero() && now.Sub(p.LastAt) < hausGap) || !a.AmbientTake(ctx, "haus", now) {
		p.mu.Unlock()
		return
	}
	p.N++
	p.LastAt = now
	a.saveHaus(ctx)
	text := p.picker.Pick(p.lines[linesHaus], defaultHaus)
	p.mu.Unlock()
	if a.OnAsk != nil {
		a.Log.Info("thirst bubble")
		a.OnAsk(ChoiceAsk{Kind: kindAskHaus, Text: text, Form: "haus", Choices: []Choice{
			{Key: 's', Label: "Siram", ID: "water", Default: true},
			{Key: 'n', Label: "Nanti", ID: "later"},
		}})
	}
}

// petLevelUp is the event pet.level_up from the server: a new stage.
func (a *Agent) petLevelUp(payload []byte) {
	var e struct {
		Stage int    `json:"stage"`
		Name  string `json:"name"`
	}
	if json.Unmarshal(payload, &e) != nil || e.Name == "" {
		return
	}
	p := &a.pet
	p.mu.Lock()
	if p.known {
		p.st.Stage, p.st.StageName = e.Stage, e.Name
	}
	text := strings.ReplaceAll(p.levelPick.Pick(p.lines[linesLevelUp], defaultLevel), "{name}", e.Name)
	on := p.known && p.st.On
	p.mu.Unlock()
	if !on {
		return
	}
	a.cheer()
	if a.OnPet != nil {
		a.OnPet(true, e.Stage)
	}
	if a.OnPetLevelUp != nil {
		a.OnPetLevelUp(text)
	}
}
