package music

import (
	"fmt"
	"sync"
	"time"
)

// AudioWatch notices a player that "plays" without any sound and repairs it step by step (Fase 22g, A).
// It only reads the sessions of the processes of the player's Job, and only while Tunas is the active
// device and plays. It never changes the master volume, the output device or another program.

// AudioState is what the watch knows of the sound.
type AudioState int

// The states of the sound.
const (
	AudioUnknown AudioState = iota // not playing, or nothing read yet: no warning
	AudioOut                       // a peak above zero: sound comes out
	AudioSilent                    // playing, and no peak for SilentAfter
)

const (
	// SilentAfter is how long the peak must stay at zero, while the song plays, before it is "Senyap".
	SilentAfter = 5 * time.Second
	// FixEvery is the least time between two repairs.
	FixEvery = 60 * time.Second
)

// SilentMessage is the line for the owner when the repairs did not bring the sound back.
const SilentMessage = "Tidak ada suara dari pemutar. Periksa perangkat keluaran dan mixer volume Windows."

// AudioActions are what the watch may do; every one is optional.
type AudioActions struct {
	Resume func()             // ask the page to resume its audio (activateElement)
	Say    func(string)       // one line for the owner
	Log    func(event string) // an event name only: never a title
}

// AudioWatch is the watch. Call Tick about once a second.
type AudioWatch struct {
	Sess AudioSessions
	Pids func() map[uint32]bool // the processes of the Job

	mu       sync.Mutex
	state    AudioState
	silentAt time.Time // when the peak was first seen at zero
	lastFix  time.Time
	triedA   bool // the session of the player was set right once in this silence
	triedB   bool
	said     bool
	failed   bool // the repairs are used up: the card offers "Sambungkan ulang"
}

// State is the sound state for the card and /status.
func (w *AudioWatch) State() AudioState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state
}

// GaveUp says that the repairs did not help and the owner has to act.
func (w *AudioWatch) GaveUp() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failed
}

// Reset forgets the episode (the host was closed or started again).
func (w *AudioWatch) Reset() {
	w.mu.Lock()
	w.state, w.silentAt, w.triedA, w.triedB, w.said, w.failed = AudioUnknown, time.Time{}, false, false, false, false
	w.mu.Unlock()
}

// Tick looks at the sound. playing must be true only when Tunas is the active device and a song plays
// (not paused, not taken over by another device): otherwise nothing is read and nothing is done.
func (w *AudioWatch) Tick(now time.Time, playing bool, act AudioActions) {
	if !playing || w.Sess == nil {
		w.Reset()
		return
	}
	pids := w.Pids()
	if len(pids) == 0 {
		return // no process of the player is known (no Job): nothing can be heard about, so no verdict
	}
	ss, err := w.Sess.Read(pids)
	if err != nil {
		return // cannot read: no verdict
	}
	var peak float32
	low, muted := false, false
	minVol := float32(1)
	for _, s := range ss {
		peak = max(peak, s.Peak)
		minVol = min(minVol, s.Volume)
		muted = muted || s.Muted
		if s.Muted || s.Volume < 1 {
			low = true
		}
	}
	w.mu.Lock()
	was := w.state
	w.mu.Unlock()
	todo := w.decide(now, peak, low, pids, act)
	w.mu.Lock()
	entered := w.state == AudioSilent && was != AudioSilent
	w.mu.Unlock()
	if entered && act.Log != nil { // numbers only: this is the evidence of what the mixer showed
		act.Log(fmt.Sprintf("audio silent: processes=%d sessions=%d peak=%.3f volume_min=%.2f muted=%v", len(pids), len(ss), peak, minVol, muted))
	}
	for _, f := range todo { // the actions run outside the lock: a bubble or the page may ask for the state again
		f()
	}
}

// decide updates the state under the lock and returns what has to be done once the lock is free.
func (w *AudioWatch) decide(now time.Time, peak float32, low bool, pids map[uint32]bool, act AudioActions) (todo []func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if peak > 0 {
		w.state, w.silentAt, w.triedA, w.triedB, w.said, w.failed = AudioOut, time.Time{}, false, false, false, false
		return nil
	}
	if w.silentAt.IsZero() {
		w.silentAt = now
	}
	if now.Sub(w.silentAt) < SilentAfter {
		return nil
	}
	w.state = AudioSilent
	if !w.lastFix.IsZero() && now.Sub(w.lastFix) < FixEvery {
		return nil // at most one repair a minute
	}
	switch {
	case low && !w.triedA: // a. the session of the player is muted or quiet: set it right, once, only for the player
		w.lastFix, w.triedA = now, true
		sess := w.Sess
		todo = append(todo, func() {
			if n, err := sess.Repair(pids); err == nil && n > 0 && act.Log != nil {
				act.Log("audio session repaired")
			}
		})
	case !w.triedB: // b. the audio of the page may be suspended
		w.lastFix, w.triedB = now, true
		todo = append(todo, func() {
			if act.Resume != nil {
				act.Resume()
			}
			if act.Log != nil {
				act.Log("audio resume sent")
			}
		})
	default: // c. nothing helped: tell the owner once
		w.lastFix, w.failed = now, true
		if !w.said {
			w.said = true
			if act.Say != nil {
				todo = append(todo, func() { act.Say(SilentMessage) })
			}
		}
	}
	return todo
}

// AudioLine is the line of /status.
func AudioLine(s AudioState) string {
	switch s {
	case AudioOut:
		return "audio: keluar"
	case AudioSilent:
		return "audio: senyap"
	}
	return ""
}
