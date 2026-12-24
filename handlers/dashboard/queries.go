package dashboard

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

const (
	chartMinutes  = 60
	lowStockShown = 20
)

// The Philippines has had no daylight saving time since 1990.
var manila = time.FixedZone("Asia/Manila", 8*60*60)

type stock struct {
	UnitsIn  int64 `json:"unitsIn"`
	UnitsOut int64 `json:"unitsOut"`
	// Minutes holds the last 60 minutes, oldest first, quiet ones included.
	Minutes       []minute     `json:"minutes"`
	LowStock      []lowProduct `json:"lowStock"`
	LowStockCount int64        `json:"lowStockCount"`
}

type minute struct {
	At        time.Time        `json:"at"`
	Movements map[string]int64 `json:"movements"`
}

type lowProduct struct {
	ID           int64  `json:"id"`
	SKU          string `json:"sku"`
	Name         string `json:"name"`
	OnHand       int64  `json:"onHand"`
	ReorderPoint int64  `json:"reorderPoint"`
	Total        int64  `json:"-"`
}

type topProduct struct {
	ID    int64  `json:"id"`
	SKU   string `json:"sku"`
	Name  string `json:"name"`
	Units int64  `json:"units"`
}

type health struct {
	RowsPerSecond *int64 `json:"rowsPerSecond"`
	DelayMS       *int64 `json:"delayMs"`
	OpenGaps      int64  `json:"openGaps"`
	Rejected      int64  `json:"rejected"`
	// SecondsSinceUpdate is null when the pipeline has never run. It is an age,
	// because the browser's clock may not agree with the server's.
	SecondsSinceUpdate *float64   `json:"secondsSinceUpdate"`
	LastMovementAt     *time.Time `json:"lastMovementAt"`
}

func readStock(ctx context.Context, warehouse int64) (stock, error) {
	now := date.Now(ctx)
	var read stock

	year, month, day := now.In(manila).Date()
	type units struct{ UnitsIn, UnitsOut int64 }
	today, err := db.SelectOne[units](ctx,
		"select coalesce(sum(units_in), 0)::bigint as units_in, coalesce(sum(units_out), 0)::bigint as units_out "+
			"from minute_totals where minute >= ? and (? = 0 or warehouse_id = ?)",
		time.Date(year, month, day, 0, 0, 0, 0, manila), warehouse, warehouse)
	if err != nil {
		return read, err
	}
	read.UnitsIn, read.UnitsOut = today.UnitsIn, today.UnitsOut

	if read.Minutes, err = readMinutes(ctx, now, warehouse); err != nil {
		return read, err
	}

	read.LowStock, err = db.Select[lowProduct](ctx,
		"select p.id, p.sku, p.name, sum(s.on_hand)::bigint as on_hand, p.reorder_point, count(*) over () as total "+
			"from stock_positions s join products p on p.id = s.product_id where (? = 0 or s.warehouse_id = ?) "+
			"group by p.id having sum(s.on_hand) <= p.reorder_point order by sum(s.on_hand) - p.reorder_point, p.name limit ?",
		warehouse, warehouse, lowStockShown)
	if len(read.LowStock) > 0 {
		read.LowStockCount = read.LowStock[0].Total
	}

	return read, err
}

func readMinutes(ctx context.Context, now time.Time, warehouse int64) ([]minute, error) {
	first := now.UTC().Truncate(time.Minute).Add(-(chartMinutes - 1) * time.Minute)
	minutes := make([]minute, chartMinutes)
	for i := range minutes {
		minutes[i] = minute{At: first.Add(time.Duration(i) * time.Minute), Movements: map[string]int64{}}
	}

	type total struct {
		Minute    time.Time
		Type      string
		Movements int64
	}
	totals, err := db.Select[total](ctx,
		"select minute, type, sum(movement_count)::bigint as movements from minute_totals "+
			"where minute >= ? and (? = 0 or warehouse_id = ?) group by minute, type",
		first, warehouse, warehouse)
	for _, t := range totals {
		// A clock that runs ahead in Suki can put movements after now...
		if i := int(t.Minute.Sub(first) / time.Minute); i < chartMinutes {
			minutes[i].Movements[t.Type] = t.Movements
		}
	}

	return minutes, err
}

func readTopProducts(ctx context.Context, warehouse int64) ([]topProduct, error) {
	return db.Select[topProduct](ctx,
		"select top.product_id as id, coalesce(p.sku, '') as sku, coalesce(p.name, 'Product ' || top.product_id) as name, top.units "+
			"from (select product_id, sum(abs(quantity::bigint))::bigint as units from movements "+
			"where created_at >= ? and (? = 0 or warehouse_id = ?) group by product_id order by units desc, product_id limit 10) as top "+
			"left join products p on p.id = top.product_id order by top.units desc, top.product_id",
		date.Now(ctx).Add(-time.Hour), warehouse, warehouse)
}

func readHealth(ctx context.Context) (health, error) {
	read, err := db.SelectOne[health](ctx,
		"select h.rows_per_second, h.delay_ms, "+
			"extract(epoch from clock_timestamp() - h.updated_at)::float8 as seconds_since_update, "+
			"(select count(*) from pipeline_gaps where status = 'open') as open_gaps, "+
			"(select count(*) from rejected_movements) as rejected, "+
			"(select created_at from movements order by id desc limit 1) as last_movement_at "+
			"from (select 1) as one left join lateral (select * from pipeline_health order by updated_at desc limit 1) as h on true")

	return read, err
}
