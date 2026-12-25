# Tank data guide

Two read-only databases hold everything Tank recorded: PostgreSQL, schema `tank` (news, events, analyses, cards, watches, supply), and ClickHouse, database `mkt` (exchange market data). Registries are YAML files next to this guide. Every ```` ```sql ```` example below runs as printed with the helpers `q` (PostgreSQL) and `ch` (ClickHouse) of «Executable sandbox access».

| Topic | Rule |
|---|---|
| IDs | Typed prefixes: `ITM-` item (`web-<hash>` for a page read with `fetch_page` or a `web_search` result), `EVT-` event, `OBS-` one reading of an item for an event (`reading_id`), `MTA-` one market calculation with its decision (`analysis_id`), `EDG-` beneficiary edge, `CND-` watch (`watch_id`, the `cond_id` of the tools), `CAL-` call. A claim ID is the ID of its reading and a number: `OBS-….1`; an older claim is named `CLM-…`. `source_id`, `entity_id`, `token_id`, `instrument_id` are readable registry keys (e.g. `binance:spot:UNIUSDT`). Tool arguments take these IDs and keys; how to find them: «Finding record IDs for tool arguments» below. |
| Time | UTC everywhere; stored with microsecond resolution. `published_precision` and `public_precision` say how exact a time is: `EXACT`, `HOUR`, `DAY`, `UNKNOWN`. The other times are the clock of Tank and exact. Inside a Market Truth document every time field has a sibling `<field>_prec`: `EXACT`, `BUCKET(<size>)`, `COLLECTION_ONLY`. |
| Units | Native token quantity and USD notional are separate decimal fields. Returns are decimal fractions. Funding is stored as the rate of its interval with `interval_h`; the 8-hour equivalent is `value / interval_h * 8`. Basis in bps. |
| Missing data | Never 0. A missing value is `null`, with a reason next to it where the record has one: `NOT_SUPPORTED`, `SOURCE_FAILED`, `INCOMPLETE`, `NOT_APPLICABLE`, `NOT_ESTIMABLE`, `PENDING`. |
| Scores | 0–10 rubric levels (§4.1–4.2, §4.5, §4.7), or `null` with a reason. Scores are never averaged into one number. |
| Normal range | For a per-token measure with base-tier history — BTC-adjusted return, volume, native and USD open-interest change, funding, exchange-inventory change, BTC realized volatility — the normal range is the middle 95% of the token's own values for the same window length over its stored history (up to 90 days, 01 §9; at least 7 days, one weekly cycle, else n/a). "Beyond normal" means outside it. Each token is judged against itself; 95% is the usual significance level. |
| Majority | "Most" means more than half — of volume, of net flow, of a USD change. |
| Significant flow | A net flow counts as BUY or SELL only when `\|CVD\| ≥ 2·√Σq²` over its trades (q = native size of each trade): with random aggressor sides this happens in only 5% of windows. Otherwise it is NEUTRAL. |
| Versioning | An analysis and a card store `build`, the version of the code and the settings; a card also stores `model` and `prompt_version`. |

---

# Executable sandbox access

- **PostgreSQL** (news, events, analyses, cards, watches, supply): `TANK_DB_URL`, also as `psql "$TANK_DB_URL"`. Read-only. Eight tables of the schema `tank` can be read: `items`, `events`, `event_items`, `token_analyses`, `cards`, `calls`, `watches`, `supply_obs`. Feeds, sessions, messages and Telegram are not readable; a fact sheet of a token is the file `/workspace/token-context/<token_id>.md`.
- **ClickHouse** (market data): database `mkt` at `http://clickhouse:8123`, user `tank_agent`, the same password as in `TANK_DB_URL`. Tables `klines_1m`, `flow_bars_1m`, `readings`, `liq_obs`, `book_summaries` and `trades`.
  - Always `SELECT … FROM mkt.<table> FINAL`: a row can have been rewritten (a repair, a late print) and FINAL returns its last version.
  - Always filter on `instrument_id` and the time column: only the partitions needed are read.
  - Queries run read-only, at most 120 s and 1.5 GB each.
- **Registry files**: `/home/user/.skills/tank-data/registry/registry.yaml`, `sources.yaml` and `exchange_addresses.yaml`.

Never print `TANK_DB_URL` or its password. Results of own scripts inform the analysis and are not card numbers. Facts still require quotes stored through Tank tools.

```python
import json, os, urllib.parse
import httpx, psycopg
from psycopg.rows import dict_row

def q(sql, **params):
    with psycopg.connect(os.environ["TANK_DB_URL"], row_factory=dict_row) as connection:
        return connection.execute(sql, params).fetchall()

def ch(sql, **params):
    password = urllib.parse.unquote(urllib.parse.urlsplit(os.environ["TANK_DB_URL"]).password)
    answer = httpx.post(
        "http://clickhouse:8123/", content=sql, timeout=130,
        params={"default_format": "JSONEachRow", **{f"param_{name}": value for name, value in params.items()}},
        headers={"X-ClickHouse-User": "tank_agent", "X-ClickHouse-Key": password},
    )
    if answer.is_error:
        raise RuntimeError(answer.text)
    return [json.loads(line) for line in answer.text.splitlines()]
```

A `%(name)s` placeholder is a parameter of `q`, a `{name:Type}` placeholder a parameter of `ch`: `q(sql, event_id="EVT-…")`, `ch(sql, instrument="binance:spot:BTCUSDT", start="2026-12-24 00:00:00", end="2026-12-24 01:00:00")`. In `q` a literal percent sign is written `%%`. `pandas.DataFrame(q(sql))` gives a data frame. `ch` returns decimals as Python floats and times as text; for exact decimals use `json.loads(line, parse_float=Decimal)`.

Tank's filter and routing classifier is Microsoft-Decision-1 version 1 through Microsoft Foundry. The service uses `/providers/microsoft/v1/systemone`, the configured deployment name `decision-1`, and typed `state`/`questions` with `noul` probabilities. The Foundry credential belongs to the service and is not exposed to agent sandboxes. Read the recorded `items.relevance` and `items.route` instead of calling a substitute classifier. The current 0.5 cutoffs are uncalibrated for Decision-1.

Web search: use Tank's `web_search(query)`. It searches with Firecrawl, returns at most 10 results and stores titles, URLs and descriptions as durable evidence (`items`, source `WEB`, `evidence_kind = SEARCH_RESULT`). A failed or empty search returns an explicit error; there is no other search engine behind it. The search key belongs to the service and is not in the sandbox. Read a page with `fetch_page`.

Etherscan reads use `GET https://api.etherscan.io/v2/api` with `chainid`, `module=account`, `action=tokenbalance` or `tokentx`, token contract/wallet and `apikey=os.environ["ETHERSCAN_API_KEY"]`. Use the verified token contract and chain ID; no ticker guessing. Do not print a request URL containing its API key. DefiLlama uses key-free `https://api.llama.fi/summary/fees/{verified_slug}?dataType=dailyFees|dailyRevenue|dailyHoldersRevenue`, `https://api.llama.fi/protocols`, `https://api.llama.fi/v2/chains`, `https://defillama-datasets.llama.fi/emissions/{unlock_slug}`, `https://stablecoins.llama.fi/stablecoincharts/{chain}`, and `https://yields.llama.fi/lendBorrow`. Fee protocol slugs and unlock slugs are different namespaces. Do not sum parent rollups and children twice. Missing provider metrics remain unavailable, never zero. Lending utilization fetches only `/lendBorrow`; its UUIDs are resolved using versioned `registry.yaml` `lending_pool_catalog` entries (`pool_id`, `project`, `chain`, `underlying_tokens`) with retained source hash/capture time. Runtime never fetches `/pools` for identity enrichment, and unknown UUIDs stay explicitly unmapped rather than guessing chain/protocol.

The sandbox does not call exchange APIs or WebSockets. Exchange data is in the `mkt` tables, written only by tank-capture; read it there.


# Finding record IDs for tool arguments

Tank's messages and tool results are text: they never show record IDs. Tool arguments name records only by ID, never by a description; Tank checks every ID (it exists, is of the right kind and lies in the tool's scope) and a refusal names the argument path and the query below to use.

- **Registry keys** (`token_id`, `entity_id`, `instrument_id`, `source_id`) are shown with every registry object as `Name · key`: `World (WLD) · world:WLD`, `Uniswap · uniswap`, `binance SPOT BTCUSDT · binance:spot:BTCUSDT`, `Venue instrument lists · S14`. Pass the key after ` · `. A key not shown yet is in «Registry keys» below.
- **Record IDs** (`item_id`, `event_id`, `claim_id`, `cond_id`) come from read-only SQL in the sandbox, keyed by what the messages show: a URL with its observation time, a quote, a statement, a public time.
- **Implicit records take no ID:** the current event (in every tool scoped to it) and the incoming source (`record_event`, `add_observation`, `get_item`). Pass an ID only for a different record: `get_item` or `get_event` of another record, the `merge_into` target, the `add_observation` document of a callback without an incoming source (MILESTONE, CONDITION_FIRED, CALL_EXPIRED, USER_QUESTION), claim evidence from another document, assessment and beneficiary evidence (claims of the current event), `supersedes_claim_ids`, the watch to DISARM.
- A claim quoted from the incoming source needs no `evidence`: Tank cites the incoming source.

## Source document by URL

```sql
SELECT item_id, source_id, meta ->> 'evidence_kind' AS kind, observed_at, title
FROM tank.items
WHERE url = %(url)s
ORDER BY observed_at DESC;
```

A page read with `fetch_page` is its own document (`source_id = 'WEB'`, `kind = 'FETCHED_PAGE'`; a `web_search` result is `SEARCH_RESULT`), even when a collected item has the same URL: cite the document whose text holds the quote. Several captures of one URL differ by `observed_at`; take the one with the observation time you were shown (`AND observed_at = %(observed_at)s::timestamptz`).

A document by an excerpt of its text, when it has no URL. The first condition uses the index on whole words, the second checks the exact text:

```sql
SELECT item_id, source_id, observed_at, title
FROM tank.items
WHERE search @@ phraseto_tsquery('simple', %(excerpt)s)
  AND strpos(coalesce(title, '') || ' ' || coalesce(body, ''), %(excerpt)s) > 0
ORDER BY observed_at DESC
LIMIT 20;
```

## The current event

```sql
SELECT DISTINCT e.event_id, e.statement, e.public_at, e.lifecycle
FROM tank.events e
JOIN tank.event_items r USING (event_id)
JOIN tank.items i USING (item_id)
WHERE i.url = %(url)s;
```

`url` is the URL of the incoming source.

## Claims of an event

```sql
SELECT f ->> 'fact_id' AS claim_id, f ->> 'type' AS type, f ->> 'quote' AS quote, f ->> 'subject' AS subject,
       f ->> 'predicate' AS predicate, f ->> 'object' AS object, f ->> 'state_claim' AS state_claim,
       (f ->> 'verified')::boolean AS verified
FROM tank.event_items r
CROSS JOIN LATERAL jsonb_array_elements(r.facts) f
WHERE r.event_id = %(event_id)s AND f ->> 'milestone_id' IS NULL
ORDER BY r.created_at, r.reading_id;
```

Claims of the event that contains a source URL, without its event_id first:

```sql
SELECT r.event_id, f ->> 'fact_id' AS claim_id, f ->> 'quote' AS quote, f ->> 'subject' AS subject,
       f ->> 'predicate' AS predicate, f ->> 'object' AS object, f ->> 'state_claim' AS state_claim,
       (f ->> 'verified')::boolean AS verified
FROM tank.event_items r
CROSS JOIN LATERAL jsonb_array_elements(r.facts) f
WHERE f ->> 'milestone_id' IS NULL
  AND r.event_id IN (
    SELECT o.event_id FROM tank.event_items o JOIN tank.items i USING (item_id) WHERE i.url = %(url)s)
ORDER BY r.created_at, r.reading_id;
```

Narrow to one claim with `AND strpos(f ->> 'quote', %(quote)s) > 0`. The rows come in the order in which the claims were recorded. A fact with a `milestone_id` is the recorded outcome of a milestone and not a claim, so it cannot be cited. After `merge_into`, the claims belong to the surviving event.

## Events by statement, time or token

```sql
SELECT event_id, statement, public_at, known_at, lifecycle, stage
FROM tank.events
WHERE lifecycle NOT IN ('CLOSED', 'MERGED', 'INVALIDATED')
  AND to_tsvector('simple', statement) @@ plainto_tsquery('simple', %(words)s)
ORDER BY known_at DESC
LIMIT 20;
```

Every word of `words` must occur in the statement, in any order and as a whole word. By public time:

```sql
SELECT event_id, statement, public_at, known_at, lifecycle, stage
FROM tank.events
WHERE public_at BETWEEN %(start)s::timestamptz AND %(end)s::timestamptz
ORDER BY public_at DESC
LIMIT 20;
```

By token; `token_ids` holds the tokens the event mentions and those of its assessment and beneficiaries:

```sql
SELECT event_id, statement, public_at, known_at, lifecycle, stage, class
FROM tank.events
WHERE token_ids @> ARRAY[%(token_id)s]
ORDER BY known_at DESC
LIMIT 20;
```

By entity:

```sql
SELECT event_id, statement, public_at, known_at, lifecycle, stage
FROM tank.events
WHERE entities @> jsonb_build_array(jsonb_build_object('entity_id', %(entity_id)s::text))
ORDER BY known_at DESC
LIMIT 20;
```

A merged event names its survivor in `merged_into`.

## Watch conditions of an event

