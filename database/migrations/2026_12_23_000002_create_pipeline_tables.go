package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPipelineTables(ctx context.Context) error {
	if err := schema.Create(ctx, "pipeline_checkpoint", func(table *schema.Blueprint) {
		table.String("source").Primary()
		table.BigInteger("last_movement_id")
		table.TimestampTZ("updated_at").UseCurrent()
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "pipeline_gaps", func(table *schema.Blueprint) {
		table.BigInteger("movement_id").Primary()
		table.TimestampTZ("first_seen_at").UseCurrent()
		table.Enum("status", "open", "filled", "abandoned").Default("open").Index()
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "rejected_movements", func(table *schema.Blueprint) {
		table.BigInteger("movement_id").Primary()
		table.JSONB("raw")
		table.Text("reason")
		table.TimestampTZ("rejected_at").UseCurrent()
	})
}
