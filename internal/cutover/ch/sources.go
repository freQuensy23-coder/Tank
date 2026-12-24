package ch

import "strconv"

const (
	reasonTooLarge    = "the number is too large for the column"
	reasonNotNumber   = "the text is not a number"
	reasonNoValue     = "a required value is missing"
	reasonNotCount    = "the value is not a count from 0 to 4294967295"
	reasonNoToken     = "no token_id is stored"
	reasonNoRecorded  = "no recorded_at is stored"
	reasonNoComplete  = "no complete flag is stored"
	reasonNoInstr     = "no instrument_id is stored"
	reasonInterval    = "the candle is not one minute long"
	reasonEdge        = "the venue did not say which edge of the interval the time is"
	reasonKind        = "the kind of funding is unknown"
	reasonSameSource  = "a second observation of the same source and time"
	reasonNoReading   = "the row holds no mark price, index price or native volume"
	reasonNoNative    = "a USD volume without a native volume"
	reasonBadTime     = "the text is not a time"
	reasonBadInterval = "the length of the interval is not a number of seconds"

	effectDropped  = "the row is not converted"
	effectNull     = "the value is stored as NULL"
	effectReplaced = "a default is stored"
	effectLost     = "the value is not converted"
)

type column struct {
	name, kind, value, sum string
}

type problem struct {
	when, column, reason, example, effect string
}

type source struct {
	table, time, target string
	identity            []string
	raw                 []string
	layers              []string
	columns             []column
	problems            []problem
	prices, squares     []string
}

type target struct {
	name, time, series string
	columns            []column
	sources            []source
}

func (p problem) entry() string {
	return "if(" + p.when + ", ('" + p.column + "', " + p.reason + ", ifNull(toString(" + p.example + "), ''), '" + p.effect + "'), ('', '', '', ''))"
}

func text(value string) string { return "'" + value + "'" }

func (s *source) add(name, kind, value string) {
	s.columns = append(s.columns, column{name: name, kind: kind, value: value})
}

func (s *source) report(when, column, reason, example, effect string) {
	s.problems = append(s.problems, problem{when, column, reason, example, effect})
}

func (s *source) number(name, raw string, scale int, required bool) {
	kind, list, array := "Decimal(76, 18)", &s.prices, "n_prices"
	if scale == squareScale {
		kind, list, array = "Decimal(76, 36)", &s.squares, "n_squares"
	}
	*list = append(*list, raw)
	s.columns = append(s.columns, column{name: name, kind: kind, value: array + "[" + strconv.Itoa(len(*list)) + "]", sum: raw})
	effect := effectNull
	if required {
		effect = effectDropped
		s.report("isNull("+raw+")", name, text(reasonNoValue), "''", effect)
	}
	s.report("isNotNull("+raw+") AND isNull("+name+")", name, numberReason(raw), raw, effect)
}

func (s *source) count(name, raw string) {
	s.columns = append(s.columns, column{name: name, kind: "UInt32", value: "accurateCastOrNull(" + raw + ", 'UInt32')", sum: "toString(" + raw + ")"})
	s.report("isNull("+raw+")", name, text(reasonNoValue), "''", effectDropped)
	s.report("isNotNull("+raw+") AND isNull("+name+")", name, text(reasonNotCount), raw, effectDropped)
}

func (s *source) instrument(venue string) {
	s.add("instrument_id", "String", "ifNull(r_instrument_id, '')")
	s.add("token_id", "String", "ifNull(r_token_id, '')")
	s.add("venue", "String", venue)
	s.report("instrument_id = ''", "instrument_id", text(reasonNoInstr), "''", effectDropped)
	s.report("isNull(r_token_id)", "token_id", text(reasonNoToken), "''", effectReplaced)
}

func (s *source) written(recorded string) {
	s.add("recorded_at", "DateTime64(6, 'UTC')", "coalesce("+recorded+", r_received_ts, k_time)")
	s.add("_version", "UInt64", "r__version")
	s.report("isNull("+recorded+")", "recorded_at", text(reasonNoRecorded), "''", effectReplaced)
}

func (s *source) flag(name, raw string) {
	s.add(name, "Bool", "ifNull("+raw+", false)")
	s.report("isNull("+raw+")", name, text(reasonNoComplete), "''", effectReplaced)
}

const venueOfInstrument = "splitByChar(':', ifNull(r_instrument_id, ''))[1]"

