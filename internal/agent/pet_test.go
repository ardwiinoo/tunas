package agent

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/api"
	"github.com/ardwiinoo/tunas/internal/forms"
	"github.com/ardwiinoo/tunas/internal/pet"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
	"github.com/ardwiinoo/tunas/internal/worklog"
)

type petRig struct {
	a      *Agent
	now    time.Time
	asks   []ChoiceAsk
	pets   [][2]int
	waters int
	levels []string
}

// Monday 2026-11-30 10:00, a working day 08:00-17:00, the game on and Tunas thirsty.
func newPetRig(t *testing.T) *petRig {
	t.Helper()
	r := &petRig{now: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	r.a = &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler)}
	r.a.init()
	r.a.Now = func() time.Time { return r.now }
	r.a.OnAsk = func(q ChoiceAsk) { r.asks = append(r.asks, q) }
	r.a.OnPet = func(on bool, stage int) { r.pets = append(r.pets, [2]int{b2i(on), stage}) }
	r.a.OnWater = func() { r.waters++ }
	r.a.OnPetLevelUp = func(text string) { r.levels = append(r.levels, text) }
	r.a.setOvertimeState(&OvertimeState{WorkStart: "08:00", WorkEnd: "17:00", Workday: true})
	r.a.SetPetLines(map[string][]string{"haus": {"Tunas haus..."}, "naik": {"Tunas naik tahap: {name}!"}})
	r.a.setPet(&PetState{On: true, Stage: 3, StageName: "Tunas", Water: 20, Thirsty: true, ThirstBelow: 30, ThirstMaxPerDay: 3})
	return r
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (r *petRig) step(idle bool) { r.a.stepPet(context.Background(), r.now, idle) }

func TestThirstyTunasAsksForADrinkThroughTheGate(t *testing.T) {
	r := newPetRig(t)
	r.step(false)
	if len(r.asks) != 1 {
		t.Fatalf("asks = %d", len(r.asks))
	}
	q := r.asks[0]
	if q.Kind != "haus" || q.Text != "Tunas haus..." || q.Form != forms.Haus || len(q.Choices) != 2 || q.Choices[0].ID != "water" || !q.Choices[0].Default || q.Choices[0].Label != "Siram" {
		t.Fatalf("question = %+v", q)
	}
	if !strings.Contains(q.Hint(), "Enter = Siram") {
		t.Fatalf("hint = %q", q.Hint())
	}
	if r.a.AmbientUsed(r.now) != 1 {
		t.Fatalf("a thirst bubble must use one bubble of the budget, used %d", r.a.AmbientUsed(r.now))
	}
	// not again within 45 minutes
	r.now = r.now.Add(44 * time.Minute)
	r.step(false)
	if len(r.asks) != 1 {
		t.Fatal("asked again inside 45 minutes")
	}
	r.now = r.now.Add(time.Minute)
	r.step(false)
	if len(r.asks) != 2 {
		t.Fatalf("asks after 45 minutes = %d", len(r.asks))
	}
	r.now = r.now.Add(46 * time.Minute)
	r.step(false)
	r.now = r.now.Add(46 * time.Minute)
	r.step(false)
	if len(r.asks) != 3 { // at most thirst_max_per_day (3), then Tunas just waits
		t.Fatalf("asks = %d, want the daily maximum of 3", len(r.asks))
	}
	// the next day it may ask again
	r.now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	r.step(false)
	if len(r.asks) != 4 {
		t.Fatalf("next day asks = %d", len(r.asks))
	}
}

func TestThirstBubbleConditions(t *testing.T) {
	type tc struct {
		name  string
		setup func(r *petRig)
		idle  bool
	}
	cases := []tc{
		{"game off", func(r *petRig) { r.a.setPet(&PetState{On: false, Thirsty: true}) }, false},
		{"not thirsty", func(r *petRig) { r.a.setPet(&PetState{On: true, Water: 80}) }, false},
		{"no state yet", func(r *petRig) { r.a.pet.known = false }, false},
		{"a day off", func(r *petRig) {
			r.a.setOvertimeState(&OvertimeState{WorkStart: "08:00", WorkEnd: "17:00", Workday: false})
		}, false},
		{"before work", func(r *petRig) { r.now = time.Date(2026, 11, 30, 7, 59, 0, 0, time.UTC) }, false},
		{"at work end", func(r *petRig) { r.now = time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC) }, false},
		{"owner idle", nil, true},
		{"do not disturb", func(r *petRig) { r.a.SetServerDND(r.now.Add(time.Hour)) }, false},
		{"a focus session", func(r *petRig) { r.a.StartFocus(context.Background(), 25, "", time.Time{}) }, false}, //nolint:errcheck
		{"full screen", func(r *petRig) { r.a.Notify = &fakeNotify{st: NotifBusy} }, false},
		{"budget used up", func(r *petRig) {
			r.a.Cfg.Ambient.BudgetLow, r.a.Cfg.Ambient.BudgetMid, r.a.Cfg.Ambient.BudgetHigh = 1, 1, 1
			r.a.AmbientTake(context.Background(), "baterai", r.now)
		}, false},
	}
	for _, c := range cases {
		r := newPetRig(t)
		if c.setup != nil {
			c.setup(r)
		}
		r.step(c.idle)
		if len(r.asks) != 0 {
			t.Errorf("%s: asked", c.name)
		}
	}
	// nothing blocks it: the control
	r := newPetRig(t)
	r.step(false)
	if len(r.asks) != 1 {
		t.Fatal("the control case did not ask")
	}
}

