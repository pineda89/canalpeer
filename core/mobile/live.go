package mobile

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"canalpeer.com/core/ace"
	"canalpeer.com/core/lists"
	"canalpeer.com/core/route"
)

const (
	liveBudget      = 20 * time.Second // how long Live may block
	liveRequest     = 4 * time.Second  // one HTTP request, so a hanging tracker leaves budget for the rest
	liveReserve     = 8 * time.Second  // of the budget, kept for the announce fallback
	livePace        = 3 * time.Second  // background resolution: one id at most this often
	liveConcurrency = 4                // trackers scraped, or channels announced, at once
	announceWant    = 200
	liveAnnounceCap = 50               // announces per refresh, when scrapes fail
	liveFresh       = 25 * time.Minute // a channel checked longer ago is due again
	liveBunch       = 15 * time.Minute // a refresh also takes these: checks bunch up instead of one each poll
	liveFile        = "live.json"
)

type liveDeps struct {
	scrape   func(ctx context.Context, tracker string, hashes [][20]byte) ([]int, error)
	announce func(ctx context.Context, tracker string, hash [20]byte) (int, error)
	local    func(id string) (ace.Descriptor, bool)
	queue    func(id string)
	now      func() time.Time
	budget   time.Duration
	request  time.Duration // HTTP request cap
	udp      time.Duration // UDP request cap
	reserve  time.Duration // budget the scrapes leave to the announces
}

// bgCacheDir is the cacheDir of the latest Live call: the apps always pass
// the same one.
var bgCacheDir atomic.Value

// bg resolves the list channels this device has no descriptor for, one at a
// time, never through canalpeer.com. Live already looked in the archives.
var bg = newBackground(livePace, func(ctx context.Context, id string) error {
	dir, _ := bgCacheDir.Load().(string)
	_, err := newChain(dir).offline(ctx, id)
	if err == nil {
		resolved(id)
	}
	return err
})

func liveDefaults(cacheDir string) liveDeps {
	bgCacheDir.Store(cacheDir)
	rc := resolveChain{cacheDir: cacheDir, builtIn: builtInDescriptors} // local lookups only: no client to build
	return liveDeps{
		scrape: func(ctx context.Context, tracker string, hashes [][20]byte) ([]int, error) {
			return ace.Scrape(ctx, route.Dialer(), tracker, hashes)
		},
		announce: func(ctx context.Context, tracker string, hash [20]byte) (int, error) {
			peers, err := ace.Announce(ctx, route.Dialer(), tracker, hash, ace.NewPeerID(), 0, announceWant)
			return len(peers), err
		},
		local:   func(id string) (ace.Descriptor, bool) { return rc.local(id) },
		queue:   bg.add,
		now:     time.Now,
		budget:  liveBudget,
		request: liveRequest,
		udp:     2*ace.TrackerTimeout + time.Second, // one lost packet is retried
		reserve: liveReserve,
	}
}

// Live ranks the channels of the user's lists by the peers their trackers
// last reported: {"channels": [{"id", "name", "logo", "peers"}...], "peers":
// {id: n}, "noData", "waiting", "state"}. channels are those with peers, most
// first; peers holds every checked channel (absent = never checked, 0 =
// nobody). It answers at once from the cache (dataDir/live.json) and, when a
// channel was last checked more than liveFresh ago, starts one refresh in the
// background: the apps poll it while on screen, so nothing refreshes behind
// them. noData means the last refresh got no tracker answer; waiting counts
// the channels being checked, or left without a descriptor (resolved in the
// background). state is what the screen says: "rows", "noData", "waiting"
// (only while nothing is cached) or "nobody".
func Live(dataDir, cacheDir string) string {
	return live(dataDir, liveDefaults(cacheDir))
}

// peerCount is a channel's peers at its last answered check (unix seconds).
type peerCount struct {
	Peers int   `json:"p"`
	At    int64 `json:"at"`
}

// liveCache is a data dir's peer counts, read from its file once per process.
type liveCache struct {
	dir        string
	refreshing sync.WaitGroup // tests wait for the refresh with it
	mu         sync.Mutex
	counts     map[string]peerCount
	tried      map[string]int64 // unix seconds of the last refresh that took the id, answered or not
	running    bool
	noData     bool // the last refresh with channels to check got no answer
	waiting    int
}

var (
	liveCachesMu sync.Mutex
	liveCaches   = map[string]*liveCache{}
)

