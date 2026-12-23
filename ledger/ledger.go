// Package ledger builds the test copy of Suki's stock ledger and checks that
// the login Agos reads a ledger with can't change it.
package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Tables are the only Suki tables Agos may read.
var Tables = []string{"products", "stock_movements", "warehouses"}

// marker is a table that only Create makes. It tells a test ledger apart from
// Suki's own database.
const marker = "agos_test_ledger"

var identifier = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// Create builds a test ledger in database, with a login that can only read it.
// It keeps the rows of a test ledger that already exists, and refuses a
// database that holds anything else.
func Create(ctx context.Context, admin *sql.DB, database, user, password string) error {
	if !identifier.MatchString(database) || !identifier.MatchString(user) {
		return fmt.Errorf("the database %q and login %q may only use letters, digits and underscores", database, user)
	}
	if password == "" {
		return errors.New("the read-only login needs a password")
	}

	if err := refuseAdmin(ctx, admin, user); err != nil {
		return err
	}
	if err := refuseForeignDatabase(ctx, admin, database); err != nil {
		return err
	}

	statements := []string{
		"create database if not exists %s character set utf8mb4 collate utf8mb4_unicode_ci",
		"create table if not exists %s." + marker + " (id int primary key)",
	}
	statements = append(statements, schema...)
	for _, statement := range statements {
		if _, err := admin.ExecContext(ctx, fmt.Sprintf(statement, database)); err != nil {
			return fmt.Errorf("creating the test ledger: %w", err)
		}
	}

	return createReader(ctx, admin, database, user, password)
}

// RequireTestLedger returns an error unless Create made database and it holds
// nothing else. Anything that writes to a ledger must call it first.
func RequireTestLedger(ctx context.Context, admin *sql.DB, database string) error {
	if !identifier.MatchString(database) {
		return fmt.Errorf("the database %q may only use letters, digits and underscores", database)
	}

	tables, marked, err := inspect(ctx, admin, database)
	if err != nil {
		return err
	}
	if !marked || tables != len(Tables)+1 {
		return fmt.Errorf("the database %q isn't a test ledger, so nothing was written: make one with ledger:create", database)
	}

	return nil
}

// CheckReadOnly returns an error unless the login behind reader can select
// from Tables in database and do nothing else.
func CheckReadOnly(ctx context.Context, reader *sql.DB, database string) error {
	rows, err := reader.QueryContext(ctx, "show grants")
	if err != nil {
		return fmt.Errorf("reading the login's privileges: %w", err)
	}
	defer rows.Close()

	missing := []string{"grant usage on *.*"}
	for _, table := range Tables {
		missing = append(missing, strings.ToLower(fmt.Sprintf("grant select on `%s`.`%s`", database, table)))
	}

	for rows.Next() {
		var grant string
		if err := rows.Scan(&grant); err != nil {
			return err
		}

		i := slices.Index(missing, privilege(grant))
		if i < 0 {
			return fmt.Errorf("the login must only be able to read %s, but it also has: %s", strings.Join(Tables, ", "), grant)
		}
		missing = slices.Delete(missing, i, i+1)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("the login is missing: %s", strings.Join(missing, "; "))
	}

	return nil
}

var grantee = regexp.MustCompile("(?i) to `[^`]*`@`[^`]*`$")

// privilege drops the login from the end of a grant. A suffix such as WITH
// GRANT OPTION stays, so it never matches an allowed privilege.
func privilege(grant string) string {
	return strings.ToLower(grantee.ReplaceAllString(grant, ""))
}

func refuseAdmin(ctx context.Context, admin *sql.DB, user string) error {
	var current string
	if err := admin.QueryRowContext(ctx, "select substring_index(current_user(), '@', 1)").Scan(&current); err != nil {
		return fmt.Errorf("connecting as the admin login: %w", err)
	}
	if strings.EqualFold(current, user) {
		return fmt.Errorf("the read-only login can't be the admin login %q", user)
	}

	return nil
}

func refuseForeignDatabase(ctx context.Context, admin *sql.DB, database string) error {
	tables, marked, err := inspect(ctx, admin, database)
	if err != nil {
		return err
	}
	if tables > 0 && !marked {
		return fmt.Errorf("the database %q already holds tables and isn't a test ledger, so nothing was changed", database)
	}

	return nil
}

func inspect(ctx context.Context, admin *sql.DB, database string) (tables int, marked bool, err error) {
	err = admin.QueryRowContext(ctx,
		"select count(*), count(case when table_name = ? then 1 end) > 0 from information_schema.tables where table_schema = ?",
		marker, database,
	).Scan(&tables, &marked)
	if err != nil {
		return 0, false, fmt.Errorf("looking for a test ledger: %w", err)
	}

	return tables, marked, nil
}

// createReader never alters a login that already exists: the caller finds out
// with CheckReadOnly whether that login is safe to use.
func createReader(ctx context.Context, admin *sql.DB, database, user, password string) error {
	quoted := strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(password)
	if _, err := admin.ExecContext(ctx, fmt.Sprintf("create user if not exists '%s'@'%%' identified by '%s'", user, quoted)); err != nil {
		// MySQL's error can quote the statement, which holds the password.
		return fmt.Errorf("MySQL refused to create the read-only login %q: check its password policy and the admin login's privileges", user)
	}

	for _, table := range Tables {
		if _, err := admin.ExecContext(ctx, fmt.Sprintf("grant select on %s.%s to '%s'@'%%'", database, table, user)); err != nil {
			return fmt.Errorf("granting select on %s: %w", table, err)
		}
	}

	return nil
}
