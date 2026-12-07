//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFlatpakMpvRunsThroughAWrapperThatSharesTheDataDir(t *testing.T) {
	bin, data := t.TempDir(), filepath.Join(t.TempDir(), "it's CanalPeer")
	os.MkdirAll(data, 0o755)
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	if _, ok := flatpakMpv(data); ok {
		t.Fatal("found an mpv with no flatpak installed")
	}
	// A flatpak that knows io.mpv.Mpv and prints how it was run.
	fake := "#!/bin/sh\nif [ \"$1\" = info ]; then [ \"$2\" = io.mpv.Mpv ]; exit; fi\nprintf '%s\\n' \"$@\"\n"
	os.WriteFile(filepath.Join(bin, "flatpak"), []byte(fake), 0o755)
	path, ok := flatpakMpv(data)
	if !ok {
		t.Fatal("Flathub's mpv not found")
	}
	out, err := exec.Command(path, "--idle=yes", "a b").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Split(strings.TrimSpace(string(out)), "\n"), []string{"run", "--filesystem=" + data, "io.mpv.Mpv", "--idle=yes", "a b"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("flatpak ran with %q, want %q", got, want)
	}
	if dir := filepath.Dir(ipcPath(path)); dir != data {
		t.Fatalf("socket in %s: Flatpak's mpv only sees %s", dir, data)
	}
}
