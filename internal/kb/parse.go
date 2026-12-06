package kb

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Limits of an entry (PRD Fase 17a); they match the CHECK constraints of kb_entries.
const (
	TitleMin       = 3
	TitleMax       = 120
	ErrorMax       = 1500
	CauseMax       = 1000
	SolutionMax    = 4000
	ProjectMax     = 40
	TagsMax        = 8
	EntriesMax     = 2000
	tagPattern     = `^[a-z0-9._+-]{1,24}$`
	TemplateText   = "Judul: koneksi Postgres ditolak dari container\nError: dial tcp 127.0.0.1:5432: connect: connection refused\nSebab: aplikasi di container memanggil localhost, bukan nama service\nSolusi: pakai host `postgres` di DATABASE_URL\nTag: go, docker, postgres\nProyek: tunas"
	maxLabeledSize = 20000
)

var reTag = regexp.MustCompile(tagPattern)

// Labeled is what a message with labels holds. A nil field was not in the message
// (for /kb ubah only the labels that were given change).
type Labeled struct {
	Title, Error, Cause, Solution, Project *string
	Tags                                   *[]string
}

var labelNames = map[string]string{
	"judul": "Judul", "error": "Error", "sebab": "Sebab", "solusi": "Solusi", "tag": "Tag", "proyek": "Proyek",
}

var reLabel = regexp.MustCompile(`(?i)^\s*(judul|error|sebab|solusi|tag|proyek)\s*:\s?(.*)$`)

// ParseLabeled reads a message of lines "Label: value" (labels in any case; Error,
// Sebab and Solusi may go on over several lines until the next label). Text before
// the first label, a label twice, an unreadable tag or a field that is too long is
// an error in Indonesian, with the help to ask for the template.
func ParseLabeled(text string) (Labeled, error) {
	var l Labeled
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if utf8.RuneCountInString(text) > maxLabeledSize {
		return l, errors.New("pesan terlalu panjang")
	}
	vals := map[string][]string{}
	var cur string
	for _, line := range strings.Split(text, "\n") {
		if m := reLabel.FindStringSubmatch(line); m != nil {
			cur = strings.ToLower(m[1])
			if _, dup := vals[cur]; dup {
				return l, fmt.Errorf("label %s ditulis dua kali", labelNames[cur])
			}
			vals[cur] = []string{m[2]}
			continue
		}
		if cur == "" {
			if strings.TrimSpace(line) == "" {
				continue
			}
			return l, errors.New("isi harus diawali label seperti \"Judul:\"")
		}
		vals[cur] = append(vals[cur], line)
	}
	if len(vals) == 0 {
		return l, errors.New("tidak ada isian berlabel")
	}
	get := func(k string) *string {
		v, ok := vals[k]
		if !ok {
			return nil
		}
		s := strings.TrimSpace(strings.Join(trimLines(v), "\n"))
		return &s
	}
	l.Title, l.Error, l.Cause, l.Solution, l.Project = get("judul"), get("error"), get("sebab"), get("solusi"), get("proyek")
	if v, ok := vals["tag"]; ok {
		tags, err := ParseTags(strings.Join(v, " "))
		if err != nil {
			return l, err
		}
		l.Tags = &tags
	}
	return l, nil
}

func trimLines(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strings.TrimRight(l, " \t")
	}
	return out
}

// ParseTags splits a tag list on commas and spaces: lower case, 1 to 24 characters
// of a-z 0-9 . _ + -, each once, at most 8.
func ParseTags(s string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';' }) {
		t = strings.ToLower(strings.TrimSpace(t))
		if !reTag.MatchString(t) {
			return nil, fmt.Errorf("tag %q tidak sah (huruf kecil, angka, . _ + -, 1 sampai 24 karakter)", truncateRunes(t, 30))
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) > TagsMax {
		return nil, fmt.Errorf("paling banyak %d tag", TagsMax)
	}
	return out, nil
}

// Content is an entry as the owner wrote it, after redaction: the columns that the
// owner can change.
type Content struct {
	Title, Error, Cause, Solution, Project string
	Tags                                   []string
}

// Check validates a whole entry (every limit) and cuts Error to its first lines when
// it is too long. The error text is the only field that is cut; the others are
// refused with a message.
func (c Content) Check() (Content, error) {
	c.Title = strings.TrimSpace(c.Title)
	switch n := utf8.RuneCountInString(c.Title); {
	case n < TitleMin:
		return c, fmt.Errorf("Judul wajib diisi (paling sedikit %d karakter)", TitleMin)
	case n > TitleMax:
		return c, fmt.Errorf("Judul terlalu panjang (%d dari paling banyak %d karakter)", n, TitleMax)
	}
	c.Solution = strings.TrimSpace(c.Solution)
	switch n := utf8.RuneCountInString(c.Solution); {
	case n < 1:
		return c, errors.New("Solusi wajib diisi")
	case n > SolutionMax:
		return c, fmt.Errorf("Solusi terlalu panjang (%d dari paling banyak %d karakter)", n, SolutionMax)
	}
	c.Cause = strings.TrimSpace(c.Cause)
	if n := utf8.RuneCountInString(c.Cause); n > CauseMax {
		return c, fmt.Errorf("Sebab terlalu panjang (%d dari paling banyak %d karakter)", n, CauseMax)
	}
	c.Project = strings.TrimSpace(c.Project)
	if n := utf8.RuneCountInString(c.Project); n > ProjectMax {
		return c, fmt.Errorf("Proyek terlalu panjang (%d dari paling banyak %d karakter)", n, ProjectMax)
	}
	if len(c.Tags) > TagsMax {
		return c, fmt.Errorf("paling banyak %d tag", TagsMax)
	}
	c.Error = CutError(strings.TrimSpace(c.Error))
	return c, nil
}

// CutError keeps the first lines of an error text up to 1500 characters (a first
// line that is longer than that is cut inside).
func CutError(s string) string {
	if utf8.RuneCountInString(s) <= ErrorMax {
		return s
	}
	var b strings.Builder
	n := 0
	for _, line := range strings.Split(s, "\n") {
		add := utf8.RuneCountInString(line)
		if b.Len() > 0 {
			add++
		}
		if n+add > ErrorMax {
			if b.Len() == 0 {
				return strings.TrimSpace(truncateRunes(line, ErrorMax))
			}
			break
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		n += add
	}
	return strings.TrimSpace(b.String())
}

// Merge applies the labels that were given over an existing entry.
func (l Labeled) Merge(base Content) Content {
	if l.Title != nil {
		base.Title = *l.Title
	}
	if l.Error != nil {
		base.Error = *l.Error
	}
	if l.Cause != nil {
		base.Cause = *l.Cause
	}
	if l.Solution != nil {
		base.Solution = *l.Solution
	}
	if l.Project != nil {
		base.Project = *l.Project
	}
	if l.Tags != nil {
		base.Tags = *l.Tags
	}
	return base
}

// Content makes a new entry of the labels (the missing ones are empty).
func (l Labeled) Content() Content { return l.Merge(Content{}) }
