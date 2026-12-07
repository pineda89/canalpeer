package mobile

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/anacrolix/torrent"

	"canalpeer.com/core/ace"
)

// testEngine serves h's fake channels at a random port and returns the
// getstream URL without its query.
func testEngine(t *testing.T, h *harness, idle time.Duration) (*engine, string) {
	t.Helper()
	e := &engine{idle: idle, newSession: func(id string) (*Session, error) {
		return start(&Options{ContentID: id}, h.deps(time.Minute, time.Minute))
	}}
	addr, err := e.listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.stop)
	return e, "http://" + addr + "/ace/getstream"
}

// getAsync GETs url in the background: the engine answers only once playing.
func getAsync(url string) <-chan *http.Response {
	ch := make(chan *http.Response, 1)
	go func() {
		resp, err := http.Get(url)
		if err != nil {
			close(ch)
			return
		}
		ch <- resp
	}()
	return ch
}

func await(t *testing.T, ch <-chan *http.Response) *http.Response {
	t.Helper()
	select {
	case resp, ok := <-ch:
		if !ok {
			t.Fatal("request failed")
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	case <-time.After(3 * time.Second):
		t.Fatal("no answer")
		return nil
	}
}

func waitEngine(t *testing.T, e *engine, ok func(*EngineState) bool) *EngineState {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	st := e.status()
	for !ok(st) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		st = e.status()
	}
	if !ok(st) {
		t.Fatalf("engine state %+v", st)
	}
	return st
}

func TestEnginePlaysAndReusesSession(t *testing.T) {
	h := &harness{}
	e, url := testEngine(t, h, time.Minute)
	first := getAsync(url + "?id=" + testID + "&pid=123")
	r := h.runner(t, 0)
	r.cfg.Out([]byte("ts"))
	resp := await(t, first)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if got := readN(t, resp.Body, 2); got != "ts" {
		t.Fatalf("got %q", got)
	}
	if st := e.status(); !st.Running || st.ID != testID || st.Phase != "playing" {
		t.Fatalf("state %+v", st)
	}
	// The player reconnects with a range: same session, from that byte.
	req, _ := http.NewRequest("GET", url+"?id="+testID, nil)
	req.Header.Set("Range", "bytes=1-")
	again, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Body.Close()
	if again.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status %d", again.StatusCode)
	}
	if got := readN(t, again.Body, 1); got != "s" {
		t.Fatalf("range got %q", got)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.runners) != 1 || h.resolves != 1 {
		t.Fatalf("%d swarms, %d resolves", len(h.runners), h.resolves)
	}
}

func TestEngineSharesOneSessionBetweenConcurrentRequests(t *testing.T) {
	h := &harness{}
	e, url := testEngine(t, h, time.Minute)
	a, b := getAsync(url+"?id="+testID), getAsync(url+"?infohash=&id="+testID)
	r := h.runner(t, 0)
	// Both requests are in and waiting before the channel plays.
	waitClients(t, e, 2)
	if st := e.status(); st.Phase == "playing" {
		t.Fatalf("playing too early: %+v", st)
	}
	r.cfg.Out([]byte("ts"))
	await(t, a)
	await(t, b)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.runners) != 1 {
		t.Fatalf("%d swarms", len(h.runners))
	}
}

func TestEngineReplacesChannel(t *testing.T) {
	h := &harness{}
	e, url := testEngine(t, h, time.Minute)
	first := getAsync(url + "?id=" + testID)
	r0 := h.runner(t, 0)
	r0.cfg.Out([]byte("a"))
	await(t, first)
	second := getAsync(url + "?infohash=" + otherID)
	r1 := h.runner(t, 1)
	select {
	case <-r0.done:
	case <-time.After(time.Second):
		t.Fatal("first channel still running")
	}
	r1.cfg.Out([]byte("b"))
	if got := readN(t, await(t, second).Body, 1); got != "b" {
		t.Fatalf("got %q", got)
	}
	if st := e.status(); st.ID != infohashPrefix+otherID {
		t.Fatalf("state %+v", st)
	}
}

func TestEngineFailedChannelStartsFreshNextTime(t *testing.T) {
	h := &harness{resolveErr: ace.ErrNotFound}
	e, url := testEngine(t, h, time.Minute)
	resp := await(t, getAsync(url+"?id="+testID))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if st := e.status(); st.ID != "" || st.Phase != "" {
		t.Fatalf("failed session kept: %+v", st)
	}
	h.mu.Lock()
	h.resolveErr = nil
	h.mu.Unlock()
	next := getAsync(url + "?id=" + testID)
	h.runner(t, 0).cfg.Out([]byte("a"))
	if resp := await(t, next); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.resolves != 2 {
		t.Fatalf("%d resolves", h.resolves)
	}
}

