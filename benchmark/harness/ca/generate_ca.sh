#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
openssl req -x509 -newkey rsa:2048 -nodes \
  -keyout egress-root-ca.key -out egress-root-ca.crt \
  -days 3650 -subj "/CN=Tank Bench Local Root CA"
chmod 600 egress-root-ca.key
echo "Generated egress-root-ca.crt and egress-root-ca.key"
