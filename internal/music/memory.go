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

// HostMemory is the memory (MB) and the number of processes of the player window: the members of
// its Job Object and no other process, so the owner's own Edge is never counted. ws is the sum
// of the working sets (shared pages are counted once for every process that maps them); private is
// the sum of the private bytes, which is closer to what the window really costs. 0 when the player
// is closed.
func (s *Service) HostMemory(ctx context.Context) (mb int, procs int) {
	ws, _, n := s.HostMemoryFull(ctx)
	return ws, n
}

// HostMemoryFull is HostMemory with the private bytes too.
func (s *Service) HostMemoryFull(ctx context.Context) (wsMB, privMB, procs int) {
	s.mu.Lock()
	h := s.host
	s.mu.Unlock()
	if h == nil {
		return 0, 0, 0
	}
	if j, ok := h.(interface{ Pids() []uint32 }); ok {
		return SumJobMemory(j.Pids(), processMemory)
	}
	return 0, 0, 0
}

// hostMemoryByCommandLine is the old way (PowerShell, every process whose command line holds the
// profile directory). It is kept for the measurement of 22f only.
func hostMemoryByCommandLine(ctx context.Context, dir string) (mb int, procs int) {
	if dir == "" {
		return 0, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	script := `$d = $env:TUNAS_MUSIC_DIR; $p = Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($d) }; $s = ($p | Measure-Object -Property WorkingSetSize -Sum); "$($s.Count) $($s.Sum)"`
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "TUNAS_MUSIC_DIR="+dir)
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
	if ws, priv, n := s.HostMemoryFull(ctx); n > 0 {
		line += fmt.Sprintf(" · jendela pemutar %d MB (%d proses, privat %d MB)", ws, n, priv)
	}
	if a := AudioLine(st.Audio); a != "" {
		line += " · " + a
	}
	return line
}
