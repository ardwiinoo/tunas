package kb

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// What must be removed: the secret must not be in the output, the marker must.
func TestRedactRemovesSecrets(t *testing.T) {
	tests := []struct {
		name, in string
		secret   string // must be gone
		kind     string // the marker that must be there
	}{
		{"authorization bearer", "Authorization: Bearer abc123def456ghi789", "abc123def456ghi789", KindBearer},
		{"authorization basic", "authorization: Basic dXNlcjpwYXNzd29yZA==", "dXNlcjpwYXNzd29yZA==", KindBearer},
		{"authorization in the middle of a line", `curl -H "Authorization: Bearer s3cr3t-value-123" https://x`, "s3cr3t-value-123", KindBearer},
		{"bare bearer", "got Bearer abcdefgh12345678 from the proxy", "abcdefgh12345678", KindBearer},
		{"jwt", "token eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U ok", "eyJhbGciOiJIUzI1NiIs", KindJWT},
		{"github token", "push failed with ghp_abcdefghijklmnopqrstuvwxyz0123456789", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", KindToken},
		{"github fine grained", "github_pat_11ABCDEFG0abcdefghijkl_mnopqrstuvwxyz0123456789abcdef", "github_pat_11ABCDEFG0", KindToken},
		{"gitlab token", "glpat-abcdefghij1234567890", "glpat-abcdefghij1234567890", KindToken},
		{"slack token", "xoxb-1234567890-abcdefghijkl", "xoxb-1234567890-abcdefghijkl", KindToken},
		{"openai style key", "invalid key sk-abcdefghijklmnop1234567890", "sk-abcdefghijklmnop1234567890", KindToken},
		{"aws access key", "AKIAIOSFODNN7EXAMPLE was rejected", "AKIAIOSFODNN7EXAMPLE", KindToken},
		{"google api key", "key=AIzaSyA-abcdefghijklmnopqrstuvwxyz12345", "AIzaSyA-abcdefghijklmnopqrstuvwxyz12345", KindToken},
		{"tunas device token", "device_token: tnd_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "tnd_AAAAAAAAAAAAAAAAAAAA", KindToken},
		{"private key block", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\nabcdef\n-----END RSA PRIVATE KEY-----\nafter", "MIIEowIBAAKCAQEA", KindPrivKey},
		{"private key without end", "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBg", "MIIEvQIBADANBg", KindPrivKey},
		{"password equals", "connect with password=hunter2 failed", "hunter2", KindSecret},
		{"password colon spaces", "Password: Sup3rSecret!", "Sup3rSecret!", KindSecret},
		{"passwd", "passwd=abc", "abc", KindSecret},
		{"secret in json", `{"client_secret": "abcd-efgh-ijkl", "x": 1}`, "abcd-efgh-ijkl", KindSecret},
		{"token in a url query", "GET /api?token=abcdef123&x=1 HTTP/1.1", "abcdef123", KindSecret},
		{"api key in a url query", "https://x.example/v1?api_key=zzz999&page=2", "zzz999", KindSecret},
		{"apikey header style", "apikey: 12345-abcde", "12345-abcde", KindSecret},
		{"url with credentials", "git clone https://alice:pa55w0rd@github.com/org/repo.git", "pa55w0rd", KindURLCred},
		{"url with token as user", "https://ghp_x:@example.com/a", "", KindURLCred},
		{"postgres url", "dial postgres://tunas_user:Zx9!pass@postgres:5432/tunas?sslmode=disable failed", "Zx9!pass", KindDBURL},
		{"mongodb srv", "mongodb+srv://u:p@cluster0.mongodb.net/db", "cluster0.mongodb.net", KindDBURL},
		{"redis url", "redis://:secretpw@cache:6379/0", "secretpw", KindDBURL},
		{"email", "owner is budi.santoso@kantor.co.id here", "budi.santoso@kantor.co.id", KindEmail},
		{"email in angle brackets", "From: <ani@example.com>", "ani@example.com", KindEmail},
		{"ipv4", "connect to 10.20.30.40:8080 timed out", "10.20.30.40", KindIP},
		{"public ipv4", "from 203.0.113.9", "203.0.113.9", KindIP},
		{"ipv6", "listening on 2001:db8:85a3::8a2e:370:7334 now", "2001:db8:85a3::8a2e:370:7334", KindIP},
		{"ipv6 short", "peer fe80::1ff:fe23:4567:890a", "fe80::1ff:fe23:4567:890a", KindIP},
		{"internal host local", "lookup db01.corp-net.local: no such host", "db01.corp-net.local", KindHost},
		{"internal host internal", "dial api.payments.internal:443", "api.payments.internal", KindHost},
		{"internal host corp", "host build-7.corp refused", "build-7.corp", KindHost},
		{"internal host lan", "nas.lan unreachable", "nas.lan", KindHost},
		{"windows home", `open C:\Users\budi\project\main.go: access denied`, "budi", KindUser},
		{"windows home lower", `c:\users\Siti Rahma\x`, "", ""},
		{"linux home", "stat /home/deploy/app/config.yaml: permission denied", "deploy", KindUser},
		{"mac home", "/Users/ardi/Library/x.plist", "ardi", KindUser},
		{"hex blob", "session 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 expired", "9f86d081884c7d659a2feaa0c55ad015", KindBlob},
		{"base64 blob", "key Zm9vYmFyMTIzNDU2Nzg5MEFCQ0RFRkdISUpLTE1OT1A= bad", "Zm9vYmFyMTIzNDU2Nzg5MEFCQ0RFRkdISUpLTE1OT1A=", KindBlob},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, sum := Redact(tt.in)
			if tt.secret != "" && strings.Contains(out, tt.secret) {
				t.Fatalf("the secret %q is still there:\n%s", tt.secret, out)
			}
			if tt.kind != "" && !strings.Contains(out, "[REDAKSI:"+tt.kind+"]") {
				t.Fatalf("no [REDAKSI:%s] marker:\n%s", tt.kind, out)
			}
			if tt.kind != "" && sum[tt.kind] == 0 {
				t.Fatalf("the summary does not count %s: %v", tt.kind, sum)
			}
			if sum.Total() == 0 || !strings.Contains(out, "[REDAKSI:") {
				t.Fatalf("nothing was redacted:\n%s", out)
			}
			// a second pass changes nothing
			if again, sum2 := Redact(out); again != out || sum2.Total() != 0 {
				t.Fatalf("not idempotent:\n1: %s\n2: %s (%v)", out, again, sum2)
			}
		})
	}
}

// What must stay as it is: error text without secrets.
func TestRedactLeavesPlainErrorsAlone(t *testing.T) {
	for _, in := range []string{
		"dial tcp 127.0.0.1:5432: connect: connection refused",
		"Error: connect ECONNREFUSED 127.0.0.1:5432",
		"ECONNREFUSED ::1:3000",
		"listening on localhost:8080",
		"panic: runtime error: index out of range [5] with length 3",
		"main.go:42:13: undefined: foo",
		"goroutine 1 [running]:\nmain.main()\n\t/app/main.go:10 +0x1d",
		"TypeError: Cannot read properties of undefined (reading 'length')",
		"pq: duplicate key value violates unique constraint \"users_email_key\" (SQLSTATE 23505)",
		"exit status 1",
		"HTTP 502 Bad Gateway",
		"npm ERR! code ERESOLVE",
		"at 10:30:45 the job failed after 3 retries",
		"2026-12-06T10:30:45Z worker stopped",
		"std::vector<int>::at: out of range",
		"Foo::bar() called with null",
		"go: github.com/ardwiinoo/tunas@v0.0.0: invalid version",
		"OutOfMemoryError: Java heap space",
		"TestVeryLongFunctionNameThatGoesOnAndOnAndOnForeverAndEver failed",
		"internal/overlay/overlay_windows_resize_something_long_name.go:100",
		"invalid token",
		"version 1.2.3 required, found 1.2.2",
		"segmentation fault (core dumped)",
		"SELECT * FROM kb_entries WHERE id = $1",
		"Judul: koneksi ditolak",
	} {
		if out, sum := Redact(in); out != in || sum.Total() != 0 {
			t.Errorf("changed:\n in: %s\nout: %s (%v)", in, out, sum)
		}
	}
}

func TestRedactNestedAndInTheMiddle(t *testing.T) {
	in := `{"db":"postgres://u:pw@10.0.0.5:5432/x","owner":"a@b.co","auth":{"Authorization":"Bearer abcdef123456789","password":"p@ss"}}`
	out, sum := Redact(in)
	for _, s := range []string{"pw@", "10.0.0.5", "a@b.co", "abcdef123456789", "p@ss"} {
		if strings.Contains(out, s) {
			t.Errorf("%q is still in:\n%s", s, out)
		}
	}
	if sum.Total() < 4 {
		t.Errorf("summary %v", sum)
	}
	// two secrets on one line, and on several lines
	in2 := "password=aaa token=bbb\nnext line password=ccc\n"
	out2, sum2 := Redact(in2)
	if strings.ContainsAny(out2, "") || strings.Contains(out2, "aaa") || strings.Contains(out2, "bbb") || strings.Contains(out2, "ccc") || sum2[KindSecret] != 3 {
		t.Errorf("out %q sum %v", out2, sum2)
	}
	if !strings.HasPrefix(out2, "password=[REDAKSI:secret] token=[REDAKSI:secret]\n") {
		t.Errorf("the keys must stay: %q", out2)
	}
}

func TestRedactSummaryText(t *testing.T) {
	_, sum := Redact("ghp_abcdefghijklmnopqrstuvwxyz0123456789 and glpat-abcdefghij1234567890 from 10.1.1.1 mail x@y.zz")
	if got := sum.String(); got != "2 token, 1 email, 1 IP" {
		t.Errorf("summary = %q", got)
	}
	if (Summary{}).String() != "" {
		t.Error("an empty summary has text")
	}
}

func TestRedactFieldsCoversEveryColumn(t *testing.T) {
	f := Fields{
		Title: "gagal login x@y.zz", Error: "password=abc at 10.9.8.7", Cause: "token=zzz1234", Solution: "pakai postgres://u:p@h/db", Project: "proyek-a@b.cc",
		Tags: []string{"ok", "a@b.cc"},
	}
	out, sum := RedactFields(f)
	all := strings.Join(append([]string{out.Title, out.Error, out.Cause, out.Solution, out.Project}, out.Tags...), "\n")
	for _, s := range []string{"x@y.zz", "abc", "10.9.8.7", "zzz1234", "u:p@h", "a@b.cc"} {
		if strings.Contains(all, s) {
			t.Errorf("%q survived in a column", s)
		}
	}
	if sum.Total() < 6 || out.Tags[0] != "ok" {
		t.Errorf("sum %v tags %v", sum, out.Tags)
	}
}

func FuzzRedact(f *testing.F) {
	for _, s := range []string{
		"", "password=", "Bearer ", "-----BEGIN PRIVATE KEY-----", "::", ":::::", "1.2.3.4.5", "999.999.999.999", "a@", "@b.c", "eyJ..", "[REDAKSI:", "[REDAKSI:secret]",
		"password=[REDAKSI:secret]]", `C:\Users\`, "/home/", strings.Repeat("A", 100), strings.Repeat("a1B", 40), "postgres://", "://@", "\x00\xff\xfe",
		"token: \"\"", "Authorization:", "10.0.0.1:10.0.0.2", "fe80::1%eth0",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out, _ := Redact(s)
		if utf8.ValidString(s) && !utf8.ValidString(out) {
			t.Fatalf("invalid UTF-8 from valid input %q", s)
		}
		if again, _ := Redact(out); again != out {
			t.Fatalf("not idempotent for %q:\n1: %q\n2: %q", s, out, again)
		}
	})
}
