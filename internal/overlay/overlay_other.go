//go:build !windows

package overlay

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ardwiinoo/tunas/internal/agent"
	"github.com/ardwiinoo/tunas/internal/config"
	"github.com/ardwiinoo/tunas/internal/forms"
)

// ChatAPI is the server side of the bubble (agent.Client implements it).
type ChatAPI interface {
	Chat(ctx context.Context, text, form string, history []agent.ChatTurn) (agent.ChatReply, error)
	Confirm(ctx context.Context, id string, yes bool) (string, error)
}

// Overlay is unavailable outside Windows.
type Overlay struct {
	CharacterOff  bool
	OnPause       func(bool)
	OnProjects    func(bool)
	OnDomains     func(bool)
	OnTegur       func(working bool)
	OnChoice      func(kind, id string)
	FocusProgress func(now time.Time) (float64, bool)
	WaterFn       func()
	Eco           func() bool
	OnClickJoke   func(now time.Time)
	Music         MusicControl

	LoadBubbleSize func() string
	SaveBubbleSize func(string)
	LoadCharPos    func() string
	SaveCharPos    func(string)

	LoadPrivacyPrefs  func() string
	SavePrivacyPrefs  func(string)
	LoadPrivacyPaused func() bool
	SavePrivacyPaused func(bool)
	OnQuit            func()
	LogPath           string
}

// Configure does nothing.
func (*Overlay) Configure(time.Duration, time.Duration, bool, LoadingLines, LoadingStyle) {}

// ConfigurePrivacy does nothing.
func (*Overlay) ConfigurePrivacy(config.AgentPrivacy) {}

// ConfigureSpeech does nothing.
func (*Overlay) ConfigureSpeech(time.Duration, time.Duration, time.Duration) {}

// SetIdleClose does nothing.
func (*Overlay) SetIdleClose(time.Duration) {}

// State is always "off" here.
func (*Overlay) State() string { return "off" }

// Nudge does nothing.
func (*Overlay) Nudge(string) {}

// Ask does nothing.
func (*Overlay) Ask(ChoiceAsk) {}

// OpenChat does nothing.
func (*Overlay) OpenChat(string) {}

// SetPet and WaterAnim do nothing.
func (*Overlay) SetPet(bool, int) {}
func (*Overlay) WaterAnim()       {}

// Cheer does nothing.
func (*Overlay) Cheer(string, time.Duration) {}

// Say does nothing.
func (*Overlay) Say(string, time.Duration) {}

// IsMusicCommand reports whether chat input is "/music" or "/musik" alone.
func IsMusicCommand(s string) bool {
	name, args, ok := SlashCommand(s)
	return ok && args == "" && (name == "music" || name == "musik")
}

// ShowNowPlaying does nothing.
func (*Overlay) ShowNowPlaying(string, string, []byte, int, bool) {}

// ShowImage does nothing.
func (*Overlay) ShowImage([]byte, time.Duration) {}

// SayJoke does nothing.
func (*Overlay) SayJoke(string, time.Duration) {}

// SetClickLines does nothing.
func (*Overlay) SetClickLines([]string) {}

// SetConn does nothing.
func (*Overlay) SetConn(agent.ConnState) {}

// New returns an error: the overlay is Windows-only.
func New(config.AgentOverlay, ChatAPI, *slog.Logger) (*Overlay, error) {
	return nil, errors.New("overlay is only supported on Windows")
}

// Notify does nothing.
func (*Overlay) Notify(forms.Output) {}

// Run does nothing.
func (*Overlay) Run(context.Context) error { return nil }

// SetTray does nothing.
func (*Overlay) SetTray(TrayOptions) {}

// WorklogEvent does nothing.
func (*Overlay) WorklogEvent(agent.WorklogEvent) {}

// SetWorklogQueue does nothing.
func (*Overlay) SetWorklogQueue(int) {}
