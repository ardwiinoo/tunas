// Package kb is the knowledge base of errors and their fixes (PRD Fase 17a): the
// owner saves an error with its cause and solution and finds it again by keywords.
// Everything is local: no language model and no outside service. The text of an
// entry is never written to a log (only counts and durations), and an entry is
// saved only after a redaction and a preview the owner has seen.
package kb

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Kinds of things the redaction removes; the marker in the text is [REDAKSI:kind].
const (
	KindBearer  = "bearer"
	KindJWT     = "jwt"
	KindToken   = "token"
	KindPrivKey = "privkey"
	KindSecret  = "secret"
	KindURLCred = "urlcred"
	KindDBURL   = "dburl"
	KindEmail   = "email"
	KindIP      = "ip"
	KindHost    = "host"
	KindUser    = "user"
	KindBlob    = "blob"
)

// kindNames are the words the preview uses ("diredaksi: 2 token, 1 IP").
var kindNames = map[string]string{
	KindBearer: "header otorisasi", KindJWT: "JWT", KindToken: "token", KindPrivKey: "kunci privat",
	KindSecret: "rahasia", KindURLCred: "URL berkredensial", KindDBURL: "string koneksi", KindEmail: "email",
	KindIP: "IP", KindHost: "host internal", KindUser: "nama pengguna", KindBlob: "string buram",
}

var kindOrder = []string{KindPrivKey, KindBearer, KindJWT, KindToken, KindDBURL, KindURLCred, KindSecret, KindEmail, KindIP, KindHost, KindUser, KindBlob}

func marker(kind string) string { return "[REDAKSI:" + kind + "]" }

// Summary counts what was redacted, per kind.
type Summary map[string]int

// Total is the number of things redacted.
func (s Summary) Total() int {
	n := 0
	for _, c := range s {
		n += c
	}
	return n
}

// Add merges another summary into s.
func (s Summary) Add(o Summary) {
	for k, c := range o {
		s[k] += c
	}
}

// String writes it for the preview: "2 token, 1 IP, 1 email" ("" when nothing).
func (s Summary) String() string {
	var parts []string
	for _, k := range kindOrder {
		if c := s[k]; c > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c, kindNames[k]))
		}
	}
	return strings.Join(parts, ", ")
}

type rule struct {
	kind string
	re   *regexp.Regexp
	repl string // replacement; $1.. refer to groups kept from the match
}

