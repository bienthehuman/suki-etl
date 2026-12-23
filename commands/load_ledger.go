package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"app/loadgen"
)

// LoadLedger writes generated movements to the test ledger at a steady rate.
type LoadLedger struct {
	options loadgen.Options
	log     string
}

func (*LoadLedger) Name() string        { return "ledger:load" }
func (*LoadLedger) Description() string { return "Write generated movements to the test ledger" }

func (l *LoadLedger) Flags(flags *flag.FlagSet) {
	flags.IntVar(&l.options.Rate, "rate", 1000, "Commit this many `movements` per second")
	flags.DurationVar(&l.options.Duration, "duration", time.Minute, "Run for this `long`, such as 10m")
	flags.IntVar(&l.options.Writers, "writers", 20, "Use this many parallel `writers`")
	flags.StringVar(&l.log, "log", "", "Write commit times to this new `file` (default storage/logs/load-<time>.csv)")
}

func (l *LoadLedger) Run(ctx context.Context, c *console.Console) error {
	reader, err := ledgerReader(ctx)
	if err != nil {
		return err
	}

	options := l.options
	options.RollbackShare, options.DelayShare = 0.01, 0.01
	options.MinDelay, options.MaxDelay = 100*time.Millisecond, 500*time.Millisecond

	path := l.log
	if path == "" {
		path = config.From(ctx).App.StoragePath("logs", "load-"+time.Now().UTC().Format("20060102-150405")+".csv")
	}
	log, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("opening the commit log: %w", err)
	}

	result, err := loadgen.Run(ctx, db.From(db.Connection(ctx, "ledger")).Pool(), reader.database, options, log)
	if err := errors.Join(err, log.Close()); err != nil {
		if result.Committed == 0 {
			os.Remove(path)
		}

		return err
	}

	c.Line(fmt.Sprintf("Committed %d movements in %.1fs: %.0f per second, asked for %d.", result.Committed, result.Elapsed.Seconds(), result.Rate(), options.Rate))
	c.Line(fmt.Sprintf("Rolled back %d movements. Commit times are in %s.", result.RolledBack, path))
	if math.Abs(result.Rate()-float64(options.Rate)) > 0.05*float64(options.Rate) {
		return errors.New("the rate missed its target by more than 5%")
	}

	return nil
}
