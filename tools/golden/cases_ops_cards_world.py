import asyncio
import json
import re
from collections import defaultdict
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace

from tank import ops_cards, ops_progress
from tank.storage import MemoryRepository
from tank.time_precision import collection_clock

START = datetime(2026, 12, 20, 10, 0, tzinfo=UTC)
ALERTS = -100456
LIMIT = 20
CUTOFF = 0.5
STATEMENT = "Robinhood получила разрешение DFSA."
NAMES = {"S14": "Venue instrument lists", "S16": "Ondo Finance", "S29": "X", "S30": "BBC News"}
SETTINGS = SimpleNamespace(
    ops_progress_enabled=True, replay=False, telegram_ops_chat="-100123", telegram_alerts_chat=str(ALERTS)
)


def at(minutes):
    return START + timedelta(minutes=minutes)


def stamp(minutes):
    return at(minutes).isoformat()


class World:
    def __init__(self):
        self.rows, self.repo, self.calls = defaultdict(list), MemoryRepository(), 0

    def add(self, table, **row):
        self.rows[table].append(row)

    def put(self, table, key, row):
        asyncio.run(self.repo.put(table, key, row))

    def ops_card(self, item, rows):
        del rows
        result = ops_cards.render(asyncio.run(ops_cards.snapshot(self.repo, item)))
        return {key: result[key] for key in ("code", "status", "html")}

    def note(self, stage, minute, reason="", event=False, key=None, details=None):
        ops_progress.collection_clock = lambda: collection_clock(at(minute))
        asyncio.run(
            ops_progress.item_progress(
                self.repo,
                SETTINGS,
                "I",
                stage,
                reason,
                event_id="E" if event else None,
                key=key,
                details=details,
            )
        )

    def item(
        self,
        status,
        *,
        source="S16",
        old=None,
        relevance=None,
        outcome=None,
        body="Body text.",
        title="Robinhood chooses DIFC",
        session=None,
        url="https://robinhood.com/a",
        quoted=None,
        route=None,
        fetched=True,
        routed=False,
    ):
        scored = relevance is not None
        if not scored and source != "S30":
            relevance = 1
        self.add(
            "items",
            item_id="I",
            source_id=source,
            external_id="x",
            title=title,
            body=body,
            url=url,
            meta={"quoted": quoted} if quoted else {},
            content_hash="h" if fetched else None,
            status=status,
            outcome=outcome,
            relevance=relevance,
            scored_at=stamp(0) if scored else stamp(0.2) if routed else None,
            observed_at=stamp(0),
            session_id=session,
            route=route,
        )
        decision = {"decision": "ALWAYS"}
        if source == "S30":
            decision = {"decision": None}
        if scored:
            decision = {"decision": "SKIP" if status == "FILTERED_OUT" else "SEND"}
            decision |= {"p_relevant": relevance, "cutoff": CUTOFF}
        self.old_item = {
            "item_id": "I",
            "source_id": source,
            "source_name": NAMES[source],
            "feed": "press",
            "external_id": "x",
            "title": title,
            "text": body,
            "quoted": quoted,
            "url": url,
            "extraction_status": "PENDING",
            "relevance": decision,
            **collection_clock(at(0)).fields("observed_at"),
            **(old or {}),
        }
        self.put("ingest.source_items", "I", self.old_item)
        self.note("RECEIVED", 0)

    def session(self, status="OPEN", *, event=False, turn=False, reason=None, reminders=0):
        self.add(
            "agent_sessions",
            session_id="S",
            event_id="E" if event else None,
            status=status,
            status_reason=reason,
            opened_at=stamp(0),
            last_input_at=stamp(0),
            closed_at=None if status == "OPEN" else stamp(0),
            turn_started_at=stamp(0) if turn else None,
            reminders_sent=reminders,
            sheet_revisions={},
            model="m",
            prompt_version="p",
        )

    def message(self, seq, kind, minute, content, key=None, tool=None, status=None):
        self.calls += 1
        self.add(
            "agent_messages",
            session_id="S",
            seq=seq,
            kind=kind,
            dedup_key=key,
            tool=tool,
            tool_status=status,
            call_id=f"call-{self.calls}" if tool else None,
            content=content,
            created_at=stamp(minute),
        )

    def given(self, seq, *, analysis=1, minute=0):
        key = "item:I" if analysis == 1 else f"item:I:{analysis}"
        self.message(seq, "INPUT", minute, {"payload": {"item_id": "I"}, "text": "Material"}, key)

    def reminder(self, number, seq, *, missing=None, item="I", minute=1):
        payload = {"reminder": number, "reminder_limit": LIMIT}
        if missing:
            payload["missing"] = missing
        else:
            payload["item_id"] = item
        self.message(seq, "INPUT", minute, {"payload": payload}, f"reminder:{number}")

    def event(self, grade=None, assessed=2, reasons=(), tokens=None, mapped=3, statement=STATEMENT):
        self.add(
            "events",
            event_id="E",
            statement=statement,
            token_ids=tokens or [],
            entities=[],
            lifecycle="OPEN",
            stage="RUMOR",
            stage_verified=False,
            certainty="HIGH",
            known_at=stamp(0),
            last_news_at=stamp(0),
            reviews=[],
            major_at=stamp(assessed) if grade in {"MAJOR", "STRUCTURAL_SHOCK"} else None,
            assessment={"assessed_at": stamp(assessed), "class_reasons": list(reasons)} if grade else None,
            beneficiaries={"mapped_at": stamp(mapped), "analysis_set": tokens}
            if tokens is not None
            else None,
            **{"class": grade},
        )
        event = {"event_id": "E", "statement": statement, "lifecycle": "ANALYZING"}
        if grade:
            event["current_ems_id"] = "A"
            assessment = {"ems_id": "A", "event_id": "E", "class": grade, "class_reasons": list(reasons)}
            self.put("evt.ems_assessments", "A", assessment | collection_clock(at(assessed)).fields("cutoff"))
        if tokens is not None:
            mapping = {"event_id": "E", "map_version": 1, "analysis_set": tokens}
            self.put("evt.beneficiary_maps", "M", mapping | collection_clock(at(mapped)).fields("cutoff"))
        self.put("evt.events", "E", event)

    def reading(self, link="ORIGIN", minute=1):
        self.add(
            "event_items",
            reading_id="R",
            event_id="E",
            item_id="I",
            link=link,
            facts=[],
            contradictions=[],
            created_at=stamp(minute),
        )
        observation = {"obs_id": "R", "event_id": "E", "item_id": "I", "link_type": link}
        self.put("evt.event_observations", "R", observation)

    def truth(self, token, minute=4, decided=None):
        self.add(
            "token_analyses",
            analysis_id=f"A-{token}",
            event_id="E",
            token_id=token,
            cutoff=stamp(minute),
            created_at=stamp(minute),
            truth={},
            action="WAIT" if decided else None,
            decision={"action": "WAIT"} if decided else None,
            decided_at=stamp(decided) if decided else None,
            build="b",
        )
        row = {"event_id": "E", "token_id": token}
        self.put("ana.market_truth", token, row | collection_clock(at(minute)).fields("cutoff"))
        if decided:
            decision = {**row, "action": "WAIT"} | collection_clock(at(decided)).fields("cutoff")
            self.put("ana.decisions", token, decision)

    def card(self, version, minute, status="PENDING", *, attempts=0, error=None, message=None, due=None):
        self.add(
            "cards",
            event_id="E",
            version=version,
            kind="FULL" if version == 1 else "UPDATE",
            token_ids=[],
            body={},
            analysis_ids=[],
            evidence={},
            immediate=False,
            build="b",
            created_at=stamp(minute),
            reviews=[],
            **{"class": "MAJOR"},
        )
        self.add(
            "telegram_messages",
            direction="OUT",
            kind="CARD",
            dedup_key=f"card:E:{version}",
            chat_id=ALERTS,
            message_id=message,
            event_id="E",
            card_version=version,
            status=status,
            wanted_rev=1,
            sent_rev=1 if message else 0,
            attempts=attempts,
            next_attempt_at=due.isoformat() if due else stamp(minute),
            error=error,
            created_at=stamp(minute),
            sent_at=stamp(minute) if message else None,
        )
        alert = {"alert_id": "ALR", "version": version, "event_id": "E"}
        alert |= collection_clock(at(minute)).fields("generated_at")
        if due:
            alert["delivery_not_before"] = due.isoformat()
        self.put("out.alerts", f"ALR:{version}", alert)
        base = {"alert_id": "ALR", "version": version, "channel": "telegram:alerts"}
        base |= collection_clock(at(minute)).fields("at")
        if message:
            receipt = {**base, "status": "SENT", "message_ref": str(message), "chat_id": str(ALERTS)}
            self.put("out.deliveries", f"s{version}", receipt)
            return
        http = re.fullmatch(r"HTTP (\d+)", error or "")
        for number in range(1, attempts + 1):
            row = {
                **base,
                "status": "FAILED",
                "attempt": number,
                "http_status": int(http[1]) if http else None,
            }
            row["error"] = "DeliveryError" if http else error
            if status == "FAILED" and number == attempts:
                row["terminal"] = True
            self.put("out.deliveries", f"f{version}{number}", row)

    def refused(self, minute, reason, **missing):
        shown = {"published": False, "reason": reason}
        self.message(
            50 + minute,
            "TOOL_RESULT",
            minute,
            {"text": json.dumps(shown)},
            tool="publish_card",
            status="REFUSED",
        )
        self.note("PUBLICATION_BLOCKED", minute, reason, True, details=missing)

    def accepted(self, minute=0.5):
        self.note("AGENT_QUEUED", minute - 0.1)
        self.note("AGENT_ACCEPTED", minute, "Ожидается результат анализа", key=str(minute))
