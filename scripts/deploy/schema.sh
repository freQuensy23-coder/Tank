admin() { docker exec -i -u postgres "$PROJECT-postgres-1" psql -XqAt -v ON_ERROR_STOP=1 -d "$1" "${@:2}"; }

market() { docker exec -i "$PROJECT-clickhouse-1" sh -c 'clickhouse-client --user tank --password "$TANK_DB_PASSWORD"'; }

run_tank() {
  local v=$1
  shift
  compose "$v" run --rm --no-deps -T tank tank "$@" < /dev/null
}

stop_service() {
  local ids
  ids=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" --filter "label=com.docker.compose.service=$1") || return 1
  [ -n "$ids" ] || return 0
  docker stop -t "$2" $ids >/dev/null && docker rm $ids >/dev/null
}

owner_role() {
  docker exec -u postgres "$PROJECT-postgres-1" psql -Xq -v ON_ERROR_STOP=1 -d postgres \
    -f /docker-entrypoint-initdb.d/20-tank-owner.sql
}

empty_schema() {
  local v=$1 db=$2 script
  script=$(run_tank "$v" db script) || return 1
  [ -n "$script" ] || { echo 'The release has no PostgreSQL schema'; return 1; }
  printf 'SET client_min_messages = warning;\nSET ROLE tank_owner;\nDROP SCHEMA IF EXISTS tank CASCADE;\n%s\n' "$script" \
    | admin "$db" -1 || return 1
  echo "schema tank of $db is loaded and empty"
}

migrate() {
  local v=$1 known ahead applied script
  known=$(run_tank "$v" db script | sed -n "s/^INSERT INTO tank\.schema_migrations (version) VALUES ('\([a-z0-9_]*\)');\$/\1/p" | paste -sd,) || return 1
  [ -n "$known" ] || { echo 'The release has no PostgreSQL schema'; return 1; }
  if [ "$(admin tank -c "SELECT to_regclass('tank.schema_migrations') IS NOT NULL")" = t ]; then
    ahead=$(admin tank -c "SELECT count(*) FROM tank.schema_migrations WHERE version <> ALL (string_to_array('$known', ','))") || return 1
    if [ "$ahead" != 0 ]; then
      admin tank -1 <<SQL || return 1
SET client_min_messages = warning;
SET ROLE tank_owner;
CREATE TABLE IF NOT EXISTS tank.schema_migrations_ahead (LIKE tank.schema_migrations INCLUDING ALL);
WITH moved AS (DELETE FROM tank.schema_migrations WHERE version <> ALL (string_to_array('$known', ',')) RETURNING *)
INSERT INTO tank.schema_migrations_ahead SELECT * FROM moved;
SQL
      echo "$ahead newer migrations stay in the database, unknown to $v"
    fi
    if [ "$(admin tank -c "SELECT to_regclass('tank.schema_migrations_ahead') IS NOT NULL")" = t ]; then
      admin tank -1 <<SQL || return 1
SET ROLE tank_owner;
WITH moved AS (DELETE FROM tank.schema_migrations_ahead WHERE version = ANY (string_to_array('$known', ',')) RETURNING *)
INSERT INTO tank.schema_migrations SELECT * FROM moved;
SQL
    fi
    applied=$(admin tank -c "SELECT string_agg(version, ',' ORDER BY version) FROM tank.schema_migrations") || return 1
  fi
  script=$(run_tank "$v" db script --applied "${applied:-}") || return 1
  [ -n "$script" ] || { echo 'no new PostgreSQL migration'; return 0; }
  printf 'SET ROLE tank_owner;\n%s\n' "$script" | admin tank -1 || return 1
  echo "PostgreSQL is at $(admin tank -c 'SELECT max(version) FROM tank.schema_migrations')"
}

hand_over() {
  local known step
  known=$(admin tank -c "SELECT to_regprocedure('tank.take_over()') IS NOT NULL") || return 1
  [ "$known" = t ] || return 0
  step=$(admin tank -c "SELECT CASE WHEN EXISTS (SELECT 1 FROM tank.schema_migrations WHERE version = '0003_one_decision')
    THEN 'take_over' ELSE 'hand_back' END") || return 1
  stop_service tank 75 || return 1
  admin tank -1 -c 'SET ROLE tank_owner' -c "SELECT tank.$step()" >/dev/null || return 1
  echo "the rows of the other release are converted: $step"
}