```sql
SELECT watch_id AS cond_id, token_id, kind, origin, role, text, expr, due_at, every_min, created_at
FROM tank.watches
WHERE event_id = %(event_id)s AND status = 'ARMED' AND kind <> 'MILESTONE'
ORDER BY created_at;
```

`expr` is the market condition of kind `METRIC`; for kind `REVIEW`, `text` is the question and `due_at` the time to look at it again. Kind `SCHEDULE` is the event's recurring wake schedule: `text` is its question, `every_min` the interval in minutes and `due_at` the next wake; it is switched off with `set_wake_schedule` OFF, not with DISARM.

## Registry keys

The registries are files, not tables:

```python
import yaml

registry = yaml.safe_load(open("/home/user/.skills/tank-data/registry/registry.yaml"))
sources = yaml.safe_load(open("/home/user/.skills/tank-data/registry/sources.yaml"))

def tokens(name):
    return [(t["token_id"], t["symbol"], t["project"]) for t in registry["tokens"]
            if name.lower() in (t["symbol"].lower(), t["project"].lower())]

def entities(name):
    return [(e["entity_id"], e["names"]) for e in registry["entities"]
            if name.lower() in [known.lower() for known in e["names"] + e["aliases"]]]

def instruments(token_id):
    return [(i["instrument_id"], i["venue"], i["market_type"]) for i in registry["instruments"] if i["token_id"] == token_id]

source_names = {s["source_id"]: s["name"] for s in sources["sources"]}
```

`get_registry` answers the same questions, resolves names through all aliases and also returns the dependency map. A project or token outside the registry has no key: name it (`entities[].name`, `token_names`, `entity_name`, `token_name`); Tank refuses a name its registry resolves and asks for the key. To look one up, pass its name or ticker in `name` of `list_open_events` or `get_registry`; never compose a key for it.


# Tables in PostgreSQL

Schema `tank`. `?` marks a column that may be NULL. Columns not listed are for the work of the service.

## tank.items

One piece of news, or one page or search result the analyst read as evidence.

| Column | Type | Meaning |
|---|---|---|
| `item_id` | text | Key |
| `source_id` | text | Registry key of the source, or `WEB` for evidence read by the analyst |
| `external_id` | text | ID given by the source (GUID, post ID, filing accession, commit) |
| `feed` | text? | Feed of the source |
| `url`, `title` | text? | |
| `body` | text? | The only copy of the text; NULL until the article page is fetched |
| `meta` | jsonb | Source-specific: quoted posts, vote status, instrument details. For `WEB`: `evidence_kind` `FETCHED_PAGE` or `SEARCH_RESULT` |
| `published_at`, `published_precision` | timestamptz?, text? | Time given by the source |
| `observed_at` | timestamptz | When Tank saw it |
| `status` | text | `BASELINE` (already in the feed at its first read), `EVIDENCE` (read by the analyst), `NEW` (waits for filtering and routing), `DUPLICATE`, `FILTERED_OUT`, `WITH_AGENT`, `DONE`, `FAILED`, `EXPIRED` |
| `outcome` | text? | Why it stopped |
| `duplicate_of` | text? | The item stored first with the same text |
| `relevance` | double precision? | Score of the filter, 0 to 1 |
| `route` | jsonb? | `{decision, basis, event_id, candidates: [event_id], scores: {event_id: 0..1}}` |
| `search` | tsvector | Whole words of the title and the first 100,000 characters of the text, configuration `simple` |

Items by words, newest first (`search_tank_items` does the same):

```sql
SELECT item_id, source_id, observed_at, status, title, url
FROM tank.items
WHERE search @@ plainto_tsquery('simple', %(words)s) AND observed_at > now() - interval '90 days'
ORDER BY observed_at DESC
LIMIT 50;
```

## tank.events

One real-world change.

| Column | Type | Meaning |
|---|---|---|
| `event_id` | text | Key |
| `statement` | text | One neutral factual sentence |
| `token_ids` | text[] | Tokens mentioned or affected |
| `entities` | jsonb | `[{entity_id, name, role: ACTOR, COUNTERPARTY, SUBJECT or REGULATOR}]`; `name` for one outside the registry |
| `lifecycle` | text | `OPEN`; `CLOSED` after 7 quiet days with nothing left to wait for; `INVALIDATED` by an official denial; `MERGED` into an earlier event |
| `merged_into` | text? | The event that absorbed this one |
| `stage`, `stage_verified` | text, boolean | Highest stage stated by a HIGH or MEDIUM claim; true when it rests on a verified claim. The history is `stage_after` of `tank.event_items` |
| `negative_marker` | text? | `CANCELLED`, `REVERSED`, `REJECTED`, `PAUSED` |
| `certainty`, `certainty_reason` | text, text? | `HIGH`, `MEDIUM`, `LOW` |
| `freshness` | text? | `FRESH`, `NORMAL`, `MEDIUM`, `POOR`, `OLD`, `STALE` |
| `event_time` | timestamptz? | When it happened or will happen, only if the exact time is known |
| `public_at`, `public_precision` | timestamptz?, text? | When it became public |
| `known_at` | timestamptz | When Tank first knew of it; only ever moves earlier |
| `last_news_at` | timestamptz | Start of the 3-day routing window |
| `class` | text? | `LOW`, `MATERIAL`, `MAJOR`, `STRUCTURAL_SHOCK` |
| `major_at` | timestamptz? | First time the class was MAJOR or higher |
| `assessment` | jsonb? | Current assessment, see below |
| `beneficiaries` | jsonb? | Current beneficiary map, see below |
| `reviews` | jsonb | Human labels of an event without a card |

```
assessment
  dims: {economic_directness, magnitude, permanence, distribution_expansion,
         mechanical_flows, surprise, implementation :
         {value: 0..10?, reason: str?, rationale: str, evidence: [claim_id]}}
  class_reasons: [str]               # reasons for events.class
  magnitude_basis: {...}?
  horizon: {impact_start, ramp_shape, dependencies: [str], time_to_materiality, timing_confidence}
  capture_chains: [{
    token_id
    headline_activity, eligible_activity, effective_fees, protocol_capture : measured value with unit and reason
    capture_recipient: str?
    token_mechanism: {type, active: bool, conditional_on: str?, evidence: [claim_id]}
    capture_score: 0..10?; capture_class: DIRECT | INDIRECT | NARRATIVE_ONLY | UNKNOWN
    conditional: bool; caps_applied: [rule_id] }]
  assessed_at: ts

beneficiaries
  mapped_at: ts
  layers: {StackLayer: {status: FOUND | NONE | UNKNOWN, edges: [edge_id], note: str?}}
  edges: [{
    edge_id, entity_id?, token_id?
    role: PRIMARY | SECONDARY | COMPETITOR | LOSER; layer; direction: POSITIVE | NEGATIVE
    causal_chain: str
    integration_state: str?          # highest supported; null for PRIMARY (event stage applies)
    exposure_score: 0..10; edge_certainty; tradable: bool; credible: bool
    evidence: [claim_id]
    current: false }]                # only on an entry that left the map but is still referred to
  analysis_set: [token_id]           # tokens sent to Market Truth
  least_repriced: {edge_id?, reason: str}?
  no_credible_secondary_reason: str?
```

Scores and class of past events of a token:

```sql
SELECT e.event_id, e.statement, e.known_at, e.class, d.key AS dimension, (d.value ->> 'value')::numeric AS score
FROM tank.events e
CROSS JOIN LATERAL jsonb_each(e.assessment -> 'dims') d
WHERE e.token_ids @> ARRAY[%(token_id)s] AND e.assessment IS NOT NULL
ORDER BY e.known_at DESC, d.key
LIMIT 70;
```

## tank.event_items

One reading of an item for an event, with its quoted facts. Rows are only added.

| Column | Type | Meaning |
|---|---|---|
| `reading_id` | text | Key |
| `event_id`, `item_id` | text | |
| `link` | text | `ORIGIN`, `CORROBORATION`, `STATE_UPDATE`, `CONTRADICTION`, `DENIAL` |
| `public_at`, `public_precision`, `public_basis` | timestamptz?, text?, text? | When the fact of this item became public, and why that time |
| `freshness` | text? | Grade for this item |
| `stage_after` | text? | The stage this reading moved the event to, if it did |
| `facts` | jsonb | The claims, see below |
| `contradictions` | jsonb | `[{severity: FATAL or UNRESOLVED, token_id?, text, fact_ids: [claim_id]}]` |
| `created_at` | timestamptz | |

```
facts[]
  fact_id                            # the claim ID of the tools
  type: FACT | STATE | NUMBER | RELATION | TIMESTAMP | MECHANISM | MILESTONE
  subject, predicate, object, quote: str
  state_claim: str?                  # event stage, integration state or negative marker
  directionality, evidence_class: str
  verified: bool; verification_missing: str?
  evidence: [{item_id, quote}]
  supersedes: [claim_id]
  approval_dependency: {scope, token_ids, claim_ids}?
  milestone_id: watch_id?            # set only on the outcome of a milestone
```

Stage history of an event:

```sql
SELECT r.created_at, r.stage_after, r.link, i.source_id, i.url
FROM tank.event_items r
JOIN tank.items i USING (item_id)
WHERE r.event_id = %(event_id)s AND r.stage_after IS NOT NULL
ORDER BY r.created_at, r.reading_id;
```

## tank.token_analyses

One market calculation for an event and a token at one moment, with the decision based on exactly these numbers. Rows that no card uses are deleted after 90 days.

| Column | Type | Meaning |
|---|---|---|
| `analysis_id` | text | Key |
| `event_id`, `token_id` | text | |
| `cutoff` | timestamptz | Only data known at this moment was used |
| `created_at` | timestamptz | When the calculation began |
| `move_class`, `data_confidence` | text? | Copied from `truth` |
| `truth` | jsonb | The Market Truth document, §2.6 |
| `action` | text? | `START`, `WAIT`, `EXIT` and so on; NULL until a decision was asked for |
| `decision` | jsonb? | The decision document, §2.6 |
| `decided_at` | timestamptz? | |
| `build` | text | |

`truth` runs to hundreds of kilobytes: select the parts you need.

```sql
SELECT event_id, cutoff, move_class, data_confidence, action,
       truth -> 'spot' -> 'W4H' ->> 'direction' AS spot_4h,
       truth -> 'relative' ->> 'repricing_band' AS repricing_band,
       decision ->> 'thesis_grade' AS thesis, decision ->> 'trade_grade' AS trade
FROM tank.token_analyses
WHERE token_id = %(token_id)s
ORDER BY created_at DESC
LIMIT 20;
```

## tank.cards

One published version of a card. Frozen.

| Column | Type | Meaning |
|---|---|---|
| `event_id`, `version` | text, int | Key |
| `kind` | text | `PRELIMINARY`, `PARTIAL`, `FULL`, `UPDATE` |
| `class` | text | Class of the event at that moment |
| `token_ids`, `analysis_ids` | text[] | Tokens and calculations it shows |
| `body` | jsonb | `{text, rich_message}`: what was sent |
| `evidence` | jsonb | Frozen copy of the event, claims (`facts`), contradictions, assessment, beneficiaries, and `decisions` by token: `{analysis_id, action, entry_price, invalidation_price, decision}` |
| `model`, `prompt_version`, `build` | text | |
| `created_at` | timestamptz | |
| `reviews` | jsonb | Human labels `{label, reason, at}`: `CATCH`, `LATE`, `FALSE_ALARM`, `NOISE` |

```sql
SELECT version, kind, class, created_at, body ->> 'text' AS text
FROM tank.cards
WHERE event_id = %(event_id)s
ORDER BY version;
```

## tank.calls

One START that Tank follows, at most 7 days.

| Column | Type | Meaning |
|---|---|---|
| `call_id` | text | Key |
| `event_id`, `card_version`, `token_id` | text, int, text | The card that said START |
| `opened_at` | timestamptz | When the reader got it |
| `entry_price`, `invalidation_price` | numeric? | From the decision of that card |
| `closed_at`, `closed_by` | timestamptz?, text? | `EXIT` or `EXPIRED`; NULL while the call is open |

```sql
SELECT c.call_id, c.token_id, c.opened_at, c.entry_price, c.invalidation_price, c.closed_at, c.closed_by, e.statement
FROM tank.calls c
JOIN tank.events e USING (event_id)
WHERE c.token_id = %(token_id)s
ORDER BY c.opened_at DESC
LIMIT 20;
```

## tank.watches

One thing Tank waits for.

| Column | Type | Meaning |
|---|---|---|
| `watch_id` | text | Key, the `cond_id` of the tools |
| `event_id`, `token_id` | text, text? | |
| `kind` | text | `METRIC` market condition, `REVIEW` question to look at again, `MILESTONE` known date of the event, `SCHEDULE` recurring wake schedule (at most one `ARMED` per event) |
| `origin` | text | `DECISION` or `ANALYST` |
| `role` | text? | `UPGRADE`, `DOWNGRADE`, `INVALIDATION` |
| `text` | text | The condition, question or milestone in words; `SCHEDULE`: the question of every wake |
| `expr` | jsonb? | `METRIC`: `{metric, window, op, value, persist: {count, unit}}`, or `{all: […]}` with several such conditions |
| `source_id` | text? | `MILESTONE`: the source that will confirm it |
| `every_min` | integer? | `SCHEDULE`: minutes between two wakes, 20 at least; empty for the other kinds |
| `due_at`, `expires_at` | timestamptz?, timestamptz | `due_at` of a `SCHEDULE` is its next wake |
| `status` | text | `ARMED`, `FIRED`, `CONFIRMED` (a milestone with an official outcome), `EXPIRED`, `CANCELLED`; a `SCHEDULE` is only `ARMED`, `EXPIRED` or `CANCELLED` |
| `fired_at`, `created_at` | timestamptz?, timestamptz | |

