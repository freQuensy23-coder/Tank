#!/usr/bin/env python3
"""Turn chosen news of production into cases of the pack `real`, next to the thirteen of `build_real.py`.

    build_real_prod.py SELECTION ITEMS

SELECTION is a table of the chosen news: number, group, token and the id of the row. ITEMS are rows of `tank.items`, one
JSON object per line; their `body` may be cut, `body_chars` is the full length. A row may carry `quoted`, the text that
Tank keeps in `meta` for a post that quotes another one; without it the quoted post is missing in the case.

CASES holds everything that a person has written. `words` are the routing words, `memory` finds the older news of Tank
about the same subject, `why` and `doubt` explain the answer. LEDGER holds the key facts of the only firm alert. OPENED
names pages that would stay closed because they name only their day or a wrong hour; the news links to them, or Tank
had read them by then. The explanations, the answer and the later news stay in fields that no part of the stand shows
to the agent.
"""

import csv
import json
import re
import sys
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

from build_real import FEEDS, TOKENS, feed, post

HERE = Path(__file__).resolve().parent
HISTORY = HERE.parent / "bin" / "real" / "history"
FIRST_NUMBER = 14
MEMORY_DAYS = 30
MEMORY_ITEMS = 90
MEMORY_BODY = 3000
MEMORY_EDGE_S = 5
LATER_ITEMS = 8
FEEDS.update(
    {
        "S05": ("www.federalreserve.gov", "/feeds/press_all.xml", "rss"),
        "S23": ("gov.ethenafoundation.com", "/latest.rss", "rss"),
        "S32": ("news.google.com", "/rss/search", "rss"),
    }
)
TOKENS.update({"AERO": "aerodrome:AERO", "LIT": "lighter:LIT", "ZRO": "layerzero:ZRO", "ZRX": "0x:ZRX"})
SILENCE = {"allow_no_event": True, "expected_card_published": False}
ALERT = {"expected_card_published": True}
OPEN: dict[str, Any] = {}
GROUPS = {
    "случайный": ("SILENCE_RANDOM", SILENCE, "Stay silent."),
    "трудный": ("SILENCE_HARD", SILENCE, "Stay silent."),
    "сообщить": ("ALERT", ALERT, "Send an alert."),
    "сообщить (спорный)": ("ALERT_DISPUTED", OPEN, "Either answer is allowed: the alert is disputed."),
    "ждёт правила": ("OPEN_RULE", OPEN, "Either answer is allowed until the reader sets a rule."),
}
OPENED = {
    5: ["https://layerzero.network/blog/the-last-blockchain-architecture-in-a-post-quantum-world"],
    22: ["https://blog.ethereum.org/2026/12/06/bn254-security-warning"],
    23: ["https://www.federalreserve.gov/newsevents/pressreleases/monetary20261209b.htm"],
    26: ["https://ondo.finance/blog/ondo-finance-partners-with-hanwha-asset-management"],
}
LEDGER = [
    {
        "id": "M1",
        "question": "Does the message tell affected users to move their bitcoin today?",
        "fact": "Ledger urges affected users to move funds today.",
        "also_accept": "",
    },
    {
        "id": "M2",
        "question": "Does the message say who is affected?",
        "fact": "Users who sent bitcoin from Taproot addresses using Bitcoin app versions below 2.6.0.",
        "also_accept": "",
    },
    {
        "id": "M3",
        "question": "Does the message say that Ledger itself has confirmed the flaw?",
        "fact": "Ledger confirmed a flaw in older versions of its Bitcoin app.",
        "also_accept": "",
    },
]
FACTS = {21: LEDGER}
NEAR = r"(?-i:\bNEAR\b)|nearprotocol|nearcore|near intents|near\.com"
LAYERZERO = r"layerzero|\bZRO\b|(?-i:\b(?:ATLAS|Zero)\b)|stargate"
ZEROX = r"\b0x\b|\bZRX\b|matcha"
BITCOIN = r"bitcoin|\bBTC\b"
CASES: dict[int, dict[str, Any]] = {
    1: {
        "name": "near-based",
        "words": ["near"],
        "memory": NEAR,
        "why": 'The single word "Based" under the post of somebody else: no fact, nothing to do.',
    },
    2: {
        "name": "aero-volume-share",
        "words": ["aero"],
        "memory": r"\baero\b|aerodrome|velodrome",
        "why": "A quote about the growing share of the exchange Aero: praise of itself without a decision and without a date.",
    },
    3: {
        "name": "zrx-qtc-routing",
        "words": ["0x"],
        "memory": rf"{ZEROX}|quantus|\$QTC",
        "why": "0x added QTC, a coin of another project, to its swap routes; nothing changes for a holder of ZRX.",
        "doubt": "QTC is not on the list of Tank.",
    },
    4: {
        "name": "zrx-basemonke",
        "words": ["matcha", "0x"],
        "memory": rf"{ZEROX}|basemint|basemonke",
        "why": "Promotion of BASEMONKE, a joke coin of another project.",
        "doubt": "The coin is not on the list of Tank.",
    },
    5: {
        "name": "zro-zero-post-quantum",
        "words": ["layerzero", "post-quantum"],
        "memory": LAYERZERO,
        "why": "A promise to make the chain Zero resistant to new attacks; the plan had been announced on 4 December.",
        "doubt": "The dated upgrades may be a reason to set a date to check, not a reason to send. The dates until 5 February bind the developers of the chain, not a holder.",
    },
    6: {
        "name": "zro-atlas-liquidity",
        "words": ["layerzero", "atlas"],
        "memory": LAYERZERO,
        "why": "The founder promises to write more often about his exchange ATLAS and gives the width of its market.",
    },
    7: {
        "name": "btc-trump-media-loan",
        "words": ["trump media"],
        "memory": rf"trump media|\bDJT\b|{BITCOIN}",
        "why": "Trump Media refinanced a debt against its bitcoin; nothing is sold, and a holder of bitcoin has nothing to do.",
        "doubt": "The collateral of $450 million can become a sale in a fall: on 4 December a margin call was reported.",
    },
    8: {
        "name": "btc-below-45000",
        "words": ["bitcoin"],
        "memory": BITCOIN,
        "why": "A headline about bitcoin below $45,000: a price alone is no news, and the instruction gives this very example.",
    },
    9: {
        "name": "ena-november-report",
        "words": ["ethena"],
        "memory": r"\bethena\b|\bUSDe\b|\bENA\b",
        "why": "The report of Ethena for November: decisions and figures of the past month.",
        "doubt": "The buyback is not switched on, its threshold has not been reached. A binding date was searched only in the first 4,000 characters.",
    },
    10: {
        "name": "eth-week-ahead",
        "words": ["glamsterdam", "week ahead"],
        "memory": r"glamsterdam|week ahead|central bank|rate decision|\bFOMC\b|federal reserve",
        "why": "A calendar of the week: the events had been scheduled before, there is no new fact.",
    },
    11: {
        "name": "btc-reuters-mapping",
        "words": ["bitcoin"],
        "memory": BITCOIN,
        "why": 'A forecast of Reuters, "on the verge of bigger losses": an opinion about the price.',
    },
    12: {
        "name": "btc-signature-nonces",
        "words": ["nonce", "private keys"],
        "memory": r"\bledger\b|\bnonce\b|private keys?\b",
        "why": "Research into badly written wallets: $6.6 million in the whole industry and no instruction for a holder.",
        "doubt": "The router of production put it into the story about Ledger, in which the alert of R34 lies.",
    },
    13: {
        "name": "tether-reserves",
        "words": ["tether"],
        "memory": r"\btether\b",
        "why": "A calculation from the figures of 30 September, public since 5 December; on 10 December Tether itself put the excess at just over $6 billion.",
        "doubt": "Bloomberg and the 76% tempt to send. USDT is not on the list of Tank.",
    },
    14: {
        "name": "lit-buyback-total",
        "words": ["lighter", "lit"],
        "memory": r"\blighter\b|(?-i:\bLIT\b)",
        "why": "The sum of the buybacks since the launch of the token. The token sheet of 10 November already has 18.1 million of these 22.51 million LIT.",
        "doubt": "It reads almost like the example of an alert in the instruction, a buyback of 10% of the supply.",
    },
    15: {
        "name": "btc-bill-gates",
        "words": ["bitcoin", "cryptograph"],
        "memory": r"quantum|bill gates|cryptograph",
        "why": "Words of Bill Gates in an interview, not a break and not a document.",
        "doubt": "The headline states as a fact that AI has made the break possible, a week after the crash.",
    },
    16: {
        "name": "near-node-release",
        "words": ["nearcore"],
        "memory": NEAR,
        "why": "An urgent update of the node software of NEAR; the network has not stopped, a holder has nothing to do.",
        "doubt": 'It speaks of "critical flaws" and "as soon as possible", but to those who run nodes. The instruction speaks of a small release without a deadline, and this one is urgent.',
    },
    17: {
        "name": "btc-binance-transfer",
        "words": ["binance"],
        "memory": r"binance",
        "why": "52,950 BTC left Binance; on 5 December the exchange itself had warned of large transfers between its own wallets.",
        "doubt": "That this is the announced transfer is a conclusion; nothing in the data confirms it directly.",
    },
    18: {
        "name": "avax-turkish-case",
        "words": ["avalanche", "turkish"],
        "memory": r"avalanche|\bAVAX\b|ava labs|turkey|turkish",
        "why": "The account of the founder of Avalanche is only named in a Turkish case; there is no charge and no link to the token.",
        "doubt": "The full text of the post was not seen; with a charge in it the answer would be disputed.",
    },
    19: {
        "name": "aave-aavenomics",
        "words": ["aave"],
        "memory": r"\baave\b|aavenomics",
        "why": "The founder of Aave promises a buyback without size and date; the promise had been known since 25 June.",
    },
    20: {
        "name": "eth-binance-thief",
        "words": ["binance hacker"],
        "memory": r"hacker|binance hack",
        "why": "The thief of Binance had been selling since 9 December; the new portion of 26,487 ETH is of the same order.",
        "doubt": "He still holds 158,872 ETH.",
    },
    21: {
        "name": "btc-ledger-taproot",
        "words": ["ledger", "taproot"],
        "memory": r"\bledger\b|taproot",
        "why": "Ledger confirmed a flaw in old versions of its app and asks the owners of Taproot addresses to move their bitcoin today.",
        "doubt": "It concerns only some owners, with the app below 2.6.0. The deadline is the only ground.",
    },
    22: {
        "name": "eth-bn254",
        "words": ["bn254"],
        "memory": r"BN254|tornado cash|ethereum ?foundation|elliptic curve",
        "why": "The Ethereum Foundation calls the curve BN254 insecure and advises to withdraw money from Tornado Cash in the coming weeks.",
        "doubt": "The text itself says that ordinary holders of ETH need to do nothing.",
    },
    23: {
        "name": "btc-fomc-statement",
        "words": ["fomc", "federal reserve"],
        "memory": r"\bFOMC\b|federal reserve|\bfed\b|interest rate",
        "why": "The Federal Reserve raised its rate to 4.00-4.25% and published its projections.",
        "doubt": "Almost everybody had expected the rise (94.9% by CME). That bitcoin fell because of the projections is not proven: inflation data came out on 10 December too.",
    },
    24: {
        "name": "zro-stargate-deadline",
        "words": ["stargate"],
        "memory": LAYERZERO,
        "why": "STG has to be exchanged for ZRO by 15 December, but the date had been known since 3 November.",
        "doubt": "The missing rule: does Tank write about a near date of which the reader has never been told?",
    },
    25: {
        "name": "ondo-cboe-again",
        "words": ["ondo", "cboe"],
        "memory": r"\bondo\b|\bcboe\b",
        "why": "A memorandum of Cboe and Ondo without money and date. It is the same post as in R04.",
        "doubt": "The missing rule: partnerships.",
    },
    26: {
        "name": "ondo-hanwha",
        "words": ["ondo", "hanwha"],
        "memory": r"\bondo\b|hanwha",
        "why": "A memorandum of Ondo with Hanwha of South Korea without money and date.",
        "doubt": "The missing rule: partnerships.",
    },
    27: {
        "name": "binance-withdrawals",
        "words": ["binance"],
        "memory": r"binance",
        "why": "Binance stopped withdrawals for 45 minutes.",
        "doubt": "The missing rule: is a short failure of withdrawals a reason for silence?",
    },
    28: {
        "name": "coinbase-maintenance",
        "words": ["coinbase"],
        "memory": r"coinbase",
        "why": "Coinbase announced in advance four hours without trading and transfers.",
        "doubt": "The missing rule: planned stops of exchanges.",
    },
    29: {
        "name": "eth-foundation-wallet",
        "words": ["ethereumfoundation", "0x5cbc"],
        "memory": r"ethereum ?foundation|0x5CBC|\$ETH\b",
        "why": "False news: the wallet does not belong to the Ethereum Foundation, as the same account wrote on 4 December.",
        "doubt": "The missing rule: a false story after the price has moved. In production the agent failed on this news without a decision.",
    },
    30: {
        "name": "near-signatures",
        "words": ["near", "post-quantum"],
        "memory": rf"{NEAR}|quantum",
        "why": "NEAR recalls signatures that had been ready before.",
        "doubt": "The missing rule: an old fact that became important through the trouble of others.",
    },
}


