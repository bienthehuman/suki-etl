package events

import "go.laravel.com/broadcast"

// PipelineUpdated tells open dashboards that PostgreSQL has newer data. It
// carries none itself, so pages always read it from PostgreSQL.
type PipelineUpdated struct{}

func (PipelineUpdated) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private("dashboard")}
}

// BroadcastNow skips the job queue, which would delay updates and need a worker.
func (PipelineUpdated) BroadcastNow() bool { return true }
