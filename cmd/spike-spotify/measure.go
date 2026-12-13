package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// workingSet is the total working set (bytes) of every process whose command line holds the
// profile directory of this run (the browser, its renderer, GPU and helper processes), and the count.
// This is "total working set of all processes" of PRD question E.
func workingSet(profileDir string) (bytes int64, procs int, err error) {
	if profileDir == "" {
		return 0, 0, fmt.Errorf("no profile")
	}
	script := `$d = $env:SPIKE_DIR; $p = Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($d) }; ` +
		`$s = ($p | Measure-Object -Property WorkingSetSize -Sum); "$($s.Count) $($s.Sum)"`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "SPIKE_DIR="+profileDir)
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("unexpected output")
	}
	n, _ := strconv.Atoi(f[0])
	b, _ := strconv.ParseInt(f[1], 10, 64)
	return b, n, nil
}

// processSetByName is the total working set of the processes with this image name
// (for the Spotify desktop app, which is compared to: Spotify.exe).
func processSetByName(name string) (bytes int64, procs int, err error) {
	script := `$p = Get-Process -Name $env:SPIKE_NAME -ErrorAction SilentlyContinue; $s = ($p | Measure-Object -Property WorkingSet64 -Sum); "$($s.Count) $($s.Sum)"`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "SPIKE_NAME="+name)
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("unexpected output")
	}
	n, _ := strconv.Atoi(f[0])
	b, _ := strconv.ParseInt(f[1], 10, 64)
	return b, n, nil
}

// killTree ends the processes of this run's profile (our own children only: the profile
// directory is a temp directory made by this program).
func killTree(profileDir string) {
	if profileDir == "" {
		return
	}
	script := `Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($env:SPIKE_DIR) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "SPIKE_DIR="+profileDir)
	_ = cmd.Run()
}
