package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// Movements can arrive before the 60-second refresh brings in their product or
// warehouse, so nothing here has a foreign key to those tables.
func createReportingTables(ctx context.Context) error {
	if err := schema.Create(ctx, "products", func(table *schema.Blueprint) {
		table.BigInteger("id").Primary()
		table.String("sku").Length(50)
		table.String("name")
		table.Integer("reorder_point")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "warehouses", func(table *schema.Blueprint) {
		table.BigInteger("id").Primary()
		table.String("name")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "movements", func(table *schema.Blueprint) {
		table.BigInteger("id").Primary()
		table.BigInteger("product_id")
		table.BigInteger("warehouse_id")
		table.Integer("quantity")
		table.String("type").Length(20)
		table.String("reference_type").Length(50).Nullable()
		table.BigInteger("reference_id").Nullable()
		table.TimestampTZ("created_at")
		table.TimestampTZ("stored_at").UseCurrent()
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "stock_positions", func(table *schema.Blueprint) {
		table.BigInteger("product_id")
		table.BigInteger("warehouse_id")
		table.BigInteger("on_hand")

		table.Primary("product_id", "warehouse_id")
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "minute_totals", func(table *schema.Blueprint) {
		table.BigInteger("warehouse_id")
		table.TimestampTZ("minute")
		table.String("type").Length(20)
		table.BigInteger("movement_count")
		table.BigInteger("units_in")
		table.BigInteger("units_out")

		table.Primary("warehouse_id", "minute", "type")
	})
}
