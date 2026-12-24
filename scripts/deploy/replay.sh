#!/bin/bash
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")"
PROJECT=${COMPOSE_PROJECT_NAME:-tank}
exec 9>.deploy.lock
flock -n 9 || { echo "a deploy is running"; exit 1; }
SHA=$(cat deployed 2>/dev/null || true)
[ -f "releases/$SHA/stack/deploy/schema-version" ] || { echo 'The deployed release has no replay database of this kind'; exit 1; }
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
export DOCKER_GID
. ./schema.sh

compose() {
  local v=$1
  shift
  TANK_VERSION=$v docker compose --env-file "$PWD/.env" -f "releases/$v/stack/compose.yaml" "$@"
}

owner_role
empty_schema "$SHA" tank_replay
