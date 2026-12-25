# Tank — agent instructions

Specifications live in `01_Tank_V0_PRD.md`, `02_Tank_V0_HLD.md`, `03_Tank_V0_Technical_Design.md` and `docs/`. This file holds only working rules.

## Working environment

- Develop and run tests in a local checkout. Servers are not development environments.
- Do not access the user's personal Chrome.
- Keep secrets out of source control, logs and command output.
- Do not stop, clean up or redeploy another agent's or an unidentified process or container.

## Code

- Tank is written in Go: `cmd/`, `internal/` and `capture/`. The Python in `src/` is the first implementation; it is removed after the cutover and gets no new features.
- Set `GOFLAGS=-mod=readonly` for every Go command while `vendor/` holds OpenMA.
- Add no comments to active Go or Python source, tests, scripts, deployment helpers or capture code, doc comments of Go included. Python docstrings are allowed. Keep executable shebangs, Go compiler/build/line directives, cgo preambles and required literal integration patch data.
- Take the time, sleeps and random values only from `internal/clock`; a replay depends on it.
- Preserve upstream and vendored third-party source, LICENSE/copyright notices, immutable history, retained fixture payloads and verification evidence.
- In Python scripts use modern syntax and absolute imports. Do not restore retired code or compatibility paths.
- Preserve Go error strings and texts of the agent's tools that are covered by recorded vectors (`testdata/golden`).
- Run gofmt, go vet and golangci-lint for Go; Ruff check, Ruff format and mypy for Python.
- An applied migration is never edited. A schema change is a new file in `internal/store/migrations/`, with the rights of the role `tank` on every new table.

## Tests

- Use the toolchains pinned in CI, and the frozen `uv.lock` for Python.
- Follow [docs/TESTING.md](docs/TESTING.md). Unit tests select `not integration`, have zero skips, take under 10 s per case and keep p90 under 1 s. Integration runs separately against real services and must pass its full collected set with zero skips.
- Do not add resource quotas, worker caps or CPU affinity. Run pytest with `-n auto`.

## Deployment

- Production is the Nexus host `s274159.love-is.nexus` ([docs/OPERATIONS.md](docs/OPERATIONS.md)).
- Deploy only with the GitHub Actions `deploy` workflow (`.github/workflows/deploy.yml`). It starts by itself when CI passes for a commit merged to `main`, so merging is deploying: do not merge what must not reach production yet. Start it by hand from `main` only to repeat a deploy or roll back to an older commit of `main`, and not during CI maintenance.
- Never deploy over SSH: no `git clone`, `pull` or `checkout` on a server, no copying code, compose files or images to it, no manual `docker compose` up/pull/restart.
- SSH to production is for read-only diagnostics. The only host-side changes are the deployment owner editing secrets in `/srv/tank-deploy/.env` and starting Tank after a reboot ([docs/OPERATIONS.md](docs/OPERATIONS.md#start-after-a-reboot)).

## Pull requests

- Write every PR description in English from `.github/pull_request_template.md`. The `pr-description` CI check fails when its blocks are missing or out of order.
- Make the before, after and red diff images of a changed diagram with `scripts/diagram_diff.sh <base-ref> <diagram.svg> <out-dir>`.
- `diagrams/tank_v0_product_view.svg` shows the path of a news item from the sources to Telegram. When a PR changes something it shows (a source, a filter or routing rule, a step, who decides it, a place where the path ends, a message in Telegram), edit `diagrams/tank_v0_product_view.json` in the same PR, run `python3 scripts/render_product_diagram.py --png`, and attach before, after and diff to the description. Never edit the SVG by hand; CI fails when it does not match the JSON. The text is in Russian, short, and says at every decision who decides and how.
- After a database schema change, regenerate the schema diagrams with `python3 scripts/render_db_schema.py --png`.
- After a change of the tables the agent reads, update `config/skills/tank-data`; `go test -tags integration ./docs` runs every SQL example of the skills.

## Code Review Rules

### Code style

- Check changed code against the Code rules above, including the ordinary-comment prohibition and its exceptions, `internal/clock` as the only source of time and random values, modern Python syntax, preserved Go error strings, and protection of upstream/vendor source and retained evidence. Use the configured Go, Ruff, formatting and mypy CI results for mechanical checks; flag policy violations that those checks miss. Do not demand style-only rewrites of untouched code or protected third-party and evidence trees.

### One MR, one feature

- Each MR (GitHub pull request) must deliver one cohesive feature, fix or maintenance objective. Flag unrelated features, fixes, refactors or cleanup bundled into the same MR and ask for separate MRs. Supporting code, tests, migrations, configuration and specification updates belong together when they are necessary for that single objective; a cross-file change alone is not a violation.

### Product, technical specifications and implementation

- Check that the changed behavior, product specification (`01_Tank_V0_PRD.md`), architecture (`02_Tank_V0_HLD.md`), technical specification (`03_Tank_V0_Technical_Design.md`) and affected code, configuration, schemas and tests agree. Follow relevant callers and consumers beyond the diff to identify broken contracts. Flag implementation that contradicts the specifications, specification changes without the required implementation, and behavioral changes whose specifications were not updated. Cite the relevant specification section and affected implementation in each finding. The safe path is to preserve the existing specified behavior or update the affected specifications and implementation together for the MR's single objective; do not report unrelated pre-existing drift as introduced by the MR.
