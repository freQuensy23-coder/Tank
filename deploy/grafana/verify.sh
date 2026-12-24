#!/usr/bin/env bash
# Checks the metric views and both dashboards on the new schema with a real PostgreSQL and Grafana.
# Everything it starts carries one random project name and goes away at the end.
set -euo pipefail
cd "$(dirname "$0")/../.."
root=$PWD
project="${CHECK_NAME:-tank-grafana-check}-$(openssl rand -hex 4)"
export TANK_VERSION=$project GRAFANA_PORT=0 DOCKER_GID=0
image="ghcr.io/frequensy23-coder/tank/tank-postgres:$project"
umask 077
tmp=$(mktemp -d)
compose=(docker compose -p "$project" --env-file "$tmp/.env" -f "$tmp/stack/compose.yaml" -f "$tmp/stack/compose.grafana.yaml")
cleanup() {
  local status=$?
  "${compose[@]}" --profile '*' down -v --remove-orphans >/dev/null 2>&1 || status=1
  docker image rm "$image" >/dev/null 2>&1 || status=1
  rm -rf -- "$tmp"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
mkdir -p "$tmp/stack/deploy"
cp compose.yaml compose.grafana.yaml "$tmp/stack/"
cp -r deploy/grafana "$tmp/stack/deploy/"
chmod -R u+rwX,go+rX "$tmp/stack"
grep -ohE '\$\{[A-Z_]+:\?\}' compose.yaml compose.grafana.yaml | tr -d '${}:?' | sort -u | grep -vE '^(GRAFANA_|TANK_VERSION|DOCKER_GID)' \
  | while read -r key; do printf '%s=%s\n' "$key" "$(openssl rand -hex 20)"; done > "$tmp/.env"
cd "$tmp"
python3 "$root/scripts/deploy/grafana.py" prepare
docker build -q -t "$image" "$root/deploy/postgres" >/dev/null
"${compose[@]}" up -d --no-deps --wait postgres
pg=(docker exec -i -u postgres "$project-postgres-1" psql -XqAt -v ON_ERROR_STOP=1 -d tank)
{
  printf 'SET client_min_messages = warning;\nSET ROLE tank_owner;\n'
  cat "$root"/internal/store/migrations/*.sql
} | "${pg[@]}" -1
for _ in 1 2; do python3 "$root/scripts/deploy/grafana.py" install "$root/deploy/grafana" "$project-postgres-1"; done
"${pg[@]}" < "$root/tests/grafana/seed.sql"
"${compose[@]}" up -d --no-deps --wait --wait-timeout 120 grafana
address=$("${compose[@]}" port grafana 3000)
python3 "$root/scripts/deploy/grafana.py" ready "$address" "$root/deploy/grafana/dashboards"
grep '^GRAFANA_ADMIN_PASSWORD=' "$tmp/.env" | cut -d= -f2- | python3 "$root/tests/grafana/panels.py" "$address" "$@"
[[ $("${pg[@]}" -c "SELECT has_table_privilege('tank_grafana_reader','tank_metrics.work_now','INSERT, UPDATE, DELETE')
  OR has_schema_privilege('tank_grafana_reader','tank_metrics','CREATE') OR has_schema_privilege('tank_grafana_reader','tank','USAGE')
  OR has_database_privilege('tank_grafana_reader','tank','TEMP')") == f ]]
docker run --rm --network none --entrypoint caddy -v "$tmp/stack/deploy/grafana/https/Caddyfile:/etc/caddy/Caddyfile:ro" \
  caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0 validate --config /etc/caddy/Caddyfile 2>/dev/null
echo 'PASS the views, both dashboards and the rights of the reader'
