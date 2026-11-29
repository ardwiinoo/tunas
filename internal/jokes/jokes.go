// Package jokes serves the daily joke (PRD Fase 14b). Tunas stores nothing of
// a joke: no table, no cache, no history, no text in the logs. A joke only
// passes through memory on its way to the laptop (or to Telegram for
// /jokes tes). The one thing that is stored is the setting jokes.mode, which
// the caller owns (see ValidMode).
//
// The source is the public Candaan API (no service guarantee, unmoderated
// content), so every answer is treated as untrusted: a strict parse, size and
// type limits, and a download of a picture that never touches the disk and
// never reaches an address inside the network (see Fetcher).
package jokes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Settings key and modes.
const (
	ModeKey = "jokes.mode" // the only thing stored about jokes

	ModeOff   = "mati"
	ModeText  = "teks"
	ModePhoto = "gambar"
	ModeMix   = "campur"

	DefaultMode = ModeText
)

// Modes lists the valid modes in the order of the buttons.
var Modes = []string{ModeOff, ModeText, ModePhoto, ModeMix}

// ValidMode reports whether m is a mode.
func ValidMode(m string) bool {
	for _, x := range Modes {
		if x == m {
			return true
		}
	}
	return false
}

// Kinds of a joke.
const (
	KindText  = "teks"
	KindPhoto = "gambar"
)

// AllowsKind says whether a mode lets a joke of this kind through. A picture
// shows only when the owner chose it (gambar or campur).
func AllowsKind(mode, kind string) bool {
	switch kind {
	case KindText:
		return mode == ModeText || mode == ModeMix
	case KindPhoto:
		return mode == ModePhoto || mode == ModeMix
	}
	return false
}

// Outcomes, the only words that reach the log.
const (
	OK        = "ok"
	Timeout   = "timeout"
	BadStatus = "bad_status"
	BadBody   = "bad_body"
	BadImage  = "bad_image"
)

// Limits.
const (
	DefaultBase = "https://candaan-api.vercel.app"
	// TotalTimeout bounds one joke from start to end (the call and the picture).
	TotalTimeout = 3 * time.Second
	// MaxText is the longest joke; a longer one counts as a failure.
	MaxText = 200
	// maxAPIBody bounds the answer of the API itself (a joke is a few hundred bytes).
	maxAPIBody = 64 << 10
	// MaxImageBytes is the largest picture accepted.
	MaxImageBytes = 1 << 20
	// MaxImageSide is the largest width and height accepted.
	MaxImageSide = 4000
	// MaxRedirects is how many redirects a picture download follows.
	MaxRedirects = 2
	// maxURL bounds the length of a picture address.
	maxURL = 2048
)

// Image is a downloaded picture: its bytes and type ("image/jpeg" or "image/png").
type Image struct {
	Data []byte
	Type string
}

// Source gives a joke. A failure is reported as an outcome only (never an
// error with text), because the caller falls back to a default sentence.
type Source interface {
	Text(ctx context.Context) (string, string)
	Image(ctx context.Context) (Image, string)
}

// Client asks the Candaan API.
type Client struct {
	Base    string // DefaultBase; tests use a fake server
	HTTP    *http.Client
	Fetcher *Fetcher
	Log     *slog.Logger
	Now     func() time.Time
	Timeout time.Duration // 0 = TotalTimeout (tests shorten it)
}

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return TotalTimeout
}

// NewClient creates a client for the real API with the safe picture fetcher.
func NewClient(log *slog.Logger) *Client {
	return &Client{Base: DefaultBase, HTTP: &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}, Fetcher: NewFetcher(), Log: log}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) log(kind, outcome string, started time.Time, n int) {
	if c.Log == nil {
		return
	}
	// Only these four words and numbers: never the joke, the address or the error text.
	c.Log.Info("joke", "kind", kind, "result", outcome, "ms", c.now().Sub(started).Milliseconds(), "bytes", n)
}

// outcomeOf maps a failed request to an outcome.
func outcomeOf(ctx context.Context, err error) string {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return Timeout
	}
	return BadStatus
}

// get fetches a path of the API (at most TotalTimeout in all, the context included).
func (c *Client) get(ctx context.Context, path string) ([]byte, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Base, "/")+path, nil)
	if err != nil {
		return nil, BadStatus
	}
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, outcomeOf(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, BadStatus
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody+1))
	if err != nil {
		return nil, outcomeOf(ctx, err)
	}
	if len(b) > maxAPIBody {
		return nil, BadBody
	}
	return b, OK
}

// envelope is the shape of every answer: {status, end_point, method, data}.
type envelope struct {
	Status   int             `json:"status"`
	EndPoint string          `json:"end_point"`
	Method   string          `json:"method"`
	Data     json.RawMessage `json:"data"`
}

func parseEnvelope(b []byte) (json.RawMessage, bool) {
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil || e.Status != http.StatusOK || len(e.Data) == 0 {
		return nil, false
	}
	return e.Data, true
}

// CleanText checks a joke: not empty or blank, at most MaxText characters,
// no control characters. It returns the joke trimmed. Newlines and tabs count
// as control characters too: a joke is one line in one bubble.
func CleanText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxText {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == ' ' || r == ' ' || r == '�' {
			return "", false
		}
	}
	return s, true
}

// Text fetches one text joke.
func (c *Client) Text(ctx context.Context) (string, string) {
	started := c.now()
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	text, outcome := c.text(ctx)
	c.log(KindText, outcome, started, len(text))
	return text, outcome
}

func (c *Client) text(ctx context.Context) (string, string) {
	b, outcome := c.get(ctx, "/api/text/random")
	if outcome != OK {
		return "", outcome
	}
	data, ok := parseEnvelope(b)
	if !ok {
		return "", BadBody
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return "", BadBody
	}
	text, ok := CleanText(s)
	if !ok {
		return "", BadBody
	}
	return text, OK
}

// Image fetches one picture joke: the address from the API, then the bytes.
func (c *Client) Image(ctx context.Context) (Image, string) {
	started := c.now()
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	img, outcome := c.image(ctx)
	c.log(KindPhoto, outcome, started, len(img.Data))
	return img, outcome
}

func (c *Client) image(ctx context.Context) (Image, string) {
	b, outcome := c.get(ctx, "/api/image/random")
	if outcome != OK {
		return Image{}, outcome
	}
	data, ok := parseEnvelope(b)
	if !ok {
		return Image{}, BadBody
	}
	var d struct {
		URL    string `json:"url"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(data, &d); err != nil || d.URL == "" || len(d.URL) > maxURL {
		return Image{}, BadBody
	}
	f := c.Fetcher
	if f == nil {
		f = NewFetcher()
	}
	img, err := f.Fetch(ctx, d.URL)
	if err != nil {
		if o := outcomeOf(ctx, err); o == Timeout {
			return Image{}, Timeout
		}
		return Image{}, BadImage
	}
	return img, OK
}

// ParseURL checks the address of a picture before any connection is made: an
// https address with a host and without credentials.
func ParseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(raw) > maxURL {
		return nil, errBadURL
	}
	return u, nil
}

var errBadURL = errors.New("not an acceptable picture address")
