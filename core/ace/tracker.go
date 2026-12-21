package ace

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Dialer opens every outbound connection the core makes: resolver HTTP,
// tracker UDP and peer TCP. *net.Dialer satisfies it; the VPN proxy is attached
// by passing another implementation.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

const (
	bep15ProtocolID = 0x41727101980
	actionConnect   = 0
	actionAnnounce  = 1
	actionScrape    = 2
	actionError     = 3

	// scrapeBatch is how many infohashes one scrape asks for: BEP 15 caps a
	// UDP scrape at about 74, and long HTTP query strings get refused.
	scrapeBatch = 70
)

// ErrNoScrape means an HTTP tracker's URL has no announce segment, so it
// has no scrape URL by convention.
var ErrNoScrape = errors.New("tracker has no scrape URL")

// TrackerTimeout is how long one UDP round trip waits before retrying.
var TrackerTimeout = 5 * time.Second

// Announce performs a BEP15 connect + announce against one udp:// tracker and
// returns the compact IPv4 peer list.
func Announce(ctx context.Context, d Dialer, trackerURL string, infohash, peerID [20]byte, port uint16, numWant int) ([]netip.AddrPort, error) {
	resp, err := announce(ctx, d, trackerURL, infohash, peerID, port, numWant, 0, 0)
	if err != nil {
		return nil, err
	}
	body := resp[20:]
	peers := make([]netip.AddrPort, 0, len(body)/6)
	for i := 0; i+6 <= len(body); i += 6 {
		addr := netip.AddrFrom4([4]byte(body[i : i+4]))
		port := binary.BigEndian.Uint16(body[i+4 : i+6])
		if port == 0 || addr.IsUnspecified() {
			continue
		}
		peers = append(peers, netip.AddrPortFrom(addr, port))
	}
	return peers, nil
}

// AnnounceCount asks a udp:// tracker for a swarm's seeders plus leechers
// without joining it: event stopped, no peers wanted, and left > 0 so the
// tracker never counts this device as a seeder.
func AnnounceCount(ctx context.Context, d Dialer, trackerURL string, infohash, peerID [20]byte) (int, error) {
	resp, err := announce(ctx, d, trackerURL, infohash, peerID, 0, 0, 1, eventStopped)
	if err != nil {
		return 0, err
	}
	return int(binary.BigEndian.Uint32(resp[12:16])) + int(binary.BigEndian.Uint32(resp[16:20])), nil
}

const eventStopped = 3

// announce sends one BEP15 announce and returns the reply: action(4) txn(4)
// interval(4) leechers(4) seeders(4), then 6 bytes per peer.
func announce(ctx context.Context, d Dialer, trackerURL string, infohash, peerID [20]byte, port uint16, numWant int, left uint64, event uint32) ([]byte, error) {
	u, err := url.Parse(trackerURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "udp" {
		return nil, fmt.Errorf("not a udp tracker: %s", trackerURL)
	}
	conn, host, connID, err := udpConnect(ctx, d, u)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	txn := randUint32()
	req := binary.BigEndian.AppendUint64(nil, connID)
	req = binary.BigEndian.AppendUint32(req, actionAnnounce)
	req = binary.BigEndian.AppendUint32(req, txn)
	req = append(req, infohash[:]...)
	req = append(req, peerID[:]...)
	req = binary.BigEndian.AppendUint64(req, 0) // downloaded
	req = binary.BigEndian.AppendUint64(req, left)
	req = binary.BigEndian.AppendUint64(req, 0) // uploaded
	req = binary.BigEndian.AppendUint32(req, event)
	req = binary.BigEndian.AppendUint32(req, 0) // ip: sender's
	req = binary.BigEndian.AppendUint32(req, randUint32())
	req = binary.BigEndian.AppendUint32(req, uint32(int32(numWant)))
	req = binary.BigEndian.AppendUint16(req, port)
	resp, err := udpRoundTrip(ctx, conn, req, txn, 3)
	if err != nil {
		return nil, fmt.Errorf("announce %s: %w", host, err)
	}
	if len(resp) < 20 {
		return nil, fmt.Errorf("announce %s: short response", host)
	}
	return resp, nil
}

// udpConnect dials a udp:// tracker and performs the BEP15 connect. The
// connection's deadline follows ctx until it is closed.
func udpConnect(ctx context.Context, d Dialer, u *url.URL) (*ctxConn, string, uint64, error) {
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "2710")
	}
	c, err := d.DialContext(ctx, "udp", host)
	if err != nil {
		return nil, host, 0, err
	}
	conn := &ctxConn{Conn: c, stop: context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()) })}
	txn := randUint32()
	req := binary.BigEndian.AppendUint64(nil, bep15ProtocolID)
	req = binary.BigEndian.AppendUint32(req, actionConnect)
	req = binary.BigEndian.AppendUint32(req, txn)
	resp, err := udpRoundTrip(ctx, conn, req, txn, 3)
	if err == nil && len(resp) < 16 {
		err = errors.New("short response")
	}
	if err != nil {
		conn.Close()
		return nil, host, 0, fmt.Errorf("connect %s: %w", host, err)
	}
	return conn, host, binary.BigEndian.Uint64(resp[8:16]), nil
}

// ctxConn stops following its context once closed.
type ctxConn struct {
	net.Conn
	stop func() bool
}

