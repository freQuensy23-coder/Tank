# Tank operations

Production is the Nexus host `s274159.love-is.nexus` (Ubuntu 24.04, x86-64, deployment directory `/srv/tank-deploy`; the Deploy workflow reaches it through the `production` environment secrets `PROD_SSH_HOST` and `PROD_SSH_KNOWN_HOSTS`). Docker Compose runs there:

| Service | What it is |
|---|---|
| `tank` | `tank serve`: sources, filter, agent, cards, Telegram, timer. One process |
| `tank-capture` | The only client of the exchanges ([capture/README.md](../capture/README.md)) |
| `postgres` | PostgreSQL 16: the database `tank`, and `tank_replay` for replays |
| `clickhouse` | Market history, database `mkt` |
| `grafana` | Dashboards ([Grafana operations](../deploy/grafana/README.md)) |

Beside them Tank starts one container for each agent session ([SANDBOX.md](SANDBOX.md)). The profiles `replay` and `sandbox` of the Compose file start nothing by themselves.

No service publishes a public port: Grafana listens on loopback, and the [host-provisioned nginx site](../deploy/grafana/README.md#nexus-shared-nginx) serves it on TCP 443. Deploy never manages the certificate of that site.

## Deployment

There is one way to deploy: the **Deploy** workflow (`.github/workflows/deploy.yml`). It starts in two ways:

- **Automatically**, when CI (`ci.yml`) of a push to `main` succeeds. It deploys the commit that CI tested, and only while that commit is still the head of `main`; this is checked at the start and again right before the first SSH command. If `main` has moved on, the run finishes successfully without deploying, and the newer commit's own CI deploys it.
- **By hand** on `main`, with an optional commit SHA of `main` (default: its head), to repeat a deploy or roll back. It fails for any other branch or for a commit that is not on `main`. A rollback lasts until the next merge to `main` deploys automatically.

Deploys run one at a time. GitHub keeps only one waiting deploy: a newer one replaces it, also when the waiting one is a manual rollback. A run for a commit that is no longer the head of `main` ends before it enters this queue, so it cannot replace the newest deploy.

1. CI has already built and pushed every image of the commit to GHCR as `ghcr.io/frequensy23-coder/tank/<image>:<sha>`: `tank`, `tank-capture`, `tank-sandbox`, `tank-postgres` and `tank-clickhouse`. They contain all code, configuration, schema files, skills and access rules.
2. The workflow takes the deploy scripts from `main`, waits for the CI of the commit, puts the Compose files, the host files, the X worker and the Grafana files of the commit under `/srv/tank-deploy/releases/<sha>/stack/`, and runs `deploy.sh <sha>` as root on the host.
3. `deploy.sh` installs the [host files](#host-docker-and-storage) that differ, pulls the images and starts `postgres` and `clickhouse`. Unchanged images are not restarted: a matching build hash (`org.tank.content`) keeps the running container.
4. **Schema.** `tank db script --applied …` prints the migrations that are missing; they run inside the PostgreSQL container as the role `tank_owner`, in one transaction (`scripts/deploy/schema.sh`). A release with the file `deploy/schema-version` is a Go release and has these steps. `tank db clickhouse` creates the ClickHouse tables if there are none and sets the rules that delete old rows. The services themselves change no schema: they compare it at start and refuse one that does not fit. After a rollback, migrations that the older release does not know are set aside in `schema_migrations_ahead`, and the next newer release takes them back without running them again. Before a release without `0002_deep_research` starts, `deploy.sh` stops Tank, deletes the waiting RESEARCH and SCHEDULE_WAKE inputs and cancels the armed wake schedules, because that release would fail on them. The next newer release asks again for the research of first cards delivered in the last 24 hours; cancelled schedules do not come back.
5. A new `tank-capture` starts next to the old one, waits until all its streams are connected, and the old one stops 20 seconds into a minute, so no minute of prints is lost. Then `tank` is recreated. It gets 75 seconds to stop; a running turn of the agent is cancelled and continues in the new process.
6. The Grafana roles and views are installed, Grafana starts and its dashboards are checked.
7. `deploy.sh` checks the live system for up to 8 minutes: one healthy capture, Tank running, a 1m kline of the last 90 s, open interest and funding of the BTC perpetuals, exchange sources polled, and in `tank doctor` the databases, their schemas, capture, and a session container that starts and reads both databases. If the checks do not pass, it deploys the previous commit (recorded in `/srv/tank-deploy/deployed`) the same way.

A change of the configuration is a commit and a deploy: Tank reads its configuration once, at start. Nothing is installed on the host by hand, the files that start Docker included. Docker itself does not start unless the encrypted data disk and its mounts are in place. If the connection of the workflow breaks, the deploy goes on and `/srv/tank-deploy/deploy.log` has its output.

## Host: Docker and storage

Production data, `/srv/tank-deploy` included, is on a LUKS2 disk in the file `/srv/tank-nexus/tank-nexus-data.luks`. Tank has its own Docker engine, `tank-nexus-docker.service`; the distribution's `docker.service` stays disabled. The files that start them are in `deploy/host/`, laid out as on the host:

- `etc/systemd/system/`: the Docker unit and its two drop-ins (network, storage), the mount of the disk at `/srv/tank-nexus/live`, and the bind mounts of its directories to `/srv/tank-deploy`, `/var/backups/tank` and eight Docker volumes;
- `srv/tank-nexus/`: `daemon.json`, `tools/check-production-storage`, which Docker's start requires to pass, and `tools/prepare-live-store`, which unlocks the disk.

On this host only, `deploy.sh` compares these files with the installed ones before Tank changes. It replaces a file whose content or execute bit differs, atomically, keeps the old one next to it as `<file>.previous`, and runs `systemctl daemon-reload` if a unit changed. It never restarts Docker or a mount: a change acts at the next start of Docker, normally the next boot. A failure stops the deploy and Tank stays as it was. A failed deploy undoes exactly what it changed: replaced files come back and added ones are removed. A manual rollback installs those of the chosen commit; a commit without `deploy/host/` leaves the host files alone. Deleting a file from `deploy/host/` does not delete it on the host.

systemd stops a running service on `daemon-reload` when its new `BindsTo=` names a unit that is not active, so the deploy refuses such a unit. To add a mount to Docker's requirements, use `Requires=` and `After=`.

Three things needed for the start are not in the repository: the unit is enabled on the host (`systemctl enable tank-nexus-docker.service`), the disk's UUID, which the check reads from `/srv/tank-nexus/txn/live-store.uuid`, and the disk key, which is not stored on the host.

### Start after a reboot

The disk is not unlocked automatically. At boot systemd waits 90 seconds for it, then the mounts and Docker fail with `dependency`, and Tank stays down until the operator, over SSH:

1. Unlocks and mounts the disk. The command reads the key, one line of 96 hexadecimal digits, from standard input; typed in a terminal it is visible, and it must not get into the shell history:

       sudo /srv/tank-nexus/tools/prepare-live-store open

2. Starts Docker. This starts the bind mounts and runs the storage check first; the containers come back by their restart policy:

       sudo systemctl start tank-nexus-docker.service

3. Checks the result with `sudo docker ps`. If Docker did not start, `sudo journalctl -b -u tank-nexus-docker.service` shows the reason; a refusal by the check begins with `HOLD: production storage rejected`.

### Backup path

`TANK_BACKUP_PATH=/var/backups/tank` in `.env`, the directory `/var/backups/tank` and its mount must stay, whether or not backups are written there: `check-production-storage` compares both, and without them Docker does not start after the next reboot. Remove them only together with the parts of the check and the drop-in that require them. The check also requires `KVM_GID` in `.env` to be the group of `/dev/kvm`.

## The cutover to Go

The first Go release converts the data of the Python release. `deploy.sh` does this by itself when the running release is a Python one; the steps are in `scripts/deploy/cutover.sh`.

1. Running turns of the agent get up to 10 minutes to finish. Then `tank` stops, the conversations of OpenMA are exported, and `tank-capture` and `openma` stop.
2. `tank cutover check` lists what cannot be converted. The new schema `tank` is loaded, empty. If old rows name a chat instead of giving its number, the check asks for `--chat <name>=<number>`: put one line `<name>=<number>` for each such chat into `deploy/cutover-chats` in the repository, and deploy that commit.
3. `tank cutover ch` renames the old ClickHouse tables, creates the new ones and copies the rows. `tank cutover pg` converts PostgreSQL. `tank sessions import` takes over the conversations that can still go on. `tank cutover verify` compares both sides.
4. The new version starts with `--hold`: it reads sources and markets, but starts no turn, sends nothing and asks Telegram for nothing. The checks above run. Only then Tank starts without `--hold`. This is the release.

Until then a failure changes nothing for readers: the ClickHouse tables are renamed back, the copy of the market data is deleted, because the disk has no room for one copy per attempt, and the Python release goes on. Each attempt begins with an empty new schema. During the change there is one capture at a time; candles and prints of the pause are loaded again where the exchange allows it, order books and liquidations are not.

**The way back after the release** is the same workflow with the SHA of the Python release. It runs `tank cutover ch --revert` and `tank cutover back`, which marks in the old tables what the Go version has already sent or answered, so that nothing is sent twice. It prints a list of what the old version cannot take over. **The operator must close the open calls in that list by hand, because their EXIT will not come.** News, events and cards of the time in between are missing in the old version. The market data the new version has collected stays in a ClickHouse database of its own, `mkt_new_<number>`.

`deploy.sh` keeps its place in the file `/srv/tank-deploy/new-schema`. It holds the SHA of the Go release that last worked on the databases, from the first change that the Python release could not live with until a way back has finished. A second word, `back`, means that a way back after the release has begun; only the end of that way back removes it. `/data/cutover.json` in the volume `tank-data` tells whether the new version has ever been released.

The old PostgreSQL schemas and the ClickHouse database `mkt_old` stay as they are until the owner decides to delete them.

## Configuration and secrets

All settings that are not secret are in the repository: `config/*.yaml`, the `ENV` lines of the images and `compose.yaml`. The host keeps one file, `/srv/tank-deploy/.env` (mode 0600, owner root, directory root:root 0700), with the secrets and a few values of the host. `.env.example` lists what is required; Compose refuses to start without it. The four Grafana credentials are generated on the first deploy unless they are set. Never put a secret into source control, build arguments, image layers, command arguments or logs.

- Secrets: `POSTGRES_PASSWORD`, `TANK_DB_PASSWORD`, `TANK_AGENT_DB_PASSWORD`, `TANK_REPLAY_AGENT_DB_PASSWORD`, `TANK_FOUNDRY_API_KEY`, `FIRECRAWL_API_KEY`, `OPENROUTER_API_KEY`, `ETHERSCAN_API_KEY`, `TELEGRAM_BOT_TOKEN`, `APIFY_API_TOKEN`, `CODEX_GATEWAY_KEY`. `OMA_DB_PASSWORD` is still required, because the database of OpenMA stays until it is deleted.
- Values of the host: `TANK_SANDBOX_CPUS` and `TANK_SANDBOX_MEMORY_MIB`, the size of one session container. Deploy finds the group of the Docker socket (`DOCKER_GID`) by itself. A rollback to a Python release also needs the settings of that release: keep their lines in the file until it is no longer an option. `KVM_GID` and `TANK_BACKUP_PATH` stay in any case: without them Docker does not start after a reboot ([Backup path](#backup-path)).
- `FIRECRAWL_API_KEY` must be in the file **before** the release is merged, because merging deploys it.

Data is in the named volumes `tank-data` (`/data`: files of sessions, files for Telegram, `cutover.json`), `codex-auth`, `pg-data` and `clickhouse-data`.

The chats come only from `config/delivery.yaml`. The User-Agent `TankV0/1.0 (<e-mail>)` is built from `contact_email` in `config/sources.yaml`. If `TANK_USER_AGENT`, `TANK_TELEGRAM_ALERTS_CHAT` or `TANK_TELEGRAM_OPS_CHAT` is set in the environment, Tank ignores it and logs a warning.

**ChatGPT sign-in.** The operator obtains `auth.json` with `codex login` on their own computer and copies it once into the volume `codex-auth` as `/codex-auth/auth.json`, owned by UID 1000 and with mode 0600. Tank refreshes its tokens there ([CODEX_GATEWAY.md](CODEX_GATEWAY.md)). There is no fallback to an API key.

**Filter and router** use Microsoft Foundry ([FOUNDRY_DECISION.md](FOUNDRY_DECISION.md)); **web search** uses Firecrawl ([SEARCH.md](SEARCH.md)).

The version recorded with sessions and cards is the git commit of the image. A local build without it uses `dev.<hash of the configuration files>`.

### X worker

The Deploy workflow also ships the X worker: it copies `apify/x-reader` of the deployed commit to `/srv/tank-deploy/releases/<sha>/stack/apify/x-reader` and the trusted `main` revision of `scripts/deploy/apify_worker.py` next to `deploy.sh`. Before Tank is rolled, `deploy.sh` runs `apify_worker.py publish`, which compares the worker files with the source of the actor build tagged `direct` (README ignored). Unchanged source does nothing. Changed source replaces the files of actor version 0.3, builds it under the tag `tank-<sha12>` and, only after the build succeeded with exactly that source, moves `direct` to it; a failed build fails the deploy before Tank changes. If the deploy then fails or is interrupted, also when its SSH connection is lost while `publish` runs, `apify_worker.py restore` points `direct` back at the previous build before Tank rolls back. The worker and Tank must therefore stay compatible in both directions across one release: the new worker runs with the previous Tank while the new Tank starts, and the previous worker runs with the new Tank while a failed deploy rolls back. The token is `APIFY_API_TOKEN` from `.env` and is never printed.

S29 runs the Apify actor `fdfsfsdfasfa/tank-x-notifier` (build `direct`) once per pass through its run-sync URL in `config/sources.yaml`, every 120 s, with `APIFY_API_TOKEN` from `.env`. The actor reads the public profile pages of the `x_accounts` in `registry.yaml` and returns every visible own post, usually the latest five per account (no reposts, no replies to other accounts, no protected accounts: signed-out profiles list original posts only), with the next per-account cursors. Each post has its complete text and the posts it quotes, replies to or links; for new posts the actor reads a missing referenced text from that post's public status page. Tank stores them in the item's `quoted` text, naming the relation, author, URL and time of each. The first run for an account only records its cursor (`tank.feeds.cursor`): there is no backfill. After that every post above the cursor is ingested, and the cursors move in the transaction that stores the posts. A failed account or a gap in its history is reported and noted in `feeds.last_error`. A failed run (`health=failed`) or an HTTP error keeps the cursors and counts as a failed read (`feeds.recent_reads`). The actor makes every request to X that fails with an HTTP error status or in transport three times (at once, 1 s later, 5 s after that, within the run deadline). When an account's profile, or a post that a new post quotes, replies to or links, still fails with an HTTP error, the `ENTRY_ERRORS` notice in Tank Ops shows the request and, for each attempt, the status, every response header and the whole response body, credentials redacted. When run-sync itself answers with an HTTP error (for example 400 after the actor run timed out), Tank Ops gets one `ENTRY_ERRORS` notice with reason `APIFY_RUN_HTTP_ERROR`: the status, every header and the whole response body with the token redacted. A notice that does not fit one Telegram message is a short caption with the full text attached as a `.txt` file. The once-only rule is unchanged: an account is reported once, whatever status it fails with later (its key in `feeds.reported_errors` names the account, not the status), a referenced post once per post, and a failed run once per failure episode and status, not on every failing pass: a continuing outage with the same status stays silent, while a new status or a failure after a successful pass is reported again; Tank does not retry the paid run. Apify bills each run (about $2.16 per 30 days for the run's storage writes at this cadence, plus compute).

## Networks and database roles

| Network | Members | Reaches |
|---|---|---|
| `tank-net`, 172.30.60.0/24 | All services | Each other and the internet |
| `sandbox-net`, 172.30.61.0/24 | Session containers, PostgreSQL, ClickHouse | The internet and the two databases; not tank-capture |
| `replay-net`, 172.30.62.0/24, internal | Session containers of a replay, PostgreSQL | Only the database `tank_replay` |

The access rules of PostgreSQL are in its image (`deploy/postgres/pg_hba.conf`) and depend on these subnets. Change both in one commit.

| Role | May |
|---|---|
| `tank_owner`, no login | Own the tables and change the schema. Only the deployment uses it |
| `tank` | Read everything, add rows, and change the columns that hold a state. It cannot rewrite a card or a message (03 §14) |
| `tank_agent` | Read eight tables, from `sandbox-net` only, and `mkt` in ClickHouse |
| `tank_replay_agent` | The same eight tables, in `tank_replay` only |

For an administrator on the host: `docker exec -it -u postgres tank-postgres-1 psql -d tank`.

## Checks

After a deploy look at `docker ps`, `docker logs --tail 100 tank-tank-1` and `docker exec tank-tank-1 tank doctor`. `doctor` prints JSON with `ok` or a reason for every check, and exits with 1 if one fails.

- `tank sources check` shows the last read of every feed, `tank sources read-report` how many of the last 50 reads failed. `sources check --probe` asks every feed once without storing anything.
- `tank coverage` shows how complete the market data of every instrument is.
- The daily heartbeat and the stall alarm in Tank Ops are described in [OPS_MESSAGES.md](OPS_MESSAGES.md).
- `SELECT status, exception, last_success_time FROM system.view_refreshes` in ClickHouse shows whether the list of days to keep is current.

What waits is visible in the rows themselves:

```sql
SELECT status, count(*), min(next_attempt_at) FROM tank.items
WHERE status IN ('NEW', 'WITH_AGENT') GROUP BY 1;

SELECT session_id, event_id, turn_started_at, turn_attempts, next_turn_at, status_reason
FROM tank.agent_sessions WHERE status = 'OPEN' AND (turn_started_at IS NOT NULL OR next_turn_at IS NOT NULL);

SELECT kind, status, count(*), max(attempts) FROM tank.telegram_messages
WHERE status IN ('PENDING', 'FAILED', 'NEW') GROUP BY 1, 2;
```

**Restart.** Tank may be stopped at any time. Every row that is not finished is taken up again; a turn of the agent goes on from its last stored message. A Telegram message that was being sent at the moment of a crash can arrive twice, but is never lost. A second `tank serve` on the same database exits with an error.

## Retention and backups

When the heartbeat says `LOW DISK SPACE`, free space on the data disk before the next deploy: `tank-data`, `pg-data` and `clickhouse-data` share it. With less than 2 GiB free ClickHouse refuses inserts, merges and deletion (`NOT_ENOUGH_SPACE`), even `TRUNCATE`, so the space must come from elsewhere. Do not restart `tank-capture` meanwhile: the rows ClickHouse refused exist only in its memory and are written once space is back.

Nothing has to be started by hand. ClickHouse deletes by its table rules: prints after 30 days, except the days around MAJOR+ events; book summaries after 72 hours; everything else is kept. If the list of days to keep has not been refreshed for 1 hour, no print is deleted. PostgreSQL is cleaned by Tank once a day after 02:00 UTC; 02 §7.1 has the periods. If a day fails, it is tried again the next minute, and the heartbeat says that the deletion is overdue.

A changed retention threshold takes effect with the next deploy.

Backups are made by the operator outside this repository. Everything that cannot be fetched again is in the PostgreSQL database `tank`: take a `pg_dump`, restore it with `pg_restore` into an empty database. Before Tank starts on a restored copy, start it with `tank serve --hold`, so that waiting messages are not sent again, and check them. ClickHouse holds market history that the exchanges do not give back after some weeks; `/data` holds the working files of open sessions.

## Repairs

### Items without a result

`tank reanalyse` lists items that ended as FAILED because the agent gave no result (`AGENT_INCOMPLETE`) or its session failed (`SESSION_FAILED`). It changes nothing without `--apply`. With it, each listed item becomes NEW again and goes through the router; its old session is closed if it has no event and nothing waits in it. `--item-id` (repeatable) and `--limit` (default 100) narrow the selection.

### Entries skipped as duplicates

An entry with the same text as an earlier publication is stored as a DUPLICATE and does not become news (03 §3.1). `tank sources recapture SOURCE_ID EXTERNAL_ID...` lists such items and, with `--apply`, makes them NEW:

```sh
docker exec tank-tank-1 tank sources recapture S05 https://www.federalreserve.gov/newsevents/pressreleases/monetary20261028a.htm
docker exec tank-tank-1 tank sources recapture S05 https://www.federalreserve.gov/newsevents/pressreleases/monetary20261028a.htm --apply
```

### Token sheets

`tank token-context import` stores a file as the next revision of a token sheet ([TOKEN_CONTEXT.md](TOKEN_CONTEXT.md)).

## Review, replay, calibration

- `tank review` lists the cards and shows their evidence and delivery ([REVIEW.md](REVIEW.md)).
- `tank calibrate` scores labeled items and proposes cutoffs ([OFFLINE_CALIBRATION.md](OFFLINE_CALIBRATION.md)). By decision of the user of 2026-10-20 both cutoffs stay at the uncalibrated 0.5 until Tank has collected real news to label ([todo.md](../todo.md)).
- `tank replay CASE` runs a case with the clock of the past (03 §11.1). It needs the database `tank_replay` with the current schema and no rows. A step of a workflow empties it, because Tank has no right to change a schema; `scripts/deploy/replay.sh` does the work on the host. The Compose service `replay` runs the command with the session containers on `replay-net`; it takes the case file and `--database-url`, the address of `tank_replay`. The command refuses the production database and a database that is not empty. It creates a ClickHouse database for its market rows and drops it at the end.

## Market time and official accounts

One cutoff governs exchange times and the ends of completed bars. When Tank received a row is the time of collection and may be later than the cutoff for loaded history; a row stored after the assembly time of an assessment does not count in it. An official account is an authority only for its own subject: `@sama` has documented roles at World and OpenAI, not trust in general.

## Notes on single sources

S08 reads DTCC's official `/press-releases` HTML, discovers matching article links and fetches each article; it does not extract a Coveo query token from JavaScript. A loaded page on which no link matches counts as a failed read. Robinhood S13 follows its canonical host `robinhood.com/newsroom` and the cards in `__NEXT_DATA__`; paths under `/us/en/newsroom/` are accepted. For OKX order books tank-capture checks the sequence (`seqId`, `prevSeqId`), because OKX deprecated the checksum on 23 June 2026.
