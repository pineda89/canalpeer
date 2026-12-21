package stats

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const listURL = "https://u:p@example.org/l.m3u?t=1"

// captureLog sends the log package's output to the returned buffer.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(logOut) })
	return &buf
}

var logOut = log.Writer()

func TestReportListPostsURL(t *testing.T) {
	setupRoute(t, "off", "")
	srv, got := server(t, http.StatusNoContent)
	useSite(t, srv.URL)
	dir := t.TempDir()
	ReportList(dir, listURL)
	r := wait(t, got)
	id, _ := InstallID(dir)
	if r.path != "/api/app/list" || len(r.body) != 2 || r.body["install"] != id || r.body["url"] != listURL {
		t.Fatalf("got %s %v", r.path, r.body)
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
	var body atomic.Value
	body.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		buf.ReadFrom(r.Body)
		body.Store(buf.String())
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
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
		for _, bad := range []string{"u:p", "example.org", "siteuser", "sitepass"} {
			if strings.Contains(out, bad) {
				t.Fatalf("log has %q: %s", bad, out)
			}
		}
	}
	if body.Load().(string) == "" {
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
	captureLog(t)
	reportList(t.TempDir(), listURL)
	if got := n.Load(); got != 1 {
		t.Fatalf("%d requests, want 1", got)
	}
	if ups := f.ups.Load(); ups != 0 {
		t.Fatalf("tunnel brought up %d times on an HTTP status, want 0", ups)
	}
}
