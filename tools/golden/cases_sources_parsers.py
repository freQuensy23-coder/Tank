import copy
import gzip
import json
import re
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import urljoin, urlsplit, urlunsplit

import cases_sources_parsers_errors
import cases_sources_parsers_x
import yaml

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

INSTANTS = [
    None,
    True,
    False,
    0,
    1,
    -1,
    1697457600,
    1697457600000,
    1697457600.5,
    1697457600123456,
    99999999999,
    100000000000,
    1e30,
    "",
    " ",
    "0",
    "1697457600",
    "1697457600.25",
    "1697457600000",
    "-1697457600",
    "99999999999999999999",
    "٢٠٢٦-١٠-١٦",
    "2026-10-16",
    "2026-13-16",
    "2026-10-16\n",
    " 2026-10-16",
    "20261016",
    "2026-W42-5",
    "2026-W42",
    "2026-290",
    "2026-10-16T12:00:00Z",
    "2026-10-16t12:00:00z",
    "2026-10-16 12:00:00+00:00",
    "2026-10-16T12:00:00",
    "2026-10-16T12:00",
    "2026-10-16T12",
    "2026-10-16T12Z",
    "2026-10-16T12:00:00.1Z",
    "2026-10-16T12:00:00.123456789Z",
    "2026-10-16T12:00:00,5+02:00",
    "2026-10-16T12:00:00+0530",
    "2026-10-16T12:00:00-05",
    "2026-10-16T24:00:00Z",
    "2026-10-16T24:00:01Z",
    "2026-10-16T12:60:00Z",
    "2026-10-16T12:00:60Z",
    "2026-10-16T12:00:00+24:00",
    "2026-10-16T12:00:00+23:59:59.5",
    "20261016T120000Z",
    "2026-02-29T00:00:00Z",
    "2024-02-29T00:00:00Z",
    "0001-01-01T00:00:00+05:00",
    "9999-12-31T23:59:59-05:00",
    "0000-01-01",
    "Fri, 16 Oct 2026 12:00:00 GMT",
    "Fri, 16 Oct 2026 12:00:00 +0000",
    "Fri, 16 Oct 2026 12:00:00 -0000",
    "Fri, 16 Oct 2026 12:00:00",
    "Fri, 16 Oct 2026 12:00:00 EST",
    "Fri, 16 Oct 2026 12:00:00 EDT",
    "Fri, 16 Oct 2026 12:00:00 PDT",
    "Fri, 16 Oct 2026 12:00:00 CET",
    "Fri, 16 Oct 2026 12:00:00 Z",
    "Fri, 16 Oct 2026 12:00:00 UT",
    "Fri, 16 Oct 2026 12:00:00 +0530",
    "Fri, 16 Oct 2026 12:00:00 +05:30",
    "Fri, 16 Oct 2026 12:00:00 -2400",
    "Fri, 16 Oct 2026 12:00:00 +9999",
    "Fri, 16 Oct 2026 12:00:00 (comment) GMT",
    "Fri, 16 Oct 2026 12:00 GMT",
    "Fri, 16 Oct 2026 12 GMT",
    "Fri, 16 Oct 2026 12.30.15 GMT",
    "Fri, 16 Oct 2026 25:00:00 GMT",
    "Fri, 32 Oct 2026 12:00:00 GMT",
    "Fri, 16 Oct 26 12:00:00 GMT",
    "Fri, 16 Oct 99 12:00:00 GMT",
    "16 Oct 2026 12:00:00 GMT",
    "16 October 2026 12:00:00 GMT",
    "Oct 16 2026 12:00:00 GMT",
    "Oct 16, 2026 12:00:00 GMT",
    "Fri Oct 16 12:00:00 2026",
    "Fri Oct 16 12:00:00 GMT 2026",
    "Fri, 16-Oct-2026 12:00:00 GMT",
    "Friday, 16-Oct-26 12:00:00 GMT",
    "2026 Oct 16 12:00:00 GMT",
    "Fri,16 Oct 2026 12:00:00 GMT",
    "Tue, 01 Jul 2025 00:00:00 +0000 ",
    "October 16, 2026",
    "Oct 16, 2026",
    "2026/10/16",
    "16.10.2026",
    "yesterday",
    "None",
    "Fri",
    ",",
    "Fri, , 2026",
    "12:00:00",
]
URLS = [
    "https://example.org/a/b?x=1#f",
    "HTTPS://User:pw@Example.ORG:8443/a/../b/./c;p?q=1&r=2#top",
    "//cdn.example.org/x",
    "/rooted/path/",
    "relative/path",
    "../up/one",
    "../../../too/far",
    "./here",
    "?only=query",
    "#only-fragment",
    "",
    ".",
    "..",
    "mailto:press@example.org",
    "javascript:void(0)",
    "data:text/plain,hello",
    "http:relative",
    "https:/one-slash",
    "https:///no-host",
    "https://[::1]:80/six",
    "https://[::1/broken",
    "https://[v1.fe80::a]/future",
    "https://[nope]/x",
    "https://exa\nmple.org/tab\there",
    "  https://example.org/spaced  ",
    "https://example.org",
    "https://example.org?x",
    "https://example.org/новости/ё",
    "https://пример.рф/",
    "https://example.org/%7Ea/%2e%2e/b",
    "https://example.org/a//b///c",
    "https://℀.example/",
    "1https://example.org",
    "a:b:c",
    "https://user@www.Example.org./x/",
]
FILINGS = [
    ("Bitwise Bitcoin ETF", ""),
    ("Some Trust", "holds digital  assets"),
    ("Some Trust", "holds digital\u00a0asset"),
    ("Some Trust", "holds digitalassets"),
    ("Some Trust", "holds real estate"),
    ("Trustworthy crypto", ""),
    ("A trust of cryptocurrencies", ""),
    ("A trust of cryptoassetz", ""),
    ("Near Intelligence", ""),
    ("NEAR Protocol treasury", ""),
    ("near-protocol", "near  protocol"),
    ("Lighter LIT", ""),
    ("Lighter than air", "literature"),
    ("Plasma center", "XPL token"),
    ("Uniswap Labs", ""),
    ("UNI", ""),
    ("university", ""),
    ("a_uni_b", ""),
    ("éuni", ""),
    ("(uni)", ""),
    ("COW", ""),
    ("World ID", ""),
    ("worldid", ""),
    ("ETHENA ena", ""),
    ("Quant Network", ""),
    ("Straße Coin", ""),
    ("STRASSE COIN", ""),
    ("the tokens of an ETF", ""),
    ("the tokens of an etfs", ""),
    ("SEC charges the Commission", ""),
    ("Universal Navigation Inc", 'the word "swap"'),
    ("UL only in titles", ""),
    ("circle (usdc)", ""),
    ("circle (usdc)s", ""),
    ("c++ labs.", ""),
    ("ac++ labs.", "c++ labsy"),
    ("", ""),
]
REGISTRY = {
    "tokens": [
        {"name": "Uniswap", "symbol": "UNI"},
        {"name": "Ethena", "symbol": "ENA"},
        {"name": "NEAR", "symbol": "NEAR"},
        {"name": "Straße Coin"},
    ],
    "entities": [
        {"names": ["SEC", "Securities and Exchange Commission"], "kind": "REGULATOR", "aliases": ["the Commission"]},
        {"names": ["Uniswap Labs"], "aliases": ["Universal Navigation", 'the word "swap"', "UL only in titles"]},
        {"names": [], "name": "Circle (USDC)", "kind": "ISSUER"},
        {"aliases": ["C++ Labs."]},
    ],
}
ROWS = [
    {"title": "Release", "text": "New  protocol\n deployed", "external_id": "a"},
    {"title": "Release", "text": "New protocol deployed", "quoted": "@a quoted", "external_id": "a"},
    {"title": "Release", "quoted": None, "external_id": "a"},
    {"title": " ", "text": "\u00a0\u2003", "external_id": "a"},
    {"title": "", "text": "", "external_id": 42, "media": [{"url": "https://example.org/ё.jpg", "w": 1.5}]},
    {"external_id": "a|b"},
    {"title": "Новость 新闻", "text": "\x1c\x85x", "external_id": "a"},
]
PUBLICATIONS = [
    (("https://www.example.org/a/", None), ("https://example.org/a?utm=1#x", None)),
    (("https://example.org/a", "2026-10-16T12:00:00Z"), ("https://example.org/b", "2026-10-17T12:00:00Z")),
    (
        ("https://example.org/a", "2026-10-16T12:00:00Z"),
        ("https://example.org/b", "2026-10-17T12:00:00.000001Z"),
    ),
    (("https://example.org/a", None), ("https://example.org/b", "2026-10-17T12:00:01Z")),
    ((None, "2026-10-16T12:00:00Z"), (None, "2026-10-26T12:00:00Z")),
    (("/no-host", "2026-10-16T12:00:00Z"), ("/no-host", "2026-10-26T12:00:00Z")),
    (("https://EXAMPLE.org:8443/a", "2026-10-16T12:00:00Z"), ("http://example.org/a", "2026-10-26T12:00:00Z")),
    (
        ("https://www.www.example.org/a", "2026-10-16T12:00:00Z"),
        ("http://www.example.org/a", "2026-10-26T12:00:00Z"),
    ),
    (("https://example.org/A", "2026-10-16T12:00:00Z"), ("https://example.org/a", "2026-10-26T12:00:00Z")),
]
BODIES_OF_BINANCE = [
    None,
    0,
    True,
    "",
    "plain <b>text</b>",
    "[1, 2]",
    "null",
    '"quoted"',
    "{broken",
    {"text": "a", "child": {"text": "b"}, "children": [{"text": "c"}]},
    {"text": None, "children": [{"text": "<p>x</p>"}, {"text": ""}, "raw", ["nested", {"text": "y"}]]},
    {"children": '{"text": "in text"}'},
]

