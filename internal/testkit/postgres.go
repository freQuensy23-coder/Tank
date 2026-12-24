package testkit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	postgresVariable = "TANK_TEST_DATABASE_URL"
	testPrefix       = "tank_test"
	ownerRole        = "tank_owner"
	serviceRole      = "tank"
	agentRole        = "tank_agent"
	replayAgentRole  = "tank_replay_agent"
)

func Postgres(t testing.TB) *store.Store {
	t.Helper()
	return openStore(t, PostgresURL(t))
}

func PostgresURL(t testing.TB) string {
	t.Helper()
	return roleURL(t, newDatabase(t, true), serviceRole)
}

func EmptyPostgresURL(t testing.TB) string {
	t.Helper()
	return serverURL(t, newDatabase(t, false), "", "")
}

func AdminURL(t testing.TB, s *store.Store) string {
	t.Helper()
	return serverURL(t, databaseOf(s), "", "")
}

func Admin(t testing.TB, s *store.Store) *pgx.Conn {
	t.Helper()
	admin := connectAdmin(Context(t), t, AdminURL(t, s))
	t.Cleanup(func() { closeAdmin(admin) })
	return admin
}

func AgentRoleURL(t testing.TB, s *store.Store) string {
	t.Helper()
	return roleURL(t, databaseOf(s), agentRole)
}

func ReplayAgentRoleURL(t testing.TB, s *store.Store) string {
	t.Helper()
	return roleURL(t, databaseOf(s), replayAgentRole)
}

func databaseOf(s *store.Store) string { return s.Pool().Config().ConnConfig.Database }

func roleURL(t testing.TB, database, role string) string {
	t.Helper()
	admin, err := pgx.ParseConfig(adminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	return serverURL(t, database, role, rolePassword(role, admin.Password))
}

func serverURL(t testing.TB, database, user, password string) string {
	t.Helper()
	target, err := databaseURL(adminURL(t), database, user, password)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func openStore(t testing.TB, databaseURL string) *store.Store {
	t.Helper()
	var opened *store.Store
	err := whenThereIsRoom(Context(t), func(ctx context.Context) (err error) {
		opened, err = store.Open(ctx, store.Config{
			URL:     databaseURL,
			MinConn: 1,
			MaxConn: 16,
			Clock:   clock.System{},
			Log:     quiet(),
		})
		return err
	})
	if err != nil {
		t.Fatalf("open the test store: %v", err)
	}
	t.Cleanup(opened.Close)
	return opened
}

func newDatabase(t testing.TB, loaded bool) string {
	t.Helper()
	raw := adminURL(t)
	name := testPrefix + "_" + uniqueHex()
	ctx := Context(t)
	admin := connectAdmin(ctx, t, raw)
	defer closeAdmin(admin)
	if err := waitForRoom(ctx, admin); err != nil {
		t.Fatalf("wait for free connections: %v", err)
	}
	t.Cleanup(func() { dropDatabase(t, raw, name) })
	if err := createDatabase(ctx, admin, raw, name, loaded); err != nil {
		t.Fatalf("create the test database %s: %v", name, err)
	}
	return name
}

func dropDatabase(t testing.TB, raw, name string) {
	ctx, cancel := cleanupContext()
	defer cancel()
	admin, err := connect(ctx, raw)
	if err != nil {
		t.Errorf("connect to drop the test database %s: %v", name, err)
		return
	}
	defer closeAdmin(admin)
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted(name)+" WITH (FORCE)"); err != nil {
		t.Errorf("drop the test database %s: %v", name, err)
	}
}

func adminURL(t testing.TB) string {
	t.Helper()
	raw := os.Getenv(postgresVariable)
	if err := checkPostgresURL(raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func checkPostgresURL(raw string) error {
	if raw == "" {
		return errors.New(postgresVariable + " is not set; load test.env before integration tests")
	}
	parsed, err := pgx.ParseConfig(raw)
	if err != nil {
		return errors.New(postgresVariable + " is not a valid PostgreSQL URL")
	}
	if !strings.HasPrefix(parsed.Database, testPrefix) {
		return fmt.Errorf("%s must name a dedicated tank_test_* database, not '%s'", postgresVariable, parsed.Database)
	}
	return nil
}

func connectAdmin(ctx context.Context, t testing.TB, raw string) *pgx.Conn {
	t.Helper()
	admin, err := connect(ctx, raw)
	if err != nil {
		t.Fatalf("connect to the PostgreSQL test server: %v", err)
	}
	return admin
}

func closeAdmin(admin *pgx.Conn) {
	ctx, cancel := cleanupContext()
	defer cancel()
	_ = admin.Close(ctx)
}

func databaseURL(raw, database, user, password string) (string, error) {
	if !strings.HasPrefix(raw, "postgres://") && !strings.HasPrefix(raw, "postgresql://") {
		result := raw + " dbname=" + database
		if user != "" {
			result += " user=" + user + " password=" + password
		}
		return result, nil
	}
	parts, err := url.Parse(raw)
	if err != nil {
		return "", errors.New(postgresVariable + " is not a valid PostgreSQL URL")
	}
	parts.Path, parts.RawPath = "/"+database, ""
	query := parts.Query()
	for _, name := range []string{"dbname", "database"} {
		query.Del(name)
	}
	if user != "" {
		parts.User = url.UserPassword(user, password)
		for _, name := range []string{"user", "password"} {
			query.Del(name)
		}
	}
	parts.RawQuery = query.Encode()
	return parts.String(), nil
}

func quoted(name string) string {
	return pgx.Identifier{name}.Sanitize()
}

func rolePassword(role, adminPassword string) string {
	sum := sha256.Sum256([]byte(role + "\x00" + adminPassword))
	return hex.EncodeToString(sum[:])
}

func uniqueHex() string {
	id := clock.SystemIDs{Clock: clock.System{}}.NewID("EVT")
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}
