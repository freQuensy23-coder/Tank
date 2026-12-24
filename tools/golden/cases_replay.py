import json
import random
import tempfile
from pathlib import Path
from types import SimpleNamespace

from tank.replay import ReplayClock, ReplayInputs, digest, evaluate_frozen, load_inputs
from tank.util import iso, parse_time

FOLDER = "internal/replay/testdata/golden/"
REFUSALS = FOLDER + "refusals.jsonl.gz"
ROWS = FOLDER + "rows.jsonl.gz"
CLOCK = FOLDER + "clock.jsonl.gz"
CAPTURES = FOLDER + "captures.jsonl.gz"
SINGLE_PHASE = FOLDER + "single_phase.jsonl.gz"
SEALED = FOLDER + "sealed.jsonl.gz"

CUTOFF = "2020-03-01T12:30:00Z"
ASSEMBLED = "2020-03-02T00:00:00Z"
PINS = SimpleNamespace(config_version="config", code_version="code")
BOUNDS = [
    "2020-03-01T09:59:59Z",
    "2020-03-01T10:00:00Z",
    "2020-03-01T12:00:00Z",
    "2020-03-01T12:01:00Z",
    "2020-03-01T12:01:05Z",
    "2020-03-01T12:29:59.999999Z",
    CUTOFF,
]
POINTS = {
    "BOOK": ("mkt.book_summaries", "exchange_ts"),
    "LIQUIDATION": ("mkt.liq_obs", "ts"),
    "SUPPLY": ("mkt.supply_obs", "ts"),
}
BARS = {"KLINE": ("mkt.klines_1m", "open_time"), "FLOW_BAR": ("mkt.flow_bars_1m", "minute_start")}
SERIES = POINTS | BARS
OBSERVED = [
    "observed_at",
    "known_to_us_at",
    "fetched_at",
    "created_at",
    "updated_at",
    "received_ts",
    "published_at",
    "public_at",
    "available_at",
    "received_at",
    "collected_at",
    "exchange_ts",
    "minute_start",
    "open_time",
    "ts",
    "as_of",
    "funding_time",
    "cutoff",
]
PRIVATE = [
    "name_map",
    "masking_map",
    "unmask_map",
    "private_map",
    "original_packet_path",
    "original_registry_path",
    "original_raw_paths",
    "source_token_identity",
]


def load(packet):
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / "packet.json"
        path.write_text(json.dumps(packet))
        return load_inputs(path, PINS)


def packet(**changes):
    return {
        "config_version": "config",
        "code_version": "code",
        "registry": {},
        "config": {},
        "records": [],
        "tool_results": [],
        "cutoff": CUTOFF,
    } | changes


def contaminated(value):
    load(value)


def observations(value, cutoff):
    load(
        packet(
            cutoff=cutoff,
            tool_results=[{"available_at": "2020-01-01T00:00:00Z", "result": value}],
        )
    )


def row(series, at, known, assembled, exclusive):
    collection, key = SERIES[series]
    record = {"collection": collection, "available_at": known, "record": {key: at, "interval_s": 60}}
    if series not in BARS:
        record["record"].pop("interval_s")
    return shown(record, assembled, exclusive)


def unlock(payload, known, assembled):
    record = {"collection": "mkt.unlocks", "available_at": known, "record": payload}
    if parse_time(known) > parse_time(CUTOFF):
        record["evidence_mode"] = "HISTORICAL_RECONSTRUCTION"
    return shown(record, assembled, False)


def shown(record, assembled, exclusive):
    inputs = load(packet(records=[record], assembled_at=assembled))
    mode = inputs.evidence_mode
    if exclusive:
        inputs = ReplayInputs(
            CUTOFF,
            "config",
            "code",
            {},
            {},
            (record,),
            (),
            assembled,
            fixture_reference={"cutoff_policy": "UTC_MINUTE_END_EXCLUSIVE"},
        )
    return {
        "mode": mode,
        "visible": [bool(inputs.records(record["collection"], cutoff=bound)) for bound in BOUNDS],
    }


