package feature_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"math"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"app/loadgen"
)

func TestTheGeneratorHoldsItsRateAndLogsEveryCommit(t *testing.T) {
	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()

	started := time.Now()
	// Finishing the transactions that are held open adds a little to every
	// run, so the run is long enough for that not to hide the rate...
	result, commits := test.load(t, loadgen.Options{
		Rate:          400,
		Duration:      10 * time.Second,
		Writers:       20,
		RollbackShare: 0.1,
		DelayShare:    0.1,
		MinDelay:      50 * time.Millisecond,
		MaxDelay:      100 * time.Millisecond,
	})

	if math.Abs(result.Rate()-400) > 20 {
		t.Errorf("the generator held %.0f movements per second, want 400 within 5%%", result.Rate())
	}
	if result.RolledBack == 0 {
		t.Error("no movement was rolled back")
	}

	stored := test.count(t, "stock_movements")
	if stored != result.Committed || stored != len(commits) {
		t.Errorf("%d movements are stored, %d reported and %d logged, want the same", stored, result.Committed, len(commits))
	}

	var newest int64
	outOfOrder := false
	seen := map[int64]bool{}
	for _, commit := range commits {
		if seen[commit.id] {
			t.Errorf("movement %d is logged twice", commit.id)
		}
		seen[commit.id] = true
		outOfOrder = outOfOrder || commit.id < newest
		newest = max(newest, commit.id)

		if commit.at < started.UnixMilli() || commit.at > time.Now().UnixMilli() {
			t.Errorf("movement %d is logged at %d, outside the run", commit.id, commit.at)
		}
	}
	if !outOfOrder {
		t.Error("every movement committed in the order of its ID")
	}

	for id := range seen {
		var found int
		test.scan(t, &found, "select count(*) from "+test.database+".stock_movements where id = ?", id)
		if found != 1 {
			t.Fatalf("movement %d is logged but not stored", id)
		}
	}
}

func TestStoppingTheGeneratorKeepsItsLogComplete(t *testing.T) {
	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	var out bytes.Buffer
	result, err := loadgen.Run(ctx, test.admin, test.database, loadgen.Options{Rate: 400, Duration: time.Minute, Writers: 5}, &out)
	if err == nil {
		t.Error("a stopped run reported no error")
	}

	stored := test.count(t, "stock_movements")
	if logged := len(readCommits(t, &out)); stored == 0 || stored != logged || stored != result.Committed {
		t.Errorf("%d movements are stored, %d logged and %d reported, want the same", stored, logged, result.Committed)
	}
}

func TestTheGeneratorRefusesADatabaseThatIsNotATestLedger(t *testing.T) {
	t.Run("Suki's own tables", func(t *testing.T) {
		test := newLedgerTest(t)
		test.exec(t, "create database "+test.database)
		test.exec(t, "create table "+test.database+".stock_movements (id int primary key)")

		test.refuseLoad(t)
	})

	t.Run("a test ledger that also holds other tables", func(t *testing.T) {
		test := newLedgerTest(t)
		test.client.Command("ledger:create").AssertSuccessful()
		test.exec(t, "create table "+test.database+".orders (id int primary key)")

		test.refuseLoad(t)
	})

	t.Run("a missing database", func(t *testing.T) {
		newLedgerTest(t).client.Command("ledger:load --duration=1s").
			AssertFailed().
			AssertErrorOutputContains("isn't a test ledger")
	})
}

func TestTheLoadCommandFailsWhenItMissesItsRate(t *testing.T) {
	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()

	test.client.Command("ledger:load --rate=1000000 --duration=1s --writers=2 --log=" + filepath.Join(t.TempDir(), "load.csv")).
		AssertFailed().
		AssertErrorOutputContains("missed its target")
}

type loggedCommit struct {
	id, at int64
}

func (l *ledgerTest) load(t *testing.T, options loadgen.Options) (loadgen.Result, []loggedCommit) {
	t.Helper()

	var out bytes.Buffer
	result, err := loadgen.Run(t.Context(), l.admin, l.database, options, &out)
	if err != nil {
		t.Fatal(err)
	}

	return result, readCommits(t, &out)
}

func (l *ledgerTest) refuseLoad(t *testing.T) {
	t.Helper()

	l.client.Command("ledger:load --duration=1s").
		AssertFailed().
		AssertErrorOutputContains("isn't a test ledger")

	if rows := l.count(t, "stock_movements"); rows != 0 {
		t.Errorf("the refused database has %d movements, want 0", rows)
	}
}

func readCommits(t *testing.T, log *bytes.Buffer) []loggedCommit {
	t.Helper()

	lines, err := csv.NewReader(log).ReadAll()
	if err != nil {
		t.Fatal(err)
	}

	commits := make([]loggedCommit, 0, len(lines))
	for _, line := range lines[1:] {
		id, idErr := strconv.ParseInt(line[0], 10, 64)
		at, atErr := strconv.ParseInt(line[1], 10, 64)
		if idErr != nil || atErr != nil {
			t.Fatalf("the commit log has the line %v", line)
		}
		commits = append(commits, loggedCommit{id, at})
	}

	return commits
}
