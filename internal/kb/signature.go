package kb

import (
	"regexp"
	"strings"
)

// The signature of an error is its first lines, normalised so that two
// occurrences of the same error that differ only in numbers, times, ids, addresses
// or paths give the SAME text. It is what the trigram search compares.

const (
	sigMaxLines = 3
	sigMaxRunes = 400
	// QueryMaxRunes is the longest search text that is looked at.
	QueryMaxRunes = 2000
)

var (
	reTimestamp = regexp.MustCompile(`\d{4}[-/]\d{2}[-/]\d{2}(?:[t ]\d{2}:\d{2}(?::\d{2}(?:[.,]\d+)?)?(?:z|[+-]\d{2}:?\d{2})?)?|\b\d{1,2}:\d{2}:\d{2}(?:[.,]\d+)?\b`)
	reUUID      = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reSigIPv4   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	reSigIPv6   = regexp.MustCompile(`\b(?:[0-9a-f]{1,4}:){2,7}[0-9a-f]{0,4}\b|::1\b`)
	reQuoted    = regexp.MustCompile("\"[^\"\\n]{31,}\"|'[^'\\n]{31,}'|`[^`\\n]{31,}`")
	reUnixPath  = regexp.MustCompile(`(^|[\s"'(=\[,])(?:[a-z]:[\\/]|/)(?:[\w.@+~<> -]+[\\/])+([\w.@+~-]+)`)
	reHex       = regexp.MustCompile(`\b[0-9a-f]{8,}\b`)
	reNumber    = regexp.MustCompile(`\b\d+(?:\.\d+)?`) // "5s" and "30.5s" become "<n>s"
	reMarkerLow = regexp.MustCompile(`\[redaksi:([a-z]+)\]`)
	reSpaces    = regexp.MustCompile(`\s+`)
)

// normalizeLine rewrites one line (already lower case).
func normalizeLine(s string) string {
	s = reMarkerLow.ReplaceAllString(s, "<$1>") // what was redacted becomes a placeholder too: <ip>, <email>, ...
	s = reUUID.ReplaceAllString(s, "<id>")
	s = reTimestamp.ReplaceAllString(s, "<ts>")
	s = reSigIPv4.ReplaceAllString(s, "<ip>")
	s = reSigIPv6.ReplaceAllString(s, "<ip>")
	s = reQuoted.ReplaceAllString(s, "<s>")
	s = reUnixPath.ReplaceAllString(s, "${1}<path>/${2}")
	s = reHex.ReplaceAllString(s, "<hex>")
	s = reNumber.ReplaceAllString(s, "<n>")
	return strings.TrimSpace(reSpaces.ReplaceAllString(s, " "))
}

// Signature normalises the first lines of an error text (at most 3 lines that
// are not empty, at most 400 characters): lower case; UUID, hexadecimal numbers
// of 8 or more digits, numbers, times, IP addresses and absolute paths become
// placeholders; long quoted strings become <s>; spaces are packed. The text is
// redacted first, so a secret never reaches a signature and a search text gives
// the same signature as the saved error.
func Signature(errText string) string {
	redacted, _ := Redact(errText)
	var lines []string
	for _, l := range strings.Split(redacted, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		lines = append(lines, normalizeLine(strings.ToLower(l)))
		if len(lines) == sigMaxLines {
			break
		}
	}
	return truncateRunes(strings.Join(lines, " | "), sigMaxRunes)
}

// QueryText is a search text prepared for matching: cut to 2000 characters, then
// normalised like a signature but over all of its lines (a pasted log is searched by
// its lines, not only the first). It is never stored.
func QueryText(q string) string {
	q = truncateRunes(q, QueryMaxRunes)
	redacted, _ := Redact(q)
	var lines []string
	for _, l := range strings.Split(redacted, "\n") {
		if l = normalizeLine(strings.ToLower(l)); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, " | ")
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

var reTerm = regexp.MustCompile(`[A-Za-z0-9_.-]{3,}`)

// MaxTerms is how many words of a search text are used.
const MaxTerms = 12

// Terms picks the words of a search text for the keyword search: the longest ones
// made of letters, digits, "_", "." and "-" (up to 12, each once, in the order of
// their length and then of their place). Placeholders and redaction markers are not
// words. The words are only ever passed as parameters (plainto_tsquery), never
// pasted into a query.
func Terms(q string) []string {
	q = truncateRunes(q, QueryMaxRunes)
	redacted, _ := Redact(q)
	redacted = reMarker.ReplaceAllString(redacted, " ")
	type cand struct {
		w   string
		pos int
	}
	var cs []cand
	seen := map[string]bool{}
	for _, loc := range reTerm.FindAllStringIndex(redacted, -1) {
		w := strings.Trim(redacted[loc[0]:loc[1]], ".-_")
		lw := strings.ToLower(w)
		if len(lw) < 3 || seen[lw] || isNumeric(lw) {
			continue
		}
		seen[lw] = true
		cs = append(cs, cand{lw, loc[0]})
	}
	// longest first (stable: earlier first among equals)
	for i := 1; i < len(cs); i++ {
		for j := i; j > 0 && len(cs[j].w) > len(cs[j-1].w); j-- {
			cs[j], cs[j-1] = cs[j-1], cs[j]
		}
	}
	if len(cs) > MaxTerms {
		cs = cs[:MaxTerms]
	}
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.w
	}
	return out
}

func isNumeric(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' && r != '-' && r != '_' {
			return false
		}
	}
	return true
}
