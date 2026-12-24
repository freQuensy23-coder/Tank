import asyncio
import json
import random
from datetime import timedelta
from types import SimpleNamespace

import httpx
import yaml
from record import NOW, ROOT

from tank.agents import decision
from tank.agents.pipeline import (
    CLOSED_LIFECYCLES,
    Pipeline,
    RoutingDeferred,
    _truncate,
    github_repository,
    instrument_assets,
)
from tank.storage import MemoryRepository
from tank.util import iso, parse_time

DECISION = "internal/decision1/testdata/golden/"
PIPELINE = "internal/pipeline/testdata/golden/"
KEY = "FAKE_FOUNDRY_KEY"
KRAKEN = "https://api.kraken.com/0/public/AssetPairs"
NEARCORE = "https://github.com/near/nearcore/releases.atom"
AVALANCHE = "https://github.com/ava-labs/avalanchego/releases.atom"


def load(name):
    return yaml.safe_load((ROOT / "config" / f"{name}.yaml").read_text())


REGISTRY = load("registry")
SOURCES = load("sources")["sources"]


def settings(thresholds=None):
    config = {"registry": REGISTRY, "thresholds": thresholds or {}}
    return SimpleNamespace(
        load_config=config.__getitem__, foundry_api_key=KEY, config_version="c", code_version="v", replay=False
    )


VIEWS = Pipeline(MemoryRepository(), settings(), http=object())


def item_view(item):
    return Pipeline.item_view(item)


def event_view(event):
    return VIEWS.event_view(event)


def identities(item):
    return sorted(VIEWS.identities(item))


def repository(feed):
    return github_repository({"feed": feed}) or ""


def assets(source_id, text):
    return sorted("|".join(pair) for pair in instrument_assets({"source_id": source_id, "text": text}))


def truncate(text):
    return _truncate(text)


def endpoint(value):
    return decision.binding(SimpleNamespace(foundry_endpoint=value)).endpoint


def deployment(value):
    return decision.binding(SimpleNamespace(foundry_deployment=value)).request_model


async def ask(name, state, status, body, key=KEY):
    sent = []

    def answer(request):
        sent.append(request)
        return httpx.Response(status, content=body)

    config = settings()
    config.foundry_api_key = key
    async with httpx.AsyncClient(transport=httpx.MockTransport(answer)) as http:
        pipe = Pipeline(MemoryRepository(), config, http=http)
        score = await pipe.score({"item_id": "i"}, name, state)
    return {
        "score": score,
        "url": str(sent[0].url),
        "content_type": sent[0].headers["content-type"],
        "key": sent[0].headers["api-key"],
        "body": sent[0].content,
    }


async def filtering(score, cutoff):
    repo = MemoryRepository()
    await repo.put("ingest.source_items", "i", {"item_id": "i", "source_id": "S30", "text": "ETH"})
    pipe = Pipeline(repo, settings({"filter_cutoff": cutoff}), http=object())

    async def record(item, name, state):
        return {
            "score": score,
            **dict.fromkeys(
                (
                    "resolved_model_id",
                    "classifier_provider",
                    "requested_model_id",
                    "semantic_model_id",
                    "model_pin_evidence",
                    "usage_id",
                )
            ),
        }

    pipe._score_record = record
    await pipe.filter_item({"item_id": "i"})
    item = await repo.get("ingest.source_items", "i")
    return "NEW" if item["status"] == "RELEVANT" else "FILTERED_OUT"


def ago(seconds):
    return iso(NOW - timedelta(seconds=seconds))


def python_item(row):
    return {
        "item_id": row["id"],
        "source_id": row["source"],
        "feed": row["feed"],
        "title": row["title"],
        "text": row["text"],
        "observed_at": ago(row["age"]),
    }


