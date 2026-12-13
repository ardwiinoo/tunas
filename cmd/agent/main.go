// Command tunas-agent runs on the owner's Windows laptop: it tracks the
// foreground app, syncs activity to the server and (later) shows the overlay.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ardwiinoo/tunas/internal/agent"
	"github.com/ardwiinoo/tunas/internal/config"
	"github.com/ardwiinoo/tunas/internal/overlay"
	"github.com/ardwiinoo/tunas/internal/overtime"
	"github.com/ardwiinoo/tunas/internal/projects"
	"github.com/ardwiinoo/tunas/modes"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "open a console window and log to it at debug level")
	cfgPath := flag.String("config", defaultConfigPath(), "path to config.yaml")
	background := flag.Bool("background", false, "started by Windows (autostart): no first-run questions")
	probeTitle := flag.Bool("probe-title", false, "print the active window's process and title to the console for 10 seconds (local only, nothing is stored) to fit an editor pattern in config.yaml")
	showStatus := flag.Bool("status", false, "print the running agent's own statistics as JSON (no token, no network) and exit")
	setTok := flag.Bool("set-token", false, "store the device token encrypted (Windows DPAPI): it is read from stdin, never from an argument")
	setKey := flag.String("set-client-key", "", "store the mTLS client key (PEM file) encrypted (Windows DPAPI)")
	flag.Parse()
	if *probeTitle {
		if _, err := agent.OpenConsole("Tunas agent: probe-title"); err != nil {
			os.Exit(1)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		projects.Probe(ctx, os.Stdout, projects.NewReader(), 10*time.Second)
		stop()
		fmt.Println("Tekan Enter untuk menutup...")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		return
	}
	if *setTok || *setKey != "" {
		own, err := agent.OpenConsole("Tunas agent: simpan rahasia")
		if err != nil {
			os.Exit(1)
		}
		if *setTok {
			err = setToken(*cfgPath)
		} else {
			err = setClientKey(*setKey)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		if own {
			pressEnter()
		}
		if err != nil {
			os.Exit(1)
		}
		return
	}
	if *showStatus {
		out, err := agent.ReadStatsFile(statsPath(), time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		fmt.Println(string(out))
		return
	}

	// The release build is a GUI-subsystem exe (no console), so --debug has
	// to create one or its output would go nowhere.
	ownConsole := false
	if *debug {
		var err error
		if ownConsole, err = agent.OpenConsole("Tunas agent (debug)"); err != nil {
			os.Exit(1) // nowhere to report it
		}
	}

	if err := run(*cfgPath, *debug, *background); err != nil {
		if errors.Is(err, agent.ErrAlreadyRunning) {
			fmt.Fprintln(os.Stderr, "Tunas agent sudah berjalan. Hentikan yang lama dulu (Task Manager → tunas-agent.exe).")
		} else {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		if ownConsole {
			// the console closes with the process; keep the error readable
			fmt.Fprintln(os.Stderr, "Tekan Enter untuk menutup...")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
		os.Exit(1)
	}
}

func appDir(env string, fallback func() (string, error)) string {
	dir := os.Getenv(env)
	if dir == "" {
		if d, err := fallback(); err == nil {
			dir = d
		}
	}
	return filepath.Join(dir, "tunas")
}

func defaultConfigPath() string {
	return filepath.Join(appDir("APPDATA", os.UserConfigDir), "config.yaml")
}

// loadingLines reads the waiting texts from modes/mikir.yaml (embedded), with
// %APPDATA%/tunas/modes/*.yaml overriding them without a rebuild.
func loadingLines(log *slog.Logger) overlay.LoadingLines {
	dir := filepath.Join(appDir("APPDATA", os.UserConfigDir), "modes")
	ms, warns, err := modes.LoadWithOverrides(dir)
	for _, w := range warns {
		log.Warn("mode override ignored", "err", w)
	}
	if err != nil {
		log.Warn("modes unavailable, using built-in loading texts", "err", err)
		return overlay.DefaultLoadingLines
	}
	l := ms["mikir"].Lines
	return overlay.LoadingLines{Mikir: l["mikir"], MikirLama: l["mikir_lama"], SangatLama: l["sangat_lama"]}
}

// modeLines reads the lines of a mode (modes/<id>.yaml, overridable in %APPDATA%	unasmodes).
func modeLines(log *slog.Logger, id string) map[string][]string {
	ms, _, err := modes.LoadWithOverrides(filepath.Join(appDir("APPDATA", os.UserConfigDir), "modes"))
	if err != nil {
		log.Warn("mode lines unavailable", "mode", id, "err", err)
		return nil
	}
	return ms[id].Lines
}

// statsPath is where the running agent leaves its latest statistics.
func statsPath() string { return filepath.Join(dataDir(), "stats.json") }

func dataDir() string { return appDir("LOCALAPPDATA", os.UserCacheDir) }

func run(cfgPath string, debug, background bool) error {
	// One agent per user session: two would double-count activity and draw
	// two overlays (two bubbles on screen at once).
	release, err := agent.SingleInstance("TunasAgent")
	if err != nil {
		return err
	}
	defer release()

	var out io.Writer = os.Stderr
	level := slog.LevelDebug
	logPath := "" // --debug logs to the console
	if !debug {
		level = slog.LevelInfo
		logPath = filepath.Join(dataDir(), "agent.log")
		lf, err := agent.OpenRotatingFile(logPath, 5<<20)
		if err != nil {
			return err
		}
		defer lf.Close()
		out = lf
	}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}))

	cfg, err := config.LoadAgentFile(cfgPath)
	if err != nil {
		log.Error("config error", "path", cfgPath, "err", err)
		return fmt.Errorf("load %s: %w", cfgPath, err)
	}
	// The device token lives encrypted (DPAPI); a plain one still in
	// config.yaml is moved there. It is kept in this local only.
	token, err := agent.LoadDeviceToken(cfgPath, cfg.DeviceToken, tokenStore(), log)
	if err != nil {
		log.Error("device token", "err", err)
		return err
	}
	cfg.DeviceToken = ""
	var certs []tls.Certificate
	var certWarn string
	if cfg.TLS.ClientCert != "" {
		cc, err := agent.LoadClientCert(cfg.TLS.ClientCert, cfg.TLS.ClientKey, clientKeyStore(), time.Now())
		if err != nil {
			log.Error("client certificate", "err", err)
			return err
		}
		certs = append(certs, cc.Cert)
		if certWarn = cc.Warn(time.Now()); certWarn != "" {
			log.Warn(certWarn)
		}
		log.Info("mTLS client certificate loaded", "expires", cc.NotAfter.Format("2006-01-02"))
	}

	buf, err := agent.OpenBuffer(filepath.Join(dataDir(), "buffer.db"))
	if err != nil {
		log.Error("buffer error", "err", err)
		return err
	}
	defer buf.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("agent started", "version", version, "server", cfg.ServerURL, "overlay", cfg.Overlay.Enabled, "background", background)
	statePath := filepath.Join(appDir("APPDATA", os.UserConfigDir), "state.json")
	uiState := agent.LoadUIState(statePath)
	if uiState.ExtensionToken == "" {
		uiState.ExtensionToken = agent.NewExtensionToken()
		if err := agent.SaveUIState(statePath, uiState); err != nil {
			log.Warn("state.json not saved", "err", err)
		}
	}
	client := agent.NewClient(cfg.ServerURL, token, certs...)
	a := &agent.Agent{
		Cfg:            cfg,
		Sampler:        agent.NewSampler(),
		Buf:            buf,
		API:            client,
		Log:            log,
		Version:        version,
		Proc:           agent.NewProcReader(),
		StatsFile:      statsPath(),
		CategoriesFile: filepath.Join(dataDir(), "categories.json"),
	}
	a.SetCertWarning(certWarn)
	a.SetPaused(uiState.TrackingPaused)
	if ext, err := projects.NewExtractor(cfg.Projects.Editors); err == nil { // validated with the config
		a.Extractor, a.Titles = ext, projects.NewReader()
	}
	a.SetProjects(uiState.ProjectsEnabled)
	a.SetBrowsers(cfg.Extension.Browsers)
	a.SetDomains(uiState.DomainsEnabled)
	br := &bridgeCtl{parent: ctx, cfg: cfg.Extension, token: uiState.ExtensionToken, a: a, log: log}
	defer br.Set(false)
	br.Set(uiState.DomainsEnabled)

	// The window also carries the tray icon, so it runs even when the
	// character is disabled in config.yaml (tray only).
	ov, err := overlay.New(cfg.Overlay, client, log)
	if err != nil {
		log.Warn("overlay and tray unavailable", "err", err)
		ov = nil
	}
	if ov == nil {
		err = a.Run(ctx)
		log.Info("agent stopped")
		return err
	}

	ov.CharacterOff = !cfg.Overlay.Enabled
	a.OverlayState = ov.State
	ov.Configure(time.Duration(cfg.Loading.SlowAfterSeconds)*time.Second,
		time.Duration(cfg.Loading.VerySlowAfterSeconds)*time.Second, cfg.Animations, loadingLines(log), overlay.LoadingStyle(cfg.Loading.Style))
	ov.SetIdleClose(time.Duration(cfg.Bubble.IdleCloseSeconds) * time.Second)
	ov.ConfigureSpeech(time.Duration(cfg.Speech.MsPerChar)*time.Millisecond,
		time.Duration(cfg.Speech.MinSeconds*float64(time.Second)), time.Duration(cfg.Speech.MaxSeconds*float64(time.Second)))
	ov.OnPause = a.SetPaused
	ov.OnProjects = a.SetProjects
	ov.OnDomains = func(on bool) {
		a.SetDomains(on)
		br.Set(on)
	}
	a.Notify = agent.SystemNotifyState() // full screen and presentation hold ambient bubbles back (Fase 12a)
	a.OnNudge = ov.Nudge
	ov.OnTegur = a.TegurAnswer
	a.OnAsk = ov.Ask
	a.OnSay = ov.Say
	a.OnJoke = func(j agent.Joke) { // a sentence in a bubble, or a picture card (Fase 14b); nothing is stored
		if len(j.Image) > 0 {
			ov.ShowImage(j.Image, j.ShowFor)
		} else if j.Text != "" {
			ov.SayJoke(j.Text, j.ShowFor)
		}
	}
	ov.LoadBubbleSize, ov.SaveBubbleSize = a.BubbleSize, a.SetBubbleSize // the size stays on this laptop
	ov.LoadCharPos, ov.SaveCharPos = a.CharPos, a.SetCharPos             // and so does the place of the character
	ov.ConfigurePrivacy(cfg.Privacy)
	if cfg.Spotify.ClientID != "" { // the Spotify player: only when the Client ID is in the local config (Fase 22)
		svc, ctl := newMusic(cfg.Spotify, func(t string) { ov.Say(t, 9*time.Second) }, log)
		ov.Music = ctl
		defer svc.Close()
	}
	ov.LoadPrivacyPrefs, ov.SavePrivacyPrefs = a.PrivacyPrefs, a.SetPrivacyPrefs // the privacy curtain: choices and pause stay on this laptop
	ov.LoadPrivacyPaused, ov.SavePrivacyPaused = a.PrivacyPaused, a.SetPrivacyPaused
	ov.OnClickJoke = func(now time.Time) { a.JokeOnClick(now, rand.IntN) }
	a.Power = agent.SystemPower() // the low-battery warning (Fase 12e); local only
	a.SetBatteryLines(modeLines(log, "baterai"))
	focusLines := modeLines(log, "fokus")["selesai"]
	var focusPicker agent.LinePicker
	a.OnFocusEnd = func(e agent.FocusEnd) {
		if e.Completed { // a cancelled or unwatched session says nothing
			ov.Cheer(focusPicker.Pick(focusLines, "Sesi fokus selesai! Istirahat 5 menit yuk."), 10*time.Second)
		}
	}
	ov.FocusProgress = a.FocusProgress
	ov.Eco = a.EcoMode
	a.SetPetLines(modeLines(log, "haus"))
	a.OnPet = ov.SetPet
	a.OnWater = ov.WaterAnim
	a.OnPetLevelUp = func(text string) { ov.Cheer(text, 10*time.Second) }
	ov.WaterFn = func() {
		go func() {
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := a.Water(wctx); err != nil {
				ov.Say(err.Error(), 6*time.Second)
			}
		}()
	}
	a.SetGreetingLines(modeLines(log, "sapa"))
	ov.SetClickLines(modeLines(log, "klik")["klik"])
	a.OnOpenChat = ov.OpenChat
	ov.OnChoice = func(kind, id string) {
		if kind == "sapaan_pulang" { // the end-of-day greeting: "Tulis worklog" opens the log box
			if id == "write" {
				ov.OpenChat("/log ")
			}
			return
		}
		go a.AnswerChoice(ctx, kind, id)
	}
	exe, _ := os.Executable()
	ov.SetTray(overlay.TrayOptions{
		Host: &host{token: uiState.ExtensionToken, a: a, client: client, statePath: statePath, log: log,
			cal: &agent.Calendar{API: client, Cache: &agent.CalCache{Path: filepath.Join(dataDir(), "calendar.json"), Now: time.Now}}},
		State: uiState, Registry: agent.UserRunKey{}, ExePath: exe,
		ConfigDir:      appDir("APPDATA", os.UserConfigDir),
		OfferAutostart: !background && !uiState.AutostartOffered,
	})
	a.OnWorklogQueue = ov.SetWorklogQueue
	a.OnWorklog = func(e agent.WorklogEvent) {
		if why := a.DNDReason(time.Now()); why != "" {
			log.Info("worklog bubble skipped (do not disturb); Telegram has it", "prompt", e.PromptID, "why", why)
		} else if agent.ShowWorklogBubble(e, a.IdleFor(), a.CurrentForm().Form, cfg.WorklogBubbleInFocus) {
			ov.WorklogEvent(e)
		} else {
			log.Info("worklog bubble skipped (idle, tidur, fokus or stale); Telegram has it", "prompt", e.PromptID)
		}
	}
	ov.OnQuit = stop
	ov.LogPath = logPath
	a.OnForm = ov.Notify
	a.OnConn = ov.SetConn
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	if err := ov.Run(ctx); err != nil { // blocks on the main goroutine
		log.Error("overlay stopped", "err", err)
		stop()
	}
	err = <-done
	log.Info("agent stopped")
	return err
}

// host is what the tray and the worklog bubble need from the agent.
type host struct {
	token     string
	a         *agent.Agent
	client    *agent.Client
	statePath string
	log       *slog.Logger
	cal       *agent.Calendar
}

// calSource is the calendar card's view of the agent: the server first, the
// cache when offline, and entries written through the offline queue.
type calSource struct {
	*agent.Calendar
	a *agent.Agent
}

func (c calSource) AddOn(ctx context.Context, date, text string) (agent.WriteResult, error) {
	res, err := c.a.WriteWorklogOn(ctx, date, text, 0)
	c.ForgetCached()
	return res, err
}

func (h *host) ExtensionToken() string { return h.token }

func (h *host) Calendar() overlay.CalendarSource { return calSource{h.cal, h.a} }

func (h *host) Command(ctx context.Context, cmd, args string) (agent.CommandResult, error) {
	if cmd == "fokus" {
		return h.focusCommand(ctx, args)
	}
	if cmd == "siram" {
		if err := h.a.Water(ctx); err != nil {
			return agent.CommandResult{Kind: "text", Text: err.Error()}, nil
		}
		return agent.CommandResult{Kind: "text", Text: "Disiram! Daun Tunas segar lagi."}, nil
	}
	if cmd == "lembur" && !overtime.IsView(args) { // writes keep working offline: queue first, send after
		res, err := h.a.WriteOvertime(ctx, args)
		if err != nil {
			return agent.CommandResult{}, err
		}
		return agent.CommandResult{Kind: "text", Text: res.Show()}, nil
	}
	return h.client.RunCommand(ctx, cmd, args)
}

func (h *host) WriteWorklog(ctx context.Context, text string, promptID int64) (agent.WriteResult, error) {
	return h.a.WriteWorklog(ctx, text, promptID)
}

func (h *host) AnswerPrompt(ctx context.Context, id int64, action string) error {
	return h.client.AnswerPrompt(ctx, id, action)
}

func (h *host) MuteWorklog(ctx context.Context) error { return h.client.MuteWorklog(ctx) }

func (h *host) StatusReport(ctx context.Context) string {
	r := h.a.StatusReport(ctx, h.client)
	if musicStatus != nil { // the Spotify player: calls per hour and the memory of its window
		r += "\n" + musicStatus(ctx)
	}
	return r
}

func (h *host) Status() string { return h.a.StatusLine(time.Now()) }

func (h *host) SaveState(st agent.UIState) {
	if err := agent.SaveUIState(h.statePath, st); err != nil {
		h.log.Warn("state.json not saved", "err", err)
	}
}

func (h *host) DND() time.Time { return h.a.DNDUntil(time.Now()) }

func (h *host) StartDND(kind string) { h.a.StartDND(context.Background(), kind, time.Now()) }

func (h *host) StopDND() bool { return h.a.ClearLocalDND(context.Background(), time.Now()) }

// focusCommand is "fokus [menit]" / "fokus batal" typed in the bubble, or from a menu item.
func (h *host) focusCommand(ctx context.Context, args string) (agent.CommandResult, error) {
	text := func(s string) (agent.CommandResult, error) { return agent.CommandResult{Kind: "text", Text: s}, nil }
	if args == "batal" || args == "stop" {
		if !h.a.CancelFocus(ctx, "", true) {
			return text("Tidak ada sesi fokus yang berjalan.")
		}
		return text("Sesi fokus dibatalkan.")
	}
	args = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(args, "menit"), "mnt"), "m"))
	n, err := agent.ParseFocusMinutes(args)
	if err != nil {
		return text("❌ " + err.Error())
	}
	s, err := h.a.StartFocus(ctx, n, "", time.Time{})
	if errors.Is(err, agent.ErrFocusRunning) {
		left := int(time.Until(s.End()).Minutes()) + 1
		return text(fmt.Sprintf("Sesi fokus masih berjalan, sisa %d menit. Batalkan dengan: fokus batal", left))
	}
	if err != nil {
		return text("❌ " + err.Error())
	}
	return text(fmt.Sprintf("Fokus %d menit dimulai. Bubble ditahan sampai selesai; batalkan dengan: fokus batal", n))
}