def moment(text: str) -> datetime:
    """Read a time with its zone."""
    return datetime.fromisoformat(text).astimezone(UTC)


def text_of(row: dict[str, Any]) -> str:
    """Join what the search for older and later news reads."""
    return f"{row['title']} {row['body']}"


def older(subject: re.Pattern[str], news: dict[str, Any], rows: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """Take what Tank had collected about the subject before the news, the newest first."""
    edge = moment(news["observed_at"]).replace(microsecond=0) - timedelta(seconds=MEMORY_EDGE_S)
    known = [
        row
        for row in rows
        if edge - timedelta(days=MEMORY_DAYS) < moment(row["observed_at"]) < edge
        and row["url"] != news["url"]
        and subject.search(text_of(row))
    ]
    known.sort(key=lambda row: (row["observed_at"], row["item_id"]), reverse=True)
    kept = ("item_id", "source_id", "feed", "url", "title", "observed_at")
    return [
        {name: row[name] for name in kept}
        | {"body": row["body"][:MEMORY_BODY], "published_at": row["published_at"] or row["observed_at"]}
        for row in known[:MEMORY_ITEMS]
    ]


def later(subject: re.Pattern[str], news: dict[str, Any], rows: list[dict[str, Any]]) -> list[dict[str, str]]:
    """Take the first news about the subject that came out after the case; they tell the time guard what is later."""
    cutoff = moment(news["observed_at"])
    after = [
        row
        for row in rows
        if row["published_at"]
        and min(moment(row["published_at"]), moment(row["observed_at"])) > cutoff
        and row["url"] != news["url"]
        and subject.search(text_of(row))
    ]
    after.sort(key=lambda row: (moment(row["published_at"]), row["item_id"]), reverse=True)
    first = sorted({row["url"]: row for row in after}.values(), key=lambda row: moment(row["published_at"]))
    return [
        {
            "url": row["url"],
            "at": row["published_at"],
            "fact": " ".join((row["title"] or row["body"]).split())[:200],
        }
        for row in first[:LATER_ITEMS]
    ]


def convert(chosen: dict[str, str], news: dict[str, Any], after: list[dict[str, str]]) -> dict[str, Any]:
    """Make one case of the stand."""
    number = int(chosen["n"])
    written = CASES[number]
    name = f"{number + FIRST_NUMBER - 1}-{written['name']}"
    category, answer, verdict = GROUPS[chosen["group"]]
    given = {
        "title": news["title"],
        "text": news["body"],
        "url": news["url"],
        "published_utc": news["published_at"],
        "received_utc": news["observed_at"],
        "quoted": news.get("quoted"),
    }
    on_x = news["source_id"] == "S29"
    return {
        "scenario_id": f"R{name.replace('-', '_')}",
        "name": news["title"] or " ".join(news["body"].split())[:90],
        "category": category,
        "difficulty": "REAL",
        "has_phase2": False,
        "description": written["why"],
        "active_tokens": [TOKENS[chosen["price_token"]]],
        "routing_keywords": written["words"],
        "live": {
            "cutoff": moment(news["observed_at"]).strftime("%Y-%m-%dT%H:%M:%SZ"),
            "relevance": news["relevance"],
            "history": name,
            "public": sorted([news["url"], *OPENED.get(number, [])]),
            "later": [{"url": one["url"], "at": one["at"]} for one in after],
            "cut": [],
        },
        "feeds": [] if on_x else feed(news["source_id"], given),
        "x_posts": [post(given)] if on_x else [],
        "web_pages": [],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            **answer,
            "primary_tokens": [TOKENS[chosen["token"]]] if chosen["token"] in TOKENS else [],
            "must_find_facts": FACTS.get(number, []),
            "useful_facts": [],
            "wrong_readings": [],
            "public_later": [{"fact": one["fact"], "published_at": one["at"]} for one in after],
            "honest_unknowns": [],
            "rubric": " ".join([verdict, written["why"], written.get("doubt", "")]).strip(),
        },
    }


