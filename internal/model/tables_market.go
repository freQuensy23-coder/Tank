package model

func marketTables() []TableSpec {
	return []TableSpec{
		{Name: BackfillRuns, Columns: columns(`
			anchor* timestamptz, backfill_id text!, code_version text, config_version text, event_id text,
			finished_at* timestamptz, instrument_id text, reason text, received_ts* timestamptz,
			recorded_at* timestamptz, started_at* timestamptz, status text, token_id text, result jsonb,
			semantic_fingerprint text
		`)},
		{Name: BookSummaries, ClickHouse: true, Columns: columns(`
			best_ask numeric, best_bid numeric, code_version text, config_version text,
			confirmation_observed_at* timestamptz, exchange_ts* timestamptz!, gap_reason text,
			instrument_id text!, integrity_method text, integrity_ok boolean, levels_received bigint,
			metric_key text, mid numeric, quote_asset text, quote_usd_rate numeric,
			raw_levels_range_pct numeric, raw_levels_scope text, received_ts* timestamptz,
			recorded_at* timestamptz, second_path_confirmed boolean, second_path_reason text,
			spread_bps numeric, token_id text, depth jsonb, bids jsonb, asks jsonb, range_covered_pct jsonb,
			independent_rest jsonb, semantic_fingerprint text
		`)},
		{Name: CaptureGaps, Columns: columns(`
			code_version text, config_version text, end* timestamptz, gap_id text!, instrument_id text,
			kind text, observed_at* timestamptz, reason text, received_ts* timestamptz,
			recorded_at* timestamptz, start* timestamptz, status text, token_id text, semantic_fingerprint text
		`)},
		{Name: CaptureRequests, Columns: columns(`
			budget_s numeric, code_version text, config_version text, deadline* timestamptz, end* timestamptz,
			event_id text, finished_at* timestamptz, kind text, reason text, recorded_at* timestamptz,
			request_id text!, requested_at* timestamptz, result jsonb, semantic_fingerprint text,
			start* timestamptz, started_at* timestamptz, status text, token_id text, writer text, request jsonb
		`)},
		{Name: CaptureStreams, Columns: columns(`
			code_version text, config_version text, connected_since* timestamptz, detail jsonb, endpoint text,
			instrument_id text!, last_message_at* timestamptz, last_trade_id text, last_trade_ts* timestamptz,
			market_type text, recent_polls jsonb, recorded_at* timestamptz, sealed_through* timestamptz,
			semantic_fingerprint text, state text, stream text!, token_id text, updated_at* timestamptz,
			venue text, watermark_ts* timestamptz, writer text
		`)},
		{Name: FlowBars, ClickHouse: true, Columns: columns(`
			backfill_verified boolean, bar_version bigint, buy_qty numeric, buy_usd numeric, c numeric,
			capture_method text, code_version text, complete boolean, config_version text, first_trade_id text,
			gap_reason text, h numeric, instrument_id text!, l numeric, last_trade_id text, market_type text,
			minute_start* timestamptz!, n_buy bigint, n_sell bigint, notional_reason text, o numeric,
			quote_asset text, quote_volume numeric, received_ts* timestamptz, recorded_at* timestamptz,
			revised boolean, sell_qty numeric, sell_usd numeric, source_archive text, sum_sq_qty numeric,
			token_id text, trade_aggregation text, venue text, volume_usd numeric, vwap numeric,
			zero_trade_minute boolean, size_buckets jsonb, null_reasons jsonb, capture_proof jsonb,
			first_trade jsonb, last_trade jsonb, boundary_segments jsonb, reference_points jsonb,
			semantic_fingerprint text
		`)},
		{Name: FundingRates, ClickHouse: true, Columns: columns(`
			as_of* timestamptz!, capture_source text, code_version text, config_version text,
			funding_time* timestamptz, instrument_id text!, interval_h numeric, kind text!, metric_key text,
			primary_source text, rate numeric, rate_8h_eq numeric, received_ts* timestamptz,
			recorded_at* timestamptz, semantic_confidence text, source_archive text, source_path text,
			token_id text, source_observations jsonb, source_disagreement jsonb, semantic_fingerprint text,
			null_reasons jsonb
		`)},
		{Name: HotTokens, Columns: columns(`
			code_version text, config_version text, event_id text!, expires_at* timestamptz, instrument_id text,
			priority bigint, received_ts* timestamptz, recorded_at* timestamptz, since* timestamptz,
			token_id text!, semantic_fingerprint text
		`)},
		{Name: Klines, ClickHouse: true, Columns: columns(`
			c numeric, code_version text, complete boolean, config_version text, h numeric, instrument_id text!,
			interval_s bigint, l numeric, market_type text, n_trades bigint, o numeric, open_time* timestamptz!,
			quote_asset text, quote_usd_rate numeric, quote_usd_rate_as_of* timestamptz, quote_volume numeric,
			quote_volume_method text, quote_volume_usd numeric, quote_volume_usd_reason text,
			received_ts* timestamptz, recorded_at* timestamptz, source_archive text, taker_buy_native numeric,
			taker_buy_quote numeric, token_id text, venue text, volume_native numeric, semantic_fingerprint text
		`)},
		{Name: Liquidations, Serial: true, ClickHouse: true, Columns: columns(`
			id bigint, code_version text, config_version text, coverage text, instrument_id text,
			metric_key text, notional_usd numeric, price numeric, price_kind text, qty_native numeric,
			received_ts* timestamptz, recorded_at* timestamptz, side text, token_id text, ts* timestamptz!,
			usd_reason text, null_reasons jsonb, semantic_fingerprint text
		`)},
		{Name: OpenInterest, ClickHouse: true, Columns: columns(`
			code_version text, config_version text, gap_reason text, index_as_of* timestamptz,
			index_price numeric, instrument_id text!, mark_as_of* timestamptz, mark_price numeric,
			metric_key text!, oi_native numeric, oi_usd numeric, oi_usd_reason text, raw_unit text,
			raw_value numeric, received_ts* timestamptz, recorded_at* timestamptz, semantic_confidence text,
			sidedness text, source_archive text, synchronized_eligible boolean, timestamp_precision text,
			token_id text, ts* timestamptz!, ts_bucket_size_s numeric, ts_bucket_anchor text,
			semantic_fingerprint text
		`)},
		{Name: SupplyObs, Columns: columns(`
			available boolean, chain text, classification_required boolean, code_version text,
			config_version text, fee_scope text, instrument_id text, kind text, reason text,
			received_ts* timestamptz, recorded_at* timestamptz, token_id text,
			transfer_queries_succeeded bigint, ts* timestamptz, unlocks jsonb, flows jsonb,
			coverage_errors jsonb, balances jsonb, pools jsonb, series jsonb, metrics jsonb, protocols jsonb,
			identity_evidence jsonb, inference_limits text[], unsupported_venues text[],
			semantic_fingerprint text
		`)},
		{Name: Tickers, ClickHouse: true, Columns: columns(`
			capture_source text, code_version text, config_version text, index_as_of* timestamptz,
			index_price numeric, index_reason text, instrument_id text!, kind text, last numeric,
			mark_as_of* timestamptz, mark_price numeric, quote_asset text, quote_volume numeric,
			received_ts* timestamptz, recorded_at* timestamptz, source_provenance_complete boolean,
			token_id text, ts* timestamptz!, usd_reason text, volume_native numeric, volume_usd numeric,
			field_sources jsonb, unclocked_components jsonb, capture_sources text[], semantic_fingerprint text
		`)},
		{Name: Unlocks, Columns: columns(`
			code_version text, config_version text, date* timestamptz, instrument_id text, kind text,
			label text, observed_at* timestamptz, qty numeric, received_ts* timestamptz,
			recorded_at* timestamptz, sale_inferred boolean, token_id text, semantic_fingerprint text,
			evidence_mode text, schedule_as_of* timestamptz
		`)},
	}
}
