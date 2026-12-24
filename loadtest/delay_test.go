package loadtest

import (
	"strings"
	"testing"
	"time"
)

func TestAMovementArrivesAtTheFirstSampleThatIncludesIt(t *testing.T) {
	at := func(milliseconds int64) time.Time { return time.UnixMilli(1_000_000 + milliseconds) }

	// Out of order, as parallel writers log them...
	commits := []time.Time{at(30), at(0), at(10), at(20)}
	samples := []Sample{{at(-5), 0}, {at(15), 1}, {at(100), 2}, {at(150), 2}, {at(520), 4}}

	got, err := Measure(commits, samples)
	if err != nil {
		t.Fatal(err)
	}
	// The delays are 15, 90, 500 and 490 ms.
	want := Delays{Median: 90 * time.Millisecond, P95: 500 * time.Millisecond, Longest: 500 * time.Millisecond}
	if got != want {
		t.Errorf("the delays are %+v, want %+v", got, want)
	}
}

func TestMovementsThatNeverArriveAreAnErrorAndNotAGoodResult(t *testing.T) {
	now := time.Now()

	_, err := Measure([]time.Time{now, now, now}, []Sample{{now.Add(time.Second), 2}})
	if err == nil || !strings.Contains(err.Error(), "only 2 of 3") {
		t.Errorf("the error is %v, want one that counts the missing movement", err)
	}
	if _, err := Measure(nil, nil); err == nil {
		t.Error("a run without commits passed")
	}
}

func TestLogsAreRead(t *testing.T) {
	commits, err := ReadCommits(strings.NewReader("movement_id,committed_at_ms\n7,1500\n9,1600\n"))
	if err != nil || len(commits) != 2 || commits[1].UnixMilli() != 1600 {
		t.Errorf("read %v with the error %v", commits, err)
	}
	samples, err := ReadSamples(strings.NewReader("at_ms,count\n1500,12\n"))
	if err != nil || len(samples) != 1 || samples[0].Count != 12 || samples[0].At.UnixMilli() != 1500 {
		t.Errorf("read %v with the error %v", samples, err)
	}
	if _, err := ReadCommits(strings.NewReader("")); err == nil {
		t.Error("an empty log passed")
	}
}