ATOM = (
    '<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/base/">'
    "<title>F</title>{}</feed>"
)
RSS = '<?xml version="1.0"?><rss version="2.0"><channel><title>F</title>{}</channel></rss>'
FEEDS = {
    "empty channel": RSS.format(""),
    "no identity": RSS.format("<item><title>Only a title</title><description>x &lt;b&gt;y</description></item>"),
    "numeric and spaced guid": RSS.format("<item><guid> 42 </guid><title/></item><item><guid/></item>"),
    "guid is a permalink": RSS.format(
        '<item><guid isPermaLink="true">https://e.org/p</guid><title>A &amp; B</title></item>'
        '<item><guid isPermaLink="false">id-1</guid><link>https://e.org/l</link></item>'
    ),
    "dates": RSS.format(
        "".join(
            f"<item><guid>{n}</guid><pubDate>{value}</pubDate></item>"
            for n, value in enumerate(["Fri, 16 Oct 2026 12:00:00 GMT", "2026-10-16", "soon", "", "1697457600"])
        )
    ),
    "categories": RSS.format(
        '<item><guid>1</guid><category>One, two</category><category domain="d">Two</category><category/></item>'
    ),
    "unclosed": '<rss version="2.0"><channel><item><guid>1</guid><title>A</title></item><item><guid>2',
    "bad entity": RSS.format("<item><guid>1</guid><title>A &nbsp; B &unknown; C</title></item>"),
    "bare ampersand": RSS.format("<item><guid>1</guid><title>AT&T</title><link>https://e.org/?a=1&b=2</link></item>"),
    "not a feed": "<html><body>Access denied</body></html>",
    "text": "Too many requests",
    "json": '{"error": 1}',
    "atom": ATOM.format(
        '<entry><id>tag:1</id><link rel="alternate" href="a/b"/><title type="html">T &lt;i&gt;t&lt;/i&gt;</title>'
        "<updated>2026-10-16T12:00:00Z</updated><published>2026-10-15T12:00:00+02:00</published>"
        '<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>One</p><script>x</script>'
        '<a href="rel">two</a></div></content><category term="news"/></entry>'
    ),
    "atom without published": ATOM.format(
        '<entry><id>2</id><link href="https://e.org/2"/><updated>2026-10-16T12:00:00Z</updated>'
        "<summary>S</summary></entry>"
    ),
    "content and description": RSS.replace(
        "<rss ", '<rss xmlns:content="http://purl.org/rss/1.0/modules/content/" '
    ).format(
        "<item><guid>1</guid><description>short</description>"
        "<content:encoded><![CDATA[<p>long</p><style>a{b}</style>]]></content:encoded></item>"
    ),
    "wrong encoding": RSS.replace('"1.0"?', '"1.0" encoding="iso-8859-1"?').format(
        "<item><guid>1</guid><title>Café ё</title></item>"
    ),
    "rdf": '<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/">'
    '<item rdf:about="https://e.org/1"><title>R</title><link>https://e.org/1</link></item></rdf:RDF>',
}
FEED = {"url": "https://example.org/feed.xml"}

