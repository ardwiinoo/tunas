package kb

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

// corpus is 20 synthetic notes (no real data). id is the order of insertion, 1..20.
var corpus = []Content{
	{Title: "koneksi Postgres ditolak dari container", Error: "dial tcp 127.0.0.1:5432: connect: connection refused", Cause: "aplikasi memanggil localhost, bukan nama service", Solution: "pakai host postgres di DATABASE_URL", Tags: []string{"go", "docker", "postgres"}},
	{Title: "port sudah dipakai proses lain", Error: "listen tcp :8080: bind: address already in use", Cause: "proses lama masih hidup", Solution: "cari proses dengan netstat lalu hentikan, atau ganti port", Tags: []string{"go", "network"}},
	{Title: "sertifikat TLS kedaluwarsa", Error: "x509: certificate has expired or is not yet valid: current time 2026-12-06T10:00:00Z is after 2026-11-01T00:00:00Z", Cause: "sertifikat tidak diperbarui", Solution: "perbarui sertifikat dan mulai ulang caddy", Tags: []string{"tls", "caddy"}},
	{Title: "nil pointer dereference di handler", Error: "panic: runtime error: invalid memory address or nil pointer dereference\n[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x4a1b2c]", Cause: "field belum diinisialisasi", Solution: "periksa nil sebelum dipakai dan isi dependensi di konstruktor", Tags: []string{"go", "panic"}},
	{Title: "indeks di luar rentang", Error: "panic: runtime error: index out of range [5] with length 3", Cause: "slice lebih pendek dari dugaan", Solution: "cek len sebelum mengakses", Tags: []string{"go", "panic"}},
	{Title: "terlalu banyak berkas terbuka", Error: "accept tcp [::]:8080: accept4: too many open files", Cause: "batas ulimit rendah", Solution: "naikkan ulimit -n atau LimitNOFILE di systemd", Tags: []string{"linux", "go"}},
	{Title: "kunci unik ganda di tabel pengguna", Error: "ERROR: duplicate key value violates unique constraint \"users_email_key\" (SQLSTATE 23505)", Cause: "email yang sama didaftarkan dua kali", Solution: "tangkap kode 23505 dan balas dengan pesan ramah", Tags: []string{"postgres", "sql"}},
	{Title: "izin ditolak membaca berkas konfigurasi", Error: "open /srv/tunas/config.yaml: permission denied", Cause: "pemilik berkas root", Solution: "chown ke pengguna aplikasi atau chmod 640", Tags: []string{"linux", "permission"}},
	{Title: "kontainer keluar dengan kode 137", Error: "container exited with code 137 (OOMKilled)", Cause: "memori kontainer habis", Solution: "naikkan mem_limit atau kurangi pemakaian memori", Tags: []string{"docker", "memory"}},
	{Title: "DNS tidak bisa menemukan host", Error: "dial tcp: lookup api.example.com on 127.0.0.53:53: no such host", Cause: "resolver tidak jalan", Solution: "periksa resolv.conf dan systemd-resolved", Tags: []string{"network", "dns"}},
	{Title: "konteks melewati batas waktu", Error: "context deadline exceeded (Client.Timeout exceeded while awaiting headers)", Cause: "server lambat", Solution: "naikkan timeout klien atau perbaiki server", Tags: []string{"go", "http"}},
	{Title: "git menolak push karena non fast forward", Error: "! [rejected] main -> main (non-fast-forward)\nerror: failed to push some refs to 'origin'", Cause: "cabang jauh lebih baru", Solution: "git pull --rebase lalu push lagi", Tags: []string{"git"}},
	{Title: "npm gagal menyelesaikan dependensi", Error: "npm ERR! code ERESOLVE\nnpm ERR! ERESOLVE unable to resolve dependency tree", Cause: "versi peer bentrok", Solution: "pakai --legacy-peer-deps atau samakan versi", Tags: []string{"node", "npm"}},
	{Title: "modul Go tidak ditemukan", Error: "go: github.com/example/lib@v1.2.3: reading go.sum: missing go.sum entry", Cause: "go.sum belum diperbarui", Solution: "jalankan go mod tidy", Tags: []string{"go", "modules"}},
	{Title: "CORS memblokir permintaan", Error: "Access to fetch at 'https://api.example.com/x' from origin 'https://app.example.com' has been blocked by CORS policy", Cause: "header Access-Control-Allow-Origin tidak ada", Solution: "tambahkan header CORS di server", Tags: []string{"web", "cors"}},
	{Title: "disk penuh saat menulis log", Error: "write /var/log/app.log: no space left on device", Cause: "partisi penuh", Solution: "bersihkan log lama dan atur logrotate", Tags: []string{"linux", "disk"}},
	{Title: "migrasi Postgres gagal karena izin ekstensi", Error: "ERROR: permission denied to create extension \"pg_trgm\"\nHINT: Must be superuser to create this extension.", Cause: "peran aplikasi bukan superuser", Solution: "jalankan CREATE EXTENSION sekali sebagai superuser", Tags: []string{"postgres", "migration"}},
	{Title: "token Telegram ditolak", Error: "telegram: Unauthorized (401): Not Found", Cause: "token bot salah", Solution: "buat ulang token lewat BotFather dan perbarui .env", Tags: []string{"telegram", "bot"}},
	{Title: "build Windows gagal karena cgo", Error: "cgo: C compiler \"gcc\" not found: exec: \"gcc\": executable file not found in %PATH%", Cause: "tidak ada kompilator C", Solution: "set CGO_ENABLED=0 atau pasang mingw", Tags: []string{"go", "windows"}},
}

