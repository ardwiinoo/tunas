package music

import (
	"context"
	"time"
)

// SlashNames are the commands of the chat box that the watcher answers: all of them say what plays now. There is
// nothing to control: Tunas only shows what plays (Fase 22i). The names must not clash with another command.
var SlashNames = []string{"np", "nowplaying", "musik", "music"}

// IsSlash says that name is one of SlashNames.
func IsSlash(name string) bool {
	for _, n := range SlashNames {
		if n == name {
			return true
		}
	}
	return false
}

// Slash answers "/np" and the other names with the song that plays, or why there is none.
func (s *Service) Slash(ctx context.Context, name, args string) string {
	if np, ok := s.Now(); ok {
		return np.Format(time.Now())
	}
	switch s.Status().State {
	case Mati:
		return "Musik belum tersambung. Pilih Musik, Masuk Spotify di menu tray."
	case Galat:
		return Message(s.Status().Code)
	}
	return "Belum ada lagu yang diputar."
}
