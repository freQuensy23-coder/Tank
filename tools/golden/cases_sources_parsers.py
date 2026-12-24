import base64
import copy
import gzip
import json
import re
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import urljoin, urlsplit, urlunsplit

import cases_sources_parsers_errors
import cases_sources_parsers_markup
import cases_sources_parsers_x
import yaml
from cases_sources_parsers_inputs import (
    BODIES_OF_BINANCE,
    BROKEN_JSON,
    ENCODED,
    ENTRIES,
    FEED,
    FEEDS,
    FILINGS,
    INSTANTS,
    JSON_SOURCES,
    PAGES,
    PUBLICATIONS,
    REFUSALS,
    REGISTRY,
    ROBINHOOD,
    ROWS,
    SCRIPT,
    SHAPED,
    URLS,
    VENUE_REFUSALS,
    VENUES,
)

from tank import sources
from tank.sources import parsers, polling
from tank.util import sha256

ROOT = Path(__file__).resolve().parents[2]
PARSE = "internal/sourceparse/testdata"
GOLDEN = PARSE + "/golden/"
COMPLETED = "completed"


def body(source):
    if isinstance(source, str):
        return source.encode()
    if isinstance(source, bytes):
        return source
    if "base64" in source:
        return base64.b64decode(source["base64"])
    data = gzip.decompress((ROOT / PARSE / "bodies" / (source["body"] + ".gz")).read_bytes())
    for old, new in source.get("replace", []):
        data = data.replace(old.encode(), new.encode())
    if "cut" in source:
        data = data[: source["cut"]]
    return data


def parsed(rows):
    return {"rows": list(rows), "errors": rows.errors, "wire_count": rows.wire_count}


def text(source):
    return parsers.text(body(source))


def published(value):
    return parsers.published(value)


def timestamp_fields(value, name, date_only):
    return parsers.timestamp_fields(value, name, date_only=date_only)


def feeds(source, source_id, feed):
    return parsed(parsers.feeds(body(source), source_id, feed))


def article_links(source, feed):
    return parsers.article_links(body(source), feed)


def publisher_cms_entries(source):
    return parsers.publisher_cms_entries(body(source))


def article(source, source_id):
    return parsers.article(body(source), source_id=source_id)


def json_items(source, source_id):
    return parsed(parsers.json_items(body(source), source_id))


def instruments(source, feed):
    return parsers.instruments(body(source), feed)


def instrument_changes(snapshot, previous, feed, pages, found_on):
    listed = [(str(number).encode(), f"page {number}") for number in range(pages)]
    rows, digest = polling.instrument_changes(
        copy.deepcopy(snapshot), copy.deepcopy(previous), feed, listed, found_on, COMPLETED
    )
    for row in rows:
        observed, payload = row.pop("observed_at"), row.pop("_payload")
        row["page"] = None if observed == COMPLETED else int(payload)
    return {"rows": rows, "digest": digest}


def binance_body(value):
    return parsers.binance_body(value)


def content_hash(row):
    joined = " ".join(
        (row.get("title", "") + " " + row.get("text", "") + " " + (row.get("quoted") or "")).split()
    )
    if joined:
        return sha256(joined)
    return sha256(
        {"source_id": row["source_id"], "external_id": row["external_id"], "media": row.get("media", [])}
    )


def same_publication(stored, item):
    return sources.same_publication(stored, item)


def filing_matches(row, registry):
    service = SimpleNamespace(
        settings=SimpleNamespace(config_version="v", load_config=lambda _: registry),
    )
    service._filing_pattern = lambda: sources.SourceService._filing_pattern(service)
    return sources.SourceService.filing_matches(service, row)


def join_url(base, url):
    return urljoin(base, url)


def split_url(url):
    parts = urlsplit(url)
    return [*parts, parts.hostname, urlunsplit(parts)]


CONFIG = {s["source_id"]: s for s in yaml.safe_load((ROOT / "config/sources.yaml").read_text())["sources"]}
BODIES = sorted(path.name[:-3] for path in (ROOT / PARSE / "bodies").glob("*.gz"))
PORTED = json.loads(gzip.decompress((ROOT / PARSE / "inputs/ported.json.gz").read_bytes()))


def numbered(names):
    return ((f"{number:03d} {name}", name) for number, name in enumerate(names))


def feed_of(name):
    source_id, index = name.split("_")
    feed = {k: v for k, v in CONFIG[source_id]["feeds"][int(index)].items() if k not in {"body", "form"}}
    return source_id, feed


def ported_cases():
    functions = globals()
    for number, case in enumerate(PORTED):
        yield GOLDEN + "ported.jsonl.gz", f"{number:03d} {case['test']}", functions[case["fn"]], case["args"]