// A client that leaves while the channel is still searching frees its handler,
// and the idle timer then stops the channel nobody watches.
func TestEngineClientLeavingWhileWaiting(t *testing.T) {
	h := &harness{}
	e, url := testEngine(t, h, 100*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"?id="+testID, nil)
	done := make(chan struct{})
	go func() {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
		close(done)
	}()
	r := h.runner(t, 0)
	cancel()
	<-done
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		t.Fatal("channel kept running with no client")
	}
	waitEngine(t, e, func(st *EngineState) bool { return st.ID == "" })
}

func TestEngineIdleStopAfterLastClient(t *testing.T) {
	h := &harness{}
	e, url := testEngine(t, h, time.Second)
	first := getAsync(url + "?id=" + testID)
	r := h.runner(t, 0)
	r.cfg.Out([]byte("a"))
	resp := await(t, first)
	readN(t, resp.Body, 1)
	resp.Body.Close()
	// Back within the idle window: the channel is kept.
	time.Sleep(50 * time.Millisecond)
	back := await(t, getAsync(url+"?id="+testID))
	time.Sleep(1500 * time.Millisecond) // past the window: only the connected client keeps it
	if st := e.status(); st.ID != testID {
		t.Fatalf("stopped while a client was connected: %+v", st)
	}
	back.Body.Close()
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		t.Fatal("channel kept running after the last client left")
	}
	waitEngine(t, e, func(st *EngineState) bool { return st.ID == "" && st.Running })
}

func TestEngineRejectsBadRequests(t *testing.T) {
	h := &harness{}
	_, url := testEngine(t, h, time.Minute)
	for target, want := range map[string]int{
		url:                http.StatusBadRequest,
		url + "?id=nothex": http.StatusBadRequest,
		url[:len(url)-len("/ace/getstream")] + "/ace/manifest.m3u8?id=" + testID: http.StatusNotFound,
	} {
		resp, err := http.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: status %d, want %d", target, resp.StatusCode, want)
		}
	}
	resp, err := http.Head(url + "?id=" + testID)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("HEAD: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.resolves != 0 {
		t.Fatal("a bad request or a HEAD started a channel")
	}
}

func TestEngineStopEndsStreamAndChannel(t *testing.T) {
	h := &harness{}
	e, url := testEngine(t, h, time.Minute)
	first := getAsync(url + "?id=" + testID)
	r := h.runner(t, 0)
	r.cfg.Out([]byte("a"))
	resp := await(t, first)
	readN(t, resp.Body, 1)
	e.stop()
	<-r.done
	if _, err := resp.Body.Read(make([]byte, 1)); err == nil {
		t.Fatal("stream still open after stop")
	}
	if st := e.status(); st.Running || st.ID != "" {
		t.Fatalf("state %+v", st)
	}
	e.stop() // safe to repeat
}

// The official engine holds the port: listening fails instead of hiding it.
func TestEngineTakenPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	e := &engine{idle: time.Minute}
	if _, err := e.listen(ln.Addr().String()); err == nil {
		t.Fatal("listened on a taken port")
	}
	if e.status().Running {
		t.Fatal("running without a listener")
	}
}

func waitClients(t *testing.T, e *engine, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		c := e.clients
		e.mu.Unlock()
		if c == n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never %d clients", n)
}

// A request still waiting on a channel that another request replaced must
// end, or it would hang and keep the new channel from ever going idle.
func TestEngineReplacedWhileWaiting(t *testing.T) {
	h := &harness{}
	e, url := testEngine(t, h, 200*time.Millisecond)
	x := getAsync(url + "?id=" + testID)
	h.runner(t, 0) // X searching, never playing
	y := getAsync(url + "?id=" + otherID)
	if resp := await(t, x); resp.StatusCode < 500 {
		t.Fatalf("replaced request: status %d", resp.StatusCode)
	}
	r1 := h.runner(t, 1)
	r1.cfg.Out([]byte("y"))
	resp := await(t, y)
	readN(t, resp.Body, 1)
	resp.Body.Close()
	select {
	case <-r1.done:
	case <-time.After(3 * time.Second):
		t.Fatal("new channel never went idle")
	}
	waitEngine(t, e, func(st *EngineState) bool { return st.ID == "" })
}

