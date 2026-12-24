import copy
import json

import pydantic

from tank.sources.xsensor import AccountFailure, ApifyRun, scan

PATH = "internal/xsensor/testdata/golden/scan.jsonl.gz"


def scanned(body, accounts, cursors):
    raw = body if isinstance(body, str) else json.dumps(body)
    try:
        run = ApifyRun.model_validate_json(raw)
    except pydantic.ValidationError as exc:
        places = {".".join(str(part) for part in error["loc"]) for error in exc.errors()}
        return {"invalid": sorted(places)}
    found = scan(run, accounts, cursors, raw.encode())
    rows = [{key: value for key, value in row.items() if key != "_payload"} for row in found.rows]
    failures = [
        {"account": f.account, "reason": f.reason} for f in found.failures if isinstance(f, AccountFailure)
    ]
    return {
        "rows": rows,
        "cursors": found.cursors,
        "failures": failures,
        "gaps": found.gaps,
        "reports": found.reports,
        "failed": found.failed,
    }


def evidence(url, *statuses):
    attempts = [
        {"attempt": n, "status": status, "error": f"HTTP_{status}"} for n, status in enumerate(statuses, 1)
    ]
    return {
        "request": {"method": "GET", "url": url, "body": None},
        "attempts": attempts,
        "outcome": "exhausted",
    }


def post(number, author="ethereum", **fields):
    return {
        "id": number,
        "author": author,
        "text": "Text",
        "publishedAt": "2026-10-21T16:07:14+00:00",
        "url": f"https://x.com/{author}/status/{number}",
        "source": "x-public-profile",
        **fields,
    }


def account(handle, status="ok", **fields):
    return {"handle": handle, "status": status, "posts": 5, "historyGap": False, **fields}


def run(posts=(), accounts=(), cursors=None, health="healthy", **fields):
    return {
        "schemaVersion": 1,
        "health": health,
        "posts": list(posts),
        "accounts": list(accounts),
        "nextCursors": cursors or {},
        "error": None,
        **fields,
    }


