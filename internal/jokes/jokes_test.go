package jokes

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

// ---- pictures ----

func pngOf(w, h int) []byte {
	var b bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, w, h))
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func jpegOf(w, h int) []byte {
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, 0, color.RGBA{200, 10, 10, 255})
	}
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

// ---- servers ----

// pictureServer serves picture bytes over https (a self-made certificate, loopback).
type pictureServer struct {
	*httptest.Server
	mu   sync.Mutex
	hits int
}

func (p *pictureServer) hitCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hits
}

func newPictureServer(t *testing.T, h http.HandlerFunc) *pictureServer {
	t.Helper()
	p := &pictureServer{}
	p.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.hits++
		p.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(p.Close)
	return p
}

// fetcherFor reaches only the given addresses ("127.0.0.1:port"); everything else is blocked
// by the address check, like in the real fetcher.
func (p *pictureServer) fetcherFor(addrs ...string) *Fetcher {
	pool := x509.NewCertPool()
	pool.AddCert(p.Certificate())
	return newFetcher(func(_, address string, _ syscall.RawConn) error {
		for _, a := range addrs {
			if a == address {
				return nil
			}
		}
		return errBlockedAddr
	}, &tls.Config{RootCAs: pool})
}

func (p *pictureServer) addr() string { return strings.TrimPrefix(p.URL, "https://") }

func serve(typ string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", typ)
		_, _ = w.Write(body)
	}
}

// candaan is a fake Candaan API.
type candaan struct {
	*httptest.Server
	text, image http.HandlerFunc
}

func newCandaan(t *testing.T) *candaan {
	t.Helper()
	c := &candaan{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/text/random", func(w http.ResponseWriter, r *http.Request) { c.text(w, r) })
	mux.HandleFunc("/api/image/random", func(w http.ResponseWriter, r *http.Request) { c.image(w, r) })
	c.Server = httptest.NewServer(mux)
	t.Cleanup(c.Close)
	return c
}

func envelopeOf(status int, data any) []byte {
	b, _ := json.Marshal(map[string]any{"status": status, "end_point": "/x", "method": "GET", "data": data})
	return b
}

func jsonBody(b []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}
}

func clientFor(c *candaan, f *Fetcher, log *slog.Logger) *Client {
	return &Client{Base: c.URL, HTTP: c.Client(), Fetcher: f, Log: log, Timeout: 700 * time.Millisecond}
}

// ---- text ----

func TestTextJoke(t *testing.T) {
	c := newCandaan(t)
	cl := clientFor(c, nil, nil)
	long := strings.Repeat("a", MaxText)
	tests := []struct {
		name    string
		h       http.HandlerFunc
		want    string
		outcome string
	}{
		{"ok", jsonBody(envelopeOf(200, "Kenapa ayam menyeberang?")), "Kenapa ayam menyeberang?", OK},
		{"trimmed", jsonBody(envelopeOf(200, "  halo \n")), "halo", OK},
		{"unicode", jsonBody(envelopeOf(200, "Tunas 🌱 tumbuh")), "Tunas 🌱 tumbuh", OK},
		{"exactly 200 characters", jsonBody(envelopeOf(200, long)), long, OK},
		{"201 characters", jsonBody(envelopeOf(200, long+"a")), "", BadBody},
		{"multibyte counted as characters", jsonBody(envelopeOf(200, strings.Repeat("é", MaxText))), strings.Repeat("é", MaxText), OK},
		{"empty", jsonBody(envelopeOf(200, "")), "", BadBody},
		{"blank", jsonBody(envelopeOf(200, " \t \n ")), "", BadBody},
		{"control character", jsonBody(envelopeOf(200, "ha\x07ha")), "", BadBody},
		{"a newline inside", jsonBody(envelopeOf(200, "baris satu\nbaris dua")), "", BadBody},
		{"NUL", jsonBody(envelopeOf(200, "a\x00b")), "", BadBody},
		{"unicode line separator", jsonBody(envelopeOf(200, "a\u2028b")), "", BadBody},
		{"data is a number", jsonBody(envelopeOf(200, 42)), "", BadBody},
		{"data is an object", jsonBody(envelopeOf(200, map[string]string{"a": "b"})), "", BadBody},
		{"data is null", jsonBody(envelopeOf(200, nil)), "", BadBody},
		{"no data", jsonBody([]byte(`{"status":200}`)), "", BadBody},
		{"status field says 500", jsonBody(envelopeOf(500, "x")), "", BadBody},
		{"broken JSON", jsonBody([]byte(`{"status":200,"data":"abc`)), "", BadBody},
		{"not JSON", jsonBody([]byte(`<html>oops</html>`)), "", BadBody},
		{"empty body", jsonBody(nil), "", BadBody},
		{"an array", jsonBody([]byte(`["a"]`)), "", BadBody},
		{"huge body", jsonBody([]byte(`{"status":200,"data":"` + strings.Repeat("a", maxAPIBody) + `"}`)), "", BadBody},
		{"HTTP 500", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) }, "", BadStatus},
		{"HTTP 404", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }, "", BadStatus},
		{"HTTP 429", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "slow down", 429) }, "", BadStatus},
		{"slow answer", func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
			}
		}, "", Timeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c.text = tt.h
			got, outcome := cl.Text(context.Background())
			if got != tt.want || outcome != tt.outcome {
				t.Fatalf("Text = %q, %s; want %q, %s", got, outcome, tt.want, tt.outcome)
			}
		})
	}
}

