package feature_test

import (
	"strings"
	"testing"
	"time"

	"app/loadgen"
	"app/pipeline"
)

func TestReconcileFindsAndRepairsPlantedErrors(t *testing.T) {
	test := newPipelineTest(t)
	test.loadLedger(t, 1000)
	process := test.start(t)
	test.waitUntil(t, "every movement is stored", func() bool {
		return test.isCopied(t) && test.checkpoint(t) == test.newestID(t)
	})
	process.stop(t)
	test.reconcile(t).assertClean(t)

	for name, planted := range map[string]struct{ statement, message string }{
		"a missing movement":  {"delete from movements where id = (select min(id) from movements)", "is missing"},
		"an altered movement": {"update movements set quantity = quantity * 2 where id = (select max(id) from movements)", "is stored with different values"},
		"an altered time":     {"update movements set created_at = created_at - interval '1 hour' where id = (select min(id) from movements)", "is stored with different values"},
		"an extra movement": {"insert into movements (id, product_id, warehouse_id, quantity, type, created_at) values (-1, 1, 1, 5, 'receipt', now()), " +
			"((select min(movement_id) from pipeline_gaps), 1, 1, 5, 'receipt', now())", "is stored but isn't in the ledger"},
		"a wrong stock position":   {"update stock_positions set on_hand = on_hand + 1 where (product_id, warehouse_id) = (select product_id, warehouse_id from stock_positions limit 1)", "but its movements add up to"},
		"a missing stock position": {"delete from stock_positions where product_id = (select min(product_id) from stock_positions)", "but its movements add up to"},
		"a stray stock position":   {"insert into stock_positions (product_id, warehouse_id, on_hand) values (999999, 1, 3)", "but its movements add up to"},
		"a wrong minute":           {"update minute_totals set units_out = units_out + 1", "doesn't match its movements"},
		"a missing minute":         {"delete from minute_totals", "doesn't match its movements"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := test.store.ExecContext(t.Context(), planted.statement); err != nil {
				t.Fatal(err)
			}

			found := test.reconcile(t)
			if found.succeeded || !strings.Contains(found.output, planted.message) {
				t.Errorf("reconcile didn't report the error:\n%s", found.output)
			}

			test.reconcile(t, "--fix").assertClean(t)
			test.reconcile(t).assertClean(t)
			test.assertCopied(t)
		})
	}
}

func TestReconcileRepairsAMovementThatCommitsAfterItsGapIsAbandoned(t *testing.T) {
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

	test.run(t, test.store, pipeline.Config{Workers: 1, BatchSize: 100, QueueSize: 1, GapTimeout: time.Second})
	test.waitUntil(t, "the gap is abandoned", func() bool { return test.gaps(t, "status = 'abandoned'") == 1 })
	if err := late.Commit(); err != nil {
		t.Fatal(err)
	}

	if found := test.reconcile(t); found.succeeded || !strings.Contains(found.output, "Movement 2 is missing") {
		t.Errorf("reconcile didn't report the late movement:\n%s", found.output)
	}
	test.reconcile(t, "--fix").assertClean(t)
	test.assertCopied(t)
	if test.gaps(t, "status = 'filled'") != 1 {
		t.Error("the gap isn't marked as filled")
	}
}

func TestReconcileReportsNoFalseDifferencesWhileThePipelineRuns(t *testing.T) {
	test := newPipelineTest(t)
	test.run(t, test.store, pipeline.Config{Workers: 4, BatchSize: 5000, QueueSize: 8})

	loaded := make(chan struct{})
	go func() {
		defer close(loaded)
		_, err := loadgen.Run(t.Context(), test.admin, test.database, outOfOrder, &strings.Builder{})
		if err != nil {
			t.Errorf("loading: %v", err)
		}
	}()
	for running := true; running; {
		select {
		case <-loaded:
			running = false
		default:
		}
		test.reconcile(t).assertClean(t)
		test.reconcile(t, "--fix").assertClean(t)
	}

	test.waitUntil(t, "every movement is stored", func() bool { return test.isCopied(t) })
	test.assertCopied(t)
}

