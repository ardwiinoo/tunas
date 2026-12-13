package agent

import "time"

// The tray switches of the music card (Fase 22d) stay on this laptop, over the settings of
// config.yaml: a value is "on", "off", or "" (follow music.announce / music.artwork).
const (
	kvMusicAnnounce = "music.announce"
	kvMusicArtwork  = "music.artwork"
)

// MusicPref reads a switch: "announce" or "artwork".
func (a *Agent) MusicPref(name string) string {
	switch name {
	case "announce":
		return a.kvGet(kvMusicAnnounce)
	case "artwork":
		return a.kvGet(kvMusicArtwork)
	}
	return ""
}

// SetMusicPref saves a switch ("on" or "off").
func (a *Agent) SetMusicPref(name, v string) {
	switch name {
	case "announce":
		a.kvSet(kvMusicAnnounce, v)
	case "artwork":
		a.kvSet(kvMusicArtwork, v)
	}
}

// MusicMayAnnounce says whether the automatic now-playing card may show at now: no
// do-not-disturb (the owner's, a full screen or presentation, a locked screen or a listed app) and
// no focus session. It reads local state only; the same rule as the daily joke (Fase 16).
func (a *Agent) MusicMayAnnounce(now time.Time) bool {
	return a.DNDReason(now) == "" && !a.FocusRunning(now)
}
