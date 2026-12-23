package feature_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/ledger"
	"app/tests"
)

const (
	tableAccessDenied    = 1142
	databaseAccessDenied = 1044
)

func TestTheReaderLoginCanReadTheLedger(t *testing.T) {
	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()
	test.addMovement(t)

	for _, table := range ledger.Tables {
		var rows int
		if err := test.reader.QueryRowContext(t.Context(), "select count(*) from "+table).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 1 {
			t.Errorf("the reader sees %d rows in %s, want 1", rows, table)
		}
	}
}

func TestTheReaderLoginCannotChangeTheLedger(t *testing.T) {
	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()
	test.addMovement(t)

	statements := map[string]uint16{
		"insert into products (sku, barcode, name, unit, base_price) values ('B', 'B', 'B', 'pc', 1)": tableAccessDenied,
		"update products set name = 'changed'":                                                        tableAccessDenied,
		"delete from products":                                                                        tableAccessDenied,
		"insert into warehouses (code, name) values ('B', 'B')":                                       tableAccessDenied,
		"update warehouses set name = 'changed'":                                                      tableAccessDenied,
		"delete from warehouses":                                                                      tableAccessDenied,
		"insert into stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 1, 1, 'receipt', 1, now())": tableAccessDenied,
		"update stock_movements set qty = 2": tableAccessDenied,
		"delete from stock_movements":        tableAccessDenied,
		"truncate table stock_movements":     tableAccessDenied,
		"drop table stock_movements":         tableAccessDenied,
		"create table notes (id int)":        tableAccessDenied,
		"drop database " + test.database:     databaseAccessDenied,
	}
	for statement, want := range statements {
		_, err := test.reader.ExecContext(t.Context(), statement)

		var refused *mysql.MySQLError
		if !errors.As(err, &refused) || refused.Number != want {
			t.Errorf("%s: got %v, want MySQL error %d", statement, err, want)
		}
	}
}

func TestCreatingTheLedgerAgainKeepsItsRows(t *testing.T) {
	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()
	test.addMovement(t)

	test.client.Command("ledger:create").AssertSuccessful()

	if rows := test.count(t, "stock_movements"); rows != 1 {
		t.Errorf("the ledger has %d movements, want 1", rows)
	}
}

func TestCreatingTheLedgerRefusesADatabaseItDidNotMake(t *testing.T) {
	test := newLedgerTest(t)
	test.exec(t, "create database "+test.database)
	test.exec(t, "create table "+test.database+".stock_movements (id int primary key)")

	test.client.Command("ledger:create").
		AssertFailed().
		AssertErrorOutputContains("isn't a test ledger")

	var tables, logins int
	test.scan(t, &tables, "select count(*) from information_schema.tables where table_schema = ?", test.database)
	test.scan(t, &logins, "select count(*) from mysql.user where user = ?", test.user)
	if tables != 1 || logins != 0 {
		t.Errorf("the refused database has %d tables and %d logins, want 1 and 0", tables, logins)
	}
}

func TestALoginThatCanDoMoreThanReadIsRefused(t *testing.T) {
	for name, grant := range map[string]string{
		"writes a table":       "grant insert on %d.stock_movements to '%u'@'%'",
		"reads another table":  "grant select on %d.agos_test_ledger to '%u'@'%'",
		"reads every table":    "grant select on %d.* to '%u'@'%'",
		"passes on its access": "grant select on %d.products to '%u'@'%' with grant option",
		"has a global right":   "grant process on *.* to '%u'@'%'",
	} {
		t.Run(name, func(t *testing.T) {
			test := newLedgerTest(t)
			test.client.Command("ledger:create").AssertSuccessful()
			test.exec(t, strings.NewReplacer("%d", test.database, "%u", test.user).Replace(grant))

			if err := ledger.CheckReadOnly(t.Context(), test.reader, test.database); err == nil {
				t.Error("the login passed the read-only check")
			}
			test.client.Command("ledger:create").AssertFailed().AssertErrorOutputContains("isn't safe to use")
		})
	}
}

func TestALoginThatCannotReadEveryTableIsRefused(t *testing.T) {
	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()
	test.exec(t, "revoke select on "+test.database+".warehouses from '"+test.user+"'@'%'")

	if err := ledger.CheckReadOnly(t.Context(), test.reader, test.database); err == nil {
		t.Error("the login passed the read-only check")
	}
}

type ledgerTest struct {
	client         *laraveltest.Client
	admin, reader  *sql.DB
	database, user string
}

// newLedgerTest points the application at a ledger of the test's own, which
// doesn't exist until the test creates it.
func newLedgerTest(t *testing.T) *ledgerTest {
	t.Helper()

	name := "agos_test_" + strings.ToLower(rand.Text()[:12])
	readerURL := *ledgerAdminURL(t)
	readerURL.User = url.UserPassword(name, `it's a "secret"\`)
	readerURL.Path = "/" + name

	client := tests.New(t, laraveltest.Env(map[string]string{"SUKI_DATABASE_URL": readerURL.String()}))
	test := &ledgerTest{
		client:   client,
		admin:    db.From(client.OnConnection("ledger").Context()).Pool(),
		reader:   db.From(client.OnConnection("suki").Context()).Pool(),
		database: name,
		user:     name,
	}
	t.Cleanup(func() {
		for _, statement := range []string{"drop database if exists " + name, "drop user if exists '" + name + "'@'%'"} {
			if _, err := test.admin.ExecContext(context.Background(), statement); err != nil {
				t.Errorf("cleaning up: %v", err)
			}
		}
	})

	return test
}

func ledgerAdminURL(t *testing.T) *url.URL {
	t.Helper()

	admin := config.From(tests.New(t).Context()).Database.Connections["ledger"].URL
	if admin == "" {
		t.Fatal("set LEDGER_ADMIN_URL to a MySQL 8.4 server for tests")
	}
	parsed, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}

	return parsed
}

func (l *ledgerTest) addMovement(t *testing.T) {
	t.Helper()

	l.exec(t, "insert into "+l.database+".products (sku, barcode, name, unit, base_price) values ('A', 'A', 'A', 'pc', 1)")
	l.exec(t, "insert into "+l.database+".warehouses (code, name) values ('A', 'A')")
	l.exec(t, "insert into "+l.database+".stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 1, 5, 'receipt', 1, now())")
}

func (l *ledgerTest) count(t *testing.T, table string) int {
	t.Helper()

	var rows int
	l.scan(t, &rows, "select count(*) from "+l.database+"."+table)

	return rows
}

func (l *ledgerTest) exec(t *testing.T, statement string) {
	t.Helper()

	if _, err := l.admin.ExecContext(t.Context(), statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func (l *ledgerTest) scan(t *testing.T, into *int, query string, args ...any) {
	t.Helper()

	if err := l.admin.QueryRowContext(t.Context(), query, args...).Scan(into); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}