func newKB(t *testing.T) (*Service, *bytes.Buffer) {
	t.Helper()
	db := storetest.New(t)
	var logs bytes.Buffer
	return &Service{DB: db, Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}, &logs
}

func load(t *testing.T, s *Service, entries []Content) []Entry {
	t.Helper()
	var out []Entry
	for _, c := range entries {
		rc, _ := RedactFields(Fields{Title: c.Title, Error: c.Error, Cause: c.Cause, Solution: c.Solution, Project: c.Project, Tags: c.Tags})
		chk, err := (Content{Title: rc.Title, Error: rc.Error, Cause: rc.Cause, Solution: rc.Solution, Project: rc.Project, Tags: rc.Tags}).Check()
		if err != nil {
			t.Fatalf("corpus entry %q: %v", c.Title, err)
		}
		e, err := s.Create(context.Background(), chk)
		if err != nil {
			t.Fatalf("create %q: %v", c.Title, err)
		}
		out = append(out, e)
	}
	return out
}

func titles(hits []Hit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, fmt.Sprintf("%s (%.2f)", h.Entry.Title, h.Match))
	}
	return out
}

// queries: a variant of a saved error must find it first.
var variants = []struct {
	query string
	want  int // index in the corpus
}{
	{"dial tcp 10.1.2.3:5432: connect: connection refused", 0},
	{"2026/12/06 11:00:01 db: dial tcp 192.168.9.9:5433: connect: connection refused", 0},
	{"listen tcp :9090: bind: address already in use", 1},
	{"listen tcp 0.0.0.0:3000: bind: address already in use", 1},
	{"x509: certificate has expired or is not yet valid: current time 2027-03-01T10:00:00Z is after 2027-02-01T00:00:00Z", 2},
	{"panic: runtime error: invalid memory address or nil pointer dereference [signal SIGSEGV: segmentation violation code=0x1 addr=0x10 pc=0x77aa11]", 3},
	{"panic: runtime error: index out of range [12] with length 4", 4},
	{"accept tcp [::]:9000: accept4: too many open files", 5},
	{"ERROR: duplicate key value violates unique constraint \"users_email_key\" (SQLSTATE 23505)", 6},
	{"open /etc/app/settings.yaml: permission denied", 7},
	{"container exited with code 137 (OOMKilled)", 8},
	{"dial tcp: lookup db.other.org on 10.0.0.2:53: no such host", 9},
	{"context deadline exceeded (Client.Timeout exceeded while awaiting headers)", 10},
	{"! [rejected] develop -> develop (non-fast-forward)\nerror: failed to push some refs to 'origin'", 11},
	{"npm ERR! code ERESOLVE", 12},
	{"go: github.com/other/pkg@v0.9.1: reading go.sum: missing go.sum entry", 13},
	{"Access to fetch at 'https://api.other.io/data' from origin 'https://web.other.io' has been blocked by CORS policy", 14},
	{"write /var/log/nginx/error.log: no space left on device", 15},
	{"ERROR: permission denied to create extension \"pg_trgm\"", 16},
	{"telegram: Unauthorized (401): Not Found", 17},
	{"cgo: C compiler \"gcc\" not found: exec: \"gcc\": executable file not found in %PATH%", 18},
}

