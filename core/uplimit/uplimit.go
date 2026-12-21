// Package uplimit is the process-wide upload limit: one limiter shared by the
// live peers and every movie client, so a level change reaches running sessions.
package uplimit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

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

// ErrOff is Wait's answer while uploading is off.
var ErrOff = errors.New("uplimit: upload off")

var (
	limiter = rate.NewLimiter(rate.Inf, Burst)
	mu      sync.Mutex // guards level and changed, and keeps them in step with the limit
	level   = "unlimited"
	changed = make(chan struct{}) // closed by Set to wake every Wait
)

// Set applies level at once; unknown or empty means "unlimited".
func Set(l string) {
	r, ok := rates[l]
	if !ok {
		l, r = "unlimited", rate.Inf
	}
	mu.Lock()
	defer mu.Unlock()
	limiter.SetLimit(r)
	level = l
	close(changed)
	changed = make(chan struct{})
}

func Level() string {
	mu.Lock()
	defer mu.Unlock()
	return level
}

func Off() bool { return Level() == "off" }

// Limiter is the one shared limiter, never replaced.
func Limiter() *rate.Limiter { return limiter }

// Wait blocks until n bytes may be uploaded: nil at once when unlimited, ErrOff
// when off, ctx's error when it ends. A Set during the wait re-reserves at the
// new rate; rate.Limiter.WaitN would keep the old delay, or block for ever at 0.
func Wait(ctx context.Context, n int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		mu.Lock()
		off, ch := level == "off", changed
		var r *rate.Reservation
		if !off {
			r = limiter.ReserveN(time.Now(), n)
		}
		mu.Unlock()
		if off {
			return ErrOff
		}
		if !r.OK() {
			return fmt.Errorf("uplimit: %d bytes exceed burst %d", n, Burst)
		}
		d := r.Delay()
		if d == 0 {
			return nil
		}
		t := time.NewTimer(d)
		select {
		case <-t.C:
			return nil
		case <-ctx.Done():
			t.Stop()
			r.Cancel()
			return ctx.Err()
		case <-ch:
			t.Stop()
			r.Cancel()
		}
	}
}
