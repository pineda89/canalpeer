package mobile

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"canalpeer.com/core/route"
)

// EngineState is a snapshot of the engine mode for the app's screen.
type EngineState struct {
	Running bool
	ID      string // the channel playing now, normalized (infohashes as "ih-…"); "" when none
	Phase   string // that channel's Status().Phase; "" when none
}

// The engine mode stands in for the official AceStream engine, so IPTV list
// apps whose own player asks 127.0.0.1:6878/ace/getstream play through us.
var engineMu sync.Mutex
var theEngine *engine
var engineAddr = "127.0.0.1:6878"

// StartEngine listens on 127.0.0.1:6878 and plays what other apps ask for at
// /ace/getstream. o.ContentID and o.Vpn are ignored (every channel takes the
// mode in force, as SetVpn last set it); the rest is used for every channel.
// An error means the port is taken (the official engine is running). Calling
// it while running is a no-op returning nil.
func StartEngine(o *Options) error {
	if o == nil {
		return errors.New("engine: no options")
	}
	engineMu.Lock()
	defer engineMu.Unlock()
	if theEngine != nil {
		return nil
	}
	opts := *o
	e := &engine{idle: 30 * time.Second, newSession: func(id string) (*Session, error) {
		return Start(engineOptions(opts, id))
	}, stall: 60 * time.Second}
	if _, err := e.listen(engineAddr); err != nil {
		return err
	}
	theEngine = e
	return nil
}

// engineOptions are o for channel id. Start reconfigures the route for the
// whole process, so it gets the mode in force: o's could undo a later SetVpn.
func engineOptions(o Options, id string) *Options {
	o.ContentID, o.Vpn = id, route.Mode()
	return &o
}

// StopEngine stops the listener and the channel. Safe to repeat.
func StopEngine() {
	engineMu.Lock()
	e := theEngine
	theEngine = nil
	var s *Session
	if e != nil {
		s = e.close() // the port is free before a quick StartEngine can ask for it
	}
	engineMu.Unlock()
	if s != nil {
		s.Stop()
	}
}

// EngineStatus is a snapshot for the app's engine switch; Running is false
// while the engine is off.
func EngineStatus() *EngineState {
	engineMu.Lock()
	e := theEngine
	engineMu.Unlock()
	if e == nil {
		return &EngineState{}
	}
	return e.status()
}

// engine plays one channel at a time for whoever asks at /ace/getstream.
type engine struct {
	newSession func(id string) (*Session, error)
	idle       time.Duration // no client this long: stop the channel
	stall      time.Duration // a write blocked this long ends its request; 0 waits forever

	mu      sync.Mutex
	srv     *http.Server
	ln      net.Listener // closed by us too: Serve may not have taken it yet
	hosts   [2]string    // the Host headers accepted: 127.0.0.1 and localhost at our port
	closed  bool
	s       *Session // the channel playing, nil when none
	viewed  bool     // s had a viewing already: the next one joins near live
	origin  int64    // the pipe offset of the current viewing's byte 0
	clients int      // requests in progress, waiting or streaming
	idleT   *time.Timer
}

func (e *engine) listen(addr string) (string, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ace/getstream", e.getstream)
	e.mu.Lock()
	e.hosts = [2]string{"127.0.0.1:" + port, "localhost:" + port}
	e.srv, e.ln = &http.Server{Handler: mux}, ln
	e.mu.Unlock()
	go e.srv.Serve(ln)
	return ln.Addr().String(), nil
}

func (e *engine) getstream(w http.ResponseWriter, req *http.Request) {
	// A web page could rebind its DNS name to 127.0.0.1 and read the stream.
	if req.Host != e.hosts[0] && req.Host != e.hosts[1] {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	// A page in the device's browser could otherwise make us join any swarm.
	// Native players send neither header; "none" is the user typing the URL.
	if req.Header.Get("Origin") != "" || req.Header.Get("Sec-Fetch-Site") != "" && req.Header.Get("Sec-Fetch-Site") != "none" {
		http.Error(w, "browser requests are refused", http.StatusForbidden)
		return
	}
	if req.Method == http.MethodHead {
		// Players probe first: answer like the engine without starting anything.
		w.Header().Set("Content-Type", "video/mp2t")
		return
	}
	id, err := Normalize("http://127.0.0.1" + req.URL.RequestURI())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s, err := e.join(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer e.leave()
	if code := e.waitPlaying(req.Context(), s); code != 0 {
		http.Error(w, http.StatusText(code), code)
		return
	}
	if e.stall > 0 {
		w = stallWriter{w, e.stall}
		// Keep-alive: the next request on this connection must not inherit it.
		defer http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
	if s.movie.Load() == nil {
		origin := e.viewing(s, req.Header.Get("Range"))
		serveLive(w, req, func(at int64) io.Reader {
			r := s.pipe.readerAt(origin + at).(*pipeReader)
			// A client that left would otherwise hold its count (and the idle
			// stop) until the channel sends data again.
			context.AfterFunc(req.Context(), r.end)
			return r
		}, nil)
		return
	}
	target, _ := url.Parse(s.URL())
	// A movie's ranges are file offsets, which the session's own server handles.
	p := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = target.Scheme, target.Host
			r.Out.URL.Path, r.Out.URL.RawPath, r.Out.URL.RawQuery = target.Path, "", ""
			r.Out.Host = target.Host
		},
		FlushInterval: -1, // a live stream never ends
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.WriteHeader(http.StatusBadGateway) // the channel stopped under the request
		},
	}
	p.ServeHTTP(w, req)
}