func TestEngineOtherFailureIsBadGateway(t *testing.T) {
	h := &harness{resolveErr: errors.New("dial tcp: no route"), warpErr: errors.New("vpn unavailable: off")}
	_, url := testEngine(t, h, time.Minute)
	if resp := await(t, getAsync(url+"?id="+testID)); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// A web page could point a DNS name at 127.0.0.1 and read the stream.
func TestEngineRejectsForeignHost(t *testing.T) {
	h := &harness{}
	_, url := testEngine(t, h, time.Minute)
	req, _ := http.NewRequest("GET", url+"?id="+testID, nil)
	req.Host = "evil.example:" + req.URL.Port()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d", resp.StatusCode)
	}
	// HEAD answers without starting a channel; the check comes before it.
	for _, host := range []string{"evil.example:" + req.URL.Port(), "127.0.0.1:" + req.URL.Port(), "localhost:" + req.URL.Port()} {
		head, _ := http.NewRequest("HEAD", url, nil)
		head.Host = host
		resp, err := http.DefaultClient.Do(head)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if want := host[0] != 'e'; (resp.StatusCode == http.StatusOK) != want {
			t.Errorf("HEAD with Host %s: status %d", host, resp.StatusCode)
		}
	}
}

func TestEngineExportedStartStop(t *testing.T) {
	// A fixed free port, as 6878 would be: Stop must free it for the next Start.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	old := engineAddr
	engineAddr = ln.Addr().String()
	ln.Close()
	t.Cleanup(func() { StopEngine(); engineAddr = old })
	if StartEngine(nil) == nil {
		t.Fatal("nil options accepted")
	}
	if EngineStatus().Running {
		t.Fatal("running before start")
	}
	for i := range 3 {
		if err := StartEngine(&Options{}); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		if err := StartEngine(&Options{}); err != nil {
			t.Fatalf("second start %d: %v", i, err)
		}
		if !EngineStatus().Running {
			t.Fatal("not running after start")
		}
		StopEngine()
		if EngineStatus().Running {
			t.Fatal("running after stop")
		}
	}
	StopEngine()
}

// A channel the engine starts reconfigures the route for the whole process,
// so it must keep the mode SetVpn last set, not the one StartEngine got.
func TestEngineSessionFollowsCurrentVpnMode(t *testing.T) {
	dir := t.TempDir()
	SetVpn("off", dir)
	t.Cleanup(func() { SetVpn("auto", "") })
	got := engineOptions(Options{Vpn: "on", DataDir: dir, ContentID: "x"}, testID)
	if got.Vpn != "off" || got.ContentID != testID || got.DataDir != dir {
		t.Fatalf("options %+v", got)
	}
}

// getRange GETs url now, with a Range header unless rng is "".
func getRange(t *testing.T, url, rng string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// A player that reopens the channel is a new viewing: it starts where the last
// one stopped, not at the session's first byte, and its reconnects count
// from where it joined.
func TestEngineReopenContinuesFromLastViewing(t *testing.T) {
	h := &harness{}
	_, url := testEngine(t, h, time.Minute)
	url += "?id=" + testID
	first := getAsync(url)
	r := h.runner(t, 0)
	r.cfg.Out([]byte("b0"))
	resp := await(t, first)
	if got := readN(t, resp.Body, 2); got != "b0" {
		t.Fatalf("first viewing got %q", got)
	}
	resp.Body.Close()
	again := getRange(t, url, "")
	r.cfg.Out([]byte("xyz"))
	if again.StatusCode != http.StatusOK {
		t.Fatalf("status %d", again.StatusCode)
	}
	if got := readN(t, again.Body, 3); got != "xyz" {
		t.Fatalf("reopen got %q, want the bytes after the first viewing", got)
	}
	re := getRange(t, url, "bytes=1-")
	if got := readN(t, re.Body, 2); re.StatusCode != http.StatusPartialContent || got != "yz" {
		t.Fatalf("reconnect: %d %q", re.StatusCode, got)
	}
}

// When nobody read for a while, a reopen joins near live (the same margin as
// the player's jump to live), not where the last reader stopped.
func TestEngineReopenJoinsNearLive(t *testing.T) {
	h := &harness{}
	_, url := testEngine(t, h, time.Minute)
	url += "?id=" + testID
	first := getAsync(url)
	r := h.runner(t, 0)
	r.cfg.Out([]byte("f0"))
	resp := await(t, first)
	readN(t, resp.Body, 2)
	// The harness channel is 1 MB/s: the margin is 12 MB. The first viewer's
	// socket buffers can take some of the old data, far less than 20 MB.
	r.cfg.Out(bytes.Repeat([]byte("a"), 20_000_000))
	r.cfg.Out(bytes.Repeat([]byte("b"), 12_000_000))
	resp.Body.Close()
	// Many players send bytes=0- on a fresh open: that is a new viewing too.
	again := getRange(t, url, "bytes=0-")
	if got := readN(t, again.Body, 1); got != "b" {
		t.Fatalf("reopen started at %q, want 12 s behind the newest byte", got)
	}
}

// A movie's ranges are file offsets: the engine hands it to the session's server.
func TestEngineProxiesMovie(t *testing.T) {
	movie, raw, seeder := seedMovie(t)
	cache := t.TempDir()
	e := &engine{idle: time.Minute, newSession: func(id string) (*Session, error) {
		d := (&harness{}).deps(time.Minute, time.Minute)
		d.resolve = func(context.Context, string) (ace.Descriptor, error) {
			return ace.Descriptor{Name: "m", Torrent: raw}, nil
		}
		d.clientConfig = localOnly
		d.onTorrent = func(t *torrent.Torrent) { t.AddClientPeer(seeder) }
		return start(&Options{ContentID: id, CacheDir: cache}, d)
	}}
	addr, err := e.listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.stop)
	url := "http://" + addr + "/ace/getstream?id=" + testID
	for range 2 { // the reopen too: a movie has no live edge to join
		resp := getRange(t, url, "bytes=1000000-1000099")
		part, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(part, movie[1000000:1000100]) {
			t.Fatalf("range: %d, %d bytes", resp.StatusCode, len(part))
		}
	}
}

