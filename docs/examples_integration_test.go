//go:build integration

package docs_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	instrument = "binance:perp_linear:WLDUSDT"
	token      = "world:WLD"
	pageURL    = "https://example.org/world"
	pageText   = "World Network opens its app to every bank."
)

var (
	postgresParameter   = regexp.MustCompile(`%\((\w+)\)s`)
	clickhouseParameter = regexp.MustCompile(`\{(\w+):[^}]+\}`)
	hour                = time.Date(2026, time.December, 23, 12, 0, 0, 0, time.UTC)
)

var (
	tableHeading = regexp.MustCompile(`(?m)^## (tank|mkt)\.(\w+)$`)
	columnCell   = regexp.MustCompile("(?m)^\\| ((?:`\\w+`\\??(?:, )?)+) \\|")
	columnName   = regexp.MustCompile("`(\\w+)`")
)

func arguments() map[string]string {
	return map[string]string{
		"url": pageURL, "excerpt": "opens its app", "event_id": "EVT-1", "words": "world bank", "token_id": token, "entity_id": "world",
		"start": "2026-12-23 12:00:00", "end": "2026-12-23 13:00:00", "instrument": instrument, "token": token,
		"instruments": "['" + instrument + "']",
	}
}

func seedPostgres(t *testing.T, s *store.Store) {
	t.Helper()
	documents := func(value any) string {
		text, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	fact := record.Record{
		"fact_id": "OBS-1.1", "type": "STATE", "quote": "opens its app", "subject": "World", "predicate": "opens", "object": "its app",
		"state_claim": "LIVE", "verified": true, "milestone_id": nil, "evidence": []any{record.Record{"item_id": "ITM-1", "quote": "opens its app"}},
	}
	outcome := maps.Clone(fact)
	outcome["fact_id"], outcome["type"], outcome["milestone_id"] = "OBS-1.2", "MILESTONE", "CND-2"
	args := pgx.NamedArgs{
		"url": pageURL, "text": pageText, "token": token, "at": hour,
		"facts": documents([]any{fact, outcome}),
		"assessment": documents(record.Record{"dims": record.Record{
			"magnitude": record.Record{"value": 6, "evidence": []any{"OBS-1.1"}}, "surprise": record.Record{"value": nil, "reason": "NOT_SUPPORTED"},
		}}),
		"truth": documents(record.Record{
			"spot": record.Record{"W4H": record.Record{"direction": "BUY"}}, "relative": record.Record{"windows": record.Record{"EVENT": record.Record{"r_btc_adj": 0.04}}},
		}),
		"decision": documents(record.Record{"thesis_grade": "B", "trade_grade": "C"}),
		"balances": documents(record.Record{"balances": []any{
			record.Record{"venue": "binance", "chainid": 1, "contract": "0x1", "qty_native": "12.5", "complete": true},
		}}),
	}
	for _, statement := range []string{
		`INSERT INTO tank.items (item_id, source_id, external_id, url, title, body, meta, observed_at, status) VALUES
		 ('ITM-1', 'S30', 'a', @url, 'World news', @text, '{}', now(), 'DONE'),
		 ('web-1', 'WEB', 'b', @url, 'World page', @text, '{"evidence_kind": "FETCHED_PAGE"}', now(), 'EVIDENCE')`,
		`INSERT INTO tank.events (event_id, statement, token_ids, entities, lifecycle, stage, stage_verified, certainty, public_at,
		   known_at, last_news_at, class, major_at, assessment) VALUES
		 ('EVT-1', 'World opens its app to every bank', ARRAY[@token], '[{"entity_id": "world", "role": "ACTOR"}]', 'OPEN', 'LIVE', true,
		  'HIGH', @at, @at, @at, 'MAJOR', @at, @assessment)`,
		`INSERT INTO tank.event_items (reading_id, event_id, item_id, link, stage_after, facts) VALUES ('OBS-1', 'EVT-1', 'ITM-1', 'ORIGIN', 'LIVE', @facts)`,
		`INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, move_class, data_confidence, truth, action,
		   decision, decided_at, build) VALUES
		 ('MTA-1', 'EVT-1', @token, @at, @at, 'UNKNOWN', 'LOW', @truth, 'START', @decision, @at, 'b')`,
		`INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at) VALUES
		 ('EVT-1', 1, 'FULL', 'MAJOR', ARRAY[@token], '{"text": "card"}', ARRAY['MTA-1'], '{}', true, 'b', @at)`,
		`INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at, entry_price, invalidation_price) VALUES
		 ('CAL-1', 'EVT-1', @token, 1, @at, 0.5, 0.4)`,
		`INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, role, text, expr, due_at, expires_at, status, created_at) VALUES
		 ('CND-1', 'EVT-1', @token, 'METRIC', 'DECISION', 'UPGRADE', 'spot turns', '{"metric": "spot.direction", "op": "==", "value": "BUY"}',
		  NULL, @at, 'ARMED', @at),
		 ('CND-2', 'EVT-1', NULL, 'MILESTONE', 'ANALYST', NULL, 'launch', NULL, @at, @at, 'ARMED', @at)`,
		`INSERT INTO tank.supply_obs (token_id, kind, chain, ts, payload) VALUES (@token, 'EXCHANGE_INVENTORY', '', @at, @balances)`,
	} {
		used := pgx.NamedArgs{}
		for name, value := range args {
			if strings.Contains(statement, "@"+name) {
				used[name] = value
			}
		}
		if _, err := s.Pool().Exec(testkit.Context(t), statement, used); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func seedClickHouse(t *testing.T, client *clickhouse.Client) {
	t.Helper()
	ctx, dec := testkit.Context(t), pydec.MustParse
	ptr := func(text string) *pydec.Dec { value := dec(text); return &value }
	text := func(value string) *string { return &value }
	identity := marketdata.Instrument{InstrumentID: instrument, TokenID: token, Venue: "binance"}
	rows := []marketdata.Row{
		marketdata.Book{
			Instrument: identity, ExchangeTS: hour, Mid: dec("0.5"), SpreadBps: dec("2"), IntegrityOK: true,
			Depth:     text(`{"bid": {"p1": {"native": "10", "usd": "1500"}}, "ask": {"p1": {"native": "12", "usd": "1800"}}}`),
			AskImpact: text(`[{"usd":1000,"impact_bps":"1"},{"usd":100000,"impact_bps":"12.5"}]`),
		},
		marketdata.Liquidation{Instrument: identity, TS: hour, EventHash: "h", Side: "LONG_LIQ", QtyNative: dec("5"), NotionalUSD: ptr("2.5")},
	}
	for minute := range 60 {
		at := hour.Add(time.Duration(minute) * time.Minute)
		rows = append(rows,
			marketdata.Kline{
				Instrument: identity, OpenTime: at, O: dec("0.5"), H: dec("0.6"), L: dec("0.4"), C: dec("0.55"),
				VolumeNative: dec("100"), VolumeUSD: ptr("50"), Complete: true,
			},
			marketdata.FlowBar{
				Instrument: identity, MinuteStart: at, BuyQty: dec("9"), SellQty: dec("1"), NBuy: 9, NSell: 1, SumSqQty: dec("10"), Complete: true,
			},
		)
	}
	for metric, value := range map[marketdata.Metric]string{
		marketdata.OI: "1000", marketdata.Mark: "0.505", marketdata.Index: "0.5", marketdata.FundingSettled: "0.0001",
	} {
		rows = append(rows, marketdata.Reading{
			Instrument: identity, Metric: metric, TS: hour, Source: marketdata.RestSource("binance.usdm.x", false), Value: dec(value), IntervalH: ptr("8"),
		})
	}
	rows = append(rows, marketdata.Reading{
		Instrument: identity, Metric: marketdata.FundingSettled, TS: hour, Source: marketdata.StreamSource("binance.usdm.funding", false),
		Value: dec("0.9"), IntervalH: ptr("8"),
	})
	tables := map[string][]marketdata.Row{}
	for _, row := range rows {
		tables[row.Table()] = append(tables[row.Table()], row)
	}
	for table, rows := range tables {
		if err := marketdb.Insert(ctx, client, client.Database(), table, rows, hour, 1); err != nil {
			t.Fatal(err)
		}
	}
	trade, err := json.Marshal(record.Record{
		"instrument_id": instrument, "trade_id": "1", "ts": "2026-12-23 12:00:01", "token_id": token, "venue": "binance",
		"market_type": "PERP_LINEAR", "side": "BUY", "price": "0.5", "qty_native": "10", "notional_usd": "5",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Insert(ctx, "mkt.trades", [][]byte{trade}); err != nil {
		t.Fatal(err)
	}
}

func used(t *testing.T, pattern *regexp.Regexp, statement string) map[string]string {
	t.Helper()
	known, found := arguments(), map[string]string{}
	for _, match := range pattern.FindAllStringSubmatch(statement, -1) {
		value, ok := known[match[1]]
		if !ok {
			t.Fatalf("no value for the parameter %s of\n%s", match[1], statement)
		}
		found[match[1]] = value
	}
	return found
}

func connect(t *testing.T, target string) *pgx.Conn {
	t.Helper()
	agent, err := pgx.Connect(testkit.Context(t), target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close(context.WithoutCancel(t.Context())) })
	return agent
}

func selected(t *testing.T, agent *pgx.Conn, statement string) []map[string]any {
	t.Helper()
	args := pgx.NamedArgs{}
	for name, value := range used(t, postgresParameter, statement) {
		args[name] = value
	}
	query := strings.ReplaceAll(postgresParameter.ReplaceAllString(statement, "@$1"), "%%", "%")
	rows, err := agent.Query(testkit.Context(t), query, append([]any{pgx.QueryExecModeSimpleProtocol}, args)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, statement)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		t.Fatalf("%v\n%s", err, statement)
	}
	return found
}

func measured(t *testing.T, target, database, statement string) []string {
	t.Helper()
	address, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	given := url.Values{"default_format": {"JSONEachRow"}}
	for name, value := range used(t, clickhouseParameter, statement) {
		given.Set("param_"+name, value)
	}
	user := address.User.Username()
	password, _ := address.User.Password()
	address.User, address.RawQuery = nil, given.Encode()
	request, err := http.NewRequestWithContext(testkit.Context(t), http.MethodPost, address.String(),
		strings.NewReader(strings.ReplaceAll(statement, "mkt.", database+".")))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-ClickHouse-User", user)
	request.Header.Set("X-ClickHouse-Key", password)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("%v %s\n%s", err, body, statement)
	}
	var found []string
	for line := range strings.Lines(string(body)) {
		row, err := record.DecodeRecord([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, fmt.Sprint(row))
	}
	return found
}

func TestEverySQLExampleRunsAsTheAgent(t *testing.T) {
	database, market := testkit.Postgres(t), testkit.ClickHouse(t)
	seedPostgres(t, database)
	seedClickHouse(t, market)
	agents := []*pgx.Conn{
		connect(t, testkit.AgentRoleURL(t, database)), connect(t, testkit.ReplayAgentRoleURL(t, database)),
	}
	marketURL := testkit.ClickHouseAgentURL(t, market)

	answers := map[string]string{}
	for _, example := range examples(t) {
		var found []string
		if strings.Contains(example.statement, "mkt.") {
			found = measured(t, marketURL, market.Database(), example.statement)
		} else {
			for _, agent := range agents {
				rows := selected(t, agent, example.statement)
				found = nil
				for _, row := range rows {
					found = append(found, fmt.Sprint(row))
				}
			}
		}
		if len(found) == 0 {
			t.Errorf("%s: no row for\n%s", example.file, example.statement)
		}
		answers[example.statement] = strings.Join(found, "\n")
	}
	for part, wanted := range map[string]string{
		"AS claim_id, f ->> 'type'": "claim_id:OBS-1.1", "AS basis_bps": "basis_bps:100", "AS rate_8h": "rate_8h:0.0001",
		"AS direction\nFROM mkt": "direction:BUY", "AS impact_100k_bps": "impact_100k_bps:12.5", "AS hour": "volume_native:6000",
		"AS spot_4h": "spot_4h:BUY", "phraseto_tsquery": "item_id:ITM-1",
	} {
		index := slices.IndexFunc(examples(t), func(e example) bool { return strings.Contains(e.statement, part) })
		if index < 0 {
			t.Errorf("no example contains %q", part)
			continue
		}
		answer := answers[examples(t)[index].statement]
		if !strings.Contains(answer, wanted) || strings.Contains(answer, "OBS-1.2") {
			t.Errorf("the example with %q answered\n%s\nwant %s", part, answer, wanted)
		}
	}
}

func TestTheGuideNamesExactlyWhatTheAgentCanRead(t *testing.T) {
	database, market := testkit.Postgres(t), testkit.ClickHouse(t)
	agent := connect(t, testkit.AgentRoleURL(t, database))
	rows, err := agent.Query(testkit.Context(t), `SELECT c.relname || '.' || a.attname FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid
		WHERE c.relnamespace = 'tank'::regnamespace AND a.attnum > 0 AND NOT a.attisdropped AND has_table_privilege(c.oid, 'SELECT')`)
	if err != nil {
		t.Fatal(err)
	}
	readable, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	columns, err := market.Rows(testkit.Context(t), "SELECT table || '.' || name AS c FROM system.columns WHERE database = {name:String}",
		clickhouse.Params{"name": market.Database()})
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string][]string{"tank": readable}
	for _, row := range columns {
		stored["mkt"] = append(stored["mkt"], record.Str(row, "c"))
	}
	for schema, documented := range documentedColumns(t) {
		tables := func(columns []string) []string {
			var names []string
			for _, column := range columns {
				table, _, _ := strings.Cut(column, ".")
				names = append(names, table)
			}
			slices.Sort(names)
			return slices.Compact(names)
		}
		if got, want := tables(documented), tables(stored[schema]); !slices.Equal(got, want) {
			t.Errorf("the guide describes the %s tables %v, the agent can read %v", schema, got, want)
		}
		for _, column := range documented {
			if !slices.Contains(stored[schema], column) {
				t.Errorf("the guide describes %s.%s, which does not exist", schema, column)
			}
		}
	}
}

func documentedColumns(t *testing.T) map[string][]string {
	t.Helper()
	guide, found := read(t, guideFile), map[string][]string{}
	headings := tableHeading.FindAllStringSubmatchIndex(guide, -1)
	for i, at := range headings {
		end := len(guide)
		if i+1 < len(headings) {
			end = headings[i+1][0]
		}
		section := guide[at[1]:end]
		if stop := strings.Index(section, "\n# "); stop >= 0 {
			section = section[:stop]
		}
		table, _, _ := strings.Cut(section, "\n\n```")
		table, _, _ = strings.Cut(table, "\n| `kind` | `payload` |")
		schema, name := guide[at[2]:at[3]], guide[at[4]:at[5]]
		for _, row := range columnCell.FindAllStringSubmatch(table, -1) {
			for _, column := range columnName.FindAllStringSubmatch(row[1], -1) {
				found[schema] = append(found[schema], name+"."+column[1])
			}
		}
	}
	return found
}
