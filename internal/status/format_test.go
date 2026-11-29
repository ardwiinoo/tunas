package status

import (
	"errors"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ardwiinoo/tunas/internal/agentstats"
	"github.com/ardwiinoo/tunas/internal/llmstats"
	"github.com/ardwiinoo/tunas/internal/store"
	"github.com/ardwiinoo/tunas/internal/sysstats"
)

var day = time.Date(2026, 11, 29, 6, 52, 30, 0, time.UTC) // a Sunday morning

func at(h, m int) time.Time { return time.Date(2026, 11, 29, h, m, 0, 0, time.UTC) }

// healthyData is the PRD's example: everything normal.
func healthyData() Data {
	seen := day.Add(-8 * time.Second)
	exp := day.AddDate(0, 0, 179)
	ws := time.Date(2026, 11, 27, 15, 10, 0, 0, time.UTC)
	return Data{
		Now: day, Loc: time.UTC, Version: "55f53bb",
		Server: sysstats.Server{Version: "55f53bb", UptimeS: 70, CgroupOK: true, MemBytes: 10 << 20, MemLimit: 128 << 20, CPUPct: 0.4,
			Goroutines: 25, PoolAcq: 0, PoolMax: 4, DBBytes: 12 << 20, Tables: []store.TableSize{{Name: "activity_buckets", Bytes: 9 << 20}}},
		Laptops: []Laptop{{Name: "Laptop-victus", Seen: &seen, Online: true, Version: "main-22a0ad7", TokenExpires: &exp,
			Stats: &agentstats.Stats{TS: day.Unix() - 20, Version: "main-22a0ad7", UptimeS: 3*3600 + 12*60, PrivateMB: 58, CommitMB: 52, PeakPrivMB: 60,
				WorkingMB: 68, CPUPct: 0, Goroutines: 18, QueueAct: 3, SyncAgeS: 60, Overlay: "hidden"},
			StatsAt: day.Add(-20 * time.Second)}},
		Host: &sysstats.Host{TS: day.Unix() - 60, UptimeS: 4 * 86400, CPUs: 1, MemTotalMB: 2000, MemUsedMB: 800, MemAvailMB: 1200, SwapUsedMB: 24,
			Load:  [3]float64{0.13, 0.22, 0.09},
			Disks: []sysstats.HostDisk{{Mount: "/", UsedPct: 12, FreeGB: 50}},
			Containers: []sysstats.HostContainer{{Name: "tunas", Status: "running", Health: "healthy", MemMB: 10, MemLimitMB: 128},
				{Name: "bifrost", Status: "running", MemMB: 153}},
			Backup: &sysstats.HostBackup{LatestTS: at(3, 15).Unix(), LatestBytes: 24 << 20, PrevBytes: 23 << 20, Count: 7}},
		LLMEnabled: true, Primary: "groq/a", LLMUsed: 0, LLMCap: 30,
		CreditsOn: true, CreditsMonth: 7, CreditsDay: 0, CreditsLimit: 1000,
		WLBackup: WorklogBackup{Known: true, Last: &ws}, Holidays: "cache 5 hari 21 jam",
	}
}

// plain strips Telegram HTML to what a phone shows.
func plain(s string) string {
	return html.UnescapeString(regexp.MustCompile(`</?(b|pre)>`).ReplaceAllString(s, ""))
}

func TestSummaryAllNormal(t *testing.T) {
	want := strings.Join([]string{
		"<b>🌱 Tunas — semua normal ✅</b>",
		"versi 55f53bb · server naik 1 mnt",
		"",
		"💻 <b>Laptop-victus</b> · 🟢 online",
		"sinkron 1 mnt lalu · pelacakan aktif",
		"RAM 58 MB · CPU 0% · antrean 3",
		"",
		"🖥 Server · RAM ▰▱▱▱▱ 8% · CPU 0,4%",
		"🗄 VPS · RAM ▰▰▱▱▱ 40%",
		"disk ▰▱▱▱▱ 12%",
		"🤖 LLM · 0 / 30 hari ini",
		"🔎 Cari · 7 / 1000 bulan ini",
		"💾 Backup · DB 03:15 ✅",
		"worklog 27 Nov ✅",
		"",
		"diperbarui 06:52",
	}, "\n")
	if got := healthyData().Render(ViewAll); got != want {
		t.Fatalf("summary:\n%s\nwant:\n%s", got, want)
	}
}

