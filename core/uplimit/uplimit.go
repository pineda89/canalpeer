// Package uplimit is the process-wide upload limit: one limiter shared by the
// live peers and every movie client, so a level change reaches running sessions.
package uplimit

import (
	"context"
	"sync"
	"sync/atomic"

	"golang.org/x/time/rate"
)

// Burst covers the biggest PIECE (live and anacrolix's 16 KiB chunks): WaitN
// fails at once for n above it. Never 0: anacrolix sets a zero burst itself.
const Burst = 64 << 10

// Bytes/s per level id; "off" is 0 and callers skip uploading themselves.
var rates = map[string]rate.Limit{
	"off":       0,
	"0.5":       62500,
	"1":         125000,
	"3":         375000,
	"5":         625000,
	"unlimited": rate.Inf,
}

var (
	limiter = rate.NewLimiter(rate.Inf, Burst)
	mu      sync.Mutex // keeps level and limit in step under concurrent Set
	level   atomic.Value
)

func init() { level.Store("unlimited") }

// Set applies level at once; unknown or empty means "unlimited".
func Set(l string) {
	r, ok := rates[l]
	if !ok {
		l, r = "unlimited", rate.Inf
	}
	mu.Lock()
	defer mu.Unlock()
	limiter.SetLimit(r)
	level.Store(l)
}

func Level() string { return level.Load().(string) }

func Off() bool { return Level() == "off" }

// Limiter is the one shared limiter, never replaced.
func Limiter() *rate.Limiter { return limiter }

// Wait blocks until n bytes may be uploaded; nil at once when unlimited.
func Wait(ctx context.Context, n int) error { return limiter.WaitN(ctx, n) }