async def route(scenario):
    repo = MemoryRepository()
    item = scenario["item"]
    await repo.put(
        "ingest.source_items", item["id"], {**python_item(item), "extraction_status": "PENDING"}
    )
    for row in scenario["others"]:
        await repo.put(
            "ingest.source_items",
            row["id"],
            {
                **python_item(row),
                "extraction_status": row["state"],
                "route": {"decision": "ADDED" if row["event"] else "NEW_SESSION"},
                "route_event_id": row["event"],
            },
        )
    for row in scenario["events"]:
        await repo.put(
            "evt.events",
            row["id"],
            {
                "event_id": row["id"],
                "statement": row["id"],
                "entities": [{"entity_id": value, "role": "SUBJECT"} for value in row["entities"]],
                "tokens_mentioned": row["tokens"],
                "lifecycle": row["lifecycle"],
                "merged_into": row["merged_into"],
                "event_state": "ANNOUNCED",
            },
        )
        await repo.put(
            "ops.agent_sessions",
            "s-" + row["id"],
            {
                "session_id": "s-" + row["id"],
                "event_id": row["id"],
                "opened_by_item": row["opened_by"],
                "status": row["session"],
                "last_item_at": ago(row["age"]),
            },
        )
    pipe = Pipeline(repo, settings({"routing_cutoff": scenario["cutoff"]}), http=object())

    async def score(item, name, state):
        return scenario["scores"][state["event"]["statement"]]

    pipe.score = score
    try:
        routed = await pipe.route_item({"item_id": item["id"]})
    except RoutingDeferred as deferred:
        return {"wait": (parse_time(deferred.not_before.value) - NOW).total_seconds()}
    return {
        "decision": routed["route"]["decision"],
        "event_id": routed["route"]["event_id"],
        "basis": routed["route"].get("basis"),
        "scores": routed["routing_scores"],
        "message": routed["routing_message"],
    }


def pair(symbol, base, venue="kraken"):
    side = {"venue": venue, "symbol": symbol, "base": base, "status": "online"}
    return json.dumps({"before": side, "after": {**side, "status": "cancel_only"}}, sort_keys=True)


def news(name, age, source="S30", title="", text="", feed="https://example.org/rss", **more):
    return {"id": name, "source": source, "title": title, "text": text, "feed": feed, "age": age, **more}


def event(name, age, entities=(), tokens=(), lifecycle="TRACKED", merged=None, session="OPEN", opened=None):
    return {
        "id": name,
        "age": age,
        "entities": list(entities),
        "tokens": list(tokens),
        "lifecycle": lifecycle,
        "merged_into": merged,
        "session": session,
        "opened_by": opened,
    }


def scenario(item, others=(), events=(), scores=None, cutoff=0.5):
    return {
        "item": item,
        "others": list(others),
        "events": list(events),
        "scores": scores or {},
        "cutoff": cutoff,
    }


DAYS = 3 * 86400