func TestCorpusVariantsComeFirst(t *testing.T) {
	s, _ := newKB(t)
	entries := load(t, s, corpus)
	if len(entries) != 19 {
		t.Fatalf("%d corpus entries", len(entries))
	}
	ctx := context.Background()
	for _, v := range variants {
		hits, err := s.Search(ctx, v.query)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) == 0 || hits[0].Entry.ID != entries[v.want].ID {
			t.Errorf("%q: want %q first, got %v", v.query, corpus[v.want].Title, titles(hits))
			continue
		}
		t.Logf("%.3f  %s", hits[0].Match, v.query[:min(len(v.query), 60)])
	}
}

// queries that match nothing in the corpus (the answer must be: no note)
func TestCorpusUnrelatedQueriesFindNothing(t *testing.T) {
	s, _ := newKB(t)
	load(t, s, corpus)
	ctx := context.Background()
	for _, q := range []string{
		"kucing makan ikan di dapur",
		"resep nasi goreng pedas",
		"jadwal kereta ke bandung besok pagi",
		"how do I bake sourdough bread",
		"xyzzy plugh",
		"12345 67890",
		"the quick brown fox jumps over the lazy dog",
		"harga tiket pesawat",
		"a",
		"",
		"   ",
		"!!! ??? ...",
	} {
		hits, err := s.Search(ctx, q)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		if len(hits) != 0 {
			t.Errorf("%q found %v", q, titles(hits))
		}
	}
}

func TestCorpusTyposAreCaught(t *testing.T) {
	s, _ := newKB(t)
	entries := load(t, s, corpus)
	ctx := context.Background()
	for _, tt := range []struct {
		query string
		want  int
	}{
		{"dial tcp 10.1.2.3:5432: connect: conection refusd", 0},
		{"listen tcp :9090: bind: adress already in use", 1},
		{"panic: runtime eror: index out of rang [3] with length 1", 4},
		{"too many open fils", 5},
		{"duplicat key value violates unique constrain", 6},
		{"permision denied", 7},
		{"no such hots", 9},
	} {
		hits, err := s.Search(ctx, tt.query)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) == 0 || hits[0].Entry.ID != entries[tt.want].ID {
			t.Errorf("%q: want %q first, got %v", tt.query, corpus[tt.want].Title, titles(hits))
		}
	}
}

func TestSearchByWordsAndTags(t *testing.T) {
	s, _ := newKB(t)
	entries := load(t, s, corpus)
	ctx := context.Background()
	// words from the title or the solution (not an error line)
	for _, tt := range []struct {
		query string
		want  int
	}{
		{"ulimit LimitNOFILE", 5},
		{"logrotate", 15},
		{"BotFather", 17},
		{"legacy-peer-deps", 12},
		{"go mod tidy", 13},
	} {
		hits, err := s.Search(ctx, tt.query)
		if err != nil || len(hits) == 0 || hits[0].Entry.ID != entries[tt.want].ID {
			t.Errorf("%q: want %q first, got %v (%v)", tt.query, corpus[tt.want].Title, titles(hits), err)
		}
	}
}

