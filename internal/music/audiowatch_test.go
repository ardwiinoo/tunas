package music

import (
	"strings"
	"testing"
	"time"
)

type fakeAudio struct {
	peak     float32
	vol      float32
	muted    bool
	other    bool // a session of another program exists and must stay as it is
	repaired map[uint32]bool
	reads    int
	readPids []map[uint32]bool
}

func (f *fakeAudio) Read(pids map[uint32]bool) ([]AudioSession, error) {
	f.reads++
	f.readPids = append(f.readPids, pids)
	return []AudioSession{{PID: 10, Peak: f.peak, Volume: f.vol, Muted: f.muted}}, nil
}

func (f *fakeAudio) Repair(pids map[uint32]bool) (int, error) {
	if f.repaired == nil {
		f.repaired = map[uint32]bool{}
	}
	for p := range pids {
		f.repaired[p] = true
	}
	f.muted, f.vol = false, 1
	return 1, nil
}

type watchRig struct {
	w      *AudioWatch
	f      *fakeAudio
	now    time.Time
	said   []string
	logs   []string
	resume int
}

func newRig(f *fakeAudio) *watchRig {
	r := &watchRig{f: f, now: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)}
	r.w = &AudioWatch{Sess: f, Pids: func() map[uint32]bool { return map[uint32]bool{10: true, 11: true} }}
	return r
}

func (r *watchRig) tick(playing bool) {
	r.w.Tick(r.now, playing, AudioActions{Resume: func() { r.resume++ }, Say: func(s string) { r.said = append(r.said, s) }, Log: func(s string) { r.logs = append(r.logs, s) }})
}

func (r *watchRig) run(d time.Duration, playing bool) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(time.Second)
		r.tick(playing)
	}
}

func TestAudioWatchSoundThatStartsAfterSilenceIsOut(t *testing.T) {
	f := &fakeAudio{vol: 1}
	r := newRig(f)
	r.run(3*time.Second, true)
	if r.w.State() == AudioSilent {
		t.Fatal("silent after 3 s")
	}
	f.peak = 0.2
	r.run(2*time.Second, true)
	if r.w.State() != AudioOut || AudioLine(AudioOut) != "audio: keluar" {
		t.Fatalf("state %v", r.w.State())
	}
	if len(r.said) != 0 || r.resume != 0 {
		t.Fatal("something was done while sound came out")
	}
}

func TestAudioWatchSilentForLessThanFiveSecondsIsNotSilent(t *testing.T) {
	f := &fakeAudio{vol: 1}
	r := newRig(f)
	r.run(4*time.Second, true)
	f.peak = 0.5
	r.run(10*time.Second, true)
	if r.w.State() != AudioOut || r.resume != 0 || len(r.said) != 0 {
		t.Fatalf("state %v resume %d said %v", r.w.State(), r.resume, r.said)
	}
}

func TestAudioWatchRepairsAMutedSessionOnlyForTheJobAndOnlyOnce(t *testing.T) {
	f := &fakeAudio{vol: 1, muted: true}
	r := newRig(f)
	r.run(6*time.Second, true) // silent at 5 s: the repair comes then (within 10 s)
	if len(f.repaired) != 2 || !f.repaired[10] || !f.repaired[11] {
		t.Fatalf("repaired %v: only the pids of the Job", f.repaired)
	}
	if f.repaired[99] {
		t.Fatal("another program was repaired")
	}
	if len(r.logs) != 2 || !strings.HasPrefix(r.logs[0], "audio silent: processes=2 sessions=1 peak=0.000") || r.logs[1] != "audio session repaired" {
		t.Fatalf("logs %v", r.logs)
	}
	for _, pids := range f.readPids {
		if len(pids) != 2 || pids[99] {
			t.Fatalf("the watch asked about %v", pids)
		}
	}
}

func TestAudioWatchQuietSessionVolumeIsRepairedToo(t *testing.T) {
	f := &fakeAudio{vol: 0.3}
	r := newRig(f)
	r.run(6*time.Second, true)
	if !f.repaired[10] {
		t.Fatal("a quiet session was left")
	}
}

func TestAudioWatchStepsAtMostOncePerMinuteAndEndsWithTheMessage(t *testing.T) {
	f := &fakeAudio{vol: 1} // not muted, still silent: the AudioContext is the suspect
	r := newRig(f)
	r.run(40*time.Second, true)
	if r.resume != 1 || len(r.said) != 0 {
		t.Fatalf("after 40 s: resume %d said %v (one step, then wait a minute)", r.resume, r.said)
	}
	r.run(40*time.Second, true) // the second step is due a minute after the first
	if len(r.said) != 1 || r.said[0] != SilentMessage {
		t.Fatalf("said %v", r.said)
	}
	if !r.w.GaveUp() || r.w.State() != AudioSilent || AudioLine(AudioSilent) != "audio: senyap" {
		t.Fatal("the card needs the silent state and the reconnect button")
	}
	r.run(10*time.Minute, true) // no loop without end: the message is said once
	if len(r.said) != 1 || r.resume != 1 {
		t.Fatalf("repeated: said %d resume %d", len(r.said), r.resume)
	}
}

func TestAudioWatchDoesNothingWhenNotPlaying(t *testing.T) {
	f := &fakeAudio{vol: 1, muted: true}
	r := newRig(f)
	r.run(30*time.Second, false) // paused, closed, or taken over by another device
	if f.reads != 0 || len(f.repaired) != 0 || r.resume != 0 || len(r.said) != 0 || r.w.State() != AudioUnknown {
		t.Fatalf("reads %d repaired %v resume %d", f.reads, f.repaired, r.resume)
	}
	// a pause in the middle of a silence ends the episode
	r.run(4*time.Second, true)
	r.run(3*time.Second, false)
	r.run(3*time.Second, true)
	if r.w.State() == AudioSilent {
		t.Fatal("the silence was counted across a pause")
	}
}

// Without a known process (no Job) nothing can be heard about the player: that is no verdict, not "Senyap"
// (the owner heard the music while the card said Senyap).
func TestNoProcessesIsNoVerdict(t *testing.T) {
	f := &fakeAudio{vol: 1}
	r := newRig(f)
	r.w.Pids = func() map[uint32]bool { return map[uint32]bool{} }
	r.run(30*time.Second, true)
	if r.w.State() != AudioUnknown || len(r.logs) != 0 || f.reads != 0 {
		t.Fatalf("state %v logs %v reads %d", r.w.State(), r.logs, f.reads)
	}
}
