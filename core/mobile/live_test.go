package mobile

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"canalpeer.com/core/ace"
	"canalpeer.com/core/lists"
)

func cid(n int) string { return fmt.Sprintf("%040x", n) }

// listsDir adds one list per body to a fresh data dir, in order.
func listsDir(t *testing.T, bodies ...string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var i int
		fmt.Sscanf(r.URL.Path, "/%d.m3u", &i)
		fmt.Fprint(w, bodies[i])
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	for i := range bodies {
		if _, err := ListsAdd(dir, fmt.Sprintf("%s/%d.m3u", srv.URL, i), ""); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// m3u lists "name=id" pairs.
func m3u(pairs ...string) string {
	s := "#EXTM3U\n"
	for _, p := range pairs {
		name, id, _ := strings.Cut(p, "=")
		s += "#EXTINF:-1," + name + "\nacestream://" + id + "\n"
	}
	return s
}

func desc(ih byte, trackers ...string) ace.Descriptor {
	return ace.Descriptor{InfoHash: [20]byte{ih}, Trackers: trackers, PieceLength: 16384, ChunkLength: 16384}
}

type liveResult struct {
	Channels []lists.Row    `json:"channels"`
	Peers    map[string]int `json:"peers"`
	NoData   bool           `json:"noData"`
	Waiting  int            `json:"waiting"`
	State    string         `json:"state"`
}

// readLive is one Live call: the cached snapshot, a refresh maybe started.
func readLive(t *testing.T, dir string, d liveDeps) liveResult {
	t.Helper()
	var r liveResult
	out := live(dir, d)
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Channels == nil || r.Peers == nil {
		t.Fatalf("bad JSON %s: %v", out, err)
	}
	return r
}

// restart drops the process's cache of dir: the next Live loads the file.
func restart(dir string) {
	liveCachesMu.Lock()
	delete(liveCaches, dir)
	liveCachesMu.Unlock()
}

// runLive checks every channel afresh: an empty cache, one refresh, and the
// snapshot it leaves.
func runLive(t *testing.T, dir string, d liveDeps) liveResult {
	t.Helper()
	restart(dir)
	os.Remove(filepath.Join(dir, liveFile))
	readLive(t, dir, d)
	cacheFor(dir).refreshing.Wait()
	return readLive(t, dir, d)
}

// fakeLive answers scrapes with peers[infohash first byte].
func fakeLive(local map[string]ace.Descriptor, peers map[byte]int) liveDeps {
	return liveDeps{
		scrape: func(_ context.Context, _ string, hs [][20]byte) ([]int, error) {
			out := make([]int, len(hs))
			for i, h := range hs {
				out[i] = peers[h[0]]
			}
			return out, nil
		},
		announce: func(context.Context, string, [20]byte) (int, error) { return 0, errors.New("unused") },
		local: func(id string) (ace.Descriptor, bool) {
			d, ok := local[id]
			return d, ok
		},
		queue:   func(string) {},
		now:     time.Now,
		budget:  5 * time.Second,
		request: liveRequest,
		udp:     2*ace.TrackerTimeout + time.Second,
		reserve: time.Second,
	}
}

func TestLiveCountsOnlyLocalDescriptors(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1), "B="+cid(2)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, map[byte]int{1: 4})
	var queued []string
	d.queue = func(id string) { queued = append(queued, id) }
	r := runLive(t, dir, d)
	if len(r.Channels) != 1 || r.Channels[0].ID != cid(1) || r.Channels[0].Peers != 4 || r.Waiting != 1 || r.NoData {
		t.Fatalf("%+v", r)
	}
	if len(queued) != 1 || queued[0] != cid(2) {
		t.Fatalf("queued %v", queued)
	}
}

func TestLiveSortsDescAndDropsZero(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1), "B="+cid(2), "C="+cid(3)))
	r := runLive(t, dir, fakeLive(map[string]ace.Descriptor{
		cid(1): desc(1, "udp://t/announce"), cid(2): desc(2, "udp://t/announce"), cid(3): desc(3, "udp://t/announce"),
	}, map[byte]int{1: 2, 2: 0, 3: 9}))
	if len(r.Channels) != 2 || r.Channels[0].Name != "C" || r.Channels[1].Name != "A" || r.Channels[0].Peers != 9 {
		t.Fatalf("%+v", r)
	}
}