var rules = []rule{
	{KindPrivKey, regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`), marker(KindPrivKey)},
	// Authorization: Bearer xxx / Basic xxx / a bare "Bearer xxx"
	{KindBearer, regexp.MustCompile(`(?i)(\bauthorization["']?\s*[:=]\s*["']?)(?:(?:bearer|basic|token)\s+)?[^\s,;"']+`), "${1}" + marker(KindBearer)},
	{KindBearer, regexp.MustCompile(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{8,}`), "${1}" + marker(KindBearer)},
	{KindJWT, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`), marker(KindJWT)},
	{KindToken, regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[abprs]-[A-Za-z0-9-]{10,}|sk-[A-Za-z0-9_-]{16,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|tnd_[A-Za-z0-9_-]{20,})`), marker(KindToken)},
	{KindDBURL, regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|rediss|amqps?|mssql|sqlserver|oracle|cockroachdb|clickhouse)://[^\s"'<>)]+`), marker(KindDBURL)},
	{KindURLCred, regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^\s/:@"']+:[^\s/@"']*@`), "${1}" + marker(KindURLCred) + "@"},
	// password=..., "token": "...", ?api_key=... (the key stays, the value goes)
	{KindSecret, regexp.MustCompile(`(?i)(^|[^A-Za-z0-9])((?:[A-Za-z0-9]+[_-])?(?:password|passwd|pwd|passphrase|secret|secret[_-]?key|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key)["']?\s*[:=]\s*["']?)(?:\[REDAKSI:[a-z]+\]|[^\s"'&,;}\])]+)`), "${1}${2}" + marker(KindSecret)},
	{KindEmail, regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`), marker(KindEmail)},
	{KindHost, regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9-]+)*\.(?:local|internal|corp|lan)\b`), marker(KindHost)},
	{KindUser, regexp.MustCompile(`(?i)([A-Za-z]:\\Users\\)(?:\[REDAKSI:[a-z]+\]|[^\\\s/"'<>|:*?]+)`), "${1}" + marker(KindUser)},
	{KindUser, regexp.MustCompile(`(/(?:home|Users)/)(?:\[REDAKSI:[a-z]+\]|[^/\s"'<>:]+)`), "${1}" + marker(KindUser)},
	{KindBlob, regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b`), marker(KindBlob)},
}

var (
	reV4        = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	reV6        = regexp.MustCompile(`[0-9A-Fa-f:.]{2,45}`)
	reBase64Run = regexp.MustCompile(`[A-Za-z0-9+/_=-]{32,}`)
	reMarker    = regexp.MustCompile(`\[REDAKSI:[a-z]+\]`)
)

// Redact removes what looks like a secret or a personal detail from s. It is
// aggressive on purpose (better too much than too little); the owner sees the
// result in the preview. It is a pure function and idempotent. The summary says
// what was removed.
func Redact(s string) (string, Summary) {
	sum := Summary{}
	for _, r := range rules {
		s = r.re.ReplaceAllStringFunc(s, func(m string) string {
			if strings.Contains(m, "[REDAKSI:") { // already redacted (a second pass): keep its kind
				return m
			}
			out := r.re.ReplaceAllString(m, r.repl)
			if out != m { // a match that is already a marker (a second pass) is not counted again
				sum[r.kind]++
			}
			return out
		})
	}
	s = redactIPs(s, sum)
	s = redactOpaque(s, sum)
	return s, sum
}

// redactIPs removes IPv4 and IPv6 addresses except loopback (127.0.0.0/8, ::1).
func redactIPs(s string, sum Summary) string {
	s = reV4.ReplaceAllStringFunc(s, func(m string) string {
		ip, err := netip.ParseAddr(m)
		if err != nil || ip.IsLoopback() { // "999.1.1.1" is no address; 127.x.x.x stays
			return m
		}
		sum[KindIP]++
		return marker(KindIP)
	})
	return reV6.ReplaceAllStringFunc(s, func(m string) string {
		if strings.Count(m, ":") < 2 {
			return m
		}
		core := m
		ip := net.ParseIP(core)
		if ip == nil { // a trailing "." or ":" may belong to the sentence
			core = strings.TrimRight(m, ".:")
			ip = net.ParseIP(core)
		}
		if ip == nil || ip.IsLoopback() || !ipv6Plausible(core) {
			return m
		}
		sum[KindIP]++
		return marker(KindIP) + m[len(core):]
	})
}

// ipv6Plausible keeps words like "std::vector" and "Foo::bar" (which net.ParseIP
// accepts as addresses) and a loopback with a port ("::1:3000") out of the redaction:
// an address needs 4 or more groups, or "::" with digits on both sides.
func ipv6Plausible(core string) bool {
	if strings.HasPrefix(core, "::1:") && strings.Trim(core[4:], "0123456789") == "" {
		return false // ::1 and a port
	}
	if strings.Count(core, ":") >= 3 {
		return true
	}
	left, right, ok := strings.Cut(core, "::")
	return ok && left != "" && right != ""
}

// redactOpaque removes long base64-like strings: 32 or more characters that mix
// letters of both cases with a digit (so identifiers and plain words stay).
func redactOpaque(s string, sum Summary) string {
	marks := reMarker.FindAllStringIndex(s, -1)
	inMarker := func(i, j int) bool {
		for _, m := range marks {
			if i < m[1] && j > m[0] {
				return true
			}
		}
		return false
	}
	var b strings.Builder
	last := 0
	for _, loc := range reBase64Run.FindAllStringIndex(s, -1) {
		run := s[loc[0]:loc[1]]
		if inMarker(loc[0], loc[1]) || !mixedClasses(run) {
			continue
		}
		b.WriteString(s[last:loc[0]])
		b.WriteString(marker(KindBlob))
		last = loc[1]
		sum[KindBlob]++
	}
	b.WriteString(s[last:])
	return b.String()
}

func mixedClasses(s string) bool {
	var lower, upper, digit bool
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		}
	}
	return lower && upper && digit
}

// Fields are the text columns of an entry.
type Fields struct {
	Title, Error, Cause, Solution, Project string
	Tags                                   []string
}

// RedactFields redacts every column of an entry and adds up what was removed.
func RedactFields(f Fields) (Fields, Summary) {
	sum := Summary{}
	do := func(s string) string {
		out, c := Redact(s)
		sum.Add(c)
		return out
	}
	out := Fields{Title: do(f.Title), Error: do(f.Error), Cause: do(f.Cause), Solution: do(f.Solution), Project: do(f.Project)}
	for _, t := range f.Tags {
		out.Tags = append(out.Tags, do(t))
	}
	return out, sum
}

// SortedKinds lists the kinds in a summary in a stable order (tests).
func SortedKinds(s Summary) []string {
	var out []string
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
