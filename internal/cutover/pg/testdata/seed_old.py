import asyncio
import copy
import gzip
import json
import os
import re
import sys
import types
from datetime import UTC, datetime, timedelta
from pathlib import Path

import psycopg
from psycopg import sql
from psycopg.types.json import Jsonb

from tank.ops_entry_errors import report_entry_errors
from tank.storage import PostgresRepository
from tank.telegram_inbox import TelegramInbox, question_id_for, record_answer
from tank.util import iso, sha256

NOW = datetime(2026, 12, 24, 1, 20, tzinfo=UTC)
WORLDS = [
    "test_e2e_py_test_full_sse_pipeline_postgres_True_.1",
    "test_e2e_py_test_runtime_autonomous_source_to_telegram.1",
    "test_event_tools_py_test_live_update_survives_restart_and_delivers_at_boundary_with_retry_postgres_.1",
    "test_event_tools_py_test_native_prompt_snapshot_producer_reaches_versioned_event_tools_True_postgres_.1",
    "test_ops_cards_py_test_burst_is_one_message_and_later_change_edits_it_across_restart_postgres_.1",
    "test_telegram_followups_py_test_answer_ledger_rows_satisfy_the_delivery_schema_and_route_replies_postgres_.1",
]
ALERTS, OPS = "-1001", "-1002"
SKIPPED = {"ops.llm_usage", "ops.tool_calls", "ops.schema_migrations"}


def content_hash(item):
    body = " ".join(((item.get("title") or "") + " " + (item.get("text") or "") + " " + (item.get("quoted") or "")).split())
    identity = {"source_id": item["source_id"], "external_id": item["external_id"], "media": item.get("media", [])}
    return sha256(body) if body else sha256(identity)


def at(minutes=0, days=0):
    return iso(NOW + timedelta(minutes=minutes, days=days))


async def load(dsn, folder):
    async with await psycopg.AsyncConnection.connect(dsn, autocommit=True) as conn:
        await conn.execute("SET session_replication_role = replica")
        await conn.execute("ALTER TABLE out.ops_notices DROP CONSTRAINT current_notice_kind")
        found = await conn.execute(
            "SELECT table_schema || '.' || table_name, array_agg(column_name::text ORDER BY ordinal_position)"
            " FROM information_schema.columns WHERE is_generated = 'NEVER' GROUP BY 1"
        )
        columns = dict(await found.fetchall())
        for world in WORLDS:
            for line in (folder / (world + ".jsonl")).read_text().splitlines():
                table, row = json.loads(line)[:2]
                if table in SKIPPED:
                    continue
                name = sql.Identifier(*table.split("."))
                fields = sql.SQL(", ").join(map(sql.Identifier, columns[table]))
                await conn.execute(
                    sql.SQL(
                        "INSERT INTO {} ({}) OVERRIDING SYSTEM VALUE"
                        " SELECT {} FROM jsonb_populate_record(NULL::{}, %s) ON CONFLICT DO NOTHING"
                    ).format(name, fields, fields, name),
                    (Jsonb(row),),
                )
        await conn.execute("SELECT setval(pg_get_serial_sequence('out.deliveries', 'id'), 100000)")


