package main

/*
#cgo CFLAGS: -x objective-c -fmodules
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
void cpShowLauncher(char *html);
void cpCloseLauncher(void);
int cpLauncherFrame(double x, double y, double w, double h, double *out);
void cpFocusLauncher(void);
void cpFocusPid(int pid);
*/
import "C"

import (
	"math"
	"sync"
)

// The one launcher window on screen, if any: Cocoa calls back into it.
var shown struct {
	sync.Mutex
	h      launcherHandlers
	closed chan struct{}
}

//export goLauncherMessage
func goLauncherMessage(fn, arg *C.char) *C.char {
	shown.Lock()
	h := shown.h
	shown.Unlock()
	reply := ""
	switch C.GoString(fn) {
	case "watch":
		reply = h.watch(C.GoString(arg))
	case "download":
		h.download()
	case "licenses":
		h.licenses()
	case "forget":
		h.forget(C.GoString(arg))
	case "setVpn":
		h.setVpn(C.GoString(arg))
	case "setUpload":
		h.setUpload(C.GoString(arg))
	case "setEngine":
		reply = h.setEngine(C.GoString(arg))
	case "lists": // called off the main thread: a download takes seconds
		reply = h.lists(C.GoString(arg))
	}
	return C.CString(reply) // freed by the caller
}

//export goLauncherClosed
func goLauncherClosed() {
	shown.Lock()
	defer shown.Unlock()
	if shown.closed != nil {
		close(shown.closed)
		shown.closed = nil
	}
}

// webViewOpener opens the launcher in a WKWebView window, which macOS 14+ always has.
func webViewOpener(string) windowOpener {
	return func(html string, h launcherHandlers) launcherWindow {
		closed := make(chan struct{})
		shown.Lock()
		shown.h, shown.closed = h, closed
		shown.Unlock()
		C.cpShowLauncher(C.CString(html)) // freed by the callee
		return launcherWindow{close: func() { C.cpCloseLauncher() }, closed: closed}
	}
}

// launcherFrame is a windowFrame: mpv counts in points here, as the page does.
func launcherFrame(slot cssRect) (start, move, screen rect, shown, active, ok bool) {
	var out [8]C.double
	res := C.cpLauncherFrame(C.double(slot.X), C.double(slot.Y), C.double(slot.W), C.double(slot.H), &out[0])
	if res == 0 {
		return
	}
	r := func(x, y C.double) rect {
		return rect{int(math.Round(float64(x))), int(math.Round(float64(y))), int(math.Round(slot.W)), int(math.Round(slot.H))}
	}
	screen = rect{int(out[4]), int(out[5]), int(out[6]), int(out[7])}
	return r(out[2], out[3]), r(out[0], out[1]), screen, res&2 != 0, res&4 != 0, true
}

func focusLauncher() { C.cpFocusLauncher() }

func focusPlayer(pid int, _ mpvCtl) { C.cpFocusPid(C.int(pid)) }

// miniAvailable: the mini floats over the launcher.
func miniAvailable() bool { return true }
