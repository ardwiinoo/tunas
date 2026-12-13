// Command spike-spotify is the experiment of Fase 22a: can Tunas be a Spotify player
// (a Spotify Connect device made by the Web Playback SDK in a hidden web window)? It is a
// separate program, not connected to the overlay, and it is not merged.
//
// Only the official ways of Spotify are used: the Web Playback SDK and the Web API, with
// Authorization Code + PKCE (no client secret) and the five scopes of the PRD. Tokens are
// kept with Windows DPAPI. The log has events and numbers: never a token, a track title or
// a window title.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/config"
	"github.com/ardwiinoo/tunas/internal/secret"
)

const addr = "127.0.0.1:8888" // the Redirect URI registered in the dashboard

func main() {
	var (
		variant  = flag.String("host", "edge", "edge | edge-autoplay | edge-full | webview2 | webview2-autoplay | none")
		probe    = flag.Bool("probe", false, "no login: check Widevine and measure the memory of an idle page, then stop")
		show     = flag.Bool("show", false, "put the window on the screen (needed for the one click if autoplay is refused)")
		cfgPath  = flag.String("config", "", "agent config.yaml (default %APPDATA%\\tunas\\config.yaml)")
		memEvery = flag.Duration("mem", 0, "log the memory of the host this often (0 = off)")
		probeFor = flag.Duration("probe-for", 20*time.Second, "how long -probe waits before it measures")
	)
	flag.Parse()
	logf, _ := os.OpenFile(filepath.Join(os.TempDir(), "spike-spotify.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	var w = os.Stdout
	_ = w
	log := slog.New(slog.NewTextHandler(multi{os.Stdout, logf}, nil))
	if err := run(log, *variant, *probe, *show, *cfgPath, *memEvery, *probeFor); err != nil {
		log.Error("stopped", "err", err.Error())
		os.Exit(1)
	}
}

type multi []interface{ Write([]byte) (int, error) }

func (m multi) Write(p []byte) (int, error) {
	for _, w := range m {
		if w != nil && !isNilFile(w) {
			_, _ = w.Write(p)
		}
	}
	return len(p), nil
}

func isNilFile(w interface{ Write([]byte) (int, error) }) bool {
	f, ok := w.(*os.File)
	return ok && f == nil
}

func run(log *slog.Logger, variant string, probe, show bool, cfgPath string, memEvery, probeFor time.Duration) error {
	cfgDir, _ := os.UserConfigDir()
	if cfgPath == "" {
		cfgPath = filepath.Join(cfgDir, "tunas", "config.yaml")
	}
	clientID := ""
	if !probe {
		c, err := config.LoadAgentFile(cfgPath)
		if err != nil {
			return fmt.Errorf("config: %w", err)
		}
		if clientID = c.Spotify.ClientID; clientID == "" {
			return errors.New("spotify.client_id is not set in the agent config.yaml")
		}
	}
	st := secret.Store{Path: filepath.Join(cfgDir, "tunas", "spotify-spike.bin"), P: secret.Default()}
	a := newAuth(clientID, "http://"+addr+"/callback", st)
	s := newServer(addr, a, log, probe)
	ln, err := s.listen()
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	log.Info("listening", "addr", addr, "probe", probe, "host", variant)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if !probe {
		if !a.load() {
			if err := loginFlow(ctx, log, s); err != nil {
				return err
			}
		} else {
			_, in, ago := a.Status()
			log.Info("tokens loaded", "access_expires_in_s", int(in.Seconds()), "authorized_days_ago", int(ago.Hours()/24))
		}
	}

	h := newHost(variant, show)
	pageURL := "http://" + addr + "/player"
	started := time.Now()
	if h != nil {
		if err := h.Start(pageURL); err != nil {
			return fmt.Errorf("host %s: %w", variant, err)
		}
		defer h.Stop()
		log.Info("host started", "host", variant, "show", show)
	} else {
		log.Info("open this page yourself", "url", pageURL)
	}

	if memEvery > 0 && h != nil {
		go memLoop(ctx, log, h, memEvery)
	}
	if probe {
		return runProbe(ctx, log, s, h, started, probeFor)
	}
	return console(ctx, log, s, h)
}

func newHost(variant string, show bool) host {
	switch variant {
	case "edge":
		return &edgeHost{show: show}
	case "edge-autoplay":
		return &edgeHost{show: show, autoplayFlag: true}
	case "edge-full":
		return &edgeHost{show: show, autoplayFlag: true, keepVisible: true}
	case "webview2":
		return &webviewHost{show: show}
	case "webview2-autoplay":
		return &webviewHost{show: show, autoplayFlag: true}
	}
	return nil
}

// loginFlow opens the login page in the default browser and waits for the callback.
func loginFlow(ctx context.Context, log *slog.Logger, s *server) error {
	log.Info("login needed: the owner approves once in the browser", "url", "http://"+addr+"/login")
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", "http://"+addr+"/login").Start()
	select {
	case <-s.loggedIn:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Minute):
		return errors.New("login timed out")
	}
}

func memLoop(ctx context.Context, log *slog.Logger, h host, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			b, n, err := workingSet(h.ProfileDir())
			if err == nil {
				bd, _ := breakdown(h.ProfileDir())
				log.Info("memory", "host_working_set_mb", b>>20, "processes", n, "by_type", bd)
			}
		case <-ctx.Done():
			return
		}
	}
}