func TestLiveMaxAcrossTrackersNotSum(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://a/announce", "udp://b/announce")}, nil)
	d.scrape = func(_ context.Context, tr string, hs [][20]byte) ([]int, error) {
		if tr == "udp://a/announce" {
			return []int{5}, nil
		}
		return []int{7}, nil
	}
	if r := runLive(t, dir, d); len(r.Channels) != 1 || r.Channels[0].Peers != 7 {
		t.Fatalf("%+v", r)
	}
}

func TestLiveGroupsHashesByTracker(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1), "B="+cid(2), "C="+cid(3)))
	d := fakeLive(map[string]ace.Descriptor{
		cid(1): desc(1, "udp://t/announce"), cid(2): desc(2, "udp://t/announce"), cid(3): desc(3, "udp://t/announce"),
	}, nil)
	var calls, hashes atomic.Int32
	d.scrape = func(_ context.Context, _ string, hs [][20]byte) ([]int, error) {
		calls.Add(1)
		hashes.Add(int32(len(hs)))
		return make([]int, len(hs)), nil
	}
	runLive(t, dir, d)
	if calls.Load() != 1 || hashes.Load() != 3 {
		t.Fatalf("calls=%d hashes=%d", calls.Load(), hashes.Load())
	}
}

func TestLiveFallsBackToAnnounce(t *testing.T) {
	var pairs []string
	local := map[string]ace.Descriptor{}
	for i := 1; i <= 10; i++ {
		pairs = append(pairs, fmt.Sprintf("C%d=%s", i, cid(i)))
		local[cid(i)] = desc(byte(i), "udp://t/announce", "udp://u/announce")
	}
	dir := listsDir(t, m3u(pairs...))
	d := fakeLive(local, nil)
	d.scrape = func(context.Context, string, [][20]byte) ([]int, error) { return nil, errors.New("down") }
	var now, most atomic.Int32
	var trackers sync.Map
	d.announce = func(_ context.Context, tr string, _ [20]byte) (int, error) {
		trackers.Store(tr, true)
		n := now.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		now.Add(-1)
		return 9, nil
	}
	r := runLive(t, dir, d)
	if len(r.Channels) != 10 || r.Channels[0].Peers != 9 || r.NoData {
		t.Fatalf("%+v", r)
	}
	if most.Load() > liveConcurrency {
		t.Fatalf("%d announces at once", most.Load())
	}
	if _, ok := trackers.Load("udp://u/announce"); ok {
		t.Fatal("announce goes to the first tracker only")
	}
}

func TestLiveNoTrackerAnswerSaysNoData(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, nil)
	d.scrape = func(context.Context, string, [][20]byte) ([]int, error) { return nil, errors.New("down") }
	r := runLive(t, dir, d)
	if !r.NoData || len(r.Channels) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestLiveDedupesByIDFirstListWins(t *testing.T) {
	dir := listsDir(t, m3u("First="+cid(1)), m3u("Second="+cid(1)))
	r := runLive(t, dir, fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, map[byte]int{1: 3}))
	if len(r.Channels) != 1 || r.Channels[0].Name != "First" {
		t.Fatalf("%+v", r)
	}
}

func TestLiveHonoursBudget(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, nil)
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	d.scrape = func(context.Context, string, [][20]byte) ([]int, error) { <-hang; return nil, nil }
	d.budget = 200 * time.Millisecond
	start := time.Now()
	r := runLive(t, dir, d)
	if time.Since(start) > d.budget+time.Second || !r.NoData {
		t.Fatalf("%v %+v", time.Since(start), r)
	}
}

func TestLiveIgnoresMovies(t *testing.T) {
	dir := listsDir(t, m3u("Movie="+cid(1)))
	movie := ace.Descriptor{Name: "m", Trackers: []string{"udp://t/announce"}, Torrent: []byte("d4:infod")}
	d := fakeLive(map[string]ace.Descriptor{cid(1): movie}, map[byte]int{0: 5})
	queued := 0
	d.queue = func(string) { queued++ }
	r := runLive(t, dir, d)
	if len(r.Channels) != 0 || r.Waiting != 0 || queued != 0 {
		t.Fatalf("%+v queued=%d", r, queued)
	}
}

