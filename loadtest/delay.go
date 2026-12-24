// Package loadtest works out how long movements took to arrive.
package loadtest

import (
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"
)

// Sample says how many movements had arrived at a moment.
type Sample struct {
	At    time.Time
	Count int
}

// Delays summarizes how long movements took from their commit to their arrival.
type Delays struct {
	Median, P95, Longest time.Duration
}

// Measure pairs commits with samples. The kth movement to be committed counts
// as arrived at the first sample that shows at least k movements, so a delay
// is never understated by the time between two samples. Both slices are sorted
// by time first.
func Measure(commits []time.Time, samples []Sample) (Delays, error) {
	if len(commits) == 0 {
		return Delays{}, fmt.Errorf("there are no commits to measure")
	}
	commits, samples = slices.Clone(commits), slices.Clone(samples)
	slices.SortFunc(commits, time.Time.Compare)
	slices.SortStableFunc(samples, func(a, b Sample) int { return a.At.Compare(b.At) })

	delays := make([]time.Duration, len(commits))
	next := 0
	for k, committed := range commits {
		for next < len(samples) && samples[next].Count < k+1 {
			next++
		}
		if next == len(samples) {
			return Delays{}, fmt.Errorf("only %d of %d movements arrived", k, len(commits))
		}
		// Clocks have milliseconds, so an arrival can look a moment early...
		delays[k] = max(0, samples[next].At.Sub(committed))
	}
	slices.Sort(delays)

	return Delays{
		Median:  percentile(delays, 50),
		P95:     percentile(delays, 95),
		Longest: delays[len(delays)-1],
	}, nil
}

// percentile returns the smallest delay that at least that share of the
// sorted delays don't pass.
func percentile(sorted []time.Duration, percent int) time.Duration {
	return sorted[(len(sorted)*percent+99)/100-1]
}

// ReadCommits reads the log that ledger:load writes.
func ReadCommits(log io.Reader) ([]time.Time, error) {
	var commits []time.Time
	err := readPairs(log, func(_, committedAt int64) {
		commits = append(commits, time.UnixMilli(committedAt))
	})

	return commits, err
}

// ReadSamples reads CSV lines with a Unix time in milliseconds and a count.
func ReadSamples(file io.Reader) ([]Sample, error) {
	var samples []Sample
	err := readPairs(file, func(at, count int64) {
		samples = append(samples, Sample{At: time.UnixMilli(at), Count: int(count)})
	})

	return samples, err
}

func readPairs(file io.Reader, add func(first, second int64)) error {
	lines := csv.NewReader(file)
	lines.FieldsPerRecord = 2
	lines.ReuseRecord = true
	if _, err := lines.Read(); err != nil {
		return fmt.Errorf("reading the header: %w", err)
	}

	for {
		line, err := lines.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		first, err := strconv.ParseInt(line[0], 10, 64)
		if err != nil {
			return err
		}
		second, err := strconv.ParseInt(line[1], 10, 64)
		if err != nil {
			return err
		}
		add(first, second)
	}
}
