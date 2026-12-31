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

Files under `testdata/golden` hold recorded inputs and results. They fix numbers, texts and errors: a Go test runs the same input and compares. A vector lives as long as the behaviour it records. When the behaviour is removed, its vectors are deleted with it; when a result is meant to change, the vectors with that result change in the same pull request. All others stay as they are.

### Documentation

`go test ./docs` compares the names of tools in the documents and the skills with `tools.json`, and the tool table of the design with it. `go test -tags integration ./docs` runs every SQL example of the agent's skills as `tank_agent` on a filled database, and compares the tables of the data guide with the schema.

### Dry run

`tank dry-run` shows what Tank would decide about past news, with the real model and the real web, and sends nothing. It needs a model gateway, the image of the sandbox, a ClickHouse server with the empty Tank schema, and a disposable PostgreSQL server with the roles `tank_owner`, `tank` and `tank_agent`; the password of `tank_agent` there is `TANK_AGENT_DB_PASSWORD`. It refuses a server that has a database `tank`. It costs money and time and is never part of CI. A change of the skill, of the questions of the agent or of the time limits is judged by it.

    tank dry-run route --server-url URL --items WEEK.jsonl --out GROUPS.jsonl --scores
    tank dry-run decide --server-url URL --items GROUPS.jsonl --out DECISIONS.md --parallel 4

`--server-url` is the address of the PostgreSQL server for its administrator; the command creates and drops its own databases there. The first command runs filter and routing and shows which articles became one story; without `--scores` it calls no model, every article passes the filter and only the candidates are counted. The second gives each case to the agent, one at a time or up to 16 with `--parallel`, and writes a list. The sandbox reaches the PostgreSQL server under the name in `--sandbox-host` (`postgres`) on port 5432. An article with `relevance`, the score the filter gave it before, is not scored again. The list has the article, would send or would not send, the text or the reason, the source, the minutes. A person reads the list. A reason that cites a page published after the moment of the case does not count. News, lists and results are not committed (03 §11.1).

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

A push to `main` also publishes the images under the commit SHA. `deploy.yml` starts when its CI has passed ([OPERATIONS.md](OPERATIONS.md#deployment)). `tools/ci/rehearsal` runs the deploy script with real containers and synthetic data. It installs a released commit of `main`, deploys the checked-out one with one more migration, first with failing checks and the automatic rollback, then successfully, and goes back by hand. It checks that no message is lost and that none is sent twice, except one that was being sent while the deployment replaced PostgreSQL ([OPERATIONS.md](OPERATIONS.md), Restart), that the new capture takes over from the old one, and what a session container and a replay container can reach. It also puts an article in work, a delivered message, a date and a condition of the released commit into the database, later a research, a waiting alert and a date of the checked-out one, and checks that each release goes on with the rows of the other. The released commit is `BASE_COMMIT` in `rehearse.py`; move it to a newer commit when a rollback to the old one is no longer needed. `--new` also takes a tree, so that a change can be rehearsed before it is committed: `--new $(git write-tree)`.