// forbidden fails the test when hit: offline resolution never asks the site.
func forbidden(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("offline resolution asked %s", r.URL)
		http.Error(w, "no", http.StatusTeapot)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOfflineResolveNeverAsksSite(t *testing.T) {
	site, mirror := forbidden(t), forbidden(t)
	want := desc(7, "udp://t/announce")
	direct := 0
	rc := resolveChain{cacheDir: t.TempDir(), site: site.URL, mirrors: []string{mirror.URL}, client: http.DefaultClient,
		hedge:  time.Millisecond,
		direct: func(context.Context, string) (ace.Descriptor, error) { direct++; return want, nil }}
	d, err := rc.offline(context.Background(), testID)
	if err != nil || d.InfoHash != want.InfoHash || direct != 1 {
		t.Fatalf("%+v %v direct=%d", d, err, direct)
	}
	if _, err := os.Stat(filepath.Join(rc.cacheDir, "descriptors", "lists", testID+".json")); err != nil {
		t.Fatal("not kept: ", err)
	}
	if _, err := rc.offline(context.Background(), testID); err != nil || direct != 1 {
		t.Fatalf("second time must come from the cache: %v direct=%d", err, direct)
	}
}

func TestOfflineInfohashNotSentToHosts(t *testing.T) {
	site := forbidden(t)
	ih := [20]byte{0xab, 0xcd}
	id := infohashPrefix + hex.EncodeToString(ih[:])
	direct := 0
	rc := resolveChain{cacheDir: t.TempDir(), site: site.URL, mirrors: []string{site.URL}, client: http.DefaultClient,
		direct: func(context.Context, string) (ace.Descriptor, error) { direct++; return ace.Descriptor{}, nil }}
	if _, err := rc.offline(context.Background(), id); !errors.Is(err, ace.ErrNotFound) || direct != 0 {
		t.Fatalf("%v direct=%d", err, direct)
	}
	one := desc(0, "udp://t/announce")
	one.InfoHash = ih
	rc.builtIn = gz(t, batch{Items: []entry{{Seq: 1, CID: otherID, Desc: one}}})
	for _, key := range []string{id, otherID} {
		if d, ok := rc.local(key); !ok || d.InfoHash != ih {
			t.Fatalf("local %s: %+v %v", key, d, ok)
		}
	}
}

func TestOfflineDoesNotDecodeArchives(t *testing.T) {
	// The id is only in the device's archive copy: offline must not read it
	// (Live looked there already), so it goes to the hosts.
	want := desc(7, "udp://t/announce")
	rc := resolveChain{cacheDir: t.TempDir(), direct: func(context.Context, string) (ace.Descriptor, error) { return want, nil }}
	writeFile(filepath.Join(rc.cacheDir, "descriptors", "all.json.gz"),
		gz(t, batch{Items: []entry{{Seq: 1, CID: otherID, Desc: desc(9, "udp://t/announce")}}}))
	rc.builtIn = []byte("not gzip: any read of it would fail the lookup, not the test")
	if d, err := rc.offline(context.Background(), otherID); err != nil || d.InfoHash != want.InfoHash {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestLiveAnnounceCappedAndStopsOnFailedTracker(t *testing.T) {
	var pairs []string
	local := map[string]ace.Descriptor{}
	for i := 1; i <= 200; i++ {
		pairs = append(pairs, fmt.Sprintf("C%d=%s", i, cid(i)))
		tr := "udp://refusing/announce"
		if i > 100 {
			tr = fmt.Sprintf("udp://ok%d/announce", i%3)
		}
		local[cid(i)] = desc(byte(i), tr)
	}
	dir := listsDir(t, m3u(pairs...))
	d := fakeLive(local, nil)
	d.scrape = func(context.Context, string, [][20]byte) ([]int, error) { return nil, errors.New("down") }
	var refused, total atomic.Int32
	d.announce = func(_ context.Context, tr string, _ [20]byte) (int, error) {
		total.Add(1)
		if tr == "udp://refusing/announce" {
			refused.Add(1)
			return 0, errors.New("connection refused")
		}
		return 1, nil
	}
	runLive(t, dir, d)
	if refused.Load() > 1 || total.Load() > liveAnnounceCap {
		t.Fatalf("refusing tracker asked %d times, %d announces in all", refused.Load(), total.Load())
	}
	// The cap is in list order: the first 50 channels all sit on the refusing tracker.
	refused.Store(0)
	total.Store(0)
	for i := 1; i <= 100; i++ {
		local[cid(i)] = desc(byte(i), fmt.Sprintf("udp://ok%d/announce", i%3))
	}
	if r := runLive(t, dir, d); total.Load() != liveAnnounceCap || len(r.Channels) != liveAnnounceCap {
		t.Fatalf("%d announces, %d channels", total.Load(), len(r.Channels))
	}
}

func TestBackgroundResolverPaced(t *testing.T) {
	var mu sync.Mutex
	var at []time.Time
	var running, most atomic.Int32
	done := make(chan struct{})
	b := newBackground(50*time.Millisecond, func(_ context.Context, id string) error {
		n := running.Add(1)
		if n > most.Load() {
			most.Store(n)
		}
		mu.Lock()
		at = append(at, time.Now())
		if len(at) == 3 {
			close(done)
		}
		mu.Unlock()
		running.Add(-1)
		return nil
	})
	b.add("a")
	b.add("b")
	b.add("b")
	b.add("c")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("not all resolved")
	}
	time.Sleep(150 * time.Millisecond) // a duplicate would show up here
	mu.Lock()
	defer mu.Unlock()
	if len(at) != 3 || at[2].Sub(at[0]) < 100*time.Millisecond || most.Load() != 1 {
		t.Fatalf("%d resolves over %v, %d at once", len(at), at[len(at)-1].Sub(at[0]), most.Load())
	}
}

func TestLiveState(t *testing.T) {
	var twelve []string
	for i := 10; i < 22; i++ {
		twelve = append(twelve, fmt.Sprintf("W%d=%s", i, cid(i)))
	}
	down := func(context.Context, string, [][20]byte) ([]int, error) { return nil, errors.New("down") }
	for _, c := range []struct {
		name   string
		list   string
		peers  map[byte]int
		scrape func(context.Context, string, [][20]byte) ([]int, error)
		want   string
	}{
		{"rows", m3u("A=" + cid(1)), map[byte]int{1: 3}, nil, "rows"},
		{"noData", m3u("A=" + cid(1)), nil, down, "noData"},
		{"waiting", m3u(twelve...), nil, nil, "waiting"},
		{"nobody", m3u("A=" + cid(1)), map[byte]int{1: 0}, nil, "nobody"},
	} {
		d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, c.peers)
		if c.scrape != nil {
			d.scrape = c.scrape
		}
		r := runLive(t, listsDir(t, c.list), d)
		if r.State != c.want {
			t.Errorf("%s: %+v", c.name, r)
		}
		if c.name == "waiting" && r.Waiting != 12 {
			t.Errorf("waiting %d", r.Waiting)
		}
	}
}

// A tracker that hangs costs one request's timeout, not the whole budget: the
// first liveConcurrency trackers hang, the next one answers.
func TestLiveHangingTrackerTimesOutAlone(t *testing.T) {
	var trackers []string
	for i := range liveConcurrency {
		trackers = append(trackers, fmt.Sprintf("http://hang%d/announce", i))
	}
	trackers = append(trackers, "udp://ok/announce")
	dir := listsDir(t, m3u("A="+cid(1)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, trackers...)}, nil)
	d.budget, d.request = 2*time.Second, 100*time.Millisecond
	d.scrape = func(ctx context.Context, tr string, hs [][20]byte) ([]int, error) {
		if tr == "udp://ok/announce" {
			return []int{6}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	start := time.Now()
	r := runLive(t, dir, d)
	if len(r.Channels) != 1 || r.Channels[0].Peers != 6 {
		t.Fatalf("%+v", r)
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("took %v", time.Since(start))
	}
}

// A UDP tracker that loses a packet answers on the retry, ace.TrackerTimeout
// later: longer than the HTTP limit, still counted.
func TestLiveUDPRetryOutlastsRequestLimit(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://slow/announce")}, nil)
	d.budget, d.request, d.udp, d.reserve = 2*time.Second, 100*time.Millisecond, time.Second, 500*time.Millisecond
	d.scrape = func(ctx context.Context, _ string, _ [][20]byte) ([]int, error) {
		select {
		case <-time.After(300 * time.Millisecond): // first packet lost, retry answers
			return []int{3}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r := runLive(t, dir, d); len(r.Channels) != 1 || r.Channels[0].Peers != 3 {
		t.Fatalf("%+v", r)
	}
}

// Scaled down from 20 s budget, 11 s UDP cap, 8 s reserve: a UDP tracker
// that never answers is dropped at its cap, and the announce fallback still
// gets the reserve.
func TestLiveDeadUDPTrackerLeavesAnnounceBudget(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://dead/announce")}, nil)
	d.budget, d.udp, d.reserve = 2*time.Second, 1100*time.Millisecond, 800*time.Millisecond
	start := time.Now()
	var abandoned atomic.Int64
	d.scrape = func(ctx context.Context, _ string, _ [][20]byte) ([]int, error) {
		<-ctx.Done()
		abandoned.Store(int64(time.Since(start)))
		return nil, ctx.Err()
	}
	d.announce = func(ctx context.Context, _ string, _ [20]byte) (int, error) {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 8, nil
	}
	r := runLive(t, dir, d)
	if len(r.Channels) != 1 || r.Channels[0].Peers != 8 {
		t.Fatalf("%+v", r)
	}
	if a := time.Duration(abandoned.Load()); a < time.Second || a > 1200*time.Millisecond {
		t.Fatalf("UDP scrape abandoned after %v", a)
	}
	if e := time.Since(start); e > d.budget {
		t.Fatalf("took %v", e)
	}
}

// writeCounts stores a cache file as a previous run left it.
func writeCounts(t *testing.T, dir string, counts map[string]peerCount) {
	t.Helper()
	b, _ := json.Marshal(counts)
	if err := os.WriteFile(filepath.Join(dir, liveFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readCounts(t *testing.T, dir string) map[string]peerCount {
	t.Helper()
	var m map[string]peerCount
	b, err := os.ReadFile(filepath.Join(dir, liveFile))
	if err != nil || json.Unmarshal(b, &m) != nil {
		t.Fatalf("cache file: %v %s", err, b)
	}
	return m
}

func TestLiveCachedAfterRestart(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1), "B="+cid(2)))
	local := map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce"), cid(2): desc(2, "udp://t/announce")}
	runLive(t, dir, fakeLive(local, map[byte]int{1: 7}))
	restart(dir)
	d := fakeLive(local, nil)
	d.scrape = func(context.Context, string, [][20]byte) ([]int, error) {
		t.Error("fresh channels scraped")
		return nil, nil
	}
	start := time.Now()
	r := readLive(t, dir, d)
	if time.Since(start) > 500*time.Millisecond || r.State != "rows" || len(r.Channels) != 1 || r.Channels[0].Peers != 7 {
		t.Fatalf("%v %+v", time.Since(start), r)
	}
	if p, ok := r.Peers[cid(2)]; !ok || p != 0 {
		t.Fatalf("checked with nobody is 0, not unknown: %+v", r.Peers)
	}
	cacheFor(dir).refreshing.Wait()
}

func TestLiveRefreshesDueStalestFirst(t *testing.T) {
	dir := listsDir(t, m3u("Fresh="+cid(1), "Old="+cid(2), "Never="+cid(3), "Older="+cid(4)))
	now := time.Now()
	writeCounts(t, dir, map[string]peerCount{
		cid(1): {Peers: 1, At: now.Add(-10 * time.Minute).Unix()},
		cid(2): {Peers: 2, At: now.Add(-26 * time.Minute).Unix()},
		cid(4): {Peers: 4, At: now.Add(-40 * time.Minute).Unix()},
	})
	local := map[string]ace.Descriptor{}
	for i := 1; i <= 4; i++ {
		local[cid(i)] = desc(byte(i), "udp://t/announce")
	}
	d := fakeLive(local, nil)
	var got [][20]byte
	d.scrape = func(_ context.Context, _ string, hs [][20]byte) ([]int, error) {
		got = hs
		return []int{30, 40, 20}, nil
	}
	if r := readLive(t, dir, d); r.State != "rows" || len(r.Channels) != 3 || r.Channels[0].Peers != 4 {
		t.Fatalf("cached first: %+v", r)
	}
	cacheFor(dir).refreshing.Wait()
	if len(got) != 3 || got[0][0] != 3 || got[1][0] != 4 || got[2][0] != 2 {
		t.Fatalf("scraped %v, want never, older, old", got)
	}
	r := readLive(t, dir, d)
	if r.Peers[cid(1)] != 1 || r.Peers[cid(3)] != 30 || r.Peers[cid(4)] != 40 || r.Peers[cid(2)] != 20 {
		t.Fatalf("%+v", r.Peers)
	}
}

func TestLiveSingleFlight(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, nil)
	release := make(chan struct{})
	var calls atomic.Int32
	d.scrape = func(context.Context, string, [][20]byte) ([]int, error) {
		calls.Add(1)
		<-release
		return []int{3}, nil
	}
	for range 2 {
		if r := readLive(t, dir, d); r.State != "waiting" || r.Waiting != 1 {
			t.Fatalf("%+v", r)
		}
	}
	close(release)
	cacheFor(dir).refreshing.Wait()
	if calls.Load() != 1 {
		t.Fatalf("%d refreshes", calls.Load())
	}
	if r := readLive(t, dir, d); r.State != "rows" {
		t.Fatalf("%+v", r)
	}
}

func TestLiveFailedCheckKeepsOldValue(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	old := time.Now().Add(-time.Hour).Unix()
	writeCounts(t, dir, map[string]peerCount{cid(1): {Peers: 5, At: old}, cid(9): {Peers: 9, At: old}})
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, nil)
	d.scrape = func(context.Context, string, [][20]byte) ([]int, error) { return nil, errors.New("down") }
	readLive(t, dir, d)
	cacheFor(dir).refreshing.Wait()
	m := readCounts(t, dir)
	if len(m) != 1 || m[cid(1)] != (peerCount{Peers: 5, At: old}) {
		t.Fatalf("want the old A only (unlisted id pruned): %+v", m)
	}
	if r := readLive(t, dir, d); r.State != "rows" || r.Channels[0].Peers != 5 {
		t.Fatalf("%+v", r)
	}
}

func TestLiveUnknownIsAbsent(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1), "B="+cid(2)))
	r := runLive(t, dir, fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, map[byte]int{1: 0}))
	if p, ok := r.Peers[cid(1)]; !ok || p != 0 || len(r.Peers) != 1 {
		t.Fatalf("%+v", r.Peers)
	}
}

