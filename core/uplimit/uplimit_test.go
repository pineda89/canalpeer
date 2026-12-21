package uplimit

import (
	"context"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func reset(t *testing.T) { t.Cleanup(func() { Set("unlimited") }) }

func TestLevels(t *testing.T) {
	reset(t)
	for _, c := range []struct {
		level string
		limit rate.Limit
	}{{"0.5", 62500}, {"1", 125000}, {"3", 375000}, {"5", 625000}, {"unlimited", rate.Inf}} {
		Set(c.level)
		if got := Limiter().Limit(); got != c.limit {
			t.Errorf("%s: limit %v, want %v", c.level, got, c.limit)
		}
		if Level() != c.level {
			t.Errorf("Level() = %q, want %q", Level(), c.level)
		}
		if Off() {
			t.Errorf("%s: Off() true", c.level)
		}
	}
	Set("off")
	if !Off() || Level() != "off" {
		t.Errorf("after off: Off()=%v Level()=%q", Off(), Level())
	}
}

func TestUnknownLevelIsUnlimited(t *testing.T) {
	reset(t)
	for _, l := range []string{"", "fast"} {
		Set("0.5")
		Set(l)
		if Level() != "unlimited" || Limiter().Limit() != rate.Inf {
			t.Errorf("%q: Level()=%q limit %v", l, Level(), Limiter().Limit())
		}
	}
}

func TestBurstCoversLargestPiece(t *testing.T) {
	reset(t)
	for _, l := range []string{"off", "0.5", "1", "3", "5", "unlimited"} {
		Set(l)
		if b := Limiter().Burst(); b < Burst || b <= 0 {
			t.Errorf("%s: burst %d", l, b)
		}
	}
	Set("0.5")
	if err := Wait(context.Background(), Burst); err != nil {
		t.Fatalf("Wait(Burst) = %v", err)
	}
}

func TestWaitPaces(t *testing.T) {
	reset(t)
	Set("0.5")
	ctx := context.Background()
	if err := Wait(ctx, Burst); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for sent := 0; sent < 3*62500; sent += 16 << 10 {
		if err := Wait(ctx, 16<<10); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 1500*time.Millisecond || d > 4*time.Second {
		t.Errorf("3 s of upload took %v", d)
	}
}

func TestWaitHonoursContext(t *testing.T) {
	reset(t)
	Set("0.5")
	if err := Wait(context.Background(), Burst); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := Wait(ctx, 16<<10); err == nil {
		t.Fatal("Wait with cancelled ctx returned nil")
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("cancelled Wait took %v", d)
	}
}

func TestLimiterNeverReplaced(t *testing.T) {
	reset(t)
	l := Limiter()
	for _, lv := range []string{"off", "0.5", "unlimited", "5"} {
		Set(lv)
	}
	if Limiter() != l {
		t.Error("Limiter() replaced")
	}
}
