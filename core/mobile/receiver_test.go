package mobile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeReceiver struct {
	mu    sync.Mutex
	plays []string
	fills []string
	stops int
}

func (f *fakeReceiver) Fill(text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fills = append(f.fills, text)
}

func (f *fakeReceiver) filled() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.fills...)
}

func (f *fakeReceiver) Play(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plays = append(f.plays, id)
}

func (f *fakeReceiver) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
}

// calls snapshots what the receiver got; the handler runs on another goroutine.
func (f *fakeReceiver) calls() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.plays...), f.stops
}

func listening(t *testing.T) (*fakeReceiver, string) {
	t.Helper()
	f := &fakeReceiver{}
	port, err := Listen(f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(StopListening)
	return f, fmt.Sprintf("http://127.0.0.1:%d", port)
}

func post(t *testing.T, url, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

func send(t *testing.T, base, text string) (int, string) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"id": text})
	return post(t, base+"/play", string(b))
}

// fillMode sets ReceiverFill for one test.
func fillMode(t *testing.T, on bool) {
	ReceiverFill(on)
	t.Cleanup(func() { ReceiverFill(false) })
}

func TestReceiverChannelBody(t *testing.T) {
	f, base := listening(t)
	if code, body := send(t, base, testID); code != http.StatusOK || body != "channel" {
		t.Fatalf("%d %q", code, body)
	}
	if plays, _ := f.calls(); len(plays) != 1 || plays[0] != testID || len(f.filled()) != 0 {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
}

func TestReceiverCanalpeerLiveIsAChannel(t *testing.T) {
	f, base := listening(t)
	if code, body := send(t, base, "https://canalpeer.com/live/"+testID+"/canal"); code != http.StatusOK || body != "channel" {
		t.Fatalf("%d %q", code, body)
	}
	if plays, _ := f.calls(); len(plays) != 1 || plays[0] != testID || len(f.filled()) != 0 {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
}

func TestReceiverEngineLinkStillAChannel(t *testing.T) {
	f, base := listening(t)
	if code, body := send(t, base, "http://127.0.0.1:6878/ace/getstream?id="+testID); code != http.StatusOK || body != "channel" {
		t.Fatalf("%d %q", code, body)
	}
	if plays, _ := f.calls(); len(plays) != 1 || len(f.filled()) != 0 {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
}

func TestReceiverListURLFills(t *testing.T) {
	f, base := listening(t)
	const u = "https://lists.example.org/playlist.m3u"
	if code, body := send(t, base, " "+u+" "); code != http.StatusOK || body != "list" {
		t.Fatalf("%d %q", code, body)
	}
	if plays, _ := f.calls(); len(plays) != 0 || !slices.Equal(f.filled(), []string{u}) {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
}

func TestReceiverFillModeTakesAnyURL(t *testing.T) {
	f, base := listening(t)
	engine := "http://127.0.0.1:6878/ace/getstream?id=" + testID
	fillMode(t, true)
	if code, body := send(t, base, engine); code != http.StatusOK || body != "list" {
		t.Fatalf("%d %q", code, body)
	}
	if plays, _ := f.calls(); len(plays) != 0 || !slices.Equal(f.filled(), []string{engine}) {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
	ReceiverFill(false)
	if code, body := send(t, base, engine); code != http.StatusOK || body != "channel" {
		t.Fatalf("%d %q", code, body)
	}
	if plays, _ := f.calls(); len(plays) != 1 {
		t.Fatalf("plays %q", plays)
	}
}

func TestReceiverRejectsNonHTTPList(t *testing.T) {
	f, base := listening(t)
	for _, on := range []bool{false, true} {
		fillMode(t, on)
		if code, _ := send(t, base, "ftp://x"); code != http.StatusBadRequest {
			t.Errorf("fill %v: %d", on, code)
		}
	}
	if plays, _ := f.calls(); len(plays) != 0 || len(f.filled()) != 0 {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
}

func TestReceiverFillModeRejectsChannelID(t *testing.T) {
	f, base := listening(t)
	fillMode(t, true)
	if code, body := send(t, base, testID); code != http.StatusBadRequest || body != "not_a_list" {
		t.Fatalf("%d %q", code, body)
	}
	if plays, _ := f.calls(); len(plays) != 0 || len(f.filled()) != 0 {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
}

func TestReceiverBadCanalpeerLinkIs400(t *testing.T) {
	f, base := listening(t)
	for _, on := range []bool{false, true} {
		fillMode(t, on)
		for _, u := range []string{"https://canalpeer.com/live/xyz", "https://www.canalpeer.com/lists.m3u"} {
			if code, _ := send(t, base, u); code != http.StatusBadRequest {
				t.Errorf("fill %v %s: %d", on, u, code)
			}
		}
	}
	if plays, _ := f.calls(); len(plays) != 0 || len(f.filled()) != 0 {
		t.Fatalf("plays %q fills %q", plays, f.filled())
	}
}

func TestReceiverPlayNormalizesID(t *testing.T) {
	f, base := listening(t)
	if code, _ := post(t, base+"/play", `{"id":"acestream://`+strings.ToUpper(testID)+`"}`); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if plays, _ := f.calls(); len(plays) != 1 || plays[0] != testID {
		t.Fatalf("plays %q, want [%s]", plays, testID)
	}
}

func TestReceiverRejectsBadRequests(t *testing.T) {
	f, base := listening(t)
	for _, body := range []string{`{"id":`, `{"id":"nope"}`, `{}`} {
		if code, _ := post(t, base+"/play", body); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, code)
		}
	}
	if plays, _ := f.calls(); len(plays) != 0 {
		t.Fatalf("Play called with %q", plays)
	}
}

func TestReceiverStop(t *testing.T) {
	f, base := listening(t)
	if code, _ := post(t, base+"/stop", ""); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if _, stops := f.calls(); stops != 1 {
		t.Fatalf("stops %d", stops)
	}
}

func TestReceiverRejectsOtherMethodsAndPaths(t *testing.T) {
	f, base := listening(t)
	resp, err := http.Get(base + "/play")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /play: status %d", resp.StatusCode)
	}
	if code, _ := post(t, base+"/other", ""); code != http.StatusNotFound {
		t.Fatalf("POST /other: status %d", code)
	}
	if plays, stops := f.calls(); len(plays) != 0 || stops != 0 {
		t.Fatal("receiver called")
	}
}

func TestStopListeningCloses(t *testing.T) {
	_, base := listening(t)
	StopListening()
	c := &http.Client{Timeout: time.Second}
	if resp, err := c.Post(base+"/stop", "", nil); err == nil {
		resp.Body.Close()
		t.Fatal("still listening after StopListening")
	}
}

func TestReceiverServesThePhonePageAtItsURL(t *testing.T) {
	if ReceiverURL() != "" {
		t.Fatal("a URL while not listening")
	}
	_, base := listening(t)
	url := ReceiverURL()
	if url == "" {
		t.Skip("no network")
	}
	if _, port, _ := strings.Cut(base, "127.0.0.1"); !strings.HasSuffix(url, port+"/") || strings.Contains(url, "127.0.0.1") {
		t.Fatalf("url %q for %s", url, base)
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"/play"`) {
		t.Fatalf("HTTP %d: %.80s", resp.StatusCode, b)
	}
	if png, err := QR(url); err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatalf("qr: %v", err)
	}
}
