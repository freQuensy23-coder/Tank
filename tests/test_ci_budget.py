import runpy
from pathlib import Path

import pytest

CI_ROOT = Path(__file__).resolve().parents[1] / "scripts/ci"
BUDGET = runpy.run_path(str(CI_ROOT / "ci_budget.py"))


def passed_jobs(completed="2026-10-23T12:03:20Z"):
    names = sorted(BUDGET["REQUIRED_JOBS"])
    names += [f"image ({name}, ., Dockerfile)" for name in sorted(BUDGET["REQUIRED_IMAGES"])]
    return [
        {"name": name, "status": "completed", "conclusion": "success", "completed_at": completed}
        for name in names
    ]


def test_budget_starts_at_mr_creation_including_workflow_delay():
    event = {"action": "opened", "pull_request": {"created_at": "2026-10-23T12:00:00Z"}}
    run = {"created_at": "2026-10-23T12:01:00Z"}
    assert BUDGET["origin"](event, run) == BUDGET["timestamp"]("2026-10-23T12:00:00Z")


def test_new_commit_gets_its_own_feedback_budget():
    event = {"action": "synchronize", "pull_request": {"created_at": "2026-10-22T12:00:00Z"}}
    run = {"created_at": "2026-10-23T12:00:00Z"}
    assert BUDGET["origin"](event, run) == BUDGET["timestamp"](run["created_at"])


@pytest.mark.parametrize("action", ["opened", "synchronize"])
def test_rerun_uses_its_attempt_creation_before_queue_and_setup(action):
    calls = []
    event = {"action": action, "pull_request": {"created_at": "2026-10-22T12:00:00Z"}}

    def api(suffix, method, deadline):
        calls.append((suffix, method, deadline))
        if not suffix:
            return {"created_at": "2026-10-23T12:00:00Z", "run_attempt": 2}
        if suffix == "/attempts/2":
            return {
                "created_at": "2026-10-23T12:10:01Z",
                "run_started_at": "2026-10-23T12:10:00Z",
                "run_attempt": 2,
            }
        assert suffix == "/attempts/2/jobs?per_page=100&page=1"
        return {"jobs": passed_jobs("2026-10-23T12:11:40Z"), "total_count": len(passed_jobs())}

    outcome = BUDGET["watch"](
        event,
        api,
        now=lambda: BUDGET["timestamp"]("2026-10-23T12:11:41Z"),
        sleep=lambda _: pytest.fail("the current attempt is complete"),
    )

    assert outcome == {"budget_seconds": 900, "elapsed_seconds": 101}
    assert calls == [
        ("", "GET", None),
        ("/attempts/2", "GET", None),
        ("/attempts/2/jobs?per_page=100&page=1", "GET", BUDGET["timestamp"]("2026-10-23T12:25:00Z")),
    ]


def test_rerun_queued_past_its_own_budget_is_cancelled():
    calls = []

    def api(suffix, method, deadline):
        calls.append((suffix, method))
        if not suffix:
            return {"created_at": "2026-10-23T12:00:00Z", "run_attempt": 2}
        if suffix == "/attempts/2":
            return {
                "created_at": "2026-10-23T12:10:00Z",
                "run_started_at": "2026-10-23T12:13:30Z",
                "run_attempt": 2,
            }
        assert (suffix, method) == ("/force-cancel", "POST")
        return {}

    with pytest.raises(TimeoutError):
        BUDGET["watch"](
            {},
            api,
            now=lambda: BUDGET["timestamp"]("2026-10-23T12:25:01Z"),
            sleep=lambda _: pytest.fail("queue and setup must count"),
        )

    assert calls == [("", "GET"), ("/attempts/2", "GET"), ("/force-cancel", "POST")]


def test_first_attempt_does_not_drop_queue_time():
    run = {
        "created_at": "2026-10-23T12:00:00Z",
        "run_started_at": "2026-10-23T12:03:30Z",
        "run_attempt": 1,
    }
    assert BUDGET["origin"]({}, run) == BUDGET["timestamp"]("2026-10-23T12:00:00Z")


def test_budget_waits_for_all_lanes_and_images():
    deadline = BUDGET["timestamp"]("2026-10-23T12:04:00Z")
    jobs = passed_jobs()
    assert BUDGET["result"](jobs, deadline)
    assert not BUDGET["result"](jobs[:-1], deadline)
    jobs[0]["status"] = "in_progress"
    assert not BUDGET["result"](jobs, deadline)


@pytest.mark.parametrize("conclusion", ["failure", "skipped", "cancelled"])
def test_budget_cannot_be_green_when_required_lane_did_not_pass(conclusion):
    jobs = passed_jobs()
    jobs[0]["conclusion"] = conclusion
    with pytest.raises(ValueError, match="did not pass"):
        BUDGET["result"](jobs, BUDGET["timestamp"]("2026-10-23T12:04:00Z"))


def test_budget_rejects_late_success():
    with pytest.raises(ValueError, match="after"):
        BUDGET["result"](
            passed_jobs("2026-10-23T12:04:01Z"),
            BUDGET["timestamp"]("2026-10-23T12:04:00Z"),
        )


def test_queued_past_deadline_is_cancelled_without_accepting_results():
    calls = []

    def api(suffix, method, deadline):
        calls.append((suffix, method))
        return {"created_at": "2026-10-23T12:00:00Z"} if not suffix else {}

    def now():
        return BUDGET["timestamp"]("2026-10-23T12:15:01Z")

    with pytest.raises(TimeoutError):
        BUDGET["watch"]({}, api, now=now, sleep=lambda _: pytest.fail("must not wait"))
    assert calls == [("", "GET"), ("/force-cancel", "POST")]


def test_watcher_accepts_only_complete_results_within_budget():
    def api(suffix, method, deadline):
        if not suffix:
            return {"created_at": "2026-10-23T12:00:00Z"}
        assert method == "GET"
        return {
            "jobs": passed_jobs("2026-10-23T12:11:30Z"),
            "total_count": len(passed_jobs()),
        }

    def now():
        return BUDGET["timestamp"]("2026-10-23T12:11:31Z")

    outcome = BUDGET["watch"]({}, api, now=now, sleep=lambda _: pytest.fail("already complete"))
    assert outcome["elapsed_seconds"] == 691