func TestLiveCorruptCacheIsEmpty(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	if err := os.WriteFile(filepath.Join(dir, liveFile), []byte(`{"x":{"p":`), 0o644); err != nil {
		t.Fatal(err)
	}
	d := fakeLive(map[string]ace.Descriptor{cid(1): desc(1, "udp://t/announce")}, map[byte]int{1: 2})
	if r := readLive(t, dir, d); r.State != "waiting" || len(r.Peers) != 0 {
		t.Fatalf("%+v", r)
	}
	cacheFor(dir).refreshing.Wait()
	if m := readCounts(t, dir); m[cid(1)].Peers != 2 {
		t.Fatalf("%+v", m)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "live-*.tmp")); len(m) != 0 {
		t.Fatalf("temp left: %v", m)
	}
}

// A channel the refresh could not check waits liveFresh, unless the
// background resolver finds its descriptor first.
func TestLiveUncheckableNotRetriedEachPoll(t *testing.T) {
	dir := listsDir(t, m3u("A="+cid(1)))
	local := map[string]ace.Descriptor{}
	d := fakeLive(local, nil)
	var looked atomic.Int32
	d.local = func(id string) (ace.Descriptor, bool) {
		looked.Add(1)
		v, ok := local[id]
		return v, ok
	}
	for range 2 {
		readLive(t, dir, d)
		cacheFor(dir).refreshing.Wait()
	}
	if looked.Load() != 1 {
		t.Fatalf("looked up %d times", looked.Load())
	}
	local[cid(1)] = desc(1, "udp://t/announce")
	resolved(cid(1))
	readLive(t, dir, d)
	cacheFor(dir).refreshing.Wait()
	if looked.Load() != 2 {
		t.Fatalf("resolved id not checked: %d", looked.Load())
	}
}

