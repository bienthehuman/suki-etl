package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// The dashboard asks for the last hour and for today across all warehouses.
func indexRecentActivity(ctx context.Context) error {
	if err := schema.Alter(ctx, "movements", func(table *schema.Blueprint) {
		table.Index("created_at")
	}); err != nil {
		return err
	}

	return schema.Alter(ctx, "minute_totals", func(table *schema.Blueprint) {
		table.Index("minute")
	})
}
