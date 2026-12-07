package main

import (
	"errors"
	"testing"
)

// fakeEngine counts what the switch asks of the core; it never opens port 6878.
type fakeEngine struct {
	starts, stops int
	err           error
}

func newSwitch(t *testing.T, f *fakeEngine) *engineSwitch {
	return &engineSwitch{dir: t.TempDir(), start: func() error { f.starts++; return f.err }, stop: func() { f.stops++ }}
}

func TestEngineOnBusySavesOff(t *testing.T) {
	f := &fakeEngine{err: errors.New("listen tcp 127.0.0.1:6878: address already in use")}
	e := newSwitch(t, f)
	if note := e.set(true); note != txtEngineBusy {
		t.Fatalf("note %q", note)
	}
	if loadSettings(e.dir).Engine || e.note() != txtEngineBusy || f.starts != 1 {
		t.Fatalf("saved %+v, note %q, starts %d", loadSettings(e.dir), e.note(), f.starts)
	}
}

func TestEngineOnThenOff(t *testing.T) {
	f := &fakeEngine{}
	e := newSwitch(t, f)
	if note := e.set(true); note != "" || !loadSettings(e.dir).Engine || f.starts != 1 {
		t.Fatalf("on: note %q, saved %+v, starts %d", note, loadSettings(e.dir), f.starts)
	}
	if note := e.set(false); note != "" || loadSettings(e.dir).Engine || f.stops != 1 {
		t.Fatalf("off: note %q, saved %+v, stops %d", note, loadSettings(e.dir), f.stops)
	}
}

// Turning it off after a busy port forgets the busy text.
func TestEngineOffClearsNote(t *testing.T) {
	f := &fakeEngine{err: errors.New("busy")}
	e := newSwitch(t, f)
	e.set(true)
	e.set(false)
	if e.note() != "" {
		t.Fatalf("note %q", e.note())
	}
}

func TestEngineResume(t *testing.T) {
	f := &fakeEngine{}
	e := newSwitch(t, f)
	e.resume()
	if f.starts != 0 {
		t.Fatal("started with the setting off")
	}
	saveEngine(e.dir, true)
	e.resume()
	if f.starts != 1 || f.stops != 0 || !loadSettings(e.dir).Engine {
		t.Fatalf("starts %d, stops %d, saved %+v", f.starts, f.stops, loadSettings(e.dir))
	}
}

// A taken port at app start turns the setting off, and the launcher says why.
func TestEngineResumeBusy(t *testing.T) {
	f := &fakeEngine{err: errors.New("busy")}
	e := newSwitch(t, f)
	saveEngine(e.dir, true)
	e.resume()
	if loadSettings(e.dir).Engine || e.note() != txtEngineBusy {
		t.Fatalf("saved %+v, note %q", loadSettings(e.dir), e.note())
	}
}
