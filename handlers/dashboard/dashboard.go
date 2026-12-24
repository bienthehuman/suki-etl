package dashboard

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/events"
	"app/models"
)

type filters struct {
	Warehouse int64 `json:"warehouse"`
}

type warehouse struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func Show(r *web.Request) *web.Response {
	filter, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}

	// The pipeline already sends at most one update per second, so waiting a
	// full second again in the browser would only add delay...
	const throttle = 500 * time.Millisecond

	return inertia.Render("Dashboard", inertia.Props{
		"user":      r.User[models.User]().Name,
		"warehouse": filter.Warehouse,
		"warehouses": inertia.Lazy(func(ctx context.Context) ([]warehouse, error) {
			return db.Select[warehouse](ctx, "select id, name from warehouses order by name, id")
		}),
		"stock": inertia.Lazy(func(ctx context.Context) (stock, error) {
			return readStock(ctx, filter.Warehouse)
		}).Live(events.PipelineUpdated{}).Throttle(throttle),
		"health": inertia.Lazy(readHealth).Live(events.PipelineUpdated{}).Throttle(throttle),
		// This one reads every movement of the last hour, so it runs less often...
		"topProducts": inertia.Lazy(func(ctx context.Context) ([]topProduct, error) {
			return readTopProducts(ctx, filter.Warehouse)
		}).Live(events.PipelineUpdated{}).Throttle(5 * time.Second),
	})
}