class Seed:
    def __init__(self, repo):
        self.repo = repo

    async def one(self, table, **filters):
        return copy.deepcopy((await self.repo.list(table, filters=filters, limit=1))[0])

    async def job(self, kind, payload, key, *, status="QUEUED", minutes=0, **extra):
        job = await self.repo.enqueue(kind, payload, key, expires_at=at(days=1), **extra)
        job = await self.repo.get("ops.jobs", job["job_id"])
        job.update(created_at=at(minutes), status=status)
        if status in ("DONE", "FAILED", "EXPIRED"):
            job["finished_at"] = at(minutes)
        if status in ("FAILED", "EXPIRED"):
            job["last_error"] = "HTTPStatusError: 500"
        await self.repo.put("ops.jobs", job["job_id"], job)

    async def item(self, name, **changes):
        base = await self.one("ingest.source_items", source_id="S30")
        item_id = "ITM-SEED-" + name
        base.update(
            item_id=item_id, external_id="ext-" + name, title="Title " + name, text="Text of " + name, url="https://a.example/" + name
        )
        base.update(changes)
        base["content_hash"] = content_hash(base)
        await self.repo.put("ingest.source_items", item_id, base)
        return item_id

    async def event(self, name, **changes):
        base = await self.one("evt.events", lifecycle="INVALIDATED")
        for key in ("terminal_alert_id", "terminal_alert_version", "session_finalized_at", "session_id"):
            base.pop(key, None)
        event_id = "EVT-SEED-" + name
        base.update(event_id=event_id, lifecycle="ANALYZING", negative_marker=None, statement="Statement " + name)
        base.update(changes)
        await self.repo.put("evt.events", event_id, base)
        return event_id

    async def reading(self, name, event_id, item_id, *, link="ORIGIN", minutes=0):
        observation = await self.one("evt.event_observations", link_type="ORIGIN")
        observation.update(
            obs_id="OBS-SEED-" + name, item_id=item_id, event_id=event_id, link_type=link, observed_at=at(minutes)
        )
        await self.repo.put("evt.event_observations", observation["obs_id"], observation)
        claim = await self.one("evt.claims")
        claim.update(
            claim_id="CLM-SEED-" + name, obs_id=observation["obs_id"], event_id=event_id,
            evidence=[{"item_id": item_id, "quote": "Text"}], quote="Text", accepted=True,
        )
        await self.repo.put("evt.claims", claim["claim_id"], claim)

    async def session(self, name, event_id, *, status="OPEN", minutes=0, items=(), **changes):
        base = await self.one("ops.agent_sessions")
        for key in ("archived_at", "terminal_failure", "remote_state", "termination_receipt", "opened_by_item", "active_message_id"):
            base.pop(key, None)
        session_id = "sesn_seed_" + name
        base.update(
            session_id=session_id, event_id=event_id, status=status, opened_at=at(minutes), created_at=at(minutes),
            last_item_at=at(minutes), last_message_at=at(minutes), item_id=items[0] if items else None, proposal_id=None, opened_by_item=items[0] if items else "ITM-SEED-first",
            message_log=[
                {"message_id": sha256([name, item]), "payload": {"kind": "NEW_ITEM", "item_id": item}, "requested_at": at(minutes), "sent_at": at(minutes)}
                for item in items
            ],
        )
        base.update(changes)
        await self.repo.put("ops.agent_sessions", session_id, base)
        return session_id

    async def alert(self, name, event_id, version, *, kind="UPDATE", **changes):
        base = await self.one("out.alerts", kind="FULL")
        alert_id = "ALR-SEED-" + name
        base.update(
            alert_id=alert_id, event_id=event_id, version=version, kind=kind, session_id=None, decisions=[],
            generated_at=at(version), delivery_not_before=at(version), delivery_immediate=False,
        )
        base.update(changes)
        await self.repo.put("out.alerts", f"{alert_id}:{version}", base, immutable=True)
        return alert_id

    async def deliver(self, alert_id, version, **extra):
        payload = {"alert_id": alert_id, "version": version, "channel": "telegram:alerts"}
        await self.job("DELIVER", payload, f"{alert_id}:{version}:telegram:alerts", **extra)

    async def ledger(self, name, **row):
        await self.repo.put("out.deliveries", "DLV-SEED-" + name, {"attempt": 1, "at": at(1), **row}, immutable=True)


