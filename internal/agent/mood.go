package agent

import (
	"sync"
	"time"
)

// moodState holds the moments behind the expressive forms of Fase 14a:
// semangat (a new stage, a streak of 5 days, a finished focus session), kaget
// (a critical battery warning) and ngopi (the break after a finished focus
// session). It is only a clock for the form machine; nothing is saved or sent.
type moodState struct {
	mu         sync.Mutex
	semangatAt time.Time
	kagetAt    time.Time
	coffeeAt   time.Time
	streak     int // the last streak seen from the server (-1 = none yet)
	streakSeen bool
}

// streakStep is the streak multiple that cheers Tunas up.
const streakStep = 5

func (a *Agent) moodTimes() (semangat, kaget, coffee time.Time) {
	m := &a.mood
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.semangatAt, m.kagetAt, m.coffeeAt
}

// cheer makes Tunas semangat now (the form machine shows it for a few seconds).
func (a *Agent) cheer() {
	m := &a.mood
	m.mu.Lock()
	m.semangatAt = a.Now()
	m.mu.Unlock()
}

// startle makes Tunas kaget now.
func (a *Agent) startle() {
	m := &a.mood
	m.mu.Lock()
	m.kagetAt = a.Now()
	m.mu.Unlock()
}

// coffeeBreak starts the break after a finished focus session.
func (a *Agent) coffeeBreak() {
	m := &a.mood
	m.mu.Lock()
	m.coffeeAt = a.Now()
	m.mu.Unlock()
}

// noteStreak cheers Tunas when the streak reaches a new multiple of 5. The
// first state after a start only sets the baseline (no cheer for an old streak).
func (a *Agent) noteStreak(streak int) {
	m := &a.mood
	m.mu.Lock()
	prev, seen := m.streak, m.streakSeen
	m.streak, m.streakSeen = streak, true
	m.mu.Unlock()
	if seen && streak > prev && streak > 0 && streak%streakStep == 0 {
		a.cheer()
	}
}
