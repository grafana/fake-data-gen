// Package runner has the small scheduling helpers shared by the live writers.
package runner

import (
	"context"
	"log"
	"net/http"
	"time"
)

// Every calls fn every d until ctx is done (first call after d, like setInterval).
func Every(ctx context.Context, d time.Duration, fn func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn()
		}
	}
}

// Sleep waits for d or until ctx is done; it reports whether the full duration elapsed.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// MillisFloor converts a (possibly fractional, possibly sub-millisecond) number of milliseconds to a duration.
// Node clamped timer delays below 1 ms to 1 ms; this does the same so random intervals keep Node's distribution.
func MillisFloor(ms float64) time.Duration {
	if ms < 1 {
		ms = 1
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// HTTPClient returns a client with a sane timeout.
func HTTPClient() *http.Client { return &http.Client{Timeout: 30 * time.Second} }

// LogErr logs err unless it was caused by ctx being cancelled (normal shutdown).
func LogErr(ctx context.Context, prefix string, err error) {
	if err == nil || ctx.Err() != nil {
		return
	}
	log.Printf("%s: %v", prefix, err)
}
