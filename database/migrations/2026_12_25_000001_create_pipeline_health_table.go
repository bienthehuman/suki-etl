package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPipelineHealthTable(ctx context.Context) error {
	return schema.Create(ctx, "pipeline_health", func(table *schema.Blueprint) {
		table.String("source").Primary()
		table.Integer("rows_per_second")
		table.BigInteger("delay_ms").Nullable()
		table.TimestampTZ("updated_at").UseCurrent()
	})
}