func klines() source {
	s := source{
		table: "klines_1m", time: "open_time", target: "klines_1m", identity: []string{"instrument_id", "open_time"},
		raw: []string{
			"instrument_id", "token_id", "venue", "interval_s", "o", "h", "l", "c", "volume_native", "quote_volume_usd",
			"quote_usd_rate", "complete", "recorded_at", "received_ts", "_version",
		},
	}
	s.instrument("ifNull(nullIf(r_venue, ''), " + venueOfInstrument + ")")
	s.add("open_time", "DateTime64(6, 'UTC')", "k_time")
	for _, name := range []string{"o", "h", "l", "c", "volume_native"} {
		s.number(name, "r_"+name, priceScale, true)
	}
	s.number("volume_usd", "r_quote_volume_usd", priceScale, false)
	s.number("quote_usd_rate", "r_quote_usd_rate", priceScale, false)
	s.flag("complete", "r_complete")
	s.written("r_recorded_at")
	s.report("ifNull(r_interval_s, 60) != 60", "interval_s", text(reasonInterval), "r_interval_s", effectDropped)
	return s
}

func flowBars() source {
	copied := []string{"size_buckets", "boundary_segments", "reference_points", "last_trade", "first_trade_id", "last_trade_id"}
	s := source{
		table: "flow_bars_1m", time: "minute_start", target: "flow_bars_1m", identity: []string{"instrument_id", "minute_start"},
		raw: append([]string{
			"instrument_id", "token_id", "venue", "buy_qty", "sell_qty", "buy_usd", "sell_usd", "n_buy", "n_sell", "sum_sq_qty",
			"h", "l", "c", "complete", "gap_reason", "recorded_at", "received_ts", "_version",
		}, copied...),
	}
	s.instrument("ifNull(nullIf(r_venue, ''), " + venueOfInstrument + ")")
	s.add("minute_start", "DateTime64(6, 'UTC')", "k_time")
	s.number("buy_qty", "r_buy_qty", priceScale, true)
	s.number("sell_qty", "r_sell_qty", priceScale, true)
	s.number("buy_usd", "r_buy_usd", priceScale, false)
	s.number("sell_usd", "r_sell_usd", priceScale, false)
	s.count("n_buy", "r_n_buy")
	s.count("n_sell", "r_n_sell")
	s.number("sum_sq_qty", "r_sum_sq_qty", squareScale, true)
	for _, name := range []string{"h", "l", "c"} {
		s.number(name, "r_"+name, priceScale, false)
	}
	for _, name := range append(copied, "gap_reason") {
		s.add(name, "String", "r_"+name)
	}
	s.flag("complete", "r_complete")
	s.written("r_recorded_at")
	return s
}

func liquidations() source {
	s := source{
		table: "liq_obs", time: "ts", target: "liq_obs", identity: []string{"storage_key", "ts"},
		raw: []string{
			"storage_key", "instrument_id", "token_id", "side", "price", "qty_native", "notional_usd", "coverage",
			"recorded_at", "received_ts", "_version",
		},
		layers: []string{
			decimal("r_price", priceScale) + " AS n_price, " + decimal("r_qty_native", priceScale) + " AS n_qty",
			"row_number() OVER (PARTITION BY r_instrument_id, k_time, r_side, n_price, n_qty ORDER BY r_recorded_at, r_storage_key) AS n_position",
		},
	}
	s.instrument(venueOfInstrument)
	s.add("ts", "DateTime64(6, 'UTC')", "k_time")
	s.add("event_hash", "String", "lower(hex(SHA256(concat(ifNull(r_instrument_id, ''), '|', formatDateTime(k_time, '%Y-%m-%d %H:%i:%S.%f'), '|', "+
		"ifNull(r_side, ''), '|', ifNull(toString(n_price), ''), '|', ifNull(toString(n_qty), ''), '|', toString(n_position)))))")
	s.add("side", "String", "ifNull(r_side, '')")
	s.report("side = ''", "side", text(reasonNoValue), "''", effectDropped)
	s.number("price", "r_price", priceScale, false)
	s.number("qty_native", "r_qty_native", priceScale, true)
	s.number("notional_usd", "r_notional_usd", priceScale, false)
	s.add("complete_feed", "Bool", "ifNull(r_coverage, '') = 'COMPLETE'")
	s.written("r_recorded_at")
	return s
}

func reading(value string) string {
	return "CAST(" + value + ", 'Tuple(metric String, value Nullable(String), value_usd Nullable(String), interval_h Nullable(String), " +
		"funding_time Nullable(String), bucket Nullable(String), source String, recorded_at Nullable(DateTime64(6, \\'UTC\\')), wrong String)')"
}

const (
	eachItem    = "arrayJoin(arrayEnumerate(n_items)) AS n_part, n_items[n_part] AS i"
	eachReading = "i.metric AS v_metric, i.value AS v_value, " +
		"i.value_usd AS v_value_usd, i.interval_h AS v_interval_h, i.funding_time AS v_funding_time, i.bucket AS v_bucket, " +
		"i.source AS v_source, i.recorded_at AS v_recorded_at, i.wrong AS v_wrong"
)

