package commands

import (
	"context"
	"flag"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/event"

	"app/events"
	"app/pipeline"
)

// RunPipeline copies Suki's movements into PostgreSQL until it's stopped.
type RunPipeline struct {
	workers, batch, queue int
}

func (*RunPipeline) Name() string { return "pipeline:run" }
func (*RunPipeline) Description() string {
	return "Copy movements from Suki's ledger into PostgreSQL until stopped"
}
func (*RunPipeline) LongRunning() bool { return true }

func (r *RunPipeline) Flags(flags *flag.FlagSet) {
	flags.IntVar(&r.workers, "workers", 4, "Save batches with this many parallel `workers`")
	flags.IntVar(&r.batch, "batch", 5000, "Read at most this many `movements` at a time")
	flags.IntVar(&r.queue, "queue", 8, "Hold at most this many `batches` waiting for a worker")
}

func (r *RunPipeline) Run(ctx context.Context, c *console.Console) error {
	reader, err := sukiLogin(ctx)
	if err != nil {
		return err
	}

	p, err := pipeline.New(pipeline.Config{
		Source:          db.From(db.Connection(ctx, "suki")).Pool(),
		SourceName:      reader.database,
		Store:           db.From(ctx).Pool(),
		Workers:         r.workers,
		BatchSize:       r.batch,
		QueueSize:       r.queue,
		ShutdownTimeout: 10 * time.Second,
		GapTimeout:      5 * time.Minute,
		Publish: func(ctx context.Context) error {
			return event.Dispatch(ctx, events.PipelineUpdated{})
		},
	})
	if err != nil {
		return err
	}

	return p.Run(ctx)
}
