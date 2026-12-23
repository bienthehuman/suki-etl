package pipeline

import (
	"slices"
	"testing"
	"time"
)

func TestSkippedIDsBecomeGapsOnce(t *testing.T) {
	open := gaps{}
	movements := []movement{{ID: 3}, {ID: 4}, {ID: 7}}

	var ids []int64
	for _, opened := range open.find(t.Context(), 1, movements, time.Now()) {
		ids = append(ids, opened.id)
	}
	if want := []int64{2, 5, 6}; !slices.Equal(ids, want) {
		t.Errorf("found the gaps %v, want %v", ids, want)
	}

	if again := open.find(t.Context(), 1, movements, time.Now()); len(again) != 0 {
		t.Errorf("reading the same rows opened %d gaps again", len(again))
	}
}

func TestAVeryLongHoleKeepsItsNewestIDs(t *testing.T) {
	opened := gaps{}.find(t.Context(), 0, []movement{{ID: 5_000_000}}, time.Now())

	if len(opened) != longestHole || opened[len(opened)-1].id != 4_999_999 {
		t.Errorf("found %d gaps up to %d, want %d up to 4999999", len(opened), opened[len(opened)-1].id, longestHole)
	}
}
