package pg

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	sortedDocuments = ` ORDER BY storage_key COLLATE "C"`

	itemsSQL = `SELECT jsonb_build_object('item_id', document -> 'item_id', 'source_id', document -> 'source_id',
	'external_id', document -> 'external_id', 'observed_at', document -> 'observed_at', 'deferrable', document -> 'deferrable',
	'evidence_kind', document -> 'evidence_kind', 'relevance', document -> 'relevance', 'filter_score', document -> 'filter_score',
	'extraction_status', document -> 'extraction_status', 'extraction_reason', document -> 'extraction_reason',
	'assessment_incomplete', document -> 'assessment_incomplete', 'route', document -> 'route',
	'reanalysis_attempt', document -> 'reanalysis_attempt', 'routing_scores', document -> 'routing_scores') AS document
FROM ingest.source_items` + sortedDocuments

	truthsSQL = `SELECT jsonb_build_object('mta_id', document -> 'mta_id', 'event_id', document -> 'event_id',
	'token_id', document -> 'token_id') AS document FROM ana.market_truth` + sortedDocuments
	decisionsSQL = `SELECT jsonb_build_object('dec_id', document -> 'dec_id', 'mta_id', document -> 'mta_id',
	'market_truth_id', document -> 'market_truth_id', 'calculated_at', document -> 'calculated_at', 'cutoff',
	document -> 'cutoff') AS document FROM ana.decisions` + sortedDocuments
	alertsSQL = `SELECT (document - '{card_struct,rich_message,card_text}'::text[]) || jsonb_build_object(
	'update_rate_limit_s', document #> '{card_struct,event,thresholds,update_rate_limit_s}',
	'class', document #> '{card_struct,assessment,class}') AS document FROM out.alerts` + sortedDocuments

	storedKey      = "storage_key"
	checkpointsSQL = `SELECT document || jsonb_build_object('storage_key', storage_key) AS document
FROM ops.source_checkpoints` + sortedDocuments

	jobsSQL = `SELECT document || jsonb_build_object('status', status, 'expires_at', expires_at, 'run_after', run_after,
	'created_at', created_at) AS document FROM ops.jobs WHERE status IN ('QUEUED', 'RUNNING')
	OR status IN ('FAILED', 'EXPIRED') AND (type IN ('FILTER_ITEM', 'ROUTE_ITEM')
		OR type = 'AGENT_MESSAGE' AND document #>> '{payload,kind}' IN ('NEW_ITEM', 'ITEM_ADDED'))
	OR type = 'AGENT_MESSAGE' AND document #>> '{payload,kind}' = 'MILESTONE'` + sortedDocuments
	noticesSQL = `SELECT document FROM out.ops_notices WHERE kind IS DISTINCT FROM 'ITEM_PROGRESS'` + sortedDocuments
	ledgerSQL  = `SELECT document FROM out.deliveries d WHERE alert_id IS NOT NULL OR question_id IS NOT NULL
	OR notice_id IN (SELECT notice_id FROM out.ops_notices WHERE kind IS DISTINCT FROM 'ITEM_PROGRESS')` + sortedDocuments
	progressSQL = `SELECT DISTINCT ON (n.subject_id, d.document ->> 'chat_id')
	d.document || jsonb_build_object('item_id', n.subject_id) AS document
FROM out.deliveries d JOIN out.ops_notices n ON n.notice_id = d.notice_id
WHERE d.status = 'SENT' AND n.kind = 'ITEM_PROGRESS' AND n.document ->> 'format_version' IS DISTINCT FROM '2'
	AND NOT d.document ? 'progress_card'
ORDER BY n.subject_id, d.document ->> 'chat_id', d.at DESC, d.storage_key COLLATE "C" DESC`
	progressJobsSQL = `SELECT DISTINCT jsonb_build_object('item_id', n.subject_id, 'created_at', min(n.created_at)
	OVER (PARTITION BY n.subject_id)) AS document
FROM ops.jobs j JOIN out.ops_notices n ON n.notice_id = j.document #>> '{payload,notice_id}'
WHERE j.type = 'DELIVER' AND j.status = 'QUEUED' AND n.kind = 'ITEM_PROGRESS'
	AND (j.expires_at IS NULL OR j.expires_at > @now::timestamptz)
ORDER BY 1`

	hotSQL = `SELECT to_jsonb(h) AS document FROM mkt.hot_tokens h WHERE expires_at IS NULL OR expires_at > @now::timestamptz
ORDER BY event_id COLLATE "C", token_id COLLATE "C"`
	backfillsSQL = `SELECT DISTINCT ON (event_id, token_id) to_jsonb(b) AS document FROM mkt.backfill_runs b
ORDER BY event_id, token_id, started_at DESC NULLS LAST, backfill_id COLLATE "C" DESC`
	supplySQL = `SELECT to_jsonb(s) AS document FROM mkt.supply_obs s
WHERE kind IN ('EXCHANGE_INVENTORY', 'INVENTORY') AND ts >= @now::timestamptz - interval '90 days'
ORDER BY token_id COLLATE "C", ts, storage_key COLLATE "C"`
)