func TestUsageChangesTheOrderButNotAStrongMatch(t *testing.T) {
	s, _ := newKB(t)
	ctx := context.Background()
	two := []Content{
		{Title: "timeout koneksi database", Error: "dial tcp 10.0.0.1:5432: i/o timeout", Solution: "naikkan timeout", Tags: []string{"db"}},
		{Title: "timeout koneksi database lain", Error: "dial tcp 10.0.0.1:5432: i/o timeout", Solution: "periksa firewall", Tags: []string{"db"}},
	}
	es := load(t, s, two)
	q := "dial tcp 10.9.9.9:5432: i/o timeout"
	base, _ := s.Search(ctx, q)
	if len(base) != 2 {
		t.Fatalf("%v", titles(base))
	}
	// two equal notes: the one that worked comes first
	for i := 0; i < 3; i++ {
		if _, err := s.Mark(ctx, es[1].ID, true); err != nil {
			t.Fatal(err)
		}
	}
	hits, _ := s.Search(ctx, q)
	if hits[0].Entry.ID != es[1].ID || hits[0].Score <= hits[1].Score {
		t.Fatalf("a note that worked did not rise: %v", titles(hits))
	}
	// failures lower it again
	for i := 0; i < 8; i++ {
		_, _ = s.Mark(ctx, es[1].ID, false)
	}
	if hits, _ = s.Search(ctx, q); hits[0].Entry.ID != es[0].ID {
		t.Fatalf("failures did not lower the note: %v", titles(hits))
	}
	// a weak match never beats a strong one because of its use
	s2, _ := newKB(t)
	strong := load(t, s2, []Content{{Title: "kunci unik ganda", Error: "duplicate key value violates unique constraint users_email_key", Solution: "tangkap 23505", Tags: []string{"sql"}}})
	weak := load(t, s2, []Content{{Title: "kunci SSH ditolak", Error: "Permission denied (publickey)", Solution: "pasang kunci publik", Tags: []string{"ssh", "key"}}})
	for i := 0; i < 40; i++ {
		_, _ = s2.Mark(ctx, weak[0].ID, true)
	}
	hits, _ = s2.Search(ctx, "duplicate key value violates unique constraint users_email_key")
	if len(hits) == 0 || hits[0].Entry.ID != strong[0].ID {
		t.Fatalf("use beat a strong match: %v", titles(hits))
	}
	// and a heavily used note does not appear for an unrelated query
	if hits, _ = s2.Search(ctx, "resep nasi goreng"); len(hits) != 0 {
		t.Fatalf("use made an unrelated note appear: %v", titles(hits))
	}
	// the bonus is bounded
	if Bonus(100, 0) != 1 || Bonus(0, 100) != -1 || Bonus(2, 2) != 0 {
		t.Fatal("bonus bounds")
	}
}

