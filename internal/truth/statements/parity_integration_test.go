//go:build integration

package statements

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type sources struct {
	ch *clickhouse.Client
	pg *store.Store
}

type query func(ctx context.Context, s sources, given values) ([]map[string]any, error)

func onMarket[T any](name string) query {
	return func(ctx context.Context, s sources, given values) ([]map[string]any, error) {
		return documents(market[T](ctx, s.ch, name, given))
	}
}

func onSupply[T any](name string) query {
	return func(ctx context.Context, s sources, given values) ([]map[string]any, error) {
		if lookback, ok := given["lookback_s"].(json.Number); ok {
			given["lookback_s"], _ = lookback.Float64()
		}
		return documents(supply[T](ctx, s.pg, name, given))
	}
}

func onBooks(ctx context.Context, s sources, given values) ([]map[string]any, error) {
	labels, sizes := given["names"].([]string), given["tiers"].([]string)
	tiers := make([]model.Tiers, len(labels))
	for i, label := range labels {
		tiers[i].Window = label
		for n := range 3 {
			if usd, err := strconv.ParseFloat(sizes[3*i+n], 64); err == nil {
				tiers[i].USD[n] = &usd
			}
		}
	}
	delete(given, "names")
	delete(given, "tiers")
	ladders, err := market[model.AskLadder](ctx, s.ch, "book_tiers", given)
	if err != nil {
		return nil, err
	}
	rows, err := bookTiers(ladders, tiers)
	found := make([]map[string]any, len(rows))
	for i, row := range rows {
		found[i] = map[string]any{"window": row.Window, "venue": row.Venue, "observed_at": row.ObservedAt, "ask_p1": row.AskP1}
		for n := range 3 {
			found[i][fmt.Sprintf("slippage_t%d", n+1)] = row.Slippage[n]
			found[i][fmt.Sprintf("split_t%d", n+1)] = row.Split[n]
		}
	}
	return found, err
}

func queries() map[string]query {
	return map[string]query{
		"benchmark_reaction":    onMarket[model.BenchmarkReaction]("benchmark_reaction"),
		"reference_prices":      onMarket[model.ReferencePrice]("reference_prices"),
		"sector_returns":        onMarket[model.SectorReturn]("sector_returns"),
		"relative_baselines":    onMarket[model.RelativeHorizon]("relative_baselines"),
		"window_volumes":        onMarket[model.WindowVolume]("window_volumes"),
		"volume_normal":         onMarket[model.VolumeNormal]("volume_normal"),
		"volume_buckets":        onMarket[model.VolumeBucket]("volume_buckets"),
		"oi_history":            onMarket[model.OIHistory]("oi_history"),
		"oi_endpoints":          onMarket[model.OIEndpoint]("oi_endpoints"),
		"funding":               onMarket[model.FundingVenue]("funding"),
		"funding_dispersion":    onMarket[model.FundingDispersion]("funding_dispersion"),
		"funding_confirmations": onMarket[model.FundingConfirmation]("funding_confirmations"),
		"liquidations":          onMarket[model.LiquidationWindow]("liquidations"),
		"flow_windows":          onMarket[model.FlowWindow]("flow_windows"),
		"flow_flips":            onMarket[model.FlowFlip]("flow_flips"),
		"book_liquidity":        onMarket[model.BookLiquidity]("book_liquidity"),
		"book_tiers":            onBooks,
		"book_fragmentation":    onMarket[model.BookPair]("book_fragmentation"),
		"ticker_volumes":        onMarket[model.TickerVolume]("ticker_volumes"),
		"series_health":         onMarket[model.SeriesHealth]("series_health"),
		"lead_lag":              onMarket[model.LeadLagBars]("lead_lag"),
		"supply_inventory":      onSupply[model.SupplyInventory]("supply_inventory"),
		"supply_lending":        onSupply[model.SupplyPool]("supply_lending"),
		"supply_chains":         onSupply[model.SupplyChain]("supply_chains"),
	}
}

