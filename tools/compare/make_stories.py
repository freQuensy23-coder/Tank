import argparse
import base64
import json
import math
import random
import re
from datetime import timedelta
from pathlib import Path

import make_cases
from make_cases import MINUTE, Market, config, shown

from scripts import DIMENSIONS, LAYERS, activity, at, claims_of, message, minutes, taken

STATES = [
    "RUMOR",
    "PROPOSED",
    "APPROVED",
    "SIGNED",
    "DEPLOYED",
    "LIVE",
    "MONEY_FLOWING",
    "COMPATIBLE",
    "IN_DEVELOPMENT",
    "BUILT",
    "SUBMITTED",
    "MATERIAL_USAGE",
    "ECONOMIC_FLOW",
    "CANCELLED",
    "REVERSED",
    "REJECTED",
    "PAUSED",
]
CLASSES = ("PRIMARY_FACT", "PRIMARY_FACT", "SECONDARY_REPORT", "SOCIAL_LEAD", "RUMOR", "TECHNICAL")
KINDS = ("FACT", "STATE", "STATE", "NUMBER", "RELATION", "TIMESTAMP", "MECHANISM", "MILESTONE")
SIDES = ("SOURCE_SIDE_SUPPORT", "COUNTERPARTY_ADOPTION", "BOTH", "NONE")
LEVELS = ("LOW", "MEDIUM", "HIGH")
FRESHNESS = ("FRESH", "FRESH", "NORMAL", "MEDIUM", "POOR", "OLD", "STALE")
GRADES = ("LOW", "MATERIAL", "MAJOR", "MAJOR", "STRUCTURAL_SHOCK", "STRUCTURAL_SHOCK")
STARTS = ("NOW", "NOW", "DAYS", "WEEKS", "MONTHS", "YEARS", "UNKNOWN")
RAMPS = ("ONE_OFF", "STEP", "GRADUAL", "RECURRING", "CONDITIONAL")
MECHANISMS = [
    "BUYBACK",
    "BURN",
    "STAKING_REWARD",
    "FEE_SHARE",
    "GAS",
    "COLLATERAL",
    "REQUIRED_LOCK",
    "NONE",
    "UNKNOWN",
]
INTEGRATION = [
    "COMPATIBLE",
    "IN_DEVELOPMENT",
    "BUILT",
    "SUBMITTED",
    "APPROVED",
    "LIVE",
    "LIVE",
    "MATERIAL_USAGE",
    "ECONOMIC_FLOW",
]
CHAINS = ("DIRECT", "INDIRECT", "NARRATIVE_ONLY", "UNKNOWN", None)
WINDOWS = ("W15M", "W1H", "W4H", "W24H", None)
NUMBERS = {
    "deriv.native_oi_chg_pct": (-5, 5),
    "liq.depth_p1_vs_pre": (0, 2),
    "liq.spread_ratio": (0, 3),
    "price.vs_anchor_pct": (-3, 3),
    "spot.cohort.cwb_buy": (0, 1),
    "spot.cohort.cwb_sell": (0, 1),
}
WORDS = {
    "dc.class": ("NEW_LONGS", "NEW_SHORTS", "SHORT_COVERING", "LONG_UNWIND", "MIXED", "NEUTRAL"),
    "deriv.funding_vs_normal": ("ABOVE", "NORMAL", "BELOW"),
    "deriv.native_oi_vs_normal": ("ABOVE", "NORMAL", "BELOW"),
    "deriv.oi_class": ("RISING", "FALLING", "FLAT"),
    "event.contradiction_fatal": (True, False),
    "event.state": ("LIVE", "PROPOSED", "CANCELLED", "APPROVED"),
    "mt.divergence_state": ("NONE", "SPOT_LED", "PERP_LED"),
    "mt.move_class": ("BREAKOUT", "DRIFT", "FLAT", "SPIKE"),
    "price.close_vs_level": ("ABOVE", "BELOW"),
    "price.repricing_band": ("NONE", "SMALL", "PARTIAL", "FULL"),
    "spot.classification": ("ACCUMULATION", "DISTRIBUTION", "BALANCED", "UNKNOWN"),
    "spot.cohort.direction": ("BUY", "SELL", "FLAT"),
}
OPERATORS = ("==", "!=", ">", ">=", "<", "<=")


