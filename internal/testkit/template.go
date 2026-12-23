package testkit

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/migrations"
	"github.com/freQuensy23-coder/Tank/internal/testutil"
)

const (
	templatePrefix = testPrefix + "_template_"
	templateMarker = "tank-go-test-template:v1:"
	templateLock   = 7310465022811904
	liveDatabase   = "tank"
)

func cloneTemplate(ctx context.Context, admin *pgx.Conn, raw, name string) error {
	fingerprint, err := templateFingerprint()
	if err != nil {
		return err
	}
	template := templatePrefix + fingerprint[:16]
	marker := templateMarker + fingerprint
	clone := func() error {
		_, err := admin.Exec(ctx, "CREATE DATABASE "+quoted(name)+" TEMPLATE "+quoted(template))
		return err
	}
	cloned := false
	err = underSharedLock(ctx, admin, func() error {
		ready, err := templateReady(ctx, admin, template, marker)
		if err != nil || !ready {
			return err
		}
		cloned = true
		return clone()
	})
	if err != nil || cloned {
		return err
	}
	return underLock(ctx, admin, func() error {
		ready, err := templateReady(ctx, admin, template, marker)
		if err != nil {
			return err
		}
		if !ready {
			if err := buildTemplate(ctx, admin, raw, template, marker); err != nil {
				return fmt.Errorf("build the schema template: %w", err)
			}
		}
		return clone()
	})
}

func templateReady(ctx context.Context, admin *pgx.Conn, template, marker string) (bool, error) {
	var ready bool
	err := admin.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1 AND NOT datallowconn AND shobj_description(oid,'pg_database')=$2)",
		template, marker).Scan(&ready)
	return ready, err
}

func buildTemplate(ctx context.Context, admin *pgx.Conn, raw, template, marker string) error {
	if err := dropTemplates(ctx, admin); err != nil {
		return err
	}
	if err := ensureAgentRole(ctx, admin); err != nil {
		return err
	}
	target, err := databaseURL(raw, template, "", "")
	if err != nil {
		return err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted(template)); err != nil {
		return err
	}
	if err := migrateTemplate(ctx, target); err != nil {
		return errors.Join(err, dropTemplate(admin, template))
	}
	for _, statement := range []string{
		"COMMENT ON DATABASE " + quoted(template) + " IS '" + marker + "'",
		"ALTER DATABASE " + quoted(template) + " ALLOW_CONNECTIONS false",
	} {
		if _, err := admin.Exec(ctx, statement); err != nil {
			return errors.Join(err, dropTemplate(admin, template))
		}
	}
	return nil
}

func dropTemplates(ctx context.Context, admin *pgx.Conn) error {
	rows, err := admin.Query(ctx, "SELECT datname FROM pg_database WHERE starts_with(datname::text, $1) ORDER BY datname", templatePrefix)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := dropTemplate(admin, name); err != nil {
			return err
		}
	}
	return nil
}

func dropTemplate(admin *pgx.Conn, name string) error {
	ctx, cancel := cleanupContext()
	defer cancel()
	_, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted(name)+" WITH (FORCE)")
	return err
}

func migrateTemplate(ctx context.Context, target string) error {
	opened, err := store.Open(ctx, store.Config{URL: target, MinConn: 1, MaxConn: 4, Clock: clock.System{}, Log: quiet()})
	if err != nil {
		return err
	}
	defer opened.Close()
	if err := opened.Migrate(ctx); err != nil {
		return err
	}
	var applied []string
	if err := opened.Pool().QueryRow(ctx, "SELECT array_agg(version) FROM ops.schema_migrations").Scan(&applied); err != nil {
		return err
	}
	expected, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		return err
	}
	slices.Sort(applied)
	slices.Sort(expected)
	if !slices.Equal(applied, expected) {
		return fmt.Errorf("applied migrations %v differ from the files %v", applied, expected)
	}
	return nil
}

func ensureAgentRole(ctx context.Context, admin *pgx.Conn) error {
	var live, exists bool
	err := admin.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1), EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$2)",
		liveDatabase, agentRole).Scan(&live, &exists)
	if err != nil {
		return err
	}
	if live {
		return fmt.Errorf("the server holds the database %s; tests change the role %s only on a dedicated test server", liveDatabase, agentRole)
	}
	if !exists {
		if _, err := admin.Exec(ctx, "CREATE ROLE "+agentRole+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE"); err != nil {
			return err
		}
	}
	_, err = admin.Exec(ctx, "ALTER ROLE "+agentRole+" SET default_transaction_read_only = on")
	return err
}

func underLock(ctx context.Context, admin *pgx.Conn, body func() error) error {
	return locked(ctx, admin, "pg_advisory_lock", "pg_advisory_unlock", body)
}

func underSharedLock(ctx context.Context, admin *pgx.Conn, body func() error) error {
	return locked(ctx, admin, "pg_advisory_lock_shared", "pg_advisory_unlock_shared", body)
}

func locked(ctx context.Context, admin *pgx.Conn, lock, unlock string, body func() error) error {
	if _, err := admin.Exec(ctx, "SELECT "+lock+"($1::bigint)", int64(templateLock)); err != nil {
		return err
	}
	bodyErr := body()
	release, cancel := cleanupContext()
	defer cancel()
	_, err := admin.Exec(release, "SELECT "+unlock+"($1::bigint)", int64(templateLock))
	return errors.Join(bodyErr, err)
}

func templateFingerprint() (string, error) {
	digest := sha256.New()
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		return "", err
	}
	slices.Sort(names)
	for _, name := range names {
		data, err := migrations.Files.ReadFile(name)
		if err != nil {
			return "", err
		}
		addPart(digest, name, data)
	}
	addPart(digest, "agent_grants.sql", []byte(migrations.AgentGrants))
	runners, err := filepath.Glob(filepath.Join(testutil.Root(), "internal", "store", "migrate*.go"))
	if err != nil {
		return "", err
	}
	for _, path := range runners {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		addPart(digest, filepath.Base(path), data)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func addPart(digest hash.Hash, name string, data []byte) {
	size := binary.BigEndian.AppendUint64(nil, uint64(len(name)))
	size = binary.BigEndian.AppendUint64(size, uint64(len(data)))
	digest.Write(size)
	digest.Write([]byte(name))
	digest.Write(data)
}