func TestTextWhenTheServerIsGone(t *testing.T) {
	c := newCandaan(t)
	cl := clientFor(c, nil, nil)
	c.Close()
	if got, outcome := cl.Text(context.Background()); got != "" || outcome == OK {
		t.Fatalf("Text = %q, %s", got, outcome)
	}
}

func TestCleanTextNeverAcceptsWhatItShouldNot(t *testing.T) {
	for _, s := range []string{"", " ", "\u00a0", "a\rb", "a\tb", "\x1b[31mred", "x\u0085y", "bad\xffbyte", "\ufffd"} {
		if got, ok := CleanText(s); ok && s != "\u00a0" {
			t.Errorf("CleanText(%q) = %q, true", s, got)
		}
	}
	if got, ok := CleanText("  hai  "); !ok || got != "hai" {
		t.Errorf("CleanText = %q %v", got, ok)
	}
}

// ---- pictures ----

func TestImageJokeOK(t *testing.T) {
	for _, tt := range []struct {
		name string
		body []byte
		typ  string
		want string
	}{
		{"png", pngOf(40, 30), "image/png", "image/png"},
		{"jpeg", jpegOf(40, 30), "image/jpeg", "image/jpeg"},
		{"jpeg with a lying content type", jpegOf(40, 30), "image/png", "image/jpeg"},
		{"png without a content type", pngOf(40, 30), "", "image/png"},
		{"4000 x 4000 limit", pngOf(4000, 1), "image/png", "image/png"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ps := newPictureServer(t, serve(tt.typ, tt.body))
			c := newCandaan(t)
			c.image = jsonBody(envelopeOf(200, map[string]string{"url": ps.URL + "/p", "source": "https://example.com"}))
			img, outcome := clientFor(c, ps.fetcherFor(ps.addr()), nil).Image(context.Background())
			if outcome != OK || img.Type != tt.want || !bytes.Equal(img.Data, tt.body) {
				t.Fatalf("Image = %d bytes %q, %s", len(img.Data), img.Type, outcome)
			}
		})
	}
}

