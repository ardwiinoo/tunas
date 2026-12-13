package music

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	job *job // every process of the player is in it; closing it ends them all
	// extra are flags added to the command line (the memory measurements try them one by one)
	extra  []string
	onHide func()
	// off switches parts off for the audio matrix of 22g: "memflags", "guard", "job". Empty in production.
	off map[string]bool
	// debug is set when the debugging port was asked for (TUNAS_MUSIC_DEBUG=1)
	debug bool
}

// Probe asks every frame of the player what media it holds (only with TUNAS_MUSIC_DEBUG=1).
func (h *edgeHost) Probe() []string {
	if !h.debug {
		return nil
	}
	lines, err := ProbeFrames(h.dir)
	if err != nil {
		return []string{"probe_error=unreachable"}
	}
	return lines
}

// Pids are the processes of the player: the members of its Job, and no other process.
func (h *edgeHost) Pids() []uint32 {
	if h.job == nil {
		return nil
	}
	return h.job.pids()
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
	return edgeArgsWith(pageURL, profile, show, true)
}

// edgeArgsWith is edgeArgs with the memory flags of 22f optional (the audio matrix of 22g switches them).
func edgeArgsWith(pageURL, profile string, show, memFlags bool) []string {
	args := []string{"--app=" + pageURL, "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--window-size=320,240", "--autoplay-policy=no-user-gesture-required",
		"--disable-features=CalculateNativeWinOcclusion,IntensiveWakeUpThrottling",
		"--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding", "--disable-background-timer-throttling"}
	if memFlags {
		args = append(args,
			// Measured in 22f (docs/DECISIONS.md): these three took the window from 16 processes / 1400 MB to 9 / 535 MB
			// and Widevine still loads. --disable-component-update is NOT here: it stops the Widevine module (no DRM, no audio).
			"--disable-extensions", "--disable-sync", "--renderer-process-limit=1")
	}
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

// SetHideLog sets what is called when the guard hid a window; the service logs one line, no title.
func (h *edgeHost) SetHideLog(f func()) { h.onHide = f }

func (h *edgeHost) Dir() string { return h.dir }

func (h *edgeHost) Start(pageURL string, show bool) error {
	if os.Getenv("TUNAS_MUSIC_OFF") != "" && offFromEnv(os.Getenv("TUNAS_MUSIC_OFF"))["hide"] {
		show = true // the diagnosis: a window that is seen, not hidden
	}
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
	if h.off == nil {
		h.off = offFromEnv(os.Getenv("TUNAS_MUSIC_OFF"))
	}
	args := edgeArgsWith(pageURL, h.dir, show, !h.off["memflags"])
	drop := map[string]string{"ext": "--disable-extensions", "sync": "--disable-sync", "limit": "--renderer-process-limit=1"}
	kept := args[:0:0]
	for _, a := range args {
		skip := false
		for k, flag := range drop {
			skip = skip || (h.off[k] && a == flag)
		}
		if !skip {
			kept = append(kept, a)
		}
	}
	if h.off["gpu"] { // the diagnosis: the GPU process switched off
		kept = append(kept, "--disable-gpu")
	}
	if os.Getenv("TUNAS_MUSIC_DEBUG") == "1" { // the DevTools probe (cdp.go): a debugging port on 127.0.0.1, for the diagnosis only
		_ = os.Remove(filepath.Join(h.dir, "DevToolsActivePort"))
		kept = append(kept, "--remote-debugging-port=0")
		h.debug = true
	}
	h.cmd = exec.Command(exe, append(kept, h.extra...)...)
	if err := h.cmd.Start(); err != nil {
		return err
	}
	if j, err := newJob(); err == nil && j != nil && !h.off["job"] { // the Job holds the process and, from now on, its children
		if err := j.assign(uint32(h.cmd.Process.Pid)); err != nil {
			j.close()
		} else {
			h.job = j
		}
	}
	if !show { // the window is made off the screen; within a moment it is a hidden tool window
		ws := h.ws
		if ws == nil {
			ws = systemWindows()
		}
		if ws != nil && !h.off["guard"] {
			root := uint32(h.cmd.Process.Pid)
			j := h.job
			family := func() map[uint32]bool {
				if j != nil {
					m := map[uint32]bool{}
					for _, p := range j.pids() {
						m[p] = true
					}
					if len(m) > 0 {
						return m
					}
				}
				return ws.Family(root)
			}
			h.q.start(ws, family, 15*time.Millisecond, 20*time.Second, GuardEvery, h.onHide)
		}
	}
	return nil
}

// Stop ends the processes of this profile (our own children: the profile is found by its directory).
func (h *edgeHost) Stop() {
	h.q.halt()
	h.job.close() // KILL_ON_JOB_CLOSE ends every process of the Job
	h.job = nil
	if h.dir == "" {
		return
	}
	killProfile(h.dir)
	h.dir = ""
	h.cmd = nil
}

func killProfile(dir string) {
	script := `Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($env:TUNAS_MUSIC_DIR) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // a slow WMI must not hold the caller
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "TUNAS_MUSIC_DIR="+dir)
	_ = cmd.Run()
}

// offFromEnv reads TUNAS_MUSIC_OFF, a comma list that switches parts of the player off to find which one
// silences it: memflags, ext, sync, limit, guard, job; hide shows the window; gpu adds --disable-gpu. Unset in normal use.
func offFromEnv(v string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Split(v, ",") {
		if f = strings.TrimSpace(f); f != "" {
			m[f] = true
		}
	}
	return m
}
