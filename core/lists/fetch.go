package lists

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"canalpeer.com/core/route"
)

// Download limits, as canalpeer-web's internal/lists has them.
const (
	MaxBytes     = 4 << 20
	FetchTimeout = 20 * time.Second
	MaxRedirects = 5
	MaxURLLength = 2048
)

// Why a list could not be had, as codes the apps put into words. Errors never
// carry the URL: it may hold a user and password.
var (
	ErrBadURL      = errors.New("bad_url")
	errUnreachable = errors.New("unreachable")
	errTooBig      = errors.New("too_big")
	errNotText     = errors.New("not_text")
	errLoopback    = errors.New("loopback") // the link is of the device it was made on
)

// Roots, when set, is the trust store for downloads (package mobile adds
// Let's Encrypt's root, missing on Android 7.0); nil means the system's.
var Roots func() *x509.CertPool

// Test hooks.
var (
	routeDialer = route.Dialer
	lookup      = net.DefaultResolver.LookupNetIP
)

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// local is true for addresses on the user's own network, always dialled
// direct (WARP could not reach them).
func local(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || cgnat.Contains(a)
}

// loopback is true for a link to the device itself: localhost or 127.0.0.1.
func loopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	a, _ := netip.ParseAddr(u.Hostname())
	return a.IsLoopback() || strings.EqualFold(u.Hostname(), "localhost")
}

// Shown is a list URL as the apps show it: host (with port) and the last path
// segment, never the user, password, query or fragment; "" when it has no host.
func Shown(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	if seg := strings.Split(strings.Trim(u.Path, "/"), "/"); len(seg) > 1 {
		return u.Host + "/…/" + seg[len(seg)-1]
	}
	return u.Host + u.Path
}

// CheckURL accepts absolute http and https URLs up to MaxURLLength.
func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(raw) > MaxURLLength {
		return ErrBadURL
	}
	return nil
}

// Fetch downloads the list at raw as text.
func Fetch(ctx context.Context, raw string) (string, error) {
	b, err := get(ctx, raw, MaxBytes, true)
	return string(b), err
}

// dial reaches LAN hosts direct and hands any other host to the route
// unresolved, so a host blocked by DNS still resolves through WARP.
func dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if local(a) {
			return route.Direct().DialContext(ctx, network, address)
		}
		return routeDialer().DialContext(ctx, network, address)
	}
	addrs, err := lookup(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return routeDialer().DialContext(ctx, network, address)
	}
	for _, a := range addrs {
		if !local(a) {
			return routeDialer().DialContext(ctx, network, address)
		}
	}
	for _, a := range addrs {
		var c net.Conn
		if c, err = route.Direct().DialContext(ctx, network, net.JoinHostPort(a.Unmap().String(), port)); err == nil {
			return c, nil
		}
	}
	return nil, err
}

// get is the one download path: limits, redirects, dialling and error codes.
// utf8Only requires the body to be valid UTF-8.
func get(ctx context.Context, raw string, max int64, utf8Only bool) ([]byte, error) {
	if err := CheckURL(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, ErrBadURL
	}
	req.Header.Set("User-Agent", "CanalPeer")
	t := &http.Transport{DialContext: dial, DisableKeepAlives: true, ResponseHeaderTimeout: FetchTimeout}
	if Roots != nil {
		t.TLSClientConfig = &tls.Config{RootCAs: Roots()}
	}
	c := &http.Client{
		Timeout:   FetchTimeout,
		Transport: t,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return errUnreachable
			}
			return CheckURL(req.URL.String())
		},
	}
	resp, err := c.Do(req)
	if err != nil {
		// Never the *url.Error itself: it quotes the URL.
		if errors.Is(err, ErrBadURL) {
			return nil, ErrBadURL
		}
		return nil, errUnreachable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http_%d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, errUnreachable
	}
	if int64(len(b)) > max {
		return nil, errTooBig
	}
	if utf8Only && !utf8.Valid(b) {
		return nil, errNotText
	}
	return b, nil
}
