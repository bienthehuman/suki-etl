package pipeline

import (
	"testing"
	"time"
)

func TestTotalsAreAddedUpPerPositionAndMinute(t *testing.T) {
	at := time.Date(2026, 12, 23, 8, 30, 10, 0, time.UTC)
	manila := time.FixedZone("Asia/Manila", 8*60*60)
	counted := countMovements([]movement{
		{ProductID: 1, WarehouseID: 1, Qty: 10, Type: "adjustment", CreatedAt: new(at)},
		{ProductID: 1, WarehouseID: 1, Qty: -4, Type: "adjustment", CreatedAt: new(at.Add(49 * time.Second).In(manila))},
		{ProductID: 1, WarehouseID: 2, Qty: 5, Type: "receipt", CreatedAt: new(at)},
		{ProductID: 1, WarehouseID: 1, Qty: 1, Type: "adjustment", CreatedAt: new(at.Add(50 * time.Second))},
	})

	if got := counted.positions[position{1, 1}]; got != 7 {
		t.Errorf("the first position is %d, want 7", got)
	}
	if got := counted.positions[position{1, 2}]; got != 5 {
		t.Errorf("the second position is %d, want 5", got)
	}

	start := at.Truncate(time.Minute)
	if got, want := counted.minutes[minute{1, start, "adjustment"}], (units{count: 2, in: 10, out: 4}); got != want {
		t.Errorf("the first minute is %+v, want %+v", got, want)
	}
	if got, want := counted.minutes[minute{1, start.Add(time.Minute), "adjustment"}], (units{count: 1, in: 1}); got != want {
		t.Errorf("the next minute is %+v, want %+v", got, want)
	}
}