func (c *ctxConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

// Scrape asks one tracker how many peers each infohash has (seeders plus
// leechers), in the order given: BEP 15 over udp://, the announce -> scrape
// URL convention over http(s)://.
func Scrape(ctx context.Context, d Dialer, trackerURL string, hashes [][20]byte) ([]int, error) {
	u, err := url.Parse(trackerURL)
	if err != nil {
		return nil, err
	}
	var batch func([][20]byte) ([]int, error)
	switch u.Scheme {
	case "udp":
		conn, host, connID, err := udpConnect(ctx, d, u)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		batch = func(hs [][20]byte) ([]int, error) { return udpScrape(ctx, conn, host, connID, hs) }
	case "http", "https":
		i := strings.LastIndex(u.Path, "/")
		if !strings.HasPrefix(u.Path[i+1:], "announce") {
			return nil, ErrNoScrape
		}
		u.Path = u.Path[:i+1] + "scrape" + u.Path[i+1+len("announce"):]
		u.RawPath = ""
		client := &http.Client{Transport: &http.Transport{DialContext: d.DialContext, DisableKeepAlives: true}}
		batch = func(hs [][20]byte) ([]int, error) { return httpScrape(ctx, client, *u, hs) }
	default:
		return nil, fmt.Errorf("unsupported tracker scheme %q", u.Scheme)
	}
	out := make([]int, 0, len(hashes))
	for i := 0; i < len(hashes); i += scrapeBatch {
		counts, err := batch(hashes[i:min(i+scrapeBatch, len(hashes))])
		if err != nil {
			return nil, err
		}
		out = append(out, counts...)
	}
	return out, nil
}

func udpScrape(ctx context.Context, conn net.Conn, host string, connID uint64, hashes [][20]byte) ([]int, error) {
	txn := randUint32()
	req := binary.BigEndian.AppendUint64(nil, connID)
	req = binary.BigEndian.AppendUint32(req, actionScrape)
	req = binary.BigEndian.AppendUint32(req, txn)
	for _, h := range hashes {
		req = append(req, h[:]...)
	}
	resp, err := udpRoundTrip(ctx, conn, req, txn, 3)
	if err != nil {
		return nil, fmt.Errorf("scrape %s: %w", host, err)
	}
	// action(4) txn(4), then seeders(4) completed(4) leechers(4) per hash
	if len(resp) < 8+12*len(hashes) {
		return nil, fmt.Errorf("scrape %s: short response", host)
	}
	out := make([]int, len(hashes))
	for i := range out {
		b := resp[8+12*i:]
		out[i] = int(binary.BigEndian.Uint32(b[0:4])) + int(binary.BigEndian.Uint32(b[8:12]))
	}
	return out, nil
}

func httpScrape(ctx context.Context, client *http.Client, u url.URL, hashes [][20]byte) ([]int, error) {
	q := u.Query()
	for _, h := range hashes {
		q.Add("info_hash", string(h[:]))
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("scrape %s: HTTP %d", u.Host, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("scrape %s: %w", u.Host, err)
	}
	v, err := Decode(body)
	if err != nil {
		return nil, fmt.Errorf("scrape %s: %w", u.Host, err)
	}
	d, _ := v.(map[string]any)
	if reason, ok := d["failure reason"].([]byte); ok {
		return nil, fmt.Errorf("tracker error: %q", reason)
	}
	files, ok := d["files"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("scrape %s: no files", u.Host)
	}
	out := make([]int, len(hashes))
	for i, h := range hashes {
		if f, ok := files[string(h[:])].(map[string]any); ok {
			seeders, _ := dictInt(f, "complete")
			leechers, _ := dictInt(f, "incomplete")
			out[i] = int(seeders + leechers)
		}
	}
	return out, nil
}

// udpRoundTrip sends req and returns the reply carrying txn, retrying on timeout
// and ignoring stray datagrams.
func udpRoundTrip(ctx context.Context, conn net.Conn, req []byte, txn uint32, retries int) ([]byte, error) {
	buf := make([]byte, 4096)
	for attempt := 0; attempt < retries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, err := conn.Write(req); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(TrackerTimeout)
		conn.SetReadDeadline(deadline)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() && time.Now().After(deadline.Add(-time.Millisecond)) {
					break // retry
				}
				return nil, err
			}
			if n < 8 || binary.BigEndian.Uint32(buf[4:8]) != txn {
				continue
			}
			if binary.BigEndian.Uint32(buf[0:4]) == actionError {
				return nil, fmt.Errorf("tracker error: %q", buf[8:n])
			}
			return append([]byte(nil), buf[:n]...), nil
		}
	}
	return nil, errors.New("no response")
}

// AnnounceAll announces to every tracker and merges unique peers. A failing
// tracker only costs its own peers; the error is returned when all failed.
func AnnounceAll(ctx context.Context, d Dialer, urls []string, infohash, peerID [20]byte, port uint16, numWant int) ([]netip.AddrPort, error) {
	type result struct {
		peers []netip.AddrPort
		err   error
	}
	results := make(chan result, len(urls))
	for _, u := range urls {
		go func() {
			p, err := Announce(ctx, d, u, infohash, peerID, port, numWant)
			results <- result{p, err}
		}()
	}
	seen := map[netip.AddrPort]bool{}
	var peers []netip.AddrPort
	var errs []error
	for range urls {
		r := <-results
		if r.err != nil {
			errs = append(errs, r.err)
		}
		for _, p := range r.peers {
			if !seen[p] {
				seen[p] = true
				peers = append(peers, p)
			}
		}
	}
	if len(errs) == len(urls) && len(urls) > 0 {
		return nil, errors.Join(errs...)
	}
	return peers, nil
}

func randUint32() uint32 {
	var b [4]byte
	rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}
