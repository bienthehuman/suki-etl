package feature_test

import (
	"testing"
	"time"

	"app/loadgen"
	"app/pipeline"
)

// outOfOrder is a load whose movements often commit after higher IDs.
var outOfOrder = loadgen.Options{
	Rate:          1000,
	Duration:      3 * time.Second,
	Writers:       20,
	RollbackShare: 0.05,
	DelayShare:    0.1,
	MinDelay:      50 * time.Millisecond,
	MaxDelay:      600 * time.Millisecond,
}

func TestNoMovementIsLostWhenCommitsLandOutOfOrder(t *testing.T) {
	test := newPipelineTest(t)
	test.run(t, test.store, pipeline.Config{Workers: 4, BatchSize: 5000, QueueSize: 8})

	test.load(t, outOfOrder)
	test.waitUntil(t, "every movement is stored", func() bool { return test.isCopied(t) })

	test.assertCopied(t)
	if filled := test.gaps(t, "status = 'filled'"); filled == 0 {
		t.Error("no movement arrived late, so this run proved nothing")
	}
	if wrong := test.gaps(t, "status <> 'filled' and movement_id in (select id from movements)"); wrong != 0 {
		t.Errorf("%d movements are stored but their gaps aren't marked as filled", wrong)
	}
}

func TestMovementsAreLostWithoutGapTracking(t *testing.T) {
	test := newPipelineTest(t)
	test.run(t, test.store, pipeline.Config{Workers: 4, BatchSize: 5000, QueueSize: 8, IgnoreGaps: true})

	test.load(t, outOfOrder)
	test.waitUntil(t, "the newest movement is stored", func() bool { return test.checkpoint(t) == test.newestID(t) })

	if test.isCopied(t) {
		t.Error("nothing was lost, so the out-of-order test would pass without gap tracking")
	}
}

func TestRolledBackMovementsAreAbandonedWithoutStoppingTheReader(t *testing.T) {
	test := newPipelineTest(t)
	test.run(t, test.store, pipeline.Config{Workers: 4, BatchSize: 5000, QueueSize: 8, GapTimeout: 2 * time.Second})

	test.load(t, outOfOrder)
	test.waitUntil(t, "every movement is stored", func() bool { return test.isCopied(t) })
	test.waitUntil(t, "every gap is settled", func() bool {
		return test.checkpoint(t) == test.newestID(t) && test.gaps(t, "status = 'open'") == 0
	})

	missing := test.newestID(t) - test.count(t, "stock_movements")
	if abandoned := test.gaps(t, "status = 'abandoned'"); missing == 0 || abandoned != missing {
		t.Errorf("%d gaps were abandoned, want one for each of the %d IDs that rolled back", abandoned, missing)
	}

	test.load(t, loadgen.Options{Rate: 200, Duration: time.Second, Writers: 1})
	test.waitUntil(t, "later movements are stored", func() bool { return test.isCopied(t) })
	test.assertCopied(t)
}

func TestAnOpenGapSurvivesACrash(t *testing.T) {
	test := newPipelineTest(t)
	test.addMovement(t)

	late, err := test.admin.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer late.Rollback()
	insert := "insert into " + test.database + ".stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 1, 9, 'receipt', 1, now())"
	if _, err := late.ExecContext(t.Context(), insert); err != nil {
		t.Fatal(err)
	}
	test.exec(t, insert)

	process := test.start(t)
	test.waitUntil(t, "the checkpoint has passed the open transaction", func() bool { return test.checkpoint(t) == 3 })
	process.kill(t)
	if open := test.gaps(t, "status = 'open' and movement_id = 2"); open != 1 {
		t.Fatal("the gap wasn't saved before the checkpoint passed it")
	}

	if err := late.Commit(); err != nil {
		t.Fatal(err)
	}
	process = test.start(t)
	test.waitUntil(t, "the late movement is stored", func() bool { return test.isCopied(t) })
	process.stop(t)

	test.assertCopied(t)
	if filled := test.gaps(t, "status = 'filled' and movement_id = 2"); filled != 1 {
		t.Error("the gap isn't marked as filled")
	}
}

func (p *pipelineTest) gaps(t *testing.T, where string) int {
	t.Helper()

	return p.stored(t, "pipeline_gaps where "+where)
}

func (p *pipelineTest) checkpoint(t *testing.T) int {
	t.Helper()

	var id int
	if err := p.store.QueryRowContext(t.Context(), "select coalesce(max(last_movement_id), 0) from pipeline_checkpoint").Scan(&id); err != nil {
		t.Fatal(err)
	}

	return id
}

func (p *pipelineTest) newestID(t *testing.T) int {
	t.Helper()

	var id int
	p.scan(t, &id, "select max(id) from "+p.database+".stock_movements")

	return id
}
