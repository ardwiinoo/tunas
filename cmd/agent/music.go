package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/agent"
	"github.com/ardwiinoo/tunas/internal/config"
	"github.com/ardwiinoo/tunas/internal/music"
	"github.com/ardwiinoo/tunas/internal/overlay"
	"github.com/ardwiinoo/tunas/internal/secret"
)

// musicControl gives the Spotify player to the tray menu, the chat box and the now-playing card
// (Fase 22). It exists only when spotify.client_id is set in the local config; otherwise there is
// no Musik menu.
type musicControl struct {
	s   *music.Service
	ov  *overlay.Overlay
	a   *agent.Agent
	cfg config.AgentMusic
}

func newMusic(cfg *config.Agent, a *agent.Agent, ov *overlay.Overlay, log *slog.Logger) (*music.Service, overlay.MusicControl) {
	st := secret.Store{Path: filepath.Join(appDir("APPDATA", os.UserConfigDir), "spotify.bin"), P: secret.Default()}
	svc := music.New(music.Config{ClientID: cfg.Spotify.ClientID, IdleClose: time.Duration(cfg.Spotify.IdleCloseMin) * time.Minute,
		Handoff: time.Duration(cfg.Music.HandoffSeconds) * time.Second, WhenEmpty: cfg.Music.WhenEmpty, Mode: cfg.Music.Mode}, music.NewAuth(cfg.Spotify.ClientID, st), log)
	svc.Notify = func(t string) { ov.Say(t, 9*time.Second) }
	overlay.MusicFrames.OnSlow = func(part string, ms int) { log.Info("music card slow frame", "part", part, "ms", ms) } // no text of the card
	musicStatus = func(ctx context.Context) string {
		line := svc.StatusLine(ctx)
		if f := overlay.MusicFrames.StatusText(); f != "" {
			line += "\n" + f
		}
		return line
	}
	m := &musicControl{s: svc, ov: ov, a: a, cfg: cfg.Music}
	svc.OnTrack = m.onTrack
	return svc, m
}

// musicStatus is the line the Spotify player adds to /status; nil when there is no player.
var musicStatus func(context.Context) string

// pref is a tray switch: the owner's choice when there is one, else the setting of config.yaml.
func (m *musicControl) pref(name string, def bool) bool {
	switch m.a.MusicPref(name) {
	case "on":
		return true
	case "off":
		return false
	}
	return def
}

func (m *musicControl) announceOn() bool { return m.pref("announce", m.cfg.Announce == "auto") }
func (m *musicControl) artworkOn() bool  { return m.pref("artwork", m.cfg.Artwork) }

// onTrack is the automatic card, one second after the song changed. It is skipped during
// do-not-disturb, a focus session, a full-screen application (and, in the overlay, when another
// bubble is up). Nothing about the song is logged.
func (m *musicControl) onTrack(np music.NowPlaying) {
	mode := "off"
	if m.announceOn() {
		mode = "auto"
	}
	now := time.Now()
	reason := m.a.DNDReason(now)
	dnd := reason != "" && reason != "windows"
	full := reason == "windows"
	if !music.MayAnnounce(mode, dnd, m.a.FocusRunning(now), full, false) {
		return
	}
	m.card(np, false)
}

// card gets the cover (it is not waited for beyond 800 ms) and gives the card to the overlay.
func (m *musicControl) card(np music.NowPlaying, force bool) {
	var cover []byte
	if m.artworkOn() && np.Cover != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		cover, _ = m.s.Cover(ctx, np.Cover)
		cancel()
	}
	m.ov.ShowNowPlaying(np.Title, np.Artist, cover, m.cfg.NPSeconds, force)
}

func (m *musicControl) Playing() bool { return m.s.Playing() }

func (m *musicControl) Slash(ctx context.Context, name, args string) string {
	return m.s.Slash(ctx, name, args)
}

// Snapshot is what the card shows of the player, from memory.
func (m *musicControl) Snapshot() overlay.MusicSnap {
	st := m.s.Status()
	snap := overlay.MusicSnap{Conn: music.ConnLine(st), Volume: m.s.Volume(), Modes: m.s.ModesAvailable(),
		Taken: st.State == music.DiambilAlih, Silent: st.Audio == music.AudioSilent, GaveUp: st.AudioGaveUp}
	if np, ok := m.s.Now(); ok {
		snap.HasTrack, snap.Paused, snap.Title, snap.Artist, snap.CoverURL = true, np.Paused, np.Title, np.Artist, np.Cover
		snap.Pos, snap.Dur, snap.At = np.Position, np.Dur, np.At
		snap.Shuffle, snap.Repeat = np.Shuffle, np.Repeat
	}
	return snap
}

