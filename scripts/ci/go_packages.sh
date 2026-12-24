#!/usr/bin/env bash
# go_packages.sh <tag> <shard> <of>: the packages that have a test with the build tag, one share of them.
set -euo pipefail
tag=${1:?} shard=${2:?} of=${3:?}
git grep -lE "^//go:build.*\\b$tag\\b" -- '*_test.go' | xargs -n1 dirname | sort -u \
  | awk -v shard="$shard" -v of="$of" '(NR - 1) % of == shard { print "./" $0 }'
