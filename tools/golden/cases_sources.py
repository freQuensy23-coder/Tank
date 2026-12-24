import asyncio
import gzip
import json
import re
from collections import defaultdict
from types import SimpleNamespace
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit

import httpx
import yaml
from record import NOW, ROOT

from tank.agents.pipeline import github_repository, instrument_assets
from tank.agents.pipeline import priority as pipeline_priority
from tank.sources import SourceService, parsers, probe
from tank.sources.organization import resolve_author_organization
from tank.sources.policy import is_filtered_source
from tank.sources.read_report import rates
from tank.storage import MemoryRepository
from tank.util import iso

GOLDEN = "internal/sources/testdata/golden/"
BODIES = ROOT / "internal/sourceparse/testdata/bodies"
CONFIG = {
    name: yaml.safe_load((ROOT / "config" / f"{name}.yaml").read_text())
    for name in ("sources", "registry", "api_limits", "thresholds")
}
SOURCES = {source["source_id"]: source for source in CONFIG["sources"]["sources"]}
ACCOUNTS = {
    account["handle"].lower().lstrip("@"): account for account in CONFIG["registry"].get("x_accounts", [])
}
LONGEST_TEXT = 300
PUBLIC = (
    "quoted author author_role original_author_role monitored_author monitored_accounts author_organization subtype "
    "categories document_type pdf_url agencies announcement_type business_published_at "
    "business_published_at_precision business_published_at_reason source_updated_at source_updated_at_precision "
    "source_updated_at_reason state end end_precision end_reason scores scores_total tags evidence_kind"
).split()


def service(sources=None):
    config = CONFIG | ({"sources": {"sources": sources}} if sources is not None else {})
    settings = SimpleNamespace(
        load_config=config.__getitem__, config_version="c", code_version="v", data_dir=ROOT, replay=False
    )
    return SourceService(MemoryRepository(), settings, http=object())


def stored_meta(item):
    meta = {name: item[name] for name in PUBLIC if item.get(name) is not None}
    if item.get("published_prec_reason"):
        meta["published_reason"] = item["published_prec_reason"]
    if item.get("media"):
        meta["media"] = item["media"]
    if item.get("publisher_cms_identity") is not None:
        meta["cms"] = item["publisher_cms_identity"]
    if repository := item["source_id"] == "S25" and github_repository(item):
        meta["repository"] = repository
    if assets := sorted("|".join(pair) for pair in instrument_assets(item)):
        meta["assets"] = assets
    return meta


async def item(source_id, index, row):
    source = SOURCES[source_id]
    prepared = dict(row, item_id="item", raw_ref="/dev/null/none", raw_sha256="x", observed_at=iso(NOW))
    prepared.setdefault("feed", source["feeds"][index]["url"])
    stored = await service().ingest(source, prepared)
    return {
        "external_id": stored["external_id"],
        "feed": stored["feed"],
        "url": stored.get("url"),
        "title": stored.get("title"),
        "body": stored.get("text", ""),
        "content_hash": stored["content_hash"],
        "published_at": stored.get("published_at"),
        "priority": 2 if stored["deferrable"] else 1,
        "filtered": stored["relevance"]["decision"] is None,
        "meta": stored_meta(stored),
    }


def organization(source, row):
    return resolve_author_organization(source, row, ACCOUNTS) or ""


def filtered(source_id, subtype, role):
    return is_filtered_source(source_id, subtype, role)


def priority(source_id, subtype, role, event_class):
    return pipeline_priority(
        {"source_id": source_id, "subtype": subtype, "author_role": role, "event_class": event_class}
    )


def with_query(url, name, value):
    parts = urlsplit(url)
    params = dict(parse_qsl(parts.query), **{name: value})
    return urlunsplit((parts.scheme, parts.netloc, parts.path, urlencode(params), parts.fragment))


def next_proposals(query, offset):
    query = re.sub(r"\bskip\s*:\s*\d+\s*,?", "", query)
    return re.sub(r"proposals\s*\(", f"proposals(skip: {offset}, ", query, count=1)