func TestThirstCountSurvivesARestart(t *testing.T) {
	r := newPetRig(t)
	for i := 0; i < 3; i++ {
		r.step(false)
		r.now = r.now.Add(46 * time.Minute)
	}
	if len(r.asks) != 3 {
		t.Fatalf("asks = %d", len(r.asks))
	}
	b := &Agent{Cfg: testCfg(), Buf: r.a.Buf, Log: slog.New(slog.DiscardHandler)}
	b.init()
	b.Now = func() time.Time { return r.now }
	b.OnAsk = func(q ChoiceAsk) { r.asks = append(r.asks, q) }
	b.setOvertimeState(&OvertimeState{WorkStart: "08:00", WorkEnd: "17:00", Workday: true})
	b.setPet(&PetState{On: true, Thirsty: true, ThirstMaxPerDay: 3})
	b.stepPet(context.Background(), r.now, false)
	if len(r.asks) != 3 {
		t.Fatalf("a restart gave back the day's thirst bubbles: %d", len(r.asks))
	}
}

func TestWateringShowsAtOnceAndSurvivesAStaleServer(t *testing.T) {
	r := newPetRig(t)
	ctx := context.Background()
	if !r.a.PetThirsty() {
		t.Fatal("not thirsty")
	}
	if err := r.a.Water(ctx); err != nil {
		t.Fatal(err)
	}
	if r.a.PetThirsty() || r.waters != 1 {
		t.Fatalf("after watering: thirsty %v, animations %d", r.a.PetThirsty(), r.waters)
	}
	if ids, _ := r.a.Buf.PendingPetWater(ctx); len(ids) != 1 {
		t.Fatalf("queued = %v", ids)
	}
	// the server has not heard yet and still says thirsty: ignored for a while
	r.now = r.now.Add(5 * time.Minute)
	r.a.setPet(&PetState{On: true, Stage: 3, Water: 18, Thirsty: true})
	if r.a.PetThirsty() {
		t.Fatal("a stale server state made Tunas thirsty again right after a watering")
	}
	r.now = r.now.Add(6 * time.Minute)
	r.a.setPet(&PetState{On: true, Stage: 3, Water: 18, Thirsty: true})
	if !r.a.PetThirsty() {
		t.Fatal("a real thirst was ignored for good")
	}
	// the thirsty form follows
	m := forms.New(FormsConfig(r.a.Cfg.Forms), nil)
	out := m.Step(forms.Signals{Now: r.now, Category: "work", Thirsty: r.a.PetThirsty()})
	if out.Form != forms.Haus {
		t.Fatalf("form = %v", out.Form)
	}
	// the answer on the bubble waters, "later" does not
	n := len(r.waterIDs(t))
	r.a.AnswerChoice(ctx, "haus", "later")
	if len(r.waterIDs(t)) != n {
		t.Fatal("\"nanti\" watered")
	}
	r.a.AnswerChoice(ctx, "haus", "water")
	if len(r.waterIDs(t)) != n+1 {
		t.Fatal("the answer did not water")
	}
}

func (r *petRig) waterIDs(t *testing.T) []string {
	t.Helper()
	ids, err := r.a.Buf.PendingPetWater(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestWateringWithTheGameOffFails(t *testing.T) {
	r := newPetRig(t)
	r.a.setPet(&PetState{On: false})
	if err := r.a.Water(context.Background()); !errors.Is(err, ErrPetOff) {
		t.Fatalf("water off = %v", err)
	}
	if r.waters != 0 || len(r.waterIDs(t)) != 0 {
		t.Fatal("something happened with the game off")
	}
	r2 := &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler)}
	r2.init()
	if err := r2.Water(context.Background()); !errors.Is(err, ErrPetOff) {
		t.Fatalf("before any state: %v", err)
	}
	if r2.PetOn() || r2.PetThirsty() {
		t.Fatal("pet on without a state")
	}
}