def written_scenarios():
    aave = news("new", 0, title="Aave Labs confirms launch")
    yield "no-event", scenario(aave)
    yield "best-of-two", scenario(
        aave,
        events=[event("a", 86400, ["aave"]), event("b", 172800, ["aave"]), event("c", 4 * 86400, ["aave"])],
        scores={"a": 0.85, "b": 0.95, "c": 1.0},
    )
    yield "tie-takes-the-smallest-id", scenario(
        aave,
        events=[event("b", 1, ["aave"]), event("a", 2, ["aave"]), event("c", 3, ["aave"])],
        scores={"a": 0.9, "b": 0.9, "c": 0.8},
    )
    yield "exactly-the-cutoff", scenario(aave, events=[event("a", 1, ["aave"])], scores={"a": 0.5})
    yield "below-the-cutoff", scenario(aave, events=[event("a", 1, ["aave"])], scores={"a": 0.4999999})
    yield "zero-cutoff", scenario(aave, events=[event("a", 1, ["aave"])], scores={"a": 0.0}, cutoff=0)
    yield "token-only", scenario(aave, events=[event("a", 1, [], ["aave:AAVE"])], scores={"a": 0.7})
    yield "other-token", scenario(aave, events=[event("a", 1, ["uniswap"], ["uniswap:UNI"])])
    yield "window-edges", scenario(
        aave,
        events=[
            event("lower", DAYS, ["aave"]),
            event("equal", 0, ["aave"]),
            event("old", DAYS + 0.000001, ["aave"]),
            event("future", -0.000001, ["aave"]),
        ],
        scores={"lower": 0.6, "equal": 0.7},
    )
    for status in CLOSED_LIFECYCLES:
        yield (
            f"candidate-{status.lower()}",
            scenario(
                aave,
                events=[
                    event("a", 1, ["aave"], lifecycle=status, merged="z" if status == "MERGED" else None),
                    event("z", 1, ["uniswap"]),
                ],
            ),
        )
    yield "failed-session", scenario(aave, events=[event("a", 1, ["aave"], session="FAILED")])
    yield "ended-session", scenario(aave, events=[event("a", 1, ["aave"], session="ENDED")], scores={"a": 0.9})
    crates = news("new", 0, "S25", "crates-0.38.0-rc.7", feed=NEARCORE)
    core = news("core", 0, "S25", "2.14.0-rc.7", feed=NEARCORE, event=None)
    for state in ("PENDING", "RUNNING", "DONE", "SKIPPED", "FAILED"):
        yield f"sibling-{state.lower()}", scenario(crates, [{**core, "state": state}])
    yield "sibling-joined-an-event", scenario(
        crates, [{**core, "state": "PENDING", "event": "e"}], [event("e", 5, ["bitcoin"])]
    )
    yield "sibling-of-another-repository", scenario(
        crates, [{**core, "feed": AVALANCHE, "state": "PENDING"}]
    )
    yield "repository-event", scenario(
        crates, [{**core, "age": 60, "state": "DONE"}], [event("e", 60, ["near"], opened="core")], {"e": 0.9}
    )
    yield "wait-is-over", scenario({**crates, "age": 300}, [{**core, "age": 300, "state": "PENDING"}])
    yield "wait-is-almost-over", scenario({**crates, "age": 280}, [{**core, "age": 280, "state": "PENDING"}])
    yield "sibling-edge", scenario({**crates, "age": 10}, [{**core, "age": 310, "state": "PENDING"}])
    yield "sibling-too-old", scenario(
        {**crates, "age": 10}, [{**core, "age": 310.000001, "state": "PENDING"}]
    )
    change = news("new", 0, "S14", "ELXEUR change", pair("ELXEUR", "ELX"), KRAKEN)
    prior = news("prior", 7200, "S14", "ELXUSD change", pair("ELXUSD", "ELX"), KRAKEN, event=None, state="DONE")
    opened = event("e", 7200, opened="prior")
    yield "instrument", scenario(change, [prior], [opened])
    yield "instrument-other-venue", scenario(
        change, [{**prior, "text": pair("ELXUSD", "ELX", "binance")}], [opened]
    )
    yield "instrument-closed", scenario(change, [prior], [{**opened, "lifecycle": "CLOSED"}])
    yield "instrument-failed-session", scenario(change, [prior], [{**opened, "session": "FAILED"}])
    yield "instrument-old", scenario(change, [{**prior, "age": DAYS + 1}], [{**opened, "age": DAYS + 1}])
    yield "instrument-waits", scenario(change, [{**prior, "age": 10, "state": "PENDING"}])
    yield "instrument-merged", scenario(
        change,
        [prior, {**prior, "id": "added", "age": 60, "event": "m"}],
        [
            opened,
            event("m", 60, lifecycle="MERGED", merged="n"),
            event("n", 60, lifecycle="MERGED", merged="t"),
            event("t", 60),
        ],
    )
    yield "instrument-tie-of-times", scenario(
        change,
        [prior, {**prior, "id": "later", "event": None}],
        [opened, event("f", 7200, opened="later")],
    )


def random_scenarios():
    pick = random.Random(20261224)
    texts = ["Aave launch", "Uniswap vote", "$NEAR and Aave", "nothing known", "Lighter LIT, Plasma chain"]
    entities = ["aave", "uniswap", "near", "lighter", "plasma"]
    for number in range(320):
        kind = pick.choice(["S30", "S30", "S14", "S14", "S25"])

        def material(name, age, kind=kind):
            if kind == "S14":
                base = pick.choice(["ELX", "ELX", ""])
                return news(name, age, kind, name, pair(base + "USD", base, pick.choice(["kraken", "kraken", "okx"])), KRAKEN)
            if kind == "S25":
                return news(name, age, kind, "v" + str(age), feed=pick.choice([NEARCORE, AVALANCHE]))
            return news(name, age, kind, pick.choice(texts), pick.choice(texts))

        events, others = [], []
        for index in range(pick.randrange(6)):
            name = f"e{index}"
            lifecycle = pick.choice(["TRACKED"] * 4 + ["CLOSED", "INVALIDATED"])
            merged = pick.choice(events)["id"] if events and pick.random() < 0.2 else None
            events.append(
                event(
                    name,
                    pick.choice([0, 60, 7200, DAYS, DAYS + 1]),
                    pick.sample(entities, pick.randrange(3)),
                    lifecycle="MERGED" if merged else lifecycle,
                    merged=merged,
                    session=pick.choice(["OPEN", "OPEN", "OPEN", "FAILED"]),
                )
            )
        free = [row for row in events if pick.random() < 0.7]
        for index in range(pick.randrange(5)):
            row = material(f"o{index}", pick.choice([0, 20, 200, 299, 7200, DAYS]))
            row.update(event=None, state=pick.choice(["PENDING", "DONE", "FAILED"]))
            if row["state"] == "DONE" and free:
                opener = free.pop()
                opener["opened_by"], opener["age"] = row["id"], min(opener["age"], row["age"])
            elif row["state"] == "DONE" and events:
                row["event"] = pick.choice(events)["id"]
            others.append(row)
        yield (
            f"random-{number}",
            scenario(
                material("new", pick.choice([0, 0, 100, 280, 400])),
                others,
                events,
                {row["id"]: pick.choice([0.1, 0.5, 0.8, 0.8, 0.95]) for row in events},
                pick.choice([0.5, 0.8]),
            ),
        )


