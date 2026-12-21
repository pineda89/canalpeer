package lists

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"canalpeer.com/core/ace"
	"canalpeer.com/core/route"
)

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || err.Error() != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
}

func TestFetchOK(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "CanalPeer" {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		w.Write([]byte("#EXTM3U\n"))
	})
	text, err := Fetch(context.Background(), srv.URL)
	if err != nil || text != "#EXTM3U\n" {
		t.Fatalf("Fetch = %q, %v", text, err)
	}
}

func TestFetchTooBig(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("a", MaxBytes+1)))
	})
	_, err := Fetch(context.Background(), srv.URL)
	wantCode(t, err, "too_big")
}

func TestFetchNotUTF8(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte{0xff, 0xfe, 'a'}) })
	_, err := Fetch(context.Background(), srv.URL)
	wantCode(t, err, "not_text")
}

func TestFetchHTTPStatus(t *testing.T) {
	srv := serve(t, http.NotFound)
	_, err := Fetch(context.Background(), srv.URL)
	wantCode(t, err, "http_404")
}

func TestFetchSixRedirects(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path+"x", http.StatusFound)
	})
	_, err := Fetch(context.Background(), srv.URL+"/")
	wantCode(t, err, "unreachable")
}

func TestFetchBadURL(t *testing.T) {
	for _, u := range []string{"ftp://x", "x", "http://x/" + strings.Repeat("a", MaxURLLength-len("http://x/")+1)} {
		_, err := Fetch(context.Background(), u)
		if !errors.Is(err, ErrBadURL) {
			t.Errorf("Fetch(%.20q) = %v, want bad_url", u, err)
		}
	}
}

func TestFetchErrorsAreCodesWithoutURL(t *testing.T) {
	_, err := Fetch(context.Background(), "http://user:secret@127.0.0.1:1/x")
	if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("err = %v", err)
	}
}

func TestLocalAddrs(t *testing.T) {
	for s, want := range map[string]bool{
		"192.168.1.10": true, "10.0.0.1": true, "127.0.0.1": true, "169.254.1.1": true,
		"100.64.0.1": true, "::1": true, "fe80::1": true, "fd00::1": true,
		"8.8.8.8": false, "100.128.0.1": false, "2606:4700::1": false,
	} {
		if got := local(netip.MustParseAddr(s)); got != want {
			t.Errorf("local(%s) = %v", s, got)
		}
	}
}

type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

func (f dialFunc) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return f(ctx, network, address)
}

func hook[T any](t *testing.T, v *T, to T) {
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

func TestFetchLANNeverUsesRoute(t *testing.T) {
	hook(t, &routeDialer, func() ace.Dialer {
		return dialFunc(func(context.Context, string, string) (net.Conn, error) {
			t.Error("routeDialer used for a LAN address")
			return nil, errors.New("no")
		})
	})
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	if _, err := Fetch(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRemoteHostDialledUnresolved(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	for name, lk := range map[string]func(context.Context, string, string) ([]netip.Addr, error){
		"dns blocked": func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("blocked") },
		"public": func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("192.168.1.2"), netip.MustParseAddr("8.8.8.8")}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			hook(t, &lookup, lk)
			var got atomic.Value
			hook(t, &routeDialer, func() ace.Dialer {
				return dialFunc(func(ctx context.Context, network, address string) (net.Conn, error) {
					got.Store(address)
					return route.Direct().DialContext(ctx, network, srv.Listener.Addr().String())
				})
			})
			if _, err := Fetch(context.Background(), "http://lists.example:"+port+"/"); err != nil {
				t.Fatal(err)
			}
			if got.Load() != "lists.example:"+port {
				t.Fatalf("routeDialer got %v", got.Load())
			}
		})
	}
}

func TestFetchLANTriesAllAddresses(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	// The server listens on 127.0.0.1 only, so ::1 refuses.
	hook(t, &lookup, func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("::1"), netip.MustParseAddr("127.0.0.1")}, nil
	})
	hook(t, &routeDialer, func() ace.Dialer {
		return dialFunc(func(context.Context, string, string) (net.Conn, error) {
			t.Error("routeDialer used for a LAN host")
			return nil, errors.New("no")
		})
	})
	if _, err := Fetch(context.Background(), "http://nas.lan:"+port+"/"); err != nil {
		t.Fatal(err)
	}
}

func TestFetchUsesRoots(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.URL); err == nil {
		t.Fatal("fetched with system roots")
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	hook(t, &Roots, func() *x509.CertPool { return pool })
	if _, err := Fetch(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
}

func TestShown(t *testing.T) {
	for in, want := range map[string]string{
		"https://u:p@raw.githubusercontent.com/someone/lists/refs/heads/main/friends": "raw.githubusercontent.com/…/friends",
		"https://lists.example.org/playlist.m3u":                                      "lists.example.org/playlist.m3u",
		"http://user:pw@192.168.1.5:8080/get.php?username=a&password=b":               "192.168.1.5:8080/get.php",
		"https://h.com/":               "h.com/",
		"https://h.com":                "h.com",
		"https://h.com/get/tok3n#frag": "h.com/…/tok3n",
		"::":                           "",
		"ace.example/x":                "",
	} {
		got := Shown(in)
		if got != want {
			t.Errorf("Shown(%q) = %q, want %q", in, got, want)
		}
		for _, secret := range []string{"u:p", "pw", "password"} {
			if strings.Contains(got, secret) {
				t.Errorf("Shown(%q) leaks %q", in, secret)
			}
		}
	}
}
