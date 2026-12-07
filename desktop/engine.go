package main

import (
	"log"
	"sync"
)

const txtEngineBusy = "Port 6878 is in use: close Ace Stream first."

// engineSwitch runs the engine for other apps (127.0.0.1:6878) as the setting
// says, and turns the setting back off when the port is taken.
type engineSwitch struct {
	dir   string
	start func() error
	stop  func()

	mu   sync.Mutex
	busy string // why the engine is off against the viewer's wish
}

// set turns the engine on or off, saves what came of it and returns the text
// for the settings panel ("" when it went as asked).
func (e *engineSwitch) set(on bool) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.busy = ""
	if !on {
		e.stop()
	} else if err := e.start(); err != nil {
		// The core's only failure is a taken port: the official engine is running.
		log.Print("engine: ", err)
		on, e.busy = false, txtEngineBusy
	}
	saveEngine(e.dir, on)
	return e.busy
}

// resume starts the engine at app start when the setting is on.
func (e *engineSwitch) resume() {
	if loadSettings(e.dir).Engine {
		e.set(true)
	}
}

// note is the busy text from the last attempt, for the next launcher shown.
func (e *engineSwitch) note() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.busy
}
