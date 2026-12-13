//go:build windows

package music

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// launchSpotify starts the Spotify app without a window in front: the desktop app is started minimized (to the
// tray when its own setting says so). When the app is not where the installer puts it (the Store version), its
// own address scheme starts it, with a window.
func launchSpotify() {
	if exe := filepath.Join(os.Getenv("APPDATA"), "Spotify", "Spotify.exe"); fileExists(exe) {
		c := exec.Command(exe, "--minimized")
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if c.Start() == nil {
			return
		}
	}
	c := exec.Command("cmd", "/c", "start", "", "spotify:")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = c.Start()
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
