package pipeline

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"
)

const (
	recheckSize = 1000
	longestHole = 100_000
)

// gap is a movement ID that was missing when a higher one was read. Its
// transaction may still be open, or may have rolled back.
type gap struct {
	id        int64
	firstSeen time.Time
}

// gaps holds the open gaps. Only the reader uses it.
type gaps map[int64]time.Time

// find opens a gap for each ID that movements skip after the given one. It
// keeps the newest IDs of a very long hole, because those are the ones a
// transaction could still fill.
func (g gaps) find(ctx context.Context, after int64, movements []movement, now time.Time) []gap {
	var opened []gap
	for _, m := range movements {
		first := after + 1
		if m.ID-first > longestHole {
			slog.WarnContext(ctx, "The ledger skips more IDs than the pipeline rechecks.", "after", after, "before", m.ID, "rechecked", longestHole)
			first = m.ID - longestHole
		}
		for id := first; id < m.ID; id++ {
			if _, open := g[id]; !open {
				g[id] = now
				opened = append(opened, gap{id: id, firstSeen: now})
			}
		}
		after = m.ID
	}

	return opened
}

// recheck looks for every open gap in the ledger. Gaps that have appeared are
// queued to be saved, and those still missing after the timeout are given up.
func (p *Pipeline) recheck(ctx context.Context, open gaps) bool {
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(open)), min(recheckSize, p.config.BatchSize)) {
		now := time.Now()
		var found []movement
		err := retry(ctx, "Rechecking gaps", func(ctx context.Context) (err error) {
			found, err = p.source.withIDs(ctx, ids)

			return err
		})
		if err != nil {
			return false
		}

		settled := batch{movements: found}
		for _, m := range found {
			settled.filled = append(settled.filled, gap{id: m.ID, firstSeen: open[m.ID]})
			delete(open, m.ID)
		}
		for _, id := range ids {
			if firstSeen, missing := open[id]; missing && now.Sub(firstSeen) >= p.config.GapTimeout {
				settled.abandoned = append(settled.abandoned, gap{id: id, firstSeen: firstSeen})
				delete(open, id)
			}
		}

		if len(settled.filled)+len(settled.abandoned) > 0 && !p.enqueue(ctx, settled) {
			return false
		}
	}

	return true
}
