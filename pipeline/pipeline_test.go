package pipeline

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestOnlyDeadlocksAreRetriedAtOnceAndAtMostThreeTimes(t *testing.T) {
	for name, test := range map[string]struct {
		failures []error
		attempts int
		succeeds bool
	}{
		"one deadlock":     {[]error{&pgconn.PgError{Code: "40P01"}}, 2, true},
		"endless deadlock": {[]error{&pgconn.PgError{Code: "40P01"}, &pgconn.PgError{Code: "40P01"}, &pgconn.PgError{Code: "40P01"}, &pgconn.PgError{Code: "40P01"}, nil}, 4, false},
		"another failure":  {[]error{errors.New("connection lost")}, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			attempts := 0
			err := retryDeadlocks(t.Context(), func() error {
				attempts++
				if attempts > len(test.failures) {
					return nil
				}

				return test.failures[attempts-1]
			})
			if attempts != test.attempts || (err == nil) != test.succeeds {
				t.Errorf("it took %d attempts and returned %v, want %d attempts", attempts, err, test.attempts)
			}
		})
	}
}
