package pet

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/focus"
)

const (
	trouble   = "Maaf, ada gangguan di server. Coba lagi sebentar."
	cbWater   = "pt:w"
	gameOffTx = "🌱 Permainan Tunas tumbuh mati. Nyalakan dengan /tunas game on (tanpa hukuman: XP tidak pernah turun)."
)

// Command is /tunas [game on|off] and /siram.
func (s *Service) Command(ctx context.Context, cmd, args string) bot.Reply {
	if cmd == "siram" {
		return s.waterReply(ctx)
	}
	f := strings.Fields(strings.ToLower(args))
	if len(f) == 2 && f[0] == "game" && (f[1] == "on" || f[1] == "off") {
		on := f[1] == "on"
		if err := s.DB.SetPetGame(ctx, on, s.Now()); err != nil {
			return bot.Reply{Text: trouble}
		}
		if !on {
			return bot.Reply{Text: "🌱 Permainan dimatikan. Tunas kembali tampil biasa; XP dan tahapmu tetap tersimpan."}
		}
		r := s.status(ctx)
		r.Text = "✅ Permainan dinyalakan. Siram Tunas dengan klik karakter, /siram, atau tombol di bawah.\n\n" + r.Text
		return r
	}
	if len(f) != 0 {
		return bot.Reply{Text: "Pakai: /tunas · /tunas game on|off · /siram"}
	}
	return s.status(ctx)
}

func (s *Service) status(ctx context.Context) bot.Reply {
	st, err := s.State(ctx)
	if err != nil {
		return bot.Reply{Text: trouble}
	}
	if !st.On {
		return bot.Reply{Text: gameOffTx}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🌱 Tunas: %s (tahap %d dari %d)\n", st.StageName, st.Stage, len(StageNames))
	if st.NextXP > 0 {
		fmt.Fprintf(&b, "XP %d, %d lagi menuju %s\n", st.XP, st.NextXP-st.XP, StageNames[st.Stage])
	} else {
		fmt.Fprintf(&b, "XP %d, tahap tertinggi tercapai\n", st.XP)
	}
	mood := "segar"
	if st.Thirsty {
		mood = "haus, daunnya layu"
	}
	fmt.Fprintf(&b, "💧 Air %d%% (%s) · %d kali disiram\n", st.Water, mood, st.TotalWaterings)
	fmt.Fprintf(&b, "🔥 Streak %d hari kerja (terbaik %d)", st.Streak, st.BestStreak)
	return bot.Reply{Text: b.String(), Rows: [][]bot.Button{{{Text: "💧 Siram", Data: cbWater}}}}
}

func (s *Service) waterReply(ctx context.Context) bot.Reply {
	res, err := s.Water(ctx, focus.NewID())
	if errors.Is(err, ErrGameOff) {
		return bot.Reply{Text: gameOffTx}
	}
	if err != nil {
		return bot.Reply{Text: trouble}
	}
	r := s.status(ctx)
	head := "💧 Disiram! Daun Tunas segar lagi."
	switch {
	case res.XP > 0:
		head += fmt.Sprintf(" +%d XP", res.XP)
	default:
		head += " (XP siraman hari ini sudah penuh)"
	}
	r.Text = head + "\n\n" + r.Text
	return r
}

// Callback handles the 💧 Siram button.
func (s *Service) Callback(ctx context.Context, data string) (bot.Reply, bool) {
	if data != cbWater {
		return bot.Reply{}, false
	}
	return s.waterReply(ctx), true
}
