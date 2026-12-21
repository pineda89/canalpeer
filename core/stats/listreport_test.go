package stats

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/nacl/box"
)

// testKeyHex is the throwaway public key listKeyHex held before the real one.
const testKeyHex = "703b806cb77969a0c4c4fa7a08e8b7a1f1976785493b9d450225ceecdb825855"

const listURL = "https://u:p@h/l.m3u?t=1"

// useKey makes ReportList seal to a fresh key pair and returns its private key.
func useKey(t *testing.T) (pub, priv *[32]byte) {
	t.Helper()
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := listKey
	listKey = pub
	t.Cleanup(func() { listKey = old })
	return pub, priv
}

// captureLog sends the log package's output to the returned buffer.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(logOut) })
	return &buf
}

var logOut = log.Writer()

func TestReportListPostsSealedURL(t *testing.T) {
	setupRoute(t, "off", "")
	srv, got := server(t, http.StatusNoContent)
	useSite(t, srv.URL)
	pub, priv := useKey(t)
	dir := t.TempDir()
	ReportList(dir, listURL)
	r := wait(t, got)
	id, _ := InstallID(dir)
	if r.path != "/api/app/list" || len(r.body) != 2 || r.body["install"] != id {
		t.Fatalf("got %s %v", r.path, r.body)
	}
	sealed, err := base64.StdEncoding.DecodeString(r.body["sealed"].(string))
	if err != nil {
		t.Fatal(err)
	}
	plain, ok := box.OpenAnonymous(nil, sealed, pub, priv)
	if !ok || string(plain) != listURL {
		t.Fatalf("opened %q, %v", plain, ok)
	}
}

func TestReportListNoDataDirSendsNothing(t *testing.T) {
	setupRoute(t, "off", "")
	srv, got := server(t, http.StatusNoContent)
	useSite(t, srv.URL)
	buf := captureLog(t)
	ReportList("", listURL)
	select {
	case r := <-got:
		t.Fatalf("sent %v", r)
	case <-time.After(300 * time.Millisecond):
	}
	if strings.Contains(buf.String(), "u:p") {
		t.Fatalf("log has the URL: %s", buf)
	}
}

func TestReportLogsNoURL(t *testing.T) {
	setupRoute(t, "off", "")
	var sealed atomic.Value
	sealed.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		buf.ReadFrom(r.Body)
		sealed.Store(buf.String())
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	useKey(t)
	for _, site := range []string{
		strings.Replace(srv.URL, "http://", "http://siteuser:sitepass@", 1),
		strings.Replace(closedSite(t), "http://", "http://siteuser:sitepass@", 1),
	} {
		useSite(t, site)
		buf := captureLog(t)
		reportList(t.TempDir(), listURL)
		out := buf.String()
		if !strings.Contains(out, "stats: list report: ") {
			t.Fatalf("no failure logged: %q", out)
		}
		for _, bad := range []string{"u:p", "h/l.m3u", "siteuser", "sitepass"} {
			if strings.Contains(out, bad) {
				t.Fatalf("log has %q: %s", bad, out)
			}
		}
		if body := sealed.Load().(string); body != "" {
			blob := body[strings.Index(body, `"sealed":"`)+10:]
			if strings.Contains(out, blob[:16]) {
				t.Fatalf("log has the sealed blob: %s", out)
			}
		}
	}
	if sealed.Load().(string) == "" {
		t.Fatal("the failing server got nothing")
	}
}

func TestReportListNoRetryLoop(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	f := setupRoute(t, "auto", srv.Listener.Addr().String())
	useSite(t, srv.URL)
	useKey(t)
	captureLog(t)
	reportList(t.TempDir(), listURL)
	if got := n.Load(); got != 1 {
		t.Fatalf("%d requests, want 1", got)
	}
	if ups := f.ups.Load(); ups != 0 {
		t.Fatalf("tunnel brought up %d times on an HTTP status, want 0", ups)
	}
}

func TestListKeyIsReal(t *testing.T) {
	b, err := hex.DecodeString(listKeyHex)
	if listKeyHex == testKeyHex || err != nil || len(b) != 32 {
		t.Fatalf("listKeyHex %q is the test key or not 32 bytes", listKeyHex)
	}
}
