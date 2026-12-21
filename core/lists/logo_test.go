package lists

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestLogoCachedOnDisk(t *testing.T) {
	dir := t.TempDir()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("png")) })
	u := srv.URL + "/a.png"
	b, err := Logo(context.Background(), dir, u)
	if err != nil || string(b) != "png" {
		t.Fatalf("Logo = %q, %v", b, err)
	}
	srv.Close()
	b, err = Logo(context.Background(), dir, u)
	if err != nil || string(b) != "png" {
		t.Fatalf("cached Logo = %q, %v", b, err)
	}
}

func TestLogoFailureAskedOnce(t *testing.T) {
	var hits atomic.Int32
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1); http.NotFound(w, r) })
	dir := t.TempDir()
	for range 2 {
		_, err := Logo(context.Background(), dir, srv.URL+"/dead.png")
		wantCode(t, err, "http_404")
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d", hits.Load())
	}
}

func TestLogoBinary(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0xff, 0xfe, 0x00}
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(png) })
	b, err := Logo(context.Background(), t.TempDir(), srv.URL+"/b.png")
	if err != nil || !bytes.Equal(b, png) {
		t.Fatalf("Logo = %v, %v", b, err)
	}
}

func TestLogoTooBig(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, MaxLogoBytes+1)) })
	dir := t.TempDir()
	_, err := Logo(context.Background(), dir, srv.URL+"/big.png")
	wantCode(t, err, "too_big")
	if files, _ := filepath.Glob(filepath.Join(dir, "logos", "*")); len(files) != 0 {
		t.Fatalf("cached: %v", files)
	}
}

// Offline or a server error says nothing lasting about the logo: the next request tries again.
func TestLogoNetworkFailureRetried(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	u := "http://" + addr + "/l.png"
	dir := t.TempDir()
	_, err = Logo(context.Background(), dir, u)
	wantCode(t, err, "unreachable")

	var hits atomic.Int32
	ln, err = net.Listen("tcp", addr)
	if err != nil {
		t.Skip("port taken meanwhile:", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch hits.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case 2:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte("png"))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	_, err = Logo(context.Background(), dir, u)
	wantCode(t, err, "http_503")
	_, err = Logo(context.Background(), dir, u)
	wantCode(t, err, "http_429")
	b, err := Logo(context.Background(), dir, u)
	if err != nil || string(b) != "png" {
		t.Fatalf("Logo = %q, %v", b, err)
	}
}