async def items(seed):
    for stored in await seed.repo.list("ingest.source_items"):
        await seed.repo.put("ingest.source_items", stored["item_id"], {**stored, "content_hash": content_hash(stored)})
    waiting = {"decision": None, "pending_reason": "AWAITING_FILTER"}
    skip = {"decision": "SKIP", "p_relevant": 0.1}
    send = {"decision": "SEND", "p_relevant": 0.8}
    done = {"route": {"decision": "ADDED", "event_id": "EVT-SEED-open"}, "routing_scores": {"EVT-SEED-open": 0.9}}
    await seed.item("skipped", relevance=skip, route=None, extraction_status="PENDING", status="SKIPPED")
    await seed.item("unfiltered", relevance=waiting, route=None, extraction_status="PENDING", deferrable=False)
    await seed.job("FILTER_ITEM", {"item_id": "ITM-SEED-unfiltered"}, "ITM-SEED-unfiltered:FILTER")
    await seed.item("filterfailed", relevance=waiting, route=None, extraction_status="PENDING")
    await seed.job("FILTER_ITEM", {"item_id": "ITM-SEED-filterfailed"}, "ITM-SEED-filterfailed:FILTER", status="FAILED")
    await seed.item("filterexpired", relevance=waiting, route=None, extraction_status="PENDING")
    await seed.job("FILTER_ITEM", {"item_id": "ITM-SEED-filterexpired"}, "ITM-SEED-filterexpired:FILTER", status="EXPIRED")
    await seed.item("unrouted", relevance=send, route=None, extraction_status="PENDING")
    await seed.job("ROUTE_ITEM", {"item_id": "ITM-SEED-unrouted"}, "ITM-SEED-unrouted:ROUTE")
    await seed.item("bypassed", relevance={"decision": "ALWAYS"}, filter_score=None, route=None, extraction_status="PENDING")
    await seed.item("routefailed", relevance=send, route=None, extraction_status="PENDING")
    await seed.job("ROUTE_ITEM", {"item_id": "ITM-SEED-routefailed"}, "ITM-SEED-routefailed:ROUTE", status="FAILED")
    await seed.item("queued", relevance=send, extraction_status="PENDING")
    await seed.job("AGENT_MESSAGE", {"kind": "NEW_ITEM", "item_id": "ITM-SEED-queued"}, "ITM-SEED-queued:NEW_ITEM", minutes=1)
    await seed.item("added", relevance=send, extraction_status="PENDING", reanalysis_attempt=2, **done)
    await seed.job(
        "AGENT_MESSAGE",
        {"kind": "ITEM_ADDED", "item_id": "ITM-SEED-added", "event_id": "EVT-SEED-open", "reanalysis_attempt": 2},
        "ITM-SEED-added:ITEM_ADDED:reanalysis:2", minutes=2,
    )
    await seed.item("unfinished", relevance=send, extraction_status="RUNNING", **done)
    await seed.item("incomplete", relevance=send, extraction_status="FAILED", extraction_reason="AGENT_INCOMPLETE")
    await seed.item("sessionfailed", relevance=send, extraction_status="FAILED", extraction_reason="SESSION_FAILED")
    await seed.item("legacyreminded", relevance=send, extraction_status="FAILED", extraction_reason="AGENT_REMINDED")
    await seed.item("noevent", relevance=send, extraction_status="SKIPPED", extraction_reason="Not a change")
    await seed.item("unassessed", relevance=send, extraction_status="DONE", assessment_incomplete=True, **done)
    await seed.item("open", relevance=send, extraction_status="DONE", **done)
    await seed.item("first", relevance=send, extraction_status="DONE")
    await seed.item("moved", relevance=send, extraction_status="DONE")
    await seed.item("long", relevance=skip, route=None, extraction_status="PENDING", external_id="x" * 1500, title=None, quoted="A quote", media=[{"type": "photo", "url": "https://a.example/p.jpg"}])
    await seed.item("media", relevance=skip, route=None, external_id="y" * 1200, title="", text="", media=[{"type": "photo", "url": "https://a.example/q.jpg"}])
    await seed.item("release", source_id="S25", feed="https://github.com/Owner/Repo/releases.atom", relevance=skip, route=None, extraction_status="PENDING")
    change = {"changes": [{"before": None, "after": {"venue": "OKX", "base": "BTC", "symbol": "BTC-USDT-SWAP"}}, {"before": {"venue": "OKX", "symbol": "OLD-USDT"}, "after": None}]}
    await seed.item("listing", source_id="S14", relevance=skip, route=None, extraction_status="PENDING", text=json.dumps(change))


async def feeds(seed):
    read = {"status": "HEALTHY", "fetched_at": at(), "last_attempt_at": at(), "recent_reads": [[at(-i), i % 7 != 0] for i in range(60)], "etag": "e", "last_modified": "m"}

    def row(name, **more):
        fields = {"item_id": "ITM-WAIT-" + name, "external_id": "wait-" + name, "title": "Waiting " + name, "text": "Waiting text " + name, "url": "https://a.example/w/" + name, "observed_at": at(), "published_at": at(-30), "published_at_precision": "EXACT", "published_prec": "EXACT"}
        fields.update(more)
        return fields

    async def put(key, **more):
        await seed.repo.put("ops.source_checkpoints", key, {"source_id": key.split(":")[0], **read, "last_success_at": at(), "updated_at": at(), **more})

    await put("S01:0", pending_batches=[{"kind": "html", "acquired_at": at(), "coverage": {}, "rows": [row("page"), {"external_id": "old-format"}]}], last_success_at=None)
    await put("S03:0", discovery_checkpoint="b-1", pending_batches=[{"kind": "rss", "acquired_at": at(), "coverage": {"discovery_checkpoint": "b-2"}, "rows": [row("feed"), row("feedtwo")]}])
    instruments = {"BTC-USDT": {"venue": "OKX", "symbol": "BTC-USDT"}}
    await put("S14:0", pending_batches=[{"kind": "instruments", "acquired_at": at(), "coverage": {}, "rows": [row("listing")]}], duplicate_ids=["ITM-SEED-listing"])
    await seed.repo.put("ops.source_checkpoints", "S14:0:instruments", {"source_id": "S14", "sha256": "d" * 64, "instruments": instruments, "updated_at": at()})
    await put("S24:0", discovery_checkpoint="p-9", pending_proposals=["p-1", "p-2"])
    await put("S29:0", account_cursors={"sec_news": "1900"}, error="HTTPStatusError", status="DEGRADED")
    await put("S30:99")
    never = {"source_id": "S09", "status": "DEGRADED", "last_attempt_at": at(), "updated_at": at(), "error": {"type": "ConnectError"}}
    await seed.repo.put("ops.source_checkpoints", "S09:0", never)
    await seed.repo.put("ops.source_checkpoints", "telegram:legacy-alerts-chat", {"source_id": "telegram:legacy-alerts-chat", "cursor": ALERTS, "updated_at": at()})
    base = {"event_id": "EVT-SEED-open", "source_id": "S03", "status": "ACTIVE", "created_at": at()}
    await seed.repo.put("ops.source_escalations", "ESC-1", {**base, "escalation_id": "ESC-1", "trigger": "MAJOR", "expires_at": at(90)})
    await seed.repo.put("ops.source_escalations", "ESC-2", {**base, "escalation_id": "ESC-2", "trigger": "MAJOR", "expires_at": at(-5)})
    await seed.repo.put("ops.source_escalations", "ESC-3", {**base, "escalation_id": "ESC-3", "trigger": "MILESTONE", "expires_at": at(90), "source_id": "S24"})


