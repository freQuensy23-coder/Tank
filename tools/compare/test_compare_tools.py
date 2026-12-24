import copy
import importlib
import json
import math
import sys
import types
from decimal import Decimal
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(Path(__file__).resolve().parent), str(ROOT / "src")]

make_cases = importlib.import_module("make_cases")
python_result = importlib.import_module("python_result")
python_world = importlib.import_module("python_world")
export_case = importlib.import_module("export_case")
market_rows = importlib.import_module("market_rows")
neutral_rows = importlib.import_module("neutral_rows")
verify_fixtures = importlib.import_module("verify_fixtures")

COMMIT = "a" * 40
NOW = "2026-12-24T00:00:00Z"
REGISTRY = {"instruments": [{"instrument_id": "binance:spot:XUSDT", "quote_asset": "USDT"}]}
OWNER = {"instrument_id": "binance:spot:XUSDT", "token_id": "x:X", "venue": "binance"}


def shown(text):
    return market_rows.shown(market_rows.moment(text))


def market():
    at, minute = shown("2026-10-01T00:00:00Z"), shown("2026-10-01T00:01:00Z")
    prices = {"o": "1.10", "h": "1.2", "l": "1.0", "c": "1.15"}
    bar = OWNER | prices | {"open_time": at, "volume_native": "100", "volume_usd": "115.0"}
    bar |= {"quote_usd_rate": "1.0001", "complete": True}
    flow = OWNER | {"minute_start": at, "buy_qty": "60", "sell_qty": "40", "buy_usd": None, "sell_usd": None}
    flow |= {"n_buy": 3, "n_sell": 2, "sum_sq_qty": "2100.5", "h": "1.2", "l": "1.0", "c": "1.15"}
    flow |= {"size_buckets": '{"1000":1}', "boundary_segments": None, "reference_points": None}
    flow |= {"last_trade": None, "first_trade_id": "1", "last_trade_id": "5", "complete": True}
    book = OWNER | {"exchange_ts": minute, "mid": "1.15", "spread_bps": "2.5", "depth": '{"50":1}'}
    book |= {"range_covered_pct": None, "quote_usd_rate": None, "integrity_ok": True}
    book |= {"second_path_confirmed": False, "independent_rest": None}
    sold = OWNER | {"ts": minute, "side": "SELL", "price": "1.1", "qty_native": "5", "notional_usd": "5.5"}
    sold |= {"complete_feed": True, "event_hash": "f" * 64}
    rows = [("KLINE", bar), ("FLOW_BAR", flow | {"gap_reason": None}), ("BOOK", book), ("LIQUIDATION", sold)]

    def reading(metric, source, value, **more):
        row = OWNER | {"metric": metric, "ts": minute, "source": source, "value": value} | more
        rows.append(("READING", row))

    reading("OI", "rest:binance.oi", "1000", value_usd="1150")
    reading("MARK", "rest:binance.oi", "1.16")
    settled = {"interval_h": "8", "funding_time": minute}
    reading("FUNDING_SETTLED", "rest:binance.funding", "0.0001", **settled)
    return [{"series": series, "known_at": minute, "row": row} for series, row in rows]


def new_again(tables):
    found = []
    for table, rows in tables.items():
        for row in rows:
            found += neutral_rows.entries(table, row, shown(row["recorded_at"]))
    return found


def ordered(entries):
    lines = []
    for entry in entries:
        row = {
            name: value for name, value in entry["row"].items() if name not in ("event_hash", "ask_impact")
        }
        lines.append(json.dumps([entry["series"], entry["known_at"], row], sort_keys=True))
    return sorted(lines)


def test_market_rows_keep_every_column_from_new_to_old_and_back():
    entries = market()
    assert ordered(new_again(market_rows.old_rows(entries, REGISTRY))) == ordered(entries)


def test_market_rows_keep_every_read_column_from_old_to_new_and_back():
    old = market_rows.old_rows(market(), REGISTRY)
    again = market_rows.old_rows(new_again(old), REGISTRY)
    for table, rows in old.items():
        for before, after in zip(rows, again[table], strict=True):
            if table == "mkt.liq_obs":
                before, after = before | {"storage_key": None}, after | {"storage_key": None}
            assert after == before, table


def test_funding_of_two_paths_becomes_two_readings():
    minute = "2026-10-01T00:01:00Z"
    entries = [
        {
            "series": "READING",
            "known_at": shown(minute),
            "row": OWNER
            | {"metric": "FUNDING_ESTIMATE", "ts": shown(minute), "source": source, "value": value}
            | {"interval_h": "8"},
        }
        for source, value in (("rest:binance.funding", "0.0001"), ("ws:binance.funding", "0.0002"))
    ]
    old = market_rows.old_rows(entries, REGISTRY)["mkt.funding_obs"]
    assert len(old) == 1 and Decimal(old[0]["rate_8h_eq"]) == Decimal(old[0]["rate"])
    sources = {
        entry["row"]["source"]: entry["row"]["value"]
        for entry in neutral_rows.entries("mkt.funding_obs", old[0], shown(minute))
    }
    assert sources == {"rest:binance.funding": "0.0001", "ws:binance.funding": "0.0002"}


