// Package pipeline copies movements from Suki's ledger into PostgreSQL. One
// reader fills a bounded queue, and a pool of workers saves its batches.
package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"app/ledger"
)

const (
	pollInterval   = 200 * time.Millisecond
	attemptTimeout = 30 * time.Second
	firstRetry     = 250 * time.Millisecond
	longestRetry   = 30 * time.Second

	deadlockDetected = "40P01"
)

type Config struct {
	// Source is a read-only connection to the ledger, and SourceName its
	// database. The checkpoint is kept under that name.
	Source     *sql.DB
	SourceName string
	Store      *sql.DB

	Workers         int
	BatchSize       int
	QueueSize       int
	ShutdownTimeout time.Duration

	// Publish announces that PostgreSQL has newer data. It is called at most
	// once per second. Without it, the pipeline reports nothing.
	Publish func(context.Context) error

	// GapTimeout is how long a missing movement ID is rechecked before it is
	// taken for a rollback.
	GapTimeout time.Duration
	// IgnoreGaps turns gap tracking off, for the test that shows it is needed.
	IgnoreGaps bool
}

type Pipeline struct {
	config   Config
	source   source
	store    store
	progress *progress
	queue    chan batch

	read, saved atomic.Int64
	delay       atomic.Pointer[time.Duration]
}

// Stats counts the rows read from the ledger and saved to PostgreSQL since
// the pipeline started. The difference is what it holds in memory.
type Stats struct {
	Read, Saved int64
}

func New(config Config) (*Pipeline, error) {
	if config.Workers < 1 || config.BatchSize < 1 || config.QueueSize < 1 {
		return nil, errors.New("the workers, batch size and queue size must be above zero")
	}

	return &Pipeline{
		config: config,
		source: source{db: config.Source},
		store:  store{db: config.Store, sourceName: config.SourceName},
		queue:  make(chan batch, config.QueueSize),
	}, nil
}

func (p *Pipeline) Stats() Stats {
	saved := p.saved.Load()

	return Stats{Read: p.read.Load(), Saved: saved}
}

// Run copies movements until ctx ends. It then stops reading, and gives the
// batches it has already queued until the shutdown timeout to be saved. What
// isn't saved by then is read again on the next run.
func (p *Pipeline) Run(ctx context.Context) error {
	checkpoint, open, err := p.start(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}

		return err
	}
	slog.InfoContext(ctx, "The pipeline started.", "source", p.config.SourceName, "after", checkpoint, "open_gaps", len(open))

	saving, stopSaving := context.WithCancel(context.WithoutCancel(ctx))
	defer stopSaving()
	defer context.AfterFunc(ctx, func() {
		time.AfterFunc(p.config.ShutdownTimeout, stopSaving)
	})()

	var workers sync.WaitGroup
	for range p.config.Workers {
		workers.Go(func() { p.work(saving) })
	}

	var background sync.WaitGroup
	background.Go(func() { p.refreshCatalog(ctx) })
	if p.config.Publish != nil {
		background.Go(func() { p.publish(ctx) })
	}
	defer background.Wait()

	p.readFrom(ctx, checkpoint, open)
	close(p.queue)
	workers.Wait()

	stats := p.Stats()
	slog.InfoContext(ctx, "The pipeline stopped.", "read", stats.Read, "saved", stats.Saved)
	if unsaved := stats.Read - stats.Saved; unsaved > 0 {
		return fmt.Errorf("stopped with %d movements unsaved, which the next run reads again", unsaved)
	}

	return nil
}

func (p *Pipeline) start(ctx context.Context) (checkpoint int64, open gaps, err error) {
	if err := retry(ctx, "Connecting to the ledger", p.config.Source.PingContext); err != nil {
		return 0, nil, err
	}
	if err := ledger.CheckReadOnly(ctx, p.config.Source, p.config.SourceName); err != nil {
		return 0, nil, err
	}
	if err := p.source.checkColumns(ctx); err != nil {
		return 0, nil, err
	}

	err = retry(ctx, "Reading the checkpoint", func(ctx context.Context) (err error) {
		checkpoint, err = p.store.checkpoint(ctx)
		if err != nil {
			return err
		}
		open, err = p.store.openGaps(ctx)

		return err
	})
	p.progress = newProgress()

	return checkpoint, open, err
}

func (p *Pipeline) readFrom(ctx context.Context, after int64, open gaps) {
	var rechecked time.Time
	for ctx.Err() == nil {
		var movements []movement
		err := retry(ctx, "Reading the ledger", func(ctx context.Context) (err error) {
			movements, err = p.source.after(ctx, after, p.config.BatchSize)

			return err
		})
		if err != nil {
			return
		}

		if len(movements) > 0 {
			next := batch{movements: movements, through: movements[len(movements)-1].ID}
			if !p.config.IgnoreGaps {
				next.opened = open.find(ctx, after, movements, time.Now())
			}
			after = next.through
			if !p.enqueue(ctx, next) {
				return
			}
		}

		if !p.config.IgnoreGaps && time.Since(rechecked) >= pollInterval {
			rechecked = time.Now()
			if !p.recheck(ctx, open) {
				return
			}
		}

		if len(movements) < p.config.BatchSize {
			sleep(ctx, pollInterval)
		}
	}
}

// enqueue waits for room in the queue, which is what slows the reader down
// when PostgreSQL can't keep up.
func (p *Pipeline) enqueue(ctx context.Context, b batch) bool {
	b.number = p.progress.begin()
	p.read.Add(int64(len(b.movements)))

	select {
	case p.queue <- b:
		return true
	case <-ctx.Done():
		p.read.Add(-int64(len(b.movements)))

		return false
	}
}

func (p *Pipeline) work(ctx context.Context) {
	for b := range p.queue {
		if err := retry(ctx, "Saving a batch", func(ctx context.Context) error {
			return retryDeadlocks(ctx, func() error { return p.store.save(ctx, b) })
		}); err != nil {
			continue
		}
		p.saved.Add(int64(len(b.movements)))
		p.measureDelay(b.movements)

		if checkpoint, moved := p.progress.finish(b); moved {
			_ = retry(ctx, "Saving the checkpoint", func(ctx context.Context) error {
				return p.store.saveCheckpoint(ctx, checkpoint)
			})
		}
	}
}

// retry repeats do until it succeeds or ctx ends, waiting longer after each
// failure. Each attempt has a time limit, so a connection that hangs counts as
// a failure too.
func retry(ctx context.Context, action string, do func(context.Context) error) error {
	for wait := firstRetry; ; wait = min(wait*2, longestRetry) {
		if err := ctx.Err(); err != nil {
			return err
		}

		attempt, cancel := context.WithTimeout(ctx, attemptTimeout)
		err := do(attempt)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		slog.WarnContext(ctx, action+" failed. Trying again.", "error", err, "wait", wait)
		sleep(ctx, wait)
	}
}

// retryDeadlocks tries again at once, up to three times, because PostgreSQL has
// already let the other transaction through.
func retryDeadlocks(ctx context.Context, do func() error) error {
	err := do()
	for range 3 {
		var failure interface{ SQLState() string }
		if !errors.As(err, &failure) || failure.SQLState() != deadlockDetected {
			return err
		}
		slog.WarnContext(ctx, "A batch was deadlocked. Trying again.")
		err = do()
	}

	return err
}

func sleep(ctx context.Context, wait time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
}
