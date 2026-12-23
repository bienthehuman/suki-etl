package pipeline

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestOnlyMovementsThatCanBeCountedPass(t *testing.T) {
	valid := movement{ID: 1, ProductID: 1, WarehouseID: 1, Qty: 5, Type: "receipt", CreatedAt: new(time.Now())}
	if reason := valid.check(); reason != "" {
		t.Errorf("a valid receipt was rejected: %s", reason)
	}
	for _, signed := range []struct {
		kind string
		qty  int32
	}{{"shipment", -1}, {"return", 1}, {"transfer_out", -1}, {"transfer_in", 1}, {"adjustment", -1}, {"adjustment", 1}, {"count", -1}, {"count", 1}} {
		m := valid
		m.Type, m.Qty = signed.kind, signed.qty
		if reason := m.check(); reason != "" {
			t.Errorf("a %s of %d was rejected: %s", signed.kind, signed.qty, reason)
		}
	}

	for name, spoil := range map[string]func(*movement){
		"unknown type":            func(m *movement) { m.Type = "gift" },
		"zero quantity":           func(m *movement) { m.Qty = 0 },
		"negative receipt":        func(m *movement) { m.Qty = -5 },
		"positive shipment":       func(m *movement) { m.Type = "shipment" },
		"huge product ID":         func(m *movement) { m.ProductID = math.MaxUint64 },
		"no warehouse":            func(m *movement) { m.WarehouseID = 0 },
		"huge reference ID":       func(m *movement) { m.ReferenceID = new(uint64(math.MaxUint64)) },
		"unstorable reference":    func(m *movement) { m.ReferenceType = new("or\x00der") },
		"missing creation time":   func(m *movement) { m.CreatedAt = nil },
		"zeroed-out date (MySQL)": func(m *movement) { m.CreatedAt = new(time.Time{}) },
	} {
		m := valid
		spoil(&m)
		if m.check() == "" {
			t.Errorf("%s: the movement passed", name)
		}
		if raw, err := m.raw(); err != nil || strings.Contains(raw, `\u0000`) {
			t.Errorf("%s: the raw row can't be stored: %s (%v)", name, raw, err)
		}
	}
}