def clock(start, cutoff, steps):
    running = ReplayClock(start, cutoff)
    seen = []
    for step in steps:
        try:
            running.advance(step)
            seen.append(iso(running.now()))
        except ValueError as error:
            seen.append(str(error))
    return [seen, iso(running.now())]


def chosen(captures, arguments, at, exclusive):
    return selected({"phases": ["one"]}, captures, arguments, at, exclusive)


def chosen_without_phases(captures, arguments, at, exclusive):
    return selected({"fixture_id": "F-07"}, captures, arguments, at, exclusive)


def selected(reference, captures, arguments, at, exclusive):
    if exclusive:
        reference["cutoff_policy"] = "UTC_MINUTE_END_EXCLUSIVE"
    inputs = ReplayInputs(
        CUTOFF, "config", "code", {}, {}, (), tuple(captures), None, fixture_reference=reference
    )
    return inputs.reference_capture("fetch_page", arguments, parse_time(at))["result"]


def evaluated(output, status, intact, assertions):
    report = {"output": output, "output_sha256": digest(output if intact else [output])}
    if status:
        report["status"] = status
    with tempfile.TemporaryDirectory() as folder:
        frozen, sealed = Path(folder) / "outputs.json", Path(folder) / "sealed.json"
        frozen.write_text(json.dumps(report))
        if status in (None, "COMPLETED") and intact:
            sealed.write_text(json.dumps({"assertions": assertions}))
        return evaluate_frozen(frozen, sealed)


def refusals():
    yield "clean", contaminated, (packet(),)
    for missing in (["no page", "no bar"], [], "text", None, ["a", 1]):
        for named in ({"fixture_id": "F-1"}, {}, {"fixture_id": None}, {"fixture_id": 7}):
            value = {"fixture_status": "INSUFFICIENT_FIXTURE", "missing": missing} | named
            yield f"insufficient {json.dumps(value)}", contaminated, (value,)
    for name in ("outcomes", "sealed_outcomes", "expected_outputs"):
        for value in (None, [], {"a": 1}):
            yield f"sealed {name} {value}", contaminated, (packet(**{name: value}),)
        yield f"nested {name} is allowed", contaminated, (packet(config={name: 1}),)
    for name in PRIVATE:
        yield f"private {name}", contaminated, (packet(**{name: None}),)
        yield f"private nested {name}", contaminated, (packet(config={"a": [[{"b": {name: 1}}]]}),)
    for name in ("source_sha256", "original_packet_path"):
        yield f"replacements with {name}", contaminated, (packet(config={"replacements": {}, name: "x"}),)
    yield (
        "replacements alone",
        contaminated,
        (packet(config={"replacements": {}, "a": {"source_sha256": 1}}),),
    )
    for name in [*OBSERVED, "event_at", "acquired_at", "due_at"]:
        for at in (
            CUTOFF,
            "2020-03-01T12:30:00.000001Z",
            "2020-03-01T15:30:00+03:00",
            "2021-01-01T00:00:00Z",
            None,
        ):
            yield f"observed {name} {at}", observations, ({"rows": [{"deep": {name: at}}]}, CUTOFF)
        yield f"container {name}", observations, ({name: {"value": "2021-01-01T00:00:00Z"}}, CUTOFF)
        yield f"nested {name}", observations, ({name: [{"ts": "2021-01-01T00:00:00Z"}]}, CUTOFF)
    yield "observed text", observations, ("2021-01-01T00:00:00Z", CUTOFF)


