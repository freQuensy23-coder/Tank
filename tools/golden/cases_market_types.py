import contextlib
import random
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace

HOT_SET = "internal/store/capturedb/testdata/golden/hot_set.jsonl.gz"
NOW = datetime(2026, 12, 24, tzinfo=UTC)
CLASSES = [None, "LOW", "MATERIAL", "MAJOR", "STRUCTURAL_SHOCK"]


class Rows:
    def __init__(self, tables):
        self.tables = tables

    @contextlib.asynccontextmanager
    async def lock(self, key):
        yield

    @contextlib.asynccontextmanager
    async def transaction(self):
        yield

    async def get(self, table, key):
        return self.tables[table].get(key)

    async def list(self, table, filters=None, limit=None):
        found = [
            row
            for _, row in sorted(self.tables[table].items())
            if all(row.get(name) == value for name, value in (filters or {}).items())
        ]
        return found[:limit]

    async def iter_all(self, table, filters=None):
        for row in await self.list(table, filters):
            yield row

    async def put(self, table, key, row):
        self.tables[table][key] = row

    async def delete(self, table, key):
        del self.tables[table][key]


def by_number(rows):
    return {str(index): row for index, row in enumerate(rows)}


async def hot_set(events, orders, calls, watches, cap, later_calls):
    from tank.market.service import MarketService

    async def unrecorded(*args):
        return None

    repo = Rows(
        {
            "evt.events": {row["event_id"]: row for row in events},
            "evt.ems_assessments": {
                row["event_id"]: {"event_id": row["event_id"], "class": row["class"]} for row in events
            },
            "ana.calls": by_number(calls),
            "ana.watch_conditions": by_number(watches),
            "mkt.hot_tokens": {},
        }
    )
    service = MarketService.__new__(MarketService)
    service.repo = repo
    service.tokens = {token: {} for order in orders for token in order["tokens"]}
    service.thresholds = {"hot_token_cap": cap}
    service.settings = SimpleNamespace(replay=True)
    service._put = repo.put
    service._record_capture_tier = unrecorded
    for order in orders:
        await service.escalate(order["event_id"], order["tokens"], anchor=order["anchor"])
    kept = await repo.list("mkt.hot_tokens")
    repo.tables["ana.calls"] = by_number(later_calls)
    refreshed = await service.refresh_hot_expiry()
    return {"kept": kept, "refreshed": refreshed}


def stamp(value):
    return value.isoformat().replace("+00:00", "Z")


def protections(rng, orders, status, extra):
    pairs = [(order["event_id"], token) for order in orders for token in order["tokens"]]
    pairs = list(dict.fromkeys(pairs))
    return [
        {"event_id": event, "token_id": token, "status": status(rng), **extra(rng)}
        for event, token in rng.sample(pairs, len(pairs) // 5)
    ]


def scenario(seed):
    rng = random.Random(seed)
    events, orders = [], []
    for number in range(rng.randint(1, 7)):
        known = NOW - timedelta(seconds=rng.randint(0, 70 * 3600))
        event = {
            "event_id": f"EVT-{number}",
            "class": rng.choice(CLASSES),
            "known_to_us_at": stamp(known),
            "known_to_us_at_prec": "EXACT",
            "state_verified": rng.random() < 0.5,
        }
        if rng.random() < 0.6:
            event |= {
                "public_at": stamp(known - timedelta(seconds=rng.randint(0, 3600))),
                "public_at_prec": "EXACT",
            }
        if rng.random() < 0.6:
            event |= {
                "event_time": stamp(NOW + timedelta(seconds=rng.randint(-60 * 3600, 200 * 3600))),
                "event_time_prec": "EXACT",
            }
        events.append(event)
        orders.append(
            {
                "event_id": event["event_id"],
                "anchor": stamp(NOW - timedelta(seconds=rng.randint(1, 10**6))),
                "tokens": sorted(rng.sample([f"token-{i:02}" for i in range(24)], rng.randint(1, 9))),
            }
        )
    rng.shuffle(orders)
    return {
        "events": events,
        "orders": orders,
        "calls": protections(rng, orders, lambda r: r.choice(["OPEN", "CLOSED"]), lambda r: {}),
        "watches": protections(
            rng,
            orders,
            lambda r: r.choice(["ARMED", "ARMED", "EXPIRED"]),
            lambda r: {"expires_at": stamp(NOW + timedelta(seconds=r.choice([-1, 0, 1, 86400])))},
        ),
        "cap": rng.choice([3, 8, 15]),
        "later_calls": protections(rng, orders, lambda r: "OPEN", lambda r: {}),
    }


def cases():
    for seed in range(60):
        yield HOT_SET, f"scenario-{seed}", hot_set, scenario(seed)
