package mobile

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"canalpeer.com/core/lists"
	"rsc.io/qr"
)

// The page a phone's browser gets from the TV: a field for the link
// and a button that posts it to /play.
//
//go:embed receiver.html
var receiverPage []byte

// Receiver is what the TV app does when a phone sends it a channel or a list
// link.
type Receiver interface {
	Play(id string)   // a normalized content id
	Fill(text string) // a list URL, for the field the TV shows
	Stop()
}

var receiver struct {
	mu   sync.Mutex
	srv  *http.Server
	port int
	fill bool
}

// ReceiverFill is on while the TV waits for a list link: then every link a
// phone sends fills the field, an engine's link included.
func ReceiverFill(on bool) {
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	receiver.fill = on
}

// Listen starts the TV's receiver on all IPv4 interfaces and returns its port,
// for the NSD record: POST /play {"id":"…"} calls r.Play (body "channel") or,
// for a list URL, r.Fill (body "list"); POST /stop calls r.Stop, and GET / is
// the page that posts to /play. A plain listener, never through WARP. A new
// Listen replaces the previous one.
func Listen(r Receiver) (int, error) {
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return 0, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(receiverPage)
	})
	mux.HandleFunc("POST /play", func(w http.ResponseWriter, req *http.Request) {
		var body struct{ ID string }
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<10)).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		text := strings.TrimSpace(body.ID)
		u, uerr := url.Parse(text)
		list := uerr == nil && lists.CheckURL(text) == nil && !canalpeerHost(u)
		receiver.mu.Lock()
		fill := receiver.fill
		receiver.mu.Unlock()
		if fill {
			if !list {
				http.Error(w, "not_a_list", http.StatusBadRequest)
				return
			}
			r.Fill(text)
			w.Write([]byte("list"))
			return
		}
		if id, err := Normalize(text); err == nil {
			r.Play(id)
			w.Write([]byte("channel"))
		} else if list {
			r.Fill(text)
			w.Write([]byte("list"))
		} else {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	})
	mux.HandleFunc("POST /stop", func(http.ResponseWriter, *http.Request) { r.Stop() })
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.srv != nil {
		receiver.srv.Close()
	}
	receiver.srv = &http.Server{Handler: mux}
	receiver.port = ln.Addr().(*net.TCPAddr).Port
	go receiver.srv.Serve(ln)
	return receiver.port, nil
}

// StopListening closes the receiver. Safe to repeat.
func StopListening() {
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.srv != nil {
		receiver.srv.Close()
		receiver.srv = nil
	}
}

// ReceiverURL is where a phone on the LAN opens the receiver's page, or ""
// while it is not listening or the device has no network.
func ReceiverURL() string {
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.srv == nil {
		return ""
	}
	// What the system would send from: nothing is sent, and it does not list
	// the interfaces, which Android no longer allows.
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer c.Close()
	return fmt.Sprintf("http://%s:%d/", c.LocalAddr().(*net.UDPAddr).IP, receiver.port)
}

// QR is text as a QR code, a PNG.
func QR(text string) ([]byte, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	return c.PNG(), nil
}
