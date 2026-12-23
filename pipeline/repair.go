package pipeline

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"
)

const (
	countedPositions = "select product_id, warehouse_id, sum(quantity)::bigint as on_hand from movements group by product_id, warehouse_id"
	countedMinutes   = "select warehouse_id, date_trunc('minute', created_at) as minute, type, count(*) as movement_count, " +
		"coalesce(sum(quantity) filter (where quantity > 0), 0)::bigint as units_in, " +
		"coalesce(-sum(quantity) filter (where quantity < 0), 0)::bigint as units_out " +
		"from movements group by 1, 2, 3"
)

// wrongTotals describes the totals that don't match the stored movements.
// Movements and totals are saved together, so one statement sees both alike
// even while the pipeline runs.
func (s store) wrongTotals(ctx context.Context) ([]string, error) {
	var wrong []string

	rows, err := s.db.QueryContext(ctx, "select product_id, warehouse_id, coalesce(stored.on_hand, 0), coalesce(counted.on_hand, 0) "+
		"from stock_positions as stored full join ("+countedPositions+") as counted using (product_id, warehouse_id) "+
		"where stored.on_hand is distinct from counted.on_hand order by 1, 2")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var product, warehouse, stored, counted int64
		if err := rows.Scan(&product, &warehouse, &stored, &counted); err != nil {
			return nil, err
		}
		wrong = append(wrong, fmt.Sprintf("product %d in warehouse %d has %d on hand, but its movements add up to %d", product, warehouse, stored, counted))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, "select warehouse_id, minute, type "+
		"from minute_totals as stored full join ("+countedMinutes+") as counted using (warehouse_id, minute, type) "+
		"where (stored.movement_count, stored.units_in, stored.units_out) is distinct from (counted.movement_count, counted.units_in, counted.units_out) "+
		"order by 1, 2, 3")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var warehouse int64
		var at time.Time
		var kind string
		if err := rows.Scan(&warehouse, &at, &kind); err != nil {
			return nil, err
		}
		wrong = append(wrong, fmt.Sprintf("the %s total of warehouse %d for %s doesn't match its movements", kind, warehouse, at.UTC().Format("2006-01-02 15:04 UTC")))
	}

	return wrong, rows.Err()
}

// repair rewrites altered movements, removes extra ones, and corrects every
// total that no longer matches.
func (s store) repair(ctx context.Context, altered []movement, extra []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Workers write movements before totals. Taking the same lock first means
	// no batch is half counted, and neither side can deadlock...
	if _, err := tx.ExecContext(ctx, "lock table movements in share row exclusive mode"); err != nil {
		return err
	}

	remove := slices.Clone(extra)
	var replaced movementColumns
	var rejected rejectedColumns
	for _, m := range altered {
		remove = append(remove, m.ID)
		if reason := m.check(); reason != "" {
			if err := rejected.add(m, reason); err != nil {
				return err
			}

			continue
		}
		replaced.add(m)
	}
	if _, err := tx.ExecContext(ctx, "delete from movements where id = any($1::bigint[])", remove); err != nil {
		return err
	}
	if _, err := replaced.insert(ctx, tx); err != nil {
		return err
	}
	if err := rejected.insert(ctx, tx); err != nil {
		return err
	}

	for _, statement := range []string{
		"delete from stock_positions as p where not exists (select from movements as m where m.product_id = p.product_id and m.warehouse_id = p.warehouse_id)",
		"insert into stock_positions (product_id, warehouse_id, on_hand) " + countedPositions +
			" on conflict (product_id, warehouse_id) do update set on_hand = excluded.on_hand where stock_positions.on_hand <> excluded.on_hand",
		"delete from minute_totals as t where not exists (select from (" + countedMinutes + ") as m " +
			"where m.warehouse_id = t.warehouse_id and m.minute = t.minute and m.type = t.type)",
		"insert into minute_totals (warehouse_id, minute, type, movement_count, units_in, units_out) " + countedMinutes +
			" on conflict (warehouse_id, minute, type) do update set " +
			"movement_count = excluded.movement_count, units_in = excluded.units_in, units_out = excluded.units_out",
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// recovered tidies up after movements that were saved late: their gaps are
// filled, and rows that pass the checks now are no longer rejected.
func (s store) recovered(ctx context.Context, movements []movement) error {
	if _, err := s.db.ExecContext(ctx, "update pipeline_gaps set status = 'filled' where movement_id = any($1::bigint[])", idsOf(movements)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "delete from rejected_movements where movement_id = any($1::bigint[]) and movement_id in (select id from movements)", idsOf(movements))

	return err
}

func (s store) between(ctx context.Context, after, through int64) (map[int64]movement, map[int64]bool, error) {
	return s.stored(ctx, "> $1 and %[1]s <= $2", after, through)
}

func (s store) withIDs(ctx context.Context, ids []int64) (map[int64]movement, map[int64]bool, error) {
	return s.stored(ctx, "= any($1::bigint[])", ids)
}

// stored returns the movements and rejected IDs that match a condition on the
// movement's ID.
func (s store) stored(ctx context.Context, condition string, args ...any) (map[int64]movement, map[int64]bool, error) {
	where := func(column string) string {
		return fmt.Sprintf("%[1]s "+condition, column)
	}

	// One snapshot, so a movement can't be seen in neither table...
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, "select id, product_id, warehouse_id, quantity, type, reference_type, reference_id, created_at from movements where "+where("id"), args...)
	if err != nil {
		return nil, nil, err
	}
	movements, err := scanMovements(rows)
	if err != nil {
		return nil, nil, err
	}
	stored := make(map[int64]movement, len(movements))
	for _, m := range movements {
		stored[m.ID] = m
	}

	rows, err = tx.QueryContext(ctx, "select movement_id from rejected_movements where "+where("movement_id"), args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	rejected := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, nil, err
		}
		rejected[id] = true
	}

	return stored, rejected, rows.Err()
}