async def events(seed):
    next_step = {"kind": "Vote ends", "due_at": at(600), "source_id": "S24", "status": "PENDING"}
    resolution = {
        "resolution_id": "RES-1", "kind": "Launch", "due_at": at(-60), "outcome": "Launched", "quotes": ["Text"],
        "evidence": ["CLM-SEED-open"], "confirmed_at": at(-1), "status": "CONFIRMED",
    }
    await seed.event("open", next_milestone=next_step, milestone_resolutions=[resolution], milestone_resolution_id="RES-1", milestone_resolved=True, tokens_mentioned=["ethereum:ETH"])
    await seed.reading("open", "EVT-SEED-open", "ITM-SEED-open")
    await seed.event("survivor", lifecycle="MONITORING", checked_sources=["https://b.example"], failed_checks=[{"source": "x"}])
    await seed.event("absorbed", lifecycle="MERGED", merged_into="EVT-SEED-survivor")
    await seed.event("absorbedearlier", lifecycle="MERGED", merged_into="EVT-SEED-absorbed")
    await seed.reading("first", "EVT-SEED-survivor", "ITM-SEED-first")
    await seed.reading("moved", "EVT-SEED-survivor", "ITM-SEED-moved", link="CORROBORATION", minutes=1)
    contradiction = await seed.one("ana.contradictions")
    contradiction.update(contradiction_id="CTR-SEED-moved", event_id="EVT-SEED-absorbed", evidence=["CLM-SEED-moved"], type="UNRESOLVED")
    await seed.repo.put("ana.contradictions", "CTR-SEED-moved", contradiction)
    contradiction.update(contradiction_id="CTR-SEED-kept", event_id="EVT-SEED-survivor")
    await seed.repo.put("ana.contradictions", "CTR-SEED-kept", contradiction)
    await seed.event("closed", lifecycle="CLOSED")
    await seed.job("AGENT_MESSAGE", {"kind": "ITEM_ADDED", "event_id": "EVT-SEED-survivor", "item_id": "ITM-SEED-moved", "session_id": None}, "merge:OBS-SEED-moved", minutes=3)
    observations = await seed.one("evt.claims", claim_id="CLM-SEED-open")
    observations.update(claim_id="CLM-SEED-rejected", accepted=False)
    await seed.repo.put("evt.claims", "CLM-SEED-rejected", observations)


