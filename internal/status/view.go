package status

import (
	"errors"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ardwiinoo/tunas/internal/sysstats"
)

// The pages of /status (PRD Fase 13). They are Telegram HTML: titles in <b>,
// details in <pre> blocks without emoji (so the columns line up). Quiet means
// healthy: a mark appears only on the line that has a problem, except the
// backup summary.

func esc(s string) string { return html.EscapeString(s) }

func (l Laptop) memBad() bool {
	return l.Stats != nil && l.Stats.PrivateMB > AgentMemWarn(l.Stats.Overlay)
}

func (l Laptop) cpuBad() bool {
	return l.Stats != nil && l.Stats.CPUPct >= WarnFactor*TargetAgentCPU
}

func (l Laptop) dot() string {
	if l.Online {
		return "🟢 online"
	}
	return "🔴 offline"
}

// laptopSummary is the three short lines of a laptop on the summary page.
func (d Data) laptopSummary(l Laptop) []string {
	out := []string{fmt.Sprintf("💻 <b>%s</b> · %s", esc(l.Name), l.dot())}
	switch {
	case l.Seen == nil:
		return append(out, "belum pernah tersambung")
	case !l.Online:
		seen := "terakhir terlihat " + clock(*l.Seen, d.Now, d.Loc)
		if with := seen + " (" + Rel(d.Now.Sub(*l.Seen)) + ")"; utf8.RuneCountInString(with) <= LineWidth {
			seen = with
		}
		return append(out, seen)
	}
	track := "pelacakan aktif"
	if l.Paused || (l.Stats != nil && l.Stats.Paused) {
		track = "pelacakan dijeda"
	}
	if l.Stats != nil && l.Stats.SyncAgeS >= 0 {
		out = append(out, fmt.Sprintf("sinkron %s · %s", Ago(time.Duration(l.Stats.SyncAgeS)*time.Second), track))
	} else {
		out = append(out, fmt.Sprintf("terlihat %s · %s", Ago(d.Now.Sub(*l.Seen)), track))
	}
	if l.Stats == nil {
		return out
	}
	s := *l.Stats
	ram, cpu := fmt.Sprintf("RAM %s MB", num(s.PrivateMB, 0)), fmt.Sprintf("CPU %s%%", num(s.CPUPct, 0))
	if s.CPUPct > 0 && s.CPUPct < 10 {
		cpu = fmt.Sprintf("CPU %s%%", num(s.CPUPct, 1))
	}
	if l.memBad() {
		ram += " ⚠️"
	}
	if l.cpuBad() {
		cpu += " ⚠️"
	}
	return append(out, fmt.Sprintf("%s · %s · antrean %d", ram, cpu, s.QueueAct+s.QueueWL))
}

func (d Data) serverSummary() string {
	s := d.Server
	ram := fmt.Sprintf("RAM %s MB", num(float64(s.MemBytes)/(1<<20), 0))
	if s.MemLimit > 0 {
		ram = fmt.Sprintf("RAM %s %s%%", Bar(s.MemPct()), num(s.MemPct(), 0))
	}
	if has(d.problems(), pServerMem) {
		ram += " ⚠️"
	}
	if strings.Contains(ram, "⚠️") { // keep the line within the phone width: CPU goes on its own line
		return fmt.Sprintf("🖥 Server · %s\nCPU %s%%", ram, num(s.CPUPct, 1))
	}
	return fmt.Sprintf("🖥 Server · %s · CPU %s%%", ram, num(s.CPUPct, 1))
}

