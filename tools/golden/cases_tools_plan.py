import copy
import random
import tempfile
from pathlib import Path
from types import SimpleNamespace

from tank.agents.context import ModelContext, clean_value
from tank.event_tools import AGENT_WATCH_METRICS, EventToolService
from tank.settings import Settings
from tank.storage import MemoryRepository
from tank.token_context import (
    TokenContextService,
    check_automatic_edit,
    check_diff_fits,
    check_markdown,
    diff_rows,
    diff_svg,
    headings,
    reason_sentence,
)
from tank.util import canonical_json

SHEETS = "internal/tokensheet/testdata/golden/"
PLAN = "internal/eventtools/plan/testdata/golden/"
MIGRATION = Path(__file__).resolve().parents[2] / "src/tank/migrations/012_token_context.sql"
SEEDS = MIGRATION.read_bytes().decode("utf-8")
SYMBOLS = sorted({part.split("_")[0] for part in SEEDS.split("$tank_seed_")[1:]})
EVENT = "EVT-00000000000000000000000001"
OTHER = "EVT-00000000000000000000000002"
FACTS = [f"OBS-00000000000000000000000001.{n}" for n in range(1, 5)]
TOKEN = "uniswap:UNI"


def document(symbol):
    return SEEDS.split(f"$tank_seed_{symbol}_20261110$")[1]


def edited(symbol, edits):
    text = document(symbol)
    for start, end, inserted in sorted(edits, reverse=True):
        text = text[:start] + inserted + text[end:]
    return text


def document_headings(symbol):
    return headings(document(symbol))


def document_edit(symbol, edits):
    check_automatic_edit(document(symbol), edited(symbol, edits))
    return True


def document_rows(symbol, edits):
    return diff_rows(symbol, document(symbol), edited(symbol, edits))


def document_fits(symbol, edits):
    check_diff_fits(symbol, document(symbol), edited(symbol, edits))
    return True


def text_edit(old, new):
    check_automatic_edit(old, new)
    return True


def fits(old, new):
    check_diff_fits(TOKEN, old, new)
    return True


def repeated(text, count):
    return check_markdown(text * count) == text * count


def document_edits(symbol, rng):
    text = document(symbol)
    lines, places, start = text.splitlines(keepends=True), [], 0
    for line in lines:
        body = line.rstrip("\r\n")
        places.append((start, start + len(body), start + len(line)))
        start += len(line)
    longest = max(places, key=lambda place: place[1] - place[0])
    middle = longest[0] + (longest[1] - longest[0]) // 2
    blank = next((place for place in places if place[0] == place[1]), None)
    plain = [place for place in places if place[1] - place[0] > 90]
    yield "replaced-words", [[middle, middle + 8, "REPLACED"]]
    yield "one-line-becomes-two", [[middle, middle, "\r\n"]]
    yield "line-removed", [[longest[0], longest[2], ""]]
    yield "line-added", [[longest[0], longest[0], "One more fact.\r\n"]]
    if blank:
        yield "blank-line-added", [[blank[0], blank[0], "\r\n"]]
        yield "blank-line-filled", [[blank[0], blank[1], "A fact in place of nothing."]]
    yield "grown-to-the-limit", [[middle, middle, "x" * 1000]]
    yield "grown-over-the-limit", [[middle, middle, "x" * 1001]]
    yield "title-renamed", [[longest[0], longest[1], "Brand new section"]]
    yield "appended", [[len(text), len(text), "\r\nBody." * 80]]
    several = sorted(rng.sample(plain, 6))
    yield "six-lines", [[a, a + 12, f"Changed {n} "] for n, (a, _, _) in enumerate(several)]
    a, b = several[0], several[-1]
    yield "swapped-lines", [[a[0], a[1], text[b[0] : b[1]]], [b[0], b[1], text[a[0] : a[1]]]]
    yield "neighbours-merged", [[a[0], places[places.index(a) + 1][1], "Both facts in one line, together."]]


