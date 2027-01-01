package migrations_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/crypto"
	"github.com/useopendesk/opendesk/migrations"
)

// TestMailboxHistoryUpDown applies the schema of older email to a database of its own, takes it
// back and applies it again.
func TestMailboxHistoryUpDown(t *testing.T) {
	dsn := os.Getenv("OPENDESK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("OPENDESK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	name := "od_migrate_" + strings.ToLower(crypto.RandomString(8))
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, `DROP DATABASE `+pgx.Identifier{name}.Sanitize()+` WITH (FORCE)`); err != nil {
			t.Error(err)
		}
	}()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Scheme, u.Path = "pgx5", "/"+name
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", source, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	u.Scheme = "postgres"
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tables := func(want int) {
		t.Helper()
		var n int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name IN ('mailbox_history', 'mailbox_history_messages')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("%d tables, want %d", n, want)
		}
	}
	if err := m.Migrate(828); err != nil {
		t.Fatal(err)
	}
	tables(2)
	if err := m.Steps(-1); err != nil {
		t.Fatal(err)
	}
	tables(0)
	if err := m.Migrate(828); err != nil {
		t.Fatal(err)
	}
	tables(2)
}