async def conditions(seed):
    base = await seed.one("ana.watch_conditions", role="INVALIDATION")
    base.update(event_id="EVT-SEED-open", token_id="ethereum:ETH", expires_at=at(days=5), created_at=at())

    async def put(name, **changes):
        row = {**base, "cond_id": "CND-SEED-" + name, **changes}
        await seed.repo.put("ana.watch_conditions", row["cond_id"], row)
        return row

    await put("armed")
    await put("rearmed", rearmed_from="CND-SEED-old")
    await put("cleared", rearmed_from="CND-SEED-old", cleared_at=at())
    fired = await put("fired", status="FIRED", fired_at=at(1))
    await put("used", status="FIRED", fired_at=at(1), consumed_by="DEC-1")
    await put("expired", status="EXPIRED")
    await put("milestone", expr={"metric": "milestone.outcome", "op": "==", "value": "Launched"})
    review = await put("review", status="FIRED", fired_at=at(2), token_id=None, agent_defined=True, role=None, expr={"review_at": at(2), "review_question": "Has it started?"})
    await seed.job("AGENT_MESSAGE", {"kind": "CONDITION_FIRED", "event_id": "EVT-SEED-open", "condition": fired, "token_id": "ethereum:ETH"}, "EVT-SEED-open:CONDITION_FIRED:CND-SEED-fired", minutes=4)
    await seed.job("AGENT_MESSAGE", {"kind": "CONDITION_FIRED", "event_id": "EVT-SEED-open", "condition": review, "review_at": at(2), "review_question": "Has it started?"}, "EVT-SEED-open:CONDITION_FIRED:CND-SEED-review", minutes=5)
    told = {"verification_required": True, "outcome": None, "quotes": [], "evidence": [], "instruction": "Verify"}
    await seed.job("AGENT_MESSAGE", {"kind": "MILESTONE", "event_id": "EVT-SEED-open", "milestone": "Vote ends", **told}, f"EVT-SEED-open:MILESTONE:Vote ends:{at(600)}", minutes=6)
    missed = {"kind": "Listing", "due_at": at(-300), "status": "MISSED"}
    await seed.job("AGENT_MESSAGE", {"kind": "MILESTONE", "event_id": "EVT-SEED-survivor", "milestone": missed, **told}, f"EVT-SEED-survivor:MILESTONE:missed:Listing:{at(-300)}", minutes=7)
    accepted = {**told, "outcome": "Done", "verification_required": False}
    await seed.job("AGENT_MESSAGE", {"kind": "MILESTONE", "event_id": "EVT-SEED-survivor", "milestone": "Unlock", **accepted}, f"EVT-SEED-survivor:MILESTONE:Unlock:{at(-200)}", minutes=8)


async def sessions(seed):
    await seed.session("older", "EVT-SEED-open", minutes=0, items=["ITM-SEED-open"])
    await seed.session("newer", "EVT-SEED-open", minutes=5, items=["ITM-SEED-unassessed", "ITM-SEED-unfinished"], completion_reminders_sent=1)
    await seed.session("ended", "EVT-SEED-closed", status="ENDED", items=["ITM-SEED-noevent"], archived_at=at(9), archive_reason="RETENTION", archive_keep_days=7)
    await seed.session("failed", None, status="FAILED", items=["ITM-SEED-sessionfailed"], terminal_failure={"error": {"type": "session_error"}}, model_id=None, prompt_version=None)
    await seed.session("scout", None, proposal_id="PRP-1")
    await seed.session("unnamed", None)
    await seed.job("AGENT_MESSAGE", {"kind": "COMPLETION_REMINDER", "session_id": "sesn_seed_newer", "item_id": "ITM-SEED-unfinished", "reminded_kind": "NEW_ITEM", "attempt": 1, "reminder": 1, "reminder_limit": 3}, "sesn_seed_newer:ITM-SEED-unfinished:COMPLETION_REMINDER:1", minutes=9)


async def cards(seed):
    await seed.alert("open", "EVT-SEED-open", 1, kind="FULL", session_id="sesn_seed_newer")
    sent = {"alert_id": "ALR-SEED-open", "version": 1, "channel": "telegram:alerts"}
    await seed.ledger("open-1-generated", **sent, status="GENERATED")
    await seed.ledger("open-1", **sent, status="SENT", message_ref="501", sent_at=at(1))
    await seed.alert("open", "EVT-SEED-open", 2, kind="UPDATE")
    await seed.deliver("ALR-SEED-open", 2)
    await seed.alert("open", "EVT-SEED-open", 3, kind="UPDATE")
    await seed.deliver("ALR-SEED-open", 3)
    await seed.ledger("open-3", alert_id="ALR-SEED-open", version=3, channel="telegram:alerts", status="FAILED", error="ReadTimeout")
    await seed.alert("survivor", "EVT-SEED-survivor", 1, kind="FULL")
    failed = {"alert_id": "ALR-SEED-survivor", "version": 1, "channel": "telegram:alerts", "chat_id": ALERTS}
    await seed.ledger("survivor-1", **failed, status="FAILED", attempt=5, terminal=True, error="RuntimeError")
    await seed.alert("closed", "EVT-SEED-closed", 1, kind="FULL")
    call = await seed.one("ana.calls")
    call.update(call_id="CAL-SEED-open", event_id="EVT-SEED-open", token_id="ethereum:ETH", status="OPEN", opened_by_alert="ALR-SEED-open", opened_by_version=1, opened_at=at(1), closed_at=None, closed_by=None)
    await seed.repo.put("ana.calls", "CAL-SEED-open", call)
    call.update(call_id="CAL-SEED-expired", token_id="bitcoin:BTC", status="CLOSED", closed_at=at(3), closed_by="EXPIRED")
    await seed.repo.put("ana.calls", "CAL-SEED-expired", call)
    await seed.job("AGENT_MESSAGE", {"kind": "CALL_EXPIRED", "event_id": "EVT-SEED-open", "call": call}, "EVT-SEED-open:CALL_EXPIRED:CAL-SEED-expired", minutes=10)
    for number, (subject, version) in enumerate([("EVT-SEED-closed", None), ("ALR-SEED-open", 1), ("ALR-SEED-open", 9), ("nothing", None)]):
        review = {"review_id": f"REV-{number}", "subject": subject, "label": "CATCH", "at": at(number), "notes": "", "reviewer": "a"}
        await seed.repo.put("qa.reviews", review["review_id"], review if version is None else {**review, "version": version})