def random_texts(rng):
    words = ["", "a", "b", "Fees", "# Title", "- item", "fact.", "x" * 85, "\ta & <b> \"c\" 'd'", "Б—€"]
    for index in range(260):
        size = rng.choice([1, 3, 8, 30, 120, 199, 200, 201, 230, 420])
        old = [
            rng.choice(words) if rng.random() < 0.7 else f"line {rng.randrange(size)}." for _ in range(size)
        ]
        new = list(old)
        for _ in range(rng.choice([1, 1, 2, 5])):
            at = rng.randrange(len(new) + 1)
            count = rng.choice([0, 1, 1, 2])
            new[at : at + count] = [f"new {rng.randrange(9)}." for _ in range(rng.choice([0, 1, 1, 1, 2]))]
        ending = rng.choice(["\n", "\r\n", "\r", "\u2028", "\x0b"])
        yield f"{index}-{size}", ending.join(old), ending.join(new)


TEXTS = {
    "empty": "",
    "title": "Fees",
    "marks": "Fees\n# One\n####### Seven\n#No space\n  Indented\n* star\n- dash\n• dot\nEnds.\nEnds:\nEnds;\nEnds,\nEnds!\nx\nxy",
    "mark-with-mark": "\ufeffFees\n\ufeff# One\n \ufeff Two\n\ufeff\n\ufeffx\nFees \ufeff",
    "long": "x" * 80 + "\n" + "y" * 81 + "\n# " + "z" * 200,
    "breaks": "One\rTwo\r\nThree\x0bFour\x0cFive\x1cSix\x1dSeven\x1eEight\x85Nine\u2028Ten\u2029Eleven\x1fTwelve",
    "spaces": "\u00a0Indented\nTitle\u00a0\n#\u00a0One\n#  Two\n### Three  ",
    "wide": "€€\n€\n\U0001f600\U0001f600\n" + "Б" * 80 + "\n" + "Б" * 81,
}

REASONS = [
    "",
    "   ",
    "Verified event changed the protocol fee switch.",
    "One. Two.",
    "One. Two",
    "One.Two.",
    "Fees fell to 0.05% in v3.1.",
    "Really?! Yes",
    "Really? Yes!",
    "Wait...",
    "Wait... what?",
    "  Many \n spaces\tand\u00a0breaks.\u2003",
    "x" * 240,
    "x" * 241,
    "Б" * 240,
    "x " * 120,
    "x " * 121,
]


def sheet_cases():
    rng = random.Random(2017)
    for symbol in SYMBOLS:
        yield SHEETS + "documents.jsonl.gz", symbol, document, (symbol,)
        yield SHEETS + "edits.jsonl.gz", f"{symbol}-headings", document_headings, (symbol,)
        for name, edits in document_edits(symbol, rng):
            for function in (document_edit, document_rows, document_fits):
                label = f"{symbol}-{name}-{function.__name__}"
                yield SHEETS + "edits.jsonl.gz", label, function, (symbol, edits)
    texts = SHEETS + "texts.jsonl.gz"
    for name, text in TEXTS.items():
        yield texts, f"headings-{name}", headings, (text,)
        yield texts, f"rows-{name}", diff_rows, (TOKEN, text, text + "\nmore")
        yield texts, f"rows-back-{name}", diff_rows, (TOKEN, text + "\nmore\t\x07", text)
        yield texts, f"svg-{name}", diff_svg, (TOKEN, text, "Now\n" + text)
    yield texts, "svg-same", diff_svg, ("a&b", "x", "x")
    for length in (109, 110, 111, 217, 218, 219, 326, 700):
        yield texts, f"rows-wrap-{length}", diff_rows, (TOKEN, "Б" * length, "\t" + "€" * length)
    for index, reason in enumerate(REASONS):
        yield texts, f"reason-{index}", reason_sentence, (reason,)
    for name, text, count in (
        ("limit", "x", 180_000),
        ("over", "x", 180_001),
        ("wide-limit", "€", 60_000),
        ("wide-over", "€", 60_001),
        ("nul", "a\x00b", 1),
        ("nul-and-over", "\x00", 180_001),
        ("breaks", "a\r\nb", 1),
    ):
        yield texts, f"markdown-{name}", repeated, (text, count)
    for lines in (359, 360, 361):
        yield texts, f"fits-{lines}", fits, ("", "\n".join(f"line {n}" for n in range(lines)))
    for name, old, new in random_texts(rng):
        yield texts, f"edit-{name}", text_edit, (old, new)
        yield texts, f"rows-{name}", diff_rows, (TOKEN, old, new)