async def pending_query(ids):
    asked = []
    feed = {"url": "https://hub.snapshot.org/graphql", "kind": "graphql", "method": "POST", "body": {"query": ""}}
    poller = service([{"source_id": "S24", "feeds": [feed]}]).poller

    async def fetch(feed, key, *, on_start=None):
        asked.append(feed["body"]["query"])
        return b'{"data": {"proposals": []}}', {"payload_sha256": "x"}

    poller.service.fetch = fetch
    empty = {"payload_sha256": "x", "fetched_at": iso(NOW), "pending_proposals": ids}
    source = poller.service.sources["S24"]
    await poller._json_history(source, feed, "S24:0", b'{"data": {"proposals": []}}', empty)
    return asked[0]


def sent(source_id, index):
    feed = SOURCES[source_id]["feeds"][index]
    post = feed.get("method", "GET").upper() == "POST"
    request = httpx.Request(
        feed.get("method", "GET"),
        feed["url"],
        json=feed.get("body") if post else None,
        data=feed.get("form") if post else None,
    )
    return [
        request.method,
        request.url.raw_path.decode(),
        request.headers.get("content-type", ""),
        request.read(),
    ]


def path_on_the_wire(url):
    return httpx.Request("GET", url).url.raw_path.decode()


def report(feeds, source_ids):
    end = {"taken_at": iso(NOW), "feeds": {}}
    for key, ok, failed, error in feeds:
        end["feeds"][key] = {
            "reads": {"ok": ok, "failed": failed},
            "detail_reads": {"ok": 0, "failed": 0},
            "status": "HEALTHY" if error is None else "DEGRADED",
            "error": error,
        }
    return rates(end, None, source_ids)


async def probed(feeds, status, body):
    async def answer(request):
        return httpx.Response(status, content=body, headers={"content-type": "text/plain"})

    async def no_wait(delay):
        return None

    async with httpx.AsyncClient(transport=httpx.MockTransport(answer)) as http:
        checked = service(feeds)
        checked.http = http
        probe.asyncio = SimpleNamespace(
            Semaphore=asyncio.Semaphore, Lock=asyncio.Lock, gather=asyncio.gather, sleep=no_wait
        )
        try:
            return await probe.probe_feeds(checked)
        finally:
            probe.asyncio = asyncio


def saved(name):
    return gzip.decompress((BODIES / name).read_bytes())


def rows_of(source_id, index, payload):
    feed = SOURCES[source_id]["feeds"][index]
    if feed["kind"] in {"rss", "atom"}:
        return parsers.feeds(payload, source_id, feed)
    if feed["kind"] == "html":
        return parsers.article_links(payload, feed)
    if feed["kind"] == "instruments":
        return []
    return parsers.json_items(payload, source_id)


def real_rows():
    for path in sorted(BODIES.glob("S*.gz")):
        source_id, index = path.stem.split("_")
        found = rows_of(source_id, int(index), saved(path.name))
        for number, row in enumerate(found[:2]):
            text = row.get("text") or "Release body"
            yield f"{path.stem} {number}", source_id, int(index), dict(row, text=text[:LONGEST_TEXT])


def made_rows():
    post = {
        "external_id": "10",
        "title": "",
        "text": "Mainnet is live",
        "url": "https://x.com/a/status/10",
        "published_at": "2026-12-23T10:00:00Z",
        "published_at_precision": "EXACT",
    }
    roles = defaultdict(list)
    for name, account in ACCOUNTS.items():
        roles[account.get("role")].append(name)
    for role, names in sorted(roles.items(), key=lambda pair: str(pair[0])):
        name = names[0]
        yield f"post {role}", "S29", 0, dict(post, author=name.upper(), monitored_author=name.upper())
        yield f"quoted {role}", "S29", 0, dict(post, author=name, monitored_author=name, quoted="Earlier  post")
        yield f"repost {role}", "S29", 0, dict(post, author=name, reposted_by=names[-1])
    yield "stranger", "S29", 0, dict(post, author="nobody_at_all", monitored_author="nobody_at_all")
    yield "empty post", "S29", 0, dict(post, text="", author="nobody_at_all", media=[{"url": "https://e.org/a.png"}])
    yield "empty post without media", "S29", 0, dict(post, text="", author="nobody_at_all")
    plain = {"external_id": "a", "title": "Title", "text": "Body  text", "url": "https://e.org/a"}
    for precision in ["EXACT", "SECOND", "DAY", "HOUR", "BUCKET(1d)", "BUCKET(1h)", "UNVERIFIED", None]:
        row = dict(plain, published_at="2026-12-20T00:00:00Z", published_at_precision=precision)
        yield f"precision {precision}", "S30", 0, row
        reason = dict(row, published_prec_reason="TIMEZONE_UNKNOWN")
        yield f"precision {precision} with a reason", "S30", 0, reason
    yield "no date", "S30", 0, plain
    yield "no date with a reason", "S30", 0, dict(plain, published_prec_reason="UNVERIFIED_SEMANTICS")
    yield "a missing date with a reason", "S05", 0, dict(plain, published_at_missing_reason="UNVERIFIED_SEMANTICS")
    yield "an author", "S30", 0, dict(plain, author="Jane Doe")
    yield "an organization", "S07", 0, dict(plain, author_organization="Own")
    yield "a number as identity", "S30", 0, dict(plain, external_id=77)
    for name, identity in {"true": True, "none": None, "blank": " ", "fraction": 1.5, "list": ["a"]}.items():
        yield f"identity {name}", "S30", 0, dict(plain, external_id=identity)
    yield "no content", "S30", 0, dict(plain, title=" ", text="\u3000\n")
    yield "only quoted", "S30", 0, dict(plain, title="", text="", quoted="Quoted")
    change = {"before": None, "after": {"venue": "Kraken", "base": "STRASSE", "symbol": "STRASSE-USD"}}
    many = {"changes": [change, {"before": {"venue": "OKX", "base": None, "symbol": "X-Y"}, "after": None}]}
    for name, body in {"one": change, "many": many}.items():
        row = dict(plain, text=json.dumps(body, sort_keys=True), published_at=None, change="ADDED")
        yield f"{name} instrument change", "S14", 3, row


