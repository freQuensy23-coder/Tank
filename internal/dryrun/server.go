package dryrun

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	liveDatabase   = "tank"
	serviceRole    = "tank"
	ownerRole      = "tank_owner"
	databasePrefix = "tank_dry_run_"
	databaseDigits = 16
	cleanupLimit   = time.Minute
)

type server struct {
	address  *url.URL
	ids      clock.IDGen
	template string
}

func openServer(ctx context.Context, address string, ids clock.IDGen) (*server, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return nil, fault.Value("--server-url is not a PostgreSQL URL")
	}
	s := &server{address: parsed, ids: ids}
	var live bool
	if err := s.work(ctx, "", func(admin *pgx.Conn) error {
		return admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", liveDatabase).Scan(&live)
	}); err != nil {
		return nil, err
	}
	if live {
		return nil, fault.Value("The server holds the database %s; a dry run needs a server for development", liveDatabase)
	}
	return s, s.prepare(ctx)
}

func (s *server) prepare(ctx context.Context) error {
	script, err := store.MigrationScript(nil)
	if err != nil {
		return err
	}
	name := s.name()
	if err := s.run(ctx, "CREATE DATABASE "+name+" OWNER "+ownerRole); err != nil {
		return err
	}
	s.template = name
	err = s.work(ctx, name, func(admin *pgx.Conn) error {
		_, err := admin.PgConn().Exec(ctx, "BEGIN; SET LOCAL ROLE "+ownerRole+";\n"+script+"\nCOMMIT;").ReadAll()
		return err
	})
	if err != nil {
		return errors.Join(err, s.close(ctx))
	}
	return nil
}

func (s *server) name() string {
	return databasePrefix + record.SHA256Bytes([]byte(s.ids.NewID("DRY")))[:databaseDigits]
}

func (s *server) url(database, role string) string {
	target := *s.address
	target.Path = "/" + database
	if role != "" {
		query := target.Query()
		query.Set("role", role)
		target.RawQuery = query.Encode()
	}
	return target.String()
}

func (s *server) work(ctx context.Context, database string, do func(admin *pgx.Conn) error) error {
	target := s.address.String()
	if database != "" {
		target = s.url(database, "")
	}
	admin, err := pgx.Connect(ctx, target)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close(context.WithoutCancel(ctx)) }()
	return do(admin)
}

func (s *server) run(ctx context.Context, statement string) error {
	return s.work(ctx, "", func(admin *pgx.Conn) error {
		_, err := admin.Exec(ctx, statement)
		return err
	})
}

func (s *server) create(ctx context.Context) (string, error) {
	name := s.name()
	return name, s.run(ctx, "CREATE DATABASE "+name+" OWNER "+ownerRole+" TEMPLATE "+s.template)
}

func (s *server) drop(ctx context.Context, name string) error {
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupLimit)
	defer cancel()
	return s.run(limited, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
}

func (s *server) close(ctx context.Context) error { return s.drop(ctx, s.template) }