@pytest.mark.parametrize(
    ("collection", "record", "message"),
    [
        ("mkt.klines_1m", {"interval_s": 300}, "The candle is not one minute long"),
        ("mkt.funding_obs", {"kind": "OTHER"}, "The kind of funding is unknown"),
        ("mkt.oi_obs", {"ts_prec": "BUCKET(300s)"}, "The venue did not say which edge"),
    ],
)
def test_rows_without_a_new_form_are_refused(collection, record, message):
    with pytest.raises(ValueError, match=message):
        list(neutral_rows.entries(collection, OWNER | record, NOW))


@pytest.fixture
def packet(tmp_path):
    from tank.util import sha256

    body = "Synthetic original official publication text; fixture evidence only."
    raw = ("<html><time>21 Sep 2022</time><p>" + body + "</p></html>").encode()
    page = tmp_path / "publication.html"
    page.write_bytes(raw)
    actual, cutoff = "2026-10-19T00:00:00Z", "2022-09-22T00:00:00Z"
    evidence = {"raw_ref": str(page), "raw_sha256": sha256(raw)}
    record = {
        "item_id": "reference-source",
        "source_id": "S01",
        "external_id": "original-v1",
        "source_class": "PRIMARY",
        "text": body,
        "title": "Original official title",
        "feed": "https://fixture.invalid/original",
        "content_hash": sha256(body),
        "observed_at": actual,
        "observed_at_prec": "COLLECTION_ONLY",
        "acquired_at": actual,
        "published_at": "2022-09-21T00:00:00Z",
        "published_at_precision": "BUCKET(1d)",
        "relevance": {"decision": "ALWAYS"},
        "extraction_status": "PENDING",
        "subtype": "releases",
        **evidence,
    }
    message = {"kind": "NEW_ITEM", "item_id": record["item_id"], "replay_at": cutoff}
    message |= {"origin": "FIXTURE_AUTHORED_REFERENCE", "historical": False}
    proof = {"kind": "IMMUTABLE_ORIGINAL_PUBLICATION", "version_id": "original-v1", **evidence}
    proof |= {"source_url": record["feed"], "body_sha256": sha256(body.encode())}
    source = {
        "collection": "ingest.source_items",
        "key": record["item_id"],
        "available_at": actual,
        "simulated_available_at": cutoff,
        "simulated_availability_basis": "CONSERVATIVE_PUBLICATION_UPPER_BOUND",
        "as_of_evidence": proof,
        "record": record,
    }
    unlock = {
        "token_id": "asset-k",
        "date": "2022-09-25T00:00:00Z",
        "date_prec": "BUCKET(1d)",
        "observed_at": "2022-09-21T12:00:00Z",
        "observed_at_prec": "COLLECTION_ONLY",
        "label": "Contributors",
        "qty": "1000",
        "kind": "POTENTIAL_SUPPLY",
        "sale_inferred": False,
    }
    calendar = {"collection": "mkt.unlocks", "key": "asset-k:vesting", "record": unlock}
    calendar["available_at"] = unlock["observed_at"]
    return {
        "replay_mode": "FIXTURE_REFERENCE_RECONSTRUCTION",
        "fixture_reference": {
            "schema": "tank.fixture-reference.v1",
            "fixture_id": "F-18",
            "preregistered_at": actual,
            "cutoff_spec": "21 Sep 2022",
            "cutoff_policy": "UTC_DAY_END_EXCLUSIVE",
            "cutoff_day": "2022-09-21",
            "cutoff_timezone": "UTC",
            "historical_live_run": False,
        },
        "cutoff": cutoff,
        "assembled_at": actual,
        "config_version": "test",
        "code_version": "test",
        "registry": {"tokens": [{"token_id": "asset-k"}]},
        "config": {"replay_messages": [message], "thresholds": {"a": 1}},
        "tool_results": [],
        "records": [source, calendar],
    }


def saved(path, packet):
    from tank.replay import digest

    unhashed = {name: value for name, value in packet.items() if name != "input_sha256"}
    path.write_text(json.dumps(unhashed | {"input_sha256": digest(unhashed)}))
    return path


def test_proven_packet_enters_the_manifest_once_and_sorted(tmp_path, packet):
    first = verify_fixtures.verified(saved(tmp_path / "one.json", packet), COMMIT, NOW)
    packet["registry"]["tokens"].append({"token_id": "asset-l"})
    second = verify_fixtures.verified(saved(tmp_path / "two.json", packet), COMMIT, NOW)
    assert first["fixture_id"] == second["fixture_id"] == "F-18"
    empty = {"version": 1, "packets": []}
    manifest = verify_fixtures.merged(empty, [first, second])
    keys = [row["bundle_id"] for row in manifest["packets"]]
    assert keys == sorted({first["bundle_id"], second["bundle_id"]}) and len(keys) == 2
    again = first | {"verified_at": "2027-01-01T00:00:00Z"}
    assert verify_fixtures.merged(manifest, [again]) == manifest


