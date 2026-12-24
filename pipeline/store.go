package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

type store struct {
	db         *sql.DB
	sourceName string
}

func (s store) checkpoint(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, "select last_movement_id from pipeline_checkpoint where source = $1", s.sourceName).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}

	return id, err
}

func (s store) openGaps(ctx context.Context) (gaps, error) {
	rows, err := s.db.QueryContext(ctx, "select movement_id, first_seen_at from pipeline_gaps where status = 'open'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	open := gaps{}
	for rows.Next() {
		var g gap
		if err := rows.Scan(&g.id, &g.firstSeen); err != nil {
			return nil, err
		}
		open[g.id] = g.firstSeen
	}

	return open, rows.Err()
}

func (s store) saveHealth(ctx context.Context, rowsPerSecond int64, delay *time.Duration) error {
	var milliseconds *int64
	if delay != nil {
		milliseconds = new(delay.Milliseconds())
	}
	_, err := s.db.ExecContext(ctx,
		"insert into pipeline_health (source, rows_per_second, delay_ms) values ($1, $2, $3) "+
			"on conflict (source) do update set rows_per_second = excluded.rows_per_second, delay_ms = excluded.delay_ms, updated_at = now()",
		s.sourceName, rowsPerSecond, milliseconds)

	return err
}

// saveCheckpoint never moves the checkpoint back, whichever order workers
// call it in.
func (s store) saveCheckpoint(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx,
		"insert into pipeline_checkpoint (source, last_movement_id) values ($1, $2) "+
			"on conflict (source) do update set last_movement_id = excluded.last_movement_id, updated_at = now() "+
			"where pipeline_checkpoint.last_movement_id < excluded.last_movement_id",
		s.sourceName, id)

	return err
}

// save stores a batch and counts it in one transaction. Rows that an earlier
// attempt or run already stored are left alone and aren't counted, so saving a
// batch again changes nothing.
func (s store) save(ctx context.Context, b batch) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var valid movementColumns
	var rejected rejectedColumns
	for _, m := range b.movements {
		if reason := m.check(); reason != "" {
			if err := rejected.add(m, reason); err != nil {
				return err
			}

			continue
		}
		valid.add(m)
	}

	inserted, err := valid.insert(ctx, tx)
	if err != nil {
		return err
	}
	if err := countMovements(slices.DeleteFunc(slices.Clone(b.movements), func(m movement) bool {
		return !inserted[m.ID]
	})).add(ctx, tx); err != nil {
		return err
	}
	if err := rejected.insert(ctx, tx); err != nil {
		return err
	}

	// Another worker may settle a gap before the batch that opened it is
	// saved, so opening one never overwrites how it was settled...
	if err := saveGaps(ctx, tx, b.opened, "open", "nothing"); err != nil {
		return err
	}
	if err := saveGaps(ctx, tx, b.filled, "filled", "update set status = excluded.status"); err != nil {
		return err
	}
	if err := saveGaps(ctx, tx, b.abandoned, "abandoned", "update set status = excluded.status"); err != nil {
		return err
	}

	return tx.Commit()
}

func saveGaps(ctx context.Context, tx *sql.Tx, gaps []gap, status, onConflict string) error {
	if len(gaps) == 0 {
		return nil
	}

	ids, firstSeen := make([]int64, len(gaps)), make([]time.Time, len(gaps))
	for i, g := range gaps {
		ids[i], firstSeen[i] = g.id, g.firstSeen
	}
	_, err := tx.ExecContext(ctx,
		"insert into pipeline_gaps (movement_id, first_seen_at, status) "+
			"select id, first_seen_at, $3 from unnest($1::bigint[], $2::timestamptz[]) as gaps (id, first_seen_at) "+
			"on conflict (movement_id) do "+onConflict,
		ids, firstSeen, status)

	return err
}

// movementColumns holds movements by column, so one statement can insert them
// all however many there are.
type movementColumns struct {
	ids, products, warehouses []int64
	quantities                []int32
	types                     []string
	referenceTypes            []*string
	referenceIDs              []*int64
	createdAt                 []time.Time
}

func (c *movementColumns) add(m movement) {
	var reference *int64
	if m.ReferenceID != nil {
		reference = new(int64(*m.ReferenceID))
	}

	c.ids = append(c.ids, m.ID)
	c.products = append(c.products, int64(m.ProductID))
	c.warehouses = append(c.warehouses, int64(m.WarehouseID))
	c.quantities = append(c.quantities, m.Qty)
	c.types = append(c.types, m.Type)
	c.referenceTypes = append(c.referenceTypes, m.ReferenceType)
	c.referenceIDs = append(c.referenceIDs, reference)
	c.createdAt = append(c.createdAt, *m.CreatedAt)
}

// insert returns the IDs of the movements that weren't stored before.
func (c *movementColumns) insert(ctx context.Context, tx *sql.Tx) (map[int64]bool, error) {
	inserted := make(map[int64]bool, len(c.ids))
	if len(c.ids) == 0 {
		return inserted, nil
	}

	rows, err := tx.QueryContext(ctx,
		"insert into movements (id, product_id, warehouse_id, quantity, type, reference_type, reference_id, created_at) "+
			"select * from unnest($1::bigint[], $2::bigint[], $3::bigint[], $4::int[], $5::text[], $6::text[], $7::bigint[], $8::timestamptz[]) "+
			"on conflict (id) do nothing returning id",
		c.ids, c.products, c.warehouses, c.quantities, c.types, c.referenceTypes, c.referenceIDs, c.createdAt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		inserted[id] = true
	}

	return inserted, rows.Err()
}

type rejectedColumns struct {
	ids           []int64
	rows, reasons []string
}

func (c *rejectedColumns) add(m movement, reason string) error {
	raw, err := m.raw()
	if err != nil {
		return err
	}

	c.ids = append(c.ids, m.ID)
	c.rows = append(c.rows, raw)
	c.reasons = append(c.reasons, reason)

	return nil
}

func (c *rejectedColumns) insert(ctx context.Context, tx *sql.Tx) error {
	if len(c.ids) == 0 {
		return nil
	}

	_, err := tx.ExecContext(ctx,
		"insert into rejected_movements (movement_id, raw, reason) "+
			"select id, raw::jsonb, reason from unnest($1::bigint[], $2::text[], $3::text[]) as rejected (id, raw, reason) "+
			"on conflict (movement_id) do nothing",
		c.ids, c.rows, c.reasons)

	return err
}
