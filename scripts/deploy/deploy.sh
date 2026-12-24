#!/bin/bash
# The one way Tank reaches production, run by .github/workflows/deploy.yml as `deploy.sh <git sha>`
# in the host directory holding compose.yaml, .env and this script. It starts the CI-built images
# of that commit, proves within 8 minutes that they work, and otherwise returns to the previous
# commit. tank-capture is replaced make-before-break so no minute of prints is lost. A release with
# deploy/schema-version is a Go release: its schema steps are in schema.sh, the one-time change from the
# Python release and the way back in cutover.sh.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")"
SHA=${1:?usage: deploy.sh <git sha>}
[[ "$SHA" =~ ^[0-9a-f]{40}$ ]] || { echo "invalid release SHA"; exit 1; }
LIMIT=${LIMIT:-480}
PROJECT=${COMPOSE_PROJECT_NAME:-tank}
if [ -z "${DOCKER_GID:-}" ] && [ -S /var/run/docker.sock ]; then DOCKER_GID=$(stat -c %g /var/run/docker.sock); export DOCKER_GID; fi
. ./schema.sh
. ./cutover.sh
exec 9>.deploy.lock
flock -n 9 || { echo "another deploy is running"; exit 1; }

grafana_enabled() {
  [ -f "releases/$1/stack/deploy/grafana/production-version" ]
}

go_release() {
  [ -f "releases/$1/stack/deploy/schema-version" ]
}

machine=''
external_host=''

shared_nginx() {
  [ -n "$external_host" ] && [ -f "releases/$1/stack/deploy/grafana/nginx/compose.yaml" ]
}

dedicated_https() {
  [ "$machine" = oracle-vps ] && [ -z "$external_host" ] && [ -f "releases/$1/stack/deploy/grafana/https/compose.yaml" ]
}

preflight_release() {
  local v=$1 stack="releases/$1/stack" marker="releases/$1/stack/deploy/grafana/production-version"
  if go_release "$v"; then
    cmp -s "$stack/deploy/schema-version" <(printf '1\n') && [ -f "$stack/tools/openma_export/export.py" ] || {
      echo 'Unsupported schema version'; return 1;
    }
  fi
  if [ -d "$stack/deploy/grafana/nginx" ]; then
    [ -f "$stack/deploy/grafana/nginx/compose.yaml" ] && grafana_enabled "$v" || {
      echo 'Incomplete shared nginx release'; return 1;
    }
  fi
  if [ -f "$stack/deploy/grafana/https/compose.yaml" ]; then
    grafana_enabled "$v" && [ -f "$stack/deploy/grafana/https/Caddyfile" ] || {
      echo 'Incomplete Grafana HTTPS release'; return 1;
    }
  fi
  if [ -e "$marker" ] || [ -L "$marker" ]; then
    [ ! -L "$marker" ] && grafana_enabled "$v" && cmp -s "$marker" <(printf '1\n') || {
      echo 'Unsupported Grafana production version'; return 1;
    }
    [ -f "$stack/compose.grafana.yaml" ] || { echo 'Missing Grafana Compose overlay'; return 1; }
  fi
}

binds_only_active() {
  local unit
  for unit in $(sed -n 's/^BindsTo=//p' "$1"); do
    systemctl is-active --quiet "$unit" || { echo "$1 binds to $unit, which is not active: loading it would stop Docker"; return 1; }
  done
}

