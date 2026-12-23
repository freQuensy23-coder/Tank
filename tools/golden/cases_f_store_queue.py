import hashlib
import inspect
import re

from tank import runtime, storage
from tank.market_schema import MARKET_COLUMNS
from tank.market_storage import encode, semantic_fingerprint
from tank.models import TABLE_COLUMNS
from tank.util import jsonable

STORE = "internal/store/testdata/golden/"
QUEUE = "internal/queue/testdata/golden/"
T = "2026-12-24T01:02:03Z"
LATER = "2026-12-24T01:02:03.456789Z"


def lock_id(key):
    return str(int.from_bytes(hashlib.sha256(str(key).encode()).digest()[:8], "big", signed=True))


def project(collection, record):
    return jsonable(storage._projection(collection, record))


def market_row(collection, record):
    row = encode(collection, record)
    return {"row": dict(sorted(jsonable(row).items())), "fingerprint": semantic_fingerprint(row, collection)}


def job(kind, payload, priority, run_after, expires_at, max_attempts):
    result = storage._job(kind, payload, "idem", priority, run_after, expires_at, max_attempts)
    del result["job_id"]
    return result


def retry_delay(kind, attempts):
    return storage.retry_delay(kind, attempts)


def handler_timeout(kind):
    return runtime.TIMEOUTS.get(kind, 0)


def squeeze(text):
    return re.sub(r"\s+", " ", re.sub(r"%\((\w+)\)s", r"@\1", text)).strip()


def claim_sql():
    return squeeze(storage.CLAIM_SQL)


def recover_sql():
    source = inspect.getsource(storage.PostgresRepository.recover_jobs)
    return squeeze(source.split('"""')[1])


def claim_params(held):
    return storage.claim_params(held)


LOCKS = [
    "event:EVT-1",
    "session-admission",
    "tank:migrations",
    "market-hot-set",
    "tank:market_retention",
    "tank:job_retention",
    "queue:DELIVER:x",
    "job:JOB-1",
    "record:evt.events:EVT-1",
    "condition:CND-1",
    "queue:EVAL_CONDITIONS:2026-10-18T02:00:00Z",
    "",
    "тест:ключ 🙂",
]