async def telegram(seed):
    settings = types.SimpleNamespace(telegram_token="t", telegram_alerts_chat=ALERTS, telegram_ops_chat=OPS, ops_progress_enabled=True)
    inbox = TelegramInbox(seed.repo, settings, http=object())

    def message(number, text, **more):
        return {"message_id": number, "date": int(NOW.timestamp()), "chat": {"id": 77, "type": "private"}, "from": {"id": 9}, "text": text, **more}

    async def store(number, text, status=None, **more):
        body = message(number, text, **more)
        await inbox.store(body, number)
        if status:
            row = await seed.repo.get("ops.telegram_messages", f"77:{number}")
            row.update(status=status)
            await seed.repo.put("ops.telegram_messages", f"77:{number}", row)
        return question_id_for(77, number)

    async def ask(number, session_id, event_id, **more):
        question_id = await store(number, f"Question {number}", "QUESTION", reply_to_message={"message_id": 501}, **more)
        question = {
            "question_id": question_id, "session_id": session_id, "event_id": event_id, "status": "QUEUED", "text": f"Question {number}",
            "chat_id": "77", "user_id": "9", "reply_to_message_id": number, "forwarded_message_id": None, "attachments": [], "asked_at": at(number / 10),
        }
        await seed.repo.put("out.user_questions", question_id, question)
        return question_id

    photo = [{"file_id": "small", "file_unique_id": "s", "width": 10, "height": 10, "file_size": 5}, {"file_id": "large", "file_unique_id": "l", "width": 90, "height": 90, "file_size": 900}]
    await store(10, "Not handled yet")
    await store(11, "Broken", "FAILED")
    row = await seed.repo.get("ops.telegram_messages", "77:11")
    await seed.repo.put("ops.telegram_messages", "77:11", {**row, "attempts": 5, "last_error": "KeyError"})
    await store(12, "Chat", "IGNORED")
    noticed = await store(13, "Notice was sent, the row was not settled")
    base = {"channel": "telegram:answer", "chat_id": "77", "attempt": 1}
    await seed.ledger("notice-13", **base, question_id=noticed, purpose="NOTICE", status="SENT", text="Hint", message_ref="613")
    waiting = await ask(20, "sesn_seed_newer", "EVT-SEED-open", photo=photo)
    await seed.job("AGENT_MESSAGE", {"kind": "USER_QUESTION", "session_id": "sesn_seed_newer", "question_id": waiting}, waiting, priority=0, minutes=11)
    ended = await ask(21, "sesn_seed_ended", "EVT-SEED-closed")
    await seed.job("AGENT_MESSAGE", {"kind": "USER_QUESTION", "session_id": "sesn_seed_ended", "question_id": ended}, ended, priority=0, minutes=11)
    failed = await ask(22, "sesn_seed_failed", None)
    await seed.job("AGENT_MESSAGE", {"kind": "USER_QUESTION", "session_id": "sesn_seed_failed", "question_id": failed}, failed, priority=0, minutes=12)
    ready = await ask(23, "sesn_seed_newer", "EVT-SEED-open")
    await record_answer(seed.repo, ready, "**Bold** answer", status="ANSWERED")
    partly = await ask(24, "sesn_seed_newer", "EVT-SEED-open")
    await record_answer(seed.repo, partly, "One\n" + "x" * 3990 + "\nTwo " + "y" * 3000, status="ANSWERED")
    question = await seed.repo.get("out.user_questions", partly)
    question["answer_delivery_plan"] = [{"text": "One", "entities": [{"type": "bold", "offset": 0, "length": 3}]}, {"text": "Two", "entities": []}, {"text": "Three", "entities": []}]
    await seed.repo.put("out.user_questions", partly, question)
    part = {**base, "question_id": partly, "session_id": "sesn_seed_newer", "purpose": "ANSWER", "chunks": 3}
    await seed.ledger("part-0", **part, chunk=0, status="SENT", text="One", message_ref="624")
    await seed.ledger("part-1", **part, chunk=1, status="GENERATED", text="Two")
    file = {**base, "question_id": partly, "session_id": "sesn_seed_newer", "purpose": "ATTACHMENT", "call_id": "call_1", "filename": "a.csv"}
    await seed.ledger("file-1", **file, status="SENT", message_ref="625", text="A table", bytes=12)
    await seed.ledger("file-2", **{**file, "call_id": "call_2"}, status="FAILED")
    prompted = await store(25, "", "PROMPTED")
    await seed.repo.put("out.user_questions", prompted, {"question_id": prompted, "session_id": "sesn_seed_newer", "event_id": "EVT-SEED-open", "status": "PROMPTED", "chat_id": "77", "user_id": "9", "asked_at": at()})
    await seed.ledger("prompt-25", **base, question_id=prompted, session_id="sesn_seed_newer", purpose="PROMPT", status="SENT", text="Which question?", message_ref="626")


