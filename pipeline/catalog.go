package pipeline

import (
	"context"
	"database/sql"
	"time"
)

const catalogInterval = time.Minute

// refreshCatalog keeps the names, SKUs and reorder points up to date until ctx
// ends. Products and warehouses that Suki deletes are kept, because movements
// still refer to them.
func (p *Pipeline) refreshCatalog(ctx context.Context) {
	for ctx.Err() == nil {
		_ = retry(ctx, "Refreshing products and warehouses", func(ctx context.Context) error {
			return copyCatalog(ctx, p.config.Source, p.config.Store)
		})
		sleep(ctx, catalogInterval)
	}
}

func copyCatalog(ctx context.Context, source, store *sql.DB) error {
	var ids, reorderPoints []int64
	var skus, names []string
	if err := each(ctx, source, "select id, sku, name, reorder_point from products order by id", func(rows *sql.Rows) error {
		var id, reorderPoint int64
		var sku, name string
		err := rows.Scan(&id, &sku, &name, &reorderPoint)
		ids, skus, names, reorderPoints = append(ids, id), append(skus, sku), append(names, name), append(reorderPoints, reorderPoint)

		return err
	}); err != nil {
		return err
	}
	if _, err := store.ExecContext(ctx,
		"insert into products (id, sku, name, reorder_point) select * from unnest($1::bigint[], $2::text[], $3::text[], $4::int[]) "+
			"on conflict (id) do update set sku = excluded.sku, name = excluded.name, reorder_point = excluded.reorder_point "+
			"where (products.sku, products.name, products.reorder_point) is distinct from (excluded.sku, excluded.name, excluded.reorder_point)",
		ids, skus, names, reorderPoints); err != nil {
		return err
	}

	ids, names = nil, nil
	if err := each(ctx, source, "select id, name from warehouses order by id", func(rows *sql.Rows) error {
		var id int64
		var name string
		err := rows.Scan(&id, &name)
		ids, names = append(ids, id), append(names, name)

		return err
	}); err != nil {
		return err
	}
	_, err := store.ExecContext(ctx,
		"insert into warehouses (id, name) select * from unnest($1::bigint[], $2::text[]) "+
			"on conflict (id) do update set name = excluded.name where warehouses.name <> excluded.name",
		ids, names)

	return err
}

func each(ctx context.Context, db *sql.DB, query string, scan func(*sql.Rows) error) error {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}

	return rows.Err()
}
