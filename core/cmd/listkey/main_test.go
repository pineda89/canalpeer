package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/nacl/box"
)

func TestGenThenOpen(t *testing.T) {
	key := filepath.Join(t.TempDir(), "list-report.key")
	var out bytes.Buffer
	if err := run([]string{"gen", "-out", key}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(key); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file %v, %v", fi, err)
	}
	pubHex, ok := strings.CutPrefix(strings.TrimSpace(out.String()), "public ")
	b, err := hex.DecodeString(pubHex)
	if !ok || err != nil || len(b) != 32 {
		t.Fatalf("printed %q", out.String())
	}
	var pub [32]byte
	copy(pub[:], b)
	urls := []string{"https://u:p@h/l.m3u?t=1", "http://x/y.w3u"}
	var in strings.Builder
	for _, u := range urls {
		sealed, err := box.SealAnonymous(nil, []byte(u), &pub, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		in.WriteString(base64.StdEncoding.EncodeToString(sealed) + "\n")
	}
	out.Reset()
	if err := run([]string{"open", "-key", key}, strings.NewReader(in.String()), &out); err != nil {
		t.Fatal(err)
	}
	if want := strings.Join(urls, "\n") + "\n"; out.String() != want {
		t.Fatalf("open printed %q, want %q", out.String(), want)
	}
	if err := run([]string{"gen", "-out", key}, nil, &out); err == nil {
		t.Fatal("gen overwrote an existing key")
	}
}

func TestGenRefusesRepoPath(t *testing.T) {
	wd, _ := os.Getwd()
	key := filepath.Join(wd, "test-refuse.key")
	if err := run([]string{"gen", "-out", key}, nil, &bytes.Buffer{}); err == nil {
		os.Remove(key)
		t.Fatal("gen wrote a key inside a git work tree")
	}
	if _, err := os.Stat(key); err == nil {
		os.Remove(key)
		t.Fatal("key file created")
	}
}