func unpacked(t *testing.T, step map[string]any) []map[string]any {
	t.Helper()
	count, err := step["count"].(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]map[string]any, count)
	for i := range rows {
		rows[i] = map[string]any{}
	}
	for name, stored := range step["columns"].(map[string]any) {
		column := stored.(map[string]any)
		if start, timed := column["from"]; timed {
			at, row := start.(time.Time), 0
			rows[0][name] = clickhouse.Time(at)
			for _, item := range column["steps"].([]any) {
				same, delta := whole(t, item.([]any)[0]), whole(t, item.([]any)[1])
				for range same {
					at = at.Add(time.Duration(delta) * time.Microsecond)
					row++
					rows[row][name] = clickhouse.Time(at)
				}
			}
			continue
		}
		each, separate := column["each"].([]any)
		for i := range rows {
			value := column["all"]
			if separate {
				value = each[i]
			}
			if at, timed := value.(time.Time); timed {
				value = clickhouse.Time(at)
			}
			rows[i][name] = value
		}
	}
	return rows
}

func (s *sources) insert(t *testing.T, step map[string]any) {
	t.Helper()
	ctx, rows := testkit.Context(t), unpacked(t, step)
	if table := step["insert"].(string); table != "tank.supply_obs" {
		lines := make([][]byte, len(rows))
		for i, row := range rows {
			line, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			lines[i] = line
		}
		if s.ch == nil {
			s.ch = testkit.ClickHouse(t)
		}
		if err := s.ch.Insert(ctx, table, lines); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, row := range rows {
		payload, err := json.Marshal(row["payload"])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.pg.Exec(ctx, `INSERT INTO tank.supply_obs (token_id, kind, chain, ts, reason, payload)
			VALUES ($1, $2, $3, $4::text::timestamp AT TIME ZONE 'UTC', $5, $6::text::jsonb)`,
			row["token_id"], row["kind"], row["chain"], row["ts"], row["reason"], string(payload)); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	noNulls        = "the new table has no row without this value"
	oneEquivalent  = "the 8-hour equivalent is calculated and not stored"
	twoPaths       = "a stream and a REST path are always two paths"
	bucketsEnd     = "a bucket of a venue is always stored at its end"
	newestPair     = "difference 36: the newest reading that has the value"
	smallTier      = "the ladder starts at 1000 USD and is interpolated"
	readAtOnce     = "ts of a supply reading is the time when it was read"
	tickersByValue = "a ticker is one reading for each value"
)

type difference struct{ why, fields string }

func acceptedDifferences(test string) map[string]difference {
	known := map[string]map[string]difference{
		"test_the_nearer_of_two_websocket_observations_confirms_and_the_earlier_one_on_a_tie":       {"funding_confirmations": {twoPaths, "rows 0>1"}},
		"test_a_rest_estimate_is_confirmed_by_the_nearest_websocket_one_within_a_minute":            {"funding_confirmations": {twoPaths, "rows 1>2"}},
		"test_liquidations_are_summed_per_side_with_the_rows_that_have_no_value_counted":            {"liquidations": {noNulls, "observations short_count short_native_missing short_usd total_usd"}},
		"test_the_normal_range_is_the_quantiles_of_the_settled_equivalents_before_the_window_start": {"funding": {oneEquivalent, "normal_high"}},
		"test_a_missing_rate_or_an_interval_of_zero_has_no_equivalent":                              {"funding": {noNulls, "settled_at settled_eq settled_rate"}},
		"test_a_book_without_a_spread_is_a_problem":                                                 {"book_fragmentation": {noNulls, "persistent problem"}},
		"test_only_the_latest_book_within_the_hour_before_the_cutoff_is_walked":                     {"book_tiers": {smallTier, "slippage_t1 split_t1"}},
		"test_a_tier_the_levels_cannot_fill_has_no_slippage":                                        {"book_tiers": {smallTier, "slippage_t1 split_t1"}},
		"test_slippage_is_the_vwap_of_the_walk_against_the_mid_in_bps":                              {"book_tiers": {smallTier, "slippage_t1 split_t1"}},
		"test_a_quote_other_than_usd_is_converted_by_its_rate_and_has_no_slippage_without_one":      {"book_tiers": {smallTier, "slippage_t1 split_t1"}},
		"test_rows_after_the_cutoff_or_recorded_or_received_after_assembly_do_not_exist":            {"supply_inventory": {readAtOnce, "normal_high normal_low samples"}},
		"test_open_interest_and_funding_are_kept_per_key_with_the_precision_of_their_latest_row":    {"series_health": {noNulls, "last_at rows"}},
		"test_liquidations_and_tickers_report_their_latest_row_and_old_rows_are_out_of_range":       {"series_health": {tickersByValue, "last_at rows rows 3>2"}},
		"test_a_ticker_volume_is_that_of_the_latest_ticker_at_or_before_the_cutoff":                 {"ticker_volumes": {newestPair, "rows 2>1"}},
		"test_reference_is_the_candidate_with_the_largest_complete_24h_flow":                        {"reference_prices": {noNulls, "flow_detail flow_volume_native"}},
		"test_a_provider_bucket_with_an_unknown_edge_is_supplemental_only":                          {"oi_endpoints": {bucketsEnd, "cohort end_exact end_mark end_observed_at end_ts_bucket_s oi_native_end oi_native_start oi_usd_end oi_usd_start start_exact start_observed_at start_ts_bucket_s"}},
		"test_an_unresolved_venue_does_not_poison_the_known_composite_cohort":                       {"oi_endpoints": {bucketsEnd, "cohort end_exact end_observed_at end_ts_bucket_s oi_native_end oi_native_start oi_usd_end oi_usd_start start_exact start_observed_at start_ts_bucket_s"}},
		"test_observations_with_an_unknown_bucket_edge_cannot_train_a_normal_range":                 {"oi_history": {bucketsEnd, "rows 0>2"}},
		"test_an_observation_with_an_unresolved_bucket_edge_is_no_endpoint_and_is_counted":          {"oi_endpoints": {bucketsEnd, "cohort end_observed_at oi_native_end oi_native_start oi_usd_end oi_usd_start start_exact start_observed_at start_ts_bucket_s"}},
		"test_the_basis_is_that_of_the_latest_observation_and_of_the_one_nearest_the_window_start":  {"oi_endpoints": {newestPair, "basis_bps"}},
	}
	return known[test]
}

func TestParity_statements(t *testing.T) {
	files, err := filepath.Glob("testdata/golden/*.jsonl.gz")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	asked := queries()
	for _, file := range files {
		for _, c := range golden.Load(t, file) {
			t.Run(strings.TrimSuffix(filepath.Base(file), ".jsonl.gz")+"/"+c.Name, func(t *testing.T) {
				t.Parallel()
				replay(t, c, asked)
			})
		}
	}
}

func compareSupply(t *testing.T, s sources, step map[string]any, called []string, wanted []any) {
	q := requestOf(t, step)
	given := step["given"].(map[string]any)
	found, err := New(Deps{Postgres: s.pg}).Supply(testkit.Context(t), q, windowsOf(given["windows"]))
	if err != nil {
		t.Fatal(err)
	}
	inventory, _ := documents(found.Inventory, nil)
	pools, _ := documents(found.Pools, nil)
	chains, _ := documents(found.Chains, nil)
	var c rowComparison
	rows := map[string][]map[string]any{"supply_inventory": inventory, "supply_lending": pools, "supply_chains": chains}
	for _, item := range step["calls"].([]any) {
		at := whole(t, item)
		c.rows(called[at], wanted[at].([]any), rows[called[at]])
		delete(rows, called[at])
	}
	if len(rows) != 0 {
		t.Errorf("not recorded: %v", rows)
	}
	for _, problem := range c.problems {
		t.Error(problem)
	}
}

func replay(t *testing.T, c golden.Case, asked map[string]query) {
	args, err := golden.Args(c)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := golden.Decode(c.Out)
	if err != nil {
		t.Fatal(err)
	}
	wanted, s, differences := decoded.([]any), sources{}, acceptedDifferences(c.Name)
	if strings.HasPrefix(t.Name(), "TestParity_statements/supply") {
		s.pg = testkit.Postgres(t)
	} else {
		s.ch = testkit.ClickHouse(t)
	}
	next, statements := 0, []string{}
	for _, item := range args[0].([]any) {
		step := item.(map[string]any)
		if step["insert"] != nil {
			s.insert(t, step)
		}
		if step["evidence"] == "supply_evidence" && len(acceptedDifferences(c.Name)) == 0 {
			compareSupply(t, s, step, statements, wanted)
		}
		statement, called := step["call"].(string)
		if !called {
			continue
		}
		statements = append(statements, statement)
		rows, err := asked[statement](testkit.Context(t), s, parameters(step["values"].(map[string]any)))
		if err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
		var c rowComparison
		c.rows(statement, wanted[next].([]any), rows)
		next++
		if known, accepted := differences[statement]; accepted {
			delete(differences, statement)
			if fields := strings.Join(slices.Sorted(maps.Keys(c.fields)), " "); fields != known.fields {
				t.Errorf("%s (%s): accepted %q, found %q: %v", statement, known.why, known.fields, fields, c.problems)
			}
			continue
		}
		for _, problem := range c.problems {
			t.Error(problem)
		}
	}
}
