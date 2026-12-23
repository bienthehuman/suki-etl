// Package loadgen writes stock movements to a test ledger at a steady rate,
// with the late commits and rollbacks that make a ledger hard to follow.
package loadgen

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"app/ledger"
)

const (
	products   = 200
	warehouses = 3
	maxLines   = 9
)

// Options shapes a run. RollbackShare and DelayShare are the shares of
// transactions, from 0 to 1, that roll back or wait before they commit.
type Options struct {
	Rate          int
	Duration      time.Duration
	Writers       int
	RollbackShare float64
	DelayShare    float64
	MinDelay      time.Duration
	MaxDelay      time.Duration
}

// Result counts what a run wrote. Elapsed is never shorter than the time the
// run was asked to take, unless it was stopped early.
type Result struct {
	Committed  int
	RolledBack int
	Elapsed    time.Duration
}

func (r Result) Rate() float64 {
	return float64(r.Committed) / r.Elapsed.Seconds()
}

// Run writes movements to the test ledger in database until the duration has
// passed or ctx ends, and finishes the transactions it has started. It refuses
// any database that isn't a test ledger.
//
// commits receives a CSV line for each committed movement, with its ID and the
// Unix time in milliseconds. The time is taken just before the commit is sent,
// so a delay measured from it is never understated.
func Run(ctx context.Context, db *sql.DB, database string, options Options, commits io.Writer) (Result, error) {
	if options.Rate < 1 || options.Duration <= 0 || options.Writers < 1 {
		return Result{}, errors.New("the rate, duration and number of writers must be above zero")
	}
	if err := ledger.RequireTestLedger(ctx, db, database); err != nil {
		return Result{}, err
	}

	catalog, err := seedCatalog(ctx, db, database)
	if err != nil {
		return Result{}, fmt.Errorf("adding products and warehouses: %w", err)
	}

	db.SetMaxOpenConns(options.Writers)
	db.SetMaxIdleConns(options.Writers)
	insert, err := db.PrepareContext(ctx, "insert into "+database+".stock_movements "+
		"(product_id, warehouse_id, qty, type, reason, reference_type, reference_id, created_by, created_at) "+
		"values (?, ?, ?, ?, ?, ?, ?, 1, utc_timestamp())")
	if err != nil {
		return Result{}, err
	}
	defer insert.Close()

	log := &commitLog{out: bufio.NewWriter(commits)}
	if _, err := log.out.WriteString("movement_id,committed_at_ms\n"); err != nil {
		return Result{}, err
	}

	group, groupCtx := errgroup.WithContext(ctx)
	run := &run{db: db, insert: insert, options: options, catalog: catalog, log: log}
	run.pacer = pacer{start: time.Now(), rate: options.Rate, duration: options.Duration}
	for range options.Writers {
		group.Go(func() error { return run.write(groupCtx) })
	}
	err = group.Wait()

	result := Result{Committed: log.committed, RolledBack: log.rolledBack, Elapsed: time.Since(run.pacer.start)}
	if err == nil && ctx.Err() == nil {
		result.Elapsed = max(result.Elapsed, options.Duration)
	}

	return result, errors.Join(err, log.out.Flush(), ctx.Err())
}

type run struct {
	db      *sql.DB
	insert  *sql.Stmt
	options Options
	catalog catalog
	log     *commitLog
	pacer   pacer
}

func (r *run) write(ctx context.Context) error {
	for {
		movements := r.catalog.randomTransaction()
		if !r.pacer.claim(ctx, len(movements)) {
			return nil
		}

		// A transaction that has started always finishes, so the log can't
		// miss a movement whose commit was cut off...
		if err := r.post(context.WithoutCancel(ctx), movements); err != nil {
			return fmt.Errorf("writing movements: %w", err)
		}
	}
}

func (r *run) post(ctx context.Context, movements []movement) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	insert := tx.StmtContext(ctx, r.insert)
	ids := make([]int64, len(movements))
	for i, m := range movements {
		result, err := insert.ExecContext(ctx, m.product, m.warehouse, m.qty, m.kind, m.reason, m.referenceType, m.referenceID)
		if err != nil {
			return err
		}
		if ids[i], err = result.LastInsertId(); err != nil {
			return err
		}
	}

	if rand.Float64() < r.options.RollbackShare {
		r.pacer.giveBack(len(movements))
		r.log.rollBack(len(movements))

		return tx.Rollback()
	}
	if rand.Float64() < r.options.DelayShare {
		time.Sleep(r.options.MinDelay + rand.N(r.options.MaxDelay-r.options.MinDelay+1))
	}

	committedAt := time.Now()
	if err := tx.Commit(); err != nil {
		return err
	}

	return r.log.commit(ids, committedAt)
}

type commitLog struct {
	mu         sync.Mutex
	out        *bufio.Writer
	committed  int
	rolledBack int
}

func (l *commitLog) commit(ids []int64, at time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.committed += len(ids)
	for _, id := range ids {
		if _, err := fmt.Fprintf(l.out, "%d,%d\n", id, at.UnixMilli()); err != nil {
			return fmt.Errorf("writing the commit log: %w", err)
		}
	}

	return nil
}

func (l *commitLog) rollBack(count int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.rolledBack += count
}
