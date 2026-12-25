# CI boundaries

The ci.yml orchestrator calls reusable test-suite.yml with Python units, six Python integration shards and their full-collection gate, and dependency-free Node local units/contracts. Python uses 3.13.13 and the frozen uv lock. Workers use xdist's normal auto CPU selection; the setup script calls the same pinned xdist hook to provision distinct databases. The setup script migrates one fresh UUID-named schema seed, validates its exact migration versions and schema fingerprint, closes its pool, and disables connections. Tests receive its name via --postgres-schema-template and retain fresh isolated clones; they never drop the external seed.

Integration starts its own PostgreSQL 16 container with tmpfs data and the verified lock/connection settings. It provides the intended read-only tank_agent role, Node 24, and exact retained captures. Cleanup collects logs and removes only the container created by that job. The integration gate records the selected collection before execution and requires the exact same case set to pass with zero skips, failures or errors. There is no allowed-skip list. Exact supplementary source captures and the locked actual pi-ai gateway package are prepared before collection.

The 71 prepared OpenMA Vitest cases and native/VM qualification are outside these local Node jobs. This workflow does not claim they ran.

stage_retained_fixtures.py verifies the full archive and each payload SHA before writing files. It rejects links, traversal, duplicate members and overwriting different inputs. It performs no network requests and does not recalculate results.json.

go-suite.yml holds the Go tests. The units run with the race detector in two shards, the integration tests in four, those of capture with the race detector too. `go_packages.sh <tag> <shard> <of>` prints one share of the packages that have a test with the build tag. `services.sh start` runs the PostgreSQL 16 and ClickHouse 25.8 of a job on loopback ports and hands their addresses to the next steps; `services.sh stop` keeps their logs and removes only the containers of that job. The integration jobs set TANK_PYTHON, because the conversion of the old database is compared with the first implementation. The tests with the tag `docker` run in the image job of tank-sandbox against the image built there. check_go_results.py rejects a skipped, failed or incomplete report.

The Python jobs test the first implementation until it is removed. python-market.sql holds its ClickHouse tables. retired-python-tests.txt names its tests that compare it with files the Go service replaced: the skills and the tools of the analyst (since 2026-12-25 the Python code meets the tool schemas of `report_event` instead of its own), compose.yaml, the configuration of ClickHouse and the generators of capture. Both files go together with src/tank.

ci.yml requires the source checks and all test jobs before it tags the five images. The images of tank-openma and of the Python service stay in the registry for the way back. tank-sandbox has no commit in its labels and no provenance record, so a release without a change of that image keeps the running session containers. deploy.yml starts by itself when this workflow succeeds for a push to main, or by hand. replay-database.yml empties `tank_replay` before a replay.

rehearsal.yml runs tools/ci/rehearsal for a pull request that changes the deployment or the conversion, and by hand: real containers of the old and the new release, no secret, no server. It takes longer than the budget of ci.yml, so it is a workflow of its own.

MR wall-clock timing and integration shard completeness are described in [CI_BUDGET.md](../../docs/CI_BUDGET.md).