// A web page in a browser on the device must not drive the engine: browsers
// mark their requests, native players do not.
func TestEngineRefusesBrowserRequests(t *testing.T) {
	h := &harness{}
	_, url := testEngine(t, h, time.Minute)
	client := &http.Client{Timeout: 2 * time.Second} // a GET let through would wait for a channel that never plays
	for _, hdr := range [][2]string{
		{"Origin", "https://example.com"},
		{"Sec-Fetch-Site", "cross-site"},
		{"Sec-Fetch-Site", "same-origin"},
	} {
		for _, method := range []string{"GET", "HEAD"} {
			req, _ := http.NewRequest(method, url+"?id="+testID, nil)
			req.Header.Set(hdr[0], hdr[1])
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("%s with %s: %s: %v", method, hdr[0], hdr[1], err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s with %s: %s: status %d", method, hdr[0], hdr[1], resp.StatusCode)
			}
		}
	}
	h.mu.Lock()
	n := h.resolves
	h.mu.Unlock()
	if n != 0 {
		t.Fatal("a browser request started a channel")
	}
	// Typed in the address bar: the user's own request.
	req, _ := http.NewRequest("HEAD", url+"?id="+testID, nil)
	req.Header.Set("Sec-Fetch-Site", "none")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Sec-Fetch-Site none: status %d", resp.StatusCode)
	}
}

// A paused player keeps its connection and stops reading: once its writes
// stall past the bound it no longer counts, and the channel idle-stops.
func TestEngineStalledClientLetsChannelStop(t *testing.T) {
	h := &harness{}
	e := &engine{idle: 100 * time.Millisecond, stall: 200 * time.Millisecond, newSession: func(id string) (*Session, error) {
		return start(&Options{ContentID: id}, h.deps(time.Minute, time.Minute))
	}}
	addr, err := e.listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.stop)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "GET /ace/getstream?id="+testID+" HTTP/1.1\r\nHost: "+addr+"\r\n\r\n")
	r := h.runner(t, 0)
	r.cfg.Out([]byte("a"))
	waitPhaseEngine(t, e, "playing")
	for range 40 { // far more than the socket buffers take
		r.cfg.Out(bytes.Repeat([]byte("x"), 1<<20))
	}
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		t.Fatal("a client that stopped reading kept the channel")
	}
}

// After the channel stopped, a player resuming with the Range of its old
// viewing gets the new session from its start at that offset, not a hang.
func TestEngineStaleRangeStartsNewViewing(t *testing.T) {
	h := &harness{}
	_, url := testEngine(t, h, time.Minute)
	url += "?id=" + testID
	ch := make(chan *http.Response, 1)
	go func() {
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("Range", "bytes=5000000-")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			ch <- resp
		}
	}()
	h.runner(t, 0).cfg.Out([]byte("new"))
	resp := await(t, ch)
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != "bytes 5000000-/*" {
		t.Fatalf("status %d, %q", resp.StatusCode, resp.Header.Get("Content-Range"))
	}
	if got := readN(t, resp.Body, 3); got != "new" {
		t.Fatalf("got %q", got)
	}
	// Its reconnects count from there.
	re := getRange(t, url, "bytes=5000001-")
	if got := readN(t, re.Body, 2); got != "ew" {
		t.Fatalf("reconnect got %q", got)
	}
}

func waitPhaseEngine(t *testing.T, e *engine, phase string) {
	t.Helper()
	waitEngine(t, e, func(st *EngineState) bool { return st.Phase == phase })
}