def ops_settings(**changed):
    values = {
        "telegram_ops_chat": "-200",
        "telegram_token": "fake",
        "load_config": lambda _: {"tokens": [{"token_id": TOKEN}, {"token_id": "aave:AAVE"}]},
    }
    return SimpleNamespace(**{**values, **changed})


async def propose(call):
    repo = MemoryRepository()
    service = TokenContextService(repo, ops_settings(**call.get("settings", {})))
    if call["sheet"]:
        await service.import_text(TOKEN, call["sheet"])
    await repo.put("evt.events", EVENT, {"event_id": EVENT, "tokens_mentioned": call["mentioned"]})
    for number, edge in enumerate(call["edges"]):
        await repo.put("evt.beneficiary_edges", str(number), {"event_id": EVENT, **edge})
    for claim_id, event_id, verified in (
        (FACTS[0], EVENT, True),
        (FACTS[1], EVENT, True),
        (FACTS[2], EVENT, False),
        (FACTS[3].replace("01.", "02."), OTHER, True),
    ):
        row = {"claim_id": claim_id, "event_id": event_id, "accepted": True, "verified": verified}
        await repo.put("evt.claims", claim_id, row)
    result = await service.propose(call["arguments"], {"role": "analyst", **call["context"]})
    row = (await repo.list("reg.token_context_proposals"))[0]
    notice = (await repo.list("out.ops_notices"))[0]
    kept = {name: row[name] for name in ("token_id", "event_id", "session_id", "updated_markdown", "reason")}
    return {"result": result, "row": {**kept, "claim_ids": row["claim_ids"]}, "caption": notice["text"]}


def proposal_cases():
    base = {
        "sheet": "## Fees\nOld.\n",
        "mentioned": [TOKEN],
        "edges": [],
        "context": {"session_id": "SES-1", "event_id": EVENT, "trigger_kind": "NEW_ITEM"},
        "arguments": {
            "token_id": TOKEN,
            "updated_markdown": "## Fees\nCurrent.\n",
            "reason": "Verified event changed the protocol fee switch.",
            "claim_ids": [FACTS[0]],
        },
    }
    follow_up = {"trigger_kind": "USER_QUESTION"}
    expansion = {"user_requested_expansion": True, "claim_ids": []}
    variants = {
        "accepted": {},
        "accepted-two-claims": {"arguments": {"claim_ids": [FACTS[1], FACTS[0]]}},
        "accepted-by-edge": {"mentioned": [], "edges": [{"token_id": TOKEN}]},
        "accepted-by-old-edge": {"mentioned": [], "edges": [{"token_id": TOKEN, "current": False}]},
        "reason-collapsed": {"arguments": {"reason": "  Fees \n changed. "}},
        "no-session": {"context": {"session_id": ""}},
        "unknown-token": {"arguments": {"token_id": "none:NONE"}},
        "no-event": {"context": {"event_id": ""}},
        "expansion-without-question": {"arguments": expansion},
        "expansion": {"arguments": expansion, "context": follow_up},
        "expansion-of-nothing": {"sheet": "", "arguments": expansion, "context": follow_up, "mentioned": []},
        "expansion-adds": {
            "context": follow_up,
            "arguments": {**expansion, "updated_markdown": "## Fees\nOld.\n\n## New topic\nBody.\n"},
        },
        "expansion-too-long": {
            "context": follow_up,
            "arguments": {**expansion, "updated_markdown": "Section\n" * 400},
        },
        "expansion-cites-anything": {
            "context": follow_up,
            "arguments": {**expansion, "claim_ids": [FACTS[2]]},
        },
        "question-without-expansion": {"context": follow_up, "arguments": {"claim_ids": []}},
        "not-affected": {"mentioned": ["aave:AAVE"], "edges": [{"token_id": "aave:AAVE"}]},
        "no-claims": {"arguments": {"claim_ids": []}},
        "unverified": {"arguments": {"claim_ids": [FACTS[0], FACTS[2]]}},
        "another-event": {"arguments": {"claim_ids": [FACTS[3].replace("01.", "02.")]}},
        "unknown-claim": {"arguments": {"claim_ids": [FACTS[0] + "9"]}},
        "no-reason": {"arguments": {"reason": " "}},
        "two-sentences": {"arguments": {"reason": "One. Two."}},
        "nul": {"arguments": {"updated_markdown": "## Fees\nCur\x00rent.\n"}},
        "too-large": {"arguments": {"updated_markdown": "x" * 180_001}},
        "unchanged": {"arguments": {"updated_markdown": "## Fees\nOld.\n"}},
        "no-research": {"sheet": ""},
        "blank-research": {"sheet": " \n\u00a0\n"},
        "new-section": {"arguments": {"updated_markdown": "## Fees\nNew.\n\n## Topic\nBody.\n"}},
        "new-line": {"arguments": {"updated_markdown": "## Fees\nOld.\nExtra."}},
        "too-much-text": {"arguments": {"updated_markdown": "## Fees\nOld." + "x" * 1001 + "\n"}},
        "no-ops-chat": {"settings": {"telegram_ops_chat": None}},
        "no-bot-token": {"settings": {"telegram_token": None}},
        "first-refusal-wins": {
            "arguments": {"token_id": "none:NONE", "reason": "", "claim_ids": []},
            "mentioned": [],
        },
    }
    for name, change in variants.items():
        call = copy.deepcopy(base)
        for key, value in change.items():
            call[key] = {**call[key], **value} if key in call and isinstance(value, dict) else value
        yield SHEETS + "proposals.jsonl.gz", name, propose, (call,)


