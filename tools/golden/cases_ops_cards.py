import json

from cases_ops_cards_notices import notice_cases
from cases_ops_cards_scenarios import SCENARIOS
from cases_ops_cards_world import World

from tank import ops_cards

CARDS = "internal/opscard/testdata/golden/cards.jsonl.gz"
TEXTS = "internal/opscard/testdata/golden/texts.jsonl.gz"

MARKUP = (
    "",
    "a  b\n\tc\u00a0d\u2003e\x1cf\x85g",
    "<p>One &amp; <b>two</b></p>&lt;i&gt;three",
    "1 < 2 and 3 > 2",
    "![logo](https://a.b/c.png) see [the post](https://a.b) and [ref]",
    "# Head\n  ## Sub\n    ### Code\n####### seven",
    "**bold** __under__ `code` ***all*** ****four",
    "Этап FILTER_ITEM; TimeoutError",
    "\U0001f600" * 12,
    "word " * 30,
    "&#x1F600;&nbsp;&copy;&unknown;",
    "[a](b)(c) [x [y](z)",
)
LINKS = (
    "https://robinhood.com/a",
    "http://example.com",
    'HTTPS://Example.com/a?b=1&c="2"#d\'',
    "ftp://example.com/a",
    "javascript:alert(1)",
    "//example.com/a",
    "https:///a",
    "https://user@example.com",
    "https://user:pw@example.com",
    "https://:pw@example.com",
    "https://@example.com",
    "https://:@example.com",
    "https://[::1]/a",
    "https://[bad/a",
    " https://example.com/a",
    "",
    "text",
)


def change(before, after):
    return json.dumps({"before": before, "after": after}, ensure_ascii=False)


SPOT = {"venue": "okx", "symbol": "XGS-USDT", "market_type": "SPOT", "status": "preopen"}
SUMMARIES = {
    "heading": ("Weekly update", "Lead text.\n\n## Summary\nTether froze funds. More follows.", None),
    "heading-case": ("Weekly update", "x\n###SUMMARY  Tether froze funds! Б новое", None),
    "repeated-title": ("Tether froze funds", "Tether froze funds — on Tron. Then more.", None),
    "only-title": ("Tether froze funds", "Tether froze funds", None),
    "title-prefix": ("Tether", "Title: something. Else.", None),
    "russian": ("Новость", "Первое предложение? Второе предложение.", None),
    "lower-after-dot": ("Post", "Version 2.0 e.g. beta is out. next words", None),
    "long": ("T" * 200, "word " * 200, None),
    "long-emoji": ("\U0001f600" * 100, "\U0001f600" * 300, None),
    "no-text": ("Post", None, None),
    "no-title": (None, "Only the body. Here.", None),
    "nothing": (None, None, None),
    "quoted": ("Post", None, "@a quoted @b: Big news. More."),
    "body-over-quoted": ("Post", "Own words.", "Quoted words."),
    "json-text": ("Post", "[1, 2]", None),
    "json-number": ("Post", "12.50", None),
    "json-object": ("Post", '{"a": 1}', None),
    "json-nan": ("Post", "NaN", None),
    "added": ("XGS", change(None, SPOT), None),
    "removed": ("XGS", change(SPOT, None), None),
    "removed-perp": ("XGS", change({**SPOT, "market_type": "PERP"}, None), None),
    "opened": ("XGS", change(SPOT, {**SPOT, "status": "live"}), None),
    "unknown-status": ("XGS", change(SPOT, {**SPOT, "status": "half_open"}), None),
    "many": (
        "XGS",
        change(
            {
                "venue": "okx",
                "symbol": "A",
                "status": "suspend",
                "base": "A",
                "quote": "USD",
                "market_type": "x",
            },
            {"symbol": "B", "status": "trading", "base": "B", "quote": None, "market_type": "spot"},
        ),
        None,
    ),
    "same": ("XGS", change(SPOT, {**SPOT, "tick": 1}), None),
    "empty-after": ("XGS", change(SPOT, {}), None),
    "no-venue": ("XGS", change(None, {"contract_type": "PERPETUAL"}), None),
    "numbers": (
        "XGS",
        change({"symbol": 1, "status": 0, "base": 1.5}, {"symbol": 1.0, "status": 7, "base": True}),
        None,
    ),
    "missing-before": ("XGS", json.dumps({"after": SPOT}), None),
    "instrument-in-quoted": ("XGS", None, change(None, SPOT)),
}


def plain(text, limit):
    return ops_cards.plain(text, limit)


def percent(share):
    return f"{share:.0%}"


def summary(title, body, quoted):
    return list(ops_cards.source_summary({"title": title, "text": body, "quoted": quoted}))


def safe_link(url):
    return ops_cards.safe_link(url)


def telegram_link(chat, message):
    return ops_cards.telegram_link(chat, message)


def cases():
    for name, build in SCENARIOS.items():
        world = World()
        build(world)
        yield CARDS, name, world.ops_card, ["I", world.rows]
    for number, text in enumerate(MARKUP):
        for limit in (5, 60, 400):
            yield TEXTS, f"plain-{number}-{limit}", plain, [text, limit]
    for number, share in enumerate(
        (0, 1, 0.5, 0.005, 0.015, 0.025, 0.125, 0.62, 0.995, 0.9949999, 1e-9, 0.285)
    ):
        yield TEXTS, f"percent-{number}", percent, [share]
    for name, args in SUMMARIES.items():
        yield TEXTS, f"summary-{name}", summary, list(args)
    for number, url in enumerate(LINKS):
        yield TEXTS, f"link-{number}", safe_link, [url]
    for number, chat in enumerate(("-100123", "-1002345678901", "-100", "123", "-5", "0")):
        yield TEXTS, f"telegram-{number}", telegram_link, [chat, 42]
    yield from notice_cases()
