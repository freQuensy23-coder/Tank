package store

import (
	"context"
	"log/slog"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	core "github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	applicationName = "tank-capture"
	maxConnections  = 8
)

type Config struct {
	URL        string
	ClickHouse *clickhouse.Client
	Clock      clock.Clock
	Log        *slog.Logger
}

type Store struct {
	*core.Store
	ch    *clickhouse.Client
	clock clock.Clock
	log   *slog.Logger
	url   string
}

func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Clock == nil {
		cfg.Clock = clock.System{}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	target := named(cfg.URL)
	database, err := core.Open(ctx, core.Config{URL: target, MaxConn: maxConnections, Clock: cfg.Clock, Log: cfg.Log})
	if err != nil {
		return nil, err
	}
	if err := database.CheckVersion(ctx); err != nil {
		database.Close()
		return nil, err
	}
	return &Store{Store: database, ch: cfg.ClickHouse, clock: cfg.Clock, log: cfg.Log, url: target}, nil
}

func named(databaseURL string) string {
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil || config.RuntimeParams["application_name"] != "" {
		return databaseURL
	}
	target, err := url.Parse(databaseURL)
	if err != nil || !strings.HasPrefix(target.Scheme, "postgres") {
		return databaseURL + " application_name=" + applicationName
	}
	query := target.Query()
	query.Set("application_name", applicationName)
	target.RawQuery = query.Encode()
	return target.String()
}