install_host_files() {
  local source="releases/$1/stack/deploy/host" file target mode files=() reload=no failed=no
  [ "$machine" = s274159 ] && [ -d "$source" ] || return 0
  while IFS= read -r -d '' file; do
    target=/${file#"$source/"}
    mode=644
    if [ -x "$file" ]; then mode=755; fi
    if cmp -s "$file" "$target" && [ "$mode" = "$([ -x "$target" ] && echo 755 || echo 644)" ]; then continue; fi
    files+=("$file")
    if [[ $file == */etc/systemd/system/* ]]; then binds_only_active "$file" || return 1; reload=yes; fi
  done < <(find "$source" -type f -print0)
  for file in "${files[@]}"; do
    target=/${file#"$source/"}
    mode=644
    if [ -x "$file" ]; then mode=755; fi
    host_next=$target.next
    install -D -m "$mode" "$file" "$target.next" &&
      if [ -e "$target" ]; then ln -f "$target" "$target.previous" && host_replaced+=("$target"); else host_added+=("$target"); fi &&
      mv -T "$target.next" "$target" || { echo "cannot install $target"; failed=yes; break; }
    echo "installed $target; it takes effect at the next start of Docker"
  done
  if [ "$reload" = yes ]; then systemctl daemon-reload || failed=yes; fi
  [ "$failed" = no ]
}

undo_host_files() {
  local target failed=no
  if [ -n "$host_next" ]; then rm -f "$host_next" || failed=yes; fi
  for target in "${host_replaced[@]}"; do
    if [ "$target.previous" -ef "$target" ]; then rm -f "$target.previous" || failed=yes; continue; fi
    mv -T "$target.previous" "$target" && echo "restored $target" || failed=yes
  done
  for target in "${host_added[@]}"; do rm -f "$target" && echo "removed $target" || failed=yes; done
  if [[ " ${host_replaced[*]} ${host_added[*]} " == */etc/systemd/system/* ]]; then systemctl daemon-reload || failed=yes; fi
  [ "$failed" = no ]
}

compose() {
  local v=$1 stack="releases/$1/stack" files=()
  shift
  if [ -d "$stack" ]; then
    files=(-f "$stack/compose.yaml")
    if grafana_enabled "$v"; then files+=(-f "$stack/compose.grafana.yaml"); fi
    if shared_nginx "$v"; then files+=(-f "$stack/deploy/grafana/nginx/compose.yaml"); fi
    if dedicated_https "$v"; then files+=(-f "$stack/deploy/grafana/https/compose.yaml"); fi
  elif [ "$v" = "$previous" ]; then
    files=(-f compose.yaml)
  else
    echo "missing staged release $v" >&2; return 1
  fi
  TANK_VERSION=$v docker compose --env-file "$PWD/.env" "${files[@]}" "$@"
}

remove_service() {
  local id
  id=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" --filter "label=com.docker.compose.service=$1") || return 1
  if [ -n "$id" ]; then docker rm -f "$id" >/dev/null || return 1; fi
}

grafana_ready() {
  local address
  address=$(compose "$1" port grafana 3000) || return 1
  if shared_nginx "$1" && [[ $address != 127.0.0.2:983 ]]; then return 1; fi
  python3 grafana.py ready "$address" "releases/$1/stack/deploy/grafana/dashboards"
}

https_ready() {
  local host=${external_host:-grafana.84-235-183-96.sslip.io} path expected status format='%{http_code}'
  if [[ -n $external_host ]]; then format+=':%header{x-tank-route}'; fi
  for path in /login /api/dashboards/uid/tank-queue /api/dashboards/uid/tank-pipeline; do
    expected=401; [ "$path" != /login ] || expected=200
    if [[ -n $external_host ]]; then expected+=:grafana; fi
    status=$(curl -q --noproxy '*' --resolve "$host:443:127.0.0.1" --max-time 4 -s -o /dev/null -w "$format" "https://$host$path") || return 1
    [ "$status" = "$expected" ] || return 1
  done
}

start_grafana() {
  local v=$1 migrated=no ready="ops.schema_migrations WHERE version='013_source_poll_counts.sql'"
  if go_release "$v"; then ready="tank.schema_migrations WHERE version='0001_baseline'"; fi
  for _ in $(seq 1 60); do
    if [ "$(docker exec -u postgres "$PROJECT-postgres-1" psql -XAt -d tank -c "SELECT 1 FROM $ready" 2>/dev/null)" = 1 ]; then
      migrated=yes; break
    fi
    sleep 2
  done
  [ "$migrated" = yes ] || { echo 'Tank metrics migration did not finish'; return 1; }
  python3 grafana.py install "releases/$v/stack/deploy/grafana" "$PROJECT-postgres-1" || return 1
  compose "$v" up -d --no-deps --wait --wait-timeout 120 grafana || return 1
  grafana_ready "$v" || return 1
  if dedicated_https "$v"; then
    compose "$v" up -d --no-deps grafana-edge || return 1
    for _ in $(seq 1 30); do
      https_ready && return 0
      sleep 2
    done
    echo 'Grafana TLS login or anonymous denial failed'; return 1
  fi
}
content() { docker image inspect -f '{{index .Config.Labels "org.tank.content"}}' "$1"; }

retained_image() {
  local v=$1 svc=$2 container running ref id desired label target tagged
  container=$(compose "$v" ps -a -q "$svc") || return 1
  [ -n "$container" ] || return 0
  running=$(docker inspect -f '{{.Config.Image}} {{.Image}}' "$container") || return 1
  read -r ref id <<< "$running"
  [[ ${ref##*:} =~ ^[a-f0-9]{40}$ && ${ref##*:} != "$v" ]] || return 0
  desired=$(compose "$v" config --format json "$svc" | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"][sys.argv[1]]["image"])' "$svc") || return 1
  [[ $desired == "${ref%:*}:$v" ]] || return 0
  label=$(content "$id") || return 1
  target=$(content "$desired") || return 1
  [[ $label =~ ^[a-f0-9]{64}$ && $label == "$target" ]] || return 0
  tagged=$(docker image ls --no-trunc -q "$ref") || return 1
  if [ -z "$tagged" ]; then docker tag "$id" "$ref" || return 1; fi
  tagged=$(docker image inspect -f '{{.Id}}' "$ref") || return 1
  if [[ $tagged == "$id" ]]; then printf '%s\n' "$ref"; fi
}

start_backend() {
  local v=$1 svc=$2 ref files=()
  ref=$(retained_image "$v" "$svc") || return 1
  if [ -n "$ref" ]; then files=(-f -); fi
  compose "$v" "${files[@]}" up -d --pull never --no-deps "$svc" <<< "services: {$svc: {image: '$ref'}}"
}

healthy() {
  for _ in $(seq 1 60); do
    [ "$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$1" 2>/dev/null)" = healthy ] && return 0
    [ "$(docker inspect -f '{{if .State.Health}}none{{else}}{{.State.Status}}{{end}}' "$1" 2>/dev/null)" = running ] && return 0
    sleep 3
  done
  return 1
}

prepare() {
  local v=$1
  if ! dedicated_https "$v"; then
    remove_service grafana-edge || return 1
  fi
  if ! grafana_enabled "$v"; then
    remove_service grafana || return 1
  fi
  echo "pull $v $(date -u +%T)"
  if go_release "$v"; then compose "$v" --profile sandbox pull -q; else compose "$v" pull -q; fi || return 1
}

capture_ready() {
  if go_release "$1"; then docker exec "$2" /tank-capture readycheck; return; fi
  nsenter -t "$(docker inspect -f '{{.State.Pid}}' "$2")" -n curl -sf -m 3 http://127.0.0.1:8791/readyz
}

roll_capture() {
  local v=$1 stopped old_cap new_cap ready handoff wait
  stopped=$(docker ps -aq --filter status=created --filter status=exited --filter status=dead \
    --filter "label=com.docker.compose.project=$PROJECT" --filter label=com.docker.compose.service=tank-capture) || return 1
  if [ -n "$stopped" ]; then docker rm $stopped >/dev/null || return 1; fi
  old_cap=$(docker ps -q --filter "label=com.docker.compose.project=$PROJECT" --filter label=com.docker.compose.service=tank-capture)
  echo "tank-capture standby next to ${old_cap:-none} $(date -u +%T)"
  compose "$v" up -d --no-deps --no-recreate --scale tank-capture=$(( $(echo "$old_cap" | grep -c .) + 1 )) tank-capture || return 1
  new_cap=$(docker ps -q --filter "label=com.docker.compose.project=$PROJECT" --filter label=com.docker.compose.service=tank-capture | grep -v -x -F "${old_cap:-none}" | head -1)
  ready=no
  for _ in $(seq 1 24); do
    capture_ready "$v" "$new_cap" >/dev/null 2>&1 && { ready=yes; break; }
    sleep 5
  done
  echo "tank-capture ready=$ready $(date -u +%T)"
  if [ -n "$old_cap" ]; then
    if [ "$ready" = yes ]; then
      handoff=$(( ($(date +%s) / 60 + 2) * 60 + 20 ))
      wait=$(( handoff - $(date +%s) ))
      [ "$wait" -gt 0 ] && sleep "$wait"
    fi
    docker stop -t 30 $old_cap >/dev/null && docker rm $old_cap >/dev/null || return 1
    echo "old tank-capture stopped $(date -u +%T)"
  fi
  healthy "$new_cap" || { echo "tank-capture not healthy"; return 1; }
}

roll_services() {
  local v=$1 mode=${2:-}
  roll_capture "$v" || return 1
  echo "tank recreate ${mode:+in hold }$(date -u +%T)"
  if [ -n "$mode" ]; then hold "$v" || return 1; else compose "$v" up -d --no-deps tank || return 1; fi
  healthy "$PROJECT-tank-1" || { echo "tank not running"; return 1; }
  if grafana_enabled "$v"; then start_grafana "$v" || return 1; fi
}

roll_python() {
  local v=$1 svc
  if [ -s new-schema ]; then way_back || return 1; fi
  for svc in postgres clickhouse openma; do
    start_backend "$v" "$svc" || return 1
    healthy "$PROJECT-$svc-1" || { echo "$svc not healthy"; return 1; }
  done
  roll_services "$v"
}

roll_go() {
  local v=$1 other=$previous go='' phase='' state
  if [ "$v" = "$previous" ]; then other=$SHA; fi
  if [ -s new-schema ]; then read -r go phase < new-schema || return 1; fi
  if [ "$phase" = back ]; then echo 'A way back is not finished; deploy the Python release first'; return 1; fi
  state=$(cutover_state "$v") || return 1
  if [[ $state != *'"released_at"'* ]] && [ -n "$other" ] && [ "$other" != "$v" ] && ! go_release "$other"; then
    if [ -n "$go" ]; then
      echo "the last cutover was interrupted; $other starts first"
      roll_python "$other" || return 1
    fi
    cutover "$v" "$other" && roll_services "$v" hold
    return
  fi
  start_databases "$v" || return 1
  owner_role && migrate "$v" || return 1
  run_tank "$v" db clickhouse || return 1
  roll_services "$v" || return 1
  remember "$v"
}

roll() {
  held=no
  prepare "$1" || return 1
  if go_release "$1"; then roll_go "$1"; else roll_python "$1"; fi
}

bad() { echo "FAIL $*"; fail=1; }
chq() { market; }
psqlq() { docker exec -i -u postgres "$PROJECT-postgres-1" psql -d tank -Atq; }
started() { docker inspect -f '{{.State.StartedAt}}' "$PROJECT-tank-1"; }
perps="['binance:perp_linear:BTCUSDT','okx:perp_linear:BTC-USDT-SWAP','bybit:perp_linear:BTCUSDT','hyperliquid:perp_linear:BTC']"

verify_python() {
  local stale
  stale=$(echo "select string_agg(s, ' ') from unnest(array['S09','S10','S11','S14']) s where not exists (select 1 from ops.source_checkpoints c where c.source_id=s and c.updated_at > timestamptz '$(started)');" | psqlq)
  [ -z "$stale" ] || bad "exchange sources not polled since core start: $stale"
  stale=$(echo "SELECT arrayStringConcat(arrayFilter(i -> NOT has((SELECT groupArray(instrument_id) FROM mkt.oi_obs FINAL WHERE ts > now() - INTERVAL 10 MINUTE), i) OR NOT has((SELECT groupArray(instrument_id) FROM mkt.funding_obs FINAL WHERE as_of > now() - INTERVAL 10 MINUTE), i), $perps), ' ')" | chq)
  [ -z "$stale" ] || bad "OI or funding older than 10 min: $stale"
}

verify_go() {
  local stale
  stale=$(echo "select string_agg(s, ' ') from unnest(array['S09','S10','S11','S14']) s where not exists (select 1 from tank.feeds f where f.source_id=s and f.last_poll_at > timestamptz '$(started)');" | psqlq)
  [ -z "$stale" ] || bad "exchange sources not polled since core start: $stale"
  stale=$(echo "SELECT arrayStringConcat(arrayFilter(i -> NOT has((SELECT groupArray(instrument_id) FROM mkt.readings FINAL WHERE metric = 'OI' AND ts > now() - INTERVAL 10 MINUTE), i) OR NOT has((SELECT groupArray(instrument_id) FROM mkt.readings FINAL WHERE metric IN ('FUNDING_SETTLED','FUNDING_ESTIMATE') AND ts > now() - INTERVAL 10 MINUTE), i), $perps), ' ')" | chq)
  [ -z "$stale" ] || bad "OI or funding older than 10 min: $stale"
  if [ "$fail" = 0 ]; then
    stale=$(docker exec "$PROJECT-tank-1" tank doctor 2>/dev/null | python3 -c 'import json, sys
checks = {row["check"]: row["ok"] for row in json.load(sys.stdin)["checks"]}
wanted = "database schema clickhouse clickhouse_schema capture sandbox sandbox_start sandbox_database sandbox_clickhouse"
print(*(name for name in wanted.split() if not checks.get(name)))' 2>/dev/null) || stale='no answer'
    [ -z "$stale" ] || bad "tank doctor: $stale"
  fi
}

verify() {
  local since=$1 fail=0 cap lag n
  cap=$(docker ps -q --filter "label=com.docker.compose.project=$PROJECT" --filter label=com.docker.compose.service=tank-capture)
  [ "$(echo "$cap" | grep -c .)" = 1 ] || bad "expected one tank-capture container, found: $(echo $cap)"
  cap=$(echo "$cap" | head -1)
  [ "$(docker inspect -f '{{.State.Status}}' "$PROJECT-tank-1" 2>/dev/null)" = running ] || bad "tank not running"
  [ "$(docker inspect -f '{{.State.Health.Status}}' "$cap" 2>/dev/null)" = healthy ] || bad "tank-capture not healthy"
  lag=$(echo "SELECT ifNull(toInt64(dateDiff('second', max(recorded_at), now64(6))), 9999) FROM mkt.klines_1m FINAL WHERE open_time > now() - INTERVAL 5 MINUTE" | chq)
  [ "${lag:-9999}" -le 90 ] || bad "no kline recorded for ${lag}s"
  n=$(docker logs --since "$since" "$cap" 2>&1 | grep -c "market flush failed" || true)
  [ "$n" = 0 ] || bad "$n market flush failures"
  if go_release "$SHA"; then verify_go; else verify_python; fi
  if grafana_enabled "$SHA"; then grafana_ready "$SHA" || bad "Grafana not ready"; fi
  if shared_nginx "$SHA" || dedicated_https "$SHA"; then https_ready || bad "Grafana HTTPS not ready"; fi
  return $fail
}

previous=$(cat deployed 2>/dev/null || true)
[[ -z "$previous" || "$previous" =~ ^[0-9a-f]{40}$ ]] || { echo "invalid previous release SHA"; exit 1; }
tank_started=no
held=no
host_started=no
host_replaced=()
host_added=()
host_next=""
worker=""
recover() {
  local status=$? worker_previous worker_current
  trap '' HUP PIPE
  trap - EXIT INT TERM
  read -r worker_previous worker_current <<< "$worker"
  if [ "$status" -ne 0 ]; then exec > >(exec tee -p /dev/null 9>&-) 2>&1; fi
  if [ "$status" -ne 0 ] && [ "$host_started" = yes ]; then
    undo_host_files || { echo "host file restore failed"; status=1; }
  fi
  if [ "$status" -ne 0 ] && [ -n "$worker_previous" ] && [ "$worker_previous" != "$worker_current" ]; then
    python3 apify_worker.py restore "$worker_previous" || { echo "X worker restore failed"; status=1; }
  fi
  if [ "$status" -ne 0 ] && [ "$tank_started" = yes ] && [ -n "$previous" ]; then
    echo "rollback to $previous $(date -u +%T)"
    if roll "$previous" && { [ "$held" = no ] || release "$previous"; }; then
      printf '%s\n' "$previous" > deployed.next && mv deployed.next deployed
      echo "rolled back to $previous"
      if shared_nginx "$previous" && ! https_ready; then echo 'Grafana restored locally; shared HTTPS is unavailable'; fi
    else
      echo "Tank rollback failed"
      status=1
    fi
  elif [ "$status" -ne 0 ] && [ "$tank_started" = yes ] && grafana_enabled "$SHA"; then
    remove_service grafana-edge || status=1
    remove_service grafana || status=1
  fi
  exit "$status"
}
trap recover EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 141' PIPE
trap 'exit 143' TERM
preflight_release "$SHA"
if [ -n "$previous" ]; then preflight_release "$previous"; fi
machine=$(hostname -s)
site=/etc/nginx/sites-available/zzzz-tank-grafana
if [[ -f $site ]]; then
  external_host=$(awk '$1 == "server_name" { sub(/;$/, "", $2); print $2; exit }' "$site")
  [[ $external_host =~ ^grafana\.([0-9]{1,3}-){3}[0-9]{1,3}\.sslip\.io$ ]] || { echo 'Invalid Nexus Grafana site'; exit 1; }
  export GRAFANA_EXTERNAL_HOST=$external_host
elif [[ $machine != oracle-vps && ( -f releases/$SHA/stack/deploy/grafana/nginx/compose.yaml ||
    -f releases/$previous/stack/deploy/grafana/nginx/compose.yaml ) ]]; then
  echo 'Provision the Nexus Grafana site before deploying alongside nginx'; exit 1
fi
if [ -n "$previous" ] && grafana_enabled "$previous"; then
  python3 grafana.py require-credentials
elif grafana_enabled "$SHA"; then
  python3 grafana.py prepare
else
  python3 grafana.py check-env
fi
problem=$(compose "$SHA" config -q 2>&1 >/dev/null) || {
  reason=$(grep -oE 'required variable [A-Z0-9_]+ is missing a value' <<< "$problem" | head -n 1) || true
  echo "Invalid candidate Compose configuration${reason:+: $reason in .env}"; exit 1; }
if [ -n "$previous" ]; then
  compose "$previous" config -q >/dev/null 2>&1 || { echo 'Invalid recovery Compose configuration'; exit 1; }
fi
host_started=yes
install_host_files "$SHA" || { echo "host file installation failed; Tank unchanged"; exit 1; }
worker_source="releases/$SHA/x-reader"
if [ -d "releases/$SHA/stack" ]; then worker_source="releases/$SHA/stack/apify/x-reader"; fi
if [ -d "$worker_source" ]; then
  worker=$(python3 apify_worker.py publish "$worker_source" "$SHA") || { echo "X worker publication failed; Tank unchanged"; exit 1; }
fi
since=$(date -u +%FT%TZ)
echo "deploy $SHA at $since; previous ${previous:-none}"
out=""
tank_started=yes
if roll "$SHA"; then
  start=$(date +%s)
  while [ $(( $(date +%s) - start )) -lt "$LIMIT" ]; do
    if out=$(verify "$since" 2>&1); then
      trap '' HUP INT PIPE TERM
      if [ "$held" = yes ]; then release "$SHA" || { echo "release of $SHA failed"; exit 1; }; fi
      printf '%s\n' "$SHA" > deployed.next && mv deployed.next deployed
      echo "VERIFIED $SHA after $(( $(date +%s) - start ))s" || true
      docker image ls --format '{{.Repository}}:{{.Tag}}' | grep '^ghcr.io/frequensy23-coder/tank/' \
        | grep -v -E ":(${SHA}|${previous:-none})\$" | xargs -r docker rmi >/dev/null 2>&1 || true
      exit 0
    fi
    sleep 15
  done
  echo "NOT VERIFIED in ${LIMIT}s:"; echo "$out"
else
  echo "roll of $SHA failed"
fi
exit 1