REFERENCES = [
    {
        "relation": "quoted",
        "id": "50",
        "author": "KeystoneWallet",
        "url": "https://x.com/KeystoneWallet/status/50",
        "publishedAt": "2026-10-24T17:59:04+00:00",
        "text": "We detected unauthorized access.",
    },
    {
        "relation": "replied_to",
        "id": "40",
        "author": None,
        "url": "https://x.com/i/status/40",
        "publishedAt": None,
        "text": None,
        "error": "PUBLIC_POST_HTTP_404",
        "diagnostics": evidence("https://x.com/i/status/40", 404, 404, 404),
    },
    {
        "relation": "linked",
        "id": "30",
        "author": "aave",
        "url": "https://x.com/aave/status/30",
        "publishedAt": "not a time",
        "text": "",
    },
    {
        "relation": "linked",
        "id": "20",
        "author": "",
        "url": "u",
        "error": "",
        "diagnostics": evidence("u", None, 399),
    },
    {"relation": "quoted", "id": "21", "url": "u", "diagnostics": evidence("u", 399, 400)},
    {"relation": "quoted", "id": "22", "url": "u", "publishedAt": "1792598834", "diagnostics": {}},
]
BIG = "18446744073709551616"
BASE = run([post("105"), post("100")], [account("ethereum")], {"ethereum": "105"})
SCANS = {
    "baseline": (BASE, ["ethereum"], {}),
    "new post": (BASE, ["ethereum"], {"ethereum": "100"}),
    "nothing new": (BASE, ["ethereum"], {"ethereum": "105"}),
    "handles ignore case": (
        run([post("105", "Aya")], [account("Aya")], {"aya": "105"}),
        ["aYa"],
        {"aya": "9", "removed": "1"},
    ),
    "numbers and not text": (
        run([post("1000"), post("999"), post(BIG)], [account("ethereum")], {"ethereum": BIG}),
        ["ethereum"],
        {"ethereum": "999"},
    ),
    "twenty digits": (
        run([post(BIG)], [account("ethereum")], {"ethereum": BIG}),
        ["ethereum"],
        {"ethereum": "18446744073709551615"},
    ),
    "id is not a number": (run([post("abc")], [account("ethereum")]), ["ethereum"], {"ethereum": "1"}),
    "cursor is not a number": (BASE, ["ethereum"], {"ethereum": ""}),
    "id with underscores": (
        run([post(" 1_0 ")], [account("ethereum")], {"ethereum": "10"}),
        ["ethereum"],
        {"ethereum": "9"},
    ),
    "bad id of an unknown account": (run([post("abc")], [account("ethereum")]), ["ethereum"], {}),
    "references": (
        run([post("105", referencedPosts=REFERENCES)], [account("ethereum")], {"ethereum": "105"}),
        ["ethereum"],
        {"ethereum": "1"},
    ),
    "references of an old post": (
        run([post("105", referencedPosts=REFERENCES)], [account("ethereum")], {"ethereum": "105"}),
        ["ethereum"],
        {"ethereum": "105"},
    ),
    "failed account": (
        run(
            [post("105"), post("9", "gone")],
            [account("ethereum", historyGap=True), account("Gone", "failed", error="HTTP_404")],
            {"ethereum": "105", "gone": "9"},
            "degraded",
        ),
        ["ethereum", "gone"],
        {"ethereum": "1", "gone": "1"},
    ),
    "failed account with evidence": (
        run(
            [],
            [account("a", "failed", diagnostics=evidence("u", 403)), account("b", "failed", diagnostics={})],
        ),
        ["a", "b"],
        {},
    ),
    "missing account": (run([], [account("a", posts=0)]), ["a", "b"], {"b": "4"}),
    "no cursor": (run([post("5", "kept")], [account("kept")]), ["kept"], {"kept": "1"}),
    "cursor key in capitals": (run([], [account("Kept")], {"Kept": "5"}), ["Kept"], {"kept": "1"}),
    "degraded without a reason": (run([], [account("a", posts=0)], health="degraded"), ["a"], {}),
    "degraded with a reason": (
        run([], [account("a", posts=0)], health="degraded", error="COVERAGE"),
        ["a"],
        {},
    ),
    "degraded with a gap": (
        run([], [account("a", posts=0, historyGap=True)], health="degraded", error="COVERAGE"),
        ["a"],
        {},
    ),
    "failed run": (run([], [account("a", "failed")], health="failed", error="DOWN"), ["a"], {"a": "1"}),
    "failed run without a reason": (run([], [], health="failed"), ["a"], {}),
    "failed run with an empty reason": (run([], [], health="failed", error=""), ["a"], {}),
    "failed run with evidence": (
        run(
            [post("5", "b")],
            [account("a", "failed", diagnostics=evidence("u", 500)), account("b")],
            {"b": "5"},
            "failed",
        ),
        ["a", "b", "c"],
        {"b": "1"},
    ),
    "unreadable time": (
        run([post("5", publishedAt="soon")], [account("ethereum")], {"ethereum": "5"}),
        ["ethereum"],
        {"ethereum": "1"},
    ),
    "time of a failed account": (
        run([post("5", publishedAt="soon")], [account("ethereum", "failed")]),
        ["ethereum"],
        {"ethereum": "1"},
    ),
    "loose numbers": (
        run(
            [],
            [account("a", posts="0"), account("b", posts=2.0, historyGap="yes"), account("c", historyGap=1)],
        ),
        ["a", "b"],
        {},
    ),
}
COUNTS = [
    "5",
    " +1_0 ",
    "-0",
    "0.0",
    "1.00",
    "1.",
    "1e3",
    "0x1",
    "",
    "1__0",
    "5.5",
    1000.0,
    1e22,
    9.3e18,
    10**23,
]
WRONG = {
    "posts": [None, {}, ["x"], [{}], [post(5)], [post("5", referencedPosts=None)]],
    "accounts": [
        None,
        "x",
        [None],
        [{"handle": 1, "status": "OK"}],
        [account("a", posts=1.5, historyGap="maybe")],
    ],
    "nextCursors": [None, [], {"a": 5}, {"a": None}],
    "health": [None, "Healthy", 1],
    "error": [5],
}
REFERENCE = {"relation": "quoted", "id": "1", "url": "u"}
WRONG_REFERENCES = [
    {},
    {**REFERENCE, "relation": "x"},
    {**REFERENCE, "publishedAt": 5},
    {**REFERENCE, "diagnostics": []},
    {**REFERENCE, "text": 5, "author": [], "error": {}},
]


def cases():
    for name, args in SCANS.items():
        yield PATH, name, scanned, list(args)
    for payload in ("", "null", "[]", "{}", '{"health": "healthy"'):
        yield PATH, f"payload {payload}", scanned, [payload, [], {}]
    for number, count in enumerate(COUNTS):
        body = run([], [account("a", posts=count)])
        yield PATH, f"count {number}", scanned, [body, ["a"], {}]
    for name, values in WRONG.items():
        left = copy.deepcopy(BASE)
        del left[name]
        yield PATH, f"without {name}", scanned, [left, ["ethereum"], {}]
        for number, value in enumerate(values):
            yield PATH, f"wrong {name} {number}", scanned, [{**BASE, name: value}, ["ethereum"], {}]
    for number, reference in enumerate(WRONG_REFERENCES):
        body = run([post("5", referencedPosts=[REFERENCE, reference])], [account("ethereum")])
        yield PATH, f"wrong reference {number}", scanned, [body, ["ethereum"], {}]
