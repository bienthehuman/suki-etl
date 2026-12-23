package commands

import (
	"context"
	"flag"
	"fmt"

	"go.laravel.com/console"
	"go.laravel.com/db"

	"app/pipeline"
)

const listedDifferences = 20

// ReconcilePipeline proves that PostgreSQL agrees with Suki's ledger.
type ReconcilePipeline struct {
	fix bool
}

func (*ReconcilePipeline) Name() string { return "pipeline:reconcile" }
func (*ReconcilePipeline) Description() string {
	return "Compare the stored movements and totals with Suki's ledger"
}

func (r *ReconcilePipeline) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&r.fix, "fix", false, "Repair the differences from the ledger")
}

func (r *ReconcilePipeline) Run(ctx context.Context, c *console.Console) error {
	reader, err := sukiLogin(ctx)
	if err != nil {
		return err
	}

	reconciler := pipeline.NewReconciler(db.From(db.Connection(ctx, "suki")).Pool(), db.From(ctx).Pool(), reader.database)
	report, err := reconciler.Compare(ctx)
	if err != nil {
		return err
	}
	printReport(c, report)

	if report.Differences() > 0 && r.fix {
		if err := reconciler.Fix(ctx, report); err != nil {
			return err
		}
		c.Info("Repaired the differences. Comparing again.")
		if report, err = reconciler.Compare(ctx); err != nil {
			return err
		}
		printReport(c, report)
	}

	if differences := report.Differences(); differences > 0 {
		return fmt.Errorf("found %d differences", differences)
	}
	c.Success("0 differences.")

	return nil
}

func printReport(c *console.Console, report pipeline.Report) {
	c.Line(fmt.Sprintf("Compared up to movement %d.", report.Checkpoint))
	c.Line(fmt.Sprintf("Ledger: %d movements, %d units on hand.", report.LedgerMovements, report.LedgerUnits))
	c.Line(fmt.Sprintf("Stored: %d movements, %d units on hand.", report.StoredMovements, report.StoredUnits))
	if report.Rejected > 0 {
		c.Line(fmt.Sprintf("%d invalid movements are set aside in rejected_movements.", report.Rejected))
	}
	if report.Waiting > 0 {
		c.Line(fmt.Sprintf("%d newer movements are waiting for the pipeline and weren't compared.", report.Waiting))
	}

	printMovements(c, "is missing", report.Missing)
	printMovements(c, "is stored with different values", report.Altered)
	printMovements(c, "is stored but isn't in the ledger", report.Extra)
	for i, total := range report.Totals {
		if i == listedDifferences {
			c.Line(fmt.Sprintf("... and %d more totals.", len(report.Totals)-i))

			break
		}
		c.Line("Wrong total: " + total + ".")
	}
}

func printMovements(c *console.Console, problem string, ids []int64) {
	for i, id := range ids {
		if i == listedDifferences {
			c.Line(fmt.Sprintf("... and %d more like it.", len(ids)-i))

			break
		}
		c.Line(fmt.Sprintf("Movement %d %s.", id, problem))
	}
}