Milestones ahead:

```sql
SELECT w.due_at, w.text, w.source_id, e.event_id, e.statement
FROM tank.watches w
JOIN tank.events e USING (event_id)
WHERE w.kind = 'MILESTONE' AND w.status = 'ARMED'
ORDER BY w.due_at
LIMIT 50;
```

## tank.supply_obs

One supply reading of a token. `EXCHANGE_INVENTORY` is kept 90 days, the other kinds 7 days.

| Column | Type | Meaning |
|---|---|---|
| `token_id`, `kind`, `chain`, `ts` | text, text, text, timestamptz | Key; `chain` is empty when the reading is not about one chain |
| `reason` | text? | Why nothing could be read; NULL means that the reading is available |
| `payload` | jsonb | By kind, see below |

| `kind` | `payload` |
|---|---|
| `EXCHANGE_INVENTORY` | `balances: [{venue, chainid, contract, qty_native, observed_wallets, expected_wallets, complete}]`, `coverage_errors`, `unsupported_venues` |
| `WALLET_FLOWS` | `flows: [{chainid, tx_hash, from, to, ts, qty_native, classification, exchange, reaches_exchange}]`, `coverage_errors`, `transfer_queries_succeeded` |
| `UNLOCKS` | `unlocks`: the whole published schedule, with past dates |
| `LENDING` | `pools: [{pool_id, project, chain, utilization, borrow_apy, total_supply_usd, total_borrow_usd}]`, `identity_evidence` |
| `CHAIN_LIQUIDITY` | `series`: the last 8 days of the stablecoin supply of `chain` |
| `FUNDAMENTALS` | `metrics: {dailyFees, dailyRevenue, dailyHoldersRevenue}` with `available`, `complete`, `total24h`, `total30d`; `protocols` with the last 8 days of each series; `fee_scope`; `inference_limits` |

An unlock is potential supply, never a sale. `get_token_facts` gives the unlock schedule and the fundamentals ready to use. Newest reading of every kind:

```sql
SELECT DISTINCT ON (kind, chain) kind, chain, ts, reason, payload
FROM tank.supply_obs
WHERE token_id = %(token_id)s
ORDER BY kind, chain, ts DESC;
```

Balances on exchange wallets over time:

```sql
SELECT s.ts, b ->> 'venue' AS venue, (b ->> 'chainid')::int AS chainid, (b ->> 'qty_native')::numeric AS qty_native
FROM tank.supply_obs s
CROSS JOIN LATERAL jsonb_array_elements(s.payload -> 'balances') b
WHERE s.token_id = %(token_id)s AND s.kind = 'EXCHANGE_INVENTORY' AND (b ->> 'complete')::boolean
ORDER BY s.ts, venue, chainid;
```


# Market tables in ClickHouse

Database `mkt`, written only by tank-capture. Every table keeps the newest version of a row: read it with `FINAL`. `recorded_at` is when Tank knew the row; to see what was known at a moment, add `recorded_at <= {cutoff:DateTime64(6, 'UTC')}` (`mkt.trades` has `received_ts` instead). All tables have `instrument_id`, `token_id` and `venue`.

**Numbers.** Columns are `Decimal(76, 18)`. Two of them may be multiplied or divided with an exact result. For more operations in one expression, and always for `sum_sq_qty` and for the numbers of `mkt.trades`, convert with `toFloat64` first: a decimal overflow gives a wrong number without an error. `NULL` means unknown, never zero.

**JSON columns** are text: `JSONExtractString(last_trade, 'price')`.

## mkt.klines_1m

One exchange candle of one minute, for every instrument of the registry. Kept for good.

| Column | Meaning |
|---|---|
| `open_time` | Start of the minute |
| `o`, `h`, `l`, `c` | Prices in the quote currency |
| `volume_native` | Volume in the token |
| `volume_usd`? | NULL when the quote currency had no USD rate |
| `quote_usd_rate`? | USD per unit of the quote currency |
| `complete` | false while the minute is still open |
| `recorded_at` | |

Hourly candles:

```sql
SELECT toStartOfHour(open_time) AS hour, argMin(o, open_time) AS open, max(h) AS high, min(l) AS low,
       argMax(c, open_time) AS close, sum(volume_native) AS volume_native, sum(volume_usd) AS volume_usd
FROM mkt.klines_1m FINAL
WHERE instrument_id = {instrument:String} AND complete
  AND open_time >= {start:DateTime64(6, 'UTC')} AND open_time < {end:DateTime64(6, 'UTC')}
GROUP BY hour
ORDER BY hour;
```

Return of a token on every instrument between two times:

```sql
SELECT instrument_id, argMin(o, open_time) AS first_price, argMax(c, open_time) AS last_price,
       toFloat64(last_price) / toFloat64(first_price) - 1 AS r
FROM mkt.klines_1m FINAL
WHERE instrument_id IN (SELECT DISTINCT instrument_id FROM mkt.klines_1m WHERE token_id = {token:String}
                          AND open_time >= {start:DateTime64(6, 'UTC')} AND open_time < {end:DateTime64(6, 'UTC')})
  AND open_time >= {start:DateTime64(6, 'UTC')} AND open_time < {end:DateTime64(6, 'UTC')}
GROUP BY instrument_id
ORDER BY instrument_id;
```

## mkt.flow_bars_1m

Buying and selling in one minute, built from trades, for tokens under close watch. Kept for good.

| Column | Meaning |
|---|---|
| `minute_start` | Start of the minute |
| `buy_qty`, `sell_qty` | Quantity in the token; the aggressor bought or sold |
| `buy_usd`?, `sell_usd`? | The same in USD |
| `n_buy`, `n_sell` | Number of trades |
| `sum_sq_qty` | Sum of squared trade sizes, `Decimal(76, 36)`, for the significance of the flow |
| `h`?, `l`?, `c`? | Prices; NULL in a minute without trades |
| `size_buckets`? | JSON `{B1..B5: {buy_qty, sell_qty, buy_notional, sell_notional, n}}`; limits of a trade in USD: 1k, 10k, 100k, 1m |
| `boundary_segments`?, `reference_points`? | JSON: parts of the minute and prices at asked moments, for windows that start or end inside it |
| `last_trade`? | JSON `{trade_id, price, ts}` |
| `first_trade_id`?, `last_trade_id`? | |
| `complete` | Proven that no trade of the minute is missing |
| `gap_reason`? | Why it is not complete |
| `recorded_at` | |

Net flow of a window with its significance:

```sql
SELECT count() AS minutes, countIf(NOT complete) AS incomplete, sum(buy_qty) AS buy, sum(sell_qty) AS sell,
       buy - sell AS cvd, sum(toFloat64(sum_sq_qty)) AS sum_sq,
       multiIf(incomplete > 0, 'INCOMPLETE', abs(toFloat64(cvd)) < 2 * sqrt(sum_sq), 'NEUTRAL', cvd > 0, 'BUY', 'SELL') AS direction
FROM mkt.flow_bars_1m FINAL
WHERE instrument_id = {instrument:String}
  AND minute_start >= {start:DateTime64(6, 'UTC')} AND minute_start < {end:DateTime64(6, 'UTC')};
```

A window is complete only when it has one complete bar for every minute.

## mkt.readings

One number a venue published for an instrument. Kept for good.

| Column | Meaning |
|---|---|
| `metric` | `OI`, `MARK`, `INDEX`, `VOLUME_24H`, `FUNDING_SETTLED`, `FUNDING_ESTIMATE` |
| `ts` | Time given by the venue; for a value over an interval, its end |
| `source` | `rest:<path>` or `ws:<channel>`. With the suffix `@received` the venue gave no time and `ts` is the time of receipt |
| `value` | `OI` and `VOLUME_24H` in the token, prices in the quote currency, funding as the rate of its interval |
| `value_usd`? | |
| `interval_h`? | Funding: hours between payments |
| `funding_time`? | Funding: when it is or was paid |
| `ts_bucket_s`? | Length of the interval when the venue gives only intervals |
| `recorded_at` | |

The same moment can come by two paths as two rows, so count every `ts` once. A settled rate is read from `rest:` first, an estimate from `ws:` first.

```sql
SELECT ts, argMax(value, (startsWith(source, 'rest:'), source)) AS settled_rate,
       argMax(interval_h, (startsWith(source, 'rest:'), source)) AS hours, settled_rate / hours * 8 AS rate_8h
FROM mkt.readings FINAL
WHERE instrument_id = {instrument:String} AND metric = 'FUNDING_SETTLED'
  AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}
GROUP BY ts
ORDER BY ts;
```

Open interest in the token, once per moment. Compare a series only with itself: `binance.usdm.openInterest` is a snapshot, `binance.usdm.openInterestHist` the value of a 5-minute bucket:

```sql
SELECT source, ts, value AS oi_native, value_usd AS oi_usd
FROM mkt.readings FINAL
WHERE instrument_id = {instrument:String} AND metric = 'OI'
  AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}
ORDER BY source, ts;
```

Basis of a perpetual in bps, from a mark and an index price of one message:

```sql
SELECT m.ts AS ts, m.value AS mark, i.value AS index_price, (toFloat64(m.value) / toFloat64(i.value) - 1) * 10000 AS basis_bps
FROM (SELECT ts, source, value FROM mkt.readings FINAL
      WHERE instrument_id = {instrument:String} AND metric = 'MARK'
        AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}) AS m
JOIN (SELECT ts, source, value FROM mkt.readings FINAL
      WHERE instrument_id = {instrument:String} AND metric = 'INDEX'
        AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}) AS i
  ON m.ts = i.ts AND m.source = i.source
ORDER BY ts;
```

## mkt.liq_obs

One liquidation. Kept for good.

| Column | Meaning |
|---|---|
| `ts` | Time given by the venue |
| `side` | `LONG_LIQ` or `SHORT_LIQ`: whose position was closed |
| `price`?, `qty_native`, `notional_usd`? | |
| `complete_feed` | false when the venue publishes only a sample of its liquidations: such a total is a minimum |
| `event_hash` | Identity of the row; the venue gives no ID |
| `recorded_at` | |

```sql
SELECT venue, side, count() AS n, sum(qty_native) AS qty_native, sum(notional_usd) AS known_usd,
       countIf(notional_usd IS NULL) AS without_usd, min(complete_feed) AS complete_feed
FROM mkt.liq_obs FINAL
WHERE instrument_id IN {instruments:Array(String)}
  AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}
GROUP BY venue, side
ORDER BY venue, side;
```

`instruments` is written as `"['binance:perp_linear:WLDUSDT', 'bybit:perp_linear:WLDUSDT']"`.

## mkt.book_summaries

The order book at one moment, every 10 s, for tokens under close watch. Kept 72 to 96 hours; the levels themselves are not stored.

| Column | Meaning |
|---|---|
| `exchange_ts` | Time of the book |
| `mid`, `spread_bps` | |
| `depth`? | JSON `{bid, ask: {p0_5, p1, p2: {native, usd}}}`: amount within 0.5, 1 and 2% of mid; null when the received levels do not reach that far |
| `range_covered_pct`? | JSON `{bid, ask}`: how far from mid the received levels reach |
| `ask_impact`? | JSON `[{usd, impact_bps}]`: average price impact in bps of buying 1k, 3k, 10k, 30k, 100k, 250k, 500k, 1m, 2.5m and 5m USD at once; `impact_bps` null where the book is too thin |
| `quote_usd_rate`? | |
| `integrity_ok`, `second_path_confirmed` | Sequence and checksum held; the same book was read by another path (`independent_rest`) |
| `recorded_at` | |

Spread, depth and the price impact of a purchase of 100,000 USD:

```sql
SELECT exchange_ts, spread_bps,
       toFloat64OrNull(JSONExtractString(depth, 'bid', 'p1', 'usd')) AS bid_1pct_usd,
       toFloat64OrNull(JSONExtractString(depth, 'ask', 'p1', 'usd')) AS ask_1pct_usd,
       toFloat64OrNull(JSONExtractString(arrayFirst(step -> JSONExtractUInt(step, 'usd') = 100000,
         JSONExtractArrayRaw(ifNull(ask_impact, '[]'))), 'impact_bps')) AS impact_100k_bps
FROM mkt.book_summaries FINAL
WHERE instrument_id = {instrument:String} AND integrity_ok
  AND exchange_ts >= {start:DateTime64(6, 'UTC')} AND exchange_ts < {end:DateTime64(6, 'UTC')}
ORDER BY exchange_ts;
```

## mkt.trades

Every print of the tokens under close watch, 30 days; the days around a MAJOR or bigger event are kept for good. Per-trade questions (sizes, bursts, who traded first) read it directly; minute totals come from `mkt.flow_bars_1m`.

| Column | Meaning |
|---|---|
| `trade_id`, `ts` | ID and time given by the venue |
| `market_type`, `venue_symbol`, `quote_asset` | |
| `side` | Side of the aggressor: `BUY` or `SELL` |
| `price`, `qty_native` | `Decimal(38, 18)`: convert with `toFloat64` before calculating |
| `quote_notional`?, `notional_usd`? | Value in the quote currency and in USD |
| `usd_reason`? | Why there is no USD value |
| `trade_aggregation` | What one row is: one fill, or the fills of one order at one price |
| `raw_first_id`?, `raw_last_id`?, `sequence`?, `sequence_semantics`? | |
| `received_ts`? | When tank-capture received it |

