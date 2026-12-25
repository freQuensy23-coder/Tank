# Tests

Run tests in a local checkout. Never use production credentials, production databases or a personal browser profile.

## Go

    export GOFLAGS=-mod=readonly
    go vet ./...
    go test ./...
    go test -race ./...

The Go version is the one in `go.mod`.

The tests without a tag need no network, database or container. Every run needs `rsvg-convert` (package `librsvg2-bin`) on the `PATH`. Tests with a tag need something more:

| Tag | Needs | Command |
|---|---|---|
| `integration` | PostgreSQL 16 and ClickHouse 25.8 | `go test -tags integration ./...` |
| `docker` | A local Docker daemon and an image of the session container, named by `TANK_TEST_SANDBOX_IMAGE` | `go test -tags docker ./internal/agent/sandbox` |
| `live` | A real key of an external service; costs money, never in CI | `go test -tags live ./internal/websearch` |
| `docker live` | The whole service with a real model through the local gateway, on recorded news (`TANK_LIVE_CASES`). Pages of public hosts come from the internet, private addresses are refused, and the search answers from the recorded list `bank.json`. Never in CI | `go test -tags 'docker live' ./internal/serve -run TestLiveResearchReadsTheRealWeb` |

A missing service fails the test; no test is skipped.

### Databases of the integration tests

Two variables name the servers. Both must be disposable servers on the loopback address, never production:

    export TANK_TEST_DATABASE_URL='postgresql://postgres:<password>@127.0.0.1:5432/tank_test'
    export CLICKHOUSE_TEST_URL='http://<user>:<password>@127.0.0.1:8123'

The PostgreSQL user must be allowed to create databases and roles, the ClickHouse user to create databases and users. `internal/testkit` does the rest: every test gets a PostgreSQL database cloned from a template with the current schema, and a ClickHouse database of its own, and drops both at the end. Tests can therefore run in parallel.

    docker run -d --name tank-test-postgres -p 127.0.0.1:5432:5432 --tmpfs /var/lib/postgresql/data \
      -e POSTGRES_PASSWORD=<password> -e POSTGRES_DB=tank_test postgres:16-bookworm
    docker run -d --name tank-test-clickhouse -p 127.0.0.1:8123:8123 --tmpfs /var/lib/clickhouse \
      -e CLICKHOUSE_USER=<user> -e CLICKHOUSE_PASSWORD=<password> \
      -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 clickhouse/clickhouse-server:25.8

### Recorded vectors

Files under `testdata/golden` hold recorded inputs and results. They fix numbers, texts and errors: a Go test runs the same input and compares. They cannot be recorded again, so they are kept as they are; a result that is meant to change needs a test of its own.

### Documentation

`go test ./docs` fails when a document or a diagram names a table that is gone. `go test -tags integration ./docs` runs every SQL example of the agent's skills as `tank_agent` on a filled database, and compares the tables of the data guide with the schema.

## Python

Python is used in the X actor (`apify/x-reader`), the browser worker of the session container, and the scripts of CI, deployment, Grafana and the diagrams.

    uv sync --python 3.13.13 --frozen --extra dev
    uv pip install --python .venv/bin/python -r apify/x-reader/requirements.txt
    uv run pytest -q -n auto --dist loadfile

The normal selection leaves out the marker `integration`: tests with real containers or connections, run with `-m integration --timeout=300`. They need Docker and an ordinary `umask` (022), because containers read files of the checkout. Every case takes less than 10 seconds and p90 is below 1 second; `scripts/check-unit-timings.py` checks a JUnit report for both. Use all CPUs; add no CPU, memory or worker limits.

## Style

- Arrange a small explicit input, run the real behaviour, and compare with a result that was found independently. A test of a feature is worth more than a test of a constant.
- Replace only the outside: an HTTP server of the test, a scripted Telegram, a controlled clock. The function under test and the database are real.
- Take the time from the test's clock (`testkit.Clock`). Never wait for real time to pass; use a deadline only to end a test that hangs.
- Check requests that go out, rows that are written, refusals, and that nothing is left behind.
- Go: standard package `testing`, table tests where they help, no comments, no `t.Skip`.
- Python: pytest functions, fixtures and direct `assert`; Ruff for format and imports.

Checks of the source:

    python3 scripts/ci/no_comments.py tests scripts deploy capture internal apify/x-reader cmd tools
    uv run --frozen --extra dev ruff check tests scripts deploy apify/x-reader tools/ci
    uv run --frozen --extra dev ruff format --check tests scripts deploy apify/x-reader tools/ci
    uv run --frozen --extra dev mypy
    golangci-lint run ./...

`docs/verification`, `fixture_check` and the committed vectors are evidence. Do not rewrite them for style, and do not present old results as new runs.

## CI and deployment

`ci.yml` runs on every pull request and every push to `main`. It calls `test-suite.yml` and `go-suite.yml`, checks the source, and builds the five images ([DOCKER_BUILDS.md](DOCKER_BUILDS.md)). The report of a lane must contain every selected test, and a skipped test fails it. For a pull request everything must be finished within 15 minutes ([CI_BUDGET.md](CI_BUDGET.md)).

A push to `main` also publishes the images under the commit SHA. `deploy.yml` starts when its CI has passed ([OPERATIONS.md](OPERATIONS.md#deployment)). `tools/ci/rehearsal` runs the deploy script with real containers and synthetic data. It installs a released commit of `main`, deploys the checked-out one with one more migration, first with failing checks and the automatic rollback, then successfully, and goes back by hand. It checks that no message is lost and that none is sent twice, except one that was being sent while the deployment replaced PostgreSQL ([OPERATIONS.md](OPERATIONS.md), Restart), that the new capture takes over from the old one, and what a session container and a replay container can reach. The released commit is `BASE_COMMIT` in `rehearse.py`; move it to a newer commit when a rollback to the old one is no longer needed. `--new` also takes a tree, so that a change can be rehearsed before it is committed: `--new $(git write-tree)`.