GRAPH = '{"@graph": [{"@type": ["Thing", "NewsArticle"], "headline": "A &amp; b", "datePublished": "2026-10-16"}]}'
PAGES = {
    "no title": "<p>Text only</p>",
    "empty": "",
    "article beats main": "<main>main</main><article>article <nav>n</nav></article>",
    "main": "<body>out<main>in</main></body>",
    "two times": '<article><time datetime="2026-10-16">a</time><time datetime="2026-10-17">b</time></article>',
    "time without value": "<article><time datetime>a</time></article>",
    "designated time": '<article><time datetime="2026-10-16T01:00:00Z">a</time></article>'
    '<time itemprop="datePublished" datetime="2026-10-17T01:00:00Z">b</time>',
    "two designated": '<time itemprop="datePublished" datetime="2026-10-17T01:00:00Z">b</time>'
    '<time itemprop="datePublished" datetime="2026-10-18T01:00:00Z">b</time>',
    "meta": '<meta property="article:published_time" content="2026-10-17T01:00:00Z"><article>x</article>',
    "meta without content": '<meta itemprop="datePublished"><article><time datetime="2026-10-17">x</time></article>',
    "local time meta": '<meta itemprop="datePublished" content="2026-10-17T01:00:00"><article>x</article>',
    "graph": f'<h1>A &amp; B</h1><script type="application/ld+json">{GRAPH}</script>',
    "broken ld": '<h1>A</h1><script type="application/ld+json">{</script><article>x</article>',
    "ld type is a number": '<script type="application/ld+json">{"@type": 5}</script>x',
    "ld type is an object": '<script type="application/ld+json">{"@type": {"Article": 1}, "datePublished": 1}</script>x',
    "ld list": '<script type="application/ld+json">[{"@type": "Article", "datePublished": 1697457600}]</script>x',
    "ld headline null": '<h1></h1><script type="application/ld+json">'
    '{"@type": "Article", "headline": null, "datePublished": "2026-10-16T01:00:00Z"}</script>x',
    "ld disagree": '<h1>T</h1><script type="application/ld+json">[{"@type": "Article", "headline": "t",'
    '"datePublished": "2026-10-16"}, {"@type": "Article", "headline": "u", "datePublished": "2026-10-17"}]</script>',
    "ld ambiguous": '<script type="application/ld+json">[{"@type": "Article", "datePublished": "2026-10-16"},'
    '{"@type": "Article", "datePublished": "2026-10-17"}]</script>x',
}
SCRIPT = '<script id="__NEXT_DATA__" type="application/json">{}</script>'
ROBINHOOD = {
    "broken json": SCRIPT.format("{"),
    "list": SCRIPT.format("[]"),
    "null props": SCRIPT.format('{"props": null}'),
    "null article": SCRIPT.format('{"props": {"pageProps": {"article": null}}}'),
    "text content": SCRIPT.format('{"props": {"pageProps": {"article": {"fields": {"content": "x"}}}}}'),
    "rich": SCRIPT.format(
        '{"props": {"pageProps": {"article": {"fields": {"title": "T <b>x</b>", "content": {"nodeType":'
        '"document", "content": [{"nodeType": "paragraph", "content": [{"nodeType": "text", "value": "a"},'
        '{"nodeType": "hyperlink", "content": [{"nodeType": "text", "value": "b"}]}]},'
        '{"nodeType": "text", "value": " "}, {"nodeType": "text", "value": "c"}, 5]}}}}}}'
    ),
}
SHAPED = ("S01", "S07", "S08", "S13", "S15", "S18", "S22", "S28")