// join counts a client and returns the session for id, starting it (and
// stopping another channel) if needed.
func (e *engine) join(id string) (*Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, errors.New("engine stopped")
	}
	if e.s != nil && e.s.id != id {
		// Off the lock: Stop takes up to a second, and the status is polled.
		go e.s.Stop()
		e.s = nil
	}
	if e.s == nil {
		s, err := e.newSession(id)
		if err != nil {
			return nil, err
		}
		e.s, e.viewed, e.origin = s, false, 0
	}
	e.clients++
	if e.idleT != nil {
		e.idleT.Stop()
	}
	return e.s, nil
}

// viewing returns the pipe offset a live request's byte 0 is at. Unlike
// CanalPeer's own player, a request from the start (no Range, or bytes=0-) is
// a new viewing: another app, or the same one zapping back. The first viewing
// starts at the session's first byte; later ones join near live, with the
// player's own jump-to-live margin. A reconnect keeps its viewing's origin.
func (e *engine) viewing(s *Session, rng string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"), 10, 64)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.s != s { // replaced meanwhile: its pipe is closed, any offset ends at once
		return 0
	}
	// A Range before any viewing comes from one on a session since stopped:
	// its byte n is this session's start, so it neither hangs nor skips.
	if n <= 0 || !e.viewed {
		start := int64(0)
		if e.viewed {
			start = s.pipe.joinPos(s.rate() * seekMinBehindMs / 1000)
		}
		e.origin, e.viewed = start-max(n, 0), true
	}
	return e.origin
}

// leave uncounts a client; the last one out starts the idle countdown.
func (e *engine) leave() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.clients--; e.clients > 0 || e.closed {
		return
	}
	if e.idleT != nil {
		e.idleT.Stop()
	}
	e.idleT = time.AfterFunc(e.idle, func() {
		e.mu.Lock()
		s := e.s
		if e.clients > 0 { // a client that came back meanwhile keeps it
			s = nil
		}
		if s != nil {
			e.s = nil
		}
		e.mu.Unlock()
		if s != nil {
			s.Stop()
		}
	})
}

// waitPlaying returns 0 once s has played (reconnecting included: the player
// gets what is queued), or the status to answer if it failed, was replaced or
// the client left.
func (e *engine) waitPlaying(ctx context.Context, s *Session) int {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		// A stopped session keeps its phase, so ask whether it is still ours.
		e.mu.Lock()
		current := e.s == s
		e.mu.Unlock()
		if !current {
			return http.StatusServiceUnavailable
		}
		st := s.Status()
		switch st.Phase {
		case "playing", "reconnecting":
			return 0
		case "failed":
			e.drop(s)
			if st.Err == "not_found" {
				return http.StatusNotFound
			}
			return http.StatusBadGateway
		}
		select {
		case <-ctx.Done():
			return http.StatusRequestTimeout // nobody reads it
		case <-t.C:
		}
	}
}

// drop stops s if it is still the engine's channel, so the next request starts fresh.
func (e *engine) drop(s *Session) {
	e.mu.Lock()
	mine := e.s == s
	if mine {
		e.s = nil
	}
	e.mu.Unlock()
	if mine {
		s.Stop()
	}
}

func (e *engine) stop() {
	if s := e.close(); s != nil {
		s.Stop()
	}
}

// close frees the port, ends in-flight requests and hands back the channel for
// the caller to stop, so whoever removes a session from e.s stops it once.
func (e *engine) close() *Session {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	if e.srv != nil {
		e.ln.Close() // the port is free when close returns
		e.srv.Close()
	}
	if e.idleT != nil {
		e.idleT.Stop()
	}
	s := e.s
	e.s = nil
	return s
}

func (e *engine) status() *EngineState {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := &EngineState{Running: e.srv != nil && !e.closed}
	if e.s != nil {
		st.ID, st.Phase = e.s.id, e.s.Status().Phase
	}
	return st
}

// stallWriter ends a response whose client stopped reading (a paused player
// keeps its connection): without it the client would count forever and the
// channel never idle-stop.
type stallWriter struct {
	http.ResponseWriter
	stall time.Duration
}

func (w stallWriter) Write(b []byte) (int, error) {
	http.NewResponseController(w.ResponseWriter).SetWriteDeadline(time.Now().Add(w.stall))
	return w.ResponseWriter.Write(b)
}

func (w stallWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
