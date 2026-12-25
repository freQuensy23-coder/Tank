#!/usr/bin/env bash
set -euo pipefail
target=$(cd "$(dirname "$0")/../.." && pwd)/bin/ca
mkdir -p "$target"
openssl req -x509 -newkey rsa:2048 -nodes \
  -keyout "$target/egress-root-ca.key" -out "$target/egress-root-ca.crt" \
  -not_before 20250101000000Z -not_after 20350101000000Z -subj "/CN=Local Root CA"
chmod 600 "$target/egress-root-ca.key"
echo "New certificate in $target; build the sandbox again with harness/build.sh"
