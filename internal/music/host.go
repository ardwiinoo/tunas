package music

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// host shows the player page in its own Microsoft Edge window (mode --app, a profile of its
// own), off the screen: Edge counts a window off the screen as hidden and slows the page, so the
// flags that stop that are given. 22a measured this variant.
type host interface {
	Start(pageURL string, show bool) error
	Stop()
	Dir() string // the profile directory of this run (for the memory count)
}

type edgeHost struct {
	dir string
	cmd *exec.Cmd
	ws  WindowSystem // nil: the real one (Windows)
	q   quiet
}

// ProfileDir is the profile of the player: its own, never the owner's Edge profile (their tabs, favourites and
// history stay untouched, and the player does not ride on their Edge processes).
func ProfileDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "tunas", "music-profile")
}

// edgeArgs is the command line of the player window. The flags keep the page running while its window is hidden.
func edgeArgs(pageURL, profile string, show bool) []string {
	args := []string{"--app=" + pageURL, "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--window-size=320,240", "--autoplay-policy=no-user-gesture-required",
		"--disable-features=CalculateNativeWinOcclusion,IntensiveWakeUpThrottling",
		"--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding", "--disable-background-timer-throttling"}
	if !show {
		args = append(args, "--window-position=-32000,-32000")
	}
	return args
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

func (h *edgeHost) Dir() string { return h.dir }

func (h *edgeHost) Start(pageURL string, show bool) error {
	exe, err := findEdge()
	if err != nil {
		return err
	}
	if h.dir == "" {
		h.dir = ProfileDir()
		if err = os.MkdirAll(h.dir, 0o700); err != nil {
			return err
		}
	}
	h.cmd = exec.Command(exe, edgeArgs(pageURL, h.dir, show)...)
	if err := h.cmd.Start(); err != nil {
		return err
	}
	if !show { // the window is made off the screen; within a moment it is a hidden tool window
		ws := h.ws
		if ws == nil {
			ws = systemWindows()
		}
		if ws != nil {
			h.q.start(ws, uint32(h.cmd.Process.Pid), 15*time.Millisecond, 20*time.Second)
		}
	}
	return nil
}

// Stop ends the processes of this profile (our own children: the profile is found by its directory).
func (h *edgeHost) Stop() {
	h.q.halt()
	if h.dir == "" {
		return
	}
	killProfile(h.dir)
	h.dir = ""
	h.cmd = nil
}

func killProfile(dir string) {
	script := `Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($env:TUNAS_MUSIC_DIR) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "TUNAS_MUSIC_DIR="+dir)
	_ = cmd.Run()
}
