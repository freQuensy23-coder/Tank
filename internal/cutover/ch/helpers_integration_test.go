//go:build integration

package ch_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/cutover/ch"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const keptDays = "mkt.kept_days"

var (
	oldTables = []string{"klines_1m", "flow_bars_1m", "book_summaries", "oi_obs", "funding_obs", "liq_obs", "tickers_24h"}
	newTables = []string{"klines_1m", "flow_bars_1m", "book_summaries", "readings", "liq_obs"}

	comment  = regexp.MustCompile(`(?m)^--.*$`)
	postgres = regexp.MustCompile(`postgresql\(tank_postgres[^)]*\)`)
)

type service struct {
	t       *testing.T
	ctx     context.Context
	client  *clickhouse.Client
	archive string
}

func statements(t *testing.T, name string) []string {
	t.Helper()
	for _, c := range golden.Load(t, "testdata/golden/schema.jsonl.gz") {
		if c.Name == name {
			var found []string
			if err := json.Unmarshal(c.Out, &found); err != nil {
				t.Fatal(err)
			}
			return found
		}
	}
	t.Fatalf("no recorded %s", name)
	return nil
}

func oldService(t *testing.T) *service {
	t.Helper()
	client := testkit.ClickHouse(t)
	s := &service{t: t, ctx: testkit.Context(t), client: client, archive: client.Database() + "_old"}
	t.Cleanup(func() {
		admin, err := clickhouse.New(os.Getenv("CLICKHOUSE_TEST_URL"), nil, nil, client.Database())
		if err != nil {
			t.Error(err)
			return
		}
		defer admin.Close()
		found, err := admin.Rows(context.Background(), "SELECT name FROM system.databases WHERE startsWith(name, {prefix:String})",
			clickhouse.Params{"prefix": client.Database() + "_"})
		if err != nil {
			t.Error(err)
		}
		for _, row := range found {
			if err := admin.Exec(context.Background(), "DROP DATABASE "+record.Str(row, "name")+" SYNC", nil); err != nil {
				t.Error(err)
			}
		}
	})
	for _, name := range newTables {
		s.exec("DROP TABLE mkt." + name + " SYNC")
	}
	s.exec("DROP TABLE mkt.trades SYNC")
	s.exec("CREATE TABLE " + keptDays + " (day Nullable(Date)) ENGINE = MergeTree ORDER BY tuple()")
	s.python()
	return s
}

func (s *service) python() {
	s.t.Helper()
	for _, statement := range statements(s.t, "ddl") {
		s.exec(statement)
	}
	for _, statement := range statements(s.t, "retention") {
		s.exec(strings.Replace(statement, "FROM source WHERE", "FROM "+keptDays+" WHERE", 1))
	}
}

func (s *service) exec(query string) {
	s.t.Helper()
	if err := s.client.Exec(s.ctx, query, nil); err != nil {
		s.t.Fatalf("%v\n%.600s", err, query)
	}
}

func (s *service) rows(query string) []record.Record {
	s.t.Helper()
	found, err := s.client.Rows(s.ctx, query, nil)
	if err != nil {
		s.t.Fatalf("%v\n%.600s", err, query)
	}
	return found
}

func (s *service) value(query string) string {
	s.t.Helper()
	found := s.rows("SELECT toString((" + query + ")) AS value")
	return record.Str(found[0], "value")
}

func (s *service) insert(table string, lines ...string) {
	s.t.Helper()
	raw := make([][]byte, len(lines))
	for i, line := range lines {
		raw[i] = []byte(line)
	}
	if err := s.client.Insert(s.ctx, "mkt."+table, raw); err != nil {
		s.t.Fatal(err)
	}
}

func newRetention(ctx context.Context, client *clickhouse.Client) error {
	script := postgres.ReplaceAllString(comment.ReplaceAllString(marketdb.Retention(), ""), keptDays)
	for _, statement := range append([]string{"DROP VIEW IF EXISTS mkt.preserved_days_refresh SYNC"}, strings.Split(script, ";")...) {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if err := client.Exec(ctx, statement, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *service) cutover(change ...func(*ch.Deps)) *ch.Cutover {
	s.t.Helper()
	deps := ch.Deps{ClickHouse: s.client, Clock: testkit.Clock(), Retention: newRetention}
	for _, apply := range change {
		apply(&deps)
	}
	made, err := ch.New(deps)
	if err != nil {
		s.t.Fatal(err)
	}
	return made
}

func (s *service) convert(change ...func(*ch.Deps)) ch.Report {
	s.t.Helper()
	report, err := s.cutover(change...).Convert(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	return report
}

func (s *service) verify() ch.Report {
	s.t.Helper()
	report, err := s.cutover().Verify(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	return report
}

func (s *service) fingerprint(table string) string {
	s.t.Helper()
	return s.value("SELECT concat(toString(count()), ':', toString(sum(cityHash64(tuple(*))))) FROM " + table)
}

func (s *service) tables(database string) string {
	s.t.Helper()
	return s.value("SELECT arrayStringConcat(arraySort(groupArray(name)), ' ') FROM system.tables WHERE database = '" + database + "'")
}

func kline(instrument string, at time.Time, version int, fields map[string]any) string {
	return line(map[string]any{
		"storage_key": instrument + at.String(), "instrument_id": instrument, "token_id": "ondo:ONDO", "open_time": clickhouse.Time(at),
		"interval_s": 60, "o": "1.5", "h": "2", "l": "1", "c": "1.75", "volume_native": "100", "quote_volume_usd": "175.5",
		"quote_usd_rate": "0.9998", "complete": true, "recorded_at": clickhouse.Time(at.Add(time.Minute)), "_version": version,
	}, fields)
}

func line(row, fields map[string]any) string {
	for name, value := range fields {
		row[name] = value
	}
	text, err := json.Marshal(row)
	if err != nil {
		panic(fmt.Sprint(err))
	}
	return string(text)
}
