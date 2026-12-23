package commands

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"app/ledger"
)

// CreateLedger builds the test copy of Suki's ledger that SUKI_DATABASE_URL names.
type CreateLedger struct{}

func (*CreateLedger) Name() string { return "ledger:create" }
func (*CreateLedger) Description() string {
	return "Create a test copy of Suki's stock ledger and its read-only login"
}

func (*CreateLedger) Run(ctx context.Context, c *console.Console) error {
	reader, err := ledgerReader(ctx)
	if err != nil {
		return err
	}

	admin := db.From(db.Connection(ctx, "ledger")).Pool()
	if err := ledger.Create(ctx, admin, reader.database, reader.user, reader.password); err != nil {
		return err
	}
	if err := ledger.CheckReadOnly(ctx, db.From(db.Connection(ctx, "suki")).Pool(), reader.database); err != nil {
		return fmt.Errorf("the test ledger exists, but its login isn't safe to use: %w", err)
	}

	c.Successf("The test ledger `%s` is ready, and `%s` can only read it.", reader.database, reader.user)

	return nil
}

type readerLogin struct {
	database, user, password string
}

// ledgerReader is sukiLogin for the commands that also need the test server.
func ledgerReader(ctx context.Context) (readerLogin, error) {
	if config.From(ctx).Database.Connections["ledger"].URL == "" {
		return readerLogin{}, errors.New("set LEDGER_ADMIN_URL first")
	}

	return sukiLogin(ctx)
}

// sukiLogin reads the ledger's database and login from SUKI_DATABASE_URL.
func sukiLogin(ctx context.Context) (readerLogin, error) {
	address := config.From(ctx).Database.Connections["suki"].URL
	if address == "" {
		return readerLogin{}, errors.New("set SUKI_DATABASE_URL first")
	}

	parsed, err := url.Parse(address)
	if err != nil {
		return readerLogin{}, errors.New("SUKI_DATABASE_URL isn't a valid URL")
	}
	password, _ := parsed.User.Password()

	return readerLogin{
		database: strings.TrimPrefix(parsed.Path, "/"),
		user:     parsed.User.Username(),
		password: password,
	}, nil
}