type archive struct {
	checkpoints, escalations, items, events, observations, claims, changes, assessments, chains, maps, edges,
	contradictions, truths, decisions, alerts, calls, conditions, reviews, sessions, jobs, notices, ledger, progress,
	progressJobs, cards, questions, incoming, stall, sheets, proposals, hot, backfills, supply []record.Record
}

func plain(table string) string { return "SELECT document FROM " + table + sortedDocuments }

func documents(ctx context.Context, q store.Querier, sql string, args pgx.NamedArgs) ([]record.Record, error) {
	type row struct{ Document record.Record }
	found, err := store.Collect[row](ctx, q, sql, args)
	if err != nil {
		return nil, err
	}
	records := make([]record.Record, len(found))
	for i, one := range found {
		records[i] = one.Document
	}
	return records, nil
}

func (c *Converter) snapshot(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return c.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY"); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

func readArchive(ctx context.Context, q store.Querier, now time.Time) (*archive, error) {
	a := &archive{}
	args := pgx.NamedArgs{"now": now}
	reads := []struct {
		into *[]record.Record
		sql  string
		args pgx.NamedArgs
	}{
		{&a.checkpoints, checkpointsSQL, nil},
		{&a.escalations, plain("ops.source_escalations"), nil},
		{&a.items, itemsSQL, nil},
		{&a.events, plain("evt.events"), nil},
		{&a.observations, plain("evt.event_observations"), nil},
		{&a.claims, plain("evt.claims"), nil},
		{&a.changes, plain("evt.state_changes"), nil},
		{&a.assessments, plain("evt.ems_assessments"), nil},
		{&a.chains, plain("evt.capture_chains"), nil},
		{&a.maps, plain("evt.beneficiary_maps"), nil},
		{&a.edges, plain("evt.beneficiary_edges"), nil},
		{&a.contradictions, plain("ana.contradictions"), nil},
		{&a.truths, truthsSQL, nil},
		{&a.decisions, decisionsSQL, nil},
		{&a.alerts, alertsSQL, nil},
		{&a.calls, plain("ana.calls"), nil},
		{&a.conditions, plain("ana.watch_conditions"), nil},
		{&a.reviews, plain("qa.reviews"), nil},
		{&a.sessions, plain("ops.agent_sessions"), nil},
		{&a.jobs, jobsSQL, nil},
		{&a.notices, noticesSQL, nil},
		{&a.ledger, ledgerSQL, nil},
		{&a.progress, progressSQL, nil},
		{&a.progressJobs, progressJobsSQL, args},
		{&a.cards, plain("out.ops_cards"), nil},
		{&a.questions, plain("out.user_questions"), nil},
		{&a.incoming, plain("ops.telegram_messages"), nil},
		{&a.stall, "SELECT document FROM ops.scheduler_checkpoints WHERE storage_key = 'agent_stall'", nil},
		{&a.sheets, plain("reg.token_context"), nil},
		{&a.proposals, plain("reg.token_context_proposals"), nil},
		{&a.hot, hotSQL, args},
		{&a.backfills, backfillsSQL, nil},
		{&a.supply, supplySQL, args},
	}
	for _, read := range reads {
		found, err := documents(ctx, q, read.sql, read.args)
		if err != nil {
			return nil, err
		}
		*read.into = found
	}
	return a, nil
}

func byKey(records []record.Record, key string) map[string]record.Record {
	index := make(map[string]record.Record, len(records))
	for _, r := range records {
		index[record.Str(r, key)] = r
	}
	return index
}

func group(records []record.Record, key string) map[string][]record.Record {
	index := map[string][]record.Record{}
	for _, r := range records {
		name := record.Str(r, key)
		index[name] = append(index[name], r)
	}
	return index
}
