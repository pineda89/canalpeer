package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	yes := true
	if err := saveSettings(dir, settings{Vpn: "on", HandleLinks: &yes}); err != nil {
		t.Fatal(err)
	}
	if s := loadSettings(dir); s.Vpn != "on" || s.HandleLinks == nil || !*s.HandleLinks {
		t.Fatalf("loaded %+v", s)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestSettingsDefaultAuto(t *testing.T) {
	dir := t.TempDir()
	if s := loadSettings(dir); s.Vpn != "auto" {
		t.Fatalf("missing file: %+v", s)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{not json"), 0o644)
	if s := loadSettings(dir); s.Vpn != "auto" {
		t.Fatalf("corrupt file: %+v", s)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"vpn":"sideways"}`), 0o644)
	if s := loadSettings(dir); s.Vpn != "auto" {
		t.Fatalf("unknown mode: %+v", s)
	}
}

func TestSettingsEngine(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"vpn":"on"}`), 0o644)
	if s := loadSettings(dir); s.Engine {
		t.Fatalf("a file without the key reads as on: %+v", s)
	}
	saveEngine(dir, true)
	if s := loadSettings(dir); !s.Engine || s.Vpn != "on" {
		t.Fatalf("after saving the engine on: %+v", s)
	}
	saveEngine(dir, false)
	if s := loadSettings(dir); s.Engine {
		t.Fatalf("after saving the engine off: %+v", s)
	}
}

func TestSettingsUploadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	saveVpn(dir, "on")
	saveEngine(dir, true)
	saveUpload(dir, "3")
	if s := loadSettings(dir); s.Upload != "3" || s.Vpn != "on" || !s.Engine {
		t.Fatalf("after saving the upload level: %+v", s)
	}
}

func TestSettingsUploadDefault(t *testing.T) {
	dir := t.TempDir()
	if s := loadSettings(dir); s.Upload != "unlimited" {
		t.Fatalf("missing file: %+v", s)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"upload":"turbo"}`), 0o644)
	if s := loadSettings(dir); s.Upload != "unlimited" {
		t.Fatalf("unknown level: %+v", s)
	}
}
