package feature_test

import (
	"fmt"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/tests"
)

func TestOnlySignedInUsersSeeTheDashboard(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	client.Get("/dashboard").AssertRedirect("/login")
	client.ActingAs(&user).Get("/dashboard").AssertOK().AssertInertia("Dashboard").AssertProp("user", user.Name)
}

func TestAUserSignsInAndOut(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	client.Get("/login").AssertOK().AssertInertia("Login")
	client.Post("/login", url.Values{"email": {user.Email}, "password": {"wrong"}}).AssertInvalid("email").AssertGuest()
	client.Post("/login", url.Values{"email": {user.Email}, "password": {"password"}}).
		AssertRedirect("/dashboard").AssertAuthenticatedAs(&user)
	client.Get("/login").AssertRedirect("/dashboard")
	client.Post("/logout", nil).AssertRedirect("/login").AssertGuest()
}

func TestASignedOutVisitorCannotJoinTheDashboardChannel(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"BROADCAST_CONNECTION": "reverb",
		"REVERB_APP_ID":        "agos",
		"REVERB_APP_KEY":       "key",
		"REVERB_APP_SECRET":    "secret",
	}))
	user := client.Create(factories.User)
	join := map[string]any{"channel_name": "private-dashboard", "socket_id": "123.456"}

	client.PostJSON("/broadcasting/auth", join).AssertForbidden()
	client.ActingAs(&user).PostJSON("/broadcasting/auth", join).AssertOK()
}

func TestTheDashboardTotalsStockForTodayInManila(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	client = client.ActingAs(&user)
	// 08:30 in Manila, so today began at 16:00 the day before in UTC...
	client.TravelTo(time.Date(2026, 12, 24, 0, 30, 20, 0, time.UTC))

	for _, statement := range []string{
		"insert into warehouses (id, name) values (1, 'Cebu'), (2, 'Davao')",
		"insert into products (id, sku, name, reorder_point) values (1, 'A', 'Rice', 10), (2, 'B', 'Salt', 5), (3, 'C', 'Soap', 5)",
		"insert into stock_positions (product_id, warehouse_id, on_hand) values (1, 1, 6), (1, 2, 5), (2, 1, 5), (3, 1, -2), (3, 2, 100)",
		"insert into minute_totals (warehouse_id, minute, type, movement_count, units_in, units_out) values " +
			"(1, '2026-12-23 15:59Z', 'receipt', 9, 900, 0), (1, '2026-12-23 16:00Z', 'receipt', 1, 10, 0), " +
			"(1, '2026-12-24 00:30Z', 'receipt', 2, 7, 0), (2, '2026-12-24 00:30Z', 'receipt', 1, 3, 0), " +
			"(1, '2026-12-23 23:31Z', 'shipment', 4, 0, 20), (1, '2026-12-23 23:30Z', 'shipment', 1, 0, 1)",
		"insert into movements (id, product_id, warehouse_id, quantity, type, created_at) values " +
			"(1, 1, 1, 50, 'receipt', '2026-12-23 23:20Z'), (2, 1, 1, 4, 'receipt', '2026-12-24 00:00Z'), " +
			"(3, 2, 1, -9, 'shipment', '2026-12-24 00:10Z'), (4, 9, 2, 6, 'receipt', '2026-12-24 00:20Z')",
	} {
		if _, err := db.Exec(client.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}

	page := client.Get("/dashboard").AssertOK().
		AssertProp("stock.unitsIn", 20).AssertProp("stock.unitsOut", 21).
		AssertPropCount("stock.minutes", 60).
		AssertProp("stock.minutes.0.at", "2026-12-23T23:31:00Z").
		AssertProp("stock.minutes.0.movements", map[string]int{"shipment": 4}).
		AssertProp("stock.minutes.1.movements", map[string]int{}).
		AssertProp("stock.minutes.59.movements", map[string]int{"receipt": 3}).
		AssertProp("stock.lowStockCount", 1).AssertProp("stock.lowStock.0.name", "Salt").
		AssertPropCount("topProducts", 3)
	for i, want := range []string{"Salt 9", "Product 9 6", "Rice 4"} {
		name := page.Prop[string](fmt.Sprintf("topProducts.%d.name", i))
		units := page.Prop[int](fmt.Sprintf("topProducts.%d.units", i))
		if got := fmt.Sprintf("%s %d", name, units); got != want {
			t.Errorf("top product %d is %q, want %q", i+1, got, want)
		}
	}

	client.Get("/dashboard?warehouse=1").AssertOK().
		AssertProp("warehouse", 1).AssertProp("stock.unitsIn", 17).
		AssertProp("stock.minutes.59.movements", map[string]int{"receipt": 2}).
		AssertProp("stock.lowStockCount", 3).AssertProp("stock.lowStock.0.name", "Soap").
		AssertPropCount("topProducts", 2)
}

func TestTheDashboardShowsThePipelinesHealth(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	client = client.ActingAs(&user)

	client.Get("/dashboard").AssertOK().AssertProp("health.secondsSinceUpdate", nil).AssertProp("health.lastMovementAt", nil)

	for _, statement := range []string{
		"insert into pipeline_health (source, rows_per_second, delay_ms, updated_at) values ('suki', 950, 420, now() - interval '1 hour')",
		"insert into pipeline_gaps (movement_id, status) values (1, 'open'), (2, 'filled'), (3, 'open'), (4, 'abandoned')",
		"insert into rejected_movements (movement_id, raw, reason) values (5, '{}', 'bad type')",
		"insert into movements (id, product_id, warehouse_id, quantity, type, created_at) values (6, 1, 1, 1, 'receipt', '2026-12-24 00:00Z')",
	} {
		if _, err := db.Exec(client.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}

	page := client.Get("/dashboard").AssertOK().
		AssertProp("health.rowsPerSecond", 950).AssertProp("health.delayMs", 420).
		AssertProp("health.openGaps", 2).AssertProp("health.rejected", 1).
		AssertProp("health.lastMovementAt", "2026-12-24T00:00:00Z")
	if age := page.Prop[float64]("health.secondsSinceUpdate"); age < 3600 || age > 3700 {
		t.Errorf("the last update was %v seconds ago, want an hour", age)
	}
}