func cacheFor(dir string) *liveCache {
	liveCachesMu.Lock()
	defer liveCachesMu.Unlock()
	c := liveCaches[dir]
	if c == nil {
		c = &liveCache{dir: dir, counts: map[string]peerCount{}, tried: map[string]int64{}}
		var m map[string]peerCount
		if b, err := os.ReadFile(filepath.Join(dir, liveFile)); err == nil && json.Unmarshal(b, &m) == nil && m != nil {
			c.counts = m
		}
		liveCaches[dir] = c
	}
	return c
}

// resolved makes id due at the next poll: it had no descriptor when tried.
func resolved(id string) {
	liveCachesMu.Lock()
	defer liveCachesMu.Unlock()
	for _, c := range liveCaches {
		c.mu.Lock()
		if _, ok := c.counts[id]; !ok {
			delete(c.tried, id)
		}
		c.mu.Unlock()
	}
}

func live(dataDir string, deps liveDeps) string {
	out := struct {
		Channels []lists.Row    `json:"channels"`
		Peers    map[string]int `json:"peers"`
		NoData   bool           `json:"noData"`
		Waiting  int            `json:"waiting"`
		State    string         `json:"state"`
	}{Channels: []lists.Row{}, Peers: map[string]int{}, State: "nobody"}
	s, err := openLists(dataDir)
	if err != nil {
		b, _ := json.Marshal(out)
		return string(b)
	}
	rows := s.All()
	c := cacheFor(dataDir)
	now := deps.now().Unix()
	stale, bunch := now-int64(liveFresh/time.Second), now-int64(liveBunch/time.Second)

	c.mu.Lock()
	var due []string
	start := false
	for _, r := range rows {
		pc, ok := c.counts[r.ID]
		if last := max(pc.At, c.tried[r.ID]); last < bunch {
			due = append(due, r.ID)
			start = start || last < stale
		}
		if !ok {
			continue
		}
		out.Peers[r.ID] = pc.Peers
		if pc.Peers > 0 {
			r.Peers = pc.Peers
			out.Channels = append(out.Channels, r)
		}
	}
	if start && !c.running {
		// Stalest first, never checked before all: the announce cap goes to them.
		slices.SortStableFunc(due, func(a, b string) int { return cmp.Compare(c.counts[a].At, c.counts[b].At) })
		for _, id := range due {
			c.tried[id] = now
		}
		c.running = true
		c.waiting = len(due)
		c.refreshing.Add(1)
		go c.refresh(rows, due, now, deps)
	}
	out.NoData, out.Waiting = c.noData, c.waiting
	c.mu.Unlock()

	slices.SortStableFunc(out.Channels, func(a, b lists.Row) int { return cmp.Compare(b.Peers, a.Peers) })
	switch {
	case len(out.Channels) > 0:
		out.State = "rows"
	case len(out.Peers) > 0:
		out.State = "nobody"
	case out.NoData:
		out.State = "noData"
	case out.Waiting > 0:
		out.State = "waiting"
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// refresh checks the due ids, keeps the answers with their time, drops the
// ids no longer in rows, and writes the file once.
func (c *liveCache) refresh(rows []lists.Row, due []string, now int64, deps liveDeps) {
	defer c.refreshing.Done()
	var ids []string
	var descs []ace.Descriptor
	pending := 0
	for _, id := range due {
		d, ok := deps.local(id)
		if !ok {
			pending++
			deps.queue(id)
			continue
		}
		if d.Torrent == nil {
			ids = append(ids, id)
			descs = append(descs, d)
		}
	}
	peers, answered := check(descs, deps)

	listed := map[string]bool{}
	for _, r := range rows {
		listed[r.ID] = true
	}
	c.mu.Lock()
	for i, id := range ids {
		if answered[i] {
			c.counts[id] = peerCount{Peers: peers[i], At: now}
		}
	}
	for id := range c.counts {
		if !listed[id] {
			delete(c.counts, id)
		}
	}
	if len(ids) > 0 {
		c.noData = !slices.Contains(answered, true)
	}
	c.waiting = pending
	b, _ := json.Marshal(c.counts)
	c.mu.Unlock()

	if err := writeAtomic(c.dir, liveFile, b); err != nil {
		log.Print("live: ", err)
	}
	c.mu.Lock()
	c.running = false // only now: two refreshes never write at once
	c.mu.Unlock()
}

// check asks the trackers for the peers of each descriptor, within the
// budget: scrapes first, then announces for what they left unanswered.
func check(descs []ace.Descriptor, deps liveDeps) (peers []int, answered []bool) {
	ctx, cancel := context.WithTimeout(context.Background(), deps.budget)
	defer cancel()
	var mu sync.Mutex // guards peers and answered: workers may outlive the budget
	peers = make([]int, len(descs))
	answered = make([]bool, len(descs))

	byTracker := map[string][]int{}
	var trackers []string
	for i, d := range descs {
		for _, t := range d.Trackers {
			if byTracker[t] == nil {
				trackers = append(trackers, t)
			}
			byTracker[t] = append(byTracker[t], i)
		}
	}
	sctx, scancel := context.WithTimeout(ctx, deps.budget-deps.reserve)
	defer scancel()
	parallel(sctx, len(trackers), func(n int) {
		idx := byTracker[trackers[n]]
		hashes := make([][20]byte, len(idx))
		for j, i := range idx {
			hashes[j] = descs[i].InfoHash
		}
		rctx, rcancel := deps.limit(sctx, trackers[n])
		defer rcancel()
		counts, err := deps.scrape(rctx, trackers[n], hashes)
		if err != nil || len(counts) != len(idx) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for j, i := range idx {
			peers[i] = max(peers[i], counts[j])
			answered[i] = true
		}
	})

	// A tracker that does not scrape may still announce: the first
	// liveAnnounceCap unanswered channels, stalest first, one at a time per
	// tracker, and none more on a tracker once one failed.
	mu.Lock()
	var retry []int
	for i, ok := range answered {
		if !ok && len(descs[i].Trackers) > 0 && len(retry) < liveAnnounceCap {
			retry = append(retry, i)
		}
	}
	mu.Unlock()
	byAnnounce := map[string][]int{}
	var announceTo []string
	for _, i := range retry {
		t := announceTracker(descs[i].Trackers)
		if byAnnounce[t] == nil {
			announceTo = append(announceTo, t)
		}
		byAnnounce[t] = append(byAnnounce[t], i)
	}
	parallel(ctx, len(announceTo), func(n int) {
		for _, i := range byAnnounce[announceTo[n]] {
			rctx, rcancel := deps.limit(ctx, announceTo[n])
			count, err := deps.announce(rctx, announceTo[n], descs[i].InfoHash)
			rcancel()
			if err != nil {
				return
			}
			mu.Lock()
			peers[i] = max(peers[i], count)
			answered[i] = true
			mu.Unlock()
		}
	})

	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(peers), slices.Clone(answered)
}

// limit bounds one tracker request: UDP long enough for one retry, which
// comes only after ace.TrackerTimeout; HTTP shorter.
func (deps liveDeps) limit(ctx context.Context, tracker string) (context.Context, context.CancelFunc) {
	if strings.HasPrefix(tracker, "udp:") {
		return context.WithTimeout(ctx, deps.udp)
	}
	return context.WithTimeout(ctx, deps.request)
}

// announceTracker is the first udp tracker, the only kind ace.Announce speaks.
func announceTracker(trackers []string) string {
	for _, t := range trackers {
		if u, err := url.Parse(t); err == nil && u.Scheme == "udp" {
			return t
		}
	}
	return trackers[0]
}

// parallel runs f(0..n-1), liveConcurrency at a time, until all are done or
// ctx ends; work still running then is left to finish on its own.
func parallel(ctx context.Context, n int, f func(int)) {
	sem := make(chan struct{}, liveConcurrency)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			f(i)
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// background resolves queued ids one at a time, pace apart, in a goroutine
// that exists only while the queue is not empty.
type background struct {
	pace    time.Duration
	resolve func(context.Context, string) error
	mu      sync.Mutex
	queue   []string
	seen    map[string]bool // queued, resolved, or known not to exist
	running bool
}

func newBackground(pace time.Duration, resolve func(context.Context, string) error) *background {
	return &background{pace: pace, resolve: resolve, seen: map[string]bool{}}
}

func (b *background) add(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.seen[id] {
		return
	}
	b.seen[id] = true
	b.queue = append(b.queue, id)
	if !b.running {
		b.running = true
		go b.run()
	}
}

func (b *background) run() {
	for {
		b.mu.Lock()
		if len(b.queue) == 0 {
			b.running = false
			b.mu.Unlock()
			return
		}
		id := b.queue[0]
		b.queue = b.queue[1:]
		b.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err := b.resolve(ctx, id)
		cancel()
		if err != nil && !errors.Is(err, ace.ErrNotFound) {
			// A network failure may pass: a later Live queues it again.
			b.mu.Lock()
			delete(b.seen, id)
			b.mu.Unlock()
		}
		time.Sleep(b.pace) // also before exiting, so a new run keeps the pace
	}
}