```sql
SELECT ts, side, price, qty_native, notional_usd
FROM mkt.trades FINAL
WHERE instrument_id = {instrument:String}
  AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}
ORDER BY ts, trade_id;
```

Largest prints of a token on all venues:

```sql
SELECT ts, venue, market_type, side, toFloat64(price) AS trade_price, toFloat64(qty_native) AS qty,
       coalesce(toFloat64(notional_usd), trade_price * qty) AS usd_or_quote
FROM mkt.trades FINAL
WHERE token_id = {token:String}
  AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}
ORDER BY usd_or_quote DESC
LIMIT 50;
```


# Records and registries

Notation: `field: type` · `?` = nullable · `[T]` = list · comments after `#`.

### 2.1 Registries

The files under `/home/user/.skills/tank-data/registry/`. Fields that matter for research:

```
registry.yaml
  tokens: [{token_id, symbol, name, project, entity_id, identity, contracts, native, sector,
            coingecko_id, unlock_slug?, defillama_protocol_slugs, official_accounts}]
  instruments: [{instrument_id, token_id, venue, market_type: SPOT | PERP_LINEAR, venue_symbol, quote_asset,
                 contract_multiplier?, funding_interval_h?, active}]
  entities: [{entity_id, kind, names, aliases, tokens, official_sources: [source_id],
              layers_served: [StackLayer], competes_with: [entity_id], chains}]
  sector_baskets: [{sector, constituents: [token_id], weighting: EQUAL}]
  x_accounts: [{handle, role, entity_id, token_id?}]
  lending_pool_catalog: {source_url, captured_at, source_sha256, pools}

sources.yaml
  sources: [{source_id, name, bucket, source_class, priority, interval_s, feeds: [{url, kind, interval_s}], limits}]

exchange_addresses.yaml
  wallet_lists: [{venue, repository, path, commit, addresses}]
  unavailable: {venue: reason}
```

The dependency map (§2.12) and the metric semantics (§2.10) are not among the files: `get_registry` returns the dependency map.

### 2.5 Metric semantics

Every metric has one entry with these fields; §2.10 gives the entries that matter.

```
MetricSemantics
  metric_key: str                    # "<venue>.<market_type>.<field>"
  venue, market_type, endpoint_or_stream: str
  meaning: str
  unit: BASE_QTY | CONTRACTS | QUOTE_NOTIONAL | USD_NOTIONAL | RATE_PER_INTERVAL | PRICE | BPS | COUNT
  contract_multiplier_ref: instrument_id?
  sidedness: SINGLE_SIDED | BOTH_SIDES | NOT_PUBLISHED | N_A
  side_semantics: TAKER_SIDE | MAKER_SIDE | BUYER_IS_MAKER_FLAG | N_A
  trade_aggregation: PER_FILL | PER_TAKER_ORDER_SAME_PRICE | N_A
  scope: str                         # per instrument / per venue / provider aggregate
  calc_method: str                   # snapshot, bucket sum, settled value, estimate, ...
  timestamp_semantics: EXCHANGE_EVENT_TIME | BUCKET_START | BUCKET_END | SETTLEMENT_TIME | COLLECTION_TIME
  timestamp_unit: S | MS | US
  timestamp_precision: EXACT | BUCKET | COLLECTION_ONLY
  price_contaminated: bool
  requires_native_normalization: bool
  aggregation_class: str             # only identical classes may be combined
  inference_limits: [str]            # what this metric cannot prove
  verified_at: ts?; verified_by: str?; doc_ref: str?
  critical: bool
```

### 2.6 Analysis outputs

`MarketTruthAssessment` is `tank.token_analyses.truth` and the content of the Market Truth file; `Decision` is `tank.token_analyses.decision` and, frozen, `tank.cards.evidence -> 'decisions' -> <token_id> -> 'decision'`. The blocks name the main fields; a document has more of them, and a `<field>_prec` next to every time.

```
SpotTruth                            # per token × window × cutoff
  window: W15M | W1H | W4H | W24H | EVENT
  venues: [{venue, complete: bool, excluded_reason: str?, volume_native, buy_qty, sell_qty,
            cvd, buy_share, bs_ratio, volume_share, sign: -1|0|+1}]
  composite_max: {cvd, buy_share, bs_ratio, volume, venues: [str]}
  composite_cohort: {cohort: [str], cvd, buy_share, volume, velocity, share_of_max}?
  breadth: {n_pos, n_neg, n_neutral, pct_pos, pct_neg}
  cw_breadth: {buy, sell, neutral}
  topn: {n, venues: [str], agreement}
  concentration: {hhi, top_volume_venue, top_volume_share, top_contrib_venue, top_contrib_share, others_cwb_dir}
  direction: SpotDirection
  classification: SpotClass
  coverage: {covered_share_est, n_complete, excluded: [{venue, reason}]}
  size_profile: {large_ticket_buy_share, large_ticket_sell_share, compatible_venues: [str]}?
  cohort_consistent: {<other window>: bool}

DerivativesTruth
  per_venue: [{venue, oi_native_start, oi_native_end, oi_native_chg_pct, oi_usd_chg_pct,
               decomposition: {position, markup, interaction, pos_share}, oi_class,
               funding_settled_last, funding_estimate, interval_h, funding_8h_eq, funding_vs_normal,
               basis_bps, perp_volume_usd, perp_taker_buy_share,
               liq_long_usd, liq_short_usd, liq_coverage}]
  synchronized: {venues: [str], oi_native_chg_pct, oi_usd_chg_pct, oi_class, decomposition}?
  funding_dispersion_8h: decimal?
  liquidations: {complete_venues_total: {long, short}, sampled_venues_min: {long, short}}
  incremental_share: {perp, spot}?
  lead_lag: {first_mover: SPOT | PERP | SIMULTANEOUS | UNKNOWN, spot_confirmed: bool?, sequence: [{venue, market, t_first}]}

LiquidityTruth
  per_venue: [{venue, spread_bps, depth_p1_usd, depth_p2_usd?, range_covered_pct,
               slippage_bps: {T1, T2, T3}, tier_notional: {T1, T2, T3}}]
  aggregate_depth_p1_usd, pre_event_depth_p1_usd?
  depth_drop: decimal?; spread_ratio: decimal?
  replenishment: {available: bool, bursts, replenished, median_recovery_s, resilient_bursts}
  elasticity: {bps_per_depth_unit, weak_response: bool, excess_response: bool}
  vol_compression: {rv24, normal_range, state: COMPRESSED | NORMAL | EXPANDED}
  liquidity_state: LiquidityState

SupplyContext
  exchange_inventory: {chg_native_24h, chg_pct, coverage}?   # null + reason when unavailable
  flows: [{class: FRESH_ACCUMULATION | TREASURY_INTERNAL | MM_INVENTORY | CEX_CUSTODY_MIGRATION |
           UNLOCK_DISTRIBUTION | OTC_SETTLEMENT | AMBIGUOUS, qty, ts, evidence}]
  unlocks_next_14d: [{date, qty, pct_circulating, recipient_class, transferable: bool?}]
  lending: {utilization, borrow_apr, chg_24h}?
  stablecoin_chain: {chain, supply_chg_24h, supply_chg_7d}?
  supply_in_evidence: TRUE | FALSE | UNKNOWN

RelativePrice
  ref_venue: str
  anchor: {type: T0 | T1 | KNOWN_TO_US_AT, ts, ref_price}
  windows: {W15M|W1H|W4H|W24H|EVENT: {r_raw, r_btc_adj, r_eth_adj, r_sector_adj, pctile}}
  beta_btc, beta_eth: decimal?
  pre_event_runup: {ar, pctile, flag: bool}
  repricing_band: RepricingBand
  market_context: MarketContext; context_inputs: {...}

DataConfidence
  class: LOW | MEDIUM | HIGH          # §5.10 conditions
  failed: [{condition, reason}]      # conditions that keep it from HIGH
  limiting: {condition, reason}      # printed as the card's "main unknown"

MarketTruthAssessment
  token_id, event_id, cutoff, primary_window
  spot: {window: SpotTruth}
  derivatives: DerivativesTruth | NOT_APPLICABLE
  liquidity: LiquidityTruth
  supply: SupplyContext
  relative: RelativePrice
  move_class: MoveClass; support: int; alternatives: [MoveClass]
  divergence: {state: DivergenceState,
               candidates: [{state, eligible, refuted, testable, support}],
               unresolved: [DivergenceState]}
  flags: [PRICE_MARKUP_OI | NOT_COHORT_CONSISTENT | PRE_EVENT_RUNUP | FRAGMENTATION_INVESTIGATE | ...]
  decisive_facts: [str]              # 2–3 facts selected for the card
  data_confidence: DataConfidence
  class_confidence: Certainty

MovementOutlook                      # the decision's `outlook`
  direction: DirectionBias; direction_rule: str      # §6.1 row matched
  potential: MovePotential; potential_rule: str      # §6.2 row matched
  best_horizon: Horizon; horizon_reason: str
  scenarios: {base, upside, failure}                 # sentences, no numbers
  confidence: Certainty; caps: {data, event, market_truth}
  tactical: bool

Decision
  thesis_grade: Grade; thesis_rule: str             # §4.8 row matched
  trade_grade: Grade; trade_reasons: [rule_id]
  action: Action; action_rule: rule_id; tactical: bool; investigate: bool
  confidence_limiting: {condition, reason}
  conditions: [{cond_id, role, expr, human_text}]   # armed as tank.watches of origin DECISION
  outlook: MovementOutlook
  entry_ref_price, invalidation_price: decimal?     # reference-venue price; null when no reference price is known
```

### 2.10 Metric Semantics registry — initial content (`semantics.yaml`)

Trade aggressor side, units and IDs:

| `metric_key` | Field | Meaning in Tank | Unit / time | Dedup key | Evidence |
|---|---|---|---|---|---|
| `binance.spot.aggTrade` / `binance.usdm.aggTrade` | `m` | `m = true` → buyer was maker → aggressor SELL | `q` base units; `T` ms | `a` (agg ID; `f`–`l` trade range) | Live sample `"m":false` on WLDUSDT |
| `coinbase.spot.matches` / REST `trades` | `side` | Maker order side → aggressor is the opposite side | `size` base; `time` ISO-8601 µs | `trade_id` | Exchange documentation; live sample `"side":"sell"` |
| `okx.spot.trades` / `okx.swap.trades` | `side` | Taker side | `sz` base (spot) or contracts (swap, × `ctVal`); `ts` ms | `tradeId` | — |
| `bybit.spot.publicTrade` / `bybit.linear.publicTrade` | `S` (WS), `side` (REST) | Taker side | `v`/`size` base; `T`/`time` ms | `i` / `execId` | — |
| `kraken.spot.trade` | `side` (WS v2), `b`/`s` (REST) | Taker side | `qty` base; REST time = seconds (float) | `trade_id` | — |
| `hyperliquid.perp.trades` | `side` | `B` → aggressor BUY, `A` → aggressor SELL | `sz` coin; `time` ms | `tid` | 16 Oct 2026, BTC/ETH/HYPE/SOL against the book: of trades printed at the bid or ask, 104 of 115 `B` at the ask, 49 of 62 `A` at the bid |

Open interest:

| `metric_key` | Field used | Unit / sidedness | Not to be used | Evidence |
|---|---|---|---|---|
| `binance.usdm.openInterest` | `openInterest` | Base units, single-sided (WLDUSDT 16 Oct 2026: 203,999,216 WLD) | — | — |
| `binance.usdm.openInterestHist` | `sumOpenInterest`; `sumOpenInterestValue` | Base units, single-sided; USD notional (price-contaminated); 5m buckets, 30-day history | `CMCCirculatingSupply` (not OI) | — |
| `okx.swap.open-interest` | `oiCcy` | Coin units, single-sided (`oi` = contracts; `oi × ctVal` = `oiCcy`; WLD `ctVal` = 1) | `oiUsd` alone | — |
| `bybit.linear.open-interest` | `singleOpenInterest` | Base units, single-sided | `openInterest` = both sides counted (ratio 2.000 on BTCUSDT, ETHUSDT, WLDUSDT, 16 Oct 2026) | — |
| `hyperliquid.perp.ctx` | `openInterest` | Coin units; sidedness not published by Hyperliquid | Summing with other venues | Per-venue % change only (a sidedness factor cancels in a ratio) |

Funding:

| `metric_key` | Settled value | Current estimate | Interval | Evidence |
|---|---|---|---|---|
| Binance USDⓈ-M | `/fapi/v1/fundingRate` → `fundingRate` at `fundingTime` | `/fapi/v1/premiumIndex` → `lastFundingRate` (+ `nextFundingTime`); WS `r` | `fundingIntervalHours` from `/fapi/v1/fundingInfo`, else 8 h | — |
| OKX SWAP | `settFundingRate` (`settState`), history `fundingRate` | `fundingRate` (`method: current_period`) applying at `fundingTime` | spacing of `prevFundingTime` → `fundingTime` (8 h on WLD) | — |
| Bybit linear | `/v5/market/funding/history` → `fundingRate` | tickers `fundingRate` (+ `nextFundingTime`) | `fundingIntervalHour` (8 on WLD) | — |
| Hyperliquid | `fundingHistory` | `metaAndAssetCtxs` → `funding` | 1 h | WLD 16 Oct 2026: 0.0000125 per hour = 0.0100% per 8 h, equal to Binance, OKX and Bybit |

Liquidations:

