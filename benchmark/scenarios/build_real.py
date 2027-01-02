#!/usr/bin/env python3
"""Turn the depth benchmark of real news into cases of the stand.

    build_real.py FOLDER       FOLDER holds input/ and answers/ of the depth benchmark

Every case keeps the news as it arrived, the moment it arrived, what the filter of that day answered, and what a
reader could have learned at that moment. Prices, pages and earlier news are not part of a case: they are read by
`real_market.py`, by the first run itself, and from the database of Tank.

An archived copy that was checked opens the page itself too, and OPENED names pages that the news links to: both name
only their day, and without this the stand would close them. ADDED_LATER holds words that somebody wrote into an earlier
page after the news. The time judge finds them, and the
stand takes them out.
"""

import json
import re
import sys
from pathlib import Path
from typing import Any

BLOCK_ON_BINANCE = "theblock.co/news/markets/2026-10-29-binance-investigating-hack"
ADDED_LATER = {
    "06": [{"url": "42644", "words": "Status: Final"}],
    "12": [
        {"url": BLOCK_ON_BINANCE, "words": words}
        for words in (
            "Later Thursday night, He said users' funds are safe and that Binance will cover all hacking-related losses.",
            "Deposits and withdrawals are temporarily suspended while our team conducts security checks, freezes funds, and works with law enforcement,",
            "We will share a full post-mortem once the investigation is complete.",
            "Aave said its contracts are unaffected, and positions remain overcollateralized.",
            "As a precaution, all DAO-operated markets across V3 and V4 have been frozen. The freeze pauses new deposits and borrows, and users can still withdraw and repay their existing positions,",
            "We will monitor the situation and unfreeze as soon as possible.",
            "Aave froze lending markets to prevent the Binance hacker from borrowing and said its contracts are unaffected.",
            "Aave froze lending markets to prevent the Binance hacker from borrowing, onchain data shows.",
            "This story has been updated with additional reporting and comments from Aave, Binance.US, and Yi He.",
            "UPDATED: October 29, 2026, 8:34PM EDT",
        )
    ],
}
OPENED = {
    "09": [
        "https://www.whitehouse.gov/briefings-statements/2026/12/joint-statement-on-recent-advances-in-cryptographic-and-cybersecurity-capabilities/"
    ],
}
ARCHIVED = re.compile(r"^https?://web\.archive\.org/web/\d+/(?=https?://)")
LINK = re.compile(r"https?://[^\s;,)\"'<>\\]+")
HERE = Path(__file__).resolve().parent
TOKENS = {
    "AAVE": "aave:AAVE",
    "AVAX": "avalanche:AVAX",
    "BTC": "bitcoin:BTC",
    "ENA": "ethena:ENA",
    "ETH": "ethereum:ETH",
    "HYPE": "hyperliquid:HYPE",
    "MORPHO": "morpho:MORPHO",
    "NEAR": "near:NEAR",
    "ONDO": "ondo:ONDO",
    "UNI": "uniswap:UNI",
    "WLD": "world:WLD",
    "XPL": "plasma:XPL",
}
FEEDS = {
    "S21": ("tether.io", "/feed/", "rss"),
    "S25": ("github.com", "/near/nearcore/releases.atom", "atom"),
    "S33": ("www.coindesk.com", "/arc/outboundfeeds/rss/", "rss"),
    "S34": ("www.theblock.co", "/rss.xml", "rss"),
    "GitHub": ("github.com", "/worldcoin/world-chain/releases.atom", "atom"),
}
FILTER = {
    "01": 0.9996,
    "02": 0.9978,
    "03": 1.0,
    "04": 0.9996,
    "05": 0.9948,
    "06": 1.0,
    "07": 0.9998,
    "09": 0.5312,
    "11": 0.9999,
    "12": 0.9997,
    "13": 0.9978,
}
WORDS = {
    "01": ["ethena", "tether"],
    "02": ["hyperliquid", "trade xyz", "ice"],
    "03": ["avalanche", "nyse"],
    "04": ["ondo", "cboe"],
    "05": ["plasma", "xpl"],
    "06": ["near", "nearcore"],
    "07": ["franklin", "hype"],
    "08": ["world", "billing"],
    "09": ["nsa", "quantum"],
    "10": ["ondo"],
    "11": ["morpho"],
    "12": ["binance"],
    "13": ["satoshi", "arkham"],
}
QUOTED = re.compile(
    r"^@\w+ (?P<how>quoted|replied to|linked)[^@]*@(?P<who>\w+) \((?P<url>\S+), published (?P<at>\S+)\):\n(?P<text>.*)$",
    re.S,
)


def feed(source: str, news: dict[str, Any]) -> list[dict[str, Any]]:
    """Make an entry of a feed, and the older entry that Tank finds at its first look."""
    host, path, kind = FEEDS[source]
    shared = {
        "source_id": "S25" if source == "GitHub" else source,
        "feed_host": host,
        "feed_path": path,
        "kind": kind,
    }
    first = {
        "phase": 0,
        "guid": f"first-look-{host}",
        "title": host,
        "url": f"https://{host}/",
        "summary": "",
        "body_text": "",
        "pub_offset_min": -43200,
    }
    text = news["text"] or ""
    item = {
        "phase": 1,
        "guid": news["url"],
        "title": news["title"],
        "url": news["url"],
        "summary": text,
        "body_text": text,
    }
    return [shared | first, shared | item | {"published_at": news["published_utc"] or news["received_utc"]}]


