import html

from tank.ops_cards import plain
from tank.ops_entry_errors import CAPTION_LIMIT, MESSAGE_LIMIT, error_key, render, units

PATH = "internal/entryerrors/testdata/golden/entry_errors.jsonl.gz"
FEED = "https://example.org/rss?b=1&a=<2>"
SEEN = "2026-10-24T12:00:00.5Z"


def key(source_id, feed_url, error):
    return error_key(source_id, feed_url, error)


def plain_text(value, limit):
    return plain(value, limit)


def message(source_id, source_name, feed_url, seen_at, errors):
    notice = {
        "notice_id": "n",
        "source_id": source_id,
        "source_name": source_name,
        "feed_url": feed_url,
        "seen_at": seen_at,
        "entry_errors": errors,
    }
    text = render(notice, None)
    if units(html.escape(text)) <= MESSAGE_LIMIT:
        return {"text": text, "document": None}
    if not any(error.get("response") or error.get("diagnostics") for error in errors):
        return {"text": None, "document": text}
    return {"text": render({**notice, "document": {"text": text}}, CAPTION_LIMIT), "document": text}


def evidence(url, statuses, content, **changed):
    attempts = [
        {
            "attempt": number,
            "at": f"2026-11-10T10:00:0{number}+00:00",
            "status": status,
            "error": f"PUBLIC_PROFILE_HTTP_{status}",
            "response": {
                "status": status,
                "headers": [["content-type", "text/html"], ["set-cookie", "a"], ["set-cookie", "b"]],
                "body": content,
                "bodyEncoding": "utf-8",
                "bodyBytes": len(content.encode()),
                "bodyTruncated": False,
                "omittedWireBytes": 0,
                "readError": None,
                "decodeError": None,
                "redacted": True,
                **changed,
            },
        }
        for number, status in enumerate(statuses, 1)
    ]
    return {"request": {"method": "GET", "url": url}, "attempts": attempts, "outcome": "exhausted"}


def reference(relation, number="40"):
    url = f"https://x.com/i/status/{number}"
    return {"relation": relation, "id": number, "url": url, "in": "https://x.com/alice/status/105"}


def run_failure(content, headers, status=400, phrase="Bad Request"):
    return {
        "account": None,
        "reason": "APIFY_RUN_HTTP_ERROR",
        "error": f"Client error '{status} {phrase}' for url 'https://api.apify.com/run'",
        "response": {
            "status": status,
            "reason_phrase": phrase,
            "headers": headers,
            "body": content,
            "body_bytes": len(content.encode()),
        },
        "reads_ok_before": 3,
    }


