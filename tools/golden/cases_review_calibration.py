import json
import random
import tempfile
from datetime import timedelta
from pathlib import Path
from types import SimpleNamespace

import yaml

from tank.agents import pipeline
from tank.calibration import acquire
from tank.util import iso, parse_time

VECTORS = "internal/calibration/testdata/golden/calibration.jsonl.gz"
START = parse_time("2026-10-01T00:00:00Z")
REGISTRY = "entities:\n- entity_id: ethereum\n  aliases: [Ethereum, эфир]\n  weight: 1.5\n"
FILES = ("scored-items.json", "calibration-report.json", "thresholds.proposed.yaml")


async def calibrate(packet, registry, scores, prompt_version):
    configured = {"registry": yaml.safe_load(registry), "thresholds": {"routing_window_days": 3}}
    settings = SimpleNamespace(
        config_version="cfg",
        code_version="code",
        foundry_endpoint="https://unit.services.ai.azure.com/",
        load_config=configured.__getitem__,
    )
    assert prompt_version == pipeline.DECISION_PROMPT_VERSION

    async def score(self, item, name, state):
        return {"score": scores["|".join([name, item["item_id"], *state])]}

    async def candidates(self, identities, since, now):
        found = []
        async for session in self.repo.iter_range("ops.agent_sessions", "last_item_at", start=since):
            event = await self.repo.get("evt.events", session["event_id"])
            assert event["lifecycle"] == "OPEN" and event["known_to_us_at"]
            if event["topic"] in identities:
                found.append(event)
        return sorted(found, key=lambda event: event["event_id"])

    changed = {
        "_score_record": score,
        "_candidate_events": candidates,
        "identities": lambda self, item: {item.get("topic")},
        "state": staticmethod(lambda item: []),
        "routing_state": lambda self, item, event: [event["event_id"]],
    }
    kept = {name: pipeline.Pipeline.__dict__[name] for name in changed}
    for name, value in changed.items():
        setattr(pipeline.Pipeline, name, value)
    try:
        with tempfile.TemporaryDirectory() as root:
            path, output = Path(root) / "packet.json", Path(root) / "out"
            path.write_text(packet)
            await acquire(path, output, settings=settings, http=object())
            return {name: (output / name).read_text() for name in FILES}
    finally:
        for name, value in kept.items():
            setattr(pipeline.Pipeline, name, value)


def row(index, hours, event_id=None, source_id="S31", relevant=True, topic="eth", **changes):
    source = {"item_id": f"i{index}", "source_id": source_id, "title": f"Новость {index}", "topic": topic}
    return {
        "item_id": f"i{index}",
        "source_id": source_id,
        "clock": iso(START + timedelta(hours=hours)),
        "relevant": relevant,
        "event_id": event_id,
        "source_item": source,
        **changes,
    }


def packet(items, events, **changes):
    document = {
        "dataset_id": "unit",
        "status": "FROZEN",
        "labeler": "ann",
        "labeled_at": "2026-10-20T00:00:00Z",
        "routing_window_days": 3,
        "items": items,
        "events": [
            {"event_id": name, "statement": f"Statement {name}", "topic": topic}
            for name, topic in events.items()
        ],
    }
    return {**document, **changes}


def scored(document, pick, good, bad):
    scores = {}
    for item in document["items"]:
        name = item["item_id"]
        scores[f"relevant|{name}"] = pick.choice(good if item["relevant"] else bad)
        for event in document["events"]:
            right = item["event_id"] == event["event_id"]
            scores[f"same_event|{name}|{event['event_id']}"] = pick.choice(good if right else bad)
    return scores


