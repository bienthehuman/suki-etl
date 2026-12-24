package pipeline

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// movement is a ledger row as Suki stores it. Its types are wide enough to
// hold values that PostgreSQL's columns can't, so check can reject them.
type movement struct {
	ID            int64      `json:"id"`
	ProductID     uint64     `json:"product_id"`
	WarehouseID   uint64     `json:"warehouse_id"`
	Qty           int32      `json:"qty"`
	Type          string     `json:"type"`
	ReferenceType *string    `json:"reference_type"`
	ReferenceID   *uint64    `json:"reference_id"`
	CreatedAt     *time.Time `json:"created_at"`
}

var (
	incoming = []string{"receipt", "return", "transfer_in"}
	outgoing = []string{"shipment", "transfer_out"}
	either   = []string{"adjustment", "count"}
)

// check returns why the movement can't be counted, or an empty string.
func (m movement) check() string {
	isIncoming, isOutgoing := slices.Contains(incoming, m.Type), slices.Contains(outgoing, m.Type)

	switch {
	case !isIncoming && !isOutgoing && !slices.Contains(either, m.Type):
		return fmt.Sprintf("the type %q is unknown", m.Type)
	case m.Qty == 0:
		return "the quantity is zero"
	case isIncoming && m.Qty < 0:
		return fmt.Sprintf("a %s can't have a negative quantity", m.Type)
	case isOutgoing && m.Qty > 0:
		return fmt.Sprintf("a %s can't have a positive quantity", m.Type)
	case m.ProductID == 0 || m.ProductID > math.MaxInt64:
		return "the product ID is out of range"
	case m.WarehouseID == 0 || m.WarehouseID > math.MaxInt64:
		return "the warehouse ID is out of range"
	case m.ReferenceID != nil && *m.ReferenceID > math.MaxInt64:
		return "the reference ID is out of range"
	case m.ReferenceType != nil && !storable(*m.ReferenceType):
		return "the reference type holds characters PostgreSQL can't store"
	case m.CreatedAt == nil || m.CreatedAt.IsZero():
		return "the creation time is missing"
	}

	return ""
}

// equal reports whether two movements hold the same values.
func (m movement) equal(other movement) bool {
	return m.ID == other.ID && m.ProductID == other.ProductID && m.WarehouseID == other.WarehouseID &&
		m.Qty == other.Qty && m.Type == other.Type &&
		same(m.ReferenceType, other.ReferenceType) && same(m.ReferenceID, other.ReferenceID) &&
		m.CreatedAt != nil && other.CreatedAt != nil && m.CreatedAt.Equal(*other.CreatedAt)
}

func same[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}

func idsOf(movements []movement) []int64 {
	ids := make([]int64, len(movements))
	for i, m := range movements {
		ids[i] = m.ID
	}

	return ids
}

func storable(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// raw is the row as JSON. PostgreSQL's JSON can't hold a zero byte, so one is
// written out as text.
func (m movement) raw() (string, error) {
	m.Type = strings.ReplaceAll(m.Type, "\x00", `\0`)
	if m.ReferenceType != nil {
		m.ReferenceType = new(strings.ReplaceAll(*m.ReferenceType, "\x00", `\0`))
	}
	encoded, err := json.Marshal(m)

	return string(encoded), err
}
