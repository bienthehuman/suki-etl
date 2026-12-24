package pipeline

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"time"
)

const (
	compareSize  = 5000
	settlingTime = 2 * time.Second
)

// Report is what Compare found. Units are the sum of all quantities. Each
// difference names the movement, position or minute that is wrong.
type Report struct {
	Checkpoint int64
	// Waiting counts the ledger's movements above the checkpoint. The pipeline
	// hasn't promised those yet, so they aren't compared.
	Waiting int64

	LedgerMovements, StoredMovements int64
	LedgerUnits, StoredUnits         int64
	Rejected                         int64

	// Missing movements are in the ledger but aren't stored. Altered ones are
	// stored with other values, and Extra ones aren't in the ledger.
	Missing, Altered, Extra []int64
	// Totals describes each total that doesn't match the stored movements.
	Totals []string
}

func (r Report) Differences() int {
	return len(r.Missing) + len(r.Altered) + len(r.Extra) + len(r.Totals)
}

// Reconciler compares PostgreSQL with the ledger and repairs it. It may run
// while the pipeline does.
type Reconciler struct {
	source source
	store  store
}

func NewReconciler(ledger, storage *sql.DB, sourceName string) *Reconciler {
	return &Reconciler{source: source{db: ledger}, store: store{db: storage, sourceName: sourceName}}
}

// Compare checks every movement up to the checkpoint, then checks the totals
// against the stored movements.
func (r *Reconciler) Compare(ctx context.Context) (Report, error) {
	var report Report
	var err error
	if report.Checkpoint, err = r.store.checkpoint(ctx); err != nil {
		return report, fmt.Errorf("reading the checkpoint: %w", err)
	}
	if report.Waiting, err = r.source.countAfter(ctx, report.Checkpoint); err != nil {
		return report, fmt.Errorf("counting new movements: %w", err)
	}

	if err := r.compareMovements(ctx, &report); err != nil {
		return report, fmt.Errorf("comparing movements: %w", err)
	}
	if report.Totals, err = r.store.wrongTotals(ctx); err != nil {
		return report, fmt.Errorf("comparing totals: %w", err)
	}

	return report, nil
}

func (r *Reconciler) compareMovements(ctx context.Context, report *Report) error {
	for after := int64(math.MinInt64); after < report.Checkpoint; {
		inLedger, err := r.source.between(ctx, after, report.Checkpoint, compareSize)
		if err != nil {
			return err
		}
		through := report.Checkpoint
		if len(inLedger) == compareSize {
			through = inLedger[len(inLedger)-1].ID
		}

		stored, rejected, err := r.store.between(ctx, after, through)
		if err != nil {
			return err
		}
		report.compare(inLedger, stored, rejected)
		after = through
	}

	return r.settle(ctx, report)
}

func (r *Report) compare(inLedger []movement, stored map[int64]movement, rejected map[int64]bool) {
	for _, m := range inLedger {
		copied, isStored := stored[m.ID]
		delete(stored, m.ID)

		valid := m.check() == ""
		if valid {
			r.LedgerMovements++
			r.LedgerUnits += int64(m.Qty)
		}
		if isStored {
			r.StoredMovements++
			r.StoredUnits += int64(copied.Qty)
		}

		switch {
		case !valid && rejected[m.ID] && !isStored:
			r.Rejected++
		case !isStored:
			r.Missing = append(r.Missing, m.ID)
		case !valid || !m.equal(copied):
			r.Altered = append(r.Altered, m.ID)
		}
	}

	for id, m := range stored {
		r.StoredMovements++
		r.StoredUnits += int64(m.Qty)
		r.Extra = append(r.Extra, id)
	}
	slices.Sort(r.Extra)
}

// settle looks again at movements that are only on one side. A late movement
// can commit while the ledger is being compared, and the pipeline needs a
// moment to store it.
func (r *Reconciler) settle(ctx context.Context, report *Report) error {
	if len(report.Missing)+len(report.Extra) == 0 {
		return nil
	}
	sleep(ctx, settlingTime)

	var missing, extra []int64
	for ids := range slices.Chunk(report.Missing, compareSize) {
		inLedger, err := r.source.withIDs(ctx, ids)
		if err != nil {
			return err
		}
		stored, rejected, err := r.store.withIDs(ctx, ids)
		if err != nil {
			return err
		}
		again := Report{}
		again.compare(inLedger, stored, rejected)
		missing = append(missing, again.Missing...)
		report.Altered = append(report.Altered, again.Altered...)
		report.StoredMovements += again.StoredMovements
		report.StoredUnits += again.StoredUnits
		report.Rejected += again.Rejected
	}
	for ids := range slices.Chunk(report.Extra, compareSize) {
		inLedger, err := r.source.withIDs(ctx, ids)
		if err != nil {
			return err
		}
		stored, rejected, err := r.store.withIDs(ctx, ids)
		if err != nil {
			return err
		}
		again := Report{}
		again.compare(inLedger, stored, rejected)
		extra = append(extra, again.Extra...)
		report.Altered = append(report.Altered, again.Altered...)
		report.LedgerMovements += again.LedgerMovements
		report.LedgerUnits += again.LedgerUnits
	}
	report.Missing, report.Extra = missing, extra

	return ctx.Err()
}

// Fix repairs what Compare found, from the ledger. The pipeline waits while
// the totals are corrected.
func (r *Reconciler) Fix(ctx context.Context, report Report) error {
	for ids := range slices.Chunk(report.Missing, compareSize) {
		movements, err := r.source.withIDs(ctx, ids)
		if err != nil {
			return fmt.Errorf("reading missing movements: %w", err)
		}
		if err := retryDeadlocks(ctx, func() error {
			return r.store.save(ctx, batch{movements: movements})
		}); err != nil {
			return fmt.Errorf("saving missing movements: %w", err)
		}
		if err := r.store.recovered(ctx, movements); err != nil {
			return fmt.Errorf("closing gaps: %w", err)
		}
	}

	var altered []movement
	for ids := range slices.Chunk(report.Altered, compareSize) {
		movements, err := r.source.withIDs(ctx, ids)
		if err != nil {
			return fmt.Errorf("reading altered movements: %w", err)
		}
		altered = append(altered, movements...)
	}
	if err := r.store.repair(ctx, altered, report.Extra); err != nil {
		return fmt.Errorf("correcting totals: %w", err)
	}

	return nil
}
