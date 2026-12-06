package kb

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// ---- signatures ----

func TestSignatureOfTheSameErrorIsIdentical(t *testing.T) {
	pairs := [][2]string{
		{"dial tcp 10.0.0.5:5432: connect: connection refused", "dial tcp 192.168.1.77:5433: connect: connection refused"},
		{"dial tcp 127.0.0.1:5432: connect: connection refused", "dial tcp 127.0.0.1:6543: connect: connection refused"},
		{"2026-12-06T10:30:45Z worker 17 stopped after 3 retries", "2027-01-01T01:02:03.456+07:00 worker 4 stopped after 12 retries"},
		{"request 9f86d081884c7d65 failed with status 502", "request 1a2b3c4d5e6f7a8b failed with status 504"},
		{"user 3f2504e0-4f89-11d3-9a0c-0305e82c3301 not found", "user 6ba7b810-9dad-11d1-80b4-00c04fd430c8 not found"},
		{"open /var/lib/app/data/cache.db: permission denied", "open /srv/other/place/cache.db: permission denied"},
		{`open C:\Users\budi\proj\cache.db: access denied`, `open D:\work\dir\cache.db: access denied`},
		{`failed to parse "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, `failed to parse "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"`},
		{"FATAL: Connection Refused   at   12:01:02", "fatal: connection refused at 23:59:59"},
		{"index out of range [5] with length 3", "index out of range [12] with length 40"},
		{"timeout after 30.5s", "timeout after 5s"},
		{"password=abc leaked to 10.1.1.1", "password=xyz leaked to 172.16.0.9"}, // redacted first, so the same
		{"connect to x.corp failed\nretry 1\nretry 2", "connect to y.corp failed\nretry 7\nretry 9"},
	}
	for _, p := range pairs {
		a, b := Signature(p[0]), Signature(p[1])
		if a != b || a == "" {
			t.Errorf("signatures differ:\n %q -> %q\n %q -> %q", p[0], a, p[1], b)
		}
	}
}

func TestSignatureOfDifferentErrorsDiffers(t *testing.T) {
	errs := []string{
		"connection refused", "connection reset by peer", "no such host", "context deadline exceeded", "permission denied",
		"index out of range", "nil pointer dereference", "unique constraint violated", "too many open files", "certificate has expired",
		"duplicate key value", "out of memory",
	}
	seen := map[string]string{}
	for _, e := range errs {
		s := Signature(e)
		if prev, dup := seen[s]; dup {
			t.Errorf("%q and %q share the signature %q", e, prev, s)
		}
		seen[s] = e
	}
	if Signature("dial tcp 10.0.0.5:5432: connection refused") == Signature("dial tcp 10.0.0.5:5432: i/o timeout") {
		t.Error("two different failures on the same address look the same")
	}
}

func TestSignatureShape(t *testing.T) {
	if got := Signature("Dial TCP 10.0.0.5:5432: Connection Refused"); got != "dial tcp <ip>:<n>: connection refused" {
		t.Errorf("signature = %q", got)
	}
	if got := Signature("dial tcp 127.0.0.1:5432: refused"); got != "dial tcp <ip>:<n>: refused" {
		t.Errorf("loopback signature = %q", got)
	}
	if got := Signature("a\n\n  \nb\nc\nd\ne"); got != "a | b | c" {
		t.Errorf("three lines: %q", got)
	}
	if got := Signature(strings.Repeat("word ", 200)); len([]rune(got)) > 400 {
		t.Errorf("%d characters", len([]rune(got)))
	}
	if Signature("") != "" || Signature("  \n \n") != "" {
		t.Error("an empty error has a signature")
	}
	if got := Signature("failed 2026-12-06 10:30:45"); got != "failed <ts>" {
		t.Errorf("timestamp: %q", got)
	}
	// a secret never reaches a signature
	if got := Signature("token=SuperSecretValue12345 failed"); strings.Contains(got, "supersecret") {
		t.Errorf("secret in the signature: %q", got)
	}
}

func TestQueryTextMatchesSignatureStyle(t *testing.T) {
	// a pasted error gives the same words as the saved signature
	saved := Signature("dial tcp 10.0.0.5:5432: connect: connection refused")
	q := QueryText("dial tcp 172.20.1.2:6000: connect: connection refused")
	if saved != q {
		t.Errorf("saved %q, query %q", saved, q)
	}
	if got := QueryText(strings.Repeat("a", 5000)); len([]rune(got)) > QueryMaxRunes {
		t.Errorf("%d characters", len([]rune(got)))
	}
}

func TestTerms(t *testing.T) {
	got := Terms("dial tcp 10.0.0.5:5432: connect: connection refused (ECONNREFUSED)")
	want := []string{"econnrefused", "connection", "connect", "refused", "dial", "tcp"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("terms = %v, want %v", got, want)
	}
	// only letters, digits, . _ - ; at most 12; longest first; each once
	long := strings.Repeat("alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi omicron pi rho ", 3)
	if ts := Terms(long); len(ts) != 12 || ts[0] != "epsilon" && ts[0] != "omicron" && ts[0] != "lambda" {
		t.Errorf("12 longest: %v", ts)
	}
	for _, q := range []string{"", "  ", "a b", "12 345 6.7", "& | ! ( ) : '", "\"'\\", "%%%"} {
		if ts := Terms(q); len(ts) != 0 {
			t.Errorf("Terms(%q) = %v", q, ts)
		}
	}
	// no character of the text reaches a word
	for _, w := range Terms(`x'; drop table kb_entries; -- & | ! ( ) : * <-> foo:bar "quoted"`) {
		if strings.ContainsAny(w, `'";&|!():*<>\ `) {
			t.Errorf("a word with a special character: %q", w)
		}
	}
	// secrets and markers are not words
	for _, w := range Terms("password=SuperSecret12345 and x@y.zz said refused") {
		if strings.Contains(w, "supersecret") || strings.Contains(w, "redaksi") || strings.Contains(w, "@") {
			t.Errorf("secret word %q", w)
		}
	}
}

// ---- the labelled message ----

func TestParseLabeled(t *testing.T) {
	l, err := ParseLabeled(TemplateText)
	if err != nil {
		t.Fatal(err)
	}
	c, err := l.Content().Check()
	if err != nil {
		t.Fatal(err)
	}
	if c.Title != "koneksi Postgres ditolak dari container" || !strings.HasPrefix(c.Error, "dial tcp 127.0.0.1:5432") ||
		c.Cause != "aplikasi di container memanggil localhost, bukan nama service" || c.Solution != "pakai host `postgres` di DATABASE_URL" ||
		!reflect.DeepEqual(c.Tags, []string{"go", "docker", "postgres"}) || c.Project != "tunas" {
		t.Fatalf("content = %+v", c)
	}
	// labels in any case, spaces around the colon, multi-line values
	l, err = ParseLabeled("JUDUL : satu dua\nerror: baris 1\nbaris 2\n\nbaris 4\nSOLUSI:   pakai ini\n  dan itu  \nTAG: A, b ,C")
	if err != nil {
		t.Fatal(err)
	}
	c = l.Content()
	if c.Title != "satu dua" || c.Error != "baris 1\nbaris 2\n\nbaris 4" || c.Solution != "pakai ini\n  dan itu" || !reflect.DeepEqual(c.Tags, []string{"a", "b", "c"}) {
		t.Fatalf("content = %+v", c)
	}
	// windows line ends
	if l, err = ParseLabeled("Judul: a b c\r\nSolusi: x\r\nTag: go\r\n"); err != nil || *l.Title != "a b c" || *l.Solution != "x" {
		t.Fatalf("crlf: %v", err)
	}
	// only the labels that were given are set (for /kb ubah)
	l, _ = ParseLabeled("Solusi: baru")
	merged := l.Merge(Content{Title: "lama", Solution: "lama juga", Tags: []string{"x"}})
	if merged.Title != "lama" || merged.Solution != "baru" || !reflect.DeepEqual(merged.Tags, []string{"x"}) {
		t.Fatalf("merge = %+v", merged)
	}
	l, _ = ParseLabeled("Tag: ")
	if l.Tags == nil || len(*l.Tags) != 0 || len(l.Merge(Content{Tags: []string{"x"}}).Tags) != 0 {
		t.Fatalf("an empty Tag clears the tags")
	}
}

func TestParseLabeledErrors(t *testing.T) {
	long := func(n int) string { return strings.Repeat("x", n) }
	tests := []struct {
		name, in, want string
	}{
		{"empty", "", "tidak ada isian"},
		{"no label", "koneksi ditolak", "diawali label"},
		{"text before the first label", "catatan\nJudul: abc\nSolusi: x", "diawali label"},
		{"a label twice", "Judul: abc\nJudul: def\nSolusi: x", "Judul ditulis dua kali"},
		{"error twice", "Error: a\nSolusi: x\nError: b", "Error ditulis dua kali"},
		{"a bad tag", "Judul: abc\nSolusi: x\nTag: Go, bad tag!", "tidak sah"},
		{"a tag too long", "Judul: abc\nSolusi: x\nTag: " + long(25), "tidak sah"},
		{"nine tags", "Judul: abc\nSolusi: x\nTag: a b c d e f g h i", "paling banyak 8"},
		{"too big", "Judul: abc\nSolusi: " + long(21000), "terlalu panjang"},
	}
	for _, tt := range tests {
		if _, err := ParseLabeled(tt.in); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
	checks := []struct {
		name string
		c    Content
		want string
	}{
		{"no title", Content{Solution: "x"}, "Judul wajib"},
		{"short title", Content{Title: "ab", Solution: "x"}, "Judul wajib"},
		{"long title", Content{Title: long(121), Solution: "x"}, "Judul terlalu panjang"},
		{"no solution", Content{Title: "abc"}, "Solusi wajib"},
		{"long solution", Content{Title: "abc", Solution: long(4001)}, "Solusi terlalu panjang"},
		{"long cause", Content{Title: "abc", Solution: "x", Cause: long(1001)}, "Sebab terlalu panjang"},
		{"long project", Content{Title: "abc", Solution: "x", Project: long(41)}, "Proyek terlalu panjang"},
		{"many tags", Content{Title: "abc", Solution: "x", Tags: make([]string, 9)}, "paling banyak 8"},
	}
	for _, tt := range checks {
		if _, err := tt.c.Check(); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
	// the limits themselves are fine
	ok := Content{Title: long(120), Solution: long(4000), Cause: long(1000), Project: long(40), Tags: []string{"a", "b", "c", "d", "e", "f", "g", "h"}}
	if _, err := ok.Check(); err != nil {
		t.Errorf("at the limits: %v", err)
	}
	if _, err := (Content{Title: long(3), Solution: "x"}).Check(); err != nil {
		t.Errorf("3 character title: %v", err)
	}
}

func TestErrorTextIsCutNotRefused(t *testing.T) {
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = strings.Repeat("e", 40) + " " + string(rune('a'+i%26))
	}
	long := strings.Join(lines, "\n")
	c, err := (Content{Title: "abc", Solution: "x", Error: long}).Check()
	if err != nil || len([]rune(c.Error)) > ErrorMax || !strings.HasPrefix(long, c.Error) || strings.Count(c.Error, "\n") < 30 {
		t.Fatalf("cut error: %v, %d characters, %d lines", err, len([]rune(c.Error)), strings.Count(c.Error, "\n"))
	}
	if c.Error != strings.TrimSpace(c.Error) || strings.HasSuffix(c.Error, "\n") {
		t.Error("the cut leaves loose ends")
	}
	one := strings.Repeat("z", 5000) // a single huge first line is cut inside
	if got := CutError(one); len([]rune(got)) != ErrorMax {
		t.Errorf("one long line: %d", len([]rune(got)))
	}
	if CutError("kecil") != "kecil" {
		t.Error("a short error changed")
	}
	// multi-byte characters are counted as characters
	if got := CutError(strings.Repeat("é", ErrorMax)); len([]rune(got)) != ErrorMax {
		t.Error("multi-byte at the limit")
	}
}

// ---- drafts ----

func TestDrafts(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	d := &Drafts{Now: func() time.Time { return now }}
	const owner = 42
	id := d.Put(Draft{Owner: owner, Content: Content{Title: "abc"}})
	if len(id) != 8 {
		t.Fatalf("id %q", id)
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Fatalf("id %q is not hexadecimal", id)
		}
	}
	if got, err := d.Get(owner, id); err != nil || got.Content.Title != "abc" {
		t.Fatalf("get: %v %v", got, err)
	}
	// another chat is refused and does not use the draft up
	if _, err := d.Take(7, id); err != ErrDraftOwner {
		t.Fatalf("another chat: %v", err)
	}
	if _, err := d.Get(owner, id); err != nil {
		t.Fatal("the draft was lost to another chat")
	}
	// taking twice: the second finds nothing (a double "Simpan" saves once)
	if _, err := d.Take(owner, id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Take(owner, id); err != ErrDraftGone {
		t.Fatalf("second take: %v", err)
	}
	// unknown id
	if _, err := d.Get(owner, "deadbeef"); err != ErrDraftGone {
		t.Fatalf("unknown: %v", err)
	}
	// expiry after 10 minutes
	id = d.Put(Draft{Owner: owner})
	now = now.Add(DraftTTL - time.Second)
	if _, err := d.Get(owner, id); err != nil {
		t.Fatal("expired too early")
	}
	now = now.Add(time.Second)
	if _, err := d.Get(owner, id); err != ErrDraftGone {
		t.Fatalf("not expired at 10 minutes: %v", err)
	}
	// at most 5: the oldest goes
	var ids []string
	for i := 0; i < 7; i++ {
		ids = append(ids, d.Put(Draft{Owner: owner, Edit: int64(i)}))
		now = now.Add(time.Second)
	}
	if d.Len() != MaxDrafts {
		t.Fatalf("%d drafts", d.Len())
	}
	for i, id := range ids {
		_, err := d.Get(owner, id)
		if (i < 2) != (err == ErrDraftGone) {
			t.Errorf("draft %d: %v", i, err)
		}
	}
	// the buttons after a restart: a new set has nothing
	if _, err := (&Drafts{}).Take(owner, ids[6]); err != ErrDraftGone {
		t.Fatalf("after a restart: %v", err)
	}
	if !d.Discard(owner, ids[6]) || d.Discard(owner, ids[6]) {
		t.Fatal("discard")
	}
}
