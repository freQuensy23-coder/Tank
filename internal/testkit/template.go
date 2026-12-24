package testkit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	templatePrefix = testPrefix + "_template_"
	templateMarker = "tank-go-test-template:v2:"
	templateLock   = 7310465022811904
	liveDatabase   = "tank"
)

func createDatabase(ctx context.Context, admin *pgx.Conn, raw, name string, loaded bool) error {
	script, err := store.MigrationScript(nil)
	if err != nil {
		return err
	}
	fingerprint := templateFingerprint(script)
	template := templatePrefix + fingerprint[:16]
	marker := templateMarker + fingerprint
	create := func() error {
		source := "template1"
		if loaded {
			source = template
		}
		statement := "CREATE DATABASE " + quoted(name) + " OWNER " + serviceRole + " TEMPLATE " + quoted(source)
		if _, err := admin.Exec(ctx, statement); err != nil {
			return err
		}
		return allowOwner(ctx, admin, name)
	}
	created := false
	err = underSharedLock(ctx, admin, func() error {
		ready, err := templateReady(ctx, admin, template, marker)
		if err != nil || !ready {
			return err
		}
		created = true
		return create()
	})
	if err != nil || created {
		return err
	}
	return underLock(ctx, admin, func() error {
		ready, err := templateReady(ctx, admin, template, marker)
		if err != nil {
			return err
		}
		if !ready {
			if err := buildTemplate(ctx, admin, raw, template, marker, script); err != nil {
				return fmt.Errorf("build the schema template: %w", err)
			}
		}
		return create()
	})
}

func allowOwner(ctx context.Context, admin *pgx.Conn, database string) error {
	_, err := admin.Exec(ctx, "GRANT CREATE ON DATABASE "+quoted(database)+" TO "+ownerRole)
	return err
}

func templateReady(ctx context.Context, admin *pgx.Conn, template, marker string) (bool, error) {
	var ready bool
	err := admin.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1 AND NOT datallowconn AND shobj_description(oid,'pg_database')=$2)",
		template, marker).Scan(&ready)
	return ready, err
}

func buildTemplate(ctx context.Context, admin *pgx.Conn, raw, template, marker, script string) error {
	if err := dropTemplates(ctx, admin); err != nil {
		return err
	}
	if err := prepareRoles(ctx, admin); err != nil {
		return err
	}
	target, err := databaseURL(raw, template, "", "")
	if err != nil {
		return err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted(template)+" OWNER "+serviceRole); err != nil {
		return err
	}
	for _, step := range []func() error{
		func() error { return allowOwner(ctx, admin, template) },
		func() error { return loadAsOwner(ctx, target, script) },
		func() error {
			_, err := admin.Exec(ctx, "COMMENT ON DATABASE "+quoted(template)+" IS '"+marker+"'")
			return err
		},
		func() error {
			_, err := admin.Exec(ctx, "ALTER DATABASE "+quoted(template)+" ALLOW_CONNECTIONS false")
			return err
		},
	} {
		if err := step(); err != nil {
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

func loadAsOwner(ctx context.Context, target, script string) error {
	conn, err := pgx.Connect(ctx, target)
	if err != nil {
		return err
	}
	defer closeAdmin(conn)
	_, err = conn.PgConn().Exec(ctx, "BEGIN; SET LOCAL ROLE "+ownerRole+";\n"+script+"\nCOMMIT;").ReadAll()
	return err
}

func prepareRoles(ctx context.Context, admin *pgx.Conn) error {
	var live bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1)", liveDatabase).Scan(&live); err != nil {
		return err
	}
	if live {
		return fmt.Errorf("the server holds the database %s; tests change the roles only on a dedicated test server", liveDatabase)
	}
	for _, role := range []string{ownerRole, serviceRole, agentRole, replayAgentRole} {
		if err := prepareRole(ctx, admin, role); err != nil {
			return err
		}
	}
	return nil
}

func prepareRole(ctx context.Context, admin *pgx.Conn, role string) error {
	var exists bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)", role).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" NOSUPERUSER NOCREATEDB NOCREATEROLE"); err != nil {
			return err
		}
	}
	if role == ownerRole {
		return nil
	}
	password := rolePassword(role, admin.Config().Password)
	if _, err := admin.Exec(ctx, "ALTER ROLE "+role+" LOGIN PASSWORD '"+password+"'"); err != nil {
		return err
	}
	if role == serviceRole {
		return nil
	}
	_, err := admin.Exec(ctx, "ALTER ROLE "+role+" SET default_transaction_read_only = on")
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

func templateFingerprint(script string) string {
	digest := sha256.Sum256([]byte(script))
	return hex.EncodeToString(digest[:])
}
