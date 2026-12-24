//go:build integration

package ch_test

import (
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/cutover/ch"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const threeYears = "toDateTime64('2023-12-25 00:00:00', 6, 'UTC') + toIntervalDay(intDiv(number * 7, 96) * 4) + toIntervalHour(number % 15) AS at, " +
	"concat(['okx:spot:', 'bybit:perp_linear:'][number % 2 + 1], 'ONDO') AS instrument FROM numbers(3750)"

const manyDays = " SETTINGS max_partitions_per_insert_block = 0"

var noon = time.Date(2026, time.November, 3, 12, 0, 0, 0, time.UTC)

func (s *service) fillThreeYears() {
	s.t.Helper()
	s.exec("INSERT INTO mkt.klines_1m (storage_key, instrument_id, token_id, interval_s, open_time, o, h, l, c, volume_native, quote_volume_usd," +
		" quote_usd_rate, complete, recorded_at, _version) SELECT concat(instrument, toString(at)), instrument, 'ondo:ONDO', 60, at," +
		" concat(toString(number), '.0000000000000000015'), concat(toString(number), 'E+2'), '1E-7', toString(number / 8), concat(toString(number), '.5')," +
		" if(number % 3 = 0, NULL, concat(toString(number), '.123456789012345678901234')), if(number % 3 = 0, NULL, '0.9998'), number % 5 != 0, at + 61, 1 FROM (SELECT number, " + threeYears + ")" + manyDays)
	s.exec("INSERT INTO mkt.klines_1m (storage_key, instrument_id, token_id, interval_s, open_time, o, h, l, c, volume_native, complete, recorded_at, _version)" +
		" SELECT concat(instrument, toString(at)), instrument, 'ondo:ONDO', 60, at, '7.25', '8', '7', '7.5', '3', true, at + 999, 2 FROM (SELECT number, " + threeYears + ") WHERE number % 10 = 0" + manyDays)
	s.exec("INSERT INTO mkt.flow_bars_1m (storage_key, instrument_id, token_id, venue, minute_start, buy_qty, sell_qty, buy_usd, sell_usd, n_buy, n_sell," +
		" sum_sq_qty, h, l, c, size_buckets, complete, gap_reason, recorded_at, _version) SELECT concat(instrument, toString(at)), instrument, 'ondo:ONDO', splitByChar(':', instrument)[1], at," +
		" concat(toString(number), '.25'), '0', if(number % 4 = 0, NULL, toString(number)), '0', number, 0, concat(toString(number), '.', repeat('1', 40))," +
		" if(number % 6 = 0, NULL, '2.5'), if(number % 6 = 0, NULL, '1.5'), NULL, '{\"1000\":{\"buy\":\"1\"}}', true, NULL, at + 61, 1 FROM (SELECT number, " + threeYears + ")" + manyDays)
	s.exec("INSERT INTO mkt.book_summaries (storage_key, instrument_id, token_id, exchange_ts, mid, recorded_at, _version)" +
		" SELECT toString(number), 'okx:spot:ONDO', 'ondo:ONDO', now64(6, 'UTC') - toIntervalMinute(number), '1', now(), 1 FROM numbers(50)")
	s.exec("INSERT INTO mkt.oi_obs (storage_key, instrument_id, token_id, metric_key, ts, ts_prec, oi_native, oi_usd, mark_price, index_price, recorded_at, _version)" +
		" SELECT concat(instrument, toString(at)), instrument, 'ondo:ONDO', 'okx.swap.open-interest', at, 'EXACT', concat(toString(number), '.75'), if(number % 2 = 0, NULL, toString(number))," +
		" if(number % 3 = 0, '0.5', NULL), if(number % 6 = 0, '0.25', NULL), at + 2, 1 FROM (SELECT number, " + threeYears + ")" + manyDays)
	s.exec("INSERT INTO mkt.funding_obs (storage_key, instrument_id, token_id, metric_key, kind, as_of, as_of_prec, rate, interval_h, funding_time, source_path, capture_source, recorded_at, _version)" +
		" SELECT concat(instrument, toString(at)), instrument, 'ondo:ONDO', 'okx.swap.funding', if(number % 2 = 0, 'SETTLED', 'CURRENT_ESTIMATE'), at, 'EXACT', concat('-0.0000', toString(number)), '8.0'," +
		" at, 'okx.swap:rest:funding', 'PUBLIC_REST', at + 2, 1 FROM (SELECT number, " + threeYears + ")" + manyDays)
	s.exec("INSERT INTO mkt.liq_obs (storage_key, instrument_id, token_id, ts, side, price, qty_native, notional_usd, coverage, recorded_at, _version)" +
		" SELECT concat(instrument, toString(at), toString(copy)), instrument, 'ondo:ONDO', at, 'LONG_LIQ', '0.5', concat(toString(number), '.0'), NULL, 'SAMPLED', at + copy, 1" +
		" FROM (SELECT number, " + threeYears + ") ARRAY JOIN [1, 2] AS copy" + manyDays)
	s.exec("INSERT INTO mkt.tickers_24h (storage_key, instrument_id, token_id, ts, ts_prec, last, mark_price, index_price, volume_native, volume_usd, capture_source, recorded_at, _version)" +
		" SELECT concat(instrument, toString(at)), instrument, 'ondo:ONDO', at, 'EXACT', '9', '0.5', if(number % 2 = 0, NULL, '0.25'), if(number % 3 = 0, NULL, concat(toString(number), '.5'))," +
		" if(number % 3 = 0, NULL, '1000'), 'WEBSOCKET', at + 1, 1 FROM (SELECT number, " + threeYears + ")" + manyDays)
	s.exec("INSERT INTO mkt.trades (instrument_id, trade_id, ts, price, qty_native, _version) SELECT 'okx:spot:ONDO', toString(number), toDateTime64('2026-12-20 00:00:00', 6, 'UTC') + number, 1.5, number, 1 FROM numbers(500)")
	s.exec("INSERT INTO mkt.preserved_days VALUES ('2026-12-20', '2026-12-24 00:00:00')")
}

func (s *service) same(what, old, now string) {
	s.t.Helper()
	before, after := s.rows(old), s.rows(now)
	if len(before) != len(after) {
		s.t.Fatalf("%s: %d months and not %d", what, len(after), len(before))
	}
	for i := range before {
		if !record.Equal(before[i], after[i]) {
			s.t.Fatalf("%s: %v and not %v", what, after[i], before[i])
		}
	}
}

func TestThreeYearsKeepEveryCountAndSum(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	s.fillThreeYears()
	trades, days := s.fingerprint("mkt.trades"), s.fingerprint("mkt.preserved_days WHERE day = '2026-12-20'")
	report := s.convert()
	if got := strings.Join(report.Renamed, " "); got != strings.Join(oldTables, " ") {
		t.Fatal(got)
	}
	latest := func(table, time, columns string) string {
		return "(SELECT toYYYYMM(" + time + ") AS month, " + columns + " FROM (SELECT * FROM " + s.archive + "." + table + " ORDER BY _version DESC LIMIT 1 BY storage_key))"
	}
	s.same("klines",
		"SELECT month, count() AS n, sum(toFloat64(v)) AS volume, countIf(u IS NULL) AS unknown, countIf(done) AS complete, max(version) AS version FROM "+
			latest("klines_1m", "open_time", "toFloat64(volume_native) AS v, quote_volume_usd AS u, complete AS done, _version AS version")+" GROUP BY month ORDER BY month",
		"SELECT toYYYYMM(open_time) AS month, count() AS n, sum(toFloat64(volume_native)) AS volume, countIf(volume_usd IS NULL) AS unknown, countIf(complete) AS complete, max(_version) AS version FROM mkt.klines_1m FINAL GROUP BY month ORDER BY month")
	s.same("flow bars",
		"SELECT month, count() AS n, round(sum(q), 6) AS bought, sum(n_buy) AS trades, countIf(h IS NULL) AS quiet FROM "+
			latest("flow_bars_1m", "minute_start", "toFloat64(buy_qty) AS q, n_buy, h")+" GROUP BY month ORDER BY month",
		"SELECT toYYYYMM(minute_start) AS month, count() AS n, round(sum(toFloat64(buy_qty)), 6) AS bought, sum(n_buy) AS trades, countIf(h IS NULL AND l IS NULL) AS quiet FROM mkt.flow_bars_1m FINAL GROUP BY month ORDER BY month")
	s.same("liquidations",
		"SELECT month, count() AS n, sum(q) AS closed FROM "+latest("liq_obs", "ts", "toFloat64(qty_native) AS q")+" GROUP BY month ORDER BY month",
		"SELECT toYYYYMM(ts) AS month, count() AS n, sum(toFloat64(qty_native)) AS closed FROM mkt.liq_obs FINAL GROUP BY month ORDER BY month")
	for metric, old := range map[string][3]string{
		"OI":               {"oi_obs", "ts", "oi_native"},
		"FUNDING_SETTLED":  {"funding_obs", "as_of", "if(kind = 'SETTLED', rate, NULL)"},
		"FUNDING_ESTIMATE": {"funding_obs", "as_of", "if(kind = 'CURRENT_ESTIMATE', rate, NULL)"},
		"VOLUME_24H":       {"tickers_24h", "ts", "volume_native"},
	} {
		s.same(metric,
			"SELECT month, count() AS n, round(sum(v), 9) AS total FROM "+latest(old[0], old[1], "toFloat64("+old[2]+") AS v")+" WHERE v IS NOT NULL GROUP BY month ORDER BY month",
			"SELECT toYYYYMM(ts) AS month, count() AS n, round(sum(toFloat64(value)), 9) AS total FROM mkt.readings FINAL WHERE metric = '"+metric+"' GROUP BY month ORDER BY month")
	}
	if got := s.value("SELECT groupArray((metric, source, n)) FROM (SELECT metric, source, count() AS n FROM mkt.readings FINAL WHERE metric IN ('MARK', 'INDEX') GROUP BY ALL ORDER BY ALL)"); got !=
		"[('INDEX','rest:okx.swap.open-interest',625),('INDEX','ws:bybit.perp_linear.unrecorded',1875),('MARK','rest:okx.swap.open-interest',1250),('MARK','ws:bybit.perp_linear.unrecorded',1875),('MARK','ws:okx.spot.unrecorded',1875)]" {
		t.Fatal(got)
	}
	if got := s.value("SELECT (o, h, l, sum_sq_qty) FROM mkt.klines_1m AS k FINAL JOIN mkt.flow_bars_1m AS f FINAL ON k.open_time = f.minute_start WHERE k.open_time = '2023-12-25 01:00:00'"); got !=
		"(1.000000000000000002,100,0.0000001,1.111111111111111111111111111111111111)" {
		t.Fatal(got)
	}
	if s.fingerprint("mkt.trades") != trades || s.fingerprint("mkt.preserved_days WHERE day = '2026-12-20'") != days {
		t.Fatal("trades or preserved days changed")
	}
	if s.value("SELECT count() FROM mkt.book_summaries") != "0" || s.value("SELECT count() FROM "+s.archive+".book_summaries") == "0" {
		t.Fatal("book summaries were copied")
	}
	checkReport(t, report)
}

func checkReport(t *testing.T, report ch.Report) {
	t.Helper()
	rows := map[string][3]uint64{}
	months := map[string]int{}
	for _, m := range report.Months {
		sum := rows[m.Table]
		rows[m.Table] = [3]uint64{sum[0] + m.Old, sum[1] + m.Converted, sum[2] + m.New}
		months[m.Table]++
	}
	want := map[string][3]uint64{
		"klines_1m": {3750, 3750, 3750}, "flow_bars_1m": {3750, 3750, 3750}, "liq_obs": {7500, 7500, 7500},
		"oi_obs": {3750, 3750, 5625}, "funding_obs": {3750, 3750, 3750}, "tickers_24h": {3750, 3750, 8125},
	}
	for table, sums := range want {
		if rows[table] != sums || months[table] != 37 {
			t.Errorf("%s: %v in %d months", table, rows[table], months[table])
		}
	}
	if len(report.Sums) == 0 || len(report.NotConverted) != 0 {
		t.Errorf("%d sums, not converted: %+v", len(report.Sums), report.NotConverted)
	}
	for _, sum := range report.Sums {
		if diff := sum.Old - sum.New; diff > 1e-6 || diff < -1e-6 {
			t.Errorf("%+v", sum)
		}
	}
}

func TestWhatCannotBeConvertedIsListed(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	at := func(minutes int) time.Time { return noon.Add(time.Duration(minutes) * time.Minute) }
	s.insert("klines_1m",
		kline("okx:spot:A", at(0), 1, nil),
		kline("okx:spot:A", at(1), 1, map[string]any{"o": "broken"}),
		kline("okx:spot:A", at(2), 1, map[string]any{"o": "NaN"}),
		kline("okx:spot:A", at(3), 1, map[string]any{"c": nil}),
		kline("okx:spot:A", at(4), 1, map[string]any{"quote_volume_usd": "unknown"}),
		kline("okx:spot:A", at(5), 1, map[string]any{"interval_s": 3600}),
		kline("okx:spot:A", at(6), 1, map[string]any{"h": "1E+70"}),
		kline("okx:spot:B", at(7), 1, map[string]any{"token_id": nil, "recorded_at": nil, "complete": nil}),
	)
	stamp := clickhouse.Time(noon)
	common := func(key string, fields map[string]any) string {
		return line(map[string]any{"storage_key": key, "instrument_id": "bybit:perp_linear:A", "token_id": "t", "recorded_at": stamp, "_version": 1}, fields)
	}
	s.insert("oi_obs",
		common("a", map[string]any{"metric_key": "bybit.linear.open-interest", "ts": stamp, "ts_prec": "BUCKET(300s)", "ts_bucket_anchor": "UNSPECIFIED", "oi_native": "5", "ts_bucket_size_s": "300"}),
		common("b", map[string]any{"metric_key": "binance.usdm.openInterestHist", "ts": stamp, "ts_prec": "BUCKET(300s)", "ts_bucket_anchor": "END", "oi_native": "6", "ts_bucket_size_s": "300.0"}),
	)
	s.insert("funding_obs",
		common("a", map[string]any{"metric_key": "bybit.linear.funding", "kind": "PREDICTED", "as_of": stamp, "rate": "1"}),
		common("b", map[string]any{"metric_key": "bybit.linear.funding", "kind": "SETTLED", "as_of": stamp, "rate": "1", "as_of_prec": "EXACT",
			"source_observations": `{"PUBLIC_REST":{"rate":"1","source_path":"bybit.linear:rest:funding"},"ARCHIVE":{"rate":0.00025,"source_path":"bybit.linear:rest:funding"},"WEBSOCKET":{"rate":"2","interval_h":"8","source_path":"bybit.linear:websocket:funding","as_of_prec":"COLLECTION_ONLY"}}`}),
	)
	s.insert("tickers_24h",
		common("a", map[string]any{"ts": stamp, "last": "1", "volume_usd": "77"}),
		common("b", map[string]any{"ts": clickhouse.Time(noon.Add(time.Second)), "mark_price": "1", "volume_usd": "78"}),
	)
	s.insert("liq_obs", common("a", map[string]any{"ts": stamp, "qty_native": "5"}), common("b", map[string]any{"ts": stamp, "side": "LONG_LIQ", "qty_native": "5", "instrument_id": nil}))
	s.insert("flow_bars_1m", common("a", map[string]any{"minute_start": stamp, "buy_qty": "1", "sell_qty": "1", "n_buy": -1, "n_sell": 1, "sum_sq_qty": "1", "complete": true}))
	report := s.convert()
	var got []string
	for _, f := range report.NotConverted {
		got = append(got, strings.Join([]string{f.Table, f.Column, f.Reason, f.Effect, f.Instrument, record.PyStr(int64(f.Rows)), f.Example}, "|"))
	}
	want := []string{
		"flow_bars_1m|n_buy|the value is not a count from 0 to 4294967295|the row is not converted|bybit:perp_linear:A|1|-1",
		"funding_obs|source_observations|a second observation of the same source and time|the row is not converted|bybit:perp_linear:A|1|rest:bybit.linear.funding",
		"funding_obs|ts|the kind of funding is unknown|the row is not converted|bybit:perp_linear:A|1|PREDICTED",
		"klines_1m|c|a required value is missing|the row is not converted|okx:spot:A|1|",
		"klines_1m|complete|no complete flag is stored|a default is stored|okx:spot:B|1|",
		"klines_1m|h|the number is too large for the column|the row is not converted|okx:spot:A|1|1E+70",
		"klines_1m|interval_s|the candle is not one minute long|the row is not converted|okx:spot:A|1|3600",
		"klines_1m|o|the text is not a number|the row is not converted|okx:spot:A|2|broken",
		"klines_1m|recorded_at|no recorded_at is stored|a default is stored|okx:spot:B|1|",
		"klines_1m|token_id|no token_id is stored|a default is stored|okx:spot:B|1|",
		"klines_1m|volume_usd|the text is not a number|the value is stored as NULL|okx:spot:A|1|unknown",
		"liq_obs|instrument_id|no instrument_id is stored|the row is not converted||1|",
		"liq_obs|side|a required value is missing|the row is not converted|bybit:perp_linear:A|1|",
		"oi_obs|ts|the venue did not say which edge of the interval the time is|the row is not converted|bybit:perp_linear:A|1|OI",
		"tickers_24h|ts|the row holds no mark price, index price or native volume|the row is not converted|bybit:perp_linear:A|1|",
		"tickers_24h|volume_usd|a USD volume without a native volume|the value is not converted|bybit:perp_linear:A|2|77",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if first := report.NotConverted[7]; first.First != "2026-11-03T12:01:00.000000Z" || first.Last != "2026-11-03T12:02:00.000000Z" {
		t.Fatalf("%+v", first)
	}
	for _, m := range report.Months {
		if m.Table == "klines_1m" && (m.Old != 8 || m.Converted != 3 || m.New != 3) || m.Table == "funding_obs" && (m.Old != 2 || m.Converted != 1 || m.New != 2) {
			t.Errorf("%+v", m)
		}
	}
	if got := s.value("SELECT groupArray((metric, source, value, interval_h, ts_bucket_s)) FROM (SELECT * FROM mkt.readings FINAL ORDER BY metric, source)"); got !=
		"[('FUNDING_SETTLED','rest:bybit.linear.funding',1,NULL,NULL),('FUNDING_SETTLED','ws:bybit.linear.funding@received',2,8,NULL),('MARK','rest:bybit.perp_linear.unrecorded',1,NULL,NULL),('OI','rest:binance.usdm.openInterestHist',6,NULL,300)]" {
		t.Fatal(got)
	}
	if got := s.value("SELECT (token_id, complete, recorded_at) FROM mkt.klines_1m FINAL WHERE instrument_id = 'okx:spot:B'"); got != "('',false,'2026-11-03T12:07:00.000000Z')" {
		t.Fatal(got)
	}
	s.verify()
}

func TestADayIsCopiedInPiecesWithTheSameResult(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	s.exec("INSERT INTO mkt.liq_obs (storage_key, instrument_id, token_id, ts, side, price, qty_native, recorded_at, _version)" +
		" SELECT toString(number), 'okx:perp_linear:A', 't', toDateTime64('2026-11-03 00:00:00', 6, 'UTC') + intDiv(number, 3) * 107.5, 'LONG_LIQ', '1', '2', now64(6), 1 FROM numbers(2400)")
	s.convert(func(d *ch.Deps) { d.ChunkRows = 100 })
	pieces := s.fingerprint("mkt.liq_obs FINAL")
	if !strings.HasPrefix(pieces, "2400:") {
		t.Fatal(pieces)
	}
	again := s.convert(func(d *ch.Deps) { d.ChunkRows = 1000 })
	if len(again.Renamed) != 0 || len(again.Months) != 1 || again.Months[0].New != 2400 || s.value("SELECT count() FROM mkt.liq_obs") != "2400" {
		t.Fatalf("%+v", again)
	}
	s.exec("TRUNCATE TABLE mkt.liq_obs")
	s.convert()
	if whole := s.fingerprint("mkt.liq_obs FINAL"); whole != pieces {
		t.Fatal(whole, pieces)
	}
}