def test_packet_that_python_refuses_stays_out(tmp_path, packet):
    changed = copy.deepcopy(packet)
    changed["records"][0]["record"]["text"] += " changed"
    with pytest.raises(ValueError, match="insufficient_fixture: Fixture original body checksum mismatch"):
        verify_fixtures.verified(saved(tmp_path / "changed.json", changed), COMMIT, NOW)
    path = saved(tmp_path / "hash.json", packet)
    path.write_text(path.read_text().replace('"asset-k"', '"asset-z"'))
    with pytest.raises(ValueError, match="input bundle digest mismatch"):
        verify_fixtures.verified(path, COMMIT, NOW)


def test_verification_command_writes_the_manifest_and_reports_refusals(tmp_path, packet, monkeypatch, capsys):
    good = saved(tmp_path / "good.json", packet)
    bad = tmp_path / "bad.json"
    bad.write_text("{}")
    manifest = tmp_path / "verified.json"
    manifest.write_text('{"version":1,"packets":[]}')
    options = ["verify_fixtures.py", str(good), str(bad), "--manifest", str(manifest), "--commit", COMMIT]
    monkeypatch.setattr(sys, "argv", options)
    assert verify_fixtures.main() == 1
    rows = json.loads(manifest.read_text())["packets"]
    assert [row["python_commit"] for row in rows] == [COMMIT]
    assert "bad.json: refused" in capsys.readouterr().out


def test_packet_becomes_a_neutral_case(tmp_path, packet):
    path = saved(tmp_path / "packet.json", packet)
    stored, inputs = export_case.checked(path)
    case = export_case.exported(stored, inputs, "packet")
    assert case["case_id"] == "F-18"
    assert case["fixture"]["known_at"] == {"reference-source": packet["cutoff"]}
    assert case["fixture"]["bundle_id"] == case["made_from"]["packet_sha256"]
    assert case["config"] == {"thresholds": {"a": 1}}
    (item,) = case["items"]
    assert item["published_precision"] == "DAY" and item["meta"] == {"subtype": "releases"}
    assert case["messages"] == [{"at": packet["cutoff"], "kind": "NEW_ITEM", "item": "reference-source"}]
    (schedule,) = case["supply"]
    assert schedule["row"]["kind"] == "UNLOCKS"
    assert schedule["row"]["payload"]["unlocks"][0]["qty"] == "1000"


def test_ticks_come_every_minute_and_later_every_hour():
    first = market_rows.moment("2026-10-01T00:00:14Z")
    quiet, last = (market_rows.moment(text) for text in ("2026-10-01T00:02:00Z", "2026-10-01T03:00:00Z"))
    found = [at.strftime("%H:%M:%S") for at in python_world.ticks(first, last, quiet)]
    assert found == ["00:01:14", "00:02:14", "01:02:14", "02:02:14"]
    assert len(list(python_world.ticks(first, last))) == 179


def test_planted_moves_add_up_and_give_the_lean_of_the_flow():
    start = market_rows.moment("2026-10-01T00:00:00Z")
    given = make_cases.Market({}, "seed", start, start, moves=[(5, 10, 0.01, 0.6), (10, 20, -0.02, 0.3)])
    minute = python_world.MINUTE
    assert given.planted(start) == (1, None)
    assert given.planted(start + 7 * minute) == (pytest.approx(math.exp(0.02)), 0.6)
    assert given.planted(start + 12 * minute) == (pytest.approx(math.exp(0.01)), 0.3)
    assert given.planted(start + 60 * minute) == (pytest.approx(math.exp(-0.15)), None)


def test_a_decision_is_compared_without_versions():
    row = {"action": "WAIT", "provenance": {}, "code_version": "1", "thresholds_version": "2"}
    row["conditions"] = [{"cond_id": "a", "created_by": "b", "last_shown_by": "c", "model_id": "d"}]
    assert python_result.verdict(row, "thresholds_version") == {
        "action": "WAIT",
        "conditions": [{"cond_id": "a"}],
    }


def test_a_call_names_the_version_of_the_card_that_opened_it():
    row = {name: name for name in ("call_id", "event_id", "token_id", "opened_at")}
    row |= {"opened_by_alert": "a", "opened_by_version": 1, "entry_ref_price": "2", "invalidation_price": "1"}
    assert python_result.call(row)["card_version"] == 1


def test_a_slow_machine_does_not_move_a_watch_to_the_next_minute():
    module = types.SimpleNamespace(EVAL_CONDITIONS_BUDGET_S=15, EVAL_CONDITION_BUDGET_S=8)
    python_world.patient(module)
    assert (module.EVAL_CONDITIONS_BUDGET_S, module.EVAL_CONDITION_BUDGET_S) == (3600, 3600)
    with pytest.raises(AttributeError):
        python_world.patient(types.SimpleNamespace())
