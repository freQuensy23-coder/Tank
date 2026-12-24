import argparse
import json
import sys
from pathlib import Path
from types import SimpleNamespace

import neutral_rows

PUBLIC_META = (
    "quoted",
    "author",
    "author_role",
    "original_author_role",
    "monitored_author",
    "monitored_accounts",
    "author_organization",
    "subtype",
    "categories",
    "document_type",
    "pdf_url",
    "agencies",
    "announcement_type",
    "business_published_at",
    "business_published_at_precision",
    "business_published_at_reason",
    "source_updated_at",
    "source_updated_at_precision",
    "source_updated_at_reason",
    "state",
    "end",
    "end_precision",
    "end_reason",
    "scores",
    "scores_total",
    "tags",
    "evidence_kind",
)
CONFIG = ("thresholds", "semantics", "dependency_map", "sources")
WEB_TOOLS = ("web_search", "fetch_page")
STATUSES = {"DONE": "OK"}


def settings_of(packet):
    return SimpleNamespace(
        config_version=packet.get("config_version"),
        code_version=packet.get("code_version"),
        replay_private_mask_path=None,
    )


def checked(path):
    from tank.replay import load_inputs

    packet = json.loads(path.read_text())
    return packet, load_inputs(path, settings_of(packet))


def bundle_id(packet):
    from tank.replay import digest

    return digest(packet)


def precision_of(record):
    from tank.time_precision import propagate_timestamp

    stamp = propagate_timestamp(record, "published_at")
    if stamp.value is None:
        return None, "UNKNOWN"
    return stamp.value, "DAY" if stamp.precision == "BUCKET(1d)" else "EXACT"


def item(row, inputs):
    record = row["record"]
    published, precision = precision_of(record)
    meta = {name: record[name] for name in PUBLIC_META if record.get(name) is not None}
    if published is None and record.get("published_at_reason"):
        meta["published_reason"] = record["published_at_reason"]
    return {
        "ref": record["item_id"],
        "known_at": row["available_at"],
        "source_id": record["source_id"],
        "external_id": str(record["external_id"]),
        "feed": record.get("feed"),
        "url": record.get("url"),
        "title": record.get("title"),
        "body": record.get("text"),
        "published_at": published,
        "published_precision": precision,
        "observed_at": record["observed_at"],
        "meta": meta,
    }, inputs.available_at(row)


def call_of(number, call, answers):
    captured = answers.get(call["call_id"], {})
    status = captured.get("status") or "DONE"
    return {
        "n": number,
        "at": call["available_at"],
        "tool": call["tool"],
        "arguments": call["arguments"],
        "result": captured.get("result"),
        "status": STATUSES.get(status, status),
    }


def web_of(capture):
    return {
        "tool": capture["tool"],
        "arguments": capture["arguments"],
        "status": STATUSES.get(capture.get("status") or "DONE", capture.get("status")),
        "result": capture["result"],
        "known_at": capture.get("simulated_available_at") or capture["available_at"],
        "valid_until": capture.get("valid_until"),
    }


def message_of(message):
    return {"at": message["replay_at"], "kind": message["kind"], "item": message.get("item_id")}


def market_of(packet):
    market, supply, unlocks = [], [], []
    for row in packet["records"]:
        collection, record, known = row["collection"], row["record"], row["available_at"]
        if collection in neutral_rows.CHANGES:
            market += neutral_rows.entries(collection, record, known)
        elif collection == "mkt.supply_obs":
            supply.append(neutral_rows.supply(record, known))
        elif collection == "mkt.unlocks":
            unlocks.append((known, record))
        elif collection == "replay.market_snapshots":
            raise ValueError("A stored market snapshot has no neutral form; the packet needs market rows")
    return market, supply + list(neutral_rows.schedules(unlocks))


def fixture_of(packet, known):
    reference = packet["fixture_reference"]
    found = {
        "fixture_id": reference["fixture_id"],
        "bundle_id": bundle_id(packet),
        "cutoff_policy": reference["cutoff_policy"],
        "known_at": known,
    }
    return found | ({"phases": reference["phases"]} if reference.get("phases") else {})


def exported(packet, inputs, name):
    config = packet["config"]
    items, known = [], {}
    for row in packet["records"]:
        if row["collection"] == "ingest.source_items":
            entry, at = item(row, inputs)
            items.append(entry)
            known[entry["ref"]] = at
    market, supply = market_of(packet)
    answers = {row["call_id"]: row for row in packet["tool_results"] if row.get("call_id")}
    calls = [
        call_of(number, call, answers) for number, call in enumerate(config.get("replay_tool_calls") or [], 1)
    ]
    case = {
        "version": 1,
        "case_id": name,
        "cutoff": packet["cutoff"],
        "assembled_at": packet.get("assembled_at"),
        "made_from": {
            "code_version": packet["code_version"],
            "config_version": packet["config_version"],
            "packet_sha256": bundle_id(packet),
        },
        "registry": packet["registry"],
        "config": {name: config[name] for name in CONFIG if config.get(name)},
        "sheets": {},
        "items": items,
        "market": market,
        "supply": supply,
        "scores": [],
        "messages": [message_of(entry) for entry in config.get("replay_messages") or []],
        "calls": calls,
        "web": [web_of(row) for row in packet["tool_results"] if row.get("tool") in WEB_TOOLS],
        "receipts": [],
    }
    if packet.get("fixture_reference"):
        case["case_id"] = packet["fixture_reference"]["fixture_id"]
        case["fixture"] = fixture_of(packet, known)
    return case


def main():
    parser = argparse.ArgumentParser(description="Write a replay packet of the Python service as a case.")
    parser.add_argument("packet", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--reference", type=Path, default=Path(__file__).resolve().parents[2])
    options = parser.parse_args()
    sys.path.insert(0, str(options.reference.resolve() / "src"))
    packet, inputs = checked(options.packet)
    case = exported(packet, inputs, options.packet.stem)
    options.output.write_text(json.dumps(case, ensure_ascii=False, separators=(",", ":")))
    print({name: len(value) for name, value in case.items() if isinstance(value, list)})


if __name__ == "__main__":
    main()