async def notices(seed):
    async def put(notice_id, kind, *, sent=None, wait=False, **more):
        await seed.repo.put("out.ops_notices", notice_id, {"notice_id": notice_id, "kind": kind, "text": "a < b", "created_at": at(), "created_by": "seed", **more}, immutable=True)
        if sent:
            await seed.ledger("n-" + notice_id, notice_id=notice_id, channel="telegram:ops", status="SENT", message_ref=sent, chat_id=OPS, sent_at=at(2))
        if wait:
            await seed.job("DELIVER", {"notice_id": notice_id, "channel": "telegram:ops"}, notice_id)

    await put("heartbeat_2026-12-24", "HEARTBEAT", sent="701")
    await put("heartbeat_2026-12-23", "HEARTBEAT")
    await put("agent_stall_20261224T0115", "AGENT_STALL", wait=True, reasons=["BACKLOG"])
    await put("agent_stall_20261223T0115", "AGENT_STALL", sent="702", reasons=["BACKLOG"])
    await seed.repo.put("ops.scheduler_checkpoints", "agent_stall", {"checkpoint_id": "agent_stall", "at": at(), "state": {"notice_id": "agent_stall_20261224T0115"}})
    await put("delivery_failed_ALR-SEED-survivor_1", "DELIVERY_FAILED", wait=True, subject_id="ALR-SEED-survivor")
    await put("delivery_failed_ALR-GONE_1", "DELIVERY_FAILED", subject_id="ALR-GONE")
    settings = types.SimpleNamespace(telegram_token="t", telegram_ops_chat=OPS, ops_progress_enabled=True)
    source = {"source_id": "S30", "name": "Source"}
    await report_entry_errors(seed.repo, settings, source, {"url": "https://a.example/feed"}, [{"reason": "BAD_ENTRY", "error": "E1", "entry_sha256": "a" * 64}], at())
    for name, more in (("open", {"message_ref": "801"}), ("noevent", {"message_ref": "802"})):
        card = {"item_id": "ITM-SEED-" + name, "chat_id": OPS, "delivery_status": "SENT", "updated_at": at(), **more}
        await seed.repo.put("out.ops_cards", sha256([OPS, name]), card)
    other = {"item_id": "ITM-SEED-queued", "chat_id": "-5", "delivery_status": "SENT", "updated_at": at(), "message_ref": "803"}
    await seed.repo.put("out.ops_cards", sha256(["-5", "queued"]), other)
    await put("progress_seed_queued", "ITEM_PROGRESS", wait=True, subject_id="ITM-SEED-queued", format_version=2, stage="RECEIVED")
    await put("progress_seed_legacy", "ITEM_PROGRESS", sent="804", subject_id="ITM-SEED-skipped", stage="JEV_REJECTED")


async def sheets(seed):
    rows = await seed.repo.list("reg.token_context", limit=2)
    for row, reason in zip(rows, ("Fresh proposal.", "Outdated proposal."), strict=True):
        token = row["token_id"]
        first = row["markdown"].splitlines()[0]
        proposal_id = "tcp-" + sha256(token)[:12]
        proposal = {
            "proposal_id": proposal_id, "token_id": token, "event_id": "EVT-SEED-open", "session_id": "sesn_seed_newer", "status": "PENDING",
            "base_revision": row["revision"] if reason.startswith("Fresh") else "0" * 64, "old_markdown": row["markdown"],
            "updated_markdown": row["markdown"].replace(first, first + " (new)", 1), "reason": reason, "claim_ids": ["CLM-SEED-open"], "created_at": at(),
        }
        await seed.repo.put("reg.token_context_proposals", proposal_id, proposal)
        await seed.repo.put("reg.token_context_proposals", proposal_id + "-old", {**proposal, "proposal_id": proposal_id + "-old", "status": "REJECTED"})
        notice = "token-context-" + proposal_id
        await seed.repo.put("out.ops_notices", notice, {"notice_id": notice, "kind": "TOKEN_CONTEXT_PROPOSAL", "subject_id": proposal_id, "text": reason, "created_at": at(), "created_by": "agent-token-context"}, immutable=True)
        await seed.job("DELIVER", {"notice_id": notice, "channel": "telegram:ops"}, notice)