def response(model="microsoft-decision-1", answer=None, **usage):
    return {
        "model": model,
        "answers": {"relevant": answer or {"type": "noul", "noul": 0.97}},
        "usage": {"input_tokens": 100, "output_tokens": 22, **usage},
    }


def replies():
    good = response()
    yield "good", 200, good
    yield "integer", 200, response(answer={"type": "noul", "noul": 1})
    yield "zero", 201, response(answer={"type": "noul", "noul": 0})
    yield "cost", 200, response(cost=0.0000042)
    yield "text-cost", 200, response(cost="0.0000042")
    yield "zero-cost", 200, response(cost=0)
    yield "negative-cost", 200, response(cost=-1)
    yield "infinite-cost", 200, response(cost="Infinity")
    yield "bad-cost", 200, response(cost="free")
    yield "logical-cost", 200, response(cost=False)
    for model in ("jev-1.14", "jev-latest", "typesafe/jev-1.13-20260917", None, "Microsoft-Decision-1"):
        yield f"model-{model}", 200, response(model)
    values = [True, "0.9", -0.1, 1.1, None, float("nan"), float("inf"), -float("inf"), 1e999, [0.5]]
    for index, value in enumerate(values):
        yield f"answer-{index}", 200, response(answer={"type": "noul", "noul": value})
    yield "choice", 200, response(answer={"type": "choice", "noul": 0.9})
    yield "no-type", 200, response(answer={"noul": 0.9})
    yield "text-answer", 200, response(answer="0.9")
    yield "other-answer", 200, {**good, "answers": {"other": {"type": "noul", "noul": 0.5}}}
    yield "no-answers", 200, {"model": good["model"], "usage": {}}
    yield "no-usage", 200, {"model": good["model"], "answers": good["answers"]}
    yield "empty-usage", 200, {**good, "usage": {}}
    yield "answers-list", 200, {**good, "answers": []}
    yield "list", 200, [good]
    yield "null", 200, None
    for status in (301, 307, 400, 401, 404, 429, 500, 503):
        yield f"status-{status}", status, {"error": {"message": "x"}}


def item_cases():
    base = {"source": "OKX", "author": "OKX", "quoted": "Original  quoted\nmaterial"}
    yield "empty", {}
    for index, (title, body) in enumerate(
        [
            ("OKX lists QNT", "OKX lists QNT"),
            ("OKX lists QNT", "OKX  lists\nQNT "),
            ("Judge rejects bid - OKX", "Judge rejects bid OKX"),
            ("Judge rejects bid | okx", "judge REJECTS bid: more — text"),
            ("Judge rejects bid — OKX - OKX", "Judge rejects bid — body"),
            ("OKX lists QNT", "Deposits open at 10:00 UTC.\nTrading opens at 12:00 UTC."),
            ("OKX lists QNT", ""),
            ("", " - leading marks: |—"),
            ("Straße A", "STRASSE A and more text here"),
            ("İstanbul", "i̇stanbul conference"),
            (" - OKX", "only the outlet"),
            ("ß" * 3 + " - OKX", "ssssss tail words"),
            (0, 0),
            (None, None),
            ("a\u00a0b\u2003c", "a b c d\u200be"),
            ("Title", "title title OKX"),
            ("SEC sues X - OKX", "SEC sues X - OKX. More text here"),
        ]
    ):
        yield f"title-{index}", {**base, "title": title, "text": body}
    yield "source-name", {"source_name": "Outlet", "title": "Aave approved", "body": "Details"}
    yield "empty-source", {"source": "", "source_name": "Outlet", "author": "outlet", "text": "", "body": "b"}
    yield "code", {"source_id": "S29", "title": "Protocol launch", "text": "New crypto protocol launches"}
    yield "author", {"source": "Reuters", "author": " Jane  Doe ", "title": "Uniswap fee switch passes"}
    long = "First sentence is here. " * 1000
    yield "long", {"source": "SEC", "title": "Speech", "text": long, "quoted": "word " * 4000}