def value_cases():
    path = GOLDEN + "values.jsonl.gz"
    for number, value in enumerate(INSTANTS):
        yield path, f"published {number}", published, [value]
        yield path, f"timestamp {number}", timestamp_fields, [value, "published_at", False]
        yield path, f"other field {number}", timestamp_fields, [value, "end", False]
        yield path, f"date only {number}", timestamp_fields, [value, "published_at", True]
    urls = "internal/sourceparse/pyurl/testdata/golden/urls.jsonl.gz"
    for number, url in enumerate(URLS):
        yield urls, f"split {number}", split_url, [url]
        for place, base in enumerate(["https://Example.org/a/b/c?q#f", "http://example.org", ""]):
            yield urls, f"join {place} {number}", join_url, [base, url]
    for number, (title, words) in enumerate(FILINGS):
        yield path, f"filing {number}", filing_matches, [{"title": title, "text": words}, REGISTRY]
    for number, row in enumerate(ROWS):
        yield path, f"hash {number}", content_hash, [{"source_id": "S01", **row}]
    for number, pair in enumerate(PUBLICATIONS):
        stored, item = ({"url": url, "published_at": at} for url, at in pair)
        yield path, f"publication {number}", same_publication, [stored, item]
    for number, value in enumerate(BODIES_OF_BINANCE):
        yield path, f"binance {number}", binance_body, [value]


