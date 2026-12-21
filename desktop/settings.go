package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
)

// settings is settings.json in the data dir: what the viewer chose.
type settings struct {
	HandleLinks *bool  `json:"handleLinks,omitempty"` // Windows: take acestream:// from another app
	Vpn         string `json:"vpn"`                   // WARP: "auto", "on" or "off"
	Engine      bool   `json:"engine"`                // other apps play through 127.0.0.1:6878
	Upload      string `json:"upload"`                // upload limit, one of uploadLevels
}

// uploadLevels are the upload limits in slider order, as mobile.SetUpload takes them.
var uploadLevels = []string{"off", "0.5", "1", "3", "5", "unlimited"}

// loadSettings never fails: a missing or broken file is the defaults.
func loadSettings(dir string) settings {
	var s settings
	b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if json.Unmarshal(b, &s) != nil {
		s = settings{}
	}
	if s.Vpn != "on" && s.Vpn != "off" {
		s.Vpn = "auto"
	}
	if !slices.Contains(uploadLevels, s.Upload) {
		s.Upload = "unlimited"
	}
	return s
}

// saveVpn stores a new WARP mode, keeping the other settings.
func saveVpn(dir, mode string) {
	s := loadSettings(dir)
	s.Vpn = mode
	if err := saveSettings(dir, s); err != nil {
		log.Print("settings: ", err)
	}
}

// saveUpload stores a new upload limit, keeping the other settings.
func saveUpload(dir, level string) {
	s := loadSettings(dir)
	s.Upload = level
	if err := saveSettings(dir, s); err != nil {
		log.Print("settings: ", err)
	}
}

// saveEngine stores whether the engine for other apps runs, keeping the other settings.
func saveEngine(dir string, on bool) {
	s := loadSettings(dir)
	s.Engine = on
	if err := saveSettings(dir, s); err != nil {
		log.Print("settings: ", err)
	}
}

// saveSettings replaces the file whole, so a crash mid-write leaves the old one.
func saveSettings(dir string, s settings) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	f, err := os.CreateTemp(dir, "settings.json.tmp*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, "settings.json"))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