PROJECTIONS = [
    ("evt.claims", {"claim_id": "C", "type": "FACT", "value": {"number": "1.5", "unit": "USD"}, "evidence": [{"quote": "q"}]}),
    ("evt.claims", {"claim_id": "C", "claim_type": "KEEP", "type": "FACT", "quote": "own", "evidence": [{"quote": "q"}]}),
    ("evt.claims", {"claim_id": "C", "quote": "", "evidence": ["text"]}),
    ("evt.claims", {"claim_id": "C", "quote": "", "evidence": [{}]}),
    ("evt.claims", {"claim_id": "C", "value": {"number": 7}, "value_unit": None, "evidence": []}),
    ("evt.claims", {"claim_id": "C", "value": "scalar"}),
    ("ana.calls", {"call_id": "K", "opened_by": ["A", 2]}),
    ("ana.calls", {"call_id": "K", "opened_by": ["A"]}),
    ("ana.calls", {"call_id": "K", "opened_by": []}),
    ("ana.calls", {"call_id": "K", "opened_by": ["A", 2, 3]}),
    ("ana.calls", {"call_id": "K", "opened_by": {"alert_id": "A", "version": 3}}),
    ("ana.calls", {"call_id": "K", "opened_by": {}}),
    ("ana.calls", {"call_id": "K", "opened_by": None}),
    ("ana.decisions", {"dec_id": "D", "provenance": {"mta_id": "M"}, "conditions": [{"cond_id": "c1"}, "c2"]}),
    ("ana.decisions", {"dec_id": "D", "mta_id": "own", "provenance": {"mta_id": "M"}}),
    ("ana.decisions", {"dec_id": "D", "mta_id": "", "provenance": None}),
    ("ana.decisions", {"conditions": [1]}),
    ("ana.decisions", {"conditions": [{"other": "x"}]}),
    ("ana.decisions", {"conditions": "x"}),
    ("ana.decisions", {"conditions": [], "trade_reasons": ["A", "B"]}),
    ("out.alerts", {"alert_id": "A", "decisions": [{"dec_id": "d1"}, "d2"]}),
    ("out.alerts", {"alert_id": "A", "decisions": [None]}),
    ("evt.state_changes", {"event_id": "E", "evidence": [{"claim_id": "c1"}, "c2"]}),
    ("evt.events", {"theme_tags": [{"a": 1}]}),
    ("evt.events", {"theme_tags": {"a": 1}}),
    ("ops.llm_usage", {"created_at": T, "created_at_prec": "EXACT", "model_id": "m", "item_id": "I", "usage": {"input_tokens": 5, "stop_reason": "end"}}),
    ("ops.llm_usage", {"created_at": T}),
    ("ops.llm_usage", {"at": T, "at_prec": "COLLECTION_ONLY", "created_at": LATER, "created_at_prec": "EXACT"}),
    ("ops.llm_usage", {"created_at": T, "created_at_precision": "BUCKET(5m)", "session_id": "S", "proposal_id": "P", "input_tokens": 3, "usage": {"input_tokens": 5, "output_tokens": 0}}),
    ("ops.llm_usage", {"created_at": None, "created_at_prec": "COLLECTION_ONLY", "usage": None}),
    ("ingest.source_items", {"item_id": "I", "text": "b", "raw_ref": "p", "relevance": {"decision": "SEND", "p_relevant": 0.5}, "route": {"decision": "ADDED", "event_id": "E", "p_same": 0.25}, "published_at": T, "published_at_precision": "BUCKET(1h)"}),
    ("ingest.source_items", {"item_id": "I", "body": None, "text": "b", "relevance": {"decision": None}, "relevance_decision": "OLD", "route": "x"}),
    ("ingest.source_items", {"published_at": "2026-10-18T00:00:00Z", "published_prec": "BUCKET", "published_at_precision": "BUCKET(1d)", "published_at_bucket_size_s": 86400}),
    ("ingest.source_items", {"published_at": T, "published_prec": "EXACT", "published_at_precision": "BUCKET(1d)"}),
    ("evt.events", {"event_id": "E", "public_at": {"value": T, "precision": "EXACT"}}),
    ("evt.events", {"event_id": "E", "public_at": {"ts": T, "prec": "BUCKET(1m)"}}),
    ("evt.events", {"event_id": "E", "public_at": {"value": None, "ts": T}}),
    ("evt.events", {"event_id": "E", "public_at": {}}),
    ("evt.events", {"known_to_us_at": T}),
    ("evt.events", {"known_to_us_at": T, "known_to_us_at_prec_reason": "WHY"}),
    ("evt.events", {"known_to_us_at": T, "known_to_us_at_precision_reason": "WHY"}),
    ("evt.events", {"public_at": T, "public_at_prec": "EXACT", "public_at_precision": "BUCKET(1d)"}),
    ("evt.events", {"public_at": T, "public_at_prec": "SOMETIMES"}),
    ("evt.events", {"public_at": "not a time", "public_at_prec": "EXACT"}),
    ("ana.market_truth", {"decisive_facts": [{"metric": "spot.cvd", "text": "Positive"}]}),
    ("ana.market_truth", {"decisive_facts": ["Positive"]}),
    ("reg.tokens", {"token_id": "t", "symbol": 5, "unknown": {"a": 1}}),
]