func TestReconcileCountsWhatItDoesNotCompare(t *testing.T) {
	test := newPipelineTest(t)
	test.addMovement(t)
	test.exec(t, "alter table "+test.database+".stock_movements drop check stock_movements_type_check")
	test.exec(t, "insert into "+test.database+".stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 1, 7, 'gift', 1, now())")
	process := test.start(t)
	test.waitUntil(t, "both rows are handled", func() bool { return test.checkpoint(t) == 2 })
	process.stop(t)
	test.exec(t, "insert into "+test.database+".stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 1, 1, 'receipt', 1, now())")

	result := test.reconcile(t)
	result.assertClean(t)
	for _, want := range []string{"1 invalid movements are set aside", "1 newer movements are waiting"} {
		if !strings.Contains(result.output, want) {
			t.Errorf("reconcile didn't say %q:\n%s", want, result.output)
		}
	}
}

func TestADeadlockedBatchIsCountedOnce(t *testing.T) {
	test := newPipelineTest(t)
	test.addMovement(t)
	test.exec(t, "insert into "+test.database+".warehouses (code, name) values ('B', 'B')")
	if _, err := test.store.ExecContext(t.Context(), "insert into stock_positions (product_id, warehouse_id, on_hand) values (1, 1, 0), (1, 2, 0)"); err != nil {
		t.Fatal(err)
	}
	test.exec(t, "insert into "+test.database+".stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 2, 4, 'receipt', 1, now())")

	// Hold the second position. The batch locks the first one, waits for the
	// second, and then this transaction asks for the first...
	other, err := test.store.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback()
	touch := "update stock_positions set on_hand = on_hand where warehouse_id = "
	if _, err := other.ExecContext(t.Context(), touch+"2"); err != nil {
		t.Fatal(err)
	}
	test.run(t, test.store, pipeline.Config{Workers: 1, BatchSize: 100, QueueSize: 1})
	test.waitUntil(t, "the batch waits for the second position", test.blocked)
	if _, err := other.ExecContext(t.Context(), touch+"1"); err != nil {
		t.Fatalf("PostgreSQL ended the other transaction instead of the batch: %v", err)
	}
	if err := other.Commit(); err != nil {
		t.Fatal(err)
	}

	test.waitUntil(t, "the batch is stored", func() bool { return test.isCopied(t) })
	test.assertCopied(t)
	var deadlocks int
	if err := test.store.QueryRowContext(t.Context(), "select deadlocks from pg_stat_database where datname = current_database()").Scan(&deadlocks); err != nil {
		t.Fatal(err)
	}
	if deadlocks == 0 {
		t.Error("there was no deadlock, so this run proved nothing")
	}
}

func TestReconcileSetsAsideAStoredMovementThatIsInvalidInTheLedger(t *testing.T) {
	test := newPipelineTest(t)
	test.addMovement(t)
	process := test.start(t)
	test.waitUntil(t, "the movement is handled", func() bool { return test.checkpoint(t) == 1 })
	process.stop(t)
	test.exec(t, "alter table "+test.database+".stock_movements drop check stock_movements_type_check")
	test.exec(t, "update "+test.database+".stock_movements set type = 'gift'")

	if found := test.reconcile(t); found.succeeded {
		t.Errorf("reconcile missed the invalid movement:\n%s", found.output)
	}
	test.reconcile(t, "--fix").assertClean(t)

	var stored, rejected, positions int
	if err := test.store.QueryRowContext(t.Context(),
		"select (select count(*) from movements), (select count(*) from rejected_movements), (select count(*) from stock_positions)").
		Scan(&stored, &rejected, &positions); err != nil {
		t.Fatal(err)
	}
	if stored != 0 || rejected != 1 || positions != 0 {
		t.Errorf("there are %d stored movements, %d rejected and %d positions, want 0, 1 and 0", stored, rejected, positions)
	}
}

type reconciled struct {
	output    string
	succeeded bool
}

func (p *pipelineTest) reconcile(t *testing.T, flags ...string) reconciled {
	t.Helper()

	output, err := p.command(t, append([]string{"pipeline:reconcile"}, flags...)...).CombinedOutput()

	return reconciled{output: string(output), succeeded: err == nil}
}

func (r reconciled) assertClean(t *testing.T) {
	t.Helper()

	if !r.succeeded || !strings.Contains(r.output, "0 differences.") {
		t.Errorf("reconcile found differences:\n%s", r.output)
	}
}
