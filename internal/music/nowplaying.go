package music

import (
	"fmt"
	"strings"
	"time"
)

// NowPlaying is the song as the card and /np show it: kept in memory, never logged, never stored.
type NowPlaying struct {
	Title, Artist string
	URI, Cover    string // the track and its small cover; memory only
	Position, Dur time.Duration
	Paused        bool
	At            time.Time // when Position was read
}

// Format is "Judul - Artis  [=====-----] 1:23/3:45" and "(jeda)" while paused.
func (n NowPlaying) Format(now time.Time) string {
	pos := n.Position
	if !n.Paused && !n.At.IsZero() {
		pos += now.Sub(n.At)
	}
	pos = min(max(pos, 0), n.Dur)
	const w = 12
	filled := 0
	if n.Dur > 0 {
		filled = int(float64(w) * float64(pos) / float64(n.Dur))
	}
	bar := strings.Repeat("=", filled) + strings.Repeat("-", w-filled)
	s := fmt.Sprintf("%s · %s  [%s] %s/%s", n.Title, n.Artist, bar, clock(pos), clock(n.Dur))
	if n.Paused {
		s += " (jeda)"
	}
	return s
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