func (d Data) vpsSummary() []string {
	if d.Host == nil {
		switch {
		case errors.Is(d.HostErr, sysstats.ErrHostStale):
			return []string{"🗄 VPS · data basi ⚠️"}
		case errors.Is(d.HostErr, sysstats.ErrHostEmpty):
			return []string{"🗄 VPS · data belum ada ⚠️"}
		case errors.Is(d.HostErr, sysstats.ErrHostBad):
			return []string{"🗄 VPS · data tidak terbaca ⚠️"}
		}
		return []string{"🗄 VPS · data belum diaktifkan"}
	}
	h := *d.Host
	bad := HostProblems(h, d.thr())
	line := fmt.Sprintf("🗄 VPS · RAM %s %s%%", Bar(h.MemPct()), num(h.MemPct(), 0))
	if h.MemPct() > d.thr().VPSRAM {
		line += " ⚠️"
	}
	out := []string{line}
	if dk, ok := worstDisk(h); ok {
		l := fmt.Sprintf("disk %s %d%%", Bar(float64(dk.UsedPct)), dk.UsedPct)
		if float64(dk.UsedPct) > d.thr().Disk {
			l += " ⚠️"
		}
		out = append(out, l)
	}
	for _, p := range bad {
		if strings.HasPrefix(p, "kontainer") {
			out = append(out, p+" ⚠️")
		}
	}
	return out
}

func worstDisk(h sysstats.Host) (sysstats.HostDisk, bool) {
	var w sysstats.HostDisk
	found := false
	for _, dk := range h.Disks {
		if !found || dk.UsedPct > w.UsedPct {
			w, found = dk, true
		}
	}
	return w, found
}

func (d Data) llmSummary() string {
	if !d.LLMEnabled {
		return "🤖 LLM · nonaktif"
	}
	l := fmt.Sprintf("🤖 LLM · %d / %d hari ini", d.LLMUsed, d.LLMCap)
	if has(d.problems(), pLLM) {
		l += " ⚠️"
	}
	return l
}

// backupSummary is the backup lines: always with a mark, also when all is well.
func (d Data) backupSummary() []string {
	var out []string
	ps := d.problems()
	if d.Host != nil && d.Host.Backup != nil {
		b := d.Host.Backup
		switch {
		case b.Count == 0 || b.LatestTS == 0:
			out = append(out, "💾 Backup · DB belum ada ⚠️")
		default:
			out = append(out, fmt.Sprintf("💾 Backup · DB %s %s", clock(time.Unix(b.LatestTS, 0), d.Now, d.Loc), Mark(!has(ps, pBackupDB))))
		}
	}
	if d.WLBackup.Known {
		l := "worklog belum pernah ⚠️"
		if d.WLBackup.Last != nil {
			l = fmt.Sprintf("worklog %s %s", dayText(*d.WLBackup.Last, d.Now, d.Loc), Mark(!has(ps, pBackupWorklog)))
		} else if d.WLBackup.Bad == "" {
			l = "worklog belum pernah"
		}
		if len(out) == 0 {
			l = "💾 Backup · " + l
		}
		out = append(out, l)
	}
	return out
}

func (d Data) header() []string {
	ps := d.problems()
	title := "🌱 Tunas — semua normal ✅"
	if len(ps) > 0 {
		title = fmt.Sprintf("🌱 Tunas — ⚠️ %d perhatian", len(ps))
	}
	out := []string{"<b>" + title + "</b>"}
	for _, p := range ps {
		out = append(out, "• "+esc(p.text))
	}
	return out
}

func (d Data) versionLine() string {
	return fmt.Sprintf("versi %s · server naik %s", esc(d.Version), Rel(time.Duration(d.Server.UptimeS)*time.Second))
}

func (d Data) updated() string { return "diperbarui " + d.Now.In(d.Loc).Format("15:04") }

// summary is the default page.
func (d Data) summary() string {
	lines := d.header()
	lines = append(lines, d.versionLine(), "")
	if len(d.Laptops) == 0 {
		lines = append(lines, "💻 belum ada perangkat", "tunas-server device create --name laptop")
	}
	for _, l := range d.Laptops {
		lines = append(lines, d.laptopSummary(l)...)
		lines = append(lines, "")
	}
	lines = append(lines, d.serverSummary())
	lines = append(lines, d.vpsSummary()...)
	lines = append(lines, d.llmSummary())
	if d.CreditsOn {
		lines = append(lines, fmt.Sprintf("🔎 Cari · %d / %d bulan ini", d.CreditsMonth, d.CreditsLimit))
	}
	lines = append(lines, d.backupSummary()...)
	lines = append(lines, "", d.updated())
	return strings.Join(lines, "\n")
}