def rows():
    times = [
        "2020-03-01T10:00:00Z",
        "2020-03-01T12:00:00Z",
        "2020-03-01T12:00:30Z",
        "2020-03-01T12:29:00Z",
        "2020-03-01T12:29:00.000001Z",
        CUTOFF,
        "2020-03-01T12:31:00Z",
    ]
    receipts = [
        "2020-03-01T12:01:05Z",
        CUTOFF,
        "2020-03-01T12:30:00.000001Z",
        ASSEMBLED,
        "2020-03-02T00:00:01Z",
    ]
    for series in SERIES:
        for at in times:
            for known in receipts:
                for assembled in (None, ASSEMBLED):
                    for exclusive in (False, True):
                        yield (
                            f"{series} {at} {known} {assembled} {exclusive}",
                            row,
                            (series, at, known, assembled, exclusive),
                        )
    schedules = [
        {},
        {"schedule_as_of": None},
        {"schedule_as_of": "2020-03-01T10:00:00Z", "schedule_as_of_prec": "EXACT"},
        {"schedule_as_of": "2020-03-01T12:00:00Z", "schedule_as_of_prec": "EXACT"},
        {"schedule_as_of": "2020-03-01T12:00:00Z", "schedule_as_of_prec": "BUCKET(1m)"},
        {
            "schedule_as_of": "2020-03-01T00:00:00Z",
            "schedule_as_of_prec": "BUCKET",
            "schedule_as_of_bucket_size_s": 36000,
        },
        {"schedule_as_of": "2020-03-01T00:00:00Z", "schedule_as_of_prec": "BUCKET(1d)"},
        {"schedule_as_of": "2020-03-01T10:00:00Z", "schedule_as_of_prec": "UNKNOWN"},
        {"schedule_as_of": "2020-03-01T10:00:00Z"},
    ]
    for number, schedule in enumerate(schedules):
        for known in receipts:
            for assembled in (None, ASSEMBLED):
                yield f"UNLOCKS {number} {known} {assembled}", unlock, (schedule, known, assembled)


def clocks():
    pool = [
        "2020-03-01T12:00:00Z",
        "2020-03-01T12:00:00.000001Z",
        "2020-03-01T12:10:00Z",
        "2020-03-01T15:20:00+03:00",
        CUTOFF,
        "2020-03-01T12:30:00.000001Z",
        "2020-03-01T11:59:59Z",
    ]
    for start in pool:
        yield f"start {start}", clock, (start, CUTOFF, pool)
    chance = random.Random(20200301)
    for number in range(40):
        yield f"walk {number}", clock, (chance.choice(pool), CUTOFF, chance.choices(pool, k=6))


def captures(function):
    url, other = {"url": "https://x.io"}, {"url": "https://y.io"}
    chance = random.Random(7)
    times = ["2020-03-01T12:00:00Z", "2020-03-01T12:10:00Z", "2020-03-01T12:20:00Z", CUTOFF]
    for number in range(160):
        found = []
        for _ in range(chance.randint(0, 4)):
            entry = {
                "tool": chance.choice(["fetch_page", "fetch_page", "fetch_page", "web_search"]),
                "arguments": chance.choice([url, url, url, other]),
                "available_at": chance.choice(times),
                "status": chance.choice(["DONE", "DONE", "DONE", "ERROR"]),
                "result": {"text": chance.choice(["one", "one", "one", "two"])},
            }
            if chance.random() < 0.3:
                entry["valid_until"] = chance.choice(times)
            found.append(entry)
        yield f"captures {number}", function, (found, url, chance.choice(times), chance.random() < 0.5)


def assertions():
    output = {"cards": [{"action": "WAIT", "score": 1.0}, {"action": "START"}], "none": None}
    right = [
        {"path": ["cards", 0, "action"], "equals": "WAIT"},
        {"path": ["cards", -1], "equals": {"action": "START"}},
        {"path": ["cards", 0, "score"], "equals": 1},
        {"path": ["none"], "equals": None},
        {"path": [], "equals": output},
    ]
    wrong = {"path": ["cards", 1, "action"], "equals": "WAIT"}
    for status in (None, "COMPLETED", "DIVERGED", "FAILED"):
        for intact in (True, False):
            yield f"right {status} {intact}", evaluated, (output, status, intact, right)
    yield "one is wrong", evaluated, (output, "COMPLETED", True, [*right, wrong])
    yield "nothing is asserted", evaluated, (output, "COMPLETED", True, [])


def cases():
    for path, source in (
        (REFUSALS, refusals),
        (ROWS, rows),
        (CLOCK, clocks),
        (CAPTURES, lambda: captures(chosen)),
        (SINGLE_PHASE, lambda: captures(chosen_without_phases)),
        (SEALED, assertions),
    ):
        for name, function, args in source():
            yield path, name, function, args