DIGEST = "5a16e907864a331f7bd044bf5f581f6e4957238f347234131f8fd08b0c5e7b7d"
ENTRY = {
    "entry_index": 0,
    "reason": "ENTRY_WITHOUT_ID_OR_URL",
    "entry_sha256": DIGEST,
    "entry": {
        "title": "A &lt;b&gt;bold&lt;/b&gt; *title*",
        "excerpt": "# Head\n[text](https://e.org) `code`",
    },
    "payload_sha256": "p1",
}
INVALID = {
    "entry_index": 12,
    "reason": "INVALID_PUBLISHER_ENTRY",
    "error": "'document_number'",
    "entry_sha256": DIGEST[::-1],
    "entry": {"id": "id-1", "link": "https://e.org/1", "title": "T"},
    "payload_sha256": "p1",
}
MALFORMED = {
    "reason": "MALFORMED_FEED_DOCUMENT",
    "error": "<unknown>:12:34: mismatched tag",
    "payload_sha256": "p2",
}
PROPOSAL = {"reason": "PENDING_PROPOSAL_UNAVAILABLE", "proposal_id": "0xabc", "payload_sha256": None}
MISSING = {"account": "Alice", "reason": "MISSING_FROM_RUN"}
DEGRADED = {"account": None, "reason": "RUN_DEGRADED"}
BLOCKED = {"account": "blocked", "reason": "PUBLIC_PROFILE_HTTP_403"}
LONG = "<html>" + "Access denied & blocked. " * 300 + "</html>"
SINGLE = {
    "entry": ENTRY,
    "invalid": INVALID,
    "malformed": MALFORMED,
    "proposal": PROPOSAL,
    "missing": MISSING,
    "degraded": DEGRADED,
    "cursor": {"account": "bob", "reason": "NO_CURSOR"},
    "unknown reason": {"reason": "", "error": ""},
    "digits": {"reason": "HTTP_404", "error": "line 12, column ٣٤"},
    "other digits": {"reason": "HTTP_500", "error": "line 7, column 8"},
    "empty account": {"account": "", "reason": "NO_CURSOR"},
    "index only": {"entry_index": 5, "reason": "X", "entry": {}},
    "account evidence": {**BLOCKED, "diagnostics": evidence("https://x.com/blocked", [403, 429], "no <way>")},
    "changed evidence": {
        **BLOCKED,
        "diagnostics": evidence(
            "u",
            [500],
            "eA==",
            bodyEncoding="base64",
            decodeError="bad",
            bodyTruncated=True,
            omittedWireBytes=7,
            readError="ReadError",
            redacted=False,
            headers={"b": "2", "a": "1"},
        ),
    },
    "empty body": {**BLOCKED, "diagnostics": evidence("u", [204], "", headers=[])},
    "no response": {
        **BLOCKED,
        "diagnostics": {"attempts": [{"attempt": 1, "error": "TIMEOUT"}, {"attempt": 2, "status": 0}]},
    },
    "empty evidence": {**BLOCKED, "diagnostics": {}},
    **{
        f"reference {relation}": {
            "account": "alice",
            "reason": "PUBLIC_POST_HTTP_404",
            "referenced_post": reference(relation),
            "diagnostics": evidence("https://x.com/i/status/40", [404] * 3, "Not Found"),
        }
        for relation in ("quoted", "replied_to", "linked", "other")
    },
}
RUNS = {
    "run": run_failure('{"error": 1}', {"content-type": "application/json", "a": "b"}),
    "run without a phrase": run_failure("", {}, 599, ""),
    "long run": run_failure('"&<>' * 2000, {f"h{n}": f"v {n} <&>" for n in range(40)}),
}
MANY = [
    {**ENTRY, "entry_index": n, "entry": {"title": f"Broken {n} " + "\U0001f680" * 150}} for n in range(60)
]
GROUPS = {
    "shared payload": [ENTRY, INVALID],
    "different payloads": [ENTRY, MALFORMED, PROPOSAL],
    "accounts": [MISSING, DEGRADED, {"account": "bob", "reason": "MISSING_FROM_RUN"}],
    "many": MANY,
    "long evidence": [{**BLOCKED, "diagnostics": evidence("https://x.com/blocked", [403] * 3, LONG)}],
    "long evidence of many": [
        {
            "account": f"account{n}",
            "reason": f"HTTP_{n}",
            "diagnostics": evidence(f"https://x.com/{n}", [403], LONG),
        }
        for n in range(20)
    ],
    "caption without room": [{**SINGLE["account evidence"], "error": "&" * 5000, "account": "&" * 100}] * 12,
    "nothing": [],
}
TEXTS = [
    "",
    "a < b > c",
    "<b>x</b><br/>y</ p>",
    "![alt](u) [label](v) [](w) [a]b](c)",
    " \n\u00a0## Head\n   ### Three\n    # Four",
    "\u2003\u2003# wide",
    "#no space\n\n\n###### six ####### seven",
    "**bold** __under__ `code` *a_b*",
    "&amp;lt;b&gt; &#1077; &nope;",
    "\U0001f680" * 5,
    "a" + "\U0001f680" * 5,
    "x " * 20,
]


def cases():
    for name, error in SINGLE.items():
        yield PATH, f"key {name}", key, ["S30", FEED, error]
        yield PATH, f"text {name}", message, ["S30", "Fixture blog", FEED, SEEN, [error]]
    for name, error in RUNS.items():
        yield PATH, f"text {name}", message, ["S29", None, FEED, SEEN, [error]]
    for name, errors in GROUPS.items():
        yield PATH, f"group {name}", message, ["S30", "Блог & <b>co</b>", FEED, SEEN, errors]
    yield PATH, "key of another feed", key, ["S30", "other", ENTRY]
    yield PATH, "key of another source", key, ["S31", FEED, ENTRY]
    for number, text in enumerate(TEXTS):
        for limit in (9, 200):
            yield PATH, f"plain {limit} {number}", plain_text, [text, limit]