// kv writes the rows of a <pre> block: a label column and the value; a row
// with an empty label continues the one above.
type kv struct{ k, v string }

func pre(width int, rows []kv) string {
	var b strings.Builder
	for _, r := range rows {
		if r.k == "" && r.v == "" {
			b.WriteString("\n")
			continue
		}
		fmt.Fprintf(&b, "%-*s%s\n", width, r.k, r.v)
	}
	return "<pre>" + esc(strings.TrimRight(b.String(), "\n")) + "</pre>"
}

func (d Data) laptopPage() string {
	if len(d.Laptops) == 0 {
		return "<b>💻 Laptop</b>\nbelum ada perangkat (tunas-server device create --name laptop)\n\n" + d.updated()
	}
	var parts []string
	for _, l := range d.Laptops {
		v := l.Version
		if v == "" {
			v = "?"
		}
		rows := []kv{{"Versi", v}}
		if l.Stats != nil {
			s := *l.Stats
			rows = append(rows, kv{"Naik", Rel(time.Duration(s.UptimeS) * time.Second)})
			mem := fmt.Sprintf("%s MB", num(s.PrivateMB, 0))
			if l.memBad() {
				mem += " (terlalu besar)"
			}
			rows = append(rows, kv{"RAM", mem},
				kv{"", fmt.Sprintf("ideal ≤ %s, peringatan > %s", num(AgentMemTarget(s.Overlay), 0), num(AgentMemWarn(s.Overlay), 0))},
				kv{"Kerja", fmt.Sprintf("%s MB (working set)", num(s.WorkingMB, 0))},
				kv{"Puncak", fmt.Sprintf("%s MB", num(s.PeakPrivMB, 0))})
			if s.CommitMB > 0 {
				rows = append(rows, kv{"Komit", fmt.Sprintf("%s MB", num(s.CommitMB, 0))}, kv{"", "dicadangkan, bukan RAM"})
			}
			cpu := fmt.Sprintf("%s%%", num(s.CPUPct, 1))
			if l.cpuBad() {
				cpu += " (terlalu tinggi)"
			}
			rows = append(rows, kv{"CPU", cpu}, kv{"", fmt.Sprintf("ideal < %s%%", num(TargetAgentCPU, 0))},
				kv{"Antrean", fmt.Sprintf("%d aktivitas, %d catatan", s.QueueAct, s.QueueWL)},
				kv{"Overlay", overlayWords[s.Overlay]})
			track := "aktif"
			if s.Paused || l.Paused {
				track = "dijeda"
			}
			rows = append(rows, kv{"Pelacakan", track})
			if s.SyncAgeS >= 0 {
				rows = append(rows, kv{"Sinkron", Ago(time.Duration(s.SyncAgeS) * time.Second)})
			} else {
				rows = append(rows, kv{"Sinkron", "belum pernah"})
			}
			if s.LastErr != "" {
				rows = append(rows, kv{"Gagal", errWords[s.LastErr]})
			}
			rows = append(rows, kv{"Statistik", Ago(d.Now.Sub(l.StatsAt))})
		} else {
			rows = append(rows, kv{"Statistik", "belum diterima"})
		}
		rows = append(rows, kv{"Event", fmt.Sprintf("%d tertunda di server", l.Pending)})
		if l.TokenExpires != nil {
			left := l.TokenExpires.Sub(d.Now)
			tok := fmt.Sprintf("%s lagi", Rel(left))
			if left <= 0 {
				tok = "sudah kedaluwarsa"
			}
			rows = append(rows, kv{"Token", tok})
		}
		head := fmt.Sprintf("<b>💻 %s</b> · %s", esc(l.Name), l.dot())
		if l.Seen != nil && !l.Online {
			head += fmt.Sprintf("\nterakhir terlihat %s (%s)", clock(*l.Seen, d.Now, d.Loc), Rel(d.Now.Sub(*l.Seen)))
		}
		parts = append(parts, head+"\n"+pre(10, rows))
	}
	return strings.Join(parts, "\n") + "\n" + d.updated()
}