func TestSummaryOneProblemBackupTooOld(t *testing.T) {
	d := healthyData()
	d.Host.Backup.LatestTS = day.Add(-50 * time.Hour).Unix()
	got := d.Render(ViewAll)
	for _, want := range []string{"<b>🌱 Tunas — ⚠️ 1 perhatian</b>\n• Backup DB terakhir 2 hari lalu\nversi 55f53bb", "💾 Backup · DB 27 Nov 04:52 ⚠️\nworklog 27 Nov ✅"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "semua normal") {
		t.Error("says all normal with a problem")
	}
	// the threshold is a setting: 36 hours by default, the owner may change it
	d.Host.Backup.LatestTS = day.Add(-30 * time.Hour).Unix()
	if len(d.Problems()) != 0 {
		t.Errorf("a 30-hour-old backup is within 36 hours: %v", d.Problems())
	}
	d.Host.Backup.LatestTS = day.Add(-37 * time.Hour).Unix()
	if p := d.Problems(); len(p) != 1 || p[0] != "Backup DB terakhir 1 jam lalu" && p[0] != "Backup DB terakhir 37 jam lalu" {
		t.Errorf("37 hours: %v", p)
	}
	d.T = DefaultThresholds()
	d.T.BackupHours = 48
	if len(d.Problems()) != 0 {
		t.Errorf("37 hours is within a 48-hour limit: %v", d.Problems())
	}
}