func TestImageJokeFailures(t *testing.T) {
	big := append(pngOf(10, 10), bytes.Repeat([]byte{0}, MaxImageBytes)...) // a valid PNG followed by 1 MB
	exactly := pngOf(10, 10)
	exactly = append(exactly, bytes.Repeat([]byte{0}, MaxImageBytes-len(exactly))...) // exactly 1 MB: accepted
	tests := []struct {
		name    string
		h       http.HandlerFunc
		outcome string
	}{
		{"exactly 1 MB", serve("image/png", exactly), OK},
		{"one byte over 1 MB", serve("image/png", append(exactly, 0)), BadImage},
		{"far over 1 MB", serve("image/png", big), BadImage},
		{"not an image, claims to be a PNG", serve("image/png", []byte("<html><script>alert(1)</script></html>")), BadImage},
		{"a GIF", serve("image/gif", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")), BadImage},
		{"a WebP", serve("image/webp", append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 40)...)), BadImage},
		{"an SVG", serve("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)), BadImage},
		{"empty", serve("image/png", nil), BadImage},
		{"PNG magic bytes, nothing after", serve("image/png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}), BadImage},
		{"JPEG magic bytes, garbage after", serve("image/jpeg", append([]byte{0xFF, 0xD8, 0xFF}, bytes.Repeat([]byte{7}, 50)...)), BadImage},
		{"a JPEG that says it is a PNG header", serve("image/png", append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, jpegOf(8, 8)...)), BadImage},
		{"4001 pixels wide", serve("image/png", pngOf(4001, 1)), BadImage},
		{"4001 pixels high", serve("image/png", pngOf(1, 4001)), BadImage},
		{"a truncated PNG", serve("image/png", pngOf(40, 30)[:20]), BadImage},
		{"HTTP 404", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }, BadImage},
		{"HTTP 500", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", 500) }, BadImage},
		{"HTTP 204", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }, BadImage},
		{"slow picture", func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
			}
		}, Timeout},
		{"a picture that never ends", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngOf(40, 30))
			fl := w.(http.Flusher)
			for i := 0; i < 100; i++ {
				_, _ = w.Write(make([]byte, 64<<10))
				fl.Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}, BadImage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := newPictureServer(t, tt.h)
			c := newCandaan(t)
			c.image = jsonBody(envelopeOf(200, map[string]string{"url": ps.URL + "/p", "source": "s"}))
			img, outcome := clientFor(c, ps.fetcherFor(ps.addr()), nil).Image(context.Background())
			if outcome != tt.outcome {
				t.Fatalf("outcome = %s, want %s", outcome, tt.outcome)
			}
			if outcome != OK && len(img.Data) != 0 {
				t.Fatal("bytes came with a failure")
			}
			if outcome == OK && len(img.Data) > MaxImageBytes {
				t.Fatal("more than 1 MB accepted")
			}
		})
	}
}

func TestImageAnswerOfTheAPIIsChecked(t *testing.T) {
	c := newCandaan(t)
	cl := clientFor(c, NewFetcher(), nil)
	for name, body := range map[string][]byte{
		"data is a string":  envelopeOf(200, "https://x"),
		"no url":            envelopeOf(200, map[string]string{"source": "s"}),
		"empty url":         envelopeOf(200, map[string]string{"url": ""}),
		"url is a number":   envelopeOf(200, map[string]any{"url": 5}),
		"a very long url":   envelopeOf(200, map[string]string{"url": "https://example.com/" + strings.Repeat("a", 3000)}),
		"broken":            []byte(`{"status":200,"data":{"url":`),
		"status 404 inside": envelopeOf(404, map[string]string{"url": "https://example.com/a.png"}),
	} {
		c.image = jsonBody(body)
		if img, outcome := cl.Image(context.Background()); outcome == OK || len(img.Data) != 0 {
			t.Errorf("%s: outcome %s", name, outcome)
		}
	}
}

// ---- where a picture may come from ----

func TestOnlyHTTPSAddressesAreFetched(t *testing.T) {
	ps := newPictureServer(t, serve("image/png", pngOf(5, 5)))
	f := ps.fetcherFor(ps.addr())
	for _, u := range []string{
		"http://" + ps.addr() + "/p", "ftp://example.com/a.png", "file:///etc/passwd", "gopher://example.com/", "javascript:alert(1)",
		"data:image/png;base64,AAAA", "//example.com/a.png", "example.com/a.png", "", "https:///nohost", "https://user:pw@example.com/a.png",
		"https://", "HTTP://example.com/", " https://example.com/", "https://exa mple.com/",
	} {
		if _, err := f.Fetch(context.Background(), u); err == nil {
			t.Errorf("%q was fetched", u)
		}
	}
	if ps.hitCount() != 0 {
		t.Fatalf("the server was reached %d times", ps.hitCount())
	}
	if _, err := f.Fetch(context.Background(), ps.URL+"/p"); err != nil {
		t.Fatalf("a good https address: %v", err)
	}
}