var overlayWords = map[string]string{"off": "mati", "hidden": "tersembunyi", "visible": "terlihat", "": "?"}

var errWords = map[string]string{"network": "jaringan", "timeout": "timeout", "auth": "token ditolak", "server": "server error", "other": "lainnya"}

func (d Data) serverPage() string {
	s := d.Server
	mem := fmt.Sprintf("%s MB", num(float64(s.MemBytes)/(1<<20), 0))
	rows := []kv{{"Versi", s.Version}, {"Naik", Rel(time.Duration(s.UptimeS) * time.Second)}}
	if s.MemLimit > 0 {
		mem = fmt.Sprintf("%s / %s MB (%s%%)", num(float64(s.MemBytes)/(1<<20), 0), num(float64(s.MemLimit)/(1<<20), 0), num(s.MemPct(), 0))
	}
	rows = append(rows, kv{"RAM", mem}, kv{"", fmt.Sprintf("ideal ≤ %s MB", num(TargetServerMB, 0))})
	if !s.CgroupOK {
		rows = append(rows, kv{"", "cgroup tidak terbaca: ini memori Go"})
	}
	rows = append(rows, kv{"CPU", fmt.Sprintf("%s%%", num(s.CPUPct, 1))},
		kv{"Go heap", fmt.Sprintf("%s MB", num(s.GoHeapMB, 1))}, kv{"Go sys", fmt.Sprintf("%s MB", num(s.GoSysMB, 1))},
		kv{"Goroutine", fmt.Sprintf("%d", s.Goroutines)})
	if s.PoolMax > 0 || s.DBBytes > 0 {
		rows = append(rows, kv{"Database", Size(s.DBBytes)}, kv{"Koneksi", fmt.Sprintf("%d dari %d dipakai", s.PoolAcq, s.PoolMax)})
	}
	for _, t := range s.Tables {
		rows = append(rows, kv{"Tabel", fmt.Sprintf("%s %s", t.Name, Size(t.Bytes))})
	}
	if d.Holidays != "" {
		rows = append(rows, kv{"Libur", d.Holidays})
	}
	return "<b>🖥 Server Tunas</b>\n" + pre(10, rows) + "\n" + d.updated()
}