def through_the_old_agent_service(value):
    if isinstance(value, dict):
        return {name: through_the_old_agent_service(child) for name, child in value.items()}
    if isinstance(value, list):
        return [through_the_old_agent_service(child) for child in value]
    return int(value) if isinstance(value, float) and value.is_integer() else value


async def bound_calls(lifecycle, calls):
    configured = Settings(data_dir=Path(tempfile.gettempdir()) / "tools-plan-vectors")
    repo = MemoryRepository()
    for event_id, state in ((EVENT, lifecycle), (OTHER, "SCORED")):
        await repo.put("evt.events", event_id, {"event_id": event_id, "lifecycle": state, "statement": "x"})
    foreign = {"cond_id": "CND-X", "event_id": OTHER, "token_id": TOKEN, "status": "ARMED"}
    await repo.put("ana.watch_conditions", "CND-X", foreign)
    session = {"session_id": "SES-1", "event_id": EVENT, "message_log": []}
    boundary = ModelContext(repo, configured, session)
    tools = EventToolService(repo, configured, None, None)
    created, shown = [], []
    for tool, arguments in calls:
        arguments = through_the_old_agent_service(arguments)
        if str(arguments.get("cond_id", "")).startswith("$"):
            arguments["cond_id"] = created[int(arguments["cond_id"][1:]) - 1]
        try:
            bound = await boundary.arguments(tool, arguments)
            result = await tools.dispatch(tool, bound, {"session_id": "SES-1", "event_id": EVENT})
        except ValueError as error:
            reason = {"type": type(error).__name__, "reason": str(error), "category": "VALIDATION"}
            answer = await boundary.result(tool, {"ok": False, "error": reason})
            shown.append({"refused": canonical_json(clean_value(answer))})
            continue
        condition = result.get("condition")
        if condition and not result.get("existing"):
            created.append(condition["cond_id"])
        shown.append({"text": canonical_json(clean_value(await boundary.result(tool, result)))})
    rows = [await repo.get("ana.watch_conditions", key) for key in created]
    names = ("token_id", "role", "human_text", "expr", "status", "created_at", "expires_at")
    event = await repo.get("evt.events", EVENT)
    milestone = event.get("next_milestone")
    return {
        "shown": shown,
        "conditions": [{name: row[name] for name in names} for row in rows],
        "milestone": milestone and {name: milestone[name] for name in ("kind", "due_at", "source_id")},
    }