| Feed | Coverage class |
|---|---|
| Binance `{s}@forceOrder` | SAMPLED — at most the latest liquidation per symbol per 1,000 ms |
| Bybit `allLiquidation.{SYMBOL}` | COMPLETE — Bybit documentation: "push all liquidations that occur on Bybit" (USDT, USDC and inverse contracts, every 500 ms) |
| OKX `liquidation-orders` | SAMPLED — OKX documentation: "This data doesn't represent the total number of liquidations on OKX" |
| Hyperliquid | NOT_SUPPORTED (no public stream) |

Tank always reads venue fields by this table; there is no runtime check of their meaning. When a venue changes a field, this table and `semantics.yaml` are updated.


### 2.11 Registry — initial content (`registry.yaml`)

Token identities were verified on 16 Oct 2026 by matching the CoinGecko price with the venue price (LIT 3.17 vs OKX 3.1733; XPL 0.0832 vs 0.0834; WLD 0.516 vs 0.519). Project accounts come from each project's website, CoinGecko or DefiLlama and exist on X (oEmbed HTTP 200).

| `token_id` | Identity (chain: contract) | CoinGecko id | Unlock dataset slug | Organization X accounts (01 §4.3) |
|---|---|---|---|---|
| `bitcoin:BTC` | native | `bitcoin` | — | @bitcoincoreorg |
| `ethereum:ETH` | native | `ethereum` | — | @ethereum, @ethereumfndn |
| `uniswap:UNI` | Ethereum `0x1f9840a85d5af5bf1d1762f925bdaddc4201f984` | `uniswap` | `uniswap` | @Uniswap, @UniswapFND, @unichain |
| `pancakeswap:CAKE` | BNB Chain `0x0e09fabb73bd3ade0a17ecc321fd13a19e81ce82` | `pancakeswap-token` | `pancakeswap` | @PancakeSwap |
| `aerodrome:AERO` | Base `0x940181a94a35a4569e4529a3cdfb74e38fd98631` | `aerodrome-finance` | `aerodrome` | @aeroxyz, @dromoslabs, @VelodromeFi |
| `curve:CRV` | Ethereum `0xd533a949740bb3306d119cc777fa900ba034cd52` | `curve-dao-token` | `curve-finance` | @CurveFinance |
| `1inch:1INCH` | Ethereum `0x111111111117dc0aa78b770fa6a738034120c302` | `1inch` | — (none published) | @1inch |
| `0x:ZRX` | Ethereum `0xe41d2489571d322189246dafa5ebde1f4699f498` | `0x` | — (none published) | @0xProject, @zeroexprotocol, @matchaxyz |
| `cow:COW` | Ethereum `0xdef1ca1fb7fbcdc777520aa7f396b4e015f497ab` | `cow-protocol` | `cowswap` | @CoWSwap |
| `hyperliquid:HYPE` | Hyperliquid L1, HyperCore token `0x0d01dc56dcaaca66ad901c959b4011ec` | `hyperliquid` | `hyperliquid` | @HyperliquidX, @HyperFND |
| `lighter:LIT` | Ethereum `0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2` | `lighter` | `lighter` | @Lighter_xyz |
| `aave:AAVE` | Ethereum `0x7fc66500c84a76ad7e9c93437bfc5ac33e2ddae9` | `aave` | `aave` | @aave |
| `morpho:MORPHO` | Ethereum `0x58d97b57bb95320f9a05dc918aef65434969c2b2` | `morpho` | `morpho` | @Morpho |
| `euler:EUL` | Ethereum `0xd9fcd98c322942075a5c3860693e9f4f03aae07b` | `euler` | `euler` | @eulerfinance |
| `ondo:ONDO` | Ethereum `0xfaba6f8e4a5e8ab82f62fe7c39859fa577269be3` | `ondo-finance` | `ondo-finance` | @Ondo, @OndoFoundation, @OndoPerps |
| `layerzero:ZRO` | Ethereum `0x6985884c4392d348587b19cb9eaaf157f13271cd` (same address on Base, Arbitrum, Optimism, BNB Chain, Polygon, Avalanche) | `layerzero` | `layerzero` | @LayerZero_Core, @LayerZero_Labs, @LayerZero_Fndn, @StargateFinance |
| `quant:QNT` | Ethereum `0x4a220e6096b25eadb88358cb44068a3248254675` | `quant-network` | — (none published) | @quantnetwork |
| `avalanche:AVAX` | native (C-Chain) | `avalanche-2` | `avalanche` | @avax, @AvaLabs, @AvalancheFDN |
| `near:NEAR` | native | `near` | `near-protocol` | @NEARProtocol, @near_ai |
| `plasma:XPL` | native (Plasma chain) | `plasma` | `plasma` | @Plasma |
| `ethena:ENA` | Ethereum `0x57e114b691db790c35207b2e685d4a43181e6061` | `ethena` | `ethena` | @ethena |
| `world:WLD` | Ethereum `0x163f8c2467924be0ae7b5347228cabf260318753`; World Chain `0x2cfc85d8e48f8eab294be644d9e25c3030863003`; Optimism `0xdc6ff44d5d932cbd77b52e5612ba0529dc6226f1` | `worldcoin-wld` | `worldcoin` | @worldnetwork, @tfh_technology, @worldcoinfnd, @world_chain_ |

Instrument symbols: Binance `{T}USDT` (spot and USDⓈ-M), Coinbase `{T}-USD`, Kraken `{T}/USD` (BTC is `XBT/USD`), OKX `{T}-USDT` and `{T}-USDT-SWAP`, Bybit `{T}USDT` (spot and linear), Hyperliquid `{T}`. Only markets marked Y in 02 §4.10 are subscribed. Binance spot `LITUSDT` returns 2025 history of Litentry, a different and delisted token, and is never used.

Aliases used to resolve entity names to the registry (V3; whole words, case-insensitive; `$TICKER` always resolves; generic words need the qualifier shown):

| Token | Aliases |
|---|---|
| UNI | Uniswap, Uniswap Labs, Uniswap Foundation, Unichain |
| CAKE | PancakeSwap |
| AERO | Aerodrome |
| CRV | Curve Finance, Curve DAO, crvUSD |
| 1INCH | 1inch, 1inch Network |
| ZRX | 0x Protocol, 0x Labs, Matcha |
| COW | CoW Protocol, CoW Swap, CoW DAO |
| HYPE | Hyperliquid, HyperEVM, HyperCore |
| LIT | Lighter only with "LIT", "Lighter.xyz", "Lighter DEX" or "Lighter exchange" |
| AAVE | Aave, Aave Labs, Aave DAO, GHO |
| MORPHO | Morpho, Morpho Blue |
| EUL | Euler Finance, Euler v2 |
| ONDO | Ondo, Ondo Finance, Ondo Global Markets, USDY, OUSG |
| ZRO | LayerZero, LayerZero Labs |
| QNT | Quant Network, Overledger |
| AVAX | Ava Labs, Avalanche network, Avalanche C-Chain |
| NEAR | NEAR Protocol, NEAR Foundation |
| XPL | Plasma only with "XPL", "Plasma chain" or "Plasma network" |
| ENA | Ethena, Ethena Labs, USDe, sUSDe |
| WLD | Worldcoin, World Network, World App, World Chain, World ID, Tools for Humanity |

### 2.12 Dependency map — initial content (`dependency_map.yaml`)

Seed for the beneficiary walk (§4.7). An edge supported only by this map starts at COMPATIBLE; higher states need quoted evidence.

| Entity | Token | Layers served | Competes with |
|---|---|---|---|
| Uniswap | UNI | VENUE_DEX, LIQUIDITY_EXECUTION | PancakeSwap, Aerodrome, Curve |
| PancakeSwap | CAKE | VENUE_DEX (BNB Chain) | Uniswap, Aerodrome |
| Aerodrome | AERO | VENUE_DEX (Base) | Uniswap, PancakeSwap |
| Curve | CRV | VENUE_DEX (stable and pegged assets) | Uniswap |
| 1inch | 1INCH | LIQUIDITY_EXECUTION (aggregation) | 0x, CoW Protocol |
| 0x | ZRX | LIQUIDITY_EXECUTION (aggregation API) | 1inch, CoW Protocol |
| CoW Protocol | COW | LIQUIDITY_EXECUTION (batch auctions, solvers) | 1inch, 0x |
| Hyperliquid | HYPE | VENUE_DEX (perps, spot), SETTLEMENT_L1_L2 (HyperEVM) | Lighter; centralized perp venues |
| Lighter | LIT | VENUE_DEX (perps) | Hyperliquid |
| Aave | AAVE | LENDING_COLLATERAL | Morpho, Euler |
| Morpho | MORPHO | LENDING_COLLATERAL | Aave, Euler |
| Euler | EUL | LENDING_COLLATERAL | Aave, Morpho |
| Ondo | ONDO | ISSUER_PRODUCT (tokenized treasuries and stocks) | BlackRock, Franklin Templeton |
| LayerZero | ZRO | INTEROPERABILITY | Quant |
| Quant | QNT | INTEROPERABILITY (bank and enterprise networks) | LayerZero |
| Avalanche | AVAX | SETTLEMENT_L1_L2 | NEAR, Plasma |
| NEAR | NEAR | SETTLEMENT_L1_L2 | Avalanche, Plasma |
| Plasma | XPL | SETTLEMENT_L1_L2 (stablecoin payments chain) | Avalanche, NEAR |
| Ethena | ENA | ISSUER_PRODUCT (USDe synthetic dollar) | Circle, Tether, Paxos |
| World | WLD | ISSUER_PRODUCT (identity, World App payments) | — |
| BlackRock | — | ISSUER_PRODUCT (tokenized funds) | Franklin Templeton, Ondo |
| Franklin Templeton | — | ISSUER_PRODUCT (tokenized funds) | BlackRock, Ondo |
| Securitize | — | ISSUER_PRODUCT, CUSTODY_COMPLIANCE (transfer agent) | — |
| Circle | — | ISSUER_PRODUCT (USDC, EURC) | Tether, Paxos, Ethena |
| Tether | — | ISSUER_PRODUCT (USDT) | Circle, Paxos, Ethena |
| Paxos | — | ISSUER_PRODUCT (stablecoin issuance), CUSTODY_COMPLIANCE | Circle, Tether |
| DTCC | — | CUSTODY_COMPLIANCE (clearing, settlement) | — |
| The Clearing House | — | SETTLEMENT_L1_L2 (bank payment networks); Quant partner (24 Sep 2026) | — |
| BNY | — | CUSTODY_COMPLIANCE | Anchorage Digital |
| Anchorage Digital | — | CUSTODY_COMPLIANCE | BNY |
| Binance, Coinbase, OKX, Bybit, Kraken, Robinhood | — | VENUE_DEX (centralized venues) | each other |
| Chainlink | (LINK, outside the universe) | ORACLE_DATA | — |

---


# Source and market APIs, shared limits
 (S01–S34)

Common to all HTTP sources: header `User-Agent: TankV0/1.0 (<operator contact e-mail>)`; conditional GET (`If-None-Match` / `If-Modified-Since`) where the server returns `ETag` / `Last-Modified`; timeout 20 s; 3 retries with 2/4/8 s backoff; escalated interval 15 s (01 FR-D-02). Tank keeps the parsed item and not the raw payload; items are deduplicated by the item key in the tables below.

HTML page sources: Tank collects every link on the page that matches the source's article pattern below, resolves it to an absolute URL, and treats each URL not seen before as a new item; the article page is then fetched for its full text. Zero matches on a successful fetch marks the source DEGRADED (layout change). Every source works from plain HTTP; Tank runs no browser. S19 reads the JSON search behind its page.

### 3.1 Regulators and market structure (CORE)

| ID | Endpoint(s) | Format | Item key | Fields parsed | Interval |
|---|---|---|---|---|---|
| S01 | `https://www.sec.gov/news/pressreleases.rss` · `https://www.sec.gov/news/speeches-statements.rss` | RSS | `guid` | title, link, pubDate, description; full text fetched from `link` | 60 s · 120 s |
| S02 | `https://www.sec.gov/cgi-bin/browse-edgar?action=getcurrent&type=S-1&owner=include&count=40&output=atom` | Atom | entry `id` (accession) | title, updated, link, summary; kept only when the filer name or title matches the registry, or contains "Trust"/"ETF" together with a crypto term | 120 s |
| S03 | `https://www.federalregister.gov/api/v1/documents.json?conditions[agencies][]=securities-and-exchange-commission&conditions[agencies][]=commodity-futures-trading-commission&conditions[agencies][]=federal-reserve-system&conditions[agencies][]=comptroller-of-the-currency&conditions[agencies][]=treasury-department&conditions[agencies][]=financial-crimes-enforcement-network&conditions[agencies][]=foreign-assets-control-office&conditions[agencies][]=federal-deposit-insurance-corporation&conditions[term]={term}&order=newest&per_page=20` — one request per term: `crypto`, `"digital asset"`, `bitcoin`, `ether`, `stablecoin`, `tokenized` | JSON | `document_number` | title, type (Rule / Proposed Rule / Notice), abstract, html_url, pdf_url, publication_date, agencies, excerpts | 300 s |
| S04 | `https://www.cftc.gov/RSS/RSSGP/rssgp.xml` · `https://www.cftc.gov/RSS/RSSENF/rssenf.xml` | RSS | `guid` | title, link, pubDate | 120 s · 300 s |
| S05 | `https://www.federalreserve.gov/feeds/press_all.xml` | RSS | `guid` | title, link, pubDate, description | 120 s |
| S06 | `https://www.occ.gov/rss/occ_news.xml` | RSS | `guid` | title, link, pubDate | 300 s |
| S07 | `https://home.treasury.gov/news/press-releases` (response ≈ 8 s) · `https://ofac.treasury.gov/rss.xml` (≈ 11 s) | HTML page · RSS | article URL · `guid` | Article pattern `^/news/press-releases/[a-z]{2}\d{4}/?$` (e.g. `/news/press-releases/sb0661`) · title, link, pubDate, description | 300 s |
| S08 | `https://www.dtcc.com/press-releases` (`/news` now redirects to Insights; checked 19 Oct 2026) | HTML page | article URL | Article pattern `https://www.dtcc.com/press-releases/\d{4}/[a-z0-9-]+` (e.g. `/press-releases/2026/dtcc-turns-tokenization-into-reality`) | 300 s |

