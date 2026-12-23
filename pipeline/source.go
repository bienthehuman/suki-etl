package pipeline

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// columns are the ones Agos reads from stock_movements, in the order scan
// expects them.
var columns = []string{"id", "product_id", "warehouse_id", "qty", "type", "reference_type", "reference_id", "created_at"}

type source struct {
	db *sql.DB
}

// checkColumns fails when Suki has renamed or dropped a column Agos reads.
func (s source) checkColumns(ctx context.Context) error {
	for table, columns := range map[string][]string{
		"stock_movements": columns,
		"products":        {"id", "sku", "name", "reorder_point"},
		"warehouses":      {"id", "name"},
	} {
		missing := slices.Clone(columns)
		if err := each(ctx, s.db, "select column_name from information_schema.columns where table_schema = database() and table_name = '"+table+"'", func(rows *sql.Rows) error {
			var column string
			err := rows.Scan(&column)
			missing = slices.DeleteFunc(missing, func(name string) bool { return strings.EqualFold(name, column) })

			return err
		}); err != nil {
			return fmt.Errorf("reading the columns of %s: %w", table, err)
		}
		if len(missing) > 0 {
			return fmt.Errorf("Suki's %s table no longer has the columns Agos reads: %s", table, strings.Join(missing, ", "))
		}
	}

	return nil
}

func (s source) after(ctx context.Context, id int64, limit int) ([]movement, error) {
	return s.movements(ctx, "id > ? order by id limit ?", id, limit)
}

func (s source) withIDs(ctx context.Context, ids []int64) ([]movement, error) {
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.FormatInt(id, 10)
	}

	return s.movements(ctx, "id in ("+strings.Join(list, ", ")+") order by id")
}

func (s source) between(ctx context.Context, after, through int64, limit int) ([]movement, error) {
	return s.movements(ctx, "id > ? and id <= ? order by id limit ?", after, through, limit)
}

func (s source) countAfter(ctx context.Context, id int64) (count int64, err error) {
	err = s.db.QueryRowContext(ctx, "select count(*) from stock_movements where id > ?", id).Scan(&count)

	return count, err
}

func (s source) movements(ctx context.Context, where string, args ...any) ([]movement, error) {
	rows, err := s.db.QueryContext(ctx, "select "+strings.Join(columns, ", ")+" from stock_movements where "+where, args...)
	if err != nil {
		return nil, err
	}

	return scanMovements(rows)
}

func scanMovements(rows *sql.Rows) ([]movement, error) {
	defer rows.Close()

	var movements []movement
	for rows.Next() {
		var m movement
		if err := rows.Scan(&m.ID, &m.ProductID, &m.WarehouseID, &m.Qty, &m.Type, &m.ReferenceType, &m.ReferenceID, &m.CreatedAt); err != nil {
			return nil, err
		}
		movements = append(movements, m)
	}

	return movements, rows.Err()
}
