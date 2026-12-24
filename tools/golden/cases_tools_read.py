import json
import subprocess
import sys
import tempfile
import types
from pathlib import Path

import httpx
import zstandard
from cases_tools_read_views import view_cases

from tank.agents.context import ModelContext, clean_value
from tank.event_tools import EventToolService
from tank.settings import Settings
from tank.storage import MemoryRepository
from tank.util import canonical_json

ROOT = Path(__file__).resolve().parents[2]
FIRECRAWL_COMMIT = "4128e1a17b33f924a47d5cd70655152558e93ebe"
ANSWERS = "internal/websearch/testdata/golden/answers.jsonl.gz"
CHECKS = "internal/webpage/testdata/golden/checks.jsonl.gz"
RESULTS = "internal/eventtools/web/testdata/golden/results.jsonl.gz"
TEXTS = "internal/webpage/testdata/golden/texts.jsonl.gz"


def firecrawl(name):
    source = subprocess.run(
        ["git", "show", f"{FIRECRAWL_COMMIT}:src/tank/{name}.py"],
        cwd=ROOT,
        capture_output=True,
        text=True,
        check=True,
    ).stdout
    module = types.ModuleType("tank." + name)
    exec(compile(source, f"firecrawl/{name}.py", "exec"), module.__dict__)
    return module


SEARCH = firecrawl("search")
WEB = firecrawl("event_tools")


def failure(error):
    return {"code": error.code, "text": str(error), "retry": error.retryable, "category": error.category}


def search_answer(status, body):
    if error := SEARCH._status_error(status):
        return failure(error)
    try:
        page = SEARCH._parse(httpx.Response(status, content=body))
    except SEARCH.SearchError as error:
        return failure(error)
    return {"results": page.results, "credits": page.credits_used}


def search_cases():
    for status in (
        200,
        201,
        204,
        302,
        400,
        401,
        402,
        403,
        404,
        408,
        409,
        418,
        429,
        499,
        500,
        502,
        503,
        504,
        599,
    ):
        yield ANSWERS, f"status-{status}", search_answer, (status, b"{}")
    row = {"title": "T", "url": " https://example.test/a ", "description": "D"}
    documents = {
        "one": {"success": True, "data": {"web": [row]}, "creditsUsed": 2},
        "unicode": {
            "success": True,
            "data": {"web": [{**row, "title": "\u20ac \U0001f600"}]},
            "creditsUsed": 0,
        },
        "many": {
            "success": True,
            "data": {"web": [{**row, "url": "" if n % 3 == 0 else f"https://e.test/{n}"} for n in range(20)]},
            "creditsUsed": True,
        },
        "bad-after-ten": {"success": True, "data": {"web": [row] * 11 + ["x"]}},
        "types": {
            "success": True,
            "data": {
                "web": [
                    {"title": 5, "url": 7, "description": ["a", 1.5]},
                    {"title": None, "url": True, "description": {}},
                    {"title": 0, "url": 0, "description": False},
                    {"title": {"a": None}, "url": "\u00a0", "description": "x"},
                    {"url": "\u2003https://e.test/\u2003"},
                    {},
                ]
            },
            "creditsUsed": 2.0,
        },
        "credits-text": {"success": True, "data": {"web": [row]}, "creditsUsed": "2"},
        "credits-null": {"success": True, "data": {"web": [row]}, "creditsUsed": None},
        "credits-negative": {"success": True, "data": {"web": [row]}, "creditsUsed": -1},
        "no-web": {"success": True, "data": {}},
        "null-web": {"success": True, "data": {"web": None}},
        "false-web": {"success": True, "data": {"web": False}},
        "empty-text-web": {"success": True, "data": {"web": ""}},
        "text-web": {"success": True, "data": {"web": "x"}},
        "object-web": {"success": True, "data": {"web": {"a": 1}}},
        "text-row": {"success": True, "data": {"web": ["row"]}},
        "list-data": {"success": True, "data": [row]},
        "null-data": {"success": True, "data": None},
        "failed": {"success": False, "data": {"web": [row]}},
        "success-one": {"success": 1, "data": {"web": [row]}},
        "success-text": {"success": "true", "data": {"web": [row]}},
        "no-success": {"data": {"web": [row]}},
        "list": [row],
        "number": 5,
    }
    for name, document in documents.items():
        yield ANSWERS, f"document-{name}", search_answer, (200, json.dumps(document).encode())
    for name, body in {
        "empty": b"",
        "html": b"<html>",
        "bom": b'\xef\xbb\xbf{"success": true, "data": {}}',
        "nan": b'{"success": true, "data": {}, "creditsUsed": NaN}',
        "broken-utf8": b'{"success": true, "data": {"web": [{"title": "\xff", "url": "u"}]}}',
        "trailing": b"{} x",
        "twice": b'{"success": false, "success": true, "data": {}, "data": {"web": []}}',
    }.items():
        yield ANSWERS, f"body-{name}", search_answer, (200, body)