def short(moment):
    return shown(moment).replace(".000000Z", "Z")


class Prices(dict):
    def __init__(self, seed, start):
        super().__init__()
        self.chance, self.price, self.start = random.Random(seed), {}, start

    def pair(self, name):
        base = self.price.setdefault(name, 10 ** self.chance.uniform(-1, 3))
        opened = base
        closed = base * math.exp(self.chance.gauss(0, 0.006))
        high = max(opened, closed) * (1 + self.chance.uniform(0, 0.004))
        low = min(opened, closed) * (1 - self.chance.uniform(0, 0.004))
        self.price[name] = closed
        return opened, high, low, closed, 10 ** self.chance.uniform(3, 6) / closed

    def __missing__(self, name):
        self[name] = made = Candles(self, name)
        return made


class Candles(dict):
    def __init__(self, prices, name):
        super().__init__()
        self.prices, self.name = prices, name

    def __missing__(self, moment):
        self[moment] = made = self.prices.pair(self.name)
        return made


class Story:
    def __init__(self, seed, registry, news):
        self.chance, self.registry, self.news = random.Random(seed), registry, news
        self.now, self.steps, self.items, self.pages, self.cited = 0.0, [], [], [], []
        self.watches, self.events, self.count, self.used = [], [], 0, set()
        self.start = at("2026-10-05T00:00:00") + self.chance.randrange(15 * 1440) * MINUTE
        self.token = self.chance.choice(registry["tokens"])
        self.others = [row["token_id"] for row in registry["tokens"] if row is not self.token]

    @property
    def key(self):
        return self.token["token_id"]

    def one(self, *values):
        return self.chance.choice(values)

    def likely(self, part):
        return self.chance.random() < part

    def step(self, tool, arguments, wait=(0.2, 3), unless=None):
        self.count += 1
        self.now = round(self.now + self.chance.uniform(*wait), 2)
        name = unless or f"{tool}_{self.count}"
        step = {"at": minutes(self.now), "tool": tool, "arguments": arguments, "name": name}
        self.steps.append(step | ({"again": True} if unless else {}))
        return name

    def moment(self, back=0.0):
        return shown(self.start + (self.now - back) * MINUTE)

    def item(self, session, kind="NEW_ITEM", like=None):
        self.now = round(self.now + self.chance.uniform(0.5, 6), 2)
        words = [self.token["symbol"], self.token["name"], self.token["project"]]
        fitting = [row for row in self.news if any(word.lower() in row["text"].lower() for word in words)]
        row = like or self.chance.choice(fitting if fitting and self.likely(0.8) else self.news)
        while row["text"] in self.used:
            row = self.news[(self.news.index(row) + 1) % len(self.news)]
        self.used.add(row["text"])
        number = len(self.items)
        seen = self.start + self.now * MINUTE
        published = self.one("EXACT", "EXACT", "DAY", None)
        stamp = short(seen - self.one(1, 4, 30, 200, 2000) * MINUTE)
        if published == "DAY":
            stamp = stamp[:10] + "T00:00:00Z"
        self.items.append(
            {
                "ref": f"i{number}",
                "known_at": shown(seen),
                "source_id": row["source_id"],
                "external_id": f"{row['external_id']}#{number}",
                "feed": row["feed"],
                "url": row["url"],
                "title": row["title"],
                "body": row["text"],
                "meta": {name: row[name] for name in ("source_class", "source_name", "author")},
                "observed_at": shown(seen),
                "published_at": stamp if published else None,
                "published_precision": published,
            }
        )
        if session is not None:
            self.steps.append({"at": minutes(self.now), "session": session})
        self.steps.append(message(self.now, number, kind))
        return row

    def quote(self, row):
        parts = [part.strip() for part in re.split(r"(?<=[.!?])\s+|\n+", row["text"]) if len(part) > 25]
        text = self.chance.choice(parts) if parts else row["title"] or "nothing"
        words = text.split(" ")
        if len(words) > 6 and self.likely(0.5):
            first = self.chance.randrange(len(words) - 4)
            text = " ".join(words[first : first + self.chance.randrange(3, 30)])
        change = self.chance.random()
        if change < 0.04:
            return text.upper()
        if change < 0.08:
            return text.replace(" ", "  ")
        if change < 0.12:
            return "\u201c" + text.replace("'", "\u2019") + "\u201d"
        if change < 0.16:
            return text[: len(text) // 2] + "..." + text[len(text) // 2 + 3 :]
        if change < 0.2:
            return "A sentence that is in no source."
        if change < 0.22:
            return ""
        return text[:600]

    def sound(self, row):
        parts = [part.strip() for part in row["text"].split("\n") if len(part.strip()) > 25]
        quote = " ".join((parts or [row["text"]])[0].split(" ")[:20])
        return {
            "type": "STATE",
            "subject": self.token["project"],
            "predicate": "is live on",
            "object": "Ethereum mainnet",
            "state_claim": self.one("LIVE", "LIVE", "MONEY_FLOWING", "APPROVED"),
            "directionality": self.one("SOURCE_SIDE_SUPPORT", "BOTH"),
            "evidence_class": "PRIMARY_FACT",
            "quote": quote,
            "verified": True,
        }

    def evidence(self, most=5):
        return {"$claims": [self.events[-1] if self.events else "none", self.chance.randrange(1, most)]}

    def claim(self, row, numbers=()):
        found = {
            "type": self.one(*KINDS),
            "subject": self.token["project"],
            "predicate": self.one("launches", "is live on", "rejects", "pays"),
            "object": self.one("a new market", "Ethereum mainnet", "$3.1 billion", "fees to holders"),
            "state_claim": self.one(None, None, *STATES),
            "directionality": self.one(*SIDES),
            "evidence_class": self.one(*CLASSES),
            "quote": self.quote(row),
            "verified": self.likely(0.75),
        }
        if not found["verified"] and self.likely(0.7):
            found["verification_missing"] = self.one("No second source", None)
        if numbers and self.likely(0.15):
            found["approval_dependency"] = {
                "scope": self.one("EVENT", "TOKEN"),
                "token_ids": [self.key],
                "claim_ids": [self.chance.choice(numbers)],
            }
        if self.likely(0.1):
            item = self.last_item()
            found["evidence"] = [{"item_id": item, "quote": self.quote(row)}]
        return found

    def last_item(self):
        reads = [step["name"] for step in self.steps if step.get("tool") == "get_item"]
        return taken(reads[-1], "item_id") if reads else "ITM-unknown"

    def public(self):
        precision = self.one("EXACT", "EXACT", "HOUR", "DAY")
        value = self.moment(self.one(0, 3, 20, 90, 700, 3000, -10))
        if precision == "DAY" and self.likely(0.6):
            value = value[:10]
        return {
            "value": value,
            "precision": precision,
            "basis": self.one("Time of the post", "Seen now"),
            "quote": None,
        }

    def record(self, row, sound=False, unless=None):
        claims = [self.claim(row) for _ in range(self.chance.randrange(0 if sound else 1, 6))]
        if sound:
            claims = [self.sound(row), *claims]
        name = self.one("Hook Labs", "Tempo") if sound else self.one("Hook Labs", "BlackRock", "Visa")
        tokens = [self.key] + ([self.chance.choice(self.others)] if self.likely(0.25) else [])
        given = {
            "is_event": sound or not self.likely(0.15),
            "statement": f"{self.token['project']}: {(row['title'] or 'News')[:200]}",
            "certainty": self.one(*LEVELS, "HIGH"),
            "certainty_reason": self.one("The project itself announced it", "Only a report"),
            "entities": [
                {"entity_id": self.token["entity_id"], "role": "ACTOR"},
                {"name": name, "role": "COUNTERPARTY"},
            ],
            "token_ids": tokens,
            "event_time": self.one(
                {"value": None, "precision": "UNKNOWN", "quote": None},
                {"value": self.moment(5), "precision": "EXACT", "quote": self.quote(row)},
                {"value": self.moment(60)[:10], "precision": "BUCKET_1D", "quote": None},
                {"value": self.moment(200), "precision": "BUCKET_1H", "quote": None},
            ),
            "public_at": self.public(),
            "freshness": self.one(*FRESHNESS),
            "claims": claims,
            "next_milestone": self.milestone() if self.likely(0.3) else None,
            "checked_sources": self.one([], [row["url"]], [row["url"], "S16"]),
        }
        if self.likely(0.6):
            given["timing_confidence"] = self.one(*LEVELS, None)
        if not given["is_event"]:
            given["no_event_reason"] = "Old news"
        name = self.step("record_event", given, unless=unless)
        self.events += [name] if name not in self.events else []
        self.cited = claims_of(name, *range(3))
        return name

    def milestone(self):
        due = shown(self.start + (self.now + self.chance.uniform(-20, 400)) * MINUTE)
        return {
            "kind": self.one("The vote ends", "First market opens"),
            "due_at": self.one(due, due, due[:10]),
            "source_id": self.one(*["S16", "S23", "S01"] * 5, "S99"),
        }

    def assess(self, sound=False, unless=None):
        dims = {}
        for name in DIMENSIONS:
            value = self.chance.randrange(6, 11) if sound or self.likely(0.6) else self.chance.randrange(11)
            value = None if self.likely(0.1) else value
            dims[name] = {
                "value": value,
                "reason": "NOT_SUPPORTED" if value is None and (sound or self.likely(0.9)) else None,
                "rationale": f"Why {name}",
                "evidence": self.evidence() if value and (sound or self.likely(0.95)) else [],
            }
            if self.likely(0.1):
                dims[name]["proposed_by"] = self.one("LLM", "RULE", None)
        found = {
            "dims": dims,
            "class": self.one(*GRADES[2:]) if sound else self.one(*GRADES),
            "class_reasons": self.one(None, [], ["A new product"]),
            "impact_horizon": {
                "impact_start": self.one(*STARTS[2:]) if sound else self.one(*STARTS),
                "ramp_shape": self.one(*RAMPS),
                "dependencies": self.one([], ["Adoption"], ["Adoption", "A vote"]),
                "time_to_materiality": "Several weeks",
                "timing_confidence": self.one(*LEVELS),
            },
        }
        if self.likely(0.7):
            found["capture_chains"] = [self.chain(self.evidence())]
        return self.step("set_assessment", {"assessment": found}, unless=unless)

    def chain(self, evidence):
        def number(unit):
            return activity(self.one(None, "2000000", 3.5e9, 0, "1.25"), unit)

        return {
            "token_id": self.key,
            "headline_activity": number("USD"),
            "eligible_activity": number("USD"),
            "effective_fees": number("USD"),
            "protocol_capture": number("USD"),
            "token_mechanism": {
                "type": self.one(*MECHANISMS),
                "active": self.likely(0.6),
                "conditional_on": self.one(None, "A vote"),
                "evidence": evidence,
            },
            "token_flow_annual_usd": number("USD"),
            "token_flow_pct_mcap": activity(self.one(None, "2.5", 0.1), "PCT"),
            "capture_score": self.one(None, 2, 5, 8, 9.5),
            "capture_class": self.one(*CHAINS),
        }

    def edges(self, sound=False, unless=None):
        used = self.chance.sample(LAYERS, 1 if sound else self.chance.randrange(1, 4))
        entities = {row["token_id"]: row["entity_id"] for row in self.registry["tokens"]}
        edges = []
        for number, layer in enumerate(used):
            token = self.key if number == 0 else self.chance.choice(self.others)
            score = self.one(2, 4, 5, 6.5, 7, 8, 9)
            edges.append(
                {
                    "entity_id": entities[token],
                    "token_id": token,
                    "role": "PRIMARY" if number == 0 else self.one("SECONDARY", "COMPETITOR", "LOSER"),
                    "layer": layer,
                    "direction": "NEGATIVE" if self.likely(0.2) and not sound else "POSITIVE",
                    "causal_chain": "The product brings users to the protocol",
                    "integration_state": "LIVE" if self.likely(0.6) else self.one(*INTEGRATION, None),
                    "directionality": self.one(*SIDES),
                    "exposure_score": self.one(3, 5) if sound else score,
                    "edge_certainty": self.one(*LEVELS, "HIGH"),
                    "evidence": self.evidence(),
                    "credibility_reasons": self.one(None, ["Written by the project itself"]),
                }
            )
        given = {
            "edges": edges,
            "layer_reasons": dict.fromkeys(LAYERS, "No direct link in the text"),
            "layer_statuses": {name: self.one("NONE", "UNKNOWN") for name in LAYERS if name not in used},
        }
        if sound or self.likely(0.8):
            given["no_credible_secondary_reason"] = "No partner is named in the text"
        return self.step("set_beneficiaries", given, unless=unless)

    def card(self, kind):
        given = {
            "kind": kind,
            "what": self.one("The project launched a market.", "The plan is <b>live</b> & *open*_1_."),
            "verdict": self.one("Watch the market", "Buyers lead [spot](x)", ""),
            "why": self.one([], ["The product is new"], ["Fees can grow", "a < b", "Third\nline"]),
        }
        if kind == "PRELIMINARY" or self.likely(0.3):
            given["unconfirmed"] = self.one("No vote yet", None, "Volume is open")
        return self.step("publish_card", given)

    def leaf(self):
        if self.likely(0.55):
            name = self.chance.choice(list(NUMBERS))
            low, high = NUMBERS[name]
            found = {
                "metric": name,
                "op": self.one(*OPERATORS),
                "value": round(self.chance.uniform(low, high), 2),
            }
        else:
            name = self.chance.choice(list(WORDS))
            words = WORDS[name]
            found = {"metric": name, "op": self.one("==", "!="), "value": self.chance.choice(words)}
            if self.likely(0.35):
                found |= {"op": "in", "value": list(words[:2])}
        if self.likely(0.6):
            found["window"] = self.one(*WINDOWS)
        if self.likely(0.5):
            found["persist_count"] = self.one(1, 2, 3, None)
        return found

    def watch(self):
        if self.watches and self.likely(0.25):
            name = self.chance.choice(self.watches)
            return self.step(
                "set_watch_condition", {"action": "DISARM", "cond_id": taken(name, "condition", "cond_id")}
            )
        given = {"action": "ARM", "expires_in_hours": self.one(1, 3, 24)}
        if self.likely(0.25):
            due = shown(self.start + (self.now + self.chance.uniform(-3, 55)) * MINUTE)
            given |= {"review_at": due, "review_question": "Did volume move?"}
        else:
            count = self.one(1, 1, 2, 3)
            given |= {
                "token_id": self.key,
                "text": self.one("The price moves", "Buyers lead"),
                "conditions": [self.leaf() for _ in range(count)],
            }
            window = self.one(*WINDOWS)
            for leaf in given["conditions"] if self.likely(0.85) else ():
                leaf["window"] = window
        name = self.step("set_watch_condition", given)
        self.watches.append(name)
        return name

    def observe(self, row):
        given = {
            "link": self.one("CORROBORATION", "STATE_UPDATE", "STATE_UPDATE", "DENIAL", "CONTRADICTION"),
            "claims": [self.claim(row, self.cited) for _ in range(self.chance.randrange(1, 4))],
            "public_at": self.public(),
            "freshness": self.one(*FRESHNESS),
        }
        if self.likely(0.3) and self.cited:
            given["claims"][0]["supersedes_claim_ids"] = [self.cited[0]]
        if self.likely(0.5):
            given |= {"certainty": self.one(*LEVELS, None), "certainty_reason": self.one("Same author", None)}
        if self.likely(0.2):
            given["milestone_outcome"] = {"outcome": "The vote passed", "quote": self.quote(row)}
        return self.step("add_observation", given)

    def read(self, row):
        words = self.chance.choice((row["title"] or row["text"] or "x").split() or ["x"])
        tool, arguments = self.one(
            ("get_item", {}),
            ("get_event", {}),
            ("get_registry", {"token_id": self.key}),
            (
                "get_registry",
                {"name": self.one(self.token["name"], self.token["symbol"], "Circle", "nobody")},
            ),
            ("get_registry", {"entity_id": self.chance.choice(self.registry["entities"])["entity_id"]}),
            ("list_open_events", {"token_id": self.key, "days": self.one(1, 7, 90)}),
            ("list_open_events", {"entity_id": self.token["entity_id"]}),
            ("list_open_events", {"query": words}),
            ("get_token_facts", {"token_id": self.key}),
            ("search_tank_items", {"query": words, "days": self.one(1, 30, None)}),
            ("get_decision", {"token_id": self.key}),
            ("fetch_page", {"url": self.page(row)}),
        )
        return self.step(tool, arguments)

    def page(self, row):
        url = f"https://example.org/{len(self.pages)}/{self.one('news', 'a b', 'post?id=1#part')}"
        body = f"<html><head><title>{row['title']}</title></head><body><script>x()</script><article>"
        body += (
            "".join(f"<p>{part}</p>" for part in row["text"].split("\n")[:40]) + "</article></body></html>"
        )
        shape = self.one("html", "html", "text", "missing", "error", "moved", "empty")
        page = {"url": url, "status": 200, "headers": {"content-type": "text/html; charset=utf-8"}}
        if shape == "text":
            page["headers"] = {"content-type": "text/plain"}
            body = row["text"]
        elif shape == "error":
            page["status"] = self.one(403, 404, 500)
        elif shape == "empty":
            body = ""
        elif shape == "moved":
            page |= {"status": 301, "headers": {"location": url + "/there"}}
            there = {"url": url + "/there", "status": 200, "headers": {"content-type": "text/html"}}
            self.pages.append(there | {"body": base64.b64encode(body.encode()).decode()})
        if shape != "missing":
            self.pages.append(page | {"body": base64.b64encode(body.encode()).decode()})
        return url

    def market(self):
        tokens = [self.key] + ([self.chance.choice(self.others)] if self.likely(0.1) else [])
        return self.step("get_market_truth", {"token_ids": tokens})

    def session(self, name):
        row = self.item(name)
        self.step("get_item", {})
        for _ in range(self.chance.randrange(3)):
            self.read(row)
        tried = self.record(row) if self.likely(0.35) else None
        self.record(row, sound=True, unless=tried)
        if self.likely(0.3):
            self.card("PRELIMINARY")
        for make in (self.assess, self.edges):
            tried = make() if self.likely(0.4) else None
            make(sound=True, unless=tried)
        self.market()
        self.step("get_decision", {"token_id": self.key})
        self.card(self.one("FULL", "FULL", "PARTIAL"))
        for _ in range(self.chance.randrange(4, 12)):
            self.act(row)
        return row

    def act(self, row):
        self.now += self.one(0, 1, 5, 20, 60)
        kind = self.chance.random()
        if kind < 0.25:
            self.watch()
        elif kind < 0.4:
            self.read(row)
        elif kind < 0.55:
            later = self.item(None, "ITEM_ADDED")
            self.observe(later)
        elif kind < 0.62:
            given = self.milestone() | {"due_at": shown(self.start + (self.now + 30) * MINUTE)}
            arguments = {
                "milestone": given["kind"],
                "due_at": given["due_at"],
                "source_id": given["source_id"],
            }
            self.step("schedule_milestone", arguments)
        elif kind < 0.7:
            self.assess()
        elif kind < 0.75:
            self.edges()
        else:
            self.market()
            if self.likely(0.8):
                self.step("get_decision", {"token_id": self.key})
            self.card(self.one("UPDATE", "UPDATE", "UPDATE", "FULL", "PRELIMINARY"))

    def told(self):
        self.session("1")
        if self.likely(0.6):
            first = self.events[0]
            row = self.session("2")
            if self.likely(0.6):
                self.step("merge_into", {"event_id": taken(first, "event_id")})
                self.step("get_event", {})
                self.observe(row)
            self.now += 1
            self.steps.append({"at": minutes(self.now), "session": "1"})
            self.step("get_event", {})
            self.market()
            self.card("UPDATE")
        self.step("get_event", {}, (30, 90))
        return self.now


class Dirt:
    def __init__(self, chance, end):
        self.chance, self.end = chance, end
        self.gaps, self.part = {}, chance.choice((0, 0, 0.002, 0.02))
        self.missing = chance.sample(
            ("BOOK", "LIQUIDATION", "FLOW_BAR", "READING", "KLINE"), chance.choice((0, 0, 0, 1))
        )
        self.metric = chance.choice(
            (None, None, None, "MARK", "INDEX", "FUNDING_ESTIMATE", "VOLUME_24H", "OI")
        )
        self.received = chance.random() < 0.3

    def gap(self, key):
        if key not in self.gaps:
            first = self.end - self.chance.uniform(0, 1600) * MINUTE
            length = self.chance.choice((0, 0, 0, 3, 30, 300)) * MINUTE
            self.gaps[key] = shown(first), shown(first + length)
        return self.gaps[key]

    def keeps(self, entry):
        series, row = entry["series"], entry["row"]
        if series in self.missing or self.metric and row.get("metric") == self.metric:
            return False
        first, last = self.gap((series, row["instrument_id"]))
        return not first <= entry["known_at"] < last

    def spoil(self, entry):
        series, row = entry["series"], entry["row"]
        if self.received and row.get("metric") in ("OI", "VOLUME_24H") and row["source"].startswith("rest:"):
            row["source"] += "@received"
        if self.chance.random() >= self.part:
            return entry
        if series in ("KLINE", "FLOW_BAR") and self.chance.random() < 0.5:
            row["complete"] = False
            if series == "FLOW_BAR":
                row["gap_reason"] = "DISCONNECT"
        elif series == "KLINE":
            row |= {"volume_usd": None, "quote_usd_rate": None}
        elif series == "BOOK":
            row |= self.chance.choice(({"integrity_ok": False}, {"second_path_confirmed": False}))
        elif row.get("metric") == "OI":
            row.pop("value_usd", None)
        return entry


class Rows(Market):
    def __init__(self, seed, story, end):
        super().__init__(Prices(seed, end), seed, end, story.start, depth=story.one(0.2, 1, 20))
        length = max(int(story.now), 30)
        first = story.chance.randrange(max(length // 2, 1))
        drift = story.one(0, 0.00002, 0.0002, 0.0008, -0.0002, -0.0008)
        lean = 0.6 if drift > 0 else 0.35 if drift < 0 else None
        self.moves = [(story.start, story.start + first * MINUTE, 0, None)]
        self.moves.append((story.start + first * MINUTE, story.start + (first + 90) * MINUTE, drift, lean))

    def fill(self, story):
        chance = story.chance
        own = [row for row in story.registry["instruments"] if row["token_id"] == story.key]
        spots = [row["instrument_id"] for row in own if row["market_type"] == "SPOT"]
        perps = [row["instrument_id"] for row in own if row["market_type"] != "SPOT"]
        symbol, places = story.token["symbol"], 5
        for name in chance.sample(spots, min(chance.choice((0, 1, 2, 2, 3)), len(spots))):
            closes = self.bars(story.key, symbol, name, 1, places, True)
            self.books(story.key, name, closes, places)
            self.volumes(story.key, name, f"{name.split(':')[0]}.spot.ticker", closes)
        for name in chance.sample(perps, min(chance.choice((0, 1, 2, 2)), len(perps))):
            closes = self.bars(story.key, symbol, name, 2, places, True)
            self.derivatives(story.key, name, closes, places)
            self.liquidations(story.key, name, closes, places)
        self.moves = []
        for token, short in (("bitcoin:BTC", "BTC"), ("ethereum:ETH", "ETH")):
            if token != story.key and chance.random() < 0.85:
                self.bars(token, short, f"binance:spot:{short}USDT", 1, 2, False)
        dirt = Dirt(chance, self.end)
        return [dirt.spoil(row) for row in self.rows if not self.old(row) and dirt.keeps(row)]

    def old(self, entry):
        if entry["series"] not in ("BOOK", "READING") or entry["known_at"] > shown(
            self.end - timedelta(hours=9)
        ):
            return False
        metric = entry["row"].get("metric") or ""
        return not metric.startswith("FUNDING") and int(entry["known_at"][14:16]) % 5 > 0


def supplies(story, end):
    chance, found = story.chance, []
    kinds = [
        row for row in make_cases.supply(story.key, end, story.start - 90 * MINUTE) if chance.random() < 0.7
    ]
    found += kinds
    if kinds and chance.random() < 0.4:
        found += make_cases.supply(story.key, end, story.start + 5 * MINUTE)[:1]
    return found


def story_case(seed, registry, documents, news):
    story = Story(seed, registry, news)
    length = story.told()
    end = story.start + (int(min(length, 600)) + 1) * MINUTE
    hours = story.one(4, 12, 28, 28, 28)
    make_cases.HISTORY = timedelta(hours=max(hours, 28))
    make_cases.FLOW = timedelta(hours=hours)
    market = Rows(seed, story, end)
    rows = market.fill(story)
    if hours < 28:
        rows = [row for row in rows if row["known_at"] > shown(end - timedelta(hours=hours))]
    return {
        "version": 1,
        "case_id": f"story-{seed}",
        "cutoff": shown(story.start + (int(length) + 2) * MINUTE),
        "quiet_after": None,
        "lenient": True,
        "registry": registry,
        "config": documents,
        "sheets": {story.key: f"# {story.token['project']}\n\nA fact sheet.\n"} if story.likely(0.5) else {},
        "items": story.items,
        "pages": story.pages,
        "market": rows,
        "supply": supplies(story, end),
        "steps": [{**step, "at": shown(story.start + step["at"])} for step in story.steps],
    }


def main():
    parser = argparse.ArgumentParser(description="Make random comparison stories of stored news texts.")
    parser.add_argument("items", type=Path, help="the raw index of the supplementary captures")
    parser.add_argument("folder", type=Path)
    parser.add_argument("--first", type=int, default=1)
    parser.add_argument("--count", type=int, default=10)
    options = parser.parse_args()
    registry, documents = config()
    news = [json.loads(line) for line in options.items.read_text().splitlines()]
    news = [row for row in news if row["text"] and len(row["text"]) > 80]
    options.folder.mkdir(parents=True, exist_ok=True)
    for seed in range(options.first, options.first + options.count):
        case = story_case(seed, registry, documents, news)
        target = options.folder / f"{case['case_id']}.json"
        target.write_text(json.dumps(case, ensure_ascii=False, separators=(",", ":")))
        print(
            target.name,
            len(case["steps"]),
            "steps",
            len(case["market"]),
            "rows",
            target.stat().st_size,
            flush=True,
        )


if __name__ == "__main__":
    main()