### 3.2 Exchanges and brokers (CORE)

| ID | Endpoint(s) | Format | Item key | Fields parsed | Interval |
|---|---|---|---|---|---|
| S09 | List: `https://www.binance.com/bapi/composite/v1/public/cms/article/list/query?type=1&catalogId={48,161,49}&pageNo=1&pageSize=20` (48 New Cryptocurrency Listing, 161 Delisting, 49 Latest Binance News). Detail: `https://www.binance.com/bapi/composite/v1/public/cms/article/detail/query?articleCode={code}` | JSON | `code` | list: `id`, `code`, `title`, `releaseDate` (ms); detail: `title`, `body`, `publishDate`, catalog names | 30 s |
| S10 | `https://www.okx.com/api/v5/support/announcements?annType={type}` for `announcements-new-listings`, `announcements-delistings`, `announcements-trading-updates`, `latest-events` | JSON | `url` + `pTime` | `annType`, `title`, `url`, `pTime`, `businessPTime` (ms) | 60 s |
| S11 | `https://api.bybit.com/v5/announcements/index?locale=en-US&type={type}&limit=20` for `new_crypto`, `delistings`, `latest_bybit_news` | JSON | `url` | `title`, `description`, `type.key`, `tags`, `url`, `dateTimestamp`, `publishTime` (ms) | 60 s |
| S12 | `https://blog.kraken.com/feed` | RSS | `guid` | title, link, pubDate, categories, content | 120 s |
| S13 | `https://robinhood.com/newsroom/` (moved from `newsroom.aboutrobinhood.com`; checked 19 Oct 2026) | HTML page | article URL | Article pattern `^/(?:us/en/)?newsroom/(?!category/)[A-Za-z0-9-]+/?$` (e.g. `/us/en/newsroom/hood-summit-2026`) | 300 s |
| S14 | Binance `https://api.binance.com/api/v3/exchangeInfo` + `https://fapi.binance.com/fapi/v1/exchangeInfo`; Coinbase `https://api.exchange.coinbase.com/products`; Kraken `https://api.kraken.com/0/public/AssetPairs`; OKX `https://www.okx.com/api/v5/public/instruments?instType=SPOT` and `instType=SWAP`; Bybit `https://api.bybit.com/v5/market/instruments-info?category=spot` and `category=linear` (`limit=1000`); Hyperliquid `POST https://api.hyperliquid.xyz/info` body `{"type":"meta"}` | JSON | venue + symbol + status | symbol, base, quote, status / state, contract type; diff against the previous snapshot | 60 s (Kraken 120 s) |

### 3.3 Protocols and issuers (CORE)

| ID | Page | Article pattern (example match on 16 Oct 2026) | Interval |
|---|---|---|---|
| S15 | `https://blog.uniswap.org/` | `^/(?!category/)[a-z0-9-]{8,}$` (`/uniswap-is-live-on-arc`) | 600 s |
| S16 | `https://ondo.finance/blog` | `^/blog/[a-z0-9-]+$` (`/blog/introducing-ondo-private-markets`) | 600 s |
| S17 | `https://layerzero.network/blog` | `^/blog/[a-z0-9-]+$` (`/blog/introducing-atlas`) | 600 s |
| S18 | `https://www.blackrock.com/corporate/newsroom/media/press-releases` | `/corporate/newsroom/media/press-releases/[a-z0-9-]+` (`…/blackrock-reports-third-quarter-2026`) | 600 s |
| S19 | `POST https://www.franklintempleton.com/api/articleApi` (form: `articleType=press-release`, filter `pressReleaseCategory.exact=news-room`, `en-US`, newest 24) — the JSON search the press-releases page uses; each hit carries title, URL, reference date and full text (`contentString`) | press release URL | 600 s |
| S20 | `https://www.circle.com/pressroom` | `^/pressroom/[a-z0-9-]+$` (`/pressroom/circle-to-announce-q3-2026-financial-results-on-november-4-2026`) | 600 s |
| S21 | `https://tether.io/feed/` — RSS, item key `guid` | — | 300 s |
| S22 | `https://www.paxos.com/newsroom` (article links moved from `/newsroom/…` to `/blog/…`; checked 10 Nov 2026) | `^/blog/[a-z0-9-]+$` (`/blog/paxos-joins-solana-developer-platform`) | 600 s |

### 3.4 Governance (CORE)

| ID | Endpoint(s) | Format | Item key | Fields parsed | Interval |
|---|---|---|---|---|---|
| S23 | `https://gov.uniswap.org/latest.rss`, `https://governance.aave.com/latest.rss`, `https://gov.ethenafoundation.com/latest.rss`, `https://forum.cow.fi/latest.rss`, `https://forum.morpho.org/latest.rss`, `https://forum.euler.finance/latest.rss`, `https://gov.1inch.network/latest.rss` (moved from `gov.1inch.io`), `https://gov.near.org/latest.rss` | RSS (Discourse) | topic URL | title, link, pubDate, category, first-post text; only topics not seen before | 300 s (Euler, 1inch, NEAR: 600 s) |
| S24 | `POST https://hub.snapshot.org/graphql` — `proposals(first: 20, where: {space_in: ["uniswapgovernance.eth","aavedao.eth","cakevote.eth","cow.eth","morpho.eth","1inch.eth"]}, orderBy: "created", orderDirection: desc) { id title body state start end scores scores_total space { id } }` | GraphQL | `id` (+ `state`) | new proposals; state changes (`active` → `closed`) and final scores become STATE_UPDATE items; `end` schedules a milestone check | 120 s |

### 3.5 Technical artifacts (SECONDARY)

| ID | Endpoint(s) | Format | Item key | Interval |
|---|---|---|---|---|
| S25 | Releases: `https://github.com/Uniswap/v4-core/releases.atom`, `https://github.com/aave-dao/aave-v3-origin/releases.atom`, `https://github.com/cowprotocol/services/releases.atom`, `https://github.com/hyperliquid-dex/hyperliquid-python-sdk/releases.atom`, `https://github.com/1inch/swap-vm/releases.atom`, `https://github.com/elliottech/lighter-python/releases.atom`, `https://github.com/ava-labs/avalanchego/releases.atom`, `https://github.com/near/nearcore/releases.atom`, `https://github.com/worldcoin/world-chain/releases.atom`, `https://github.com/PlasmaLaboratories/node-templates/releases.atom`. Commits: `https://github.com/LayerZero-Labs/LayerZero-v2/commits/main.atom`, `https://github.com/morpho-org/morpho-blue/commits/main.atom` | Atom | entry `id` | 600 s |

Feeds checked on 16 Oct 2026: every release feed above except Uniswap v4-core (last release Jan 2025, kept for the next protocol version) had releases in 2026; Morpho Blue commits are active (latest 16 Oct 2026), LayerZero v2 commits are quiet (latest Feb 2026). Repositories checked and left out because they had no release in 2026: PancakeSwap `infinity-core`, Aerodrome `slipstream` and `contracts`, Curve `curve-stablecoin`, 0x `0x-settler`, Euler `evk-periphery` and `euler-vault-kit`, Ondo `rwa-contracts`, Ethena `ethena-minting-client`; Quant's public repositories are forks and tools.

GitHub evidence is SOURCE_SIDE_SUPPORT: it can raise an integration claim to BUILT at most (03 §3.6).

### 3.6 Institutional and custody (SECONDARY)

| ID | Page | Article pattern (example match on 16 Oct 2026) | Interval |
|---|---|---|---|
| S26 | `https://www.bny.com/corporate/global/en/about-us/newsroom.html` | `/corporate/global/en/about-us/newsroom/press-release/[a-z0-9-]+\.html` (`…/bny-reports-third-quarter-2026-results-130478.html`) | 600 s |
| S27 | `https://www.theclearinghouse.org/About/Media/press-releases` | `/payment-systems/Articles/\d{4}/\d{2}/[A-Za-z0-9-]+` (`/payment-systems/Articles/2026/09/The-Clearing-House-Partners-with-Quant-to-Advance-the--On-Chain-Money-Initiative`) | 600 s |
| S28 | `https://www.anchorage.com/insights` | `^/press-room/[a-z0-9-]+$` (`/press-room/the-lifecycle-of-staked-eth`) | 600 s |

### 3.7 X (S29, SECONDARY)

- Account set: the 86 handles in 01 §4.3, listed as `x_accounts` in `registry.yaml`.
- Reader: one synchronous run of the Apify actor `fdfsfsdfasfa/tank-x-notifier` (build `direct`) every 120 s, authorized by `APIFY_API_TOKEN`; no X account or session. The actor reads each account's public profile page signed out and returns every visible own post, usually the latest five per account (no reposts, no protected accounts), with the next per-account cursors.
- Per post: status ID, author handle, complete text, exact publish time and post URL; the raw evidence is the actor response. A post that quotes, replies to or links another post carries that post in the item's `quoted` field, one block per post: `@monitored quoted|replied to|linked a post by @author (post URL, published time):` followed by its text, or `[text unavailable: reason]`. That text is the other author's words, not the monitored account's. Signed-out profiles show no reposts and no replies to other accounts, so those never arrive. The first run for an account only records its cursor, so posts from before Tank watched it are never ingested; later, a post is new when its ID is above the cursor. An account that posted more than its profile shows between runs is reported as a history gap for that pass.
- Handle check: `tank sources check` calls `https://publish.twitter.com/oembed?url=https://x.com/{handle}` for each handle (follows the redirect to `publish.x.com`; HTTP 200 = exists) and confirms the owner from the profile bio (`https://syndication.twitter.com/srv/timeline-profile/screen-name/{handle}`, rate-limited to a few requests per minute) or from the person's IQ.wiki, Wikidata or GitHub profile; all 86 passed on 16–17 Oct 2026 (e.g. @el33th4xor bio: "Founder and CEO @avalabs"; @vnovakovski: IQ.wiki "founder and CEO of Lighter"; @fleupold_: Devcon speaker page and GitHub bio "Technical lead at CowProtocol"). Organization handles were taken from the project's own website, docs or GitHub organization; people's handles from the official team page, IQ.wiki, Wikidata, GitHub or reputable news. Handles that must not be used: wrong person — @nathanallman (an unrelated account; Ondo's founder Nathan Allman used @nathanlallman and died on 25 May 2026); unconfirmed or squatted — @fleupold (Felix Leupold is @fleupold_), @CoWDAO, @HyperFoundation, @HyperliquidLabs, @worldcoin (re-registered in Mar 2026); HTTP 404 — @aerodromefi, @OndoFinance, @quant_network, @ethena_labs, @eulerlabs. Left out because no official source confirms the owner: @iliensinc (Hyperliquid co-founder), @MathisGD_ (Morpho co-founder), @chef_mochi (PancakeSwap). Left out as dormant or no longer at the project: @nearfoundation, @k06a, @PaoloTasca, @kevinsekniqi, @Tederminant, @John1wu.
- Terms: the actor reads the public X web UI, which carries terms-of-service risk, and Apify bills each run (recorded in `terms_notes`).

### 3.8 News (SECONDARY)

| ID | Endpoint(s) | Interval |
|---|---|---|
| S30 | `https://feeds.bbci.co.uk/news/business/rss.xml` · `https://feeds.bbci.co.uk/news/technology/rss.xml` | 120 s · 300 s |
| S31 | `https://feeds.bloomberg.com/markets/news.rss` | 120 s |
| S32 | `https://news.google.com/rss/search?q=site:reuters.com+crypto+when:1d&hl=en-US&gl=US&ceid=US:en` | 300 s |
| S33 | `https://www.coindesk.com/arc/outboundfeeds/rss/` | 120 s |
| S34 | `https://www.theblock.co/rss.xml` | 120 s |

All RSS; item key `guid` (else `link`); fields title, link, pubDate, description. Bloomberg headlines (paywalled) are used for discovery; facts are confirmed from primary sources.

---

## 4. Market data catalog

**The sandbox never connects to an exchange.** tank-capture is the only client of the exchange hosts below; it records every print, trades, books, klines, OI, funding, liquidations and tickers into ClickHouse database `mkt` (see Executable sandbox access), which the agent reads. The endpoints are listed so the agent knows what each column came from, not to call them.

Tank-side request budgets are set at ≤ 50% of each venue's documented limit. Binance limits below were read from `exchangeInfo.rateLimits`. Instrument symbols per venue are listed in 03 §2.11.

### 4.1 Binance Spot

