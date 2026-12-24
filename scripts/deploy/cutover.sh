# The one-time change from the Python release to the Go release, and its way back. Sourced by deploy.sh; the
# order is contract section 10.2. The file `new-schema` holds the Go release that last worked on the databases:
# it exists from the first change that the Python release could not live with until a finished way back. The
# second word `back` means that a way back after the release has begun; only its end lifts that.
# /data/cutover.json on the volume of tank says whether the new version has ever worked for real.

cutover_state() { compose "$1" run --rm --no-deps -T tank sh -c 'cat /data/cutover.json 2>/dev/null || true' < /dev/null; }

remember() { printf '%s\n' "$*" > new-schema.next && mv new-schema.next new-schema; }

chats() {
  local file="releases/$1/stack/deploy/cutover-chats" line
  chat_args=()
  [ -f "$file" ] || return 0
  while IFS= read -r line; do
    [ -z "$line" ] || chat_args+=(--chat "$line")
  done < "$file"
}

wait_for_none() {
  local limit=$1 what=$2 sql=$3 until count
  until=$(( $(date +%s) + limit ))
  while :; do
    count=$(admin tank -c "$sql") || return 1
    [ "$count" != 0 ] || return 0
    [ "$(date +%s)" -lt "$until" ] || { echo "$count $what after ${limit}s"; return 0; }
    sleep 5
  done
}

stop_service() {
  local ids
  ids=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" --filter "label=com.docker.compose.service=$1") || return 1
  [ -n "$ids" ] || return 0
  docker stop -t "$2" $ids >/dev/null && docker rm $ids >/dev/null
}

remove_sessions() {
  local net ids
  for net in sandbox-net replay-net; do
    ids=$(docker ps -aq --filter label=org.tank.sandbox.instance --filter "network=${PROJECT}_$net") || return 1
    [ -z "$ids" ] || docker rm -fv $ids >/dev/null || return 1
  done
}

export_conversations() {
  local v=$1 old=$2
  compose "$old" run --rm --no-deps -T tank sh -c \
    'rm -rf /data/openma-export; python - --out /data/openma-export || [ -f /data/openma-export/export.json ]' \
    < "releases/$v/stack/tools/openma_export/export.py"
}

start_databases() {
  local v=$1 svc
  for svc in postgres clickhouse; do
    start_backend "$v" "$svc" || return 1
    healthy "$PROJECT-$svc-1" || { echo "$svc not healthy"; return 1; }
  done
}

cutover() {
  local v=$1 old=$2 chat_args=()
  chats "$v"
  echo "cutover from $old to $v $(date -u +%T)"
  wait_for_none "${TURNS_LIMIT:-600}" 'turns still run' "SELECT count(*) FROM ops.agent_sessions WHERE status = 'OPEN'
    AND (document ->> 'active_message_id' IS NOT NULL OR document ->> 'runtime_status' IN ('PENDING','RUNNING','REQUIRES_ACTION'))" || return 1
  echo "stop $old $(date -u +%T)"
  docker stop -t 60 "$PROJECT-tank-1" >/dev/null || return 1
  export_conversations "$v" "$old" || { echo 'The conversations were not exported'; return 1; }
  stop_service tank-capture 30 || return 1
  stop_service openma 30 || return 1
  start_databases "$v" || return 1
  owner_role || return 1
  wait_for_none "${LEASE_LIMIT:-600}" 'old jobs hold a lease' "SELECT count(*) FROM ops.jobs WHERE status = 'RUNNING'
    AND (expires_at IS NULL OR expires_at > now())" || return 1
  echo "check $(date -u +%T)"
  run_tank "$v" cutover check "${chat_args[@]}" || return 1
  empty_schema "$v" tank && empty_schema "$v" tank_replay || return 1
  remember "$v" || return 1
  echo "convert ClickHouse $(date -u +%T)"
  run_tank "$v" cutover ch || return 1
  market <<< "ALTER USER tank_agent HOST IP '172.30.60.10', IP '172.30.61.0/24'" || return 1
  echo "convert PostgreSQL $(date -u +%T)"
  run_tank "$v" cutover pg "${chat_args[@]}" || return 1
  run_tank "$v" sessions import --from /data/openma-export --apply "${chat_args[@]}" || return 1
  echo "verify the conversion $(date -u +%T)"
  run_tank "$v" cutover verify "${chat_args[@]}" || return 1
  echo "converted $(date -u +%T)"
}

# A failed attempt leaves a second copy of the market data. It goes, because the disk has no room for one per
# attempt; what a released version has collected stays in its own database.
revert_market() {
  local go=$1 phase=$2 report aside
  report=$(run_tank "$go" cutover ch --revert) || { echo "$report"; return 1; }
  echo "$report"
  [ "$phase" != back ] || return 0
  aside=$(python3 -c 'import json, sys; print(json.load(sys.stdin)["set_aside"])' <<< "$report") || return 1
  [ -n "$aside" ] || return 0
  [[ $aside =~ ^mkt_new_[0-9]+$ ]] || { echo "unexpected database $aside"; return 1; }
  market <<< "DROP DATABASE $aside SYNC"
}

way_back() {
  local go phase state chat_args=()
  read -r go phase < new-schema || return 1
  echo "way back from $go $(date -u +%T)"
  chats "$go"
  state=$(cutover_state "$go") || return 1
  if [[ $phase == back || $state == *'"released_at"'* || $state == *'"back_at"'* ]]; then
    phase=back
    remember "$go" back || return 1
  fi
  stop_service tank 60 && stop_service tank-capture 30 && remove_sessions || return 1
  start_databases "$go" || return 1
  revert_market "$go" "$phase" || return 1
  if [ "$phase" = back ]; then run_tank "$go" cutover back "${chat_args[@]}" || return 1; fi
  rm -f new-schema || return 1
  echo "the old tables are back $(date -u +%T)"
}

hold() {
  local v=$1
  held=yes
  compose "$v" -f - up -d --no-deps tank <<< 'services: {tank: {command: [tank, serve, --hold]}}' || return 1
}

release() {
  local v=$1
  echo "release $v $(date -u +%T)"
  compose "$v" up -d --no-deps tank || return 1
  healthy "$PROJECT-tank-1" || { echo "tank not running"; return 1; }
  held=no
}
