package overlay

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// FrameLog keeps the time of the last frames of the music card, so that /status can say how the card
// feels ("kartu: p95 N ms") and a slow frame is logged with its duration and the part that was slow
// (Fase 22f). It holds numbers and part names only: never a title, an artist or what was typed.
// Adding a frame allocates nothing.
type FrameLog struct {
	mu   sync.Mutex
	ring [frameKeep]time.Duration
	n    int // frames seen since the card opened
	// OnSlow is called outside the lock for a frame over SlowFrame, with the part and its milliseconds.
	OnSlow func(part string, ms int)
}

const (
	frameKeep = 128
	// SlowFrame is the frame time over which a line is logged: two frames at 60 Hz.
	SlowFrame = 32 * time.Millisecond
)

// MusicFrames is the log of the music card.
var MusicFrames FrameLog

// Add records one frame: d is the whole time, part is the slowest part's name ("draw" or "present").
func (f *FrameLog) Add(part string, d time.Duration) {
	f.mu.Lock()
	f.ring[f.n%frameKeep] = d
	f.n++
	slow := f.OnSlow
	f.mu.Unlock()
	if slow != nil && d > SlowFrame {
		slow(part, int(d/time.Millisecond))
	}
}

// Reset forgets the frames (the card was opened again).
func (f *FrameLog) Reset() {
	f.mu.Lock()
	f.n = 0
	f.mu.Unlock()
}

// P95 is the 95th percentile of the kept frames and how many frames it is made of.
func (f *FrameLog) P95() (time.Duration, int) {
	f.mu.Lock()
	n := min(f.n, frameKeep)
	var tmp [frameKeep]time.Duration
	copy(tmp[:n], f.ring[:n])
	f.mu.Unlock()
	if n == 0 {
		return 0, 0
	}
	s := tmp[:n]
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[min(n-1, (n*95+99)/100-1)], n
}

// StatusText is the line of /status; empty when the card was never opened.
func (f *FrameLog) StatusText() string {
	p, n := f.P95()
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("kartu: p95 %d ms (%d bingkai)", p/time.Millisecond, n)
}
