package ssproxy

import (
	"context"
	"encoding/base64"
	"net"
	"testing"
)

func TestNewDirect(t *testing.T) {
	d, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.(*net.Dialer); !ok {
		t.Fatalf("%T", d)
	}
}

func TestNewShadowsocks(t *testing.T) {
	for _, spec := range []string{
		"ss://chacha20-ietf-poly1305:secret@10.0.0.1:8388",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:secret")) + "@10.0.0.1:8388",
	} {
		d, err := New(spec)
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if _, err := d.DialContext(context.Background(), "unix", "/x"); err == nil {
			t.Fatal("unsupported network accepted")
		}
	}
}

func TestNewRejectsBadSpecs(t *testing.T) {
	for _, spec := range []string{"socks5://h:1", "ss://h:1", "ss://nosuchcipher:pw@h:1", "ss://chacha20-ietf-poly1305:pw@"} {
		if _, err := New(spec); err == nil {
			t.Errorf("%q accepted", spec)
		}
	}
}
