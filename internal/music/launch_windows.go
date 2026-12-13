//go:build windows

package music

import (
	"os/exec"
	"syscall"
)

// launchSpotify starts the Spotify app through its own address scheme (the way a link "open in the app" does).
func launchSpotify() {
	c := exec.Command("cmd", "/c", "start", "", "spotify:")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = c.Start()
}
