package feature_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/event"

	"app/events"
	"app/loadgen"
	"app/pipeline"
	"app/tests"
)

func TestUpdatesAreAnnouncedAtMostOncePerSecondAfterTheirRowsAreStored(t *testing.T) {
	test := newPipelineTest(t)

	var mu sync.Mutex
	var published []time.Time
	var stored int
	test.run(t, test.store, pipeline.Config{Workers: 4, BatchSize: 50, QueueSize: 8, Publish: func(ctx context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		published = append(published, time.Now())

		return test.store.QueryRowContext(ctx, "select count(*) from movements").Scan(&stored)
	}})
	test.load(t, loadgen.Options{Rate: 1000, Duration: 3 * time.Second, Writers: 10})
	test.waitUntil(t, "every movement is announced", func() bool {
		mu.Lock()
		defer mu.Unlock()

		return stored == test.count(t, "stock_movements")
	})

	mu.Lock()
	defer mu.Unlock()
	if len(published) < 3 {
		t.Errorf("there were %d updates in over 3 seconds", len(published))
	}
	// A late tick makes the next one look early, so compare across several...
	if took, least := published[len(published)-1].Sub(published[0]), time.Duration(len(published)-1)*time.Second; took < least-250*time.Millisecond {
		t.Errorf("%d updates were announced in %s", len(published), took)
	}

	var rate, delay int64
	if err := test.store.QueryRowContext(t.Context(), "select rows_per_second, delay_ms from pipeline_health").Scan(&rate, &delay); err != nil {
		t.Fatal(err)
	}
	if rate < 100 || rate > 3000 || delay < 0 || delay > 5000 {
		t.Errorf("the pipeline reported %d rows per second and a delay of %d ms", rate, delay)
	}
}

func TestAnIdlePipelineStillReportsAndAFailedUpdateStopsNothing(t *testing.T) {
	test := newPipelineTest(t)

	attempts := make(chan struct{}, 100)
	test.run(t, test.store, pipeline.Config{Workers: 1, BatchSize: 50, QueueSize: 1, Publish: func(context.Context) error {
		attempts <- struct{}{}

		return errors.New("Reverb is down")
	}})
	for range 2 {
		select {
		case <-attempts:
		case <-time.After(8 * time.Second):
			t.Fatal("an idle pipeline stopped reporting")
		}
	}

	test.addMovement(t)
	test.waitUntil(t, "the movement is stored", func() bool { return test.isCopied(t) })
}

func TestThePipelineCopiesProductsAndWarehouses(t *testing.T) {
	test := newPipelineTest(t)
	test.addMovement(t)
	if _, err := test.store.ExecContext(t.Context(),
		"insert into products (id, sku, name, reorder_point) values (1, 'OLD', 'Old name', 99), (7, 'GONE', 'Deleted in Suki', 1)"); err != nil {
		t.Fatal(err)
	}

	test.run(t, test.store, pipeline.Config{Workers: 1, BatchSize: 50, QueueSize: 1})
	test.waitUntil(t, "the warehouse is copied", func() bool { return test.stored(t, "warehouses") == 1 })

	want := append(readLines(t, test.admin, "select concat_ws('|', id, sku, name, reorder_point) from "+test.database+".products"), "7|GONE|Deleted in Suki|1")
	slices.Sort(want)
	if got := readLines(t, test.store, "select concat_ws('|', id, sku, name, reorder_point) from products"); !slices.Equal(got, want) {
		t.Errorf("the products are %q, want %q", got, want)
	}
	if got, want := readLines(t, test.store, "select concat_ws('|', id, name) from warehouses"), readLines(t, test.admin, "select concat_ws('|', id, name) from "+test.database+".warehouses"); !slices.Equal(got, want) {
		t.Errorf("the warehouses are %q, want %q", got, want)
	}
}

func TestAnUpdateIsBroadcastOnThePrivateChannelWithoutAnyData(t *testing.T) {
	client := tests.New(t)
	broadcasts := broadcasttest.New(client)

	if err := event.Dispatch(client.Context(), events.PipelineUpdated{}); err != nil {
		t.Fatal(err)
	}
	broadcasts.AssertBroadcasted(func(_ events.PipelineUpdated, b broadcasttest.Broadcast) bool {
		return len(b.Channels) == 1 && b.Channels[0] == broadcast.Private("dashboard") && len(b.Payload()) == 0
	})
}
