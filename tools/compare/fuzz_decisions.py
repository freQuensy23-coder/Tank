import argparse
import gzip
import io
import json
import random
import re
from pathlib import Path

import python_world

MOVES = [
    "SPOT_LED_ACCUMULATION",
    "ORGANIC_MIXED",
    "PASSIVE_SPOT_ABSORPTION",
    "PERP_LED_CHASE",
    "SHORT_SQUEEZE",
    "PRICE_MARKUP_FAKE_OI",
    "SELL_SIDE_ABSORPTION",
    "DISTRIBUTION",
    "LIQUIDITY_VACUUM",
    "REAL_MARKET_FRAGMENTATION",
    "UNKNOWN",
]
GUIDED = {
    ("market_truth", "data_confidence", "class"): ("HIGH", "HIGH", "HIGH", "MEDIUM", "LOW"),
    ("market_truth", "move_class"): MOVES,
    ("market_truth", "relative", "repricing_band"): (
        "NEGATIVE",
        "UNPRICED",
        "EARLY",
        "PARTIAL",
        "HEAVY",
        None,
    ),
    ("market_truth", "relative", "market_context"): ("NEUTRAL", "NEUTRAL", "TAILWIND", "HEADWIND", "STRESS"),
    ("market_truth", "liquidity", "liquidity_state"): ("NORMAL", "NORMAL", "THIN", None),
    ("market_truth", "divergence", "state"): ("ABSORPTION_CONFIRMED", "CONFIRMED", "NONE", None),
    ("event", "lifecycle"): ("MONITORING", "MONITORING", "MONITORING", "INVALIDATED"),
    ("event", "event_state"): ("LIVE", "APPROVED", "PROPOSED", "MONEY_FLOWING"),
    ("event", "state_verified"): (True, True, False),
    ("event", "contradictions"): (
        [],
        [],
        [],
        [{"type": "UNRESOLVED"}],
        [{"type": "FATAL", "resolved_at": "x"}],
    ),
    ("assessment", "class"): ("MATERIAL", "MAJOR", "STRUCTURAL_SHOCK"),
    ("beneficiary", "role"): ("PRIMARY", "PRIMARY", "SECONDARY", "LOSER", "COMPETITOR"),
    ("beneficiary", "capture_class"): ("DIRECT", "DIRECT", "INDIRECT", "NARRATIVE_ONLY", None),
    ("beneficiary", "credible"): (True, True, True, False),
    ("beneficiary", "exposure_score"): (5, 8, 10),
}
DIRECTIONS = ("BUY", "BUY", "SELL", "FLAT")
PARTS = ("event", "assessment", "beneficiary", "market_truth")
CONDITION_METRICS = ("price.close_vs_level", "spot.cohort.direction", "mt.divergence_state")


def lines(path):
    text = gzip.decompress(path.read_bytes()).decode() if path.suffix == ".gz" else path.read_text()
    return [json.loads(line) for line in text.split("\n") if line]


def records(folder):
    event = lines(folder / "event.jsonl")[-1]
    grades, edges = lines(folder / "assessments.jsonl"), lines(folder / "beneficiary_edges.jsonl")
    for truth in lines(folder / "market_truth.jsonl.gz"):
        for edge in edges:
            if grades and edge["token_id"] == truth["token_id"]:
                yield {
                    "event": event,
                    "assessment": grades[-1],
                    "beneficiary": edge,
                    "market_truth": truth,
                    "open_call": None,
                    "conditions": None,
                }


def bundles(folder):
    import zstandard

    for path in sorted(folder.glob("*.zst")):
        with path.open("rb") as file, zstandard.ZstdDecompressor().stream_reader(file) as stream:
            bundle = json.load(io.TextIOWrapper(stream))
        for truth in bundle["market_truth"]:
            for edge in bundle["beneficiary_edges"]:
                if edge["token_id"] == truth["token_id"] and bundle.get("ems"):
                    yield {
                        "event": bundle["event"],
                        "assessment": bundle["ems"],
                        "beneficiary": edge,
                        "market_truth": truth,
                        "open_call": None,
                        "conditions": None,
                    }


def leaves(value, path=()):
    if isinstance(value, dict):
        for name, item in value.items():
            yield from leaves(item, (*path, name))
    elif isinstance(value, list):
        for number, item in enumerate(value[:6]):
            yield from leaves(item, (*path, number))
    yield path, value


def shape(path):
    return tuple("[]" if isinstance(part, int) else part for part in path)


