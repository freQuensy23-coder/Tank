\set ON_ERROR_STOP on
BEGIN;
SET LOCAL ROLE tank;
DO $$
DECLARE
  present text;
BEGIN
  SELECT string_agg(format('%I.%I', schemaname, viewname), ', ') INTO present FROM pg_views WHERE schemaname = 'tank_metrics';
  IF present IS NOT NULL THEN
    EXECUTE 'DROP VIEW ' || present;
  END IF;
END $$;
\ir queue-views.sql
\ir pipeline-views.sql
GRANT USAGE ON SCHEMA tank_metrics TO tank_grafana_reader;
COMMIT;