def organizations():
    register = SOURCES["S03"]
    github = SOURCES["S25"]
    document = {
        "url": "https://www.federalregister.gov/documents/1",
        "feed": register["feeds"][0]["url"],
        "agencies": [{"name": "Treasury"}, {"raw_name": "treasury "}, {"name": "", "raw_name": "SEC"}],
    }
    yield "agencies", register, document
    for name, change in {
        "agencies as text": {"agencies": ["SEC"]},
        "an agency without a name": {"agencies": [{"name": " "}]},
        "an agency with a number": {"agencies": [{"name": 5}]},
        "no agencies": {"agencies": []},
        "agencies as a map": {"agencies": {"name": "SEC"}},
        "another page": {"url": "https://example.org/documents/1"},
        "a page over http": {"url": "http://www.federalregister.gov/documents/1"},
        "another feed": {"feed": "https://example.org"},
        "no page": {"url": None},
    }.items():
        yield name, register, dict(document, **change)
    release = {"url": "https://github.com/uniswap/V4-Core/releases/tag/v1", "feed": github["feeds"][0]["url"]}
    yield "a release", github, release
    for name, url in {
        "a release of another repository": "https://github.com/Uniswap/v3-core/releases/tag/v1",
        "a short page": "https://github.com/Uniswap/v4-core",
        "a page with a parameter": "https://github.com/Uniswap/v4-core/releases;x=1",
        "a page on another host": "https://gist.github.com/Uniswap/v4-core/releases",
    }.items():
        yield name, github, dict(release, url=url)
    for name, change in {
        "a feed with a query": {"url": "https://github.com/a/b/releases.atom?x=1"},
        "a feed with a fragment": {"url": "https://github.com/a/b/releases.atom#x"},
        "tags": {"url": "https://github.com/a/b/tags.atom"},
        "another subtype": {"subtype": "tags"},
        "another kind": {"kind": "rss"},
        "commits": {"url": "https://github.com/a/b/commits/main.atom", "subtype": "commits"},
        "a configured feed": {"author_organization": "Configured"},
    }.items():
        feed = {"url": "https://github.com/a/b/releases.atom", "kind": "atom", "subtype": "releases"} | change
        page = {"url": "https://github.com/A/B/commit/1", "feed": feed["url"]}
        yield name, {"source_id": "S25", "feeds": [feed]}, page
    twice = {"source_id": "S01", "author_organization": "SEC", "feeds": [{"url": "u"}, {"url": "u"}]}
    yield "two equal feeds", twice, {"feed": "u"}
    yield "a source", dict(twice, feeds=[{"url": "u"}]), {"feed": "u"}
    yield "a source without this feed", twice, {"feed": "v"}
    yield "an item", twice, {"feed": "u", "author_organization": "Own"}
    for name in ["bitcoincoreorg", "@Ethereum", "nobody_at_all"]:
        yield f"account {name}", SOURCES["S29"], {"author": "x", "monitored_author": name}
        yield f"reposted by {name}", SOURCES["S29"], {"author": "x", "reposted_by": name}
        yield f"author {name}", SOURCES["S29"], {"author": name}