func (d Data) vpsPage() string {
	if d.Host == nil {
		lines := d.vpsSummary()
		return "<b>🗄 VPS</b>\n" + esc(strings.TrimPrefix(lines[0], "🗄 VPS · ")) + "\n\n" + d.updated()
	}
	h := *d.Host
	rows := []kv{
		{"RAM", fmt.Sprintf("%s / %s GB  %s%%", gb(h.MemTotalMB-h.MemAvailMB), gb(h.MemTotalMB), num(h.MemPct(), 0))},
		{"Swap", fmt.Sprintf("%s MB", num(float64(h.SwapUsedMB), 0))},
	}
	for _, dk := range h.Disks {
		rows = append(rows, kv{"Disk " + dk.Mount, fmt.Sprintf("%d%%  (%s GB bebas)", dk.UsedPct, num(dk.FreeGB, 0))})
	}
	cpus := "inti"
	rows = append(rows, kv{"Beban", fmt.Sprintf("%s · %s · %s", num(h.Load[0], 2), num(h.Load[1], 2), num(h.Load[2], 2))},
		kv{"", fmt.Sprintf("%d %s", max(h.CPUs, 1), cpus)},
		kv{"Naik", Rel(time.Duration(h.UptimeS) * time.Second)},
		kv{"Data", Ago(d.Now.Sub(time.Unix(h.TS, 0)))})
	out := "<b>🗄 VPS</b>\n" + pre(11, rows)
	if len(h.Containers) > 0 {
		w := 0
		for _, c := range h.Containers {
			w = max(w, len(c.Name))
		}
		var crow []kv
		for _, c := range h.Containers {
			mem := fmt.Sprintf("%s MB", num(c.MemMB, 0))
			if c.MemLimitMB > 0 {
				mem = fmt.Sprintf("%s / %s MB", num(c.MemMB, 0), num(c.MemLimitMB, 0))
			}
			if st := firstNonEmpty(c.Health, c.Status); st == "unhealthy" || (c.Status != "" && c.Status != "running") {
				mem += "  " + st
			}
			crow = append(crow, kv{c.Name, mem})
		}
		out += "\n<b>Kontainer</b>\n" + pre(w+2, crow)
	}
	if b := h.Backup; b != nil {
		var rows []kv
		if b.Count == 0 || b.LatestTS == 0 {
			rows = []kv{{"Terakhir", "belum pernah"}}
		} else {
			t := time.Unix(b.LatestTS, 0)
			rows = []kv{{"Terakhir", fmt.Sprintf("%s (%s lalu)", clock(t, d.Now, d.Loc), Rel(d.Now.Sub(t)))}, {"Ukuran", Size(b.LatestBytes)}}
			if b.PrevBytes > 0 {
				rows = append(rows, kv{"", "sebelumnya " + Size(b.PrevBytes)})
			}
			rows = append(rows, kv{"Berkas", fmt.Sprintf("%d", b.Count)}, kv{"Batas", fmt.Sprintf("%s jam", num(d.thr().BackupHours, 0))})
		}
		out += "\n<b>Backup DB</b>\n" + pre(10, rows)
	}
	return out + "\n" + d.updated()
}

func (d Data) llmPage() string {
	var rows []kv
	if !d.LLMEnabled {
		rows = []kv{{"LLM", "nonaktif"}, {"", "BIFROST_API_KEY / LLM_PRIMARY_MODEL belum diisi"}}
	} else {
		p, f, fail := d.LLM.Totals(d.Primary)
		rows = []kv{{"Hari ini", fmt.Sprintf("%d / %d permintaan", d.LLMUsed, d.LLMCap)},
			{"Utama", fmt.Sprintf("%d berhasil", p)}, {"Cadangan", fmt.Sprintf("%d berhasil", f)}, {"Gagal", fmt.Sprintf("%d", fail)}}
		for _, n := range d.LLM.Names(d.Primary) {
			m := d.LLM.Models[n]
			role := "cadangan"
			if n == d.Primary {
				role = "utama"
			}
			rows = append(rows, kv{}, kv{n, "(" + role + ")"}, kv{"", fmt.Sprintf("%d berhasil, %d gagal", m.OK, m.Fail)})
			if m.OK > 0 {
				rows = append(rows, kv{"", fmt.Sprintf("rata-rata %s dtk", num(float64(m.MS)/float64(m.OK)/1000, 1))})
			}
			var ks []string
			for k, c := range m.Kinds {
				ks = append(ks, fmt.Sprintf("%s %d", k, c))
			}
			sort.Strings(ks)
			if len(ks) > 0 {
				rows = append(rows, kv{"", strings.Join(ks, ", ")})
			}
		}
		if len(d.LLM.Names(d.Primary)) == 0 {
			rows = append(rows, kv{}, kv{"", "belum ada panggilan model hari ini"})
		}
	}
	out := "<b>🤖 LLM</b>\n" + pre(10, rows)
	if d.CreditsOn {
		out += fmt.Sprintf("\n<b>🔎 Pencarian web</b>\n%s", pre(10, []kv{
			{"Bulan ini", fmt.Sprintf("%d / %d", d.CreditsMonth, d.CreditsLimit)},
			{"Sisa", fmt.Sprintf("%d", max(d.CreditsLimit-d.CreditsMonth, 0))},
			{"Hari ini", fmt.Sprintf("%d kredit", d.CreditsDay)}}))
	}
	return out + "\n" + d.updated()
}

