#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
bench_root=$(cd "$here/.." && pwd)
bin=$bench_root/bin
mkdir -p "$bin"

# Auto-discover live Tank core (cwd -> enclosing repo -> benchmark/tank) and compile via Go -overlay.
# Zero files inside Tank core are ever modified.
tank_root=$(python3 -c '
import sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
from build_tank import discover_tank_dir
print(discover_tank_dir())
' "$here")

echo "Using Tank core: $tank_root"
python3 "$here/build_tank.py" "$tank_root"

cd "$tank_root"
docker build -q -t tankgo-agent-sandbox-test:latest -f deploy/sandbox.Dockerfile .

cd "$here/synth_net"
CGO_ENABLED=0 go build -o synth-net .
docker build -q -t tank-bench-synthnet:latest .

docker build -q -t tank-bench-postgres:faketime "$here/postgres"
[ -f "$bin/ca/egress-root-ca.key" ] || "$here/ca/generate_ca.sh"
docker build -q -t tank-bench-sandbox:latest -f "$here/sandbox/Dockerfile" "$bin/ca"
echo "Built static bench images + cached overlay binary into $bin"
