package pipeline

import (
	"cmp"
	"context"
	"database/sql"
	"maps"
	"slices"
	"time"
)

type position struct {
	product, warehouse int64
}

type minute struct {
	warehouse int64
	at        time.Time
	kind      string
}

type units struct {
	count, in, out int64
}

// totals adds up the movements of one batch. They are written in a fixed
// order, so two workers can't each hold a row that the other is waiting for.
type totals struct {
	positions map[position]int64
	minutes   map[minute]units
}

func countMovements(movements []movement) totals {
	t := totals{positions: map[position]int64{}, minutes: map[minute]units{}}
	for _, m := range movements {
		qty, warehouse := int64(m.Qty), int64(m.WarehouseID)
		t.positions[position{int64(m.ProductID), warehouse}] += qty

		at := minute{warehouse, m.CreatedAt.UTC().Truncate(time.Minute), m.Type}
		sum := t.minutes[at]
		sum.count++
		if qty > 0 {
			sum.in += qty
		} else {
			sum.out -= qty
		}
		t.minutes[at] = sum
	}

	return t
}

func (t totals) add(ctx context.Context, tx *sql.Tx) error {
	if len(t.positions) == 0 {
		return nil
	}

	var products, warehouses, onHand []int64
	for _, at := range slices.SortedFunc(maps.Keys(t.positions), func(a, b position) int {
		return cmp.Or(cmp.Compare(a.product, b.product), cmp.Compare(a.warehouse, b.warehouse))
	}) {
		products, warehouses, onHand = append(products, at.product), append(warehouses, at.warehouse), append(onHand, t.positions[at])
	}
	if _, err := tx.ExecContext(ctx,
		"insert into stock_positions (product_id, warehouse_id, on_hand) "+
			"select * from unnest($1::bigint[], $2::bigint[], $3::bigint[]) "+
			"on conflict (product_id, warehouse_id) do update set on_hand = stock_positions.on_hand + excluded.on_hand",
		products, warehouses, onHand); err != nil {
		return err
	}

	var minuteWarehouses, counts, in, out []int64
	var minutes []time.Time
	var kinds []string
	for _, at := range slices.SortedFunc(maps.Keys(t.minutes), func(a, b minute) int {
		return cmp.Or(cmp.Compare(a.warehouse, b.warehouse), a.at.Compare(b.at), cmp.Compare(a.kind, b.kind))
	}) {
		sum := t.minutes[at]
		minuteWarehouses, minutes, kinds = append(minuteWarehouses, at.warehouse), append(minutes, at.at), append(kinds, at.kind)
		counts, in, out = append(counts, sum.count), append(in, sum.in), append(out, sum.out)
	}
	_, err := tx.ExecContext(ctx,
		"insert into minute_totals (warehouse_id, minute, type, movement_count, units_in, units_out) "+
			"select * from unnest($1::bigint[], $2::timestamptz[], $3::text[], $4::bigint[], $5::bigint[], $6::bigint[]) "+
			"on conflict (warehouse_id, minute, type) do update set "+
			"movement_count = minute_totals.movement_count + excluded.movement_count, "+
			"units_in = minute_totals.units_in + excluded.units_in, "+
			"units_out = minute_totals.units_out + excluded.units_out",
		minuteWarehouses, minutes, kinds, counts, in, out)

	return err
}
