PROVENANCE = frozenset(
    {
        "agent_version",
        "agent_version_basis",
        "agent_version_reason",
        "code_version",
        "config_version",
        "model_id",
        "model_id_basis",
        "model_id_reason",
        "prompt_binding",
        "prompt_label",
        "prompt_version",
        "prompt_version_basis",
        "prompt_version_reason",
        "session_code_version",
        "session_config_version",
        "session_id",
    }
)
STATUSES = {"DONE": "OK"}
ROLES = ("UPGRADE", "DOWNGRADE", "INVALIDATION")


def compared(row, *without):
    return {name: value for name, value in row.items() if name not in PROVENANCE and name not in without}


def truth(row):
    kept = compared(row, "mta_id")
    return {
        "analysis_id": row["mta_id"],
        "event": row["event_id"],
        "token_id": row["token_id"],
        "cutoff": row["cutoff"],
        "truth": kept,
    }


def verdict(row, *without):
    kept = compared(row, "provenance", *without)
    kept["conditions"] = [compared(entry, "created_by", "last_shown_by") for entry in row["conditions"]]
    return kept


def evaluation(entry):
    given = entry["input"]
    return {
        "feed": "python",
        "event": given["event"]["event_id"],
        "token_id": given["beneficiary"].get("token_id"),
        "cutoff": given["market_truth"]["cutoff"],
        "decision": verdict(entry["decision"], "thresholds_version"),
    }


def decision(row):
    return {
        "feed": "own",
        "analysis_id": row.get("mta_id"),
        "event": row["event_id"],
        "token_id": row["token_id"],
        "cutoff": row["cutoff"],
        "action": row["action"],
        "decision": verdict(row),
    }


def card(row):
    assessment = row["card_struct"].get("assessment") or {}
    return {
        "event": row["event_id"],
        "version": row["version"],
        "kind": row["kind"],
        "class": assessment.get("class"),
        "token_ids": row["shown_tokens"],
        "immediate": row["delivery_immediate"],
        "text": row["card_text"],
        "telegram": row["rich_message"],
    }


def condition(row):
    expr, own = row["expr"], row["role"] not in ROLES
    found = {
        "watch_id": row["cond_id"],
        "event": row["event_id"],
        "token_id": row["token_id"],
        "kind": "METRIC",
        "origin": "ANALYST" if own else "DECISION",
        "role": None if own else row["role"],
        "text": row["human_text"],
        "expr": expr,
        "source_id": None,
        "due_at": None,
        "expires_at": row["expires_at"],
        "status": row["status"],
        "fired_at": row.get("fired_at"),
        "created_at": row["created_at"],
    }
    if "review_at" in expr:
        review = {
            "kind": "REVIEW",
            "text": expr["review_question"],
            "due_at": expr["review_at"],
            "expr": None,
        }
        found |= review
    return found


def milestones(jobs, moment, events, end):
    from tank.util import parse_time

    settled = {
        (event["event_id"], entry.get("milestone") or entry.get("kind"), moment(entry["due_at"]))
        for event in events
        for entry in event.get("milestone_resolutions") or []
        if entry.get("due_at")
    }
    fired = {
        (job["payload"]["event_id"], job["payload"]["milestone"]): job["created_at"]
        for job in jobs
        if job["type"] == "AGENT_MESSAGE" and job["payload"]["kind"] == "MILESTONE"
        if isinstance(job["payload"]["milestone"], str)
    }
    rows = []
    for job in jobs:
        if job["type"] != "MILESTONE_CHECK":
            continue
        given = job["payload"]
        at = fired.get((given["event_id"], given["milestone"]))
        status = "FIRED" if at else "EXPIRED" if job["status"] == "EXPIRED" else "ARMED"
        if (given["event_id"], given["milestone"], moment(given["due_at"])) in settled:
            status = "CONFIRMED"
        elif at and parse_time(job["expires_at"]) <= end:
            status = "EXPIRED"
        rows.append(
            {
                "watch_id": job["job_id"],
                "event": given["event_id"],
                "token_id": None,
                "kind": "MILESTONE",
                "origin": "ANALYST",
                "role": None,
                "text": given["milestone"],
                "expr": None,
                "source_id": given["source_id"],
                "due_at": given["due_at"],
                "expires_at": job["expires_at"],
                "status": status,
                "fired_at": moment(at) if at else None,
                "created_at": moment(job["created_at"]),
            }
        )
    return rows


def call(row):
    return {
        "call_id": row["call_id"],
        "event": row["event_id"],
        "token_id": row["token_id"],
        "card_version": row["opened_by_version"],
        "opened_at": row["opened_at"],
        "entry_price": row["entry_ref_price"],
        "invalidation_price": row["invalidation_price"],
        "closed_at": row.get("closed_at"),
        "closed_by": row.get("closed_by"),
    }


def tool_results(calls):
    real = [entry for entry in calls if not entry["tool"].startswith("@")]
    return [
        {
            "n": number,
            "tool": entry["tool"],
            "status": STATUSES.get(entry["status"], entry["status"]),
            "result": entry["shown"],
        }
        for number, entry in enumerate(real, 1)
    ]


def telegram(sent):
    numbers, rows = {}, []
    for number, message in enumerate(sent, 1):
        body = message["body"] or {}
        if message["method"] != "sendRichMessage":
            continue
        numbers[number] = len(rows) + 1
        reply = (body.get("reply_parameters") or {}).get("message_id")
        rows.append(
            {
                "n": len(rows) + 1,
                "chat": str(body["chat_id"]),
                "reply_to": numbers[reply] if reply else None,
                "rich": body["rich_message"],
            }
        )
    return rows


async def ops_cards(repo):
    from tank.ops_cards import render, snapshot

    rows = []
    for item in await repo.list("ingest.source_items", limit=100000):
        if item["source_id"] == "WEB":
            continue
        shown = render(await snapshot(repo, item["item_id"]))
        rows.append(
            {"source_id": item["source_id"], "external_id": item["external_id"], "html": shown["html"]}
        )
    return rows


async def collect(world, calls):
    from tank.util import iso, parse_time, utcnow

    async def rows(name):
        return await world.repo.list(name, limit=100000)

    jobs, cards = await rows("ops.jobs"), await rows("out.alerts")
    return {
        "truths": [truth(row) for row in await rows("ana.market_truth")],
        "decisions": [decision(row) for row in await rows("ana.decisions")]
        + [evaluation(entry) for entry in world.evaluations],
        "cards": [card(row) for row in cards],
        "tool_results": tool_results(calls),
        "watches": [condition(row) for row in await rows("ana.watch_conditions")]
        + milestones(jobs, lambda text: iso(parse_time(text)), await rows("evt.events"), utcnow()),
        "calls": [call(row) for row in await rows("ana.calls")],
        "ops_cards": await ops_cards(world.repo),
        "telegram": telegram(world.transport.sent),
    }
