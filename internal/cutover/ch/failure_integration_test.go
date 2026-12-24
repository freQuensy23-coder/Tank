//go:build integration

package ch_test

import (
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/cutover/ch"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (s *service) fillOneDay() {
	s.t.Helper()
	stamp := clickhouse.Time(noon)
	row := func(fields map[string]any) string {
		return line(map[string]any{"storage_key": "a", "instrument_id": "okx:perp_linear:A", "token_id": "t", "recorded_at": stamp, "_version": 1}, fields)
	}
	s.insert("klines_1m", kline("okx:spot:A", noon, 1, nil), kline("okx:spot:A", noon, 2, map[string]any{"c": "1.8"}), kline("okx:spot:B", noon, 1, nil))
	s.insert("flow_bars_1m", row(map[string]any{"minute_start": stamp, "buy_qty": "1", "sell_qty": "1", "n_buy": 1, "n_sell": 1, "sum_sq_qty": "2", "complete": true}))
	s.insert("oi_obs", row(map[string]any{"metric_key": "okx.swap.open-interest", "ts": stamp, "ts_prec": "EXACT", "oi_native": "5", "mark_price": "2"}))
	s.insert("funding_obs", row(map[string]any{"metric_key": "okx.swap.funding", "kind": "SETTLED", "as_of": stamp, "as_of_prec": "EXACT", "rate": "0.1", "source_path": "okx.swap:rest:funding"}))
	s.insert("liq_obs", row(map[string]any{"ts": stamp, "side": "LONG_LIQ", "qty_native": "5", "price": "1"}))
	s.insert("tickers_24h", row(map[string]any{"ts": stamp, "mark_price": "2", "volume_native": "10"}))
	s.insert("book_summaries", row(map[string]any{"exchange_ts": "2099-01-01 00:00:00", "mid": "2"}))
	s.insert("preserved_days", `{"day":"2026-12-20","checked_at":"2026-12-24 00:00:00"}`)
}

func (s *service) all(database string, names []string) string {
	s.t.Helper()
	var found []string
	for _, name := range names {
		found = append(found, name+"="+s.fingerprint(database+"."+name+" FINAL"))
	}
	return strings.Join(found, " ")
}

func (s *service) breaking(marker string, executed bool) *clickhouse.Client {
	s.t.Helper()
	target, err := url.Parse(os.Getenv("CLICKHOUSE_TEST_URL"))
	if err != nil {
		s.t.Fatal("the test URL is not valid")
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(&url.URL{Scheme: target.Scheme, Host: target.Host})
	}}
	var seen atomic.Bool
	server := testkit.Server(s.t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			s.t.Error(err)
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		if !strings.Contains(string(body), marker) {
			proxy.ServeHTTP(w, r)
			return
		}
		seen.Store(true)
		if executed {
			proxy.ServeHTTP(discarded{http.Header{}}, r)
		}
		http.Error(w, "broken connection", http.StatusBadGateway)
	}))
	s.t.Cleanup(func() {
		if !seen.Load() {
			s.t.Errorf("no statement contains %q", marker)
		}
	})
	broken := *target
	broken.Host = strings.TrimPrefix(server.URL, "http://")
	client, err := clickhouse.New(broken.String(), nil, nil, s.client.Database())
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(client.Close)
	return client
}

type discarded struct{ header http.Header }

func (d discarded) Header() http.Header         { return d.header }
func (d discarded) Write(b []byte) (int, error) { return len(b), nil }
func (d discarded) WriteHeader(int)             {}

func TestConvertContinuesAfterAFailureAtAnyStep(t *testing.T) {
	t.Parallel()
	whole := oldService(t)
	whole.fillOneDay()
	whole.convert()
	want := whole.all("mkt", newTables)
	for name, broken := range map[string]struct {
		marker   string
		executed bool
	}{
		"before the archive exists": {"CREATE DATABASE IF NOT EXISTS mkt_", false},
		"before the rename":         {"RENAME TABLE", false},
		"after the rename":          {"RENAME TABLE", true},
		"before a TTL is removed":   {"REMOVE TTL", false},
		"between two new tables":    {".readings\n", false},
		"before the view":           {"CREATE MATERIALIZED VIEW", false},
		"before an insert":          {".liq_obs (instrument_id", false},
		"after an insert":           {".readings (instrument_id", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := oldService(t)
			s.fillOneDay()
			client := s.breaking(broken.marker, broken.executed)
			if _, err := s.cutover(func(d *ch.Deps) { d.ClickHouse = client }).Convert(s.ctx); err == nil {
				t.Fatal("the broken statement was not noticed")
			}
			s.convert()
			if got := s.all("mkt", newTables); got != want {
				t.Fatalf("got %s\nwant %s", got, want)
			}
			s.verify()
		})
	}
}