func TestParseURL(t *testing.T) {
	if u, err := ParseURL("https://img.example.com/a/b.jpg?x=1"); err != nil || u.Hostname() != "img.example.com" {
		t.Fatalf("good address: %v", err)
	}
	for _, bad := range []string{"http://a.com/x", "https://a.com@b.com/x", "https://:443/x", "https://" + strings.Repeat("a", 3000) + ".com"} {
		if _, err := ParseURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAddressesThatAreNeverConnected(t *testing.T) {
	allowed := []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "172.15.0.1", "172.32.0.1", "100.63.255.255", "100.128.0.1", "2606:4700:4700::1111", "2a00:1450:4001:81b::200e"}
	blocked := []string{
		"127.0.0.1", "127.1.2.3", "127.255.255.255", "::1", "0.0.0.0", "::", "10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255",
		"192.168.0.1", "192.168.255.255", "169.254.169.254", "169.254.0.1", "fe80::1", "fe80::a00:27ff:fe4e:66a1", "fd00:ec2::254", "fc00::1",
		"fdff::1", "100.64.0.1", "100.100.100.200", "100.127.255.255", "224.0.0.1", "239.255.255.250", "ff02::1", "ff05::2", "255.255.255.255",
		"240.0.0.1", "198.18.0.1", "198.19.255.255", "192.0.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1", "0.1.2.3",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:192.168.1.1", "::ffff:169.254.169.254", "64:ff9b::7f00:1", "64:ff9b::a00:1",
		"2002:7f00:1::", "2002:a00:1::", "2001::1", "2001:db8::1", "100::1",
	}
	for _, s := range allowed {
		if !AddrAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s blocked", s)
		}
	}
	for _, s := range blocked {
		if AddrAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s allowed", s)
		}
	}
	if AddrAllowed(netip.Addr{}) {
		t.Error("the zero address is allowed")
	}
	if AddrAllowed(netip.MustParseAddr("fe80::1%eth0")) || AddrAllowed(netip.MustParseAddr("2606:4700::1%eth0")) {
		t.Error("an address with a zone is allowed")
	}
}

// The real fetcher refuses loopback, private, link-local and metadata addresses
// when it connects: also when a host name resolves to one.
func TestRealFetcherRefusesInternalAddresses(t *testing.T) {
	ps := newPictureServer(t, serve("image/png", pngOf(5, 5)))
	f := NewFetcher()
	_, port, _ := strings.Cut(ps.addr(), ":")
	for _, u := range []string{
		"https://" + ps.addr() + "/p",     // 127.0.0.1
		"https://[::1]:" + port + "/p",    // ::1
		"https://localhost:" + port + "/", // a name that resolves to loopback
		"https://10.0.0.5/a.png",
		"https://172.16.3.4/a.png",
		"https://192.168.1.10/a.png",
		"https://169.254.169.254/latest/meta-data/",
		"https://[fd00:ec2::254]/latest",
		"https://100.100.100.200/a",
		"https://[::ffff:127.0.0.1]:" + port + "/",
		"https://0.0.0.0:" + port + "/",
		"https://2130706433:" + port + "/", // 127.0.0.1 as one number
		"https://0x7f.0.0.1:" + port + "/", // hexadecimal
		"https://127.1:" + port + "/",      // short form
	} {
		img, err := f.Fetch(context.Background(), u)
		if err == nil || len(img.Data) != 0 {
			t.Errorf("%s was fetched", u)
		}
	}
	if ps.hitCount() != 0 {
		t.Fatalf("the local server was reached %d times", ps.hitCount())
	}
}

func TestFetcherIgnoresTheProxyOfTheEnvironment(t *testing.T) {
	proxyHit := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { proxyHit = true }))
	defer proxy.Close()
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("https_proxy", proxy.URL)
	t.Setenv("ALL_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	ps := newPictureServer(t, serve("image/png", pngOf(5, 5)))
	if _, err := ps.fetcherFor(ps.addr()).Fetch(context.Background(), ps.URL+"/p"); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if proxyHit {
		t.Fatal("the request went to the proxy")
	}
}