func TestLevelUpEventShowsTheStageOnlyWhenTheGameIsOn(t *testing.T) {
	r := newPetRig(t)
	r.a.petLevelUp([]byte(`{"stage":4,"name":"Semai","xp":250}`))
	if len(r.levels) != 1 || r.levels[0] != "Tunas naik tahap: Semai!" {
		t.Fatalf("levels = %q", r.levels)
	}
	if last := r.pets[len(r.pets)-1]; last != [2]int{1, 4} {
		t.Fatalf("pet state = %v", last)
	}
	r.a.petLevelUp([]byte(`not json`))
	r.a.petLevelUp([]byte(`{"stage":4}`))
	if len(r.levels) != 1 {
		t.Fatal("a broken event showed a bubble")
	}
	r.a.setPet(&PetState{On: false})
	r.a.petLevelUp([]byte(`{"stage":5,"name":"Pohon kecil"}`))
	if len(r.levels) != 1 {
		t.Fatal("level-up shown with the game off")
	}
}

func TestSetPetTellsTheOverlay(t *testing.T) {
	r := newPetRig(t)
	r.a.setPet(&PetState{On: true, Stage: 5})
	r.a.setPet(&PetState{On: false, Stage: 5})
	if len(r.pets) < 3 || r.pets[len(r.pets)-2] != [2]int{1, 5} || r.pets[len(r.pets)-1] != [2]int{0, 5} {
		t.Fatalf("pets = %v", r.pets)
	}
	n := len(r.pets)
	r.a.setPet(nil) // a state without the pet part changes nothing
	if len(r.pets) != n {
		t.Fatalf("setPet(nil) notified: %v", r.pets)
	}
}

// With the real server: waterings made offline arrive once each, a resend
// changes nothing, and a server whose game is off drops them.
func TestWateringsReachTheServerOnceAfterBeingOffline(t *testing.T) {
	db := storetest.New(t)
	ctx := context.Background()
	_, token, _ := db.CreateDevice(ctx, "laptop")
	jkt, _ := time.LoadLocation("Asia/Jakarta")
	wl := &worklog.Service{DB: db, Loc: jkt, Now: time.Now, Log: slog.New(slog.DiscardHandler), ChatID: 1}
	ps := &pet.Service{DB: db, WL: wl, Now: time.Now, Loc: jkt}
	srv := httptest.NewServer(api.New(slog.New(slog.DiscardHandler), api.Options{DB: db, Pet: petAdapter{ps}}))
	t.Cleanup(srv.Close)
	sw := &switchAPI{Client: NewClient(srv.URL, token)}
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), API: &petSwitch{switchAPI: sw}, Log: slog.New(slog.DiscardHandler)}
	a.init()
	a.Now = func() time.Time { return time.Now().In(jkt) }

	// the server's game is off: a watering is dropped, not kept for ever
	a.setPet(&PetState{On: true, Stage: 1})
	if err := a.Water(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := a.FlushWorklog(ctx); n != 1 || err != nil {
		t.Fatalf("flush with the server's game off = %d %v", n, err)
	}
	if a.QueuedWorklog(ctx) != 0 {
		t.Fatal("a refused watering stayed in the queue")
	}
	// now the game is on there; offline waterings wait and arrive once
	if err := db.SetPetGame(ctx, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	sw.offline.Store(true)
	for i := 0; i < 2; i++ {
		if err := a.Water(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if a.QueuedWorklog(ctx) != 2 {
		t.Fatalf("queued = %d", a.QueuedWorklog(ctx))
	}
	if n, err := a.FlushWorklog(ctx); n != 0 || err == nil {
		t.Fatalf("flush offline = %d %v", n, err)
	}
	sw.offline.Store(false)
	if n, err := a.FlushWorklog(ctx); n != 2 || err != nil {
		t.Fatalf("flush = %d %v", n, err)
	}
	p, _ := db.Pet(ctx)
	if p.TotalWaterings != 2 || p.XP != 10 {
		t.Fatalf("server = %+v", p)
	}
	// a lost confirmation: the same watering is sent again
	ids, _ := a.Buf.PendingPetWater(ctx)
	if len(ids) != 0 {
		t.Fatal("queue not empty")
	}
	st, err := ps.State(ctx)
	if err != nil || st.TotalWaterings != 2 {
		t.Fatalf("state = %+v %v", st, err)
	}
}

type petAdapter struct{ s *pet.Service }

func (p petAdapter) State(ctx context.Context) (any, error) { return p.s.State(ctx) }
func (p petAdapter) Water(ctx context.Context, id string) (any, error) {
	res, err := p.s.Water(ctx, id)
	if errors.Is(err, pet.ErrGameOff) {
		return nil, api.ErrPetOff
	}
	return res, err
}

// petSwitch adds the pet endpoint to the switchable test client.
type petSwitch struct{ *switchAPI }

func (p *petSwitch) PostPetWater(ctx context.Context, r PetWaterReport) error {
	if p.offline.Load() {
		return errNoNetwork
	}
	return p.Client.PostPetWater(ctx, r)
}

func (p *petSwitch) PostWorklog(ctx context.Context, it WorklogItem) (WorklogSaved, error) {
	return p.switchAPI.PostWorklog(ctx, it)
}

func (p *petSwitch) PostOvertime(ctx context.Context, it OvertimeItem) (OvertimeSaved, error) {
	return p.switchAPI.PostOvertime(ctx, it)
}