def tools(**settings):
    options = Settings(config_dir=ROOT / "config", user_agent="Tank contact", **settings)
    return EventToolService(MemoryRepository(), options, None, None)


SECRET = "FAKE-secret/+ \u20ac"
SHORT = "FAKE123"
GUARDED = tools(etherscan_api_key=SECRET, foundry_api_key=SHORT, telegram_token="123:FAKE-telegram")


def evidence_url(url):
    GUARDED.validate_evidence_url(url)
    return True


def fetch_url(url):
    GUARDED.validate_fetch_url(url)
    return True


def evidence_bytes(data):
    GUARDED.validate_evidence_bytes(data)
    return True


def evidence_headers(url):
    return GUARDED.evidence_headers(url)


def redirect_address(base, location):
    try:
        return str(httpx.Request("GET", base).url.join(location))
    except httpx.InvalidURL:
        return "Invalid URL"


def page_text(body):
    from selectolax.parser import HTMLParser

    tree = HTMLParser(body.decode("utf-8", errors="replace"))
    for node in tree.css("script,style,noscript"):
        node.decompose()
    return tree.text(separator=" ", strip=True)


URLS = [
    "https://example.org/a",
    "http://example.org/a",
    "HTTPS://example.org",
    "ftp://example.org/a",
    "example.org/a",
    "//example.org/a",
    "",
    "https://user@example.org/",
    "https://user:pw@example.org/",
    "https://:pw@example.org/",
    "https://@example.org/",
    "https://:@example.org/",
    "https://example.org/user:pw@x",
    "https://example.org/?apikey=1",
    "https://example.org/?a=1&API_KEY=",
    "https://example.org/?access_token",
    "https://example.org/?acce%73s%5Ftoken=1",
    "https://example.org/?auth+token=1",
    "https://example.org/?api-token=1#x",
    "https://example.org/#?apikey=1",
    "https://example.org/;apikey=1?b=2",
    "https://example.org/?a=1;apikey=2",
    "https://example.org/?a=apikey",
    "https://example.org/?client_\u017fecret=1",
    "https://example.org/?token=1&password=2",
    "http://example.org/?authorization=1",
    "https://example.org/FAKE123",
    "https://example.org/%46AKE123?x=1",
    "https://example.org/FAKE-secret%2F%2B%20%E2%82%AC",
    "https://example.org/FAKE-secret/+%20\u20ac",
    "https://example.org/FAKE-secret/++\u20ac",
    "https://example.org/123:FAKE-telegram/x",
    " https://example.org/ ",
    "https://exa\nmple.org/?api\tkey=1",
    "https://[::1",
    "https://ex\u2100mple.org/",
    "https://example.org/%zz?%zz=1",
    "https://\u043f\u0440\u0438\u043c\u0435\u0440.\u0440\u0444/\u044e",
]
BASES = [
    "https://example.org/a/b?x=1",
    "https://example.org",
    "https://exa.org:8443/a/",
    "https://example.org/a/b#part",
]
LOCATIONS = [
    "",
    "/",
    "x",
    "../x",
    "../../../x",
    "?q=2",
    "?",
    "#f",
    "#",
    "./",
    ".",
    "..",
    "/a/./b/../c",
    "/a//b",
    "x//y",
    "//other.org/p",
    "https://h.org",
    "https://h.org?x",
    "HTTPS://H.ORG/A",
    "https://h.org:443/x",
    "http://h.org:80/x",
    "HTTPS://h.org:443/x",
    "https://h.org:8443/x",
    "https://h.org./x",
    "https://u:p@h.org/",
    "https:///x",
    "https:x",
    "/a b",
    "/\u00fc",
    "?q=a b&c=\u00fc",
    "?a=%20",
    '?q={x}|"y"\'<z>',
    "#a b\u00fc`",
    "/a%2Fb",
    "/%zz",
    "/a%",
    "/a%2",
    "/a|b",
    '/a"b',
    "/a[1]",
    "/a\\b",
    "/a'b",
    "/(x)~^{y}`<z>",
    "/a;b",
    "?x=[1]",
    "/x?",
    "/x#",
    "a:b",
    ":a",
    "mailto:x@y",
    "https://\u043f\u0440\u0438\u043c\u0435\u0440.\u0440\u0444/\u044e?\u044f#\u044f",
    "https://[::1]:8443/x",
    "https://1.2.3.4/x",
    "https://1.2.3.400/x",
    "https://[::x]/",
    "https://h.org:x/",
    "https://ex ample.org/",
    "/a\tb",
]
PAGES = [
    b"",
    b"plain text",
    b"<p>one</p><p>two</p>",
    b"<html><script>ignored</script><body>Actual evidence</body></html>",
    b"<head><title>Title</title><style>p{}</style></head><body><h1> A </h1>\n <p>b<b>c</b> d</p><noscript>no</noscript>e",
    b"<nav>menu</nav><header>head</header><footer>foot</footer><main>x &amp; y &nbsp; &#8364; &bogus; z</main>",
    b"<p>\xff\xfe broken \xe2\x82 utf</p>",
    "<p>\u20ac \u0436 \U0001f600</p>".encode(),
    b"<p>\xf0\x9f\x98 \xf0\x9f \xf4\x90\x80\x80 \xed\xa0\x80 \xc0\xaf \xe0\x80\x80 \xc3</p>",
    b"\xef\xbb\xbf<p>mark</p>",
    b"\xff\xfe<\x00p\x00>\x00",
    b"<!-- comment --><p>after<!-- in -->comment</p>",
    b"<table><tr><td>1<td>2<tr><td>3</table>tail",
    b"<select><option>a<option>b</select><textarea> t <b>x</b></textarea>",
    b"<iframe>frame &amp; </b> x</iframe><xmp>&lt;b&gt;</xmp><noframes>nf</noframes>",
    b"<svg><title>s</title><style>css</style><text>vector</text></svg><math><mi>x</mi></math>",
    b"<template><p>inside</p></template>out",
    b"<p>unfinished <a href='x",
    b"<p>unfinished <",
    b"<p>unfinished <b",
    b"a < b and c > d",
    b"<script>var a='</script>';</script>tail",
    b"<style>a</style><script>b",
    b"<title>only a title</title>",
    b"<frameset><frame></frameset>",
    b'{"json": "<b>1</b>", "a": 2}',
    b"%PDF-1.7 \x00\x01 binary \x80",
    b"<p>ab\r\nc\x0bd\x1fe</p>",
    b"<div>" * 40 + b"deep" + b"</div>" * 40,
    b"<div>" * 600 + b"deeper<script>x</script>" + b"</div>" * 600,
    b"<br>line<br/>line<hr>",
    b"<p> \xc2\xa0nbsp\xe2\x80\x83 </p> \n\n <p>  </p>",
    b"<html><body><p>a</body></html><p>after the end",
    b"<?xml version='1.0'?><rss><channel><title>T</title><item><link>http://x</link><description><![CDATA[<b>c</b>]]></description></item></channel></rss>",
    b"<p>a</p><plaintext></col>&nbsp;x &amp; y</plaintext><b>z",
]
FIXTURES = ["treasury-authored/release", "s13-cms-recovery/not-found", "s22-paxos-newsroom/newsroom"]


