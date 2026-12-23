package loadgen

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"strings"
)

type catalog struct {
	products, warehouses []int64
}

type movement struct {
	product, warehouse    int64
	qty                   int
	kind                  string
	reason, referenceType *string
	referenceID           *int64
}

// kinds lists Suki's movement types, how often each is picked, and the source
// document Suki records for it. Receipts are the largest, so stock doesn't
// sink further below zero the longer a run lasts.
var kinds = []struct {
	name      string
	weight    int
	sign      int
	maxQty    int
	reference string
}{
	{"shipment", 50, -1, 20, "order"},
	{"receipt", 20, 1, 60, ""},
	{"transfer_out", 8, -1, 20, "stock_transfer"},
	{"transfer_in", 8, 1, 20, "stock_transfer"},
	{"adjustment", 6, 0, 20, ""},
	{"count", 5, 0, 20, ""},
	{"return", 3, 1, 20, "order_return"},
}

func seedCatalog(ctx context.Context, db *sql.DB, database string) (catalog, error) {
	rows := make([]string, products)
	for i := range rows {
		rows[i] = fmt.Sprintf("('LOAD-%04d', 'LOAD-%04d', 'Load test product %d', 'pc', 1000, 20)", i+1, i+1, i+1)
	}
	if _, err := db.ExecContext(ctx, "insert ignore into "+database+".products (sku, barcode, name, unit, base_price, reorder_point) values "+strings.Join(rows, ", ")); err != nil {
		return catalog{}, err
	}

	rows = make([]string, warehouses)
	for i := range rows {
		rows[i] = fmt.Sprintf("('LOAD-%d', 'Load test warehouse %d')", i+1, i+1)
	}
	if _, err := db.ExecContext(ctx, "insert ignore into "+database+".warehouses (code, name) values "+strings.Join(rows, ", ")); err != nil {
		return catalog{}, err
	}

	productIDs, err := ids(ctx, db, "select id from "+database+".products where sku like 'LOAD-%'")
	if err != nil {
		return catalog{}, err
	}
	warehouseIDs, err := ids(ctx, db, "select id from "+database+".warehouses where code like 'LOAD-%'")

	return catalog{products: productIDs, warehouses: warehouseIDs}, err
}

func ids(ctx context.Context, db *sql.DB, query string) ([]int64, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var found []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		found = append(found, id)
	}

	return found, rows.Err()
}

// randomTransaction returns the movements of one document, such as an order
// with several lines. Its lines share a type, a warehouse and a reference.
func (c catalog) randomTransaction() []movement {
	kind := kinds[0]
	for pick, i := rand.IntN(100), 0; i < len(kinds); i++ {
		if pick -= kinds[i].weight; pick < 0 {
			kind = kinds[i]

			break
		}
	}

	shared := movement{warehouse: c.warehouses[rand.IntN(len(c.warehouses))], kind: kind.name}
	if kind.reference == "" {
		shared.reason = new("Load test")
	} else {
		shared.referenceType = new(kind.reference)
		shared.referenceID = new(rand.Int64N(1_000_000) + 1)
	}

	movements := make([]movement, rand.IntN(maxLines)+1)
	for i := range movements {
		sign := kind.sign
		if sign == 0 {
			sign = rand.IntN(2)*2 - 1
		}

		movements[i] = shared
		movements[i].product = c.products[rand.IntN(len(c.products))]
		movements[i].qty = sign * (rand.IntN(kind.maxQty) + 1)
	}

	return movements
}
