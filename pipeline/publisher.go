package pipeline

import (
	"context"
	"log/slog"
	"time"
)

const (
	publishInterval = time.Second
	// heartbeatInterval is how often an idle pipeline still reports, so the
	// dashboard can tell a quiet ledger from a stopped pipeline.
	heartbeatInterval = 5 * time.Second
	publishTimeout    = 5 * time.Second
	rateWindow        = 5
)

// publish records the pipeline's health and announces new data, at most once
// per second however many batches are saved.
func (p *Pipeline) publish(ctx context.Context) {
	ticks := time.NewTicker(publishInterval)
	defer ticks.Stop()

	var published time.Time
	var failing bool
	counts := []int64{p.saved.Load()}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}

		saved, before := p.saved.Load(), counts[0]
		idle := saved == before
		if counts = append(counts, saved); len(counts) > rateWindow {
			counts = counts[1:]
		}
		if idle && time.Since(published) < heartbeatInterval {
			continue
		}
		published = time.Now()

		rate := float64(saved-before) / (float64(len(counts)-1) * publishInterval.Seconds())
		err := p.announce(ctx, int64(rate+0.5))
		if err != nil && ctx.Err() == nil && !failing {
			slog.WarnContext(ctx, "Updating the dashboard failed. Movements are still being copied.", "error", err)
		}
		if err == nil && failing {
			slog.InfoContext(ctx, "The dashboard is being updated again.")
		}
		failing = err != nil
	}
}

func (p *Pipeline) announce(ctx context.Context, rowsPerSecond int64) error {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()

	if err := p.store.saveHealth(ctx, rowsPerSecond, p.delay.Load()); err != nil {
		return err
	}

	return p.config.Publish(ctx)
}

// measureDelay remembers how old a batch's oldest movement was when it was
// saved. Suki stores whole seconds, so it can read up to a second high.
func (p *Pipeline) measureDelay(movements []movement) {
	var oldest time.Time
	for _, m := range movements {
		if m.CreatedAt != nil && (oldest.IsZero() || m.CreatedAt.Before(oldest)) {
			oldest = *m.CreatedAt
		}
	}
	if !oldest.IsZero() {
		p.delay.Store(new(max(0, time.Since(oldest))))
	}
}