def random_packet(seed, size, good, bad):
    pick = random.Random(seed)
    events = {f"e{index}": pick.choice(["eth", "btc"]) for index in range(max(2, size // 5))}
    items, last = [], {}
    for index in range(size):
        relevant = pick.random() < 0.7
        event_id = pick.choice([None, *events]) if relevant else None
        hours = index * 2 + pick.choice([0, 0.5])
        if event_id in last and hours - last[event_id] > 72:
            event_id = None
        if event_id:
            last[event_id] = hours
        topic = events.get(event_id, pick.choice(["eth", "btc", "none"]))
        source = pick.choice(["S30", "S31", "S14", "S25"])
        extra = {"note": pick.choice([1.0, 2, "é"])} if pick.random() < 0.2 else {}
        items.append(row(index, hours, event_id, source, relevant, topic, **extra))
    pick.shuffle(items)
    document = packet(items, events)
    return document, scored(document, pick, good, bad)


def refused():
    one = row(1, 0, "e1")
    events = {"e1": "eth"}
    yield "not-frozen", packet([one], events, status="DRAFT")
    for key in ("dataset_id", "labeler", "labeled_at", "items", "events"):
        yield f"without-{key}", {**packet([one], events), key: None}
    yield "event-twice", {**packet([one], events), "events": [{"event_id": "e", "statement": "s"}] * 2}
    yield "event-without-id", {**packet([one], events), "events": [{"statement": "s"}]}
    yield (
        "event-without-statement",
        {**packet([one], events), "events": [{"event_id": "e1", "statement": ""}]},
    )
    yield "item-twice", packet([one, one], events)
    yield "item-id-differs", packet([{**one, "item_id": "other"}], events)
    yield "no-source-item", packet([{**one, "source_item": None}], events)
    yield "no-clock", packet([{**one, "clock": None}], events)
    yield "wrong-clock", packet([{**one, "clock": "soon"}], events)
    for value in (None, 1, "true"):
        yield f"relevant-{value}", packet([{**one, "relevant": value}], events)
    yield "no-text", packet([{**one, "source_item": {**one["source_item"], "title": ""}}], events)
    yield "unknown-event", packet([row(1, 0, "e2")], events)
    yield "irrelevant-with-event", packet([row(1, 0, "e1", relevant=False)], events)
    for source_id in ("S35", "S00", "X", None):
        for relevant in (True, False):
            yield f"source-{source_id}-{relevant}", packet([row(1, 0, None, source_id, relevant)], events)
    yield "after-the-window", packet([row(1, 0, "e1"), row(2, 72.001, "e1")], events)
    yield "other-window", packet([one], events, routing_window_days=2)
    yield "nothing-relevant", packet([row(1, 0, None, relevant=False)], events)


def cases():
    version = pipeline.DECISION_PROMPT_VERSION
    good, bad = [0.9, 0.95, 0.97, 1.0], [0.0, 0.05, 1e-05, 0.3]
    for seed in range(12):
        size = 4 + 3 * seed
        document, scores = random_packet(seed, size, good, bad if seed % 2 else [*bad, 0.93])
        yield VECTORS, f"packet-{seed}", calibrate, (json.dumps(document), REGISTRY, scores, version)
    document, scores = random_packet(100, 260, good, bad)
    yield VECTORS, "passing", calibrate, (json.dumps(document), REGISTRY, scores, version)
    document, scores = random_packet(101, 260, [1.2e-05, 2e-05], [0.0, 1e-06])
    yield VECTORS, "passing-tiny", calibrate, (json.dumps(document), REGISTRY, scores, version)
    edge = packet([row(1, 0, "e1"), row(2, 72, "e1")], {"e1": "eth"})
    scores = scored(edge, random.Random(1), good, bad)
    yield VECTORS, "at-the-window", calibrate, (json.dumps(edge), REGISTRY, scores, version)
    for name, document in refused():
        scores = {f"relevant|{item['item_id']}": 0.5 for item in document["items"] or []}
        yield VECTORS, f"refused-{name}", calibrate, (json.dumps(document), REGISTRY, scores, version)
    yield VECTORS, "refused-json", calibrate, ('{"status": ', REGISTRY, {}, version)
