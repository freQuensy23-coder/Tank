package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
	"github.com/freQuensy23-coder/Tank/capture/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const (
	profileAddr = "127.0.0.1:6060"
	checkTime   = 4 * time.Second
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(healthcheck("/healthz"))
		case "readycheck":
			os.Exit(healthcheck("/readyz"))
		}
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("tank-capture stopped", "class", fault.KindOf(err), "at", capture.Site(err))
		explain(os.Stderr, err)
		os.Exit(1)
	}
}

func explain(out io.Writer, err error) {
	var setup setupError
	if errors.As(err, &setup) {
		secrets := redact.NewSet(redact.URLPassword(os.Getenv("TANK_DATABASE_URL")), strings.TrimSpace(os.Getenv("TANK_DB_PASSWORD")))
		_, _ = fmt.Fprintln(out, "Error:", secrets.Text(setup.Error()))
	}
}

func healthcheck(path string) int {
	addr := os.Getenv("TANK_CAPTURE_HEALTH_ADDR")
	if addr == "" {
		addr = ":8791"
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	client := http.Client{Timeout: checkTime}
	resp, err := client.Get("http://127.0.0.1:" + port + path)
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func run(log *slog.Logger) error {
	cfg, market, err := settings()
	if err != nil {
		return setupError{err}
	}
	defer market.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("starting", "config_version", cfg.ConfigVersion, "code_version", cfg.CodeVersion, "instruments", len(cfg.Instruments))
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HealthAddr)
	if err != nil {
		return setupError{err}
	}
	return process{
		config: cfg, market: market, listener: listener, profile: profileAddr,
		transport: http.DefaultTransport, dial: dial(cfg.UserAgent), clock: clock.System{}, log: log,
		abort: func() { os.Exit(1) },
	}.serve(ctx)
}

func settings() (*config.Config, *clickhouse.Client, error) {
	found, err := config.LoadSettings()
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.Load(found)
	if err != nil {
		return nil, nil, err
	}
	market, err := marketClient(cfg.DatabaseURL, os.Getenv("TANK_CLICKHOUSE_URL"))
	return cfg, market, err
}

func marketClient(databaseURL, marketURL string) (*clickhouse.Client, error) {
	if marketURL == "" {
		return nil, errors.New("TANK_CLICKHOUSE_URL is not set")
	}
	database, err := url.Parse(databaseURL)
	if err != nil {
		return nil, errors.New("TANK_DATABASE_URL is not a URL")
	}
	password, _ := database.User.Password()
	return clickhouse.New(marketURL, nil, &password, "")
}