func TestSummaryThreeProblems(t *testing.T) {
	d := healthyData()
	off := day.Add(-(16*time.Hour + 32*time.Minute)) // 14:20 yesterday
	d.Laptops[0].Online, d.Laptops[0].Seen = false, &off
	d.Host.Backup.Count, d.Host.Backup.LatestTS = 0, 0
	d.Host.Containers[0].Health = "unhealthy"
	got := d.Render(ViewAll)
	for _, want := range []string{
		"⚠️ 3 perhatian</b>",
		"• Laptop offline sejak kemarin 14:20",
		"• VPS: kontainer tunas unhealthy",
		"• Backup DB belum pernah jalan",
		"💻 <b>Laptop-victus</b> · 🔴 offline\nterakhir terlihat kemarin 14:20",
		"kontainer tunas unhealthy ⚠️",
		"💾 Backup · DB belum ada ⚠️",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// a laptop that is off shows no RAM line (the numbers would be old)
	if strings.Contains(got, "antrean") {
		t.Errorf("an offline laptop shows its numbers:\n%s", got)
	}
}

func TestOfflineLaptopSinceTime(t *testing.T) {
	d := healthyData()
	off := at(5, 40)
	d.Laptops[0].Online, d.Laptops[0].Seen = false, &off
	if p := d.Problems(); len(p) != 1 || p[0] != "Laptop offline sejak 05:40" {
		t.Fatalf("problems = %v", p)
	}
	// never connected: nothing to be alarmed about, and it says so
	d.Laptops[0].Seen = nil
	if len(d.Problems()) != 0 || !strings.Contains(d.Render(ViewAll), "belum pernah tersambung") {
		t.Fatalf("never connected:\n%s", d.Render(ViewAll))
	}
}

func TestAgentMemoryUsesTheWarningLimitNotTheIdeal(t *testing.T) {
	d := healthyData()
	d.Laptops[0].Stats.PrivateMB = 58 // above the ideal of 40, below the warning limit of 80
	if len(d.Problems()) != 0 || strings.Contains(d.Render(ViewAll), "⚠️") {
		t.Fatalf("58 MB must not be marked:\n%s", d.Render(ViewAll))
	}
	d.Laptops[0].Stats.PrivateMB = 80 // exactly at the limit: still fine
	if len(d.Problems()) != 0 {
		t.Fatalf("80 MB is the limit, not over it: %v", d.Problems())
	}
	d.Laptops[0].Stats.PrivateMB = 90
	got := d.Render(ViewAll)
	if p := d.Problems(); len(p) != 1 || p[0] != "RAM Laptop 90 MB (batas 80)" {
		t.Fatalf("90 MB: %v", p)
	}
	if !strings.Contains(got, "RAM 90 MB ⚠️ · CPU 0%") {
		t.Fatalf("the RAM figure is not marked:\n%s", got)
	}
	// the overlay visible allows far more (ideal 160, limit 320)
	d.Laptops[0].Stats.PrivateMB, d.Laptops[0].Stats.Overlay = 300, "visible"
	if len(d.Problems()) != 0 {
		t.Fatalf("300 MB with the overlay visible: %v", d.Problems())
	}
	d.Laptops[0].Stats.PrivateMB = 330
	if len(d.Problems()) != 1 {
		t.Fatal("330 MB with the overlay visible is over the limit")
	}
	// the ideal and the limit are both on the detail page
	d.Laptops[0].Stats.PrivateMB, d.Laptops[0].Stats.Overlay = 58, "hidden"
	if page := plain(d.Render(ViewAgent)); !strings.Contains(page, "ideal ≤ 40, peringatan > 80") {
		t.Fatalf("the ideal is missing from the detail page:\n%s", page)
	}
	// CPU: marked at twice the 1% target
	d.Laptops[0].Stats.CPUPct = 1.5
	if len(d.Problems()) != 0 {
		t.Fatalf("1,5%% CPU is not a problem: %v", d.Problems())
	}
	d.Laptops[0].Stats.CPUPct = 2
	if p := d.Problems(); len(p) != 1 || p[0] != "CPU Laptop 2% (batas 2%)" {
		t.Fatalf("2%% CPU: %v", p)
	}
}

func TestVPSStates(t *testing.T) {
	d := healthyData()
	d.Host, d.HostErr = nil, sysstats.ErrHostOff
	got := d.Render(ViewAll)
	if len(d.Problems()) != 0 || !strings.Contains(got, "🗄 VPS · data belum diaktifkan") || strings.Contains(got, "HOST_STATS_FILE") {
		t.Fatalf("not set up is not a problem, and no jargon:\n%s", got)
	}
	if strings.Contains(got, "💾 Backup · DB") {
		t.Fatal("a database backup line without VPS data")
	}
	d.HostErr, d.HostTS = errors.Join(sysstats.ErrHostStale, errors.New("14m0s old")), day.Add(-14*time.Minute).Unix()
	got = d.Render(ViewAll)
	if p := d.Problems(); len(p) != 1 || p[0] != "Data VPS basi (14 mnt)" {
		t.Fatalf("stale: %v", p)
	}
	if !strings.Contains(got, "🗄 VPS · data basi ⚠️") {
		t.Fatalf("stale summary:\n%s", got)
	}
	d.HostErr = sysstats.ErrHostEmpty
	if p := d.Problems(); len(p) != 1 || !strings.Contains(p[0], "belum ada") {
		t.Fatalf("missing file: %v", p)
	}
	d.HostErr = sysstats.ErrHostBad
	if p := d.Problems(); len(p) != 1 || !strings.Contains(p[0], "tidak terbaca") {
		t.Fatalf("bad file: %v", p)
	}
}

func TestVPSThresholds(t *testing.T) {
	d := healthyData()
	d.Host.MemAvailMB = 200 // 90% used
	d.Host.Disks[0].UsedPct = 90
	got := d.Render(ViewAll)
	for _, want := range []string{"VPS: RAM 90%", "VPS: disk / 90%", "🗄 VPS · RAM ▰▰▰▰▰ 90% ⚠️\ndisk ▰▰▰▰▰ 90% ⚠️"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	d = healthyData()
	d.Host.MemAvailMB = 300 // 85%: not over
	if len(d.Problems()) != 0 {
		t.Errorf("85%% is the limit: %v", d.Problems())
	}
	// the worst of several disks is shown
	d.Host.Disks = []sysstats.HostDisk{{Mount: "/", UsedPct: 12}, {Mount: "/srv", UsedPct: 61}}
	if got := d.Render(ViewAll); !strings.Contains(got, "disk ▰▰▰▰▱ 61%") {
		t.Errorf("the fullest disk is not shown:\n%s", got)
	}
}

func TestBackupShrunkAndWorklogBackup(t *testing.T) {
	d := healthyData()
	d.Host.Backup.PrevBytes, d.Host.Backup.LatestBytes = 100<<20, 40<<20
	if p := d.Problems(); len(p) != 1 || p[0] != "Backup DB menyusut: 40 dari 100 MB" {
		t.Fatalf("shrunk: %v", p)
	}
	d.Host.Backup.LatestBytes = 51 << 20 // more than half: normal variation
	if len(d.Problems()) != 0 {
		t.Fatalf("51%% of the previous size is fine: %v", d.Problems())
	}
	d.Host.Backup.PrevBytes = 0 // nothing to compare with
	d.Host.Backup.LatestBytes = 1
	if len(d.Problems()) != 0 {
		t.Fatalf("a first backup: %v", d.Problems())
	}
	// an older script without the backup field: not watched, no line
	d = healthyData()
	d.Host.Backup = nil
	got := d.Render(ViewAll)
	if len(d.Problems()) != 0 || strings.Contains(got, "DB ") || !strings.Contains(got, "💾 Backup · worklog 27 Nov ✅") {
		t.Fatalf("no backup field:\n%s", got)
	}
	// the worklog backup is stuck
	d.WLBackup.Bad = "2026-11 conflict"
	if p := d.Problems(); len(p) != 1 || p[0] != "Backup worklog macet (2026-11)" {
		t.Fatalf("stuck: %v", p)
	}
	if got := d.Render(ViewAll); !strings.Contains(got, "worklog 27 Nov ⚠️") {
		t.Fatalf("worklog mark:\n%s", got)
	}
	// worklog backup never ran
	d = healthyData()
	d.WLBackup = WorklogBackup{Known: true}
	if got := d.Render(ViewAll); !strings.Contains(got, "worklog belum pernah") || len(d.Problems()) != 0 {
		t.Fatalf("never synced:\n%s", got)
	}
}

func TestTokenAndServerAndLLMProblems(t *testing.T) {
	d := healthyData()
	exp := day.Add(5*24*time.Hour + 2*time.Hour)
	d.Laptops[0].TokenExpires = &exp
	if p := d.Problems(); len(p) != 1 || p[0] != "Token Laptop habis 5 hari lagi" {
		// 5 days 2 hours is under 48 hours? no: Rel gives "5 hari"
		t.Fatalf("token: %v", p)
	}
	past := day.Add(-time.Hour)
	d.Laptops[0].TokenExpires = &past
	if p := d.Problems(); len(p) != 1 || p[0] != "Token Laptop sudah kedaluwarsa" {
		t.Fatalf("expired token: %v", p)
	}
	d = healthyData()
	d.Server.MemBytes = 110 << 20 // 86% of 128 MB
	got := d.Render(ViewAll)
	if p := d.Problems(); len(p) != 1 || p[0] != "RAM server 86% dari batas" || !strings.Contains(got, "RAM ▰▰▰▰▰ 86% ⚠️") {
		t.Fatalf("server memory: %v\n%s", p, got)
	}
	d.Server.MemBytes = 70 << 20 // above the ideal of 60 MB, well within the limit
	if len(d.Problems()) != 0 {
		t.Fatalf("70 MB of 128 MB is fine: %v", d.Problems())
	}
	d = healthyData()
	d.LLMUsed = 25 // 83% of 30
	if p := d.Problems(); len(p) != 1 || p[0] != "LLM 83% dari batas hari ini" || !strings.Contains(d.Render(ViewAll), "🤖 LLM · 25 / 30 hari ini ⚠️") {
		t.Fatalf("LLM: %v", p)
	}
	d = healthyData()
	d.LLMEnabled = false
	if !strings.Contains(d.Render(ViewAll), "🤖 LLM · nonaktif") || len(d.Problems()) != 0 {
		t.Fatal("LLM off")
	}
}

func TestSummaryLinesFitAPhoneAndTheMessageFitsTelegram(t *testing.T) {
	d := healthyData()
	long := day.Add(-300 * time.Hour)
	d.Laptops[0].Name = "Laptop-kantor-lantai-tiga-gedung-b"
	d.Laptops[0].Online, d.Laptops[0].Seen = false, &long
	d.Laptops[0].TokenExpires = &long
	d.Host.Containers[0].Name = "kontainer-dengan-nama-yang-sangat-panjang"
	d.Host.Containers[0].Health = "unhealthy"
	d.Host.Backup.PrevBytes, d.Host.Backup.LatestBytes = 1000<<20, 1<<20
	d.Host.Backup.LatestTS = long.Unix()
	d.WLBackup.Bad = "2026-11 conflict"
	d.Server.MemBytes = 120 << 20
	d.LLMUsed = 29
	for _, d := range []Data{healthyData(), d} {
		for i, line := range strings.Split(plain(d.Render(ViewAll)), "\n") {
			// the titles hold the owner's own short names; every other line is held to the width
			if strings.HasPrefix(line, "💻") || strings.HasPrefix(line, "kontainer ") {
				continue
			}
			if n := utf8.RuneCountInString(line); n > LineWidth {
				t.Errorf("line %d has %d characters (max %d): %q", i, n, LineWidth, line)
			}
		}
		for _, v := range []string{ViewAll, ViewAgent, ViewServer, ViewVPS, ViewLLM, View24h} {
			if n := utf8.RuneCountInString(d.Render(v)); n > 4096 {
				t.Errorf("view %q is %d characters", v, n)
			}
		}
	}
}

func TestSummaryHasNoTechnicalTermsAndNoMarksWhenHealthy(t *testing.T) {
	got := healthyData().Render(ViewAll)
	for _, bad := range []string{"goroutine", "Goroutine", "koneksi", "swap", "Swap", "beban", "Beban", "load", "heap", "cgroup", "tabel", "working set"} {
		if strings.Contains(got, bad) {
			t.Errorf("the summary uses %q", bad)
		}
	}
	// quiet means healthy: the only marks of a healthy summary are in the title and the backup lines
	rest := strings.Join(strings.Split(got, "\n")[1:], "\n")
	rest = strings.NewReplacer("DB 03:15 ✅", "", "worklog 27 Nov ✅", "").Replace(rest)
	if strings.ContainsAny(rest, "✅⚠🔴") {
		t.Errorf("a mark on a healthy line:\n%s", got)
	}
}

func TestBar(t *testing.T) {
	for pct, want := range map[float64]string{0: "▱▱▱▱▱", 0.4: "▰▱▱▱▱", 1: "▰▱▱▱▱", 20: "▰▱▱▱▱", 20.1: "▰▰▱▱▱", 21: "▰▰▱▱▱", 40: "▰▰▱▱▱", 41: "▰▰▰▱▱",
		60: "▰▰▰▱▱", 80: "▰▰▰▰▱", 81: "▰▰▰▰▰", 100: "▰▰▰▰▰", 130: "▰▰▰▰▰", -5: "▱▱▱▱▱"} {
		if got := Bar(pct); got != want {
			t.Errorf("Bar(%v) = %s, want %s", pct, got, want)
		}
	}
}

func TestRelativeTimeAndSizes(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0 dtk", 59 * time.Second: "59 dtk", time.Minute: "1 mnt", 14 * time.Minute: "14 mnt",
		time.Hour: "1 jam", 72 * time.Minute: "1 jam 12 mnt", 3 * time.Hour: "3 jam", 47*time.Hour + 59*time.Minute: "47 jam 59 mnt",
		48 * time.Hour: "2 hari", 4 * 24 * time.Hour: "4 hari", -time.Second: "0 dtk"} {
		if got := Rel(d); got != want {
			t.Errorf("Rel(%v) = %q, want %q", d, got, want)
		}
	}
	if Ago(time.Minute) != "1 mnt lalu" {
		t.Error("Ago")
	}
	for b, want := range map[int64]string{0: "0 B", 900: "900 B", 1024: "1 KB", 24 << 20: "24 MB", 3 << 30: "3 GB", 1900 << 20: "1,9 GB"} {
		if got := Size(b); got != want {
			t.Errorf("Size(%d) = %q, want %q", b, got, want)
		}
	}
	if num(0.4, 1) != "0,4" || num(8, 0) != "8" || num(1.50, 2) != "1,5" {
		t.Error("the decimal comma")
	}
}

func emoji(r rune) bool {
	return r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) || r == 0xFE0F || (r >= 0x25A0 && r <= 0x25FF) || (r >= 0x2B00 && r <= 0x2BFF)
}

