package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// host shows the player page without the Spotify desktop app. Two ways are tried (Fase 22a).
type host interface {
	Start(pageURL string) error
	Stop()
	// ProfileDir is the browser profile of this run: the processes that use it are the ones
	// whose memory is counted.
	ProfileDir() string
}

func findEdge() (string, error) {
	for _, p := range []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
	} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("msedge.exe not found")
}

// edgeHost is variant (a): a window of Microsoft Edge in the mode --app, in a profile of its own, off the screen
// (or on it with -show).
type edgeHost struct {
	autoplayFlag bool
	keepVisible  bool // flags so that a window off the screen is not treated as hidden
	show         bool
	dir          string
	cmd          *exec.Cmd
}

func (h *edgeHost) ProfileDir() string { return h.dir }

func (h *edgeHost) Start(pageURL string) error {
	exe, err := findEdge()
	if err != nil {
		return err
	}
	if h.dir, err = os.MkdirTemp("", "tunas-spike-edge-"); err != nil {
		return err
	}
	args := []string{"--app=" + pageURL, "--user-data-dir=" + h.dir, "--no-first-run", "--no-default-browser-check", "--window-size=320,240"}
	if !h.show {
		args = append(args, "--window-position=-32000,-32000")
	}
	if h.autoplayFlag {
		args = append(args, "--autoplay-policy=no-user-gesture-required")
	}
	if h.keepVisible {
		args = append(args, "--disable-features=CalculateNativeWinOcclusion", "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding")
	}
	h.cmd = exec.Command(exe, args...)
	return h.cmd.Start()
}

func (h *edgeHost) Stop() {
	killTree(h.dir)
	if h.dir != "" {
		_ = os.RemoveAll(h.dir)
	}
}

func joinArgs(a []string) string { return strings.Join(a, " ") }