func TestArchivedNotesDoNotAppear(t *testing.T) {
	s, _ := newKB(t)
	ctx := context.Background()
	es := load(t, s, corpus[:3])
	q := corpus[0].Error
	if hits, _ := s.Search(ctx, q); len(hits) == 0 || hits[0].Entry.ID != es[0].ID {
		t.Fatal("not found before archiving")
	}
	if _, err := s.SetArchived(ctx, es[0].ID, true); err != nil {
		t.Fatal(err)
	}
	hits, _ := s.Search(ctx, q)
	for _, h := range hits {
		if h.Entry.ID == es[0].ID {
			t.Fatalf("an archived note appeared: %v", titles(hits))
		}
	}
	if _, err := s.SetArchived(ctx, es[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.Search(ctx, q); len(hits) == 0 || hits[0].Entry.ID != es[0].ID {
		t.Fatal("not found after restoring")
	}
}

func TestSpecialCharactersAndLongInputAreSafe(t *testing.T) {
	s, _ := newKB(t)
	ctx := context.Background()
	load(t, s, corpus[:5])
	for _, q := range []string{
		"& | ! ( ) : ' \" \\ * <-> :*", "'; drop table kb_entries; --", "connection & refused | (nil) !pointer :* 'x' \"y\"",
		"foo:bar baz:*", "!!!", "()", "((((((((((", "a' or '1'='1", "\x00\x01 null byte", "ünïcödé 日本語 שלום", "%_ like wildcard %", "\\x41 \\u0041",
		strings.Repeat("connection refused ", 500), strings.Repeat("x", 5000), strings.Repeat("(&|!", 1000), strings.Repeat("dial tcp 10.0.0.1:5432: refused\n", 300),
	} {
		if _, err := s.Search(ctx, q); err != nil {
			t.Errorf("Search(%.30q...) failed: %v", q, err)
		}
	}
	// the table is still there
	if live, _, err := s.Counts(ctx); err != nil || live != 5 {
		t.Fatalf("counts %d %v", live, err)
	}
	// a long text still finds the note that its lines mention
	long := strings.Repeat("irrelevant line\n", 100) + corpus[1].Error + "\n" + strings.Repeat("more noise\n", 100)
	if hits, _ := s.Search(ctx, long); len(hits) == 0 || hits[0].Entry.Title != corpus[1].Title {
		t.Fatalf("a log with the error inside: %v", titles(hits))
	}
}

func TestEntryLifecycle(t *testing.T) {
	s, _ := newKB(t)
	ctx := context.Background()
	e, err := s.Create(ctx, Content{Title: "judul satu", Error: "boom 12 at 10:30:01", Solution: "perbaiki", Tags: []string{"a"}, Project: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Signature != "boom <n> at <ts>" || e.Uses != 0 || e.Archived || e.CreatedAt.IsZero() {
		t.Fatalf("entry = %+v", e)
	}
	e2, err := s.Update(ctx, e.ID, Content{Title: "judul dua", Error: "kaboom 7", Solution: "perbaiki lagi"})
	if err != nil || e2.Title != "judul dua" || e2.Signature != "kaboom <n>" || len(e2.Tags) != 0 || e2.Uses != e.Uses {
		t.Fatalf("update = %+v %v", e2, err)
	}
	ok, _ := s.Mark(ctx, e.ID, true)
	bad, _ := s.Mark(ctx, e.ID, false)
	if ok.Uses != 1 || bad.Fails != 1 || bad.LastUsedAt == nil {
		t.Fatalf("mark = %+v %+v", ok, bad)
	}
	if _, err := s.Get(ctx, 999999); err != ErrNotFound {
		t.Fatalf("get missing: %v", err)
	}
	if _, err := s.Mark(ctx, 999999, true); err != ErrNotFound {
		t.Fatalf("mark missing: %v", err)
	}
	if _, err := s.SetArchived(ctx, 999999, true); err != ErrNotFound {
		t.Fatalf("archive missing: %v", err)
	}
	if _, err := s.Update(ctx, 999999, Content{Title: "abc", Solution: "x"}); err != ErrNotFound {
		t.Fatalf("update missing: %v", err)
	}
	recent, _ := s.Recent(ctx, 5)
	if len(recent) != 1 {
		t.Fatalf("recent %d", len(recent))
	}
	if err := s.Delete(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, e.ID); err != ErrNotFound {
		t.Fatalf("delete twice: %v", err)
	}
	// the database refuses what the limits forbid (a bug in the code above it must not store bad rows)
	if _, err := s.Create(ctx, Content{Title: "ab", Solution: "x"}); err == nil {
		t.Fatal("a 2 character title was stored")
	}
}

func TestTheCapOf2000(t *testing.T) {
	s, _ := newKB(t)
	ctx := context.Background()
	if _, err := s.DB.Pool.Exec(ctx, `insert into kb_entries (title, solution) select 'catatan ' || g, 'x' from generate_series(1, $1) g`, EntriesMax-1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, Content{Title: "yang ke 2000", Solution: "x"}); err != nil {
		t.Fatalf("the 2000th: %v", err)
	}
	if _, err := s.Create(ctx, Content{Title: "yang ke 2001", Solution: "x"}); err != ErrFull {
		t.Fatalf("the 2001st: %v", err)
	}
	// archived notes count too
	if _, err := s.DB.Pool.Exec(ctx, `update kb_entries set archived = true`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, Content{Title: "masih penuh", Solution: "x"}); err != ErrFull {
		t.Fatalf("with everything archived: %v", err)
	}
}

// The log has counts and times only: never the text of a note or of a search.
func TestLogHasNoContent(t *testing.T) {
	s, logs := newKB(t)
	ctx := context.Background()
	const secret = "rahasia-unik-xyzzy-jangan-dicatat"
	e, err := s.Create(ctx, Content{Title: "judul " + secret, Error: "err " + secret, Cause: secret, Solution: "sol " + secret, Tags: []string{"tagku"}, Project: "proyek-" + secret[:10]})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.Search(ctx, "err "+secret)
	_, _ = s.Search(ctx, "kata lain "+secret)
	_, _ = s.Update(ctx, e.ID, Content{Title: "judul baru " + secret, Solution: secret})
	_, _ = s.Mark(ctx, e.ID, true)
	_, _ = s.Search(ctx, strings.Repeat("a", 10)+"' or 1=1 --"+secret) // may fail or not; must not log the text
	out := logs.String()
	for _, bad := range []string{secret, "tagku", "proyek-", "judul", "SELECT", "select "} {
		if strings.Contains(out, bad) {
			t.Fatalf("the log contains %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "op=search") || !strings.Contains(out, "n=") || !strings.Contains(out, "ms=") {
		t.Fatalf("the log has no counts and times:\n%s", out)
	}
}

// The migration can run twice, the extension and the indexes are there, and the
// indexes are used.
func TestMigrationAndIndexes(t *testing.T) {
	s, _ := newKB(t)
	ctx := context.Background()
	applied, err := s.DB.Migrate(ctx) // a second run applies nothing
	if err != nil || len(applied) != 0 {
		t.Fatalf("second migrate: %v %v", applied, err)
	}
	var n int
	if err := s.DB.Pool.QueryRow(ctx, `select count(*) from pg_extension where extname = 'pg_trgm'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("pg_trgm: %d %v", n, err)
	}
	for _, idx := range []string{"kb_entries_tsv_idx", "kb_entries_sig_idx", "kb_entries_live_idx"} {
		var c int
		if err := s.DB.Pool.QueryRow(ctx, `select count(*) from pg_indexes where indexname = $1 and schemaname = current_schema()`, idx).Scan(&c); err != nil || c != 1 {
			t.Fatalf("index %s: %d %v", idx, c, err)
		}
	}
	load(t, s, corpus)
	explain := func(q string) string {
		tx, err := s.DB.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `set local enable_seqscan = off`); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(ctx, `explain `+q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var sb strings.Builder
		for rows.Next() {
			var l string
			_ = rows.Scan(&l)
			sb.WriteString(l + "\n")
		}
		return sb.String()
	}
	if plan := explain(`select id from kb_entries where tsv @@ plainto_tsquery('simple', 'refused')`); !strings.Contains(plan, "kb_entries_tsv_idx") {
		t.Errorf("the text index is not used:\n%s", plan)
	}
	if plan := explain(`select id from kb_entries where signature % 'dial tcp <ip>:<n>: connect: connection refused'`); !strings.Contains(plan, "kb_entries_sig_idx") {
		t.Errorf("the trigram index is not used:\n%s", plan)
	}
	// the text configuration is 'simple': identifiers are not stemmed
	var q bool
	if err := s.DB.Pool.QueryRow(ctx, `select to_tsvector('simple', 'ECONNREFUSED connections') @@ plainto_tsquery('simple', 'econnrefused connections')`).Scan(&q); err != nil || !q {
		t.Fatalf("simple config: %v %v", q, err)
	}
}

func TestExportHasTheNotes(t *testing.T) {
	s, _ := newKB(t)
	ctx := context.Background()
	load(t, s, corpus[:2])
	var buf bytes.Buffer
	if err := s.DB.Export(ctx, &buf, s.now()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, `"kb_entries":[`) || !strings.Contains(out, "koneksi Postgres ditolak dari container") || !strings.Contains(out, "port sudah dipakai proses lain") {
		t.Fatalf("the export lacks the notes: %.300s", out)
	}
	if strings.Contains(out, `"tsv"`) {
		t.Fatal("the generated search column is in the export")
	}
}