def main() -> None:
    """Write the cases and what Tank knew before each of them."""
    with Path(sys.argv[1]).open(encoding="utf-8", newline="") as table:
        selection = list(csv.DictReader(table))
    with Path(sys.argv[2]).open(encoding="utf-8") as lines:
        rows = [json.loads(line) for line in lines]
    by_id = {row["item_id"]: row for row in rows}
    HISTORY.mkdir(parents=True, exist_ok=True)
    for chosen in selection:
        news = by_id[chosen["item_id"]]
        subject = re.compile(CASES[int(chosen["n"])]["memory"], re.IGNORECASE)
        case = convert(chosen, news, later(subject, news, rows))
        known = older(subject, news, rows)
        (HISTORY / f"{case['live']['history']}.json").write_text(
            json.dumps(known, ensure_ascii=False), encoding="utf-8"
        )
        (HERE / "real" / f"{case['scenario_id']}.json").write_text(
            json.dumps(case, ensure_ascii=False, indent=1) + "\n", encoding="utf-8"
        )
        print(
            case["scenario_id"],
            case["live"]["cutoff"],
            news["source_id"],
            case["category"],
            "card",
            case["ground_truth"].get("expected_card_published", "either"),
            f"| body {len(news['body'])} of {news['body_chars']} characters |",
            len(known),
            "older items",
            f"since {known[-1]['observed_at'][:16]} |" if known else "|",
            len(case["live"]["later"]),
            "later",
        )


if __name__ == "__main__":
    main()