func TestDetailPagesKeepEmojiOutOfTheColumns(t *testing.T) {
	d := healthyData()
	d.Laptops[0].Stats.LastErr = "network"
	d.LLM = llmstats.Day{Models: map[string]llmstats.Model{"groq/a": {OK: 10, MS: 12000}, "or/b": {OK: 2, Fail: 1, MS: 2000, Kinds: map[string]int{"llm_quota": 1}}}}
	d.LLMUsed = 12
	d.Last24h = []Series{{Label: "Server Tunas memori", Unit: " MB", Max: 38, Avg: 30, N: 10}, {Label: "Laptop CPU", Unit: "%", Max: 3, Avg: 0.4, N: 10}}
	pre := regexp.MustCompile(`(?s)<pre>(.*?)</pre>`)
	for _, v := range []string{ViewAgent, ViewServer, ViewVPS, ViewLLM, View24h} {
		out := d.Render(v)
		blocks := pre.FindAllStringSubmatch(out, -1)
		if len(blocks) == 0 {
			t.Errorf("view %s has no <pre> block:\n%s", v, out)
		}
		for _, b := range blocks {
			if strings.IndexFunc(b[1], emoji) >= 0 {
				t.Errorf("view %s has an emoji or symbol inside <pre>:\n%s", v, b[1])
			}
		}
		if !strings.Contains(out, "diperbarui 06:52") {
			t.Errorf("view %s lacks the time", v)
		}
		if strings.Count(out, "<pre>") != strings.Count(out, "</pre>") || strings.Count(out, "<b>") != strings.Count(out, "</b>") {
			t.Errorf("view %s has unbalanced tags", v)
		}
	}
}