BROKEN_JSON = ["", "null", "[]", "{}", "5", '"x"', "{", '{"data": null}', '{"data": []}', '{"data": {}}']
JSON_SOURCES = ("S03", "S09", "S10", "S11", "S19", "S24")
ENTRIES = {
    "S03": (
        '{"results": [%s]}',
        '{"document_number": "1", "title": "T", "html_url": "u", "abstract": null, "publication_date": "2026-10-16"}',
        ("document_number", "title", "html_url", "publication_date", "abstract"),
    ),
    "S09": (
        '{"data": {"articles": [%s], "catalogs": [{"articles": []}, {}]}}',
        '{"code": "c1", "title": "T", "releaseDate": 1697457600000, "body": "<p>b</p>"}',
        ("code", "title", "releaseDate", "body"),
    ),
    "S10": (
        '{"code": "0", "data": [{"details": [%s]}, {"title": "flat", "url": "f", "pTime": "5"}]}',
        '{"title": "T", "url": "u", "pTime": "1697457600000", "businessPTime": "1697457600000", "annType": "a"}',
        ("title", "url", "pTime", "businessPTime"),
    ),
    "S11": (
        '{"retCode": 0, "result": {"list": [%s]}}',
        '{"title": "T", "url": "u", "description": "d", "dateTimestamp": 1697457600000, "tags": ["Spot"]}',
        ("title", "url", "description", "dateTimestamp"),
    ),
    "S19": (
        '{"results": {"response": {"hits": {"hits": [{"_source": %s}, {"source": 1}, []]}}}}',
        '{"title": "T", "url": "u", "contentString": "null a null b nullx", "referenceDate": "2026-10-16"}',
        ("title", "url", "contentString", "referenceDate"),
    ),
    "S24": (
        '{"data": {"proposals": [%s]}}',
        '{"id": "0x1", "state": "active", "title": "T", "body": "B", "scores": [1, 2.50, 1e22, 1e-7],'
        '"scores_total": 3.5, "space": {"id": "s.eth"}, "created": 1697457600, "start": 1, "end": 1797457600}',
        ("id", "state", "title", "body", "scores", "scores_total", "space", "created", "start", "end"),
    ),
}
REFUSALS = {
    "S09": ['{"success": false}', '{"success": 0, "data": {}}', '{"success": true, "data": {"catalogs": null}}'],
    "S10": ['{"code": "50011", "msg": "limit"}', '{"code": 0, "data": []}', '{"code": null}', '{"data": [5]}'],
    "S11": ['{"retCode": 10006}', '{"retCode": "0"}', '{"retCode": 0.0, "result": {"list": {}}}'],
    "S24": ['{"errors": [{"message": "It\'s \\"bad\\" ё\\n", "n": 1.0, "ok": true, "x": null}]}', '{"errors": []}'],
}
VENUES = {
    "binance": ('{"symbols": [%s]}', '{"symbol": "AB", "baseAsset": "A", "contractType": "PERPETUAL"}'),
    "coinbase": (
        "[%s]",
        '{"id": "A-B", "base_currency": "A", "quote_currency": "B", "status": "online",'
        '"trading_disabled": true, "post_only": false, "auction_mode": null, "other": 1}',
    ),
    "kraken": ('{"error": [], "result": {"AB": %s}}', '{"base": "A", "quote": "B", "status": "online"}'),
    "okx": (
        '{"code": "0", "data": [%s]}',
        '{"instId": "A-B", "baseCcy": "", "quoteCcy": "B", "state": "live", "ctType": "linear"}',
    ),
    "bybit": (
        '{"retCode": 0, "result": {"list": [%s]}}',
        '{"symbol": "AB", "baseCoin": "A", "quoteCoin": "B", "status": "Trading", "contractType": ""}',
    ),
    "hyperliquid": ('{"universe": [%s, {"name": "OLD", "isDelisted": true}]}', '{"name": "A", "szDecimals": 1}'),
    "other": ("%s", "{}"),
}
VENUE_REFUSALS = {
    "kraken": ['{"error": ["EGeneral:Too many requests"]}', '{"result": []}', '{"result": {"A": 5}}'],
    "okx": ['{"code": "50011", "data": [], "n": 1.50}'],
    "bybit": ['{"retCode": 10006, "retMsg": "it\'s"}'],
}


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
    for number, url in enumerate(URLS):
        yield path, f"split {number}", split_url, [url]
        for place, base in enumerate(["https://Example.org/a/b/c?q#f", "http://example.org", ""]):
            yield path, f"join {place} {number}", join_url, [base, url]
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
            anonymous = {"body": name, "replace": [["guid", "gone"], ["<id>", "<gone>"], ["</id>", "</gone>"]]}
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
        for name, payload in numbered([entry, "{}", "5", "null", '"text"', '{"symbol": "S", "id": "I", "name": "N", "instId": "O"}']):
            yield path, f"{venue} {name}", instruments, [envelope % payload, feed]
        for name, payload in numbered([*BROKEN_JSON, *VENUE_REFUSALS.get(venue, [])]):
            yield path, f"{venue} broken {name}", instruments, [payload, feed]
    yield path, "no venue", instruments, ["{}", {}]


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
    yield from cases_sources_parsers_x.cases()
    yield from cases_sources_parsers_errors.cases()