func TestConvertRefusesTablesItDoesNotKnow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change []string
		want   string
	}{
		"missing table":  {[]string{"DROP TABLE mkt.oi_obs SYNC"}, "The ClickHouse tables cannot be converted: oi_obs is missing"},
		"foreign table":  {[]string{"DROP TABLE mkt.liq_obs SYNC", "CREATE TABLE mkt.liq_obs (a Int8) ENGINE = MergeTree ORDER BY a"}, "liq_obs is not a table of the old service"},
		"missing column": {[]string{"ALTER TABLE mkt.klines_1m DROP COLUMN quote_volume_usd"}, "The ClickHouse table klines_1m cannot be converted: "},
		"two copies":     {[]string{"CREATE DATABASE {archive}", "CREATE TABLE {archive}.oi_obs AS mkt.oi_obs"}, "oi_obs of the old service is in both "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := oldService(t)
			for _, statement := range c.change {
				s.exec(strings.ReplaceAll(statement, "{archive}", s.archive))
			}
			before := s.tables(s.client.Database())
			if _, err := s.cutover().Convert(s.ctx); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatal(err)
			}
			if after := s.tables(s.client.Database()); after != before {
				t.Fatal(after)
			}
		})
	}
}

func TestVerifyFindsEveryDifference(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	s.fillOneDay()
	if _, err := s.cutover().Verify(s.ctx); err == nil || !strings.Contains(err.Error(), "klines_1m is not converted; flow_bars_1m is not converted") {
		t.Fatal(err)
	}
	s.convert()
	s.verify()
	copied := "INSERT INTO mkt.klines_1m SELECT * REPLACE "
	for _, c := range []struct{ name, breaks, repairs, want string }{
		{"missing row", "ALTER TABLE mkt.readings DELETE WHERE metric = 'MARK' AND endsWith(source, 'open-interest') SETTINGS mutations_sync = 2", "", "readings MARK from 2026-11-03 00:00:00.000000 until 2026-11-04 00:00:00.000000 has 1 rows and not 2"},
		{"other value", copied + "(toDecimal256('1.75', 18) + toDecimal256('0.000000000000000001', 18) AS c, 9 AS _version) FROM mkt.klines_1m FINAL WHERE instrument_id = 'okx:spot:B'", "ALTER TABLE mkt.klines_1m DELETE WHERE _version = 9 SETTINGS mutations_sync = 2", "klines_1m from 2026-11-03 00:00:00.000000 until 2026-11-04 00:00:00.000000 has other values"},
		{"row on another day", copied + "(open_time + toIntervalDay(400) AS open_time) FROM mkt.klines_1m FINAL WHERE instrument_id = 'okx:spot:B'", "ALTER TABLE mkt.klines_1m DELETE WHERE open_time > '2027-06-01 00:00:00' SETTINGS mutations_sync = 2", "klines_1m from 2027-12-08 00:00:00.000000 until 2027-12-09 00:00:00.000000 has 1 rows and not 0"},
		{"other shape", "ALTER TABLE mkt.klines_1m ADD COLUMN extra Int8", "ALTER TABLE mkt.klines_1m DROP COLUMN extra", "klines_1m.extra is unknown"},
	} {
		s.exec(c.breaks)
		_, err := s.cutover().Verify(s.ctx)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if c.repairs == "" {
			s.convert()
		} else {
			s.exec(c.repairs)
		}
		s.verify()
	}
}

func TestConvertRefusesRowsItDidNotWrite(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	s.fillOneDay()
	s.convert()
	s.exec("INSERT INTO mkt.klines_1m SELECT * REPLACE ('okx:spot:C' AS instrument_id) FROM mkt.klines_1m FINAL WHERE instrument_id = 'okx:spot:B'")
	if _, err := s.cutover().Convert(s.ctx); err == nil || !strings.Contains(err.Error(), "has 3 rows and not 2") {
		t.Fatal(err)
	}
}