def page_cases():
    for number, url in enumerate(URLS):
        for check in (evidence_url, fetch_url):
            yield CHECKS, f"{check.__name__}-{number}", check, (url,)
    for number, data in enumerate(
        [
            b"",
            b"clean",
            b"x FAKE123 y",
            b"x " + SECRET.encode() + b" y",
            b"FAKE-secret%2F%2B%20",
            b"\xff123:FAKE-telegram",
        ]
    ):
        yield CHECKS, f"evidence_bytes-{number}", evidence_bytes, (data,)
    for host in [
        "example.org",
        "sec.gov",
        "www.sec.gov",
        "WWW.SEC.GOV:443",
        "notsec.gov",
        "sec.gov.example.org",
        "www.federalreserve.gov",
        "data.sec.gov",
        "www.okx.com",
    ]:
        yield CHECKS, f"evidence_headers-{host}", evidence_headers, (f"https://{host}/x",)
    for first, base in enumerate(BASES):
        for second, location in enumerate(LOCATIONS):
            yield CHECKS, f"redirect_address-{first}-{second}", redirect_address, (base, location)
    for number, body in enumerate(PAGES):
        yield TEXTS, f"page-{number}", page_text, (body,)
    for name in FIXTURES:
        packed = (ROOT / "tests/fixtures" / (name + ".html.zst")).read_bytes()
        yield TEXTS, name, page_text, (zstandard.ZstdDecompressor().decompressobj().decompress(packed),)