| Purpose | Endpoint | Key fields |
|---|---|---|
| Hot trades | WSS `wss://data-stream.binance.vision/stream?streams={s}@aggTrade` | `a` agg ID, `p`, `q`, `f`/`l` first/last trade ID, `T` ms, `m` buyer-is-maker (`true` → aggressive SELL) |
| Hot book | WSS `{s}@depth@100ms` + snapshot `GET https://api.binance.com/api/v3/depth?symbol={S}&limit=1000` (sync by `lastUpdateId`) | bids/asks |
| Base klines | `GET https://api.binance.com/api/v3/klines?symbol={S}&interval=1m` | row: openTime, o, h, l, c, volume, closeTime, quoteVolume, trades, takerBuyBase, takerBuyQuote |
| Backfill | `GET /api/v3/aggTrades?symbol={S}&fromId=` or `startTime`/`endTime` (≤ 1 h window) | as WS |
| 24h volume | `GET /api/v3/ticker/24hr?symbol={S}` | volume, quoteVolume |
| Limits | 6,000 request weight / min / IP; Tank budget ≤ 3,000; header `X-MBX-USED-WEIGHT-1M` read on every response | — |
| Exclusion | `LITUSDT` spot history belongs to Litentry (delisted, different token): never used for LIT | — |

### 4.2 Binance USDⓈ-M Futures

| Purpose | Endpoint | Key fields |
|---|---|---|
| Hot trades | WSS `wss://fstream.binance.com/market/stream?streams={s}@aggTrade` — the market path; the old `/stream` and `/ws` paths accept connections but push no market data (checked 17 Oct 2026) | as spot |
| Order book | WSS `wss://fstream.binance.com/public/stream?streams={s}@depth@100ms`; initialize with `GET https://fapi.binance.com/fapi/v1/depth?symbol={S}&limit=1000` | `U`, `u`, `pu` sequence bridge; `b`, `a` price/quantity updates. Keep this public connection separate from the market connection; a book disconnect does not establish a trade gap. |
| Mark / funding estimate | WSS `{s}@markPrice@1s` on the same `/market/stream` connection | `p` mark, `i` index, `r` current funding estimate, `T` next funding time |
| Liquidations | WSS `{s}@forceOrder` on the same `/market/stream` connection | `o.S` side, `o.q` qty, `o.ap` avg price, `o.T` — **SAMPLED**: at most the latest liquidation per symbol per 1,000 ms |
| OI now | `GET https://fapi.binance.com/fapi/v1/openInterest?symbol={S}` | `openInterest` (base units, single-sided), `time` |
| OI history | `GET /futures/data/openInterestHist?symbol={S}&period=5m` | `sumOpenInterest` (base), `sumOpenInterestValue` (USD), `timestamp`; last 30 days only |

Binance historical OI `timestamp` is the **end** of its requested period. Keep the raw timestamp and actual period duration; normalized anchor `END` makes a five-minute bucket cover the preceding five minutes. Bybit historical OI is a timestamped stock observation with `EXACT` precision (`SOURCE_TIMESTAMP_POINT`), not a bucket whose edge is inferred from request cadence. Request cadence remains collection provenance. The field registry supplies these meanings without runtime semantic re-verification. The Binance documentation receipt hashes its quoted field description only; direct local retrieval returned HTTP 202 with an empty body, so no full-page capture is claimed.
| Funding estimate | `GET /fapi/v1/premiumIndex?symbol={S}` | `markPrice`, `indexPrice`, `lastFundingRate` (current estimate), `nextFundingTime`, `interestRate` |
| Funding settled | `GET /fapi/v1/fundingRate?symbol={S}` | `fundingTime`, `fundingRate`, `markPrice` |
| Funding interval | `GET /fapi/v1/fundingInfo` | `fundingIntervalHours` for symbols with non-default interval (default 8 h) |
| Taker volume | `GET /futures/data/takerlongshortRatio?symbol={S}&period=5m` | `buyVol`, `sellVol`, `buySellRatio` |
| Limits | 2,400 request weight / min / IP; Tank budget ≤ 1,200 | — |

The separate futures depth route follows Binance's [WebSocket change notice](https://developers.binance.com/en/docs/products/derivatives-trading-usds-futures/websocket-market-streams/Important-WebSocket-Change-Notice) and was checked with actual BTC/ETH depth streams on 18 October 2026. Preserve snapshot and stream sequence checks when reconnecting.

### 4.3 Coinbase Exchange

| Purpose | Endpoint | Key fields |
|---|---|---|
| Hot trades | WSS `wss://ws-feed.exchange.coinbase.com` channel `matches` | `trade_id`, `side` = **maker** side (aggressor is the opposite), `size`, `price`, `time` |
| Hot book | same socket, channel `level2_batch`; `heartbeat` for sequence checks | — |
| Backfill | `GET https://api.exchange.coinbase.com/products/{id}/trades` (paginate with `after`) | `trade_id`, `side` (maker), `size`, `price`, `time` |
| Book snapshot | `GET /products/{id}/book?level=2` | — |
| 24h volume | `GET /products/{id}/stats` | — |
| Limits | Tank budget ≤ 5 requests/s | — |

### 4.4 OKX

| Purpose | Endpoint | Key fields |
|---|---|---|
| Hot trades | WSS `wss://ws.okx.com:8443/ws/v5/public` channel `trades` | `tradeId`, `px`, `sz`, `side` (taker), `ts`, `count` (pushes may aggregate one taker order) |
| Hot book | channel `books` (400 levels, CRC32 checksum) | — |
| OI | channel `open-interest`; `GET https://www.okx.com/api/v5/public/open-interest?instType=SWAP&instId={X}-USDT-SWAP` | `oi` (contracts), `oiCcy` (coin), `oiUsd`, `ts` |
| Contract size | `GET /api/v5/public/instruments?instType=SWAP&instId=` | `ctVal`, `ctMult`, `ctValCcy` (WLD-USDT-SWAP: `ctVal` = 1 WLD) |
| Funding | channel `funding-rate`; `GET /api/v5/public/funding-rate?instId=` | `fundingRate` (current period), `settFundingRate` (last settled), `settState`, `fundingTime`, `nextFundingTime`, `prevFundingTime`, `premium` |
| Funding history | `GET /api/v5/public/funding-rate-history?instId=` | `fundingRate`, `realizedRate`, `fundingTime` |
| Mark / index | channels `mark-price`, `index-tickers` | — |
| Liquidations | channel `liquidation-orders` (`instType` SWAP) | **SAMPLED** — OKX documentation: "This data doesn't represent the total number of liquidations on OKX" |
| Backfill | `GET /api/v5/market/history-trades?instId=` | as WS |

### 4.5 Bybit

| Purpose | Endpoint | Key fields |
|---|---|---|
| Hot trades | WSS `wss://stream.bybit.com/v5/public/spot` and `/v5/public/linear`, topic `publicTrade.{SYMBOL}` | `i` trade ID, `T` ms, `S` taker side, `v`, `p`, `BT` block trade |
| Hot book | topic `orderbook.200.{SYMBOL}` (spot) | — |
| Linear ticker | topic `tickers.{SYMBOL}`; `GET https://api.bybit.com/v5/market/tickers?category=linear&symbol=` | `openInterest` (**double-sided**), `openInterestValue`, `fundingRate`, `nextFundingTime`, `fundingIntervalHour`, `markPrice`, `indexPrice` |
| OI | `GET /v5/market/open-interest?category=linear&symbol={S}&intervalTime=5min` | `openInterest` and `singleOpenInterest`; observed 16 Oct 2026: `openInterest` / `singleOpenInterest` = 2.000 for BTCUSDT, ETHUSDT, WLDUSDT → Tank uses `singleOpenInterest` |
| Funding settled | `GET /v5/market/funding/history?category=linear&symbol=` | `fundingRate`, `fundingRateTimestamp` |
| Liquidations | topic `allLiquidation.{SYMBOL}` | **COMPLETE** — Bybit documentation: "push all liquidations that occur on Bybit", USDT/USDC/inverse contracts, every 500 ms |
| Backfill | `GET /v5/market/recent-trade?category=spot&symbol=` | `execId`, `price`, `size`, `side`, `time`, `seq`; last 1,000 trades only |

### 4.6 Kraken

| Purpose | Endpoint | Key fields |
|---|---|---|
| Hot trades | WSS `wss://ws.kraken.com/v2` channel `trade` | `trade_id`, `side` (taker), `qty`, `price`, `timestamp` |
| Hot book | channel `book` (depth 1000, CRC32 checksum) | — |
| Backfill | `GET https://api.kraken.com/0/public/Trades?pair={P}&since=` | row: price, volume, time (seconds, float), `b`/`s` (taker side), `l`/`m`, misc, trade_id |
| Limits | Tank budget ≤ 1 request/s | — |

### 4.7 Hyperliquid (perpetuals)

| Purpose | Endpoint | Key fields |
|---|---|---|
| Hot trades | WSS `wss://api.hyperliquid.xyz/ws` subscription `trades` | `coin`, `side` (`B` = aggressive buy, `A` = aggressive sell — measured 16 Oct 2026 on BTC, ETH, HYPE, SOL: 90% of `B` trades printed at the ask, 79% of `A` trades at the bid), `px`, `sz`, `time`, `tid` |
| Context | subscription `activeAssetCtx`; `POST https://api.hyperliquid.xyz/info` `{"type":"metaAndAssetCtxs"}` | `funding` (hourly), `openInterest` (coin units; sidedness not published → used only as per-venue % change, never summed), `markPx`, `oraclePx`, `premium`, `dayNtlVlm` |
| Funding history | `{"type":"fundingHistory","coin":"{X}","startTime":…}` | — |
| Liquidations | no public stream | NOT_SUPPORTED |

### 4.8 History, fundamentals, supply

| Source | Endpoint | Use |
|---|---|---|
| DefiLlama API | `https://api.llama.fi/summary/fees/{protocol}?dataType=dailyFees` / `dailyRevenue` / `dailyHoldersRevenue` (`total24h`, `total30d`, `totalDataChart`); `https://stablecoins.llama.fi/stablecoincharts/{chain}`; `https://yields.llama.fi/lendBorrow` (DefiLlama shuts down the free yield endpoints `/pools` and `/chart/{pool}` on 13 Nov 2026, moving them to the paid API; Tank uses only `/lendBorrow`, which the notice does not name and which still answered on 19 Oct 2026) | Capture chain, stablecoin supply of the settlement chain, lending utilization |
| DefiLlama unlock datasets | `https://defillama-datasets.llama.fi/emissions/{slug}` (list: `…/emissionsProtocolsList`, 371 protocols on 16 Oct 2026); slugs per token in 03 §2.11; none published for 1INCH, ZRX, QNT | `unlocks` for supply context, refreshed daily |
| Exchange wallets | DefiLlama-Adapters `projects/binance/index.js` at commit `4a6ef31a4eed4f24882a7d82bff50306b40b6d6c` (17 EVM addresses) and `projects/okex/index.js` at commit `b70f0fb4dc9ff463866d676c14d21b0ed0930d76` (323 EVM addresses) → `exchange_addresses.yaml` | Exchange inventory and wallet flows (Bybit, Coinbase, Kraken: no public list → n/a) |
| Etherscan API v2 (free key) | `https://api.etherscan.io/v2/api?chainid={id}&module=account&action=tokenbalance&contractaddress={token}&address={wallet}&apikey={key}`; `action=tokentx` for transfers | Balances and transfers of the wallets above for EVM tokens of the universe |

### 4.9 Capture tiers

| Tier | Universe | What runs | Cadence |
|---|---|---|---|
| Base (always) | 22 tokens (01 §4.1) on every covered market (§4.10) | REST 1m klines; 24h tickers; OI and funding | Klines every 60 s; 24h tickers and OI + funding every 300 s |
| Hot (escalated, max 15 tokens) | Tokens in an event's analysis set | WebSocket trades and books on every covered venue; OI + funding every 60 s; liquidations; mark/index | Streaming; book summaries every 10 s; 24h tickers every 300 s |

Load check: base tier = 181 market series (22 tokens over the venues of the coverage matrix in §4.10) → ≈ 181 kline requests/min (Binance: 43 series, ≈ 86 weight/min of a 3,000 budget); hot tier ≤ 15 tokens × 9 markets = 135 WebSocket subscriptions on ≈ 10 connections.

### 4.10 Universe coverage (16 Oct 2026)

Y = active USDT/USDC/USD market for spot, USDT-margined perpetual for perp. Regenerated by `tank coverage` at V0-A and weekly.

| Token | BN spot | CB spot | OKX spot | BY spot | KR spot | BN perp | OKX perp | BY perp | HL perp |
|---|---|---|---|---|---|---|---|---|---|
| BTC, ETH, UNI, ONDO, ZRO, CRV, AAVE, NEAR, HYPE, ENA, MORPHO, AVAX, XPL, WLD | Y | Y | Y | Y | Y | Y | Y | Y | Y |
| ZRX, 1INCH | Y | Y | Y | Y | Y | Y | Y | Y | — |
| AERO | Y | Y | — | Y | Y | Y | Y | Y | Y |
| CAKE | Y | Y | — | Y | Y | Y | — | Y | Y |
| QNT | Y | Y | — | Y | Y | Y | Y | Y | — |
| COW | Y | Y | — | — | Y | Y | — | Y | — |
| EUL | Y | Y | — | — | Y | Y | — | Y | — |
| LIT | — | — | Y | Y | Y | Y | Y | Y | Y |

Every token has at least three spot venues and two perpetual venues. Binance spot `LITUSDT` is excluded (Litentry history, §4.1).

---

# Current executable information-source manifest

This manifest is generated from current `sources.yaml` and takes precedence for endpoints that moved after the HLD verification snapshot (notably DTCC and Robinhood). Source identity is unchanged. X list ID and session are operator-private; only the URL template is shown. The DTCC public query credential is extracted at runtime from the official bootstrap script and is not written here.

