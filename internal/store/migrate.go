package store

import (
	"context"
	"fmt"
	"io/fs"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store/migrations"
)

const (
	baselineMigration = "001_schema.sql"
	migrationLock     = "tank:migrations"

	schemaSQL   = "CREATE SCHEMA IF NOT EXISTS ops"
	versionsSQL = "CREATE TABLE IF NOT EXISTS ops.schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"
	adoptSQL    = "SELECT EXISTS (SELECT 1 FROM ops.schema_migrations) AND NOT EXISTS " +
		"(SELECT 1 FROM ops.schema_migrations WHERE version=$1) AS adopt"
	recordSQL = "INSERT INTO ops.schema_migrations(version) VALUES ($1)"
)

func (s *Store) Migrate(ctx context.Context) error { return s.migrateTo(ctx, "") }

func (s *Store) migrateTo(ctx context.Context, target string) error {
	if inside(ctx, s) {
		return fault.Wrap(fault.RuntimeError, ErrStoreInTx, "Migrations require their own connection outside an application transaction")
	}
	if err := s.opened(); err != nil {
		return err
	}
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return translate(ctx, err)
	}
	defer conn.Release()
	defer s.unlockMigrations(ctx, conn.Conn())
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", LockID(migrationLock)); err != nil {
		return translate(ctx, err)
	}
	return s.applyMigrations(ctx, conn.Conn(), names, target)
}

func (s *Store) unlockMigrations(ctx context.Context, conn *pgx.Conn) {
	safe, cancel := critical(ctx)
	defer cancel()
	var held bool
	err := conn.QueryRow(safe, "SELECT pg_advisory_unlock($1)", LockID(migrationLock)).Scan(&held)
	if err != nil {
		_ = conn.Close(safe)
	}
}

func (s *Store) applyMigrations(ctx context.Context, conn *pgx.Conn, names []string, target string) error {
	if err := s.onConn(ctx, conn, adoptBaseline); err != nil {
		return err
	}
	for _, name := range names {
		if target != "" && name > target {
			break
		}
		if err := s.onConn(ctx, conn, func(ctx context.Context, tx pgx.Tx) error { return applyMigration(ctx, tx, name) }); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return s.onConn(ctx, conn, applyGrants)
}

func (s *Store) onConn(ctx context.Context, conn *pgx.Conn, run func(ctx context.Context, tx pgx.Tx) error) error {
	step, err := s.begin(ctx, conn)
	if err != nil {
		return err
	}
	return step.settle(ctx, func() error { return translate(ctx, run(ctx, step.tx)) })
}

func adoptBaseline(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, schemaSQL); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, versionsSQL); err != nil {
		return err
	}
	var adopt bool
	if err := tx.QueryRow(ctx, adoptSQL, baselineMigration).Scan(&adopt); err != nil || !adopt {
		return err
	}
	_, err := tx.Exec(ctx, recordSQL, baselineMigration)
	return err
}

func applyMigration(ctx context.Context, tx pgx.Tx, name string) error {
	var applied bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM ops.schema_migrations WHERE version=$1)", name).Scan(&applied)
	if err != nil || applied {
		return err
	}
	script, err := migrations.Files.ReadFile(name)
	if err != nil {
		return err
	}
	if err := runScript(ctx, tx, string(script)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, recordSQL, name)
	return err
}

func runScript(ctx context.Context, tx pgx.Tx, script string) error {
	_, err := tx.Conn().PgConn().Exec(ctx, script).ReadAll()
	return err
}

func applyGrants(ctx context.Context, tx pgx.Tx) error {
	return runScript(ctx, tx, migrations.AgentGrants)
}

func (s *Store) ApplyGrants(ctx context.Context) error {
	return s.InTx(ctx, func(ctx context.Context, tx Tx) error {
		return translate(ctx, applyGrants(ctx, tx.Pgx()))
	})
}