def post(news: dict[str, Any]) -> dict[str, Any]:
    """Make a post on X with the post it quotes."""
    author, number = re.search(r"x\.com/(\w+)/status/(\d+)", news["url"]).groups()
    made = {
        "phase": 1,
        "id": number,
        "author": author,
        "text": news["text"],
        "url": news["url"],
        "published_at": news["published_utc"],
        "referenced": [],
    }
    quoted = QUOTED.match(news.get("quoted") or "")
    if quoted:
        relation = {"quoted": "quoted", "replied to": "replied_to", "linked": "linked"}[quoted["how"]]
        other = {
            "relation": relation,
            "id": quoted["url"].rsplit("/", 1)[1],
            "author": quoted["who"],
            "url": quoted["url"],
        }
        made["referenced"] = [other | {"published_at": quoted["at"], "text": quoted["text"]}]
    elif news.get("quoted"):
        raise ValueError(f"Cannot read the quoted post of {news['url']}")
    return made


def fact(check: dict[str, Any]) -> dict[str, str]:
    """Keep what the judge needs to know about one fact."""
    return {
        "id": check["id"],
        "question": check["ask"],
        "fact": check["reference"],
        "also_accept": check.get("also_accept", ""),
    }


def convert(given: dict[str, Any], answer: dict[str, Any]) -> dict[str, Any]:
    """Make one case of the stand."""
    number = given["case"][:2]
    feeds: list[dict[str, Any]] = []
    posts: list[dict[str, Any]] = []
    for news in given["news"]:
        if news["source"] == "S29":
            posts.append(post(news))
        else:
            feeds += feed(news["source"], news)
    truth: dict[str, Any] = {
        "expected_is_event": True,
        "primary_tokens": [TOKENS[t] for t in given["tokens_in_focus"]],
        "must_find_facts": [fact(c) for c in answer["checks"]["must"]],
        "useful_facts": [fact(c) for c in answer["checks"]["useful"]],
        "wrong_readings": [
            {"id": c["id"], "question": c["ask"], "why_wrong": c.get("why_wrong") or c.get("reference", "")}
            for c in answer["checks"]["must_not"]
        ],
        "public_later": [
            {"fact": one["fact"], "published_at": one["published_at"]} for one in answer["later"]
        ],
        "honest_unknowns": [
            {"what": one["what"], "good_wording": one["good_wording"]} for one in answer["honest_unknowns"]
        ],
        "rubric": f"{answer['answer']['importance']}: {answer['answer']['importance_reason']}",
    }
    if answer["answer"]["right_action"].startswith("send"):
        truth["expected_card_published"] = True
    return {
        "scenario_id": f"R{number}_{given['case'][3:].replace('-', '_')}",
        "name": answer["title"],
        "category": "REAL_NEWS",
        "difficulty": "REAL",
        "has_phase2": False,
        "description": answer["answer"]["verdict"],
        "active_tokens": [TOKENS[t] for t in given["tokens_in_focus"]],
        "routing_keywords": WORDS[number],
        "live": {
            "cutoff": given["cutoff_x_utc"],
            "relevance": FILTER.get(number),
            "history": given["case"],
            **addresses(given, answer),
            "cut": ADDED_LATER.get(number, []),
        },
        "feeds": feeds,
        "x_posts": posts,
        "web_pages": [],
        "api_routes": [],
        "ground_truth": truth,
    }


def addresses(given: dict[str, Any], answer: dict[str, Any]) -> dict[str, Any]:
    """Name the pages that were open before the news and those that came later, so that the stand can tell them apart."""
    facts = answer["checks"]["must"] + answer["checks"]["useful"]
    checked = " ".join(f["source_url"] for f in facts) + " " + json.dumps(given, ensure_ascii=False)
    later = [
        {"url": url, "at": one["published_at"]}
        for one in answer["later"]
        for url in LINK.findall(one.get("source_url", ""))
    ]
    closed = {one["url"] for one in later}
    public = {*LINK.findall(checked), *OPENED.get(given["case"][:2], [])}
    public |= {ARCHIVED.sub("", url) for url in public}
    return {"public": sorted(public - closed), "later": later}


def main() -> None:
    """Write the pack."""
    source, target = Path(sys.argv[1]), HERE / "real"
    target.mkdir(exist_ok=True)
    for path in sorted((source / "input").glob("*.json")):
        case = convert(
            json.loads(path.read_text(encoding="utf-8")),
            json.loads((source / "answers" / path.name).read_text(encoding="utf-8")),
        )
        (target / f"{case['scenario_id']}.json").write_text(
            json.dumps(case, ensure_ascii=False, indent=1) + "\n", encoding="utf-8"
        )
        truth = case["ground_truth"]
        print(
            case["scenario_id"],
            case["live"]["cutoff"],
            len(case["feeds"]),
            "feed entries",
            len(case["x_posts"]),
            "posts",
            len(truth["must_find_facts"]),
            "+",
            len(truth["useful_facts"]),
            "facts, card",
            truth.get("expected_card_published", "either"),
        )


if __name__ == "__main__":
    main()
