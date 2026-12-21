package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"unsafe"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	getDpiForSystem     = user32.NewProc("GetDpiForSystem")
	clientToScreen      = user32.NewProc("ClientToScreen")
	isIconic            = user32.NewProc("IsIconic")
	isWindowVisible     = user32.NewProc("IsWindowVisible")
	getForegroundWindow = user32.NewProc("GetForegroundWindow")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")
	monitorFromWindow   = user32.NewProc("MonitorFromWindow")
	getMonitorInfo      = user32.NewProc("GetMonitorInfoW")
)

// launcherHwnd is the open launcher's window; 0 without one.
var launcherHwnd atomic.Uintptr

// webViewOpener opens the launcher in WebView2, or is nil when this Windows
// has no WebView2 runtime (then the app works as before, player window only).
func webViewOpener(dataDir string) windowOpener {
	if _, err := webviewloader.GetInstalledVersion(); err != nil {
		log.Print("no WebView2: ", err)
		return nil
	}
	return func(html string, h launcherHandlers) launcherWindow {
		closed := make(chan struct{})
		ready := make(chan webview2.WebView)
		go func() {
			// A Win32 window belongs to the thread that made it, and so does its
			// message loop; WebView2 also wants that thread in a COM apartment.
			runtime.LockOSThread()
			defer close(closed)
			windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
			defer windows.CoUninitialize()
			// The window size is in physical pixels: scale it for 150 %, 200 % screens.
			scale := uint(96)
			if dpi, _, _ := getDpiForSystem.Call(); dpi != 0 {
				scale = uint(dpi)
			}
			w := webview2.NewWithOptions(webview2.WebViewOptions{
				DataPath:  filepath.Join(dataDir, "webview2"),
				AutoFocus: true,
				WindowOptions: webview2.WindowOptions{
					Title: "CanalPeer", Width: 1040 * scale / 96, Height: 680 * scale / 96, IconId: 1, Center: true,
				},
			})
			ready <- w
			if w == nil {
				return
			}
			launcherHwnd.Store(uintptr(w.Window()))
			defer launcherHwnd.Store(0)
			w.Bind("cpWatch", h.watch)
			w.Bind("cpDownload", h.download)
			w.Bind("cpLicenses", h.licenses)
			w.Bind("cpForget", h.forget)
			w.Bind("cpSetVpn", h.setVpn)
			w.Bind("cpSetEngine", h.setEngine)
			w.Bind("cpSetUpload", h.setUpload)
			// Bound calls run on the UI thread: the guide's requests (a download takes
			// seconds) run aside and answer through _cpListsDone, each its own.
			w.Bind("cpListsAsync", func(n int, req string) {
				go func() {
					reply, _ := json.Marshal(h.lists(req))
					select {
					case <-closed: // the window is gone
					default:
						w.Dispatch(func() { w.Eval(fmt.Sprintf("window._cpListsDone(%d,%s)", n, reply)) })
					}
				}()
			})
			w.Init(`window._cpN = 0; window._cpWait = {};
window._cpListsDone = (n, r) => { const f = window._cpWait[n]; delete window._cpWait[n]; if (f) f(r); };
window.cpLists = req => new Promise(r => { const n = ++window._cpN; window._cpWait[n] = r; cpListsAsync(n, req); });`)
			w.SetHtml(html)
			w.Run()
		}()
		w := <-ready
		if w == nil {
			log.Print("the launcher window could not be made")
			return launcherWindow{close: func() {}, closed: closed, failed: true}
		}
		return launcherWindow{
			close:  func() { w.Dispatch(w.Destroy) },
			closed: closed,
		}
	}
}

// launcherFrame is a windowFrame. The page's CSS pixels times its
// devicePixelRatio are the window's physical pixels, mpv's unit here; mpv
// counts --geometry from the top-left of the monitor its window is on.
func launcherFrame(slot cssRect) (start, move, screen rect, shown, active, ok bool) {
	h := launcherHwnd.Load()
	if h == 0 {
		return
	}
	var origin struct{ X, Y int32 }
	if r, _, _ := clientToScreen.Call(h, uintptr(unsafe.Pointer(&origin))); r == 0 {
		return
	}
	var mi struct {
		Size          uint32
		Monitor, Work [4]int32
		Flags         uint32
	}
	mi.Size = uint32(unsafe.Sizeof(mi))
	mon, _, _ := monitorFromWindow.Call(h, 2) // the nearest monitor
	getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	px := func(v float64) int { return int(math.Round(v * slot.DPR)) }
	at := rect{int(origin.X) + px(slot.X) - int(mi.Monitor[0]), int(origin.Y) + px(slot.Y) - int(mi.Monitor[1]), px(slot.W), px(slot.H)}
	iconic, _, _ := isIconic.Call(h)
	visible, _, _ := isWindowVisible.Call(h)
	fg, _, _ := getForegroundWindow.Call()
	// shortcut: a move to another monitor is not followed (untested here); upgrade with a Windows test machine.
	return at, at, rect{}, iconic == 0 && visible != 0, fg == h, true
}

func focusLauncher() {
	if h := launcherHwnd.Load(); h != 0 {
		setForegroundWindow.Call(h)
	}
}

// focusPlayer gives mpv's window the keyboard: allowed while the launcher
// has it, as when the playing row is chosen again.
func focusPlayer(_ int, m mpvCtl) {
	if v, err := m.get("window-id"); err == nil {
		if id, ok := v.(float64); ok {
			setForegroundWindow.Call(uintptr(id))
		}
	}
}

// miniAvailable: the mini floats over the launcher.
func miniAvailable() bool { return true }