// runProbe is the part that needs no account: does the page load, is Widevine there, what does
// an idle page cost.
func runProbe(ctx context.Context, log *slog.Logger, s *server, h host, started time.Time, wait time.Duration) error {
	if h == nil {
		return errors.New("probe needs a host")
	}
	deadline := time.After(wait)
	seen := map[string]bool{}
loop:
	for {
		select {
		case e := <-s.events:
			if !seen[e.Name] {
				seen[e.Name] = true
				log.Info("probe saw", "event", e.Name, "after_ms", time.Since(started).Milliseconds())
			}
		case <-deadline:
			break loop
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	b, n, err := workingSet(h.ProfileDir())
	if err != nil {
		return err
	}
	bd, _ := breakdown(h.ProfileDir())
	log.Info("probe memory", "host_working_set_mb", b>>20, "processes", n, "idle_after_s", int(wait.Seconds()), "by_type", bd)
	return nil
}

// console reads the commands of the person who runs the spike.
func console(ctx context.Context, log *slog.Logger, s *server, h host) error {
	fmt.Println("commands: devices | search <text> | transfer | play <spotify:track:id> | toggle | next | prev | vol <0..1> | state | media | mem | api | token | quit")
	lines := make(chan string)
	go func() {
		var sc = newScanner()
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case l, ok := <-lines:
			if !ok {
				<-ctx.Done()
				return nil
			}
			f := strings.Fields(l)
			if len(f) == 0 {
				continue
			}
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			switch f[0] {
			case "quit":
				cancel()
				return nil
			case "devices":
				found, n, err := s.devices(c)
				log.Info("devices", "tunas_listed", found, "devices", n, "err", errStr(err))
			case "search":
				st, n, err := s.search(c, strings.TrimSpace(strings.TrimPrefix(l, "search")))
				log.Info("search", "status", st, "results", n, "err", errStr(err))
			case "transfer":
				st, err := s.transfer(c, len(f) > 1 && f[1] == "play")
				log.Info("transfer", "status", st, "err", errStr(err))
			case "play":
				if len(f) > 1 {
					st, err := s.playURI(c, f[1])
					log.Info("play", "status", st, "err", errStr(err))
				}
			case "toggle", "next", "prev", "state", "disconnect":
				log.Info("command sent", "cmd", f[0], "pages", s.send(map[string]any{"cmd": f[0]}))
			case "media":
				s.send(map[string]any{"cmd": "mediasession"})
			case "vol":
				if len(f) > 1 {
					var v float64
					fmt.Sscanf(f[1], "%g", &v)
					s.send(map[string]any{"cmd": "vol", "value": v})
				}
			case "mem":
				if h != nil {
					b, n, err := workingSet(h.ProfileDir())
					bd, _ := breakdown(h.ProfileDir())
					log.Info("memory", "host_working_set_mb", b>>20, "processes", n, "by_type", bd, "err", errStr(err))
				}
				b, n, err := processSetByName("Spotify")
				log.Info("memory of the Spotify desktop app", "working_set_mb", b>>20, "processes", n, "err", errStr(err))
			case "api":
				log.Info("web api", "calls_last_hour", s.stats.LastHour(), "http_429", s.stats.n429, "token_endpoint_calls", s.auth.refreshes)
			case "token":
				ok, exp, authAgo := s.auth.Status()
				log.Info("token", "logged_in", ok, "access_expires_in_s", int(exp.Seconds()), "authorized_days_ago", int(authAgo.Hours()/24))
				_, err := s.auth.Token(c)
				log.Info("token refresh check", "err", errStr(err))
			}
			cancel()
		}
	}
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
