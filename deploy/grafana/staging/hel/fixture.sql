\set ON_ERROR_STOP on
\getenv reader_password GRAFANA_READER_PASSWORD
BEGIN;
CREATE ROLE tank_grafana_reader LOGIN PASSWORD :'reader_password' CONNECTION LIMIT 6;
ALTER ROLE tank_grafana_reader SET default_transaction_read_only = on;
ALTER ROLE tank_grafana_reader SET statement_timeout = '8s';
REVOKE CREATE,TEMP ON DATABASE tank FROM PUBLIC;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA tank_metrics;
SET search_path=tank_metrics,pg_catalog;
CREATE TEMP TABLE mins AS SELECT i, timestamptz '2026-11-16 00:00Z' + i * interval '1 min' AS t FROM generate_series(0,1439) i;
CREATE TABLE feed_health AS SELECT 'S0' || n AS source_id, kind AS feed, timestamptz '2026-11-16 23:59Z' - n * interval '20 s' AS last_poll_at, timestamptz '2026-11-16 23:59Z' - n * interval '50 s' AS last_ok_at, CASE WHEN n = 3 THEN 'HTTP 503' END AS last_error, NULL::timestamptz AS not_before, (50 - n)::bigint AS ok_reads, n::bigint AS failed_reads FROM (VALUES (0,'rss'),(1,'json'),(2,'page'),(3,'page')) AS f(n,kind);
CREATE TEMP TABLE runs AS SELECT t+j*interval '2 seconds' AS opened_at,CASE WHEN (i+j)%11=0 THEN 'FAILED' WHEN i>1425 THEN 'OPEN' ELSE 'CLOSED' END AS status, CASE WHEN (i+j)%11=0 THEN CASE WHEN i%2=0 THEN 'model_rate_limited_error' ELSE 'model_overloaded_error' END END AS status_reason FROM mins CROSS JOIN LATERAL generate_series(1,1+(i/60)%5) j WHERE i%3=0;
CREATE TABLE sessions AS SELECT *, CASE status WHEN 'FAILED' THEN 'Execution error' WHEN 'OPEN' THEN 'Pending / running' ELSE 'Idle or finished' END AS outcome, CASE WHEN status='CLOSED' THEN 12+extract(minute FROM opened_at)%19+extract(hour FROM opened_at)%4 END AS seconds_to_importance, CASE WHEN status='CLOSED' AND extract(minute FROM opened_at)::int%2=0 THEN 39+extract(minute FROM opened_at)%19+extract(hour FROM opened_at)%4+extract(hour FROM opened_at)%10 END AS seconds_to_card FROM runs;
CREATE TABLE model_turns AS SELECT opened_at + j*interval '12 seconds' AS at, 9000 AS tokens_in, 400 AS tokens_out FROM runs CROSS JOIN LATERAL generate_series(1,2+extract(hour FROM opened_at)::int%3) j;
CREATE TABLE card_activity AS SELECT opened_at+(seconds_to_card-8)*interval '1 second' AS created_at, 'FULL'::text AS kind, 'MAJOR'::text AS class, true AS session_linked, 'SENT'::text AS delivery, opened_at+seconds_to_card*interval '1 second' AS sent_at, 1::smallint AS attempts FROM sessions WHERE seconds_to_card IS NOT NULL UNION ALL SELECT t,'UPDATE','MAJOR',true,'PENDING',NULL,0 FROM mins WHERE i%143=0;
CREATE TABLE publish_calls AS SELECT created_at - interval '2 seconds' AS at,'PUBLISHED'::text AS disposition,'FIRST_CARD'::text AS reason FROM card_activity UNION ALL SELECT t,'NOT PUBLISHED','BELOW_MAJOR' FROM mins WHERE i%7=0;
CREATE TABLE analyst_watches AS SELECT CASE WHEN i%3=0 THEN 'REVIEW' ELSE 'METRIC' END AS kind, CASE WHEN i%4=0 THEN 'ARMED' ELSE 'FIRED' END AS status, t - interval '5 min' AS created_at, CASE WHEN i%4<>0 THEN t END AS fired_at, i%7<>0 AS used_by_a_decision FROM mins WHERE i%23=0 UNION ALL SELECT 'MILESTONE',CASE WHEN i%7=0 THEN 'EXPIRED' ELSE 'CONFIRMED' END,t,NULL,false FROM mins WHERE i%11=0;
CREATE TABLE work_failed AS SELECT t AS at,'news item'::text AS work,CASE WHEN i%2=0 THEN 'Failed' ELSE 'Expired' END AS outcome FROM mins WHERE i%23=0 UNION ALL SELECT opened_at+interval '20 seconds','analyst session','Failed' FROM runs WHERE status='FAILED' UNION ALL SELECT t,'Telegram message','Failed' FROM mins WHERE i%311=0;
CREATE TABLE work_now AS SELECT * FROM (VALUES ('news item',3,NULL::bigint,4,8.5),('analyst turn',1,2,1,15.3),('Telegram message',1,NULL,3,4.2),('price backfill',0,1,0,NULL)) AS q(work,due,running,scheduled,oldest_due_seconds);
GRANT USAGE ON SCHEMA tank_metrics TO tank_grafana_reader;
GRANT SELECT ON ALL TABLES IN SCHEMA tank_metrics TO tank_grafana_reader;
COMMIT;