def feed_cases():
    path = GOLDEN + "feeds.jsonl.gz"
    for name in BODIES:
        if not re.fullmatch(r"S\d\d_\d+", name):
            continue
        source_id, feed = feed_of(name)
        if feed["kind"] not in {"rss", "atom"}:
            continue
        yield path, name, feeds, [{"body": name}, source_id, feed]
        data = body({"body": name})
        cut = {"body": name, "cut": len(data) * 2 // 3}
        yield path, name + " cut", feeds, [cut, source_id, feed]
        if len(data) < 60000:
            entity = {"body": name, "replace": [["</title>", " &nope; & </title>"]]}
            yield path, name + " entity", feeds, [entity, source_id, feed]
            anonymous = {
                "body": name,
                "replace": [["guid", "gone"], ["<id>", "<gone>"], ["</id>", "</gone>"]],
            }
            yield path, name + " anonymous", feeds, [anonymous, source_id, feed]
    for name, payload in FEEDS.items():
        for source_id in ("S01", "S23"):
            yield path, f"{source_id} {name}", feeds, [payload, source_id, FEED]
    yield path, "subtype", feeds, [FEEDS["atom"], "S25", {**FEED, "subtype": "tags"}]
    commits = {"url": "https://github.com/a/b/commits/main.atom"}
    yield path, "commits", feeds, [FEEDS["atom"], "S25", commits]


def page_cases():
    path = GOLDEN + "pages.jsonl.gz"
    for name in BODIES:
        source = {"body": name}
        if name.startswith("article_"):
            source_id = name.split("_")[1]
        elif name.startswith("fixture_"):
            source_id = name.split("_")[1].upper().replace("TREASURY", "S07")
        else:
            source_id, feed = feed_of(name)
            if feed["kind"] == "html":
                yield path, name + " links", article_links, [source, feed]
                cut = {**source, "cut": len(body(source)) // 2}
                yield path, name + " cut links", article_links, [cut, feed]
                yield path, name + " cms", publisher_cms_entries, [source]
            continue
        yield path, name + " text", text, [source]
        for reader in dict.fromkeys([source_id, "S20", *SHAPED]):
            yield path, f"{name} as {reader}", article, [source, reader]
        yield path, name + " cut", article, [{**source, "cut": len(body(source)) // 2}, source_id]
        feed = CONFIG.get(source_id, {"feeds": [{}]})["feeds"][0]
        if feed.get("article_pattern"):
            yield path, name + " links", article_links, [source, feed]
    for name, payload in PAGES.items():
        for source_id in (None, "S07", "S08", "S18", "S22"):
            yield path, f"{name} as {source_id}", article, [payload, source_id]
    for name, payload in ENCODED.items():
        source = {"base64": base64.b64encode(payload).decode()}
        if name != "invalid bytes":
            yield path, "encoded " + name, article, [source, "S20"]
        yield path, "encoded text " + name, text, [source]
    for name, payload in ROBINHOOD.items():
        yield path, f"robinhood {name}", article, [payload, "S13"]
        yield path, f"robinhood cms {name}", publisher_cms_entries, [payload]


def json_cases():
    path = GOLDEN + "json.jsonl.gz"
    for name in BODIES:
        if re.fullmatch(r"S\d\d_\d+", name) and feed_of(name)[1]["kind"] in {"json", "graphql"}:
            yield path, name, json_items, [{"body": name}, name.split("_")[0]]
    for source_id in (*JSON_SOURCES, "S99"):
        for name, payload in numbered(BROKEN_JSON + REFUSALS.get(source_id, [])):
            yield path, f"{source_id} {name}", json_items, [payload, source_id]
    for source_id, (envelope, entry, names) in ENTRIES.items():
        yield path, f"{source_id} whole", json_items, [envelope % entry, source_id]
        for wrong in ("null", "5", '"x"', "[]"):
            yield path, f"{source_id} entry {wrong}", json_items, [envelope % wrong, source_id]
        fields = json.loads(entry)
        for name in names:
            left = json.dumps({k: v for k, v in fields.items() if k != name})
            yield path, f"{source_id} without {name}", json_items, [envelope % left, source_id]
            for value in (None, "", 7, 1.5, True, [], {"a": 1}, "  "):
                changed = json.dumps({**fields, name: value})
                label = f"{source_id} {name}={json.dumps(value)}"
                yield path, label, json_items, [envelope % changed, source_id]


def instrument_cases():
    path = GOLDEN + "instruments.jsonl.gz"
    for name in BODIES:
        if re.fullmatch(r"S14_\d+", name):
            source, feed = {"body": name}, feed_of(name)[1]
            yield path, name, instruments, [source, feed]
            yield from change_cases(path, name, parsers.instruments(body(source), feed), feed)
    for venue, (envelope, entry) in VENUES.items():
        feed = {"venue": venue.title(), "market_type": "SPOT"}
        for name, payload in numbered(
            [entry, "{}", "5", "null", '"text"', '{"symbol": "S", "id": "I", "name": "N", "instId": "O"}']
        ):
            yield path, f"{venue} {name}", instruments, [envelope % payload, feed]
        for name, payload in numbered([*BROKEN_JSON, *VENUE_REFUSALS.get(venue, [])]):
            yield path, f"{venue} broken {name}", instruments, [payload, feed]
    yield path, "no venue", instruments, ["{}", {}]


def binding_cases():
    path = GOLDEN + "pages.jsonl.gz"
    feed = {
        "url": "https://robinhood.com/us/en/newsroom/",
        "pattern": "^/us/en/newsroom/",
        "embedded_json_fields": ["canonicalUrl"],
    }
    page = "https://robinhood.com/us/en/newsroom/a/"
    for number, address in enumerate([page, None, 5, [page], {"a": 1}]):
        entry = {
            "sys": {"id": "e"},
            "fields": {
                "slug": "a",
                "title": "T",
                "content": {"x": 1},
                "canonicalUrl": page,
                "seo": {"fields": {"canonicalUrl": address}},
            },
        }
        source = SCRIPT.format(json.dumps(entry))
        yield path, f"canonical address {number}", article_links, [source, feed]


def change_cases(path, name, snapshot, feed):
    symbols = sorted(snapshot)
    pages = {symbol: number % 2 for number, symbol in enumerate(symbols)}
    for label, change in {
        "none": lambda before: None,
        "one added": lambda before: before.pop(symbols[0]),
        "one removed": lambda before: before.update(ZZZ={**before[symbols[0]], "symbol": "ZZZ"}),
        "delisting": lambda before: [before[s].update(status="Ж") for s in symbols[:4]],
        "same page": lambda before: [before[s].update(status="Ж") for s in symbols[:5:2]],
        "all added": lambda before: before.clear(),
        "all removed": lambda before: before.update(
            {f"Z{s}": {**before[s], "status": "gone"} for s in symbols[:3]}
        ),
        "null entry": lambda before: before.update({symbols[1]: {**before[symbols[1]], "status": None}}),
        "number": lambda before: before.update({symbols[1]: {**before[symbols[1]], "status": 1.0}}),
        "no flags": lambda before: [entry.pop("status_flags", None) for entry in before.values()],
    }.items():
        previous = copy.deepcopy(snapshot)
        change(previous)
        yield path, f"{name} {label}", instrument_changes, [snapshot, previous, feed, 2, pages]
    yield path, f"{name} first", instrument_changes, [snapshot, None, feed, 1, pages]


def cases():
    yield from ported_cases()
    yield from value_cases()
    yield from feed_cases()
    yield from page_cases()
    yield from json_cases()
    yield from instrument_cases()
    yield from binding_cases()
    yield from cases_sources_parsers_markup.cases()
    yield from cases_sources_parsers_x.cases()
    yield from cases_sources_parsers_errors.cases()