// Due times scattered over 25 min bunch into few refreshes, not one a poll.
func TestLiveScatteredChecksBunch(t *testing.T) {
	var pairs []string
	local := map[string]ace.Descriptor{}
	counts := map[string]peerCount{}
	clock := time.Unix(1_800_000_000, 0)
	for i := 1; i <= 25; i++ {
		pairs = append(pairs, fmt.Sprintf("C%d=%s", i, cid(i)))
		local[cid(i)] = desc(byte(i), "udp://t/announce")
		counts[cid(i)] = peerCount{Peers: 1, At: clock.Add(-time.Duration(i) * time.Minute).Unix()}
	}
	dir := listsDir(t, m3u(pairs...))
	writeCounts(t, dir, counts)
	d := fakeLive(local, map[byte]int{})
	d.now = func() time.Time { return clock }
	var refreshes atomic.Int32
	scrape := d.scrape
	d.scrape = func(ctx context.Context, tr string, hs [][20]byte) ([]int, error) {
		refreshes.Add(1)
		return scrape(ctx, tr, hs)
	}
	for range 120 { // two hours of 60 s polls
		readLive(t, dir, d)
		cacheFor(dir).refreshing.Wait()
		clock = clock.Add(time.Minute)
	}
	// Without bunching this is one refresh a minute for the first 25.
	if n := refreshes.Load(); n > 2*120/15 {
		t.Fatalf("%d refreshes in 120 polls", n)
	}
}