def cases():
    for source_id in [f"S{number:02d}" for number in range(1, 36)] + ["WEB", ""]:
        for subtype in [None, "commits", "releases"] if source_id in {"S25", "S29", "S30"} else [None]:
            for role in [None, "ORGANIZATION", "OTHER", "PERSON"] if source_id in {"S25", "S29"} else [None]:
                args = [source_id, subtype, role]
                yield GOLDEN + "policy.jsonl.gz", f"filtered {args}", filtered, args
                for event_class in [None, "LOW", "MATERIAL", "MAJOR", "STRUCTURAL_SHOCK"]:
                    given = [*args, event_class]
                    yield GOLDEN + "policy.jsonl.gz", f"priority {given}", priority, given
    for name, source, row in organizations():
        yield GOLDEN + "policy.jsonl.gz", f"organization {name}", organization, [source, row]
    for name, source_id, index, row in [*real_rows(), *made_rows()]:
        yield GOLDEN + "items.jsonl.gz", name, item, [source_id, index, row]

    requests = GOLDEN + "requests.jsonl.gz"
    for source in SOURCES.values():
        for index, feed in enumerate(source["feeds"]):
            if source["source_id"] != "S29":
                yield requests, f"sent {source['source_id']}:{index}", sent, [source["source_id"], index]
    for number, url in enumerate(
        [
            "https://e.org/a b?c=d e",
            "https://e.org/статья/1?q=новость",
            'https://e.org/a?q="x"<y>',
            "https://e.org/a%20b?q=%7E",
            "https://e.org/x?a[]=1&b|c",
            "https://e.org/x#part",
            "https://e.org",
            "https://e.org?x=1",
        ]
    ):
        yield requests, f"wire {number}", path_on_the_wire, [url]
    pages = [
        "https://api.bybit.com/v5/market/instruments-info?category=spot&limit=1000",
        "https://e.org/p?a=1&a=2&b=&c&d=%D0%B0+b&cursor=old&e=~%zz#f",
        "https://e.org/p",
    ]
    for number, url in enumerate(pages):
        for value in ["first%3D+&", "плюс", "2"]:
            yield requests, f"query {number} {value}", with_query, [url, "cursor", value]
    snapshot = SOURCES["S24"]["feeds"][0]["body"]["query"]
    for number, query in enumerate(
        [snapshot, "query { proposals (skip : 20, first: 2) { id } }", "query{proposals(first:2,skip:4){id}}", "{x}"]
    ):
        yield requests, f"proposals {number}", next_proposals, [query, 40]
    for ids in [["0xa", "0xb"], ['quote"', "ключ"]]:
        yield requests, f"pending {ids}", pending_query, [ids]

    commands = GOLDEN + "commands.jsonl.gz"
    yield commands, "no reads", report, [[], ["S30"]]
    feeds = [["S30:0", 49, 1, None], ["S31:0", 0, 3, "down"], ["S31:1", 5, 1, "late"], ["S05:0", 50, 0, None]]
    yield commands, "reads", report, [feeds, ["S30", "S31", "S05"]]
    yield commands, "good reads", report, [[["S05:0", 50, 0, None], ["S05:1", 151, 1, None]], ["S05"]]
    rss = saved("S05_0.gz")
    listed = [
        {"source_id": "S05", "feeds": [{"url": "https://e.org/rss", "kind": "rss"}]},
        {"source_id": "S29", "feeds": [{"url": "https://e.org/x", "kind": "x"}]},
    ]
    broken = b"<rss version='2.0'><channel><item><title>No identity</title></item></channel></rss>"
    empty = b"<rss version='2.0'><channel><title>x</title></channel></rss>"
    for name, status, body in [
        ("good", 200, rss),
        ("refused", 403, b"Forbidden"),
        ("not a feed", 200, b"<html></html>"),
        ("broken entry", 200, broken),
        ("empty", 200, empty),
    ]:
        yield commands, f"probe {name}", probed, [listed, status, body]
    instruments = [
        {
            "source_id": "S14",
            "feeds": [{"url": "https://e.org/i", "kind": "instruments", "venue": "coinbase", "market_type": "SPOT"}],
        }
    ]
    yield commands, "probe no instruments", probed, [instruments, 200, b"[]"]