def rule(*conditions, **fields):
    return (
        "set_watch_condition",
        {"action": "ARM", "token_id": TOKEN, "conditions": list(conditions), **fields},
    )


def leaf(metric="deriv.native_oi_chg_pct", op=">", value=5, **fields):
    return {"metric": metric, "op": op, "value": value, **fields}


def review(at, question="Has the counterparty confirmed?", **fields):
    call = {"action": "ARM", "review_at": at, "review_question": question, **fields}
    return ("set_watch_condition", call)


def disarm(condition):
    return ("set_watch_condition", {"action": "DISARM", "cond_id": condition})


def milestone(name, due, source="S14", **fields):
    return ("schedule_milestone", {"milestone": name, "due_at": due, "source_id": source, **fields})


def single_calls():
    for metric in sorted(AGENT_WATCH_METRICS) + [
        "milestone.outcome",
        "DROP TABLE",
        "relative.windows.EVENT.r_raw",
    ]:
        for op in ("==", "!=", ">", ">=", "<", "<=", "in"):
            value = ["HIGH", 1] if op == "in" else 1.5
            yield f"{metric}{op}", rule(leaf(metric, op, value))
        yield f"{metric}-persistent", rule(leaf(metric, "==", "X", persist_count=2))
    values = {
        "text-number": "5.0",
        "exponent": "1e3",
        "negative": -0.25,
        "small": 0.00001,
        "whole-float": 5.0,
        "infinity": "Infinity",
        "nan": "nan",
        "word": "HIGH",
        "empty": "",
        "true": True,
        "none": None,
        "list": [5],
        "object": {"a": 1},
        "spaces": " 7 ",
        "underscore": "1_000",
        "arabic": "٣",
    }
    for name, value in values.items():
        yield f"above-{name}", rule(leaf(value=value))
        yield f"equal-{name}", rule(leaf(op="==", value=value))
        yield f"in-{name}", rule(leaf(op="in", value=value))
    buy, state = leaf("spot.cohort.cwb_buy", value=0.6), leaf("event.state", "==", "LIVE")
    yield "two", rule(leaf(), buy, text="Both at once")
    yield "windows", rule(leaf(window="W4H"), dict(buy, window="W4H", persist_count=3))
    yield "mixed-windows", rule(leaf(window="W15M"), dict(buy, window="W1H"))
    yield "mixed-with-default", rule(leaf(window="W4H"), buy)
    yield "event-with-another-window", rule(leaf(window="W4H"), state)
    yield "null-options", rule(leaf(window=None, persist_count=None), text=None, expires_in_hours=None)
    yield "first-problem", rule(leaf(value="HIGH"), leaf("nothing"))
    yield "no-conditions", rule()
    yield "conditions-absent", ("set_watch_condition", {"action": "ARM", "token_id": TOKEN})
    yield "token-absent", ("set_watch_condition", {"action": "ARM", "conditions": [leaf()]})
    yield "token-unknown", rule(leaf(), token_id="bitcoin:BTX")
    yield "only-action", ("set_watch_condition", {"action": "ARM"})
    for hours in (0, 1, 168, 169, 24.0):
        yield f"hours-{hours}", rule(leaf(), expires_in_hours=hours)
    for name, at in {
        "future": "2026-12-24T06:00:00Z",
        "offset": "2026-12-24T09:30:00.123456+03:00",
        "now": "2026-12-24T00:00:00Z",
        "next-microsecond": "2026-12-24T00:00:00.000001Z",
        "past": "2026-12-23T23:00:00Z",
        "last": "2026-12-26T23:59:59.999999Z",
        "expiry": "2026-12-27T00:00:00Z",
        "later": "2027-01-01T00:00:00Z",
        "date": "2026-12-25",
        "words": "tomorrow",
    }.items():
        yield f"review-{name}", review(at)
    soon = "2026-12-24T06:00:00Z"
    yield "review-short-life", review(soon, expires_in_hours=6)
    yield "review-text", review(soon, "  Why?\n ", text="ignored")
    yield "review-with-token", review(soon, token_id=TOKEN)
    yield "review-with-conditions", review(soon, conditions=[leaf()])
    yield "review-without-question", ("set_watch_condition", {"action": "ARM", "review_at": soon})
    yield "review-without-time", ("set_watch_condition", {"action": "ARM", "review_question": "Why?"})
    yield "review-blank", review(soon, "   ")
    yield "disarm-foreign", disarm("CND-X")
    yield "disarm-unknown", disarm("CND-00000000000000000000000099")
    yield "disarm-nothing", ("set_watch_condition", {"action": "DISARM"})
    for name, fields in {
        "exact": {"due_at_prec": "EXACT"},
        "collection": {"due_at_prec": "COLLECTION_ONLY"},
        "bucket": {"due_at_prec": "BUCKET(1h)"},
        "bucket-with-size": {"due_at_prec": "BUCKET", "due_at_bucket_size_s": 3600},
        "bucket-conflict": {"due_at_prec": "BUCKET(1h)", "due_at_bucket_size_s": 60},
        "exact-with-size": {"due_at_prec": "EXACT", "due_at_bucket_size_s": 60},
        "size-alone": {"due_at_bucket_size_s": 60},
        "unknown-source": {"source_id": "S999"},
    }.items():
        yield f"milestone-{name}", milestone("Vote ends", "2026-12-30T10:00:00+02:00", **fields)
    yield "milestone-past", milestone("Vote ends", "2026-12-01T00:00:00Z")
    yield "milestone-words", milestone("Vote ends", "soon")