def without_bookkeeping(value, hidden=frozenset()):
    if isinstance(value, dict):
        return {
            key: without_bookkeeping(item, hidden)
            for key, item in value.items()
            if key not in hidden and "_prec_" not in key + "_"
        }
    if isinstance(value, list):
        return [without_bookkeeping(item, hidden) for item in value]
    return value


async def shown(tool, service, value):
    context = ModelContext(service.repo, service.settings, {"session_id": "SES-1"})
    value = without_bookkeeping(value, {"extraction_status"})
    return canonical_json(clean_value(await context.result(tool, value)))


def web_tools(**kwargs):
    options = Settings(
        config_dir=ROOT / "config", data_dir=Path(tempfile.mkdtemp()), user_agent="Tank contact"
    )
    return WEB.EventToolService(MemoryRepository(), options, None, None, **kwargs)


async def fetched(url, body, media_type):
    def respond(request):
        return httpx.Response(200, content=body, headers={"content-type": media_type} if media_type else {})

    async with httpx.AsyncClient(transport=httpx.MockTransport(respond)) as http:
        service = web_tools(http=http)
        row = await service.fetch_page({"url": url}, {"session_id": "SES-1"})
    return {"item_id": row["item_id"], "text": await shown("fetch_page", service, row)}


class Answers:
    def __init__(self, results, attempts):
        self.results, self.attempts = results, attempts

    async def search(self, query, on_attempt):
        if not self.results:
            raise SEARCH.SearchError(
                "NO_RESULTS", "Firecrawl returned no search results", attempts=self.attempts
            )
        return SEARCH.SearchResponse(results=self.results, attempts=self.attempts)


async def searched(results, attempts):
    sys.modules["tank.search"] = SEARCH
    service = web_tools(search=Answers(results, attempts))
    try:
        value = await service.web_search({"query": "q"}, {"session_id": "SES-1"})
    finally:
        del sys.modules["tank.search"]
    ids = [row["item_id"] for row in value["items"]]
    return {"item_ids": ids, "text": await shown("web_search", service, value)}


def web_cases():
    html = "<title>T</title><p>World \u20ac ITM-00000000000000000000000001 is live</p>".encode()
    for name, args in {
        "page": ("https://www.sec.gov/x?a=1", html, "text/html; charset=utf-8"),
        "no-type": ("https://example.org/", b"plain", None),
        "empty": ("https://example.org/", b"", "text/html"),
        "long": ("https://example.org/long", b"word " * 9000, "text/plain"),
        "id-in-address": ("https://example.org/web-" + "0" * 32, html, "text/html"),
    }.items():
        yield RESULTS, f"fetch-{name}", fetched, args
    row = {"title": "Official \u20ac", "href": "https://example.test/official", "body": "A fact."}
    for name, results in {
        "one": [row],
        "http": [{**row, "href": "http://example.test/plain"}],
        "same-twice": [row, row],
        "many": [{**row, "href": f"https://example.test/{n}", "title": "" if n else "x"} for n in range(10)],
        "bare": [{"title": "", "href": "https://example.test/bare", "body": ""}],
        "nothing": [],
        "secret-address": [row, {**row, "href": "https://user:pw@example.test/"}],
    }.items():
        yield RESULTS, f"search-{name}", searched, (results, 1 + len(results) % 3)


def cases():
    yield from web_cases()
    yield from page_cases()
    yield from search_cases()
    yield from view_cases()
