package compare

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	scratchPrefix = "tank_test_compare_"
	scratchDigits = 16
	testPrefix    = "tank_test"
	ownerRole     = "tank_owner"
	dropLimit     = 30 * time.Second
)

func Scratch(ctx context.Context, admin string) (databaseURL string, drop func() error, err error) {
	target, err := url.Parse(admin)
	if err != nil || !strings.HasPrefix(target.Scheme, "postgres") {
		return "", nil, fault.Value("The administrator URL is not a PostgreSQL URL")
	}
	if !strings.HasPrefix(strings.TrimPrefix(target.Path, "/"), testPrefix) {
		return "", nil, fault.Value("The administrator URL must name a dedicated tank_test* database")
	}
	name := scratchPrefix + record.SHA256Bytes([]byte(clock.SystemIDs{}.NewID("RPL")))[:scratchDigits]
	target.Path = "/" + name
	if err := execute(ctx, admin, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return "", nil, err
	}
	drop = func() error {
		limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), dropLimit)
		defer cancel()
		return execute(limited, admin, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	}
	script, err := store.MigrationScript(nil)
	if err == nil {
		err = execute(ctx, target.String(), "GRANT CREATE ON DATABASE "+pgx.Identifier{name}.Sanitize()+" TO "+ownerRole+
			"; BEGIN; SET LOCAL ROLE "+ownerRole+";\n"+script+"\nCOMMIT;")
	}
	if err != nil {
		return "", nil, errors.Join(err, drop())
	}
	return target.String(), drop, nil
}

func execute(ctx context.Context, databaseURL, script string) error {
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fault.Value("The scratch PostgreSQL server cannot be reached")
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	_, err = conn.PgConn().Exec(ctx, script).ReadAll()
	return err
}
