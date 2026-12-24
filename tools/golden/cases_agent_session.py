import asyncio
from contextlib import asynccontextmanager
from types import SimpleNamespace

from tank.agents.sessions import SessionService
from tank.storage import MemoryRepository
from tank.telegram_inbox import closed_reason

GOLDEN = "internal/agent/session/testdata/golden/"
AT = "2026-12-24T00:00:00Z"
SESSION = "SES-1"
EVENT = "EVT-1"
QUESTION = 7


def closed_text(days):
    return closed_reason({"status": "ENDED", "archive_reason": "RETENTION", "archive_keep_days": days})[1]


def bare_service(**fields):
    service = object.__new__(SessionService)
    for name, value in fields.items():
        setattr(service, name, value)
    return service


async def reminder_rounds(items, done, lifecycle, class_round, limit, replay):
    repo = MemoryRepository()
    settings = SimpleNamespace(
        replay=replay,
        ops_progress_enabled=False,
        telegram_token="",
        telegram_ops_chat="",
        load_config=lambda name: {"agent_completion_reminders_per_session": limit},
    )
    log = [
        {"message_id": f"m{number}", "payload": {"kind": kind, "item_id": item, "session_id": SESSION}}
        for number, (item, kind) in enumerate(items)
    ]
    session = {"session_id": SESSION, "status": "OPEN", "message_log": log}
    for item, _ in items:
        await repo.put("ingest.source_items", item, {"item_id": item, "extraction_status": "PENDING"})
    if lifecycle:
        session["event_id"] = EVENT
        await repo.put("evt.events", EVENT, {"event_id": EVENT, "lifecycle": lifecycle})
    service = bare_service(repo=repo, settings=settings)
    rounds, seen, failed, flagged = [], 0, set(), set()
    while True:
        number = len(rounds) + 1
        for item, finished in done.items():
            row = await repo.get("ingest.source_items", item)
            if finished == number and row["extraction_status"] != "FAILED":
                await repo.put("ingest.source_items", item, {**row, "extraction_status": "DONE"})
        if lifecycle and class_round == number:
            row = await repo.get("evt.events", EVENT)
            await repo.put("evt.events", EVENT, {**row, "current_ems_id": "EMS-1"})
        await service.remind_incomplete(session)
        jobs = await repo.list("ops.jobs", filters={"type": "AGENT_MESSAGE"})
        payloads = sorted((job["payload"] for job in jobs), key=lambda payload: payload["reminder"])[seen:]
        seen += len(payloads)
        result = {"reminders": [], "exhausted": [], "unassessable": ""}
        for payload in payloads:
            log.append({"message_id": f"r{payload['reminder']}", "payload": dict(payload)})
            result["reminders"].append(
                {key: value for key, value in payload.items() if key != "turn_message_id"}
            )
        for item in dict.fromkeys(item for item, _ in items):
            row = await repo.get("ingest.source_items", item)
            if row["extraction_status"] == "FAILED" and item not in failed:
                failed.add(item)
                result["exhausted"].append(item)
            if row.get("assessment_incomplete") and item not in flagged:
                flagged.add(item)
                result["unassessable"] = item
        rounds.append(result)
        if not payloads:
            return rounds


class Response:
    def __init__(self, size):
        self.size = size
        self.status_code = 404 if size is None else 200

    async def aiter_bytes(self):
        yield bytes(self.size)


class Outputs:
    def __init__(self, size):
        self.size = size

    @asynccontextmanager
    async def stream(self, method, url, headers):
        yield Response(self.size)


class Telegram:
    async def send_session_file(self, question, call_id, filename, content, caption):
        return {"filename": filename, "bytes": len(content), "caption": caption or ""}


async def send_file(kind, arguments, size):
    service = bare_service(
        telegram=Telegram(), http=Outputs(size), url=lambda path: "http://native/" + path, headers=dict
    )
    session = {
        "session_id": SESSION,
        "active_message_id": "m",
        "message_log": [{"message_id": "m", "payload": {"kind": kind, "question_id": QUESTION}}],
    }
    sleep = asyncio.sleep
    asyncio.sleep = lambda seconds: sleep(0)
    try:
        return await service.send_file(session, arguments, "call")
    finally:
        asyncio.sleep = sleep


def cases():
    for days in [1, 2, 5, 7, 11, 21, 30, 101, 111, 121]:
        yield GOLDEN + "closed_text.jsonl.gz", str(days), closed_text, [days]

    new, joined, reminder = "NEW_ITEM", "ITEM_ADDED", "COMPLETION_REMINDER"
    rounds = {
        "one item never finished": ([["A", new]], {}, None, 0, 3, False),
        "one item finished at once": ([["A", new]], {"A": 1}, None, 0, 3, False),
        "one item finished after two reminders": ([["A", new]], {"A": 3}, None, 0, 20, False),
        "two items finished apart": ([["B", new], ["A", joined]], {"B": 2, "A": 4}, None, 0, 20, False),
        "the budget ends inside a round": ([["A", new], ["B", joined], ["C", joined]], {}, None, 0, 4, False),
        "one item twice": ([["A", new], ["B", joined], ["A", joined]], {"B": 1}, None, 0, 2, False),
        "no assessment": ([["A", new]], {"A": 1}, "OPEN", 0, 2, False),
        "assessment after a reminder": ([["A", new]], {"A": 1}, "OPEN", 2, 20, False),
        "item first and then assessment": (
            [["A", new], ["B", joined]],
            {"A": 1, "B": 3},
            "OPEN",
            5,
            20,
            False,
        ),
        "both kinds share the budget": ([["A", new]], {"A": 3}, "OPEN", 0, 4, False),
        "a closed event needs no assessment": ([["A", new]], {"A": 1}, "CLOSED", 0, 3, False),
        "an invalidated event needs no assessment": ([["A", new]], {"A": 1}, "INVALIDATED", 0, 3, False),
        "a merged event needs no assessment": ([["A", new]], {"A": 1}, "MERGED", 0, 3, False),
        "no reminder in a replay": ([["A", new], ["B", joined]], {}, None, 0, 20, True),
        "no assessment in a replay": ([["A", new]], {"A": 1}, "OPEN", 0, 20, True),
        "the default budget": ([["A", new], ["B", joined], ["C", joined]], {}, None, 0, 20, False),
    }
    for name, args in rounds.items():
        yield GOLDEN + "reminder_rounds.jsonl.gz", name, reminder_rounds, list(args)

    question = "USER_QUESTION"
    files = {
        "a file": (question, {"filename": "report.csv", "caption": "Rows"}, 5),
        "without a caption": (question, {"filename": "report.csv"}, 5),
        "an empty file": (question, {"filename": "empty.txt"}, 0),
        "dots and spaces": (question, {"filename": "..a b.txt"}, 1),
        "other alphabet": (question, {"filename": "отчёт.csv"}, 1),
        "the largest file": (question, {"filename": "a"}, 45 * 1024 * 1024),
        "one byte more": (question, {"filename": "a"}, 45 * 1024 * 1024 + 1),
        "missing": (question, {"filename": "gone.txt"}, None),
        "a news turn": (new, {"filename": "a"}, 1),
        "a reminder turn": (reminder, {"filename": "a"}, 1),
        "no name": (question, {}, 1),
        "null": (question, {"filename": None}, 1),
        "a number": (question, {"filename": 5}, 1),
    }
    for name in ["", ".", "..", "a/b", "/a", "a\\b", "../a"]:
        files[f"name {name!r}"] = (question, {"filename": name}, 1)
    for name, args in files.items():
        yield GOLDEN + "send_file.jsonl.gz", name, send_file, list(args)