| Source | Name | Poll seconds | Adapter | Request |
|---|---|---|---|---|
| S01 | SEC | 60 | rss | GET https://www.sec.gov/news/pressreleases.rss |
| S01 | SEC | 120 | rss | GET https://www.sec.gov/news/speeches-statements.rss |
| S02 | SEC EDGAR | 120 | atom | GET https://www.sec.gov/cgi-bin/browse-edgar?action=getcurrent&type=S-1&owner=include&count=40&output=atom |
| S03 | Federal Register | 300 | json | GET https://www.federalregister.gov/api/v1/documents.json?conditions[agencies][]=securities-and-exchange-commission&conditions[agencies][]=commodity-futures-trading-commission&conditions[agencies][]=federal-reserve-system&conditions[agencies][]=comptroller-of-the-currency&conditions[agencies][]=treasury-department&conditions[agencies][]=financial-crimes-enforcement-network&conditions[agencies][]=foreign-assets-control-office&conditions[agencies][]=federal-deposit-insurance-corporation&conditions[term]=crypto&order=newest&per_page=20 |
| S03 | Federal Register | 300 | json | GET https://www.federalregister.gov/api/v1/documents.json?conditions[agencies][]=securities-and-exchange-commission&conditions[agencies][]=commodity-futures-trading-commission&conditions[agencies][]=federal-reserve-system&conditions[agencies][]=comptroller-of-the-currency&conditions[agencies][]=treasury-department&conditions[agencies][]=financial-crimes-enforcement-network&conditions[agencies][]=foreign-assets-control-office&conditions[agencies][]=federal-deposit-insurance-corporation&conditions[term]=%22digital%20asset%22&order=newest&per_page=20 |
| S03 | Federal Register | 300 | json | GET https://www.federalregister.gov/api/v1/documents.json?conditions[agencies][]=securities-and-exchange-commission&conditions[agencies][]=commodity-futures-trading-commission&conditions[agencies][]=federal-reserve-system&conditions[agencies][]=comptroller-of-the-currency&conditions[agencies][]=treasury-department&conditions[agencies][]=financial-crimes-enforcement-network&conditions[agencies][]=foreign-assets-control-office&conditions[agencies][]=federal-deposit-insurance-corporation&conditions[term]=bitcoin&order=newest&per_page=20 |
| S03 | Federal Register | 300 | json | GET https://www.federalregister.gov/api/v1/documents.json?conditions[agencies][]=securities-and-exchange-commission&conditions[agencies][]=commodity-futures-trading-commission&conditions[agencies][]=federal-reserve-system&conditions[agencies][]=comptroller-of-the-currency&conditions[agencies][]=treasury-department&conditions[agencies][]=financial-crimes-enforcement-network&conditions[agencies][]=foreign-assets-control-office&conditions[agencies][]=federal-deposit-insurance-corporation&conditions[term]=ether&order=newest&per_page=20 |
| S03 | Federal Register | 300 | json | GET https://www.federalregister.gov/api/v1/documents.json?conditions[agencies][]=securities-and-exchange-commission&conditions[agencies][]=commodity-futures-trading-commission&conditions[agencies][]=federal-reserve-system&conditions[agencies][]=comptroller-of-the-currency&conditions[agencies][]=treasury-department&conditions[agencies][]=financial-crimes-enforcement-network&conditions[agencies][]=foreign-assets-control-office&conditions[agencies][]=federal-deposit-insurance-corporation&conditions[term]=stablecoin&order=newest&per_page=20 |
| S03 | Federal Register | 300 | json | GET https://www.federalregister.gov/api/v1/documents.json?conditions[agencies][]=securities-and-exchange-commission&conditions[agencies][]=commodity-futures-trading-commission&conditions[agencies][]=federal-reserve-system&conditions[agencies][]=comptroller-of-the-currency&conditions[agencies][]=treasury-department&conditions[agencies][]=financial-crimes-enforcement-network&conditions[agencies][]=foreign-assets-control-office&conditions[agencies][]=federal-deposit-insurance-corporation&conditions[term]=tokenized&order=newest&per_page=20 |
| S04 | CFTC | 120 | rss | GET https://www.cftc.gov/RSS/RSSGP/rssgp.xml |
| S04 | CFTC | 300 | rss | GET https://www.cftc.gov/RSS/RSSENF/rssenf.xml |
| S05 | Federal Reserve | 120 | rss | GET https://www.federalreserve.gov/feeds/press_all.xml |
| S06 | OCC | 300 | rss | GET https://www.occ.gov/rss/occ_news.xml |
| S07 | US Treasury + OFAC | 300 | html | GET https://home.treasury.gov/news/press-releases |
| S07 | US Treasury + OFAC | 300 | rss | GET https://ofac.treasury.gov/rss.xml |
| S08 | DTCC | 300 | dtcc_search | POST https://depositorytrustclearingcorporationproductionbw3fbrqw.org.coveo.com/rest/search/v2 |
| S09 | Binance | 30 | json | GET https://www.binance.com/bapi/composite/v1/public/cms/article/list/query?type=1&catalogId=48&pageNo=1&pageSize=20 |
| S09 | Binance | 30 | json | GET https://www.binance.com/bapi/composite/v1/public/cms/article/list/query?type=1&catalogId=161&pageNo=1&pageSize=20 |
| S09 | Binance | 30 | json | GET https://www.binance.com/bapi/composite/v1/public/cms/article/list/query?type=1&catalogId=49&pageNo=1&pageSize=20 |
| S10 | OKX | 60 | json | GET https://www.okx.com/api/v5/support/announcements?annType=announcements-new-listings |
| S10 | OKX | 60 | json | GET https://www.okx.com/api/v5/support/announcements?annType=announcements-delistings |
| S10 | OKX | 60 | json | GET https://www.okx.com/api/v5/support/announcements?annType=announcements-trading-updates |
| S11 | Bybit | 60 | json | GET https://api.bybit.com/v5/announcements/index?locale=en-US&type=new_crypto&limit=20 |
| S11 | Bybit | 60 | json | GET https://api.bybit.com/v5/announcements/index?locale=en-US&type=delistings&limit=20 |
| S11 | Bybit | 60 | json | GET https://api.bybit.com/v5/announcements/index?locale=en-US&type=latest_bybit_news&limit=20 |
| S12 | Kraken | 120 | rss | GET https://blog.kraken.com/feed |
| S13 | Robinhood | 300 | html | GET https://robinhood.com/newsroom/ |
| S14 | Venue instrument lists | 60 | instruments | GET https://api.binance.com/api/v3/exchangeInfo |
| S14 | Venue instrument lists | 60 | instruments | GET https://fapi.binance.com/fapi/v1/exchangeInfo |
| S14 | Venue instrument lists | 60 | instruments | GET https://api.exchange.coinbase.com/products |
| S14 | Venue instrument lists | 120 | instruments | GET https://api.kraken.com/0/public/AssetPairs |
| S14 | Venue instrument lists | 60 | instruments | GET https://www.okx.com/api/v5/public/instruments?instType=SPOT |
| S14 | Venue instrument lists | 60 | instruments | GET https://www.okx.com/api/v5/public/instruments?instType=SWAP |
| S14 | Venue instrument lists | 60 | instruments | GET https://api.bybit.com/v5/market/instruments-info?category=spot&limit=1000 |
| S14 | Venue instrument lists | 60 | instruments | GET https://api.bybit.com/v5/market/instruments-info?category=linear&limit=1000 |
| S14 | Venue instrument lists | 60 | instruments | POST https://api.hyperliquid.xyz/info |
| S15 | Uniswap | 600 | html | GET https://blog.uniswap.org/ |
| S16 | Ondo Finance | 600 | html | GET https://ondo.finance/blog |
| S17 | LayerZero | 600 | html | GET https://layerzero.network/blog |
| S18 | BlackRock | 600 | html | GET https://www.blackrock.com/corporate/newsroom/media/press-releases |
| S19 | Franklin Templeton | 600 | json | POST https://www.franklintempleton.com/api/articleApi |
| S20 | Circle | 600 | html | GET https://www.circle.com/pressroom |
| S21 | Tether | 300 | rss | GET https://tether.io/feed/ |
| S22 | Paxos | 600 | html | GET https://www.paxos.com/newsroom |
| S23 | Governance forums | 300 | rss | GET https://gov.uniswap.org/latest.rss |
| S23 | Governance forums | 300 | rss | GET https://governance.aave.com/latest.rss |
| S23 | Governance forums | 300 | rss | GET https://gov.ethenafoundation.com/latest.rss |
| S23 | Governance forums | 300 | rss | GET https://forum.cow.fi/latest.rss |
| S23 | Governance forums | 300 | rss | GET https://forum.morpho.org/latest.rss |
| S23 | Governance forums | 600 | rss | GET https://forum.euler.finance/latest.rss |
| S23 | Governance forums | 600 | rss | GET https://gov.1inch.network/latest.rss |
| S23 | Governance forums | 600 | rss | GET https://gov.near.org/latest.rss |
| S24 | Snapshot | 120 | graphql | POST https://hub.snapshot.org/graphql |
| S25 | GitHub | 600 | atom | GET https://github.com/Uniswap/v4-core/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/aave-dao/aave-v3-origin/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/cowprotocol/services/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/hyperliquid-dex/hyperliquid-python-sdk/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/1inch/swap-vm/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/elliottech/lighter-python/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/ava-labs/avalanchego/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/near/nearcore/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/worldcoin/world-chain/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/PlasmaLaboratories/node-templates/releases.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/LayerZero-Labs/LayerZero-v2/commits/main.atom |
| S25 | GitHub | 600 | atom | GET https://github.com/morpho-org/morpho-blue/commits/main.atom |
| S26 | BNY | 600 | html | GET https://www.bny.com/corporate/global/en/about-us/newsroom.html |
| S27 | The Clearing House | 600 | html | GET https://www.theclearinghouse.org/About/Media/press-releases |
| S28 | Anchorage Digital | 600 | html | GET https://www.anchorage.com/insights |
| S29 | X | 120 | x | POST https://api.apify.com/v2/actors/rbf5CQKQgKNVl4SfO/run-sync?build=direct&memory=256&timeout=110 |
| S30 | BBC News | 120 | rss | GET https://feeds.bbci.co.uk/news/business/rss.xml |
| S30 | BBC News | 300 | rss | GET https://feeds.bbci.co.uk/news/technology/rss.xml |
| S31 | Bloomberg | 120 | rss | GET https://feeds.bloomberg.com/markets/news.rss |
| S32 | Reuters | 300 | rss | GET https://news.google.com/rss/search?q=site:reuters.com+crypto+when:1d&hl=en-US&gl=US&ceid=US:en |
| S33 | CoinDesk | 120 | rss | GET https://www.coindesk.com/arc/outboundfeeds/rss/ |
| S34 | The Block | 120 | rss | GET https://www.theblock.co/rss.xml |

## Verified endpoint limit detail

Binance spot/futures weights depend on endpoint and limit; see config/api_limits.yaml and the documented used-weight headers. USD-M fundingRate/fundingInfo have a shared500requests/5minutes cap (Tank≤250), and openInterestHist has a separate1000requests/5minutes cap (Tank≤500).

Bybit official HTTP IP quota is600requests/5seconds, so tank-capture budgets at most300/5seconds. Hyperliquid official aggregate HTTP quota is1200weight/minute, Tank≤600: l2Book/allMids cost2; the ordinary info requests Tank uses cost20; userRole costs60. fundingHistory/recentTrades add weight per20returned items and candleSnapshot per60. Preserve these response-size weights. Etherscan free tier documents3calls/second and100000/day on selected chains; the service half-budget is1.5/second and50000/day; all sandbox sessions share the remaining half. An unsupported free-tier chain remains n/a.

OKX official endpoint limits are per2seconds; tank-capture reserves at most half:

| Endpoint | Documented requests/2s | Service budget/2s | Scope |
|---|---|---|---|
| /api/v5/market/books | 40 | 20 | IP |
| /api/v5/market/trades | 100 | 50 | IP |
| /api/v5/market/history-trades | 20 | 10 | IP |
| /api/v5/market/candles | 40 | 20 | IP |
| /api/v5/market/history-candles | 20 | 10 | IP |
| /api/v5/public/open-interest | 20 | 10 | IP_INSTRUMENT |
| /api/v5/public/funding-rate | 10 | 5 | IP_INSTRUMENT |
| /api/v5/public/funding-rate-history | 10 | 5 | IP_INSTRUMENT |
| /api/v5/public/instruments | 20 | 10 | IP_INSTRUMENT_TYPE |
| /api/v5/market/tickers | 20 | 10 | IP |
| /api/v5/market/ticker | 20 | 10 | IP |
| /api/v5/public/mark-price | 10 | 5 | IP_INSTRUMENT |
| /api/v5/market/mark-price-candles | 20 | 10 | IP |

Official sources: https://www.okx.com/docs-v5/en/ ; https://bybit-exchange.github.io/docs/v5/rate-limit ; https://hyperliquid.gitbook.io/hyperliquid-docs/for-developers/api/rate-limits-and-user-limits ; https://docs.etherscan.io/resources/rate-limits . Verified on17October2026; provider changes require adapter verification, not guessed fallback limits.

Hyperliquid recentTrades has no documented maximum response count. The adapter reserves its documented base, serializes calls and debits actual returned-size weight before releasing the provider slot. It does not claim a mathematically proven precharge bound for an undocumented response size, and does not invent a maximum. OKX index-tickers additionally documents20requests/2seconds perIP (service reserve≤10).
