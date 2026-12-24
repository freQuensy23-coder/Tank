import random
from pathlib import Path

from tank import telegram_inbox
from tank.analysis.cards import telegram_card_html
from tank.telegram_inbox import chunks

ROOT = Path(__file__).resolve().parents[2]
MARKDOWN = "internal/tgformat/testdata/golden/markdown.jsonl.gz"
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
PIECES = split(
    "a¦word¦слово¦😀¦é¦x_y¦1¦ ¦ ¦ ¦  ¦\t¦\n¦\n¦\n\n¦   \n¦\\\n¦*¦**¦***¦****¦_¦__¦___¦`¦``¦```¦~~~¦~~"
    '¦- ¦+ ¦* ¦1. ¦2) ¦-¦=¦===¦---¦***\n¦- - -¦> ¦>¦# ¦###### ¦ #¦[¦]¦(¦)¦![¦](¦](https://x.y/z)¦[l](https://x.y "t")'
    "¦[l](<a b>)¦[r]¦[r]: https://ref.example\n¦\n[r]: /u 'title'\n¦[a][r]¦[r][]¦<https://x.y>¦[j](javascript:alert(1))"
    "¦<b>¦</b>¦<a href='x'>¦</a>¦<!-- c -->¦<br/>¦<?x?>¦&amp;¦&¦&lt;¦&#65;¦&copy¦&nbsp;¦;¦<¦>¦\\¦\\*"
    "¦\\_¦\\[¦!¦.¦,¦:¦\"¦'¦%20¦%6A¦```go\n¦\n```\n¦``` py x\n¦\n    code\n¦    ¦|¦\u00a0¦\u2028¦\u001c¦\f"
    "¦\r\n¦\r¦$¦+¦«¦»¦—¦·¦\n- ¦\n  - ¦\n   ¦\n1. ¦\n> ¦\n> - ¦\n# ¦**жирный**¦*курсив*¦`код`¦**a*b**c*"
    "¦\u0301¦½¦中"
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
    for n, document in enumerate((*DOCUMENTS, near, "🚀 " + near)):
        for limit in (4000, 8):
            if limit == 4000 or len(document) < 200:
                yield MARKDOWN, f"document-{n}-{limit}", formatted_chunks, [document, limit]
                yield HTML, f"document-{n}-{limit}", chunks, [document, limit]
    for n in range(4000):
        limit = rng.choice((4000, 4000, 1, 2, 8, 20, 50))
        yield MARKDOWN, f"random-{n}", formatted_chunks, [random_document(rng), limit]
    for n in range(500):
        yield HTML, f"random-{n}", chunks, [random_document(rng), rng.choice((1, 2, 8, 20, 50))]
        lines = [
            rng.choice(("", "── T", "WHY IT MATTERS", "WHAT: ", "WHO:", "NOT VERIFIED: ", "x"))
            for _ in range(5)
        ]
        card = rng.choice(("\n", "\r\n", "\u2028")).join(line + rng.choice(("", "<b>&'\"")) for line in lines)
        yield HTML, f"card-{n}", telegram_card_html, [card]


def cases():
    yield from markdown_cases()
