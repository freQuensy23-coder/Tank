package queue

import "github.com/jackc/pgx/v5"

const heldSQL = "SELECT coalesce(array_agg(t), '{}') AS held FROM unnest($1::text[]) AS t" +
	" WHERE pg_try_advisory_xact_lock(hashtextextended('tank:job_cap:' || t, 0))"

const claimSQL = `WITH expired AS (
    UPDATE ops.jobs SET status='EXPIRED', document=jsonb_set(document,'{status}','"EXPIRED"')
    WHERE status='QUEUED' AND expires_at <= now() RETURNING 1),
  failed AS (
    UPDATE ops.jobs SET status='FAILED', document=jsonb_set(document,'{status}','"FAILED"')
    WHERE status='QUEUED' AND attempts >= max_attempts
    AND coalesce((document->>'recovery_reclaim')::boolean,false)=false RETURNING 1),
  gate AS (
    SELECT EXISTS (SELECT 1 FROM ops.jobs b WHERE b.status='RUNNING'
        AND b.type=ANY(@analysis::text[]))
      OR EXISTS (SELECT 1 FROM ops.jobs b WHERE b.status='QUEUED'
        AND b.type=ANY(@analysis::text[]) AND b.run_after<=now()
        AND (b.expires_at IS NULL OR b.expires_at>now())) AS analysis_busy,
      EXISTS (SELECT 1 FROM evt.events e
        WHERE e.known_to_us_at > now() - make_interval(secs => @fresh)
        AND NOT EXISTS (SELECT 1 FROM out.alerts a WHERE a.event_id=e.event_id AND a.kind='FULL'))
        AS fresh_event),
  pick AS (
    SELECT storage_key FROM ops.jobs j WHERE status='QUEUED' AND run_after<=now()
    AND (expires_at IS NULL OR expires_at>now())
    AND (attempts<max_attempts OR document->>'recovery_reclaim'='true')
    AND NOT EXISTS (SELECT 1 FROM unnest(@capped::text[], @caps::int[]) AS c(type, cap)
      WHERE c.type=j.type AND (NOT c.type=ANY(@held::text[])
        OR (SELECT count(*) FROM ops.jobs r WHERE r.status='RUNNING' AND r.type=c.type)>=c.cap))
    AND (NOT j.type=ANY(@yields::text[])
      OR j.expires_at <= now() + make_interval(secs => @safety)
      OR NOT (SELECT analysis_busy OR fresh_event FROM gate))
    ORDER BY priority,CASE WHEN type=ANY(@revisions_last::text[])
      THEN coalesce(document#>>'{payload,automatic_revision}'='true',false) END NULLS LAST,
      CASE WHEN type=ANY(@edf::text[]) THEN expires_at END NULLS LAST,
      run_after,storage_key FOR UPDATE SKIP LOCKED LIMIT 1),
  claimed AS (
    UPDATE ops.jobs SET status='RUNNING',
    attempts=attempts+CASE WHEN document->>'recovery_reclaim'='true' THEN 0 ELSE 1 END,
    document=document||jsonb_build_object('status','RUNNING','recovery_reclaim',false,
      'attempts',attempts+CASE WHEN document->>'recovery_reclaim'='true' THEN 0 ELSE 1 END)
    WHERE storage_key=(SELECT storage_key FROM pick) RETURNING document)
  SELECT (SELECT document FROM claimed) AS document,
    (SELECT analysis_busy FROM gate) AS analysis_busy,
    (SELECT fresh_event FROM gate) AS fresh_event,
    (SELECT count(*) FROM ops.jobs d WHERE d.type=ANY(@yields::text[]) AND d.status='QUEUED'
      AND d.run_after<=now() AND d.expires_at > now() + make_interval(secs => @safety)
      AND (SELECT analysis_busy OR fresh_event FROM gate)) AS deferred`

const recoverSQL = `UPDATE ops.jobs
              SET status=CASE WHEN expires_at<=now() THEN 'EXPIRED' ELSE 'QUEUED' END,
              document=document||jsonb_build_object('status',CASE WHEN expires_at<=now() THEN 'EXPIRED' ELSE 'QUEUED' END,
                'recovery_reclaim',expires_at IS NULL OR expires_at>now(),
                'recovery_at',to_char(now() AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
                'recovery_at_prec','COLLECTION_ONLY','recovery_at_prec_reason',NULL,
                'recovery_count',coalesce((document->>'recovery_count')::int,0)+1)
              WHERE status='RUNNING'`

const (
	freshEventSeconds   = 600
	expirySafetySeconds = 1200
	runningCap          = 1
)

func cappedKinds() []string {
	return []string{string(ReactionCapture), string(RunMarketTruth)}
}

func claimArguments(held []string) pgx.NamedArgs {
	captures := []string{string(ReactionCapture)}
	return pgx.NamedArgs{
		"analysis":       []string{string(RunMarketTruth), string(FilterItem), string(RouteItem), string(AgentMessage)},
		"fresh":          float64(freshEventSeconds),
		"capped":         cappedKinds(),
		"caps":           []int32{runningCap, runningCap},
		"held":           held,
		"yields":         captures,
		"safety":         float64(expirySafetySeconds),
		"edf":            captures,
		"revisions_last": captures,
	}
}