def identity_cases():
    for index, text in enumerate(
        [
            "near the world curve quant cow lit plasma",
            "lighter",
            "linear unrelated",
            "all this hype",
            "EUL CRV ZRX",
            "$NEAR",
            "$near",
            "x$NEAR",
            "$NEARx",
            "$NEAR's",
            "Lighter.xyz",
            "Lighter announced LIT",
            "Plasma chain",
            "World ID",
            "CoW Swap",
            "notAave Labsx",
            "Aave Labs",
            "_Aave_",
            "Ünïswap Uniswap",
            "UNISWAP/ETH",
            "unıswap and unİswap",
            "1inch, 11inch",
            "Bitcoin ﬁnance",
            "бAave Aaveб",
            "Avalanche-based Aave.",
        ]
    ):
        yield f"text-{index}", {"text": text}
        yield f"title-{index}", {"title": text, "quoted": "x", "author_organization": "Curve"}
    for field in ("author", "monitored_author", "reposted_by"):
        yield field, {"author": "unknown_original", field: "@@Aave"}
    yield "tokens", {"tokens": ["aave:AAVE"]}
    yield "ticker", {"tokens": ["UNI", "$near", "unknown", "$$UNI"]}
    yield "mentioned-first", {"tokens_mentioned": [], "tokens": ["UNI"]}
    yield "entities", {"entities": ["aave", {"entity_id": "uniswap", "role": "x"}, {"entity_id": "nobody"}]}
    for row in REGISTRY["entities"]:
        name = row["entity_id"]
        yield f"entity-{name}", {"entities": [name]}
        for index, alias in enumerate(row.get("aliases", [])):
            yield f"alias-{name}-{index}", {"text": f"The {alias.upper()}, as reported"}
            yield f"glued-{name}-{index}", {"text": f"The x{alias}y, as reported"}
        for index, rule in enumerate(row.get("qualified_aliases", [])):
            yield f"rule-{name}-{index}", {"title": rule["alias"], "quoted": rule["requires_any"][0].lower()}
            yield f"bare-rule-{name}-{index}", {"title": rule["alias"]}
    for row in REGISTRY["tokens"]:
        yield f"token-{row['token_id']}", {"text": f"(${row['symbol'].lower()})"}
    for row in REGISTRY["x_accounts"]:
        yield f"account-{row['handle']}", {"author": row["handle"].upper()}
    for index, feed in enumerate(next(row for row in SOURCES if row["source_id"] == "S25")["feeds"]):
        yield f"feed-{index}", {"feed": feed["url"], "title": "v1.0.0"}


FEEDS = [
    NEARCORE,
    "https://github.com/someone/nearcore/releases.atom",
    "https://github.com/near/releases.atom",
    "http://github.com/near/nearcore/releases.atom",
    "HTTPS://github.com/Near/NearCore/commits/master.atom",
    "https://GitHub.com/near/nearcore/releases.atom",
    "https://github.com:443/near/nearcore/releases.atom",
    "https://github.com//near/nearcore/x",
    "https://github.com/near//x",
    "https://github.com/near/nearcore/?a=/b/c",
    "https://github.com/near/nearcore/;x",
    "https://github.com/near/nearcore/x;y",
    "https://github.com/near;v/nearcore/x",
    "https://github.com/near/nearcore#/x",
    " https://github.com/near/near\ncore/x",
    "https:/github.com/near/nearcore/x",
    "https://example.org/near/nearcore/releases.atom",
    "https://github.com",
    "",
    None,
]


def asset_cases():
    side = {"venue": "Kraken", "symbol": "ELXUSD", "base": "ELX"}
    yield "pair", "S14", pair("ELXUSD", "ELX")
    yield "symbol", "S14", pair("CEG-USDT-SWAP", "", "okx")
    yield "other-source", "S30", pair("ELXUSD", "ELX")
    yield "no-json", "S14", "not json"
    yield "empty", "S14", ""
    yield "list", "S14", "[]"
    documents = [
        {"changes": [{"before": side, "after": None}, {"before": {**side, "base": "BMB"}}, "x", None]},
        {"changes": []},
        {"changes": {"before": side}, "before": side},
        {"before": {**side, "venue": ""}, "after": {"venue": "okx"}},
        {"before": {**side, "venue": 5, "base": 1.5}, "after": {**side, "base": "Straße"}},
    ]
    for index, document in enumerate(documents):
        yield f"document-{index}", "S14", json.dumps(document)