// ---- redirects ----

func TestRedirects(t *testing.T) {
	png5 := pngOf(5, 5)
	final := newPictureServer(t, serve("image/png", png5))
	// chain(k) redirects k+1 times (/r0 to /r1 ... to the target)
	chain := func(n int, target string) *pictureServer {
		var ps *pictureServer
		ps = newPictureServer(t, func(w http.ResponseWriter, r *http.Request) {
			var step int
			_, _ = fmt.Sscanf(r.URL.Path, "/r%d", &step)
			if step >= n {
				http.Redirect(w, r, target, http.StatusFound)
				return
			}
			http.Redirect(w, r, fmt.Sprintf("/r%d", step+1), http.StatusFound)
		})
		return ps
	}
	reach := func(ps *pictureServer, more ...string) *Fetcher {
		return ps.fetcherFor(append([]string{ps.addr()}, more...)...)
	}

	t.Run("one redirect is followed", func(t *testing.T) {
		ps := chain(0, final.URL+"/p")
		if _, err := reach(ps, final.addr()).Fetch(context.Background(), ps.URL+"/r0"); err != nil {
			t.Fatalf("one redirect: %v", err)
		}
	})
	t.Run("two redirects are followed", func(t *testing.T) {
		ps := chain(1, final.URL+"/p")
		if _, err := reach(ps, final.addr()).Fetch(context.Background(), ps.URL+"/r0"); err != nil {
			t.Fatalf("two redirects: %v", err)
		}
	})
	t.Run("a third redirect is refused", func(t *testing.T) {
		before := final.hitCount()
		ps := chain(2, final.URL+"/p")
		if _, err := reach(ps, final.addr()).Fetch(context.Background(), ps.URL+"/r0"); err == nil {
			t.Fatal("three redirects were followed")
		}
		if final.hitCount() != before {
			t.Fatal("the end of a too long chain was reached")
		}
	})
	t.Run("a redirect loop ends", func(t *testing.T) {
		ps := newPictureServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/again", http.StatusFound) })
		if _, err := reach(ps).Fetch(context.Background(), ps.URL+"/x"); err == nil {
			t.Fatal("a loop was followed")
		}
		if ps.hitCount() > MaxRedirects+1 {
			t.Fatalf("%d requests in a loop", ps.hitCount())
		}
	})
	t.Run("a redirect to plain http is refused", func(t *testing.T) {
		plain := httptest.NewServer(http.HandlerFunc(serve("image/png", png5)))
		defer plain.Close()
		ps := chain(0, plain.URL+"/p")
		if _, err := reach(ps, strings.TrimPrefix(plain.URL, "http://")).Fetch(context.Background(), ps.URL+"/r0"); err == nil {
			t.Fatal("a redirect to http was followed")
		}
	})
	for _, target := range []string{
		"https://127.0.0.1/a.png", "https://10.1.2.3/a.png", "https://192.168.0.9/a.png", "https://169.254.169.254/latest/meta-data/",
		"https://[::1]/a.png", "https://localhost/a.png", "https://[fd00:ec2::254]/",
	} {
		t.Run("a redirect to "+target+" is refused", func(t *testing.T) {
			ps := chain(0, target)
			if _, err := reach(ps).Fetch(context.Background(), ps.URL+"/r0"); err == nil {
				t.Fatal("a redirect to an internal address was followed")
			}
		})
	}
	t.Run("a redirect to another local server is refused by the address check", func(t *testing.T) {
		before := final.hitCount()
		ps := chain(0, final.URL+"/p")
		if _, err := reach(ps).Fetch(context.Background(), ps.URL+"/r0"); err == nil { // final.addr() not reachable
			t.Fatal("followed")
		}
		if final.hitCount() != before {
			t.Fatal("the internal server was reached")
		}
	})
}

// ---- nothing is stored: no disk, no text in the log ----

