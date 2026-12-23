package loadgen

import (
	"context"
	"sync"
	"time"
)

// pacer shares one schedule between all writers. Each claim is due when the
// movements claimed before it should have been committed, so a slow moment is
// caught up instead of lowering the rate.
type pacer struct {
	mu       sync.Mutex
	start    time.Time
	rate     int
	duration time.Duration
	claimed  int
}

// claim waits until count movements are due. It returns false when the run is
// over.
func (p *pacer) claim(ctx context.Context, count int) bool {
	p.mu.Lock()
	due := time.Duration(float64(p.claimed) / float64(p.rate) * float64(time.Second))
	if due >= p.duration || time.Since(p.start) >= p.duration {
		p.mu.Unlock()

		return false
	}
	p.claimed += count
	p.mu.Unlock()

	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Until(p.start.Add(due))):
		return true
	}
}

// giveBack returns movements that were rolled back, so others replace them.
func (p *pacer) giveBack(count int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.claimed -= count
}
