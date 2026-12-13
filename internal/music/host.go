package music

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
		if h.dir, err = os.MkdirTemp("", "tunas-music-"); err != nil {
			return err
		}
	}
	args := []string{"--app=" + pageURL, "--user-data-dir=" + h.dir, "--no-first-run", "--no-default-browser-check",
		"--window-size=320,240", "--autoplay-policy=no-user-gesture-required",
		"--disable-features=CalculateNativeWinOcclusion", "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding"}
	if !show {
		args = append(args, "--window-position=-32000,-32000")
	}
	h.cmd = exec.Command(exe, args...)
	return h.cmd.Start()
}

// Stop ends the processes of this profile (our own children: the profile is a temp directory made here).
func (h *edgeHost) Stop() {
	if h.dir == "" {
		return
	}
	killProfile(h.dir)
	_ = os.RemoveAll(h.dir)
	h.dir = ""
	h.cmd = nil
}

func killProfile(dir string) {
	script := `Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($env:TUNAS_MUSIC_DIR) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "TUNAS_MUSIC_DIR="+dir)
	_ = cmd.Run()
}