func TestArchiveDecodedOncePerCopy(t *testing.T) {
	dir := t.TempDir()
	copy := filepath.Join(dir, "descriptors", "all.json.gz")
	writeFile(copy, gz(t, batch{Items: []entry{{Seq: 1, CID: otherID, Desc: desc(9, "udp://t/announce")}}}))
	rc := resolveChain{cacheDir: dir}
	before := archiveDecodes.Load()
	for range 3 {
		if _, ok := rc.local(otherID); !ok {
			t.Fatal("not found")
		}
	}
	if n := archiveDecodes.Load() - before; n != 1 {
		t.Fatalf("decoded %d times", n)
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(copy, later, later) // a Sync wrote a new copy
	rc.local(otherID)
	if n := archiveDecodes.Load() - before; n != 2 {
		t.Fatalf("new copy not reloaded: %d decodes", n)
	}
}

func TestBackgroundResolvedNeverReportedButPlayable(t *testing.T) {
	all := gz(t, batch{Items: []entry{{Seq: 1, CID: otherID, Desc: desc(9, "udp://t/announce")}}, Next: 1})
	var asked []string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if r.URL.Path == "/api/descriptors" {
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(all)
			return
		}
		http.NotFound(w, r)
	}))
	defer site.Close()
	want := desc(7, "udp://t/announce")
	direct := 0
	rc := resolveChain{cacheDir: t.TempDir(), site: site.URL, client: site.Client(), hedge: time.Millisecond,
		direct: func(context.Context, string) (ace.Descriptor, error) { direct++; return want, nil }}
	ctx := context.Background()
	if _, err := rc.offline(ctx, testID); err != nil {
		t.Fatal(err)
	}
	if err := rc.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(asked, []string{"/api/descriptors"}) {
		t.Fatalf("sync asked %q", asked)
	}
	if d, err := rc.resolve(ctx, testID); err != nil || d.InfoHash != want.InfoHash || direct != 1 {
		t.Fatalf("playback: %+v %v direct=%d", d, err, direct)
	}
}
