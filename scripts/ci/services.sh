#!/usr/bin/env bash
# The disposable databases of one CI job. `start` runs PostgreSQL 16 and ClickHouse 25.8 on loopback ports and
# hands their addresses to the next steps; `stop` keeps their logs and removes only the containers of this job.
set -euo pipefail
owner="${GITHUB_RUN_ID:?}-${GITHUB_RUN_ATTEMPT:?}"
results=.test-results
containers=(tank-test-postgres tank-test-clickhouse)
mkdir -p "$results"

wait_for() {
  local deadline=$((SECONDS + 90))
  until "$@" >/dev/null 2>&1; do
    ((SECONDS < deadline)) || { docker logs "${containers[0]}"; docker logs "${containers[1]}"; exit 1; }
    sleep 1
  done
}

case ${1:?usage: services.sh start|stop} in
  start)
    docker run --detach --name "${containers[0]}" --label "tank.ci-owner=$owner" --publish 127.0.0.1:5432:5432 \
      --tmpfs /var/lib/postgresql/data:rw --shm-size 1g \
      --env POSTGRES_DB=tank_test --env POSTGRES_PASSWORD=tank-ci-disposable postgres:16-bookworm \
      -c max_locks_per_transaction=1024 -c max_connections=500 >/dev/null
    docker run --detach --name "${containers[1]}" --label "tank.ci-owner=$owner" --publish 127.0.0.1:8123:8123 \
      --env CLICKHOUSE_USER=tank_ci --env CLICKHOUSE_PASSWORD=tank-ci-disposable \
      --env CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 clickhouse/clickhouse-server:25.8 >/dev/null
    wait_for docker exec "${containers[0]}" pg_isready -h 127.0.0.1 -U postgres -d tank_test
    wait_for docker exec "${containers[1]}" clickhouse-client --user=tank_ci --password=tank-ci-disposable --query='SELECT 1'
    {
      echo "TANK_TEST_DATABASE_URL=postgresql://postgres:tank-ci-disposable@127.0.0.1:5432/tank_test"
      echo "CLICKHOUSE_TEST_URL=http://tank_ci:tank-ci-disposable@127.0.0.1:8123"
    } >> "$GITHUB_ENV"
    ;;
  stop)
    for name in "${containers[@]}"; do
      found=$(docker ps -aq --filter "name=^$name\$" --filter "label=tank.ci-owner=$owner")
      [ -n "$found" ] || continue
      docker logs "$found" > "$results/$name.log" 2>&1 || true
      docker rm --force "$found" >/dev/null
    done
    ;;
  *) echo "unknown command $1"; exit 1 ;;
esac
