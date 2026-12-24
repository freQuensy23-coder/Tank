package testkit

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	clickhouseVariable = "CLICKHOUSE_TEST_URL"
	clickhouseRelease  = "25.8."
)

func ClickHouse(t testing.TB) *clickhouse.Client {
	t.Helper()
	raw := os.Getenv(clickhouseVariable)
	if err := checkClickHouseURL(raw); err != nil {
		t.Fatal(err)
	}
	client, err := clickhouse.New(raw, nil, nil, "mkt_test_"+uniqueHex())
	if err != nil {
		t.Fatalf("open the ClickHouse test client: %v", err)
	}
	t.Cleanup(client.Close)
	ctx := Context(t)
	rows, err := client.Rows(ctx, "SELECT version() AS version", nil)
	if err != nil {
		t.Fatalf("read the ClickHouse version: %v", err)
	}
	if len(rows) != 1 || !strings.HasPrefix(record.Str(rows[0], "version"), clickhouseRelease) {
		t.Fatalf("tests need ClickHouse %sx, the server answered %v", clickhouseRelease, rows)
	}
	t.Cleanup(func() {
		ctx, cancel := cleanupContext()
		defer cancel()
		if err := client.Exec(ctx, "DROP DATABASE IF EXISTS mkt", nil); err != nil {
			t.Errorf("drop the ClickHouse test database %s: %v", client.Database(), err)
		}
	})
	if err := marketdb.Create(ctx, client, client.Database()); err != nil {
		t.Fatalf("create the ClickHouse test database %s: %v", client.Database(), err)
	}
	return client
}

func checkClickHouseURL(raw string) error {
	if raw == "" {
		return errors.New(clickhouseVariable + " is not set; load test.env before integration tests")
	}
	parts, err := url.Parse(raw)
	if err != nil {
		return errors.New(clickhouseVariable + " is not a valid URL")
	}
	if parts.Scheme != "http" && parts.Scheme != "https" || !loopbackHost(parts.Hostname()) || strings.Trim(parts.Path, "/") != "" {
		return fmt.Errorf("%s must name a dedicated loopback HTTP service", clickhouseVariable)
	}
	if parts.RawQuery != "" || parts.Fragment != "" {
		return fmt.Errorf("%s must not contain query parameters or a fragment", clickhouseVariable)
	}
	return nil
}
