"""Reject late CI results and cancel only this workflow when its wall-clock budget expires."""

import json
import os
import time
import urllib.request
from datetime import datetime
from pathlib import Path

BUDGET_SECONDS = 900
FINISH_RESERVE_SECONDS = 5
REQUIRED_JOBS = {
    "lint-python",
    "lint-go",
    "mypy",
    "test / Python unit",
    "test / Python integration complete",
    "test / Node local units and contracts",
    "go / unit 1 of 2",
    "go / unit 2 of 2",
    "go / integration 1 of 4",
    "go / integration 2 of 4",
    "go / integration 3 of 4",
    "go / integration 4 of 4",
}
REQUIRED_IMAGES = {"tank", "tank-capture", "tank-sandbox", "tank-postgres", "tank-clickhouse"}


def timestamp(value: str) -> float:
    return datetime.fromisoformat(value.replace("Z", "+00:00")).timestamp()


def origin(event: dict, run: dict) -> float:
    if run.get("run_attempt", 1) > 1:
        return min(timestamp(run["created_at"]), timestamp(run["run_started_at"]))
    if event.get("action") == "opened" and "pull_request" in event:
        return timestamp(event["pull_request"]["created_at"])
    return timestamp(run["created_at"])


def result(jobs: list[dict], deadline: float) -> bool:
    required = []
    names = set()
    images = set()
    for job in jobs:
        name = job["name"]
        if name in REQUIRED_JOBS:
            names.add(name)
            required.append(job)
        elif name.startswith("image ("):
            images.add(name.removeprefix("image (").split(",", 1)[0].rstrip(")"))
            required.append(job)
    if names != REQUIRED_JOBS or images != REQUIRED_IMAGES:
        return False
    if any(job["status"] != "completed" for job in required):
        return False
    if any(job["conclusion"] != "success" for job in required):
        raise ValueError("a required CI job did not pass")
    if any(timestamp(job["completed_at"]) > deadline for job in required):
        raise ValueError("a required CI job completed after the CI deadline")
    return True


def watch(event: dict, api, now=time.time, sleep=time.sleep) -> dict:
    run = api("", "GET", None)
    attempt = run.get("run_attempt", 1)
    attempt_path = f"/attempts/{attempt}" if attempt > 1 else ""
    if attempt_path:
        run = api(attempt_path, "GET", None)
    start = origin(event, run)
    deadline = start + BUDGET_SECONDS
    while now() < deadline - FINISH_RESERVE_SECONDS:
        jobs = []
        page = 1
        while True:
            response = api(f"{attempt_path}/jobs?per_page=100&page={page}", "GET", deadline)
            jobs.extend(response["jobs"])
            if len(jobs) >= response["total_count"]:
                break
            page += 1
        if result(jobs, deadline) and now() < deadline - FINISH_RESERVE_SECONDS:
            return {"budget_seconds": BUDGET_SECONDS, "elapsed_seconds": round(now() - start, 2)}
        sleep(min(2, max(0, deadline - FINISH_RESERVE_SECONDS - now())))
    print(
        f"::error::CI exceeded its {BUDGET_SECONDS}-second wall-clock budget, including queue and setup",
        flush=True,
    )
    api("/force-cancel", "POST", None)
    raise TimeoutError(f"CI did not finish within {BUDGET_SECONDS} seconds")


def main() -> None:
    repository = os.environ["GITHUB_REPOSITORY"]
    run_id = int(os.environ["GITHUB_RUN_ID"])
    token = os.environ["GH_TOKEN"]
    base = f"https://api.github.com/repos/{repository}/actions/runs/{run_id}"

    def api(suffix, method, deadline):
        timeout = 5 if deadline is None else max(0.1, min(5, deadline - time.time()))
        request = urllib.request.Request(
            base + suffix,
            data=b"{}" if method == "POST" else None,
            method=method,
            headers={
                "Authorization": f"Bearer {token}",
                "Accept": "application/vnd.github+json",
                "X-GitHub-Api-Version": "2022-11-28",
                "Content-Type": "application/json",
            },
        )
        with urllib.request.urlopen(request, timeout=timeout) as response:
            body = response.read()
        return json.loads(body) if body else {}

    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())
    try:
        outcome = watch(event, api)
    except (ValueError, TimeoutError, OSError) as error:
        print(f"::error::{error}", flush=True)
        raise SystemExit(1) from error
    with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as output:
        output.write(
            f"All required checks passed in {outcome['elapsed_seconds']} s; limit: {BUDGET_SECONDS} s.\n"
        )
    print(json.dumps(outcome))


if __name__ == "__main__":
    main()
