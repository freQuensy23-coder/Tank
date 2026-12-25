# CI boundaries

ci.yml checks the source, calls the reusable test-suite.yml and go-suite.yml, and builds the five images.

test-suite.yml has one job. It installs the frozen uv lock with Python 3.13.13 and the pinned requirements of the X worker, runs the offline units with xdist's automatic CPU selection and checks their durations, then runs the tests with the marker `integration`, which start containers or stall a real connection. Both reports must have zero skips.

go-suite.yml holds the Go tests. The units run with the race detector in two shards, the integration tests in four, those of capture with the race detector too. `go_packages.sh <tag> <shard> <of>` prints one share of the packages that have a test with the build tag. `services.sh start` runs the PostgreSQL 16 and ClickHouse 25.8 of a job on loopback ports and hands their addresses to the next steps; `services.sh stop` keeps their logs and removes only the containers of that job. The tests with the tag `docker` run in the image job of tank-sandbox against the image built there. check_go_results.py rejects a skipped, failed or incomplete report.

ci.yml requires the source checks and all test jobs before it tags the five images. tank-sandbox has no commit in its labels and no provenance record, so a release without a change of that image keeps the running session containers. deploy.yml starts by itself when this workflow succeeds for a push to main, or by hand. replay-database.yml empties `tank_replay` before a replay.

rehearsal.yml runs tools/ci/rehearsal for a pull request that changes the deployment or the database schema, and by hand: real containers of a released commit and of the new one with one more migration, no secret, no server. It takes longer than the budget of ci.yml, so it is a workflow of its own.

MR wall-clock timing is described in [CI_BUDGET.md](../../docs/CI_BUDGET.md).
