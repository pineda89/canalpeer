package mobile

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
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
	liveAnnounceCap = 50 // announces per Live call, when scrapes fail
)

type liveDeps struct {
	scrape   func(ctx context.Context, tracker string, hashes [][20]byte) ([]int, error)
	announce func(ctx context.Context, tracker string, hash [20]byte) (int, error)
	local    func(id string) (ace.Descriptor, bool)
	queue    func(id string)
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
	return err
})

func liveDefaults(cacheDir string) liveDeps {
	bgCacheDir.Store(cacheDir)
	rc := newChain(cacheDir)
	idx := rc.archiveIndex()
	return liveDeps{
		scrape: func(ctx context.Context, tracker string, hashes [][20]byte) ([]int, error) {
			return ace.Scrape(ctx, route.Dialer(), tracker, hashes)
		},
		announce: func(ctx context.Context, tracker string, hash [20]byte) (int, error) {
			peers, err := ace.Announce(ctx, route.Dialer(), tracker, hash, ace.NewPeerID(), 0, announceWant)
			return len(peers), err
		},
		local:   func(id string) (ace.Descriptor, bool) { return rc.local(idx, id) },
		queue:   bg.add,
		budget:  liveBudget,
		request: liveRequest,
		udp:     2*ace.TrackerTimeout + time.Second, // one lost packet is retried
		reserve: liveReserve,
	}
}

// Live ranks the channels of the user's lists by the peers their trackers
// report: {"channels": [{"id", "name", "logo", "peers"}...], "noData",
// "waiting", "state"}. Only channels with peers are listed, most first; noData means
// no tracker answered at all; waiting counts channels without a descriptor
// yet, which are resolved in the background. state is what the screen says:
// "rows", "noData", "waiting" (never "nobody" while resolving) or "nobody".
// It blocks up to 20 s: call it
// off the main thread.
func Live(dataDir, cacheDir string) string {
	return live(dataDir, liveDefaults(cacheDir))
}

func live(dataDir string, deps liveDeps) string {
	type channel struct {
		row lists.Row
		d   ace.Descriptor
	}
	var chans []channel
	waiting := 0
	if s, err := openLists(dataDir); err == nil {
		for _, r := range s.All() {
			d, ok := deps.local(r.ID)
			if !ok {
				waiting++
				deps.queue(r.ID)
				continue
			}
			if d.Torrent == nil {
				chans = append(chans, channel{row: r, d: d})
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), deps.budget)
	defer cancel()
	var mu sync.Mutex // guards peers and answered: workers may outlive the budget
	peers := make([]int, len(chans))
	answered := make([]bool, len(chans))

	byTracker := map[string][]int{}
	var trackers []string
	for i, c := range chans {
		for _, t := range c.d.Trackers {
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
			hashes[j] = chans[i].d.InfoHash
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
	// liveAnnounceCap unanswered channels, in list order, one at a time per
	// tracker, and none more on a tracker once one failed.
	mu.Lock()
	var retry []int
	for i, ok := range answered {
		if !ok && len(chans[i].d.Trackers) > 0 && len(retry) < liveAnnounceCap {
			retry = append(retry, i)
		}
	}
	mu.Unlock()
	byAnnounce := map[string][]int{}
	var announceTo []string
	for _, i := range retry {
		t := announceTracker(chans[i].d.Trackers)
		if byAnnounce[t] == nil {
			announceTo = append(announceTo, t)
		}
		byAnnounce[t] = append(byAnnounce[t], i)
	}
	parallel(ctx, len(announceTo), func(n int) {
		for _, i := range byAnnounce[announceTo[n]] {
			rctx, rcancel := deps.limit(ctx, announceTo[n])
			count, err := deps.announce(rctx, announceTo[n], chans[i].d.InfoHash)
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
	out := struct {
		Channels []lists.Row `json:"channels"`
		NoData   bool        `json:"noData"`
		Waiting  int         `json:"waiting"`
		State    string      `json:"state"`
	}{Channels: []lists.Row{}, NoData: len(chans) > 0 && !slices.Contains(answered, true), Waiting: waiting}
	for i, c := range chans {
		if peers[i] > 0 {
			c.row.Peers = peers[i]
			out.Channels = append(out.Channels, c.row)
		}
	}
	slices.SortStableFunc(out.Channels, func(a, b lists.Row) int { return cmp.Compare(b.Peers, a.Peers) })
	switch {
	case len(out.Channels) > 0:
		out.State = "rows"
	case out.NoData:
		out.State = "noData"
	case waiting > 0:
		out.State = "waiting"
	default:
		out.State = "nobody"
	}
	b, _ := json.Marshal(out)
	return string(b)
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