func rowsOf(ts []music.Track) []overlay.MusicRow {
	out := make([]overlay.MusicRow, 0, len(ts))
	for _, t := range ts {
		out = append(out, overlay.MusicRow{Title: t.Title, Artist: t.Artist, URI: t.URI})
	}
	return out
}

func (m *musicControl) Search(ctx context.Context, text string) ([]overlay.MusicRow, string) {
	ts, msg := m.s.Search(ctx, text)
	return rowsOf(ts), msg
}

func (m *musicControl) PlayRow(ctx context.Context, r overlay.MusicRow) string {
	return m.s.Play(ctx, r.URI)
}

func (m *musicControl) AddRow(ctx context.Context, r overlay.MusicRow) string {
	return m.s.Queue(ctx, music.Track{Title: r.Title, Artist: r.Artist, URI: r.URI})
}

func (m *musicControl) QueueRows(ctx context.Context) ([]overlay.MusicRow, string, bool) {
	rows, spotifyOK := m.s.QueueList(ctx)
	out := make([]overlay.MusicRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, overlay.MusicRow{Title: r.Title, Artist: r.Artist, URI: r.URI, Locked: r.Locked, FromSpotify: r.FromSpotify})
	}
	note := ""
	if !spotifyOK {
		note = music.QueueNote
	} else if m.s.RepeatingTrack() {
		note = "Mengulang lagu."
	} else if m.s.NoNextSong() {
		note = "Belum ada lagu berikutnya."
	}
	return out, note, true
}

func (m *musicControl) RemoveRow(i int, uri string) string {
	if msg := m.s.RemoveRow(i, uri); !strings.HasPrefix(msg, "Dihapus") {
		return msg
	}
	return ""
}

func (m *musicControl) ClearQueue() string { m.s.ClearNow(); return "" }

func (m *musicControl) UndoRemove() string { m.s.Undo(); return "" }

func (m *musicControl) SetVolume(pct int) { m.s.SetVolume(float64(pct) / 100) }

func (m *musicControl) Cover(ctx context.Context, url string) []byte {
	if !m.artworkOn() || url == "" {
		return nil
	}
	b, _ := m.s.Cover(ctx, url)
	return b
}

func (m *musicControl) Menu() overlay.MusicMenu {
	st := m.s.Status()
	label := map[music.State]string{music.Mati: "Musik: mati", music.Mulai: "Musik: menyambung…", music.Siap: "Musik: siap",
		music.Memutar: "Musik: memutar", music.Jeda: "Musik: jeda", music.Galat: "Musik: bermasalah", music.DiambilAlih: "Musik: diputar di perangkat lain"}[st.State]
	if st.State == music.Galat && st.NeedLogin {
		label = "Musik: perlu masuk Spotify lagi"
	}
	if st.APICalls > 0 {
		label += " · Spotify: " + itoa(st.APICalls) + " panggilan/jam"
	}
	ready := st.State == music.Siap || st.State == music.Memutar || st.State == music.Jeda
	conn := music.ConnLine(st).String()
	if st.APICalls > 0 {
		conn += " · " + itoa(st.APICalls) + " panggilan/jam"
	}
	return overlay.MusicMenu{Show: true, Status: label, Conn: conn, Running: st.State != music.Mati, Ready: ready, NeedLogin: st.NeedLogin,
		WindowOn: st.WindowOn, Announce: m.announceOn(), Artwork: m.artworkOn()}
}

func (m *musicControl) Do(cmd int) {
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
	case overlay.CmdMusicShuffle:
		go m.s.ToggleShuffle(context.Background()) // a call to the Web API: not on the UI thread
	case overlay.CmdMusicReclaim:
		go m.s.Reclaim(context.Background()) // the owner asked for it: the only way the music comes back
	case overlay.CmdMusicRepeat:
		go m.s.CycleRepeat(context.Background())
	case overlay.CmdMusicWindow:
		on := !m.s.Status().WindowOn
		go m.s.Show(on)
	case overlay.CmdMusicClose:
		go m.s.Close()
	case overlay.CmdMusicNow:
		if np, ok := m.s.Now(); ok {
			go m.card(np, true)
		} else {
			m.ov.Say("Belum ada lagu yang diputar.", 5*time.Second)
		}
	case overlay.CmdMusicAnnounce:
		m.toggle("announce", m.announceOn())
	case overlay.CmdMusicArtwork:
		m.toggle("artwork", m.artworkOn())
	}
}

func (m *musicControl) toggle(name string, on bool) {
	v := "on"
	if on {
		v = "off"
	}
	m.a.SetMusicPref(name, v)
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
