import argparse
import gzip
import json
import random
import re
from datetime import timedelta
from pathlib import Path

from market_rows import moment, shown

MOMENT = "2026-10-20T12:00:00.000000Z"
LIFECYCLES = ("OPEN",) * 8 + ("CLOSED", "INVALIDATED")


def feed_of(row):
    found = re.match(r"https://github\.com/[^/]+/[^/]+/", row["url"] or "")
    return found.group(0) + "releases.atom" if row["source_id"] == "S25" and found else None


def news(entry, observed):
    row = entry["source_item"]
    kept = {
        name: row.get(name)
        for name in ("source_id", "external_id", "url", "title", "text", "author", "subtype")
    }
    feed = feed_of(row)
    if feed:
        kept["feed"] = feed
    return {name: value for name, value in kept.items() if value is not None} | {"observed_at": observed}


def main():
    parser = argparse.ArgumentParser(description="Make a routing case of the reviewed calibration packet.")
    parser.add_argument("packet", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--seed", type=int, default=1)
    parser.add_argument("--events", type=int, default=250)
    options = parser.parse_args()
    packet, chance = json.loads(gzip.decompress(options.packet.read_bytes())), random.Random(options.seed)
    now = moment(MOMENT)
    chosen = chance.sample(packet["events"], options.events)
    events = []
    for number, row in enumerate(chosen):
        known = shown(now - timedelta(minutes=chance.uniform(200, 6000)))
        event = {name: row[name] for name in ("statement", "entities", "tokens_mentioned")}
        event |= {"stage": row["event_state"], "known_at": known, "lifecycle": chance.choice(LIFECYCLES)}
        event["statement"] += f" [{number}]"
        events.append(event | {"session": chance.choice(("OPEN", "OPEN", "OPEN", "CLOSED", "FAILED"))})
    waits = (100, 100, 400, 3600)
    items = [news(row, shown(now - timedelta(seconds=chance.choice(waits)))) for row in packet["items"]]
    case = {"version": 1, "at": MOMENT, "feeds": [], "pages": [], "events": events, "items": items}
    options.output.write_text(json.dumps(case, ensure_ascii=False))
    print(len(items), "items", len(events), "events")


if __name__ == "__main__":
    main()
