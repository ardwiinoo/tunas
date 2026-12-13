package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
	"github.com/ardwiinoo/tunas/internal/music"
	"github.com/ardwiinoo/tunas/internal/overlay"
	"github.com/ardwiinoo/tunas/internal/secret"
)

// musicControl gives the Spotify player to the tray menu (Fase 22). It exists only when
// spotify.client_id is set in the local config; otherwise there is no Musik menu.
type musicControl struct{ s *music.Service }

func newMusic(cfg config.AgentSpotify, say func(string), log *slog.Logger) (*music.Service, overlay.MusicControl) {
	st := secret.Store{Path: filepath.Join(appDir("APPDATA", os.UserConfigDir), "spotify.bin"), P: secret.Default()}
	svc := music.New(music.Config{ClientID: cfg.ClientID, IdleClose: time.Duration(cfg.IdleCloseMin) * time.Minute}, music.NewAuth(cfg.ClientID, st), log)
	svc.Notify = say
	musicStatus = func(ctx context.Context) string { return svc.StatusLine(ctx) }
	return svc, musicControl{svc}
}

// musicStatus is the line the Spotify player adds to /status; nil when there is no player.
var musicStatus func(context.Context) string

func (m musicControl) Playing() bool { return m.s.Playing() }

func (m musicControl) Slash(ctx context.Context, args string) string { return m.s.Command(ctx, args) }

func (m musicControl) Menu() overlay.MusicMenu {
	st := m.s.Status()
	label := map[music.State]string{music.Mati: "Musik: mati", music.Mulai: "Musik: menyambung…", music.Siap: "Musik: siap",
		music.Memutar: "Musik: memutar", music.Jeda: "Musik: jeda", music.Galat: "Musik: bermasalah"}[st.State]
	if st.State == music.Galat && st.NeedLogin {
		label = "Musik: perlu masuk Spotify lagi"
	}
	if st.APICalls > 0 {
		label += " · Spotify: " + itoa(st.APICalls) + " panggilan/jam"
	}
	ready := st.State == music.Siap || st.State == music.Memutar || st.State == music.Jeda
	return overlay.MusicMenu{Show: true, Status: label, Running: st.State != music.Mati, Ready: ready, NeedLogin: st.NeedLogin, WindowOn: st.WindowOn}
}

func (m musicControl) Do(cmd int) {
	switch cmd {
	case overlay.CmdMusicConnect:
		go func() { // closing the old window takes a moment: not on the UI thread
			m.s.Close() // from an error: start clean
			m.s.Connect(false)
		}()
	case overlay.CmdMusicContinue:
		go m.s.Continue(context.Background())
	case overlay.CmdMusicToggle:
		m.s.Toggle()
	case overlay.CmdMusicNext:
		m.s.Next()
	case overlay.CmdMusicPrev:
		m.s.Previous()
	case overlay.CmdMusicWindow:
		on := !m.s.Status().WindowOn
		go m.s.Show(on)
	case overlay.CmdMusicClose:
		go m.s.Close()
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