func TestLaptopPageRows(t *testing.T) {
	d := healthyData()
	d.Laptops[0].Stats.LastErr = "network"
	got := plain(d.Render(ViewAgent))
	for _, want := range []string{
		"💻 Laptop-victus · 🟢 online",
		"Versi     main-22a0ad7",
		"Naik      3 jam 12 mnt",
		"RAM       58 MB",
		"          ideal ≤ 40, peringatan > 80",
		"Kerja     68 MB (working set)",
		"Puncak    60 MB",
		"Komit     52 MB",
		"CPU       0%",
		"Antrean   3 aktivitas, 0 catatan",
		"Overlay   tersembunyi",
		"Pelacakan aktif",
		"Sinkron   1 mnt lalu",
		"Gagal     jaringan",
		"Statistik 20 dtk lalu",
		"Token     179 hari lagi",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestVPSAndServerPages(t *testing.T) {
	d := healthyData()
	vps := plain(d.Render(ViewVPS))
	for _, want := range []string{
		"RAM        0,8 / 2 GB  40%", "Disk /     12%  (50 GB bebas)", "Beban      0,13 · 0,22 · 0,09", "1 inti", "Naik       4 hari",
		"tunas    10 / 128 MB", "bifrost  153 MB", "Backup DB", "Terakhir  03:15 (3 jam 37 mnt lalu)", "Ukuran    24 MB", "sebelumnya 23 MB", "Berkas    7", "Batas     36 jam",
	} {
		if !strings.Contains(vps, want) {
			t.Errorf("VPS page lacks %q:\n%s", want, vps)
		}
	}
	srv := plain(d.Render(ViewServer))
	for _, want := range []string{"RAM       10 / 128 MB (8%)", "ideal ≤ 60 MB", "CPU       0,4%", "Goroutine 25", "Database  12 MB", "Koneksi   0 dari 4 dipakai", "Tabel     activity_buckets 9 MB", "Libur     cache 5 hari 21 jam"} {
		if !strings.Contains(srv, want) {
			t.Errorf("server page lacks %q:\n%s", want, srv)
		}
	}
	d.Server.CgroupOK = false
	if !strings.Contains(d.Render(ViewServer), "cgroup tidak terbaca") {
		t.Error("the cgroup warning is gone")
	}
}

func TestNothingFromTheAgentIsInjectedIntoTheMessage(t *testing.T) {
	d := healthyData()
	d.Version = "<b>x</b>&"
	d.Laptops[0].Name = "<i>nama</i>"
	d.Laptops[0].Version = "<script>"
	d.Laptops[0].Stats.Version = "<pre>"
	d.Laptops[0].Stats.LastErr = "<a href=x>"
	for _, v := range []string{ViewAll, ViewAgent} {
		out := d.Render(v)
		for _, raw := range []string{"<i>nama", "<script>", "<a href", "<b>x</b>&"} {
			if strings.Contains(out, raw) {
				t.Errorf("view %q lets %q through unescaped:\n%s", v, raw, out)
			}
		}
	}
	// free text of the agent (its last error) is a fixed word, never the text it sent
	if out := d.Render(ViewAgent); strings.Contains(out, "href") {
		t.Errorf("the agent's error text reached the page:\n%s", out)
	}
}

func TestPlainSummaryForTheBubble(t *testing.T) {
	d := healthyData()
	got := strings.Join(d.plainSummary(), "\n")
	want := strings.Join([]string{
		"Tunas: semua normal √",
		"Server: RAM 8% · CPU 0,4%",
		"VPS: RAM 40% · disk 12%",
		"LLM: 0 / 30 hari ini",
		"Backup: DB 03:15 √ · worklog 27 Nov √",
	}, "\n")
	if got != want {
		t.Fatalf("plain summary:\n%s\nwant:\n%s", got, want)
	}
	if strings.ContainsAny(got, "✅⚠🌱🖥🗄🤖💾") || strings.Contains(got, "<") {
		t.Fatalf("the bubble font has no emoji and shows no tags:\n%s", got)
	}
	d.Host.Backup.LatestTS = day.Add(-60 * time.Hour).Unix()
	d.Host.Disks[0].UsedPct = 95
	got = strings.Join(d.plainSummary(), "\n")
	if !strings.HasPrefix(got, "Tunas: ! 2 perhatian") || !strings.Contains(got, "DB 26 Nov 18:52 !") {
		t.Fatalf("with problems:\n%s", got)
	}
	d.Host, d.HostErr = nil, sysstats.ErrHostOff
	if got := strings.Join(d.plainSummary(), "\n"); !strings.Contains(got, "VPS: data belum diaktifkan") {
		t.Fatalf("no VPS data:\n%s", got)
	}
}
