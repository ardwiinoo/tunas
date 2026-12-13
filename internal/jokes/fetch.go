package jokes

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registered for image.DecodeConfig (the header only)
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"syscall"
)

// The picture of a joke comes from an address given by a third party, so it is
// untrusted. The rules (PRD section 12):
//   - https only, also after a redirect (at most MaxRedirects, each one checked);
//   - no connection to a loopback, private, link-local, multicast, unspecified or
//     cloud-metadata address. The check is made on the address a host name
//     RESOLVED to, at the moment of connecting (net.Dialer.Control), not on the
//     name, so a name that points inside (or one that changes between a check
//     and the connection: DNS rebinding) is refused;
//   - no proxy from the environment (it would take the place of that check);
//   - at most MaxImageBytes, JPEG or PNG judged by the first bytes (not by
//     Content-Type), at most MaxImageSide x MaxImageSide from the header before
//     any full decode, and nothing is written to disk.

var errBlockedAddr = errors.New("address not allowed")

var errHostNotAllowed = errors.New("host not on the allow-list")

// blockedPrefixes are ranges netip has no predicate for.
var blockedPrefixes = func() []netip.Prefix {
	var ps []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",       // "this network"
		"100.64.0.0/10",   // carrier-grade NAT (some clouds keep metadata there: 100.100.100.200)
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // documentation
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation
		"203.0.113.0/24",  // documentation
		"240.0.0.0/4",     // reserved and broadcast
		"64:ff9b::/96",    // NAT64: embeds an IPv4 address
		"64:ff9b:1::/48",  // local-use NAT64
		"100::/64",        // discard-only
		"2001::/32",       // Teredo: embeds an IPv4 address
		"2001:db8::/32",   // documentation
		"2002::/16",       // 6to4: embeds an IPv4 address
	} {
		ps = append(ps, netip.MustParsePrefix(s))
	}
	return ps
}()

// AddrAllowed reports whether a connection to ip is acceptable: a public unicast address.
func AddrAllowed(ip netip.Addr) bool {
	ip = ip.Unmap() // ::ffff:127.0.0.1 is 127.0.0.1
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if ip.Is6() && ip.Zone() != "" {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return ip.IsGlobalUnicast()
}

// controlPublic is the net.Dialer.Control that refuses unsafe resolved addresses.
func controlPublic(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errBlockedAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !AddrAllowed(ip) {
		return errBlockedAddr
	}
	return nil
}

// Fetcher downloads a picture under the rules above.
type Fetcher struct {
	client *http.Client
	// AllowHost, when set, is the list of hosts the picture may come from (the cover of a song,
	// Fase 22d): any other host is refused before a connection is made, also after a redirect.
	AllowHost func(host string) bool
}

// NewFetcher builds the fetcher for the real internet.
func NewFetcher() *Fetcher { return newFetcher(controlPublic, nil) }

// newFetcher is NewFetcher with the address check and the TLS settings
// replaceable (tests reach a local server with them; the real one never does).
func newFetcher(control func(network, address string, c syscall.RawConn) error, tlsCfg *tls.Config) *Fetcher {
	d := &net.Dialer{Timeout: TotalTimeout, Control: control}
	tr := &http.Transport{
		Proxy:                  nil, // never the environment's proxy
		DialContext:            d.DialContext,
		TLSClientConfig:        tlsCfg,
		TLSHandshakeTimeout:    TotalTimeout,
		ResponseHeaderTimeout:  TotalTimeout,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 16 << 10,
		ForceAttemptHTTP2:      true,
	}
	f := &Fetcher{}
	f.client = &http.Client{
		Transport: tr,
		Timeout:   TotalTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > MaxRedirects {
				return fmt.Errorf("more than %d redirects", MaxRedirects)
			}
			if _, err := ParseURL(req.URL.String()); err != nil {
				return err // a redirect to http (or a malformed address) stops here
			}
			if f.AllowHost != nil && !f.AllowHost(req.URL.Hostname()) {
				return errHostNotAllowed
			}
			return nil // the connection itself is checked by the dialer
		},
	}
	return f
}

// Fetch downloads and checks the picture at rawURL.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (Image, error) {
	u, err := ParseURL(rawURL)
	if err != nil {
		return Image{}, err
	}
	if f.AllowHost != nil && !f.AllowHost(u.Hostname()) {
		return Image{}, errHostNotAllowed
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Image{}, err
	}
	req.Header.Set("Accept", "image/jpeg, image/png")
	resp, err := f.client.Do(req)
	if err != nil {
		return Image{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Image{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	if resp.ContentLength > MaxImageBytes {
		return Image{}, errTooBig
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageBytes+1))
	if err != nil {
		return Image{}, err
	}
	return CheckImage(b)
}

var (
	errTooBig  = errors.New("picture too big")
	errNotImg  = errors.New("not a JPEG or PNG picture")
	errTooWide = errors.New("picture too large in pixels")
)

// CheckImage accepts JPEG and PNG judged by the first bytes, within the size
// and dimension limits; it reads only the header for the dimensions.
func CheckImage(b []byte) (Image, error) {
	if len(b) > MaxImageBytes {
		return Image{}, errTooBig
	}
	var typ, format string
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		typ, format = "image/jpeg", "jpeg"
	case bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		typ, format = "image/png", "png"
	default:
		return Image{}, errNotImg
	}
	cfg, got, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || got != format {
		return Image{}, errNotImg
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxImageSide || cfg.Height > MaxImageSide {
		return Image{}, errTooWide
	}
	return Image{Data: b, Type: typ}, nil
}

// MaxDecodePixels is the most pixels the laptop decodes (4 million, 2000 x 2000):
// decoding and scaling such a picture takes about 19 MB for a moment, a bigger
// one is refused so that the agent stays within its memory budget (the
// working-set warning is 80 MB). The server accepts up to 4000 x 4000; a bigger
// picture than this becomes a default sentence on the laptop.
const MaxDecodePixels = 4_000_000

// CheckDecodable is CheckImage plus the laptop's pixel limit.
func CheckDecodable(b []byte) (Image, error) {
	img, err := CheckImage(b)
	if err != nil {
		return Image{}, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width*cfg.Height > MaxDecodePixels {
		return Image{}, errTooWide
	}
	return img, nil
}