class Fuzz:
    def __init__(self, seed, seeds, code):
        self.chance, self.seeds, self.known = random.Random(seed), seeds, {}
        self.found = {}
        self.names = sorted(set(re.findall(r'"([a-z][a-z0-9_]+)"', code)))
        self.words = sorted(set(re.findall(r'"([A-Z][A-Z0-9_]{2,})"', code)))
        for given in seeds:
            for path, value in leaves({part: given[part] for part in PARTS}):
                if not isinstance(value, (dict, list)):
                    self.known.setdefault(shape(path), set()).add(value)
        self.known = {path: sorted(values, key=repr) for path, values in self.known.items()}

    def value(self, path, old):
        chance = self.chance
        if chance.random() < 0.12:
            return None
        if isinstance(old, bool):
            return not old
        if isinstance(old, str) and old in self.words or old is None and chance.random() < 0.5:
            return chance.choice(self.words)
        if isinstance(old, (int, float)):
            return chance.choice((0, 1, -1, old * 2, -old, old * 0.5, 8, 10, 0.5, 0.05))
        return chance.choice(self.known.get(shape(path), [None]))

    def places(self, part, value):
        found = self.found.get(id(value))
        if found is None:
            found = self.found[id(value)] = [
                (part, *path)
                for path, leaf in leaves(value)
                if path and not isinstance(leaf, (dict, list)) and any(name in self.names for name in path)
            ]
        return found

    def change(self, given, places):
        path = self.chance.choice(self.chance.choice(places))
        place = given
        try:
            for part in path[:-1]:
                place = place[part]
            old = place[path[-1]]
        except (KeyError, IndexError, TypeError):
            return
        if self.chance.random() < 0.08 and isinstance(place, dict):
            del place[path[-1]]
        else:
            place[path[-1]] = self.value(path, old)

    def level(self, truth):
        relative = truth.get("relative") or {}
        price = (relative.get("anchor") or {}).get("ref_price")
        return self.chance.choice((price, "1.5", None))

    def extra(self, given):
        chance, token = self.chance, given["beneficiary"].get("token_id")
        if chance.random() < 0.4:
            given["open_call"] = {
                "call_id": "CAL-1",
                "event_id": given["event"].get("event_id"),
                "token_id": token,
                "entry_ref_price": self.level(given["market_truth"]),
                "invalidation_price": self.level(given["market_truth"]),
                "opened_at": given["market_truth"].get("cutoff"),
                "status": "OPEN",
            }
        if chance.random() < 0.4:
            given["conditions"] = [self.condition() for _ in range(chance.randrange(1, 4))]

    def condition(self):
        chance = self.chance
        metric = chance.choice(CONDITION_METRICS)
        leaf = {
            "metric": metric,
            "op": chance.choice(("<", "==", ">")),
            "value": chance.choice(("SELL", "BUY", "7.2")),
        }
        return {
            "cond_id": f"CND-{chance.randrange(9)}",
            "role": chance.choice(("UPGRADE", "DOWNGRADE", "INVALIDATION", "ANALYST")),
            "status": chance.choice(("FIRED", "FIRED", "ARMED", "EXPIRED")),
            "expr": chance.choice((leaf, {"all": [leaf]})),
        }

    def guide(self, given):
        for (*path, last), values in GUIDED.items():
            place = given
            for part in path:
                if not isinstance(place.get(part), dict):
                    place[part] = {}
                place = place[part]
            place[last] = json.loads(json.dumps(self.chance.choice(values)))
        spot = given["market_truth"].get("spot")
        for window in spot.values() if isinstance(spot, dict) else ():
            if isinstance(window, dict):
                window["direction"] = self.chance.choice(DIRECTIONS)

    def one(self, number):
        chosen = {part: self.chance.choice(self.seeds)[part] for part in PARTS}
        if self.chance.random() < 0.5:
            given = self.chance.choice(self.seeds)
            chosen = {part: given[part] for part in PARTS}
        places = [found for part, value in chosen.items() if (found := self.places(part, value))]
        shallow = [found for given in places if (found := [path for path in given if len(path) < 5])]
        mixed = {part: json.loads(json.dumps(value)) for part, value in chosen.items()}
        mixed |= {"open_call": None, "conditions": None}
        for _ in range(self.chance.randrange(0, 9)):
            self.change(mixed, shallow if self.chance.random() < 0.6 else places)
        if self.chance.random() < 0.7:
            self.guide(mixed)
        self.extra(mixed)
        mixed["event"]["event_id"] = f"EVT-{number:06d}"
        mixed["beneficiary"]["token_id"] = f"fuzz:{number:06d}"
        return mixed


def decide(engine, given):
    try:
        engine.evaluate(
            *(given[part] for part in PARTS), open_call=given["open_call"], conditions=given["conditions"]
        )
    except Exception as error:
        return repr(error)
    return None


def main():
    parser = argparse.ArgumentParser(
        description="Decide on changed records of real runs with the Python code."
    )
    parser.add_argument("output", type=Path)
    parser.add_argument("--records", type=Path, nargs="*", default=[], help="folders with event.jsonl")
    parser.add_argument("--bundles", type=Path)
    parser.add_argument("--evaluations", type=Path, nargs="*", default=[])
    parser.add_argument("--count", type=int, default=1000)
    parser.add_argument("--seed", type=int, default=1)
    parser.add_argument("--reference", type=Path, required=True)
    options = parser.parse_args()
    seeds = [given for folder in options.records for given in records(folder)]
    if options.bundles:
        seeds += list(bundles(options.bundles))
    seeds += [entry["input"] for path in options.evaluations for entry in json.loads(path.read_text())]
    code = (options.reference / "src/tank/analysis/decisions.py").read_text()
    output = options.output.resolve()
    python_world.freeze(options.reference.resolve())
    import python_result

    from tank.analysis.decisions import DecisionEngine
    from tank.settings import Settings

    fuzz = Fuzz(options.seed, seeds, code)
    kept, refused, actions, decisions = [], [], {}, []
    engine = python_world.recorded(DecisionEngine(Settings(_env_file=None, config_dir=Path("config"))), kept)
    output.mkdir(parents=True, exist_ok=True)
    with (output / "evaluations.json").open("w") as file:
        file.write("[")
        for number in range(options.count):
            given = fuzz.one(number)
            answered = decide(engine, given)
            if answered:
                refused.append({"input": given, "error": answered})
                continue
            entry = kept.pop()
            file.write(("," if decisions else "") + json.dumps(entry, ensure_ascii=False))
            decisions.append(python_result.evaluation(entry))
            key = f"{entry['decision']['action']} {entry['decision']['action_rule']}"
            actions[key] = actions.get(key, 0) + 1
        file.write("]")
    for name, value in (("python", {"decisions": decisions}), ("refused", refused)):
        (output / f"{name}.json").write_text(json.dumps(value, ensure_ascii=False))
    print(len(seeds), "seeds", len(decisions), "decided", len(refused), "refused")
    print(sorted(actions.items()))


if __name__ == "__main__":
    main()