func (d Data) seriesPage() string {
	var rows []kv
	for _, s := range d.Last24h {
		if s.N == 0 {
			continue
		}
		rows = append(rows, kv{s.Label, ""}, kv{"", fmt.Sprintf("puncak %s%s · rata-rata %s%s", num(s.Max, 1), s.Unit, num(s.Avg, 1), s.Unit)})
	}
	if len(rows) == 0 {
		return "<b>📈 24 jam terakhir</b>\nBelum ada cuplikan (dicuplik tiap 5 menit sejak server naik).\n\n" + d.updated()
	}
	return "<b>📈 24 jam terakhir</b>\n" + pre(2, rows) + "\n" + d.updated()
}

// Render builds the text (Telegram HTML) of a view.
func (d Data) Render(view string) string {
	switch view {
	case ViewAgent:
		return d.laptopPage()
	case ViewServer:
		return d.serverPage()
	case ViewVPS:
		return d.vpsPage()
	case ViewLLM:
		return d.llmPage()
	case View24h:
		return d.seriesPage()
	}
	return d.summary()
}

// plainClock is clock() for the bubble.
func (d Data) plainSummary() []string {
	ps := d.problems()
	head := "Tunas: semua normal √"
	if len(ps) > 0 {
		head = fmt.Sprintf("Tunas: ! %d perhatian (lihat Telegram)", len(ps))
	}
	out := []string{head}
	s := d.Server
	ram := fmt.Sprintf("RAM %s MB", num(float64(s.MemBytes)/(1<<20), 0))
	if s.MemLimit > 0 {
		ram = fmt.Sprintf("RAM %s%%", num(s.MemPct(), 0))
	}
	out = append(out, fmt.Sprintf("Server: %s · CPU %s%%", ram, num(s.CPUPct, 1)))
	switch {
	case d.Host != nil:
		l := fmt.Sprintf("VPS: RAM %s%%", num(d.Host.MemPct(), 0))
		if dk, ok := worstDisk(*d.Host); ok {
			l += fmt.Sprintf(" · disk %d%%", dk.UsedPct)
		}
		out = append(out, l)
	case errors.Is(d.HostErr, sysstats.ErrHostOff):
		out = append(out, "VPS: data belum diaktifkan")
	default:
		out = append(out, "VPS: data tidak tersedia !")
	}
	if d.LLMEnabled {
		out = append(out, fmt.Sprintf("LLM: %d / %d hari ini", d.LLMUsed, d.LLMCap))
	} else {
		out = append(out, "LLM: nonaktif")
	}
	var bk []string
	if d.Host != nil && d.Host.Backup != nil && d.Host.Backup.LatestTS > 0 {
		bk = append(bk, fmt.Sprintf("DB %s %s", clock(time.Unix(d.Host.Backup.LatestTS, 0), d.Now, d.Loc), plainMark(!has(ps, pBackupDB))))
	} else if d.Host != nil && d.Host.Backup != nil {
		bk = append(bk, "DB belum ada !")
	}
	if d.WLBackup.Known && d.WLBackup.Last != nil {
		bk = append(bk, fmt.Sprintf("worklog %s %s", dayText(*d.WLBackup.Last, d.Now, d.Loc), plainMark(!has(ps, pBackupWorklog))))
	}
	if len(bk) > 0 {
		out = append(out, "Backup: "+strings.Join(bk, " · "))
	}
	return out
}

func plainMark(ok bool) string {
	if ok {
		return "√"
	}
	return "!"
}
