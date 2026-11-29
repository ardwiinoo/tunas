package status

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ardwiinoo/tunas/internal/sysstats"
)

// Problem kinds, so the pages can mark exactly the line a problem belongs to.
type problemKind int

const (
	pLaptopOffline problemKind = iota
	pLaptopMem
	pLaptopCPU
	pLaptopToken
	pServerMem
	pVPS
	pVPSData
	pLLM
	pBackupDB
	pBackupWorklog
)

type problem struct {
	kind problemKind
	text string // one plain-Indonesian line, at most LineWidth characters
}

// problems finds everything that needs attention, from the thresholds of 8g:
// memory against the warning limit (twice the target for the agent), not the
// ideal. Silent when all is well.
func (d Data) problems() []problem {
	var out []problem
	add := func(k problemKind, format string, a ...any) {
		out = append(out, problem{k, fitBullet(fmt.Sprintf(format, a...))})
	}
	for _, l := range d.Laptops {
		name := d.label(l)
		switch {
		case l.Seen != nil && !l.Online:
			add(pLaptopOffline, "%s offline sejak %s", name, clock(*l.Seen, d.Now, d.Loc))
		case l.Stats != nil:
			s := *l.Stats
			if warn := AgentMemWarn(s.Overlay); s.PrivateMB > warn {
				add(pLaptopMem, "RAM %s %s MB (batas %s)", name, num(s.PrivateMB, 0), num(warn, 0))
			}
			if warn := WarnFactor * TargetAgentCPU; s.CPUPct >= warn {
				add(pLaptopCPU, "CPU %s %s%% (batas %s%%)", name, num(s.CPUPct, 1), num(warn, 0))
			}
		}
		if l.TokenExpires != nil {
			switch left := l.TokenExpires.Sub(d.Now); {
			case left <= 0:
				add(pLaptopToken, "Token %s sudah kedaluwarsa", name)
			case left <= TokenWarnDays*24*time.Hour:
				add(pLaptopToken, "Token %s habis %s lagi", name, Rel(left))
			}
		}
	}
	s := d.Server
	switch {
	case s.MemLimit > 0 && s.MemPct() > d.thr().ServerMem:
		add(pServerMem, "RAM server %s%% dari batas", num(s.MemPct(), 0))
	case s.MemLimit <= 0 && float64(s.MemBytes)/(1<<20) > WarnFactor*TargetServerMB:
		add(pServerMem, "RAM server %s MB", num(float64(s.MemBytes)/(1<<20), 0))
	}
	switch {
	case d.Host != nil:
		for _, p := range HostProblems(*d.Host, d.thr()) {
			add(pVPS, "VPS: %s", p)
		}
		out = append(out, d.backupProblems()...)
	case errors.Is(d.HostErr, sysstats.ErrHostStale):
		if d.HostTS > 0 {
			add(pVPSData, "Data VPS basi (%s)", Rel(d.Now.Sub(time.Unix(d.HostTS, 0))))
		} else {
			add(pVPSData, "Data VPS basi")
		}
	case errors.Is(d.HostErr, sysstats.ErrHostEmpty):
		add(pVPSData, "Data VPS belum ada (cron?)")
	case errors.Is(d.HostErr, sysstats.ErrHostBad):
		add(pVPSData, "Data VPS tidak terbaca")
	}
	if d.LLMEnabled && d.LLMCap > 0 && d.LLMUsePct() > d.thr().LLM {
		add(pLLM, "LLM %s%% dari batas hari ini", num(d.LLMUsePct(), 0))
	}
	if d.WLBackup.Bad != "" {
		add(pBackupWorklog, "Backup worklog macet (%s)", strings.Fields(d.WLBackup.Bad)[0])
	}
	return out
}

// backupProblems checks the database backup folder reported by the VPS script.
func (d Data) backupProblems() []problem {
	b := d.Host.Backup
	if b == nil {
		return nil // an older script: the backup is not watched yet
	}
	if b.Count == 0 || b.LatestTS == 0 {
		return []problem{{pBackupDB, "Backup DB belum pernah jalan"}}
	}
	var out []problem
	age := d.Now.Sub(time.Unix(b.LatestTS, 0))
	if age.Hours() > d.thr().BackupHours {
		out = append(out, problem{pBackupDB, fitBullet("Backup DB terakhir " + Ago(age))})
	}
	if b.PrevBytes > 0 && float64(b.LatestBytes) < 0.5*float64(b.PrevBytes) {
		out = append(out, problem{pBackupDB, fitBullet(fmt.Sprintf("Backup DB menyusut: %s dari %s", strings.TrimSuffix(Size(b.LatestBytes), " MB"), Size(b.PrevBytes)))})
	}
	return out
}

// has reports whether a problem of the kind exists.
func has(ps []problem, k problemKind) bool {
	for _, p := range ps {
		if p.kind == k {
			return true
		}
	}
	return false
}

// Problems is the list of attention lines (for the alerts and tests).
func (d Data) Problems() []string {
	var out []string
	for _, p := range d.problems() {
		out = append(out, p.text)
	}
	return out
}

// label names a laptop in a problem line: just "Laptop" when it is the only
// one (as in the PRD), its own name when there are several.
func (d Data) label(l Laptop) string {
	if len(d.Laptops) == 1 {
		return "Laptop"
	}
	return l.Name
}