def cases():
    path = PIPELINE + "views.jsonl.gz"
    for name, item in item_cases():
        yield path, f"item-{name}", item_view, (item,)
    for name, event_row in {
        "full": {
            "statement": " Uniswap governance  approved the fee switch.",
            "entities": [{"entity_id": "uniswap", "role": "SUBJECT"}, {"entity_id": "UNRESOLVED:Gauntlet"}],
            "tokens_mentioned": ["uniswap:UNI", "UNRESOLVED:FOO", "x:y:z", "UNRESOLVED:FOO"],
            "event_state": "APPROVED",
        },
        "old-names": {"statement": None, "entities": ["cow", "cow"], "tokens": ["cow:COW"], "stage": "LIVE"},
        "bare": {"statement": "x"},
    }.items():
        yield path, f"event-{name}", event_view, (event_row,)
    for row in REGISTRY["entities"]:
        yield (
            path,
            f"event-entity-{row['entity_id']}",
            event_view,
            ({"statement": "s", "entities": [row["entity_id"]], "tokens": row.get("tokens", [])},),
        )
    for name, item in identity_cases():
        yield path, f"identities-{name}", identities, (item,)
    for index, feed in enumerate(FEEDS):
        yield path, f"repository-{index}", repository, (feed,)
    for name, source_id, text in asset_cases():
        yield path, f"assets-{name}", assets, (source_id, text)
    for name, text in {
        "short": "x" * 12000,
        "one-word": "é" * 12001,
        "words": "word " * 3000,
        "early-end": "a. " + "b" * 13000,
        "half": "x" * 6000 + ". " + "y" * 7000,
        "past-half": "x" * 6001 + "? " + "y" * 7000,
        "mark-at-the-edge": "x" * 11998 + "! tail",
    }.items():
        yield path, f"truncate-{name}", truncate, (text,)

    path = PIPELINE + "routing.jsonl.gz"
    for name, row in (*written_scenarios(), *random_scenarios()):
        yield path, name, route, (row,)
    path = PIPELINE + "filter.jsonl.gz"
    for score, cutoff in ((0.5, 0.5), (0.4999999999999999, 0.5), (0, 0), (1, 1), (0.99, 1), (0.35, 0.35)):
        yield path, f"{score}-{cutoff}", filtering, (score, cutoff)
    for index, cutoff in enumerate((None, True, -0.1, 1.5, float("nan"))):
        yield path, f"cutoff-{index}", filtering, (0.9, cutoff)

    path = DECISION + "decision.jsonl.gz"
    state = {"item": item_view({"source": "Issuer", "title": 'ÉTH "crypto" <&>\u2028', "text": "asset 😀 \\ x"})}
    for name, status, body in replies():
        yield path, name, ask, ("relevant", state, status, json.dumps(body).encode())
    yield path, "not-json", ask, ("relevant", state, 200, b"<html>")
    yield (
        path,
        "same-event",
        ask,
        (
            "same_event",
            {**state, "event": event_view({"statement": "s", "entities": ["aave"], "stage": "LIVE"})},
            200,
            json.dumps({**response(), "answers": {"same_event": {"type": "noul", "noul": 0.25}}}).encode(),
        ),
    )
    for index, key in enumerate((None, "", " ")):
        yield path, f"key-{index}", ask, ("relevant", state, 200, b"{}", key)
    for index, value in enumerate(
        [
            "https://a.services.ai.azure.com",
            "https://a.services.ai.azure.com//",
            "https://A.Services.AI.azure.com:443",
            "https://a.services.ai.azure.com:8443",
            "http://a.services.ai.azure.com",
            "http://example.com",
            "https://example.com",
            "https://services.ai.azure.com",
            "https://a.services.ai.azure.com.example.com",
            "https://secret@a.services.ai.azure.com",
            "https://u:p@a.services.ai.azure.com",
            "https://a.services.ai.azure.com/path",
            "https://a.services.ai.azure.com?api-key=secret",
            "https://a.services.ai.azure.com#x",
            "",
        ]
    ):
        yield path, f"endpoint-{index}", endpoint, (value,)
    for index, value in enumerate(["decision-1", "", " ", "other"]):
        yield path, f"deployment-{index}", deployment, (value,)


