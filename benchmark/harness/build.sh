#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
bin=$root/benchmark/bin
mkdir -p "$bin"

cd "$root"
CGO_ENABLED=0 go build -mod=readonly -o "$bin/tank-bench-child" ./cmd/tank-bench-child
docker build -q -t tankgo-agent-sandbox-test:latest -f deploy/sandbox.Dockerfile .

cd "$here/synth_net"
CGO_ENABLED=0 go build -o synth-net .
docker build -q -t tank-bench-synthnet:latest .

docker build -q -t tank-bench-postgres:faketime "$here/postgres"
[ -f "$bin/ca/egress-root-ca.key" ] || "$here/ca/generate_ca.sh"
docker build -q -t tank-bench-sandbox:latest -f "$here/sandbox/Dockerfile" "$bin/ca"
echo "Built into $bin and the local Docker"
