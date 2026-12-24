import asyncio
import json
from contextlib import asynccontextmanager
from types import SimpleNamespace

import yaml
from record import ROOT

from tank.agents.context import private_field
from tank.event_tools import EventToolService
from tank.sources import SourceService, parsers
from tank.sources.polling import instrument_changes
from tank.sources.xsensor import ApifyPost
from tank.time_precision import collection_clock
from tank.util import sha256

GOLDEN = "internal/items/testdata/golden/"
HASHES = GOLDEN + "hashes.jsonl.gz"
VIEWS = GOLDEN + "views.jsonl.gz"

ITEM_ID = "ITM-00000000000000000000000001"
OBSERVED = "2026-12-23T10:11:12.345678Z"
LEFT_OUT = {
    "deferrable",
    "extraction_status",
    "observation_count",
    "observed_feeds",
    "status",
    "filter_score",
}
COLUMNS = {"title", "text", "url", "source", "source_name", "source_class"}
REASONS = {"INCOMPLETE", "UNVERIFIED_SEMANTICS"}
PRECISIONS = {"EXACT": "EXACT", "BUCKET(1d)": "DAY", "BUCKET(1h)": "HOUR"}


class Repo:
    def __init__(self):
        self.stored = None

    @asynccontextmanager
    async def lock(self, name):
        yield

    @asynccontextmanager
    async def transaction(self):
        yield

    async def get(self, table, key):
        return None

    async def list(self, table, **options):
        return []

    async def put(self, table, key, record, **options):
        if table == "ingest.source_items":
            self.stored = record

    async def enqueue(self, *args, **options):
        return None


def load(name):
    return yaml.safe_load((ROOT / "config" / f"{name}.yaml").read_text())


CONFIG = {name: load(name) for name in ("sources", "registry", "api_limits", "thresholds")}
SOURCES = {source["source_id"]: source for source in CONFIG["sources"]["sources"]}
SETTINGS = SimpleNamespace(
    load_config=CONFIG.__getitem__,
    user_agent="golden",
    config_version="c",
    code_version="v",
    ops_progress_enabled=False,
)


async def ingest(source, parsed):
    repo = Repo()
    service = SourceService(repo, SETTINGS, http=object())
    item = {"item_id": ITEM_ID, "raw_ref": "r", "raw_sha256": "0" * 64, "observed_at": OBSERVED, **parsed}
    await service.ingest(source, item)
    return repo.stored


async def content_hash(row):
    record = await ingest({"source_id": row["source_id"]}, {k: v for k, v in row.items() if k != "source_id"})
    return record["content_hash"]


def shown(record):
    return {
        key: value
        for key, value in record.items()
        if key in {"item_id", "source_id"}
        or not private_field(key)
        and key not in LEFT_OUT
        and key != "source"
    }


async def visible(source, parsed, stored):
    return shown(await ingest(source, parsed))


def columns(source, parsed):
    record = asyncio.run(ingest(source, parsed))
    meta = {
        key: value
        for key, value in shown(record).items()
        if key not in COLUMNS | {"item_id", "source_id", "author"}
        and not key.startswith(("published_at", "published_prec", "observed_at"))
    }
    meta |= {key: parsed[key] for key in ("author", "published_at_basis") if parsed.get(key)}
    if record["published_prec_reason"] in REASONS and record["published_at"] is None:
        meta["published_reason"] = record["published_prec_reason"]
    return {
        "item_id": ITEM_ID,
        "source_id": source["source_id"],
        "title": record["title"],
        "body": record["text"],
        "url": record["url"],
        "observed_at": OBSERVED,
        "published_at": record["published_at"],
        "published_precision": PRECISIONS.get(record["published_at_precision"], "UNKNOWN"),
        "meta": meta,
    }


def feed(guid, title, published, body="<p>Body &amp; more</p>"):
    date = f"<pubDate>{published}</pubDate>" if published else ""
    return (
        f'<rss version="2.0"><channel><title>t</title><item><guid>{guid}</guid><title>{title}</title>'
        f"<link>https://example.org/{guid}</link>{date}<category>Rules</category>"
        f"<description><![CDATA[{body}]]></description></item></channel></rss>"
    ).encode()


