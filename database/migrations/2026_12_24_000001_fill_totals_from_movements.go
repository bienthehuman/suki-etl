package migrations

import (
	"context"

	"go.laravel.com/db"
)

// Earlier versions stored movements without counting them.
func fillTotalsFromMovements(ctx context.Context) error {
	if _, err := db.Exec(ctx, `insert into stock_positions (product_id, warehouse_id, on_hand)
		select product_id, warehouse_id, sum(quantity) from movements group by product_id, warehouse_id`); err != nil {
		return err
	}

	_, err := db.Exec(ctx, `insert into minute_totals (warehouse_id, minute, type, movement_count, units_in, units_out)
		select warehouse_id, date_trunc('minute', created_at), type, count(*),
			coalesce(sum(quantity) filter (where quantity > 0), 0), coalesce(-sum(quantity) filter (where quantity < 0), 0)
		from movements group by 1, 2, 3`)

	return err
}