func TestNothingIsWrittenToDisk(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TEMP", dir)
	t.Setenv("TMP", dir)
	ps := newPictureServer(t, serve("image/png", pngOf(40, 30)))
	c := newCandaan(t)
	c.text = jsonBody(envelopeOf(200, "satu candaan"))
	c.image = jsonBody(envelopeOf(200, map[string]string{"url": ps.URL + "/p", "source": "s"}))
	cl := clientFor(c, ps.fetcherFor(ps.addr()), nil)
	for i := 0; i < 3; i++ {
		cl.Text(context.Background())
		cl.Image(context.Background())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("%d files appeared in the temp dir", len(entries))
	}
}

// The package never opens a file for writing: no os.Create, WriteFile or OpenFile,
// no temporary file, no database package, no http cache.
func TestPackageHasNoWritingCode(t *testing.T) {
	forbidden := regexp.MustCompile(`os\.(Create|WriteFile|OpenFile|MkdirAll|Mkdir|Rename|CreateTemp|MkdirTemp)|ioutil\.|"database/sql"|internal/store|\.SetKV|SetSetting\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, loc := range forbidden.FindAllIndex(b, -1) {
			line := bytes.Count(b[:loc[0]], []byte("\n")) + 1
			// the one write is the mode setting in service.go
			if (f == "service.go" || f == "settings.go") && regexp.MustCompile(`^SetSetting\(ctx, (ModeKey|KeyShow|KeyMorning|KeyTimes|KeyClick|KeyLimit),`).Match(b[loc[0]:min(loc[1]+30, len(b))]) {
				continue // the mode and the five timing settings are the only writes
			}
			if f == "service.go" && strings.Contains(string(b[loc[0]:min(loc[1]+30, len(b))]), "SetSetting(ctx context.Context") {
				continue // the interface declaration
			}
			t.Errorf("%s:%d: %q", f, line, b[loc[0]:loc[1]])
		}
	}
}

type recordLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *recordLog) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.buf.Write(p)
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

func TestLogHasNoContent(t *testing.T) {
	const secretJoke = "rahasia-candaan-tidak-boleh-dicatat"
	const secretURL = "gambar-rahasia-tidak-boleh-dicatat"
	ps := newPictureServer(t, serve("image/png", pngOf(40, 30)))
	c := newCandaan(t)
	rl := &recordLog{}
	cl := clientFor(c, ps.fetcherFor(ps.addr()), rl.logger())

	c.text = jsonBody(envelopeOf(200, secretJoke))
	cl.Text(context.Background())
	c.text = jsonBody(envelopeOf(200, secretJoke+strings.Repeat("x", 300))) // too long: bad_body
	cl.Text(context.Background())
	c.text = func(w http.ResponseWriter, r *http.Request) { http.Error(w, secretJoke, 500) }
	cl.Text(context.Background())
	c.image = jsonBody(envelopeOf(200, map[string]string{"url": ps.URL + "/" + secretURL, "source": "https://" + secretURL + ".example"}))
	cl.Image(context.Background())
	c.image = jsonBody(envelopeOf(200, map[string]string{"url": "https://10.0.0.1/" + secretURL, "source": "s"}))
	cl.Image(context.Background())

	out := rl.buf.String()
	for _, secret := range []string{secretJoke, secretURL, "10.0.0.1", ps.addr(), "127.0.0.1", "error", "err="} {
		if strings.Contains(out, secret) {
			t.Fatalf("the log contains %q:\n%s", secret, out)
		}
	}
	for _, want := range []string{"result=ok", "result=bad_body", "result=bad_status", "result=bad_image", "kind=teks", "kind=gambar", "ms=", "bytes="} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %q:\n%s", want, out)
		}
	}
	if lines := strings.Count(out, "\n"); lines != 5 {
		t.Errorf("%d log lines for 5 jokes", lines)
	}
}

// ---- defaults and modes ----

func TestDefaultSentences(t *testing.T) {
	ds := Defaults()
	if len(ds) < 20 || len(ds) > 30 {
		t.Fatalf("%d default sentences (PRD: 20 to 30)", len(ds))
	}
	seen := map[string]bool{}
	for _, d := range ds {
		if _, ok := CleanText(d); !ok || utf8.RuneCountInString(d) > MaxText {
			t.Errorf("a default does not pass its own check: %q", d)
		}
		if seen[d] {
			t.Errorf("a duplicate: %q", d)
		}
		seen[d] = true
	}
	for i := 0; i < 200; i++ {
		if !seen[Default(nil)] {
			t.Fatal("Default returned a sentence that is not in the list")
		}
	}
	if Default(func(n int) int { return n - 1 }) == "" || Default(func(int) int { return 0 }) == "" {
		t.Fatal("empty default")
	}
}

type fakeSettings struct {
	mu     sync.Mutex
	values map[string]any
	writes []string
	getErr error
}

func (f *fakeSettings) GetSetting(_ context.Context, key string, dst any) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return false, f.getErr
	}
	v, ok := f.values[key]
	if !ok {
		return false, nil
	}
	b, _ := json.Marshal(v)
	return true, json.Unmarshal(b, dst)
}

func (f *fakeSettings) SetSetting(_ context.Context, key string, value any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.values == nil {
		f.values = map[string]any{}
	}
	f.values[key] = value
	f.writes = append(f.writes, key)
	return nil
}

type fakeSource struct {
	text      string
	textOut   string
	img       Image
	imgOut    string
	textCalls int
	imgCalls  int
}

func (f *fakeSource) Text(context.Context) (string, string) { f.textCalls++; return f.text, f.textOut }
func (f *fakeSource) Image(context.Context) (Image, string) { f.imgCalls++; return f.img, f.imgOut }

func newService(mode string) (*Service, *fakeSettings, *fakeSource) {
	st := &fakeSettings{}
	if mode != "" {
		st.values = map[string]any{ModeKey: mode}
	}
	src := &fakeSource{text: "satu candaan", textOut: OK, img: Image{Data: []byte("x"), Type: "image/png"}, imgOut: OK}
	return &Service{Source: src, Settings: st}, st, src
}

func TestModesDecideWhatMayShow(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		mode        string
		text, photo bool
	}{
		{"", true, false}, // the default is teks
		{ModeText, true, false},
		{ModeOff, false, false},
		{ModePhoto, false, true},
		{ModeMix, true, true},
		{"rusak", true, false}, // an unknown stored value falls back to the default
	}
	for _, tt := range tests {
		s, _, src := newService(tt.mode)
		_, gotText := s.Joke(ctx, KindText)
		_, gotPhoto := s.Joke(ctx, KindPhoto)
		if gotText != tt.text || gotPhoto != tt.photo {
			t.Errorf("mode %q: text %v photo %v, want %v %v", tt.mode, gotText, gotPhoto, tt.text, tt.photo)
		}
		if !tt.photo && src.imgCalls != 0 {
			t.Errorf("mode %q: a picture was fetched although it may not show", tt.mode)
		}
		if !tt.text && src.textCalls != 0 {
			t.Errorf("mode %q: a text was fetched although it may not show", tt.mode)
		}
	}
	if s, _, _ := newService(""); s.Mode(ctx) != ModeText {
		t.Error("the default mode is not teks")
	}
	s, st, _ := newService(ModePhoto)
	st.getErr = errors.New("db down")
	if s.Mode(ctx) != DefaultMode {
		t.Error("an unreadable setting did not fall back to the default")
	}
}

func TestPicturesNeverShowUnlessChosen(t *testing.T) {
	for _, mode := range []string{"", ModeOff, ModeText, "x"} {
		if AllowsKind(mode, KindPhoto) {
			t.Errorf("mode %q allows pictures", mode)
		}
	}
	if AllowsKind(ModePhoto, "video") || AllowsKind(ModeMix, "") {
		t.Error("an unknown kind is allowed")
	}
}

func TestSourceFailureIsNotAnErrorAndNeverCarriesContent(t *testing.T) {
	ctx := context.Background()
	for _, out := range []string{Timeout, BadStatus, BadBody, BadImage} {
		s, _, src := newService(ModeMix)
		src.textOut, src.imgOut = out, out
		src.text = "dont-leak"
		if r, ok := s.Joke(ctx, KindText); ok {
			t.Errorf("%s: ok %+v", out, r)
		}
		if r, ok := s.Joke(ctx, KindPhoto); ok {
			t.Errorf("%s: ok %+v", out, r)
		}
	}
}

func TestOnlyTheModeIsWritten(t *testing.T) {
	ctx := context.Background()
	s, st, _ := newService("")
	for i := 0; i < 5; i++ {
		s.Joke(ctx, KindText)
		s.Joke(ctx, KindPhoto)
		s.Sample(ctx, nil)
		s.Mode(ctx)
	}
	if len(st.writes) != 0 {
		t.Fatalf("jokes wrote %v while only reading", st.writes)
	}
	for _, m := range Modes {
		if err := s.SetMode(ctx, m); err != nil {
			t.Fatalf("SetMode(%s): %v", m, err)
		}
	}
	for _, bad := range []string{"", "Teks", "random", "gambar ", "mati;drop"} {
		if err := s.SetMode(ctx, bad); err == nil {
			t.Errorf("SetMode(%q) accepted", bad)
		}
	}
	for _, k := range st.writes {
		if k != ModeKey {
			t.Fatalf("a write to %q", k)
		}
	}
	if len(st.writes) != len(Modes) || ModeKey != "jokes.mode" {
		t.Fatalf("writes = %v", st.writes)
	}
	if len(st.values) != 1 {
		t.Fatalf("the settings hold %v", st.values)
	}
}

func TestSampleFallsBackToADefaultSentence(t *testing.T) {
	ctx := context.Background()
	s, _, src := newService(ModeText)
	src.textOut = Timeout
	r, ok := s.Sample(ctx, func(int) int { return 0 })
	if !ok || r.Kind != KindText || r.Text != Defaults()[0] {
		t.Fatalf("Sample = %+v %v", r, ok)
	}
	s, _, src = newService(ModePhoto)
	src.imgOut = BadImage
	if r, ok := s.Sample(ctx, func(int) int { return 1 }); !ok || r.Kind != KindText || r.Text == "" {
		t.Fatalf("a failed picture: %+v %v", r, ok)
	}
	s, _, _ = newService(ModeOff)
	if _, ok := s.Sample(ctx, nil); ok {
		t.Fatal("a sample in mode mati")
	}
	s, _, src = newService(ModeMix)
	if r, _ := s.Sample(ctx, func(int) int { return 1 }); r.Kind != KindPhoto || len(r.Image.Data) == 0 {
		t.Fatalf("mix picked %+v", r)
	}
	if r, _ := s.Sample(ctx, func(int) int { return 0 }); r.Kind != KindText || r.Text != src.text {
		t.Fatalf("mix picked %+v", r)
	}
}

// The cover of a song may come only from the hosts of the allow-list (Fase 22d): a host that is not
// on it is refused before any connection, and so is a redirect to one.
func TestFetcherAllowList(t *testing.T) {
	ps := newPictureServer(t, serve("image/png", pngOf(5, 5)))
	f := ps.fetcherFor(ps.addr())
	f.AllowHost = func(h string) bool { return h == "i.scdn.co" }
	if _, err := f.Fetch(context.Background(), ps.URL+"/p"); err == nil {
		t.Fatal("a host outside the list was fetched")
	}
	if ps.hits != 0 {
		t.Fatalf("the server was reached %d times", ps.hits)
	}
	f.AllowHost = func(h string) bool { return h == "127.0.0.1" }
	if _, err := f.Fetch(context.Background(), ps.URL+"/p"); err != nil {
		t.Fatalf("a host on the list: %v", err)
	}
	// a redirect to a host outside the list stops
	red := newPictureServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/x.png", http.StatusFound)
	})
	g := red.fetcherFor(red.addr())
	g.AllowHost = func(h string) bool { return h == "127.0.0.1" }
	if _, err := g.Fetch(context.Background(), red.URL+"/p"); err == nil {
		t.Fatal("a redirect off the list was followed")
	}
}