def atom(subtype):
    return (
        '<feed xmlns="http://www.w3.org/2005/Atom"><title>t</title><entry><id>tag:1</id><title>v1.2</title>'
        f'<link href="https://github.com/Uniswap/v4-core/{subtype}/v1.2"/>'
        "<updated>2026-12-22T08:00:00Z</updated><published>2026-12-21T08:00:00Z</published>"
        "<author><name>dev</name></author><content>Fee switch</content></entry></feed>"
    ).encode()


def instruments():
    entry = {
        "venue": "okx",
        "market_type": "SWAP",
        "symbol": "BTC-USDT-SWAP",
        "base": "BTC",
        "status": "live",
    }
    other = {**entry, "symbol": "ETH-USDT-SWAP", "base": "ETH"}
    before = {"BTC-USDT-SWAP": entry, "ETH-USDT-SWAP": other}
    for name, after in {
        "one": {"BTC-USDT-SWAP": {**entry, "status": "suspend"}, "ETH-USDT-SWAP": other},
        "many": {key: {**value, "status": "suspend"} for key, value in before.items()},
        "added": {**before, "UNI-USDT-SWAP": {**entry, "symbol": "UNI-USDT-SWAP", "base": "UNI"}},
        "removed": {"BTC-USDT-SWAP": entry},
    }.items():
        rows, _ = instrument_changes(
            after,
            before,
            {"url": "https://www.okx.com/api/v5/public/instruments", "venue": "okx", "market_type": "SWAP"},
            [(b"{}", OBSERVED)],
            {},
            OBSERVED,
        )
        yield f"instruments-{name}", "S14", rows[0]


def posts():
    post = {
        "id": "2001",
        "author": "Uniswap",
        "text": "Fee switch is live",
        "url": "https://x.com/Uniswap/status/2001",
        "publishedAt": "2026-12-23T09:00:00.000Z",
    }
    quoted = {
        "relation": "quoted",
        "id": "1999",
        "url": "https://x.com/aave/status/1999",
        "author": "aave",
        "publishedAt": "2026-12-22T09:00:00.000Z",
        "text": "Vote passed",
    }
    for name, value in {
        "own": post,
        "picture": {**post, "text": ""},
        "founder": {**post, "author": "VitalikButerin"},
        "unknown": {**post, "author": "nobody_here"},
        "quoted": {**post, "referencedPosts": [quoted]},
    }.items():
        yield f"post-{name}", "S29", ApifyPost.model_validate(value).row(b"{}")


def documents():
    federal = {
        "document_number": "2026-1",
        "title": "Rule",
        "abstract": "Text",
        "html_url": "https://www.federalregister.gov/d/2026-1",
        "type": "Rule",
        "pdf_url": "https://www.govinfo.gov/1.pdf",
        "agencies": [{"name": "Treasury Department", "id": 497}, {"raw_name": "Fed"}],
    }
    dates = (("day", "2026-12-23"), ("missing", None), ("words", "soon"), ("instant", "2026-12-23T10:00:00Z"))
    for name, date in dates:
        payload = json.dumps({"results": [{**federal, "publication_date": date}]})
        yield f"federal-{name}", "S03", parsers.json_items(payload, "S03")[0]
    okx = {
        "code": "0",
        "data": [
            {
                "details": [
                    {
                        "url": "https://www.okx.com/help/a",
                        "title": "Lists",
                        "pTime": "1784023216123",
                        "annType": "announcements-new-listings",
                        "businessPTime": "1784023216999",
                    }
                ]
            }
        ],
    }
    yield "okx", "S10", parsers.json_items(json.dumps(okx), "S10")[0]
    vote = {
        "id": "0xab",
        "state": "active",
        "title": "Fee",
        "body": "Body",
        "scores": [1.5, 2],
        "scores_total": 3.5,
        "space": {"id": "uniswapgovernance.eth"},
        "created": 1784023216,
        "start": 1784023300,
        "end": 1784123216,
    }
    yield "vote", "S24", parsers.json_items(json.dumps({"data": {"proposals": [vote]}}), "S24")[0]


