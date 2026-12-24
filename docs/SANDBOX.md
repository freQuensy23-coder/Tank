# Session container

Every agent session has one Docker container of its own. In it run all commands, file tools and the browser of the agent. Tank creates it at the first use, keeps it between the turns, and removes it with its files when the session is closed. The code is `internal/agent/sandbox`; the image is `deploy/sandbox.Dockerfile`.

## What a container may do

- It runs as an ordinary user, without Linux capabilities and with `no-new-privileges`, on the ordinary Docker runtime. It has a limit on CPU (`TANK_SANDBOX_CPUS`), memory (`TANK_SANDBOX_MEMORY_MIB`) and the number of processes. It writes no Docker log.
- It never gets the Docker socket or a key of Tank. Its environment holds only the read-only database addresses of the role `tank_agent` and, for the scripts that need them, the keys named in 03 §13.
- It is on `sandbox-net`: the internet, PostgreSQL and ClickHouse. It cannot reach tank-capture or the model gateway. A container of a replay is on `replay-net`: only the database `tank_replay`, no internet.
- In PostgreSQL a script reads eight tables: `items`, `events`, `event_items`, `token_analyses`, `cards`, `calls`, `watches`, `supply_obs`. In ClickHouse it reads the database `mkt`. Every change to a table of Tank is refused, also after `SET default_transaction_read_only = off`. PostgreSQL still lets any role create temporary tables and large objects, take advisory locks and change the settings and the password of its own role; the old service allowed the same.
- Two sessions that run at the same time share `sandbox-net`, so one can open a connection to a port that the other listens on. Their files and processes are separate.
- There is no limit on disk space: a script can fill the disk of the host.
- Tank itself has access to the Docker socket, which gives the process rights equal to root on its host.

## Files

The folders of a session are on Tank's data volume, so they survive a new container and a new image:

| Path in the container | Content | Writable |
|---|---|---|
| `/workspace` | Work of the agent; `market_truth/` holds the readings that `get_market_truth` wrote | yes |
| `/mnt/session/outputs` | Files for the reader (`send_telegram_file`) | yes |
| `/workspace/uploads` | Files a reader sent | no |
| `/workspace/token-context` | Token sheets as they were at the start of the session | no |
| `/home/user/.skills` | The skills and the configuration files of Tank | no |

Once a day Tank removes the containers and folders of sessions that the database does not know or that are closed. It leaves alone what another process of Tank uses at that moment, such as a running replay.

If the image or a setting changes, Tank replaces the container at its next use. What was installed outside these folders is then gone, and the next turn tells the agent so. The conversation is not affected, because it is in PostgreSQL.

## Browser

The seven browser tools use one Chromium per container: Playwright 1.64.0 and its headless shell, driven by `/opt/tank/browser-worker.py`. The worker is a daemon behind a Unix socket; it opens no TCP port. Requests run one after the other, so a page stays open between calls.

- A tool call has 75 s for everything, from the start of the browser to the action. An action that takes longer, or a browser that does not start, ends the worker together with its own processes, and the next call starts a new one. The answer about such a failure may take 5 s more; one call to the container is limited to 90 s.
- The worker answers with exactly one line that starts with `__TANK_BROWSER_RPC_V1__`. Anything else is an error, not a page.
- The profile is `/workspace/.tank-browser/<hash of the session>/profile`. It starts empty, without any sign-in of the operator, and belongs to this session only. The browser is closed at the end of each turn, so cookies and local storage are on disk; open pages are not kept.
- The image build prepares the font cache of the browser (`deploy/openma_browser/prepare-font-cache.py`), because building it at the first page took longer than the time limit.

## Tests

`go test -tags docker ./internal/agent/sandbox` runs against a local Docker daemon and an image named by `TANK_TEST_SANDBOX_IMAGE`. The contracts of the browser worker are the Python files in `deploy/openma_browser`; `image-contract.py` checks a built image:

```sh
docker run --rm --network none \
  -v "$PWD/deploy/openma_browser/image-contract.py:/tmp/image-contract.py:ro" \
  <sandbox image> python3 /tmp/image-contract.py
```

The measurements of the former virtual machines are in `docs/verification/browser-*`.
