package music

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// HostMemory is the total working set (MB) and the number of processes of the player window:
// every process whose command line holds the profile directory of this run. It asks
// PowerShell (about a second) and is meant for /status only; 0, 0 when the player is closed.
func (s *Service) HostMemory(ctx context.Context) (mb int, procs int) {
	s.mu.Lock()
	h := s.host
	s.mu.Unlock()
	if h == nil || h.Dir() == "" {
		return 0, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	script := `$d = $env:TUNAS_MUSIC_DIR; $p = Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($d) }; $s = ($p | Measure-Object -Property WorkingSetSize -Sum); "$($s.Count) $($s.Sum)"`
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "TUNAS_MUSIC_DIR="+h.Dir())
	out, err := cmd.Output()
	if err != nil {
		return 0, 0
	}
	return parseMemory(string(out))
}

func parseMemory(out string) (mb, procs int) {
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0
	}
	n, _ := strconv.Atoi(f[0])
	b, _ := strconv.ParseInt(f[1], 10, 64)
	return int(b >> 20), n
}

// StatusLine is the line of /status: the player, the Web API calls of the last hour and the memory of the window.
func (s *Service) StatusLine(ctx context.Context) string {
	st := s.Status()
	line := fmt.Sprintf("Spotify: %d panggilan/jam · pemutar %s", st.APICalls, st.State)
	if mb, n := s.HostMemory(ctx); n > 0 {
		line += fmt.Sprintf(" · jendela pemutar %d MB (%d proses)", mb, n)
	}
	return line
}
