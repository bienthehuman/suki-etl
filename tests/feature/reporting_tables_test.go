package feature_test

import (
	"testing"

	"go.laravel.com/db"

	"app/tests"
)

func TestReadingARowAgainNeverStoresItTwice(t *testing.T) {
	ctx := tests.New(t).Context()

	for name, statement := range map[string]string{
		"movements": "insert into movements (id, product_id, warehouse_id, quantity, type, created_at) " +
			"values (1, 1, 1, 5, 'receipt', now()) on conflict (id) do nothing",
		"stock_positions": "insert into stock_positions (product_id, warehouse_id, on_hand) " +
			"values (1, 1, 5) on conflict (product_id, warehouse_id) do nothing",
		"minute_totals": "insert into minute_totals (warehouse_id, minute, type, movement_count, units_in, units_out) " +
			"values (1, '2026-12-23 00:00Z', 'receipt', 1, 5, 0) on conflict (warehouse_id, minute, type) do nothing",
		"rejected_movements": "insert into rejected_movements (movement_id, raw, reason) " +
			"values (1, '{}', 'bad type') on conflict (movement_id) do nothing",
		"pipeline_gaps": "insert into pipeline_gaps (movement_id) values (1) on conflict (movement_id) do nothing",
		"pipeline_checkpoint": "insert into pipeline_checkpoint (source, last_movement_id) " +
			"values ('suki', 1) on conflict (source) do nothing",
	} {
		for range 2 {
			if _, err := db.Exec(ctx, statement); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}

		rows, err := db.Table(name).Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if rows != 1 {
			t.Errorf("%s has %d rows, want 1", name, rows)
		}
	}
}