func (s *source) reading() {
	s.instrument(venueOfInstrument)
	s.add("metric", "String", "v_metric")
	s.add("ts", "DateTime64(6, 'UTC')", "k_time")
	s.add("source", "String", "v_source")
	s.number("value", "v_value", priceScale, true)
	s.number("value_usd", "v_value_usd", priceScale, false)
	s.number("interval_h", "v_interval_h", priceScale, false)
	s.add("funding_time", "DateTime64(6, 'UTC')", "parseDateTime64BestEffortOrNull(v_funding_time, 6, 'UTC')")
	s.report("isNotNull(v_funding_time) AND isNull(funding_time)", "funding_time", text(reasonBadTime), "v_funding_time", effectNull)
	s.add("ts_bucket_s", "UInt32", wholeNumber("v_bucket"))
	s.report("isNotNull(v_bucket) AND isNull(ts_bucket_s)", "ts_bucket_s", text(reasonBadInterval), "v_bucket", effectNull)
	s.written("v_recorded_at")
	s.report("v_wrong != ''", "ts", "v_wrong", "v_metric", effectDropped)
}

func received(path, when string) string {
	return "concat(" + path + ", if(" + when + ", '@received', ''))"
}

func openInterest() source {
	from := func(when string) string { return received("concat('rest:', r_metric_key)", when) }
	item := func(metric, value, usd, bucket, source string) string {
		return reading("('" + metric + "', " + value + ", " + usd + ", NULL, NULL, " + bucket + ", " + source + ", r_recorded_at, n_wrong)")
	}
	own := "NOT (ifNull(r_ts_prec, 'EXACT') = 'EXACT' OR startsWith(ifNull(r_ts_prec, ''), 'BUCKET('))"
	s := source{
		table: "oi_obs", time: "ts", target: "readings", identity: []string{"instrument_id", "metric_key", "ts"},
		raw: []string{
			"instrument_id", "metric_key", "token_id", "oi_native", "oi_usd", "mark_price", "index_price", "ts_prec", "ts_bucket_size_s", "ts_bucket_anchor", "recorded_at", "received_ts", "_version",
		},
		layers: []string{
			"if(startsWith(ifNull(r_ts_prec, ''), 'BUCKET(') AND ifNull(r_ts_bucket_anchor, '') != 'END' OR " +
				"ifNull(r_ts_bucket_anchor, 'END') != 'END', '" + reasonEdge + "', '') AS n_wrong",
			"arrayConcat([" + item("OI", "r_oi_native", "r_oi_usd", "r_ts_bucket_size_s", from(own)) + "], " +
				"if(isNull(r_mark_price), [], [" + item("MARK", "r_mark_price", "NULL", "NULL", from(own)) + "]), " +
				"if(isNull(r_index_price), [], [" + item("INDEX", "r_index_price", "NULL", "NULL", from(own)) + "])) AS n_items",
			eachItem,
			eachReading,
		},
	}
	s.reading()
	return s
}

func tickerSource(field string) string {
	at := func(name string) string {
		return "JSONExtractString(ifNull(r_field_sources, ''), '" + field + "', '" + name + "')"
	}
	parts := "splitByChar(':', " + at("source_path") + ")"
	captured := "firstNonDefault(" + at("capture_source") + ", " + at("legacy_capture_source") + ", ifNull(r_capture_source, ''))"
	path := "if(length(" + parts + ") = 3, " +
		"concat(if(" + parts + "[2] = 'websocket', 'ws:', 'rest:'), " + parts + "[1], '.', " + parts + "[3]), " +
		"concat(if(" + captured + " = 'WEBSOCKET', 'ws:', 'rest:'), splitByChar(':', r_instrument_id)[1], '.', splitByChar(':', r_instrument_id)[2], '.unrecorded'))"
	sameTime := "ifNull(parseDateTime64BestEffortOrNull(" + at("as_of") + ", 6, 'UTC') = k_time, true)"
	precision := "if(" + sameTime + ", firstNonDefault(" + at("as_of_prec") + ", ifNull(r_ts_prec, ''), 'EXACT'), " +
		"firstNonDefault(ifNull(r_ts_prec, ''), " + at("as_of_prec") + ", 'EXACT'))"
	return received(path, precision+" != 'EXACT' OR ifNull(k_time = r_received_ts, false)")
}