MARKET = [
    ("mkt.hot_tokens", {"token_id": "t", "event_id": "e", "priority": 2, "since": T, "since_prec": "EXACT"}),
    ("mkt.hot_tokens", {"token_id": "t", "event_id": "e", "since": {"value": LATER, "precision": "BUCKET(1h)"}}),
    ("mkt.hot_tokens", {"token_id": "t", "event_id": "e", "since": T, "since_precision": "COLLECTION_ONLY", "since_precision_reason": None}),
    ("mkt.hot_tokens", {"token_id": "t", "event_id": "e", "since": None}),
    ("mkt.hot_tokens", {"token_id": 5, "event_id": "e"}),
    ("mkt.hot_tokens", {"token_id": "t", "nope": 1}),
    ("mkt.hot_tokens", {"token_id": "t", "since": T, "since_prec": "EXACT", "since_precision": "BUCKET(1d)"}),
    ("mkt.unlocks", {"token_id": "t", "qty": "1.23400000000000000000000000001", "date": T, "sale_inferred": False}),
    ("mkt.unlocks", {"token_id": "t", "qty": 0.1}),
    ("mkt.unlocks", {"token_id": "t", "qty": 12}),
    ("mkt.unlocks", {"token_id": "t", "qty": "1E+5"}),
    ("mkt.unlocks", {"token_id": "t", "qty": "abc"}),
    ("mkt.unlocks", {"token_id": "t", "label": "разлок 🙂", "observed_at": T, "recorded_at": T, "received_ts": T, "code_version": "c", "config_version": "g"}),
    ("mkt.supply_obs", {"token_id": "t", "ts": T, "unlocks": [{"qty": "1", "recorded_at": T, "none": None}], "flows": {"b": 1, "a": [1.5, None, {"code_version": "x", "z": "y"}]}, "inference_limits": ["a", "b"], "available": True, "transfer_queries_succeeded": 4}),
    ("mkt.capture_gaps", {"gap_id": "g", "start": T, "end": LATER, "status": "OPEN"}),
    ("mkt.backfill_runs", {"backfill_id": "b", "anchor": T, "result": {"instruments": []}}),
    ("mkt.capture_streams", {"instrument_id": "i", "stream": "trades", "watermark_ts": T, "updated_at": T, "detail": {"updated_at_ms": 5, "n": 1}, "recent_polls": []}),
    ("mkt.capture_requests", {"request_id": "r", "budget_s": 12.5, "deadline": T, "request": {"x": None}, "status": "PENDING"}),
]

SCHEDULES = [
    ("FILTER_ITEM", {"item_id": "i"}, 1, None, None, 3),
    ("ROUTE_ITEM", {}, 1, None, None, 3),
    ("AGENT_MESSAGE", {}, 1, None, None, 3),
    ("RUN_MARKET_TRUTH", {}, 0, None, None, 3),
    ("DELIVER", {}, 0, None, None, 3),
    ("EVAL_CONDITIONS", {}, 2, None, None, 3),
    ("SCOUT_REVIEW", {}, 4, None, None, 1),
    ("MILESTONE_CHECK", {}, 2, None, None, 3),
    ("REACTION_CAPTURE", {"n": 1}, 2, {"value": T, "precision": "BUCKET(5m)"}, None, 3),
    ("REACTION_CAPTURE", {}, 2, T, None, 3),
    ("DELIVER", {}, 2, {"value": T, "precision": "EXACT"}, None, 3),
    ("CUSTOM", {}, 2, T, LATER, 3),
    ("CUSTOM", {}, 2, None, {"value": LATER, "precision": "EXACT"}, 3),
    ("CUSTOM", {}, 5, None, None, 3),
    ("CUSTOM", {}, -1, None, None, 3),
    ("CUSTOM", {}, 2, None, None, 0),
    ("CUSTOM", {}, 2, {"value": None}, None, 3),
]


def cases():
    for i, key in enumerate(LOCKS):
        yield STORE + "locks.jsonl.gz", f"lock-{i}", lock_id, {"key": key}
    for i, (collection, record) in enumerate(PROJECTIONS):
        assert collection in TABLE_COLUMNS
        yield STORE + "projection.jsonl.gz", f"{collection}-{i}", project, {"collection": collection, "record": record}
    for i, (collection, record) in enumerate(MARKET):
        assert collection in MARKET_COLUMNS
        yield STORE + "market.jsonl.gz", f"{collection}-{i}", market_row, {"collection": collection, "record": record}
    for i, (kind, payload, priority, run_after, expires_at, attempts) in enumerate(SCHEDULES):
        yield QUEUE + "jobs.jsonl.gz", f"{kind}-{i}", job, {
            "kind": kind,
            "payload": payload,
            "priority": priority,
            "run_after": run_after,
            "expires_at": expires_at,
            "max_attempts": attempts,
        }
    for kind in (*runtime.SPEC_TIMEOUTS, "CUSTOM"):
        yield QUEUE + "rules.jsonl.gz", f"timeout-{kind}", handler_timeout, {"kind": kind}
        for attempts in (0, 1, 2, 3, 5, 6, 7, 8, 30, 100):
            yield QUEUE + "rules.jsonl.gz", f"retry-{kind}-{attempts}", retry_delay, {"kind": kind, "attempts": attempts}
    yield QUEUE + "sql.jsonl.gz", "claim", claim_sql, {}
    yield QUEUE + "sql.jsonl.gz", "recover", recover_sql, {}
    yield QUEUE + "sql.jsonl.gz", "parameters", claim_params, {"held": ["REACTION_CAPTURE"]}
