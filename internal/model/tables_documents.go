package model

func documentTables() []TableSpec {
	return []TableSpec{
		{Name: Calls, Columns: columns(`
			call_id text!, event_id text, token_id text, opened_by_alert text, opened_by_version integer,
			opened_at* timestamptz, entry_ref_price numeric, invalidation_price numeric, status text,
			closed_by text, closed_at* timestamptz
		`)},
		{Name: Contradictions, Columns: columns(`
			contradiction_id text, event_id text, token_id text, detected_at* timestamptz,
			resolved_at* timestamptz
		`)},
		{Name: Decisions, Columns: columns(`
			dec_id text!, event_id text, token_id text, mta_id text, cutoff* timestamptz, thesis_grade char(1),
			trade_grade char(1), action text, action_rule text, tactical boolean, investigate boolean,
			call_id text, conditions text[], thesis_rule text, trade_reasons text[]
		`)},
		{Name: MarketTruth, Columns: columns(`
			mta_id text!, token_id text, event_id text, cutoff* timestamptz, primary_window text,
			move_class text, support integer, alternatives text[], flags text[], decisive_facts text[],
			class_confidence text, config_version text, code_version text
		`)},
		{Name: WatchConditions, Columns: columns(`
			cond_id text!, event_id text, token_id text, status text, expires_at* timestamptz,
			fired_at* timestamptz
		`)},
		{Name: BeneficiaryEdges, Columns: columns(`
			edge_id text, event_id text, map_version integer, entity_id text, token_id text, role text,
			credible boolean
		`)},
		{Name: BeneficiaryMaps, Columns: columns(`
			event_id text, map_version integer, cutoff* timestamptz
		`)},
		{Name: CaptureChains, Columns: columns(`
			event_id text, token_id text, version integer, capture_class text
		`)},
		{Name: Claims, Columns: columns(`
			claim_id text!, obs_id text, claim_type text, subject text, value_num numeric, state_claim text,
			directionality text, evidence_class text, verified boolean, quote text, accepted boolean,
			rejection_reason text, predicate text, object text, value_unit text
		`)},
		{Name: Assessments, Columns: columns(`
			ems_id text!, event_id text, version integer, cutoff* timestamptz, class text, class_reasons text[],
			config_version text, model_id text, prompt_version text
		`)},
		{Name: EventObservations, Columns: columns(`
			obs_id text!, event_id text, item_id text, link_type text, public_at* timestamptz, freshness text,
			match_method text, observed_at* timestamptz
		`)},
		{Name: Events, Columns: columns(`
			event_id text!, statement text, theme_tags text[], event_time* timestamptz, public_at* timestamptz,
			public_at_basis text, known_to_us_at* timestamptz, verified_at* timestamptz, freshness text,
			event_state text, state_verified boolean, negative_marker text, certainty text,
			timing_confidence text, best_source_class text, lifecycle text, merged_into text,
			current_ems_id text
		`)},
		{Name: StateChanges, AppendOnly: true, Serial: true, Columns: columns(`
			id bigint, event_id text, edge_id text, ladder text, from_state text, to_state text,
			evidence text[], changed_at* timestamptz
		`)},
		{Name: SourceItems, Columns: columns(`
			item_id text!, source_id text, feed text, external_id text, url text, title text, body text,
			published_at timestamptz, published_prec text, published_prec_reason text, observed_at* timestamptz,
			raw_path text, raw_sha256 char(64), content_hash char(64), source_class text,
			relevance_decision text, relevance_p real, route_decision text, route_event_id text, route_p real,
			extraction_status text, published_at_bucket_size_s numeric
		`)},
		{Name: AgentSessions, Columns: columns(`
			session_id text!, event_id text, opened_by_item text, agent_version text, status text,
			opened_at* timestamptz, last_item_at* timestamptz, last_event_seq bigint
		`)},
		{Name: TierTransitions, Columns: columns(`
			transition_id text!, token_id text!, tier text!, effective_at timestamptz!,
			effective_at_prec text!, effective_at_prec_reason text,
			reason text!, config_version text!, code_version text!
		`)},
		{Name: Jobs, Columns: columns(`
			job_id text!, type text!, priority smallint!, idem_key text!, status text!, attempts integer!,
			max_attempts integer!, run_after* timestamptz!, expires_at* timestamptz, last_error text,
			created_at* timestamptz, finished_at* timestamptz
		`)},
		{Name: LLMUsage, Serial: true, Columns: columns(`
			id bigint, at* timestamptz, call text, subject_id text, model text, effort text,
			input_tokens integer, cache_read_tokens integer, cache_write_tokens integer, output_tokens integer,
			cost_usd numeric, web_searches integer, stop_reason text
		`)},
		{Name: SchedulerCheckpoints, Columns: columns(`
			checkpoint_id text!, at* timestamptz!
		`)},
		{Name: SourceCheckpoints, Columns: columns(`
			source_id text, cursor text, updated_at* timestamptz
		`)},
		{Name: SourceEscalations, Columns: columns(`
			source_id text, expires_at* timestamptz
		`)},
		{Name: TelegramFilePayloads, Columns: columns(`
			file_key text
		`)},
		{Name: TelegramFiles, Columns: columns(`
			question_id text, session_id text, filename text, size bigint
		`)},
		{Name: TelegramMessages, Columns: columns(`
			chat_id text, message_id bigint, user_id text, status text, date bigint, pair_bucket bigint
		`)},
		{Name: ToolCalls, Columns: columns(`
			call_id text!, session_id text, tool text, status text, requested_at* timestamptz,
			answered_at* timestamptz
		`)},
		{Name: Alerts, AppendOnly: true, Columns: columns(`
			alert_id text!, version integer!, kind text, event_id text, generated_at* timestamptz,
			card_text text, decisions text[], evidence_bundle_id char(64), supersedes_version integer,
			config_version text, code_version text, model_id text, prompt_version text
		`)},
		{Name: Deliveries, AppendOnly: true, Serial: true, Columns: columns(`
			id bigint, alert_id text, version integer, notice_id text, channel text, status text,
			message_ref text, attempt integer, at* timestamptz, error text, question_id text
		`)},
		{Name: EvidenceBundles, AppendOnly: true, Columns: columns(`
			bundle_id text!, cutoff* timestamptz
		`)},
		{Name: OpsCards, Columns: columns(`
			item_id text!, chat_id text!, message_ref text
		`)},
		{Name: OpsNotices, AppendOnly: true, Columns: columns(`
			notice_id text!, kind text, subject_id text, text text, created_at* timestamptz, created_by text
		`)},
		{Name: ReactionCheckpoints, AppendOnly: true, LeanKey: "market_truth", Columns: columns(`
			rwp_id text, event_id text, token_id text, captured_at* timestamptz, revision integer
		`)},
		{Name: UserQuestions, Columns: columns(`
			question_id text, session_id text, event_id text, status text
		`)},
		{Name: Reviews, AppendOnly: true, Columns: columns(`
			review_id text, subject text, label text, at* timestamptz
		`)},
		{Name: Entities, Columns: columns(`
			entity_id text!, name text
		`)},
		{Name: EntityAliases, Columns: columns(`
			entity_id text, alias text
		`)},
		{Name: ExchangeAddresses, Columns: columns(`
			address text, chain text, entity_id text
		`)},
		{Name: Instruments, Columns: columns(`
			instrument_id text!, token_id text, venue text, market_type text, venue_symbol text
		`)},
		{Name: SectorBaskets, Columns: columns(`
			basket_id text
		`)},
		{Name: RegistrySources, Columns: columns(`
			source_id text!, name text, mode text
		`)},
		{Name: TokenContext, Columns: columns(`
			token_id text!, revision char(64)!, updated_at timestamptz
		`)},
		{Name: TokenContextProposals, Columns: columns(`
			proposal_id text!, token_id text!, status text!, base_revision char(64)!, created_at timestamptz
		`)},
		{Name: Tokens, Columns: columns(`
			token_id text!, symbol text
		`)},
		{Name: ExpansionProposals, Columns: columns(`
			prp_id text, hook text, concept_name text, human_action text, decided_at* timestamptz
		`)},
	}
}