func tickers() source {
	item := func(metric, value, usd, field string) string {
		return "if(isNull(" + value + "), [], [" + reading("('"+metric+"', "+value+", "+usd+", NULL, NULL, NULL, "+tickerSource(field)+", r_recorded_at, '')") + "])"
	}
	s := source{
		table: "tickers_24h", time: "ts", target: "readings", identity: []string{"instrument_id", "ts"},
		raw: []string{
			"instrument_id", "token_id", "capture_source", "mark_price", "index_price", "volume_native", "volume_usd", "field_sources",
			"ts_prec", "recorded_at", "received_ts", "_version",
		},
		layers: []string{
			"arrayConcat(" + item("MARK", "r_mark_price", "NULL", "mark_price") + ", " +
				item("INDEX", "r_index_price", "NULL", "index_price") + ", " +
				item("VOLUME_24H", "r_volume_native", "r_volume_usd", "volume_native") + ") AS n_found",
			"if(empty(n_found), [" + reading("('', '0', NULL, NULL, NULL, NULL, '', r_recorded_at, '"+reasonNoReading+"')") + "], n_found) AS n_items",
			eachItem,
			eachReading,
		},
	}
	s.reading()
	s.report("n_part = 1 AND isNull(r_volume_native) AND isNotNull(r_volume_usd)", "volume_usd", text(reasonNoNative), "r_volume_usd", effectLost)
	return s
}

func funding() source {
	at := func(name string) string { return "JSONExtractString(o.2, '" + name + "')" }
	fundingSource := func(path, key, precision string) string {
		parts := "splitByChar(':', " + path + ")"
		plain := "if(length(" + parts + ") = 3, concat(if(" + parts + "[2] = 'websocket', 'ws:', 'rest:'), " + parts + "[1], '.', " + parts + "[3]), " +
			"concat(if(" + key + " = 'WEBSOCKET', 'ws:', 'rest:'), ifNull(nullIf(r_metric_key, ''), concat(splitByChar(':', r_instrument_id)[1], '.funding'))))"
		return received(plain, "ifNull(nullIf("+precision+", ''), 'EXACT') != 'EXACT'")
	}
	metric := "multiIf(r_kind = 'SETTLED', 'FUNDING_SETTLED', r_kind = 'CURRENT_ESTIMATE', 'FUNDING_ESTIMATE', r_kind)"
	number := func(name string) string {
		raw := "JSONExtractRaw(o.2, '" + name + "')"
		return "if(startsWith(" + raw + ", '\"'), " + at(name) + ", nullIf(nullIf(" + raw + ", 'null'), ''))"
	}
	s := source{
		table: "funding_obs", time: "as_of", target: "readings", identity: []string{"instrument_id", "kind", "as_of"},
		raw: []string{
			"instrument_id", "kind", "token_id", "metric_key", "rate", "interval_h", "funding_time", "as_of_prec", "capture_source",
			"primary_source", "source_path", "source_observations", "recorded_at", "received_ts", "_version",
		},
		layers: []string{
			"arrayMap(o -> " + reading("("+metric+", "+number("rate")+", NULL, "+number("interval_h")+", nullIf("+at("funding_time")+", ''), NULL, "+
				fundingSource(at("source_path"), "o.1", at("as_of_prec"))+
				", ifNull(parseDateTime64BestEffortOrNull("+at("recorded_at")+", 6, 'UTC'), r_recorded_at), if(r_kind IN ('SETTLED', 'CURRENT_ESTIMATE'), '', '"+reasonKind+"'))") +
				", arraySort(o -> (o.1 != coalesce(r_primary_source, r_capture_source, if(r_kind = 'SETTLED', 'PUBLIC_REST', 'WEBSOCKET')), o.1), " +
				"arrayFilter(o -> JSONHas(o.2, 'rate'), JSONExtractKeysAndValuesRaw(ifNull(r_source_observations, ''))))) AS n_observed",
			reading("("+metric+", r_rate, NULL, r_interval_h, if(isNull(r_funding_time), NULL, formatDateTime(assumeNotNull(r_funding_time), '%Y-%m-%d %H:%i:%S.%f')), NULL, "+
				fundingSource("ifNull(r_source_path, '')", "coalesce(r_primary_source, r_capture_source, '')", "ifNull(r_as_of_prec, '')")+
				", r_recorded_at, if(r_kind IN ('SETTLED', 'CURRENT_ESTIMATE'), '', '"+reasonKind+"'))") + " AS n_own",
			"if(has(arrayMap(x -> x.source, n_observed), n_own.source), n_observed, arrayPushBack(n_observed, n_own)) AS n_items, " +
				"arrayEnumerateUniq(arrayMap(x -> x.source, n_items)) AS n_turns",
			eachItem,
			eachReading,
		},
	}
	s.reading()
	s.report("n_turns[n_part] > 1", "source_observations", text(reasonSameSource), "v_source", effectDropped)
	return s
}