async def market(seed):
    hot = {"event_id": "EVT-SEED-open", "priority": 3, "since": at()}
    await seed.repo.put("mkt.hot_tokens", "ethereum:ETH:EVT-SEED-open", {**hot, "token_id": "ethereum:ETH", "expires_at": None})
    await seed.repo.put("mkt.hot_tokens", "bitcoin:BTC:EVT-SEED-open", {**hot, "token_id": "bitcoin:BTC", "expires_at": at(900)})
    await seed.repo.put("mkt.hot_tokens", "old:EVT-SEED-open", {**hot, "token_id": "solana:SOL", "expires_at": at(-900)})
    run = {"backfill_id": "BF-1", "event_id": "EVT-SEED-open", "token_id": "ethereum:ETH", "anchor": at(-60), "status": "PARTIAL", "reason": "GAPS", "started_at": at(-10), "finished_at": at(-5)}
    await seed.repo.put("mkt.backfill_runs", "BF-1", run)
    await seed.repo.put("mkt.backfill_runs", "BF-2", {**run, "backfill_id": "BF-2", "token_id": "bitcoin:BTC", "status": "RUNNING", "finished_at": None})
    supply = {"token_id": "ethereum:ETH", "ts": at(), "available": True, "balances": [{"venue": "okx", "amount": "1.5"}], "coverage_errors": [], "unsupported_venues": ["x"]}
    await seed.repo.put("mkt.supply_obs", "sup-1", {**supply, "kind": "EXCHANGE_INVENTORY"})
    await seed.repo.put("mkt.supply_obs", "sup-2", {**supply, "kind": "INVENTORY", "ts": at(days=-10), "available": False, "reason": None})
    await seed.repo.put("mkt.supply_obs", "sup-3", {**supply, "kind": "EXCHANGE_INVENTORY", "ts": at(days=-100)})
    await seed.repo.put("mkt.supply_obs", "sup-4", {**supply, "kind": "UNLOCKS", "balances": None})


async def dump(dsn, path):
    lines = []
    async with await psycopg.AsyncConnection.connect(dsn, autocommit=True) as conn:
        tables = await (
            await conn.execute(
                "SELECT table_schema || '.' || table_name FROM information_schema.tables"
                " WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema') ORDER BY 1"
            )
        ).fetchall()
        for (table,) in tables:
            if table in SKIPPED:
                continue
            query = sql.SQL('SELECT to_jsonb(t) FROM {} t ORDER BY to_jsonb(t)::text COLLATE "C"')
            for (row,) in await (await conn.execute(query.format(sql.Identifier(*table.split("."))))).fetchall():
                if row.get("document"):
                    row["document"].pop("raw_ref", None)
                lines.append(json.dumps([table, row], ensure_ascii=False, sort_keys=True))
    text = re.sub(r"/(home|tmp)/[^\"\\ ]*", "/data/file", "\n".join(lines) + "\n")
    text = re.sub(r"https://[a-z0-9.-]*azure\.com", "https://azure.example", text)
    path.write_bytes(gzip.compress(text.encode(), 9, mtime=0))
    print(len(lines), "rows")


async def main(worlds, out):
    for name in ("tank.util", "tank.storage", "tank.telegram_inbox", "tank.token_context", "tank.timestamps"):
        module = sys.modules.get(name)
        if module and hasattr(module, "utcnow"):
            module.utcnow = lambda: NOW
    admin = os.environ["TANK_TEST_DATABASE_URL"]
    name = "tank_test_cutover_pg_seed"
    async with await psycopg.AsyncConnection.connect(admin, autocommit=True) as conn:
        await conn.execute(sql.SQL("DROP DATABASE IF EXISTS {} WITH (FORCE)").format(sql.Identifier(name)))
        await conn.execute(sql.SQL("CREATE DATABASE {}").format(sql.Identifier(name)))
    dsn = psycopg.conninfo.make_conninfo(admin, dbname=name)
    try:
        repo = await PostgresRepository(dsn).open()
        try:
            await repo.migrate()
            await load(dsn, worlds)
            seed = Seed(repo)
            for step in (items, feeds, events, conditions, sessions, cards, telegram, notices, sheets, market):
                await step(seed)
        finally:
            await repo.close()
        await dump(dsn, out)
    finally:
        async with await psycopg.AsyncConnection.connect(admin, autocommit=True) as conn:
            await conn.execute(sql.SQL("DROP DATABASE IF EXISTS {} WITH (FORCE)").format(sql.Identifier(name)))


if __name__ == "__main__":
    asyncio.run(main(Path(sys.argv[1]), Path(sys.argv[2])))
