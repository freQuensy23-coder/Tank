import contextlib
import copy
import inspect
import io
import json
import random
from pathlib import Path

import pytest
from cases_decision_cards_inputs import card_input, card_inputs, decision_input, gate_input, strong_input

from tank import telegram_inbox, telegram_rich
from tank.analysis import cards
from tank.analysis.decisions import DecisionEngine
from tank.telegram_inbox import chunks

ROOT = Path(__file__).resolve().parents[2]
MARKDOWN = "internal/tgformat/testdata/golden/markdown.jsonl.gz"
DECISIONS = "internal/decision/testdata/golden/decisions.jsonl.gz"
CARDS = "internal/card/testdata/golden/cards.jsonl.gz"
GATES = "internal/card/testdata/golden/gates.jsonl.gz"
RICH = "internal/richmsg/testdata/golden/rich.jsonl.gz"
HTML = "internal/tgformat/testdata/golden/text.jsonl.gz"


def split(text):
    return text.split("¦")


DOCUMENTS = (
    "",
    " \n ",
    "# H1\ntext",
    "***bi***",
    "1. one\n2. two",
    "- a\n  - b\n  - c\n- d",
    "- a\n\n- b",
    "> quote\n> two",
    "```go\nx < 1\n```",
    "``` &nbsp;\nx\n```",
    "[l](javascript:alert(1))",
    "[l](%6Aavascript:alert(1))",
    "[l](data:image/png;base64,AA)",
    "[l](relative/a:b)",
    '[l](https://x.y/?a=1&amp;b="2")',
    "<https://x.y>",
    "https://bare.example/x",
    "[l](mailto:a@b.c)",
    "<a@b.c>",
    "![i](https://x/y.png)",
    "<b>raw</b>",
    "<div>\nraw\n</div>",
    "~~s~~",
    "a|b\n-|-\n1|2",
    "- [ ] t",
    "&amp; &lt; <",
    "---",
    "😀 **b** x",
    "$NEAR/$ETH",
    "🚀 $NEAR and $ETH; fees stay $5 to $10.",
    "Before.\n\n<div>important</div>\n\nAfter.",
    "Before <b>important</b> and <i>still important</i> after.",
    "# C#",
    "### Risks",
    "Before.\n\n```python\nvalue = '$NEAR and $ETH'",
    "🚀 [docs](https://example.org/a_(b))",
    "**Use `a**b` here**",
    "**Keep** this diagram: ![important](https://example.org/chart.png).",
    "Contact [the incident owner](mailto:ops@example.org).",
    "🚀 Contact [**the incident owner**](mailto:ops@example.org?subject=NEAR).",
    "\n\n".join(f"**line {n}**" for n in range(130)),
    "🚀 **" + ("NEAR 30% → 0%; contract’s gas. 🚀 " * 300).rstrip() + "**",
    "**" + "🚀" * 5000 + "**",
    "**a" + "🚀" * 5000 + "**",
    "```python\n" + "value = '**literal**'\n" * 400 + "```",
)
LABELS = tuple(
    document
    for size in (998, 999, 1000)
    for label in ("a" * size, "я" * size, "\\]" * (size // 2) + "a" * (size % 2), "\\!" * (size - 1))
    for document in (f"[{label}]\n\n[{label}]: /u", f"[t][{label}] x\n\n[{label}]: /u")
)
EDGES = (
    "[x <https://a.b> y](/u)",
    "[x <https://a.b> y [z](/v)](/u)",
    *(f"[x](/u{'(' * depth}a{')' * depth})" for depth in (19, 20, 21)),
    "[x](/u 'a\0b')",
    "[x](/u 'a\n\nb')",
    "[ ]: /u\n\n[ ]",
    "[r]:\n\n[r]",
    "[r]: \r\n /u\n\n[r]",
    "<div\nclass='x'>\ntext",
    "<address\tx>\n\ntext",
    "<center",
    "<div/ >\na",
    "</div >\na",
    "a\n<div>\nb",
    "a\n<x-y>\nb",
    "<x-y a='1'>\nb\n\nc",
    "<script\na</script>b\nc",
    "- a\n\n\t\tb\n\tc",
    " \t code\n\t more",
    "> \tcode\n>\t\tb",
    *(
        f"{quote}a\n{tag}"
        for quote in ("> ", "- ")
        for tag in (
            "<div",
            "<div\nb",
            "<div x\nb",
            "<div>\nb",
            "</li\nb",
            "<pre \nb</pre>\nc",
            "<pre",
            "<!A",
            "<b x\nb",
        )
    ),
    "1234567890. a",
    "123456789. a\n2. b",
    "٣. a",
)
PIECES = split(
    "a¦word¦слово¦😀¦é¦x_y¦1¦ ¦ ¦ ¦  ¦\t¦\n¦\n¦\n\n¦   \n¦\\\n¦*¦**¦***¦****¦_¦__¦___¦`¦``¦```¦~~~¦~~"
    '¦- ¦+ ¦* ¦1. ¦2) ¦-¦=¦===¦---¦***\n¦- - -¦> ¦>¦# ¦###### ¦ #¦[¦]¦(¦)¦![¦](¦](https://x.y/z)¦[l](https://x.y "t")'
    "¦[l](<a b>)¦[r]¦[r]: https://ref.example\n¦\n[r]: /u 'title'\n¦[a][r]¦[r][]¦<https://x.y>¦[j](javascript:alert(1))"
    "¦<b>¦</b>¦<a href='x'>¦</a>¦<!-- c -->¦<br/>¦<?x?>¦&amp;¦&¦&lt;¦&#65;¦&copy¦&nbsp;¦;¦<¦>¦\\¦\\*"
    "¦\\_¦\\[¦!¦.¦,¦:¦\"¦'¦%20¦%6A¦```go\n¦\n```\n¦``` py x\n¦\n    code\n¦    ¦|¦\u00a0¦\u2028¦\u001c¦\f"
    "¦\r\n¦\r¦$¦+¦«¦»¦—¦·¦\n- ¦\n  - ¦\n   ¦\n1. ¦\n> ¦\n> - ¦\n# ¦**жирный**¦*курсив*¦`код`¦**a*b**c*"
    "¦\u0301¦½¦中"
    "¦<pre>¦\n<pre>\n¦</pre>\n¦<![CDATA[¦]]>¦<!X ¦<script>¦</script>¦<?¦?>¦<!--¦-->¦\n<!--¦\n<?¦\n<!X ¦\n<![CDATA[¦\n<x-y>\n"
    '¦](<u>)¦](<¦>)¦](/u \'t\')¦](/u (t))¦](/u "t\\"")¦](/u "¦\n[r]: <u> "t"\n¦\n[r]: <¦\n[a\\]]: /v (t)\n¦[a\\]]'
    "¦\n[r]:\n¦\n[r]: /u\n\"t\" x\n¦\n[r]: /u\n't\n¦'\n¦\n[r]: /u x\n¦<u¦ a=b¦ a='c'¦/>¦\t- ¦\n\t"
)
PROSE = split(
    "слово ¦word ¦**bold** ¦*it* ¦`code` ¦[link](https://x.y/a_b) ¦\n- ¦\n  - ¦\n    - ¦\n1. ¦\n2. "
    "¦\n\n¦\n¦\n# H\n¦\n> q ¦\n```go\nx < 1\n```\n¦\n---\n¦\n\t- ¦😀 ¦**Итог:** ¦_x_ ¦a_b_c ¦2 * 3 ¦text. "
    "¦\n\n   ¦\n     "
)
NESTING = (
    ("*a ", " b*"),
    ("**a ", "**"),
    ("[", "](/u)"),
    ("_", "_ "),
    ("*[", "](/u)*"),
    ("***x ", "***"),
    ("> ", ""),
    ("- ", ""),
    ("> - ", ""),
    ("1. ", ""),
    ("[", "][r]"),
)


def formatted_chunks(markdown, limit):
    parts = telegram_inbox.formatted_chunks(markdown, limit)
    for _, entities in parts:
        for entity in entities:
            if "language" in entity:
                language = entity["language"].encode("utf-16-le", "surrogatepass")
                entity["language"] = language.decode("utf-16-le")
    return parts


def random_document(rng):
    kind = rng.random()
    if kind < 0.08:
        depth = rng.choice((3, 18, 19, 20, 21, 22, 30))
        left, right = rng.choice(NESTING)
        return left * depth + rng.choice(PIECES) + right * depth + rng.choice(("", "\n\n[r]: /ref"))
    pool = PROSE if kind < 0.4 else PIECES
    return "".join(rng.choice(pool) for _ in range(rng.randint(1, rng.choice((3, 6, 12, 25, 60)))))


def markdown_cases():
    telegram_inbox.log.disabled = True
    rng = random.Random(20261224)
    near = (ROOT / "tests" / "fixtures" / "telegram-near-answer.md").read_text(encoding="utf-8")
    for n, document in enumerate((*DOCUMENTS, *LABELS, *EDGES, near, "🚀 " + near)):
        for limit in (4000, 8):
            if limit == 4000 or len(document) < 200:
                yield MARKDOWN, f"document-{n}-{limit}", formatted_chunks, [document, limit]
                yield HTML, f"document-{n}-{limit}", chunks, [document, limit]
    for n in range(6000):
        limit = rng.choice((4000, 4000, 1, 2, 8, 20, 50))
        yield MARKDOWN, f"random-{n}", formatted_chunks, [random_document(rng), limit]
    for n in range(500):
        yield HTML, f"random-{n}", chunks, [random_document(rng), rng.choice((1, 2, 8, 20, 50))]
        lines = [
            rng.choice(("", "── T", "WHY IT MATTERS", "WHAT: ", "WHO:", "NOT VERIFIED: ", "x"))
            for _ in range(5)
        ]
        card = rng.choice(("\n", "\r\n", "\u2028")).join(line + rng.choice(("", "<b>&'\"")) for line in lines)
        yield HTML, f"card-{n}", cards.telegram_card_html, [card]


def evaluate(event, assessment, beneficiary, market_truth, open_call=None, conditions=None):
    result = DecisionEngine().evaluate(
        event, assessment, beneficiary, market_truth, open_call=open_call, conditions=conditions
    )
    result["conditions"] = [row for row in result["conditions"] if "milestone_id" not in row]
    return result


def compose(**arguments):
    text = cards.compose_card(**arguments)
    message = telegram_rich.card_rich_message(text, arguments["assessment"])
    return {
        "text": text,
        "html": cards.telegram_card_html(text),
        "rich": list(map(list, flat(message))),
        "flat": telegram_rich.rich_message_text(message),
    }


def flat(value, path=""):
    if isinstance(value, dict):
        for key, item in value.items():
            yield from flat(item, path + "." + key)
    elif isinstance(value, list):
        for index, item in enumerate(value):
            yield from flat(item, f"{path}[{index}]")
    else:
        yield path, value


TESTS = (
    "test_card_template",
    "test_decisions",
    "test_exposure_anchors",
    "test_formula_vectors",
    "test_holders_revenue",
    "test_open_call_breadth",
    "test_preliminary_cards",
    "test_review_time_precision",
    "test_telegram_rich",
    "test_token_fatal_watch",
)
RECORDED = (
    (DECISIONS, evaluate, DecisionEngine, "evaluate"),
    (GATES, cards.alert_gate, cards, "alert_gate"),
    (GATES, cards.preliminary_gate, cards, "preliminary_gate"),
    (GATES, cards.publication_immediate, cards, "publication_immediate"),
    (CARDS, compose, cards, "compose_card"),
    (RICH, telegram_rich.card_rich_message, telegram_rich, "card_rich_message"),
    (RICH, telegram_rich.rich_message_text, telegram_rich, "rich_message_text"),
    (RICH, telegram_rich.message_text, telegram_rich, "message_text"),
)


def plain(value):
    return json.loads(json.dumps(value, ensure_ascii=False, allow_nan=False, default=str))


def recorder(original, keep):
    signature = inspect.signature(original)

    def call(*args, **kwargs):
        bound = signature.bind(*args, **kwargs)
        bound.apply_defaults()
        arguments = {key: value for key, value in bound.arguments.items() if key != "self"}
        if isinstance(arguments.get("market_truths"), dict):
            arguments["market_truths"] = list(arguments["market_truths"].values())
        with contextlib.suppress(TypeError, ValueError):
            keep(plain(copy.deepcopy(arguments)))
        return original(*args, **kwargs)

    return call


def calls_of_python_tests():
    found = []
    seen = set()

    def keep(path, function):
        def add(arguments):
            key = (function.__name__, json.dumps(arguments, sort_keys=True))
            if key not in seen:
                seen.add(key)
                found.append((path, function, arguments))

        return add

    with pytest.MonkeyPatch.context() as patch, contextlib.redirect_stdout(io.StringIO()):
        for path, function, owner, name in RECORDED:
            patch.setattr(owner, name, recorder(getattr(owner, name), keep(path, function)))
        files = [str(ROOT / "tests" / f"{name}.py") for name in TESTS]
        pytest.main(["-q", "-p", "no:cacheprovider", "-p", "no:randomly", "--rootdir", str(ROOT), *files])
    return found


def card_cases():
    for n, (path, function, arguments) in enumerate(calls_of_python_tests()):
        yield path, f"test-{n}", function, arguments
    rng = random.Random(20261224)
    for n in range(1500):
        yield DECISIONS, f"random-{n}", evaluate, decision_input(rng)
    for n in range(600):
        yield DECISIONS, f"strong-{n}", evaluate, strong_input(rng)
    for n in range(1000):
        gate = gate_input(rng)
        failed = gate.pop("previous_failed")
        yield GATES, f"alert-{n}", cards.alert_gate, gate
        shared = {key: gate[key] for key in ("event", "assessment", "previous")}
        yield GATES, f"preliminary-{n}", cards.preliminary_gate, {**shared, "previous_failed": failed}
        immediate = {**shared, "decisions": gate["decisions"]}
        yield GATES, f"immediate-{n}", cards.publication_immediate, immediate
    for n in range(900):
        yield CARDS, f"random-{n}", compose, card_input(rng)
    yield from directed_cases()
    yield from rich_cases()


def directed_cases():
    links = (
        "://x.y",
        "1a://x.y",
        "é://x.y",
        "a+b-c.D://X.Y",
        "https://A%41B.C/",
        "//Fe80%25Eth0/",
        "https://[Fe80::1%25Eth0]:8/",
        "https://Example.org\\A?b",
    )
    for n, link in enumerate(links):
        event, assessment, beneficiary, decision, truth = card_inputs()
        event["claims"][0]["evidence"] = [{"url": link}]
        yield (
            CARDS,
            f"link-{n}",
            compose,
            {
                "event": event,
                "assessment": assessment,
                "beneficiaries": [beneficiary],
                "decisions": [decision],
                "market_truths": [truth],
            },
        )
    for n, sync in enumerate(
        ({}, {"native_beyond": False}, {"native_beyond": True, "oi_native_chg_pct": 0.1})
    ):
        yield (
            DECISIONS,
            f"interest-{n}",
            evaluate,
            {
                "event": {"event_id": "e1"},
                "assessment": {},
                "beneficiary": {},
                "market_truth": {
                    "derivatives": {"synchronized": {"oi_native_chg_pct": "not measured", **sync}},
                },
            },
        )


def rich_cases():
    empty = telegram_rich.score_summary({})
    long = {"dims": {"magnitude": {"value": 1, "rationale": "x" * 32769}}}
    for name, text, assessment in (
        ("no-summary", "a\nb", {}),
        ("summary-goes-on", "a\n" + empty + "x", {}),
        ("first-line", empty, {}),
        ("too-long", "a\n" + telegram_rich.score_summary(long), long),
        ("too-many-blocks", "\n".join(["line", empty, *["line"] * 501]), {}),
        ("most-blocks", "\n".join(["line", empty, *["line"] * 490]), {}),
        ("labels", "WHO: a\nWHAT TO DO: b\n── T ──\n\n" + empty + "\nWHO:\u2028WHY IT MATTERS\nWHAT : c", {}),
    ):
        yield RICH, name, telegram_rich.card_rich_message, {"text": text, "assessment": assessment}
    for n, value in enumerate(
        (
            None,
            1,
            "a",
            ["a", {"text": ["b", {"expression": "c"}]}, 2],
            {"alternative_text": "d"},
            {"text": None, "expression": "x"},
        )
    ):
        yield RICH, f"text-{n}", telegram_rich.rich_text, {"value": value}
    blocks = [
        {
            "type": "details",
            "summary": {"text": "S"},
            "blocks": [{"type": "formula", "expression": "e"}],
            "caption": "C",
        },
        {"type": "list", "items": [{"blocks": [{"text": "one"}]}, {"label": "2.", "blocks": []}]},
        {"type": "table"},
        {"type": "photo", "caption": {"text": "P"}},
    ]
    yield (
        RICH,
        "blocks",
        telegram_rich.message_text,
        {"message": {"rich_message": {"blocks": blocks}, "text": "t"}},
    )


def cases():
    yield from markdown_cases()
    yield from card_cases()