def parsed_rows():
    for source_id in ("S01", "S05", "S12", "S30", "S34"):
        for name, published in (
            ("dated", "Wed, 23 Dec 2026 10:00:00 GMT"),
            ("undated", None),
            ("unzoned", "2026-12-23T10:00:00"),
            ("day", "2026-12-23"),
        ):
            row = parsers.feeds(
                feed(source_id, "Title &amp; one", published), source_id, SOURCES[source_id]["feeds"][0]
            )
            yield f"feed-{source_id}-{name}", source_id, row[0]
    for index in (0, 1):
        for subtype in ("releases", "commits"):
            configured = {**SOURCES["S25"]["feeds"][index], "subtype": subtype}
            row = dict(parsers.feeds(atom(subtype), "S25", configured)[0], feed=configured["url"])
            yield f"github-{index}-{subtype}", "S25", row
    row = dict(parsers.feeds(feed("b", "Binance", None), "S09", SOURCES["S09"]["feeds"][0])[0])
    row.update(parsers.timestamp_fields(1784023216123), published_at_basis="BINANCE_CMS_DETAIL_PUBLISH_DATE")
    yield "basis", "S09", row
    yield (
        "hour",
        "S01",
        {
            "external_id": "h",
            "title": "Hour",
            "text": "x",
            "url": "https://example.org/h",
            "published_at": "2026-12-23T10:00:00Z",
            "published_at_precision": "BUCKET(1h)",
            "published_at_bucket_size_s": 3600,
        },
    )
    yield from documents()
    yield from instruments()
    yield from posts()


async def web_visible(kind, title):
    repo = Repo()
    tools = EventToolService(repo, SETTINGS, None, None)
    text = "page text"
    await tools.save_web(
        "https://example.org/page",
        text,
        title,
        {},
        raw_capture={
            "item_id": "web-" + "0" * 32,
            "raw_ref": "r",
            "raw_sha256": sha256(text.encode()),
            "clock": collection_clock(OBSERVED),
            "evidence_kind": kind,
        },
        evidence_kind=kind,
    )
    return shown(repo.stored)


HASHED = [
    {"title": "Same", "text": "Release"},
    {"title": " Same\u00a0", "text": "\tRelease\n\u2003"},
    {"title": "Same", "text": "Release", "quoted": "Quoted  text"},
    {"title": "Same", "text": "Release", "quoted": None},
    {"title": "Same", "text": "Release", "quoted": ""},
    {"title": "Только заголовок"},
    {"text": "a\x1cb\x85c\u200bd"},
    {"title": "\U0001f600", "text": "e\u0301"},
]


def cases():
    for index, row in enumerate(HASHED):
        yield HASHES, f"text-{index}", content_hash, ({"source_id": "S01", "external_id": "a", **row},)
    for index, row in enumerate(
        (
            {"external_id": "2001"},
            {"external_id": 2001, "title": "", "text": " "},
            {"external_id": "2001", "media": [{"url": "https://pbs.twimg.com/1", "w": 1.0}]},
            {"external_id": "пост", "text": "\u3000", "quoted": "\n"},
        )
    ):
        yield HASHES, f"empty-{index}", content_hash, ({"source_id": "S29", **row},)
    for name, source_id, parsed in parsed_rows():
        source = SOURCES[source_id]
        parsed = {key: value for key, value in parsed.items() if key != "_payload"}
        brief = {
            key: source[key]
            for key in ("source_id", "name", "source_class", "class", "author_organization", "feeds")
            if key in source
        }
        yield VIEWS, name, visible, (brief, parsed, columns(brief, parsed))
        if name in {"feed-S30-dated", "feed-S01-dated", "github-0-commits", "post-own"}:
            bare = {"source_id": source_id, "feeds": source["feeds"]}
            yield VIEWS, name + "-bare", visible, (bare, parsed, columns(bare, parsed))
    for kind in ("FETCHED_PAGE", "SEARCH_RESULT"):
        for title in ("Page", ""):
            yield VIEWS, f"web-{kind}-{title}", web_visible, (kind, title)