def sequences():
    soon = "2026-12-24T06:00:00Z"
    yield (
        "disarm",
        "SCORED",
        [
            rule(leaf(persist_count=2), text="Wake me"),
            disarm("$1"),
            disarm("$1"),
            rule(leaf(persist_count=2)),
        ],
    )
    yield (
        "repeated",
        "SCORED",
        [
            rule(leaf(value=5), text="one"),
            rule(leaf(value=5), text="two", expires_in_hours=1),
            rule(leaf(value=5.0)),
            rule(leaf(value="5")),
            rule(leaf(value=5), token_id="aave:AAVE"),
            rule(leaf(value=5, window="W1H", persist_count=1)),
            rule(leaf(value=0.00001)),
            rule(leaf(value=0.00001)),
            review(soon),
            review("2026-12-24T08:00:00+02:00", " Has the counterparty confirmed? "),
            review(soon, "Another?"),
        ],
    )
    many = [rule(leaf(value=n)) for n in range(1, 10)]
    yield (
        "capacity",
        "SCORED",
        [
            *many,
            review(soon),
            rule(leaf(value=99)),
            review(soon, "Another?"),
            rule(leaf(value=1)),
            milestone("Vote ends", soon),
            disarm("$1"),
            rule(leaf(value=99)),
        ],
    )
    for lifecycle in ("CLOSED", "INVALIDATED"):
        yield f"{lifecycle.lower()}-event", lifecycle, [review(soon), rule(leaf()), disarm("$1")]
    yield (
        "milestones",
        "SCORED",
        [milestone("Vote ends", soon), milestone("Vote ends", "2026-12-25T06:00:00Z", "S24")],
    )
    yield (
        "two-milestones",
        "SCORED",
        [milestone("Vote ends", soon), milestone("Launch", "2026-12-26T00:00:00Z")],
    )


def cases():
    yield from sheet_cases()
    yield from proposal_cases()
    for name, call in single_calls():
        yield PLAN + "calls.jsonl.gz", name, bound_calls, ("SCORED", [call])
    for name, lifecycle, calls in sequences():
        yield PLAN + "calls.jsonl.gz", "sequence-" + name, bound_calls, (lifecycle, calls)
