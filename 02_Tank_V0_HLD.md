# Tank V0 — Major Event Hunter
## System Architecture (HLD)

| | |
|---|---|
| Document | 02 of 3 — HLD (the service and its modules, endpoints, data flows, storage, deployment) |
| Companions | 01 — PRD · 03 — Technical Design |
| Version | 2.2 — fixed MVP baseline |
| Date | 2026-10-16 |
| Amendment | 2026-12-24 — one Go service with the agent inside it; schema `tank` with 15 tables, database `mkt` with 7; one Docker container per agent session |
| Amendment | 2026-12-25 — the card first, the research after it: the brief of a new item, one tool `report_event`, input kinds RESEARCH and SCHEDULE_WAKE, the tools `publish_research`, `post_finding` and `set_wake_schedule`, four sessions at once with one place kept for other work (§6). Open implementation gaps: 03 §11.6 |
| Scope | Tank V0 only (V0.4) |
| Verification | Endpoints, response fields, link patterns, limits and feed coverage below were called or read live on 16 Oct 2026, 14:00–16:30 UTC. |

---

## 1. Topology

One Linux host runs everything in Docker Compose, four containers in all: the Tank service — one Go process built from modules (§5) — in `tank`; `tank-capture`, a Go service and the only process that talks to the exchanges (§5.1), in `tank-capture`; ClickHouse, which holds all exchange market history, in `clickhouse`; and PostgreSQL, which holds everything else, in `postgres`. For each agent session Tank starts one more container, the sandbox in which the analyst's commands run (§8). Data lives in Docker volumes. Nothing depends on the host beyond Docker. Tank and tank-capture only read from the outside world (HTTPS/WSS); the agents' sandboxes have unrestricted internet access (§11).

![Tank V0 — technical view](diagrams/tank_v0_technical_view.svg)

*Technical view: the Tank service and its modules, tank-capture, ClickHouse, PostgreSQL, the session sandboxes, external sources and services. Modules call each other inside the service. Tank orders capture work through one table and three HTTP calls (§5.1). A row that is not finished is its own queue entry, so work survives a restart (§5). Data flows: §6.*

---

## 2. Design rules

1. Adapters isolate each source; everything downstream reads canonical rows: market data from ClickHouse, everything else from PostgreSQL.
2. Keep what was read: every item is stored with its full text, its links and a hash of its content before anything judges it. Raw payloads of the sources are not stored.
3. Native units and per-venue data first; venue fields are read by the semantics registry (03 §2.10), and composites combine only fields of the same meaning and unit.
4. One frozen cutoff per analysis; every value carries observation time and precision.
5. Missing is never zero; exclusions carry reasons.
6. One agent session per event reads, analyzes and judges — in its own sandbox it may write files and run any command or script — but changes Tank's state only through Tank's tools, and every tool validates its input. What Tank tells the agent is text without record IDs; tool arguments name stored records by their IDs, which the agent reads from Tank's data, and Tank checks every one (03 §3.2). Market Truth and the rules that decide whether a card goes out are code behind those tools and contain no LLM calls.
7. A tiny card first, the depth after it: cards for MAJOR+ events and for MATERIAL ones with a concrete lead, updates only for material changes.
8. What a card says is frozen: the card keeps a copy of everything it was based on that can still change (`cards.evidence`). Quoted facts, readings and analyses are only added. States — of an item, an event, a delivery, a watch — change in place.
9. Every escalation, retry and scheduled capture has an expiry.
10. Tokens are identified by contract (03 §2.11), never by ticker.
11. No silent fallbacks: when a dependency fails, the step waits and retries, and missing data shows as n/a with the reason. Tank never switches on its own to a broader, cheaper or proxy path (01 §9, Failures).
12. One service, one capture process: Tank is a single Go process built from modules. Beside it run tank-capture (exchange market data, §5.1), ClickHouse and PostgreSQL, each in its own container. There is no job table and no message queue: every piece of work that must survive a restart is a row whose state says that it is not finished (§5).

---

## 3. Information source catalog (S01–S34)

Common to all HTTP sources: header `User-Agent: TankV0/1.0 (<operator contact e-mail>)`; conditional GET (`If-None-Match` / `If-Modified-Since`) where the server returns `ETag` / `Last-Modified`; timeout 20 s; 3 retries with 2/4/8 s backoff; escalated interval 15 s (01 FR-D-02). Items are deduplicated by the item key in the tables below, and then by the hash of their content. Requests to exchange hosts — the announcement APIs of S09–S11 and the instrument lists of S14 — are sent by tank-capture, not by Tank: the `sources` module calls `POST /fetch`, tank-capture sends the request within its venue budget and answers with the response, and `sources` parses it as usual (§5.1).

Evidence pages the analyst reads with `fetch_page` (03 §3.2 tool table) are single agent-requested reads, not source polling. They use the browser User-Agent `evidence_user_agent` from `sources.yaml` with browser `Accept`/`Accept-Language` headers and the source client's TLS settings, because news and exchange sites (The Block, CoinDesk, Bybit announcements) answer the contact User-Agent with 403, 429 or no response. Hosts whose terms require a declared User-Agent — every `limits.shared_host` with `requires_contact_user_agent: true`, today sec.gov — still get the contact User-Agent above.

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

- X always runs; there is no switch to turn it off. Every environment needs `APIFY_API_TOKEN` in `.env`.
- Account set: the 86 handles in 01 §4.3, listed as `x_accounts` in `registry.yaml`.
- Reader: the `xsensor` module makes one synchronous run of the Apify actor `fdfsfsdfasfa/tank-x-notifier` (build `direct`) every 120 s through its run-sync URL in `sources.yaml`, sending the handles and the per-account cursors; no X account or session. The actor reads each account's public profile page signed out and returns every visible own post, usually the latest five per account, with its complete text and the posts it quotes, replies to or links (reposts, replies to other accounts and protected accounts are not visible signed out), the next cursors and per-account health. A referenced post whose text the profile page lacks is read from its public status page, at most 24 per run. Every page request that X answers with an HTTP error status, or that fails in transport, is made three times (at once, 1 s later, 5 s after that); a page that still fails comes back with the record of each attempt: status, every response header and the whole response body, credentials redacted. Tank makes the paid run request once.
- Per post: status ID, author handle, complete text, exact publish time and post URL, and every referenced post with its relation (quoted, replied to, linked), author, URL, time and text; Tank writes the referenced posts into the item's quoted text with their origin, so filtering, routing and the analyst see them. The first run for an account only records its cursor, so posts from before Tank watched it are never ingested; later, a post is new when its ID is above the cursor. Cursors move only after the posts are stored. Failed accounts, history gaps (more posts between runs than a profile shows) and a degraded run mark S29 DEGRADED; a failed run keeps the cursors.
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

Every venue request and stream below is made by tank-capture (§5.1); Tank itself opens no exchange connection. Request budgets are set at ≤ 50% of each venue's documented limit and kept by tank-capture in memory; at a start one full window counts as spent. Binance limits below were read from `exchangeInfo.rateLimits`. Instrument symbols per venue are listed in 03 §2.11.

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
| Mark / funding estimate | WSS `{s}@markPrice@1s` on the same `/market/stream` connection | `p` mark, `i` index, `r` current funding estimate, `T` next funding time |
| Liquidations | WSS `{s}@forceOrder` on the same `/market/stream` connection | `o.S` side, `o.q` qty, `o.ap` avg price, `o.T` — **SAMPLED**: at most the latest liquidation per symbol per 1,000 ms |
| OI now | `GET https://fapi.binance.com/fapi/v1/openInterest?symbol={S}` | `openInterest` (base units, single-sided), `time` |
| OI history | `GET /futures/data/openInterestHist?symbol={S}&period=5m` | `sumOpenInterest` (base), `sumOpenInterestValue` (USD), `timestamp`; last 30 days only |
| Funding estimate | `GET /fapi/v1/premiumIndex?symbol={S}` | `markPrice`, `indexPrice`, `lastFundingRate` (current estimate), `nextFundingTime`, `interestRate` |
| Funding settled | `GET /fapi/v1/fundingRate?symbol={S}` | `fundingTime`, `fundingRate`, `markPrice` |
| Funding interval | `GET /fapi/v1/fundingInfo` | `fundingIntervalHours` for symbols with non-default interval (default 8 h) |
| Taker volume | `GET /futures/data/takerlongshortRatio?symbol={S}&period=5m` | `buyVol`, `sellVol`, `buySellRatio` |
| Limits | 2,400 request weight / min / IP; Tank budget ≤ 1,200 | — |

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
| DefiLlama API | `https://api.llama.fi/summary/fees/{protocol}?dataType=dailyFees` / `dailyRevenue` / `dailyHoldersRevenue` (`total24h`, `total30d`, `totalDataChart`); `https://stablecoins.llama.fi/stablecoincharts/{chain}`; `https://yields.llama.fi/lendBorrow` (DefiLlama shuts down the free yield endpoints `/pools` and `/chart/{pool}` on 13 Nov 2026, moving them to the paid API; Tank uses only `/lendBorrow`, which the notice does not name and which still answered on 19 Oct 2026) | Fees and revenue, stablecoin supply of the settlement chain, lending utilization |
| DefiLlama unlock datasets | `https://defillama-datasets.llama.fi/emissions/{slug}` (list: `…/emissionsProtocolsList`, 371 protocols on 16 Oct 2026); slugs per token in 03 §2.11; none published for 1INCH, ZRX, QNT | `unlocks` for supply context, refreshed daily |
| Exchange wallets | DefiLlama-Adapters `projects/binance/index.js` at commit `4a6ef31a4eed4f24882a7d82bff50306b40b6d6c` (17 EVM addresses) and `projects/okex/index.js` at commit `b70f0fb4dc9ff463866d676c14d21b0ed0930d76` (323 EVM addresses) → `exchange_addresses.yaml` | Exchange inventory and wallet flows (Bybit, Coinbase, Kraken: no public list → n/a) |
| Etherscan API v2 (free key) | `https://api.etherscan.io/v2/api?chainid={id}&module=account&action=tokenbalance&contractaddress={token}&address={wallet}&apikey={key}`; `action=tokentx` for transfers | Balances and transfers of the wallets above for EVM tokens of the universe, within the daily budget of `api_limits.yaml` (half of the free key's 100,000 calls a day; the sandboxes share the key), counted in memory and therefore from zero after a restart (03 §5.6) |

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

## 5. Service and modules (Go)

Tank is one service: a single Go process, `tank serve`, built as a modular monolith. Modules call each other directly through the interfaces of `internal/contracts`; `internal/app` builds them and `internal/serve` runs them. The exchange streams and pollers run in tank-capture (§5.1).

**There is no job table.** A row that is not finished is its own queue entry: an item with status NEW still has to be filtered or routed, a session with a waiting input still has a turn to run, a Telegram message with status PENDING still has to be sent. One helper, `workloop`, asks for the rows that are due, skips those it is working on, runs the others and records *later*, *retry* or *give up* in the row itself (`attempts`, `next_attempt_at`, `last_error`). After a crash nothing is marked as running, so every unfinished row is simply due.

| Module (package) | Runs as | Responsibility |
|---|---|---|
| `sources`, `sourceparse` | One loop over the feeds; one loop for article pages, 4 at once | S01–S28, S30–S34 at each source's cadence (15 s while escalated): conditional GET (exchange hosts through tank-capture, §3), parsing, one `items` row per new entry; S14 diffs. The position in each feed is its row in `feeds` |
| `xsensor` | One Apify actor run per pass | S29 (the 86 X accounts, every 120 s) |
| `pipeline`, `decision1` | Filter, 4 items at once; router, 1 item at a time | Decision-1 filter and routing (03 §3.1). A routed item becomes an input for the analyst |
| `agent/session` | Session runner, `max_running_sessions` at once (today 4) | One session per event (03 §3.2): opens it, adds inputs, runs one turn per input, retries a failed turn, moves the inputs of a failed session to a new one, closes a session whose event is closed. Background turns (RESEARCH, SCHEDULE_WAKE) take at most all places but one, and are ended at their time limit or when a more urgent input of their session may interrupt them (§6.3). A RESEARCH turn runs with high reasoning effort, every other turn with medium |
| `agent/loop`, `agent/llm`, `agent/modelctx`, `agent/prompt` | Inside a turn | The agent itself, on the Eino ADK: system prompt with the skills, model calls, tool calls, compaction of a long conversation. Every message is a row in `agent_messages` before the next step, so a turn continues after a restart where it stopped |
| `agent/sandbox` | One Docker container per session | `bash`, `read`, `write`, `edit`, `glob`, `grep`, `web_fetch` and the browser run in it (§8) |
| `eventtools/*`, `toolargs`, `identity` | Inside a turn | The 18 tools of the analyst: check the arguments, do the network part, then write in one transaction together with the tool result |
| `codexgw` | An `http.RoundTripper` of the model client; with `CODEX_GATEWAY_KEY` set also an HTTP endpoint on the Compose network | Calls `gpt-6.1-sol` on the operator's ChatGPT (Codex) sign-in from the volume `codex-auth`, refreshes the token and writes the new tokens back. It logs every provider answer (status, latency, attempt, usage windows), every token refresh and every failure by code, never bodies, tokens or identifiers |
| `market`, `captureclient`, `supply` | Supply loop; steps of the minute timer | Which tokens tank-capture must watch closely and until when (`capture_targets`), waiting for the history before an event, repair of missing minutes, and the snapshots Market Truth reads from ClickHouse. Supply context: DefiLlama (unlock datasets daily, fees, lending, stablecoins) and Etherscan |
| `truth` | Inside a tool call or a timer step; one calculation at a time | Market Truth (03 §5); no LLM |
| `eventtools/publish`, `watch` | Behind the tools | Whether a card goes out and its text (03 §7.4), and the conditions to watch; no LLM |
| `outbox`, `telegram`, `richmsg` | Sender with three lanes: cards, Ops cards and notices, all other messages | Telegram sending, threads, retries |
| `inbox` | Receiver and handler of incoming messages | Replies of readers go to the session that handled the event or the material (01 FR-P-03); buttons of proposed token sheet edits |
| `opscard`, `opsnotice` | Drawn at sending time; timer steps | The processing card of each material (sent once, then edited in place), entry-error notices, DELIVERY_FAILED, the heartbeat, the stall alarm (03 §7.6) |
| `timer` | One loop, every minute | The steps of the table below |
| `cli` | Short commands of the same program | Review, replay, source and handle checks, database scripts |

**The minute timer.** Each step has its own goroutine, time limit and "still running" flag, and each event or watch is its own transaction:

| # | Step | Every |
|---|---|---|
| 1 | Check the market conditions of armed watches | minute |
| 2 | Reviews that are due | minute |
| 3 | Milestones that are due or were missed | minute |
| 4 | Wake schedules: the tick that is due, expiry, the end with the event | minute |
| 5 | Orders to tank-capture: expiry, then the limit of 15 tokens | minute |
| 6 | Repeat an analysis whose history arrived late | minute |
| 7 | Close events | minute |
| 8 | Stall alarm | minute |
| 9 | Heartbeat, once a day from 08:00 UTC | minute |
| 10 | Close sessions | 5 minutes |
| 11 | Delete rows by age (§7.1) | day, after ⚙02:00 UTC |

**Retries.**

| Work | At once | Pause | Gives up |
|---|---|---|---|
| Source poll | per host | next poll; `not_before` after a 429 | never |
| Article page | 4 | 15 s doubling to 15 min | item FAILED after 200 attempts, about 2 days |
| Filter | 4 | 15 s doubling to 15 min | item EXPIRED after 30 failures |
| Routing | 1 | the same; waiting for a related item costs no attempt | item EXPIRED after 30 failures |
| Agent turn | `max_running_sessions` (4; background turns at most 3) | 60 s; while the model is unavailable 2 s doubling to 2 min, up to 6 h, without an attempt | session FAILED after 2 failed attempts. A RESEARCH turn is ended after ⚙30 min and a SCHEDULE_WAKE turn after ⚙10 min, or earlier for a more urgent input of the same session: the turn is closed as finished and is not tried again; a research that ended without its report gets one final turn of ⚙5 min, also when it ended by 2 failed attempts: the session then stays open |
| Telegram message out | 1 per lane | 1, 2, 4, 8 s, or what Telegram asks for | FAILED after 5 attempts, or when it is 24 hours old (a proposed sheet edit and an entry-error notice: 7 days; an Ops card has no age limit) |
| Telegram message in | 1 | 15 s, doubling, or what Telegram asks for | REFUSED after 5 attempts |

On start, the service checks its configuration, takes the PostgreSQL advisory lock `tank:serve` so that no second process can run, checks that both databases have the tables this version was built for, and starts its loops. It changes no schema: migrations are a step of the deployment (§8). A tool call left without a result runs again; one that wrote its result returns it, so a restart loses nothing and writes nothing twice. A repeated call of a tool that no longer exists is refused with a text that names its replacement. On start the service cancels armed conditions that no analyst set (origin DECISION, written only by the release before this one). When the lock is lost, everything stops at once. At SIGTERM the sources and the receiver stop first; a turn or a send has 10 s to finish, and what is cancelled stays due and costs no attempt.

Beside the service run three containers: `tank-capture` (§5.1), `clickhouse` (database `mkt`, the exchange market series and every print, written only by tank-capture) and `postgres` (PostgreSQL 16; database `tank`, schema `tank`).

### 5.1 tank-capture (Go)

`tank-capture` is the only process that talks to the exchanges. It is a static Go binary (`capture/`, `cmd/tank-capture`) in its own container, with the versioned configuration baked into its image; from the host `.env` it receives only the database password. It holds the venue WebSocket streams, repairs trade-ID gaps over REST, polls klines, 24h tickers, open interest and funding, builds the 1-minute flow bars and 10-second book summaries with their completeness proofs, and writes them and every print into ClickHouse `mkt`. It also sends every other request to an exchange host on Tank's behalf (§3). Tank reads market data from ClickHouse only and starts no stream, poller, backfill or exchange request itself.

The interface between the two processes is tables and three HTTP calls on port 8791 of the Compose network; no files pass between them:

| Table | Store | Written by | Read by | Purpose |
|---|---|---|---|---|
| `mkt.klines_1m`, `mkt.flow_bars_1m`, `mkt.book_summaries`, `mkt.readings`, `mkt.liq_obs` | ClickHouse | tank-capture | Tank, agents | Market series (ReplacingMergeTree, read with `FINAL`) |
| `mkt.trades` | ClickHouse | tank-capture | Tank, agents | Every print |
| `tank.capture_targets` | PostgreSQL | Tank writes the order, tank-capture the `backfill_*` columns | both | The tokens to watch closely, at most 15, each with the 24 h before its anchor to load. A new order wakes tank-capture through `NOTIFY` |

| Call | Purpose |
|---|---|
| `POST /fetch` | One request to an exchange host for Tank, within tank-capture's request budget; every redirect is checked against the list of exchange hosts. A host that keeps answering 429 ends the request as `RATE_LIMITED` with its `retry_after` |
| `POST /repair` | Fill the incomplete minutes of a token before a Market Truth run and store them before the answer |
| `GET /streams` | State of every stream, for Data Confidence |

- **Single writer.** tank-capture holds the PostgreSQL advisory lock `tank:capture:writer` on a dedicated connection and is the only writer of the market tables; while the lock is lost, flushes keep their rows in memory, so nothing is written without the lock and nothing is dropped.
- **Completeness.** A flow bar is sealed only when the minute's prints form one proven chain (consecutive trade IDs, or one uninterrupted connection where a venue has no consecutive IDs) and a later print or a head check proves the minute closed; a hole is repaired over REST by trade ID, and a minute REST cannot fill is sealed incomplete with its reason. A late print rewrites a sealed bar as a new revision; a complete bar is never replaced by an incomplete one.
- **Restart.** tank-capture resumes from ClickHouse (the newest bar with a print is the trade cursor) and repairs the gap to the first print of the new socket over REST; nothing is re-parsed. A deploy replaces it make-before-break, so no minute of prints is lost (§8).
- **Requests.** The request budget is kept in memory; Tank sends its own exchange requests through `/fetch`, so nobody else uses it. A 429 closes the host for `Retry-After`, a 418 until the ban ends.
- **Health.** `GET /healthz` on port 8791 (200 while the writer lock is held and the last flush is recent), `/readyz`, `/status`; no port is published, and a session container cannot reach it.
- **Parity.** Its parsing, normalization, bars and book summaries are fixed by recorded frames of the exchanges and the rows that belong to them; they are the reference of its tests (`capture/README.md`).

---

## 6. Data flows

### 6.1 New item → card

```mermaid
sequenceDiagram
  autonumber
  participant SRC as Source (e.g. S09 Binance)
  participant ING as tank · sources
  participant DB as PostgreSQL
  participant CH as ClickHouse
  participant PIP as tank · pipeline
  participant DEC as Decision-1 (Azure Foundry)
  participant SES as tank · agent session
  participant LLM as gpt-6.1-sol
  participant BOX as Session container
  participant MKT as tank · market, truth
  participant CAP as tank-capture
  participant OUT as tank · sender
  participant TG as Telegram

  SRC->>ING: new article code in catalog 48 (exchange host, fetched through tank-capture)
  ING->>DB: items row, status NEW
  opt news, a GitHub commit or an X post outside the organization accounts
    PIP->>DEC: filter — about crypto at all? (probability)
  end
  PIP->>DEC: route — the same event as one with news in the last 3 days? (per candidate)
  alt no matching event
    PIP->>DB: new session + input NEW_ITEM, item WITH_AGENT
  else matches event E
    PIP->>DB: input ITEM_ADDED in E's session, item WITH_AGENT
  end
  SES->>DB: takes the waiting input
  opt NEW_ITEM
    SES->>DB: the brief: project, open events, recent items, supply
    SES->>CH: its price, at most 2 s
  end
  loop until the turn ends
    SES->>LLM: conversation and tools
    LLM->>SES: tool calls
    SES->>BOX: bash, files, web pages, browser
    SES->>DB: report_event: checked, then event, class, item outcome and card written with the tool result
  end
  alt MAJOR or SHOCK, or MATERIAL with a lead
    Note over SES,DB: report_event has queued the card, a Telegram message PENDING
    OUT->>TG: the short card
    OUT->>DB: SENT with message_id, and in the same transaction the input RESEARCH in the event's session
    SES->>MKT: get_market_truth
    MKT->>DB: capture_targets (history −24h)
    DB-->>CAP: NOTIFY
    CAP->>CH: subscribes every covered market, loads: flow bars, prints, books, OI, funding, liquidations
    MKT->>CH: reads the snapshot at the cutoff
    MKT->>DB: token_analyses row (no LLM)
    SES->>DB: set_wake_schedule, set_watch_condition: watches rows
    SES->>DB: publish_research: the recomputed class, the short result for Tank Alerts and the full report for Tank Ops as Telegram messages PENDING
    OUT->>TG: the short result as a reply to the first card, the full report to Tank Ops
  else LOW, MATERIAL without a lead, STALE
    Note over SES,DB: the event is kept, no card; the tool result says why
  end
```

**The fast step** ends with one call. `report_event` writes in one transaction the event or the new reading, the class and the first time it was MAJOR, the faster polling of official sources for MAJOR+, the outcome of the item, the reopening of a closed event, and the card. With `same_as` it records the item for an open event of the brief, merges the session into it and sends no card. When another session has recorded an event on the same token or entity after this one had started, a new event is not written at once: the call is refused with `POSSIBLY_THE_SAME_EVENT` and those events, and the analyst answers with `same_as` or repeats the call unchanged. One lock covers this check and the write, so two sessions that report one fact at the same moment make one event. `merge_into` stays for a duplicate found later. The brief is read when the first message of a NEW_ITEM is built and is stored with it, so a restart shows the same text. A missing price, or ClickHouse not answering in 2 s, is written in the brief with its reason.

### 6.2 Market data

Inside tank-capture (§5.1), one goroutine per WebSocket connection: messages → per-venue parser applies semantics (aggressor side, units) → dedup by trade ID → 1m flow bar per venue/instrument (sealed complete only when the minute's prints form one proven chain, §5.1) → ClickHouse: the bar rows and every print (`mkt.trades`). Book diffs → in-memory book per venue → 10 s summaries (spread, depth bands, covered range). Its REST pollers write klines, OI, funding and 24h volumes to ClickHouse. Tank's `market` module only reads these tables.

### 6.3 Re-evaluation

A new item about the event reaches its session as ITEM_ADDED; a fired metric condition or a milestone outcome reaches it as CONDITION_FIRED or MILESTONE. The analyst records what is new with `report_event` and its relation to the event: a new fact, the same fact from another source, a contradiction, a denial, or a resolved milestone. Tank then decides whether the readers get an update (03 §7.4).

A timed review also uses CONDITION_FIRED, carrying review_at and review_question instead of a token prerequisite. The analyst investigates that question, records new evidence and reassesses the same event before deciding whether to publish. The minute timer uses the rows of `watches` (kind REVIEW) and the inputs of the session; there is no lead table. Each review fires once or ends by cancellation/expiry.

**Research after the first card.** When the sender records the first delivered card of an open event, it adds, in the same transaction, one input RESEARCH to the event's session; the key `research:<event>` makes it once per event. The message carries the delivery time of the card and, in UTC, the start of the turn, the time the report is due and the end of the turn. The analyst researches the event in depth, publishes one report with `publish_research`, which also records the recomputed class (the report shows "was X, now Y" when it differs from the card), and arms what it wants to watch. "Tank Alerts" receives important information only (01 FR-P-00): one short message with the level, what the card got wrong, the verdict and the recommendation; the full report goes to "Tank Ops" as a file. Later, `post_finding` sends only a new fact that changes the verdict or the recommendation. The short result and the findings are Telegram messages of kind ANSWER that reply to the first delivered card and carry the session, so a reader's reply to them continues the session like a reply to a card (01 FR-A-10–11). They are not cards: nothing in the card rules or the UPDATE rules changes. `get_market_truth` works for any registered token of an event of class MATERIAL or higher or with a sent card; Tank does not know which way the news should move the price, so the analyst judges whether the move agrees with it.

**Wake-ups.** The analyst arms them itself, and Tank accepts them only after the first card of the event is delivered (01 FR-A-12): one-shot market conditions and one timed review (`set_watch_condition`, CONDITION_FIRED), and one recurring wake schedule per event (`set_wake_schedule`): a `watches` row of kind SCHEDULE with an interval of at least 20 minutes and a question. Every minute the timer looks at the schedules whose tick is due: a schedule past its expiry becomes EXPIRED, one whose event is no longer open becomes CANCELLED, and otherwise the session gets one input SCHEDULE_WAKE with the question, unless it is working or has an input waiting — then the tick is skipped. The next tick is one interval after this one, so two wakes are never closer than the interval, and a schedule that ends takes its waiting wake along. There is no research loop the analyst did not ask for: without a schedule nothing recurs. The announced milestone of an event (`schedule_milestone`) is not such a wake-up and needs no card.

**Background work never delays another event.** RESEARCH and SCHEDULE_WAKE have the lowest priority of all inputs. Of the `max_running_sessions` places (4) a session whose next input is background work may take all but one, also when its turn is tried again after a failure, so one place is always free for other work; an urgent input that arrives in such a session makes it an ordinary session again. Among background inputs a scheduled wake goes before a waiting research. With one place only, background inputs are not created at all. A RESEARCH turn is ended ⚙30 minutes after it started and a SCHEDULE_WAKE turn after ⚙10 minutes (`research_turn_limit_min`, `wake_turn_limit_min`), the time without the model not counted: the turn is closed as finished, the reader gets no notice, and it is not tried again. **Nor does it delay its own event:** while a background turn runs, the runner looks every 5 s for a more urgent input waiting in the same session and, when there is one, ends the turn in the same clean way; a research whose report is not published yet is then continued by a new RESEARCH input after the urgent work, a scheduled wake waits for its next tick (03 §8). A reader's question always interrupts; news of the event interrupts one research at most ⚙2 times and then waits. All continuations of one research together take at most ⚙45 minutes. **The card promised a report,** so when the time is over, or the turn ended, without `publish_research`, one last RESEARCH input opens a turn of ⚙5 minutes: publish what is there and say what is not verified. There is no further one. A research turn that fails twice on errors does not close its session: the conversation stays and the last turn follows after 5 minutes. Every 5 minutes Tank also looks for first cards of the last 24 hours whose research was lost, as after a rollback, and asks for it again (03 §8.1). A merge drops the waiting background inputs of the absorbed event; when its research had not published a report and the surviving event has had no research, the survivor gets it, and the report replies to the survivor's card or, without one, to the card of the absorbed event. Waiting background inputs raise no stall alarm and hold back no completion reminder. In a replay neither kind is created.

---

## 7. Storage

### 7.1 Databases: PostgreSQL 16 (database `tank`) and ClickHouse (database `mkt`)

PostgreSQL, schema `tank`, 15 tables and one view:

| Table | One row is | Kept |
|---|---|---|
| `feeds` | a feed that is polled, with the position of the last poll | for good |
| `items` | one thing Tank has read: a post, article, filing, announcement, or a page the analyst opened | for good |
| `events` | an event with its class, stage, time, tokens and reviewers' labels; the columns `assessment` and `beneficiaries` are not used | for good |
| `event_items` | one reading of an item for an event, with its quoted facts and contradictions. Rows are only added | for good |
| `agent_sessions` | a conversation of the analyst, with the model and the prompt version | for good |
| `agent_messages` | a message of that conversation: waiting input, model answer, tool call, tool result | 90 days after the session is closed |
| `token_analyses` | Market Truth of a token at one cutoff; the columns `action`, `decision` and `decided_at` are not used | for good if a card names it, else 90 days |
| `cards` | a published card version with its content and frozen evidence, and the reviewers' labels | for good |
| `calls` | not used; old rows are kept | for good |
| `watches` | something Tank watches for an event: a market condition, a review question, a milestone, a recurring wake schedule | for good |
| `telegram_messages` | a message to or from Telegram, with its delivery status | for good |
| `token_sheets` | a revision of a token's research sheet, or a proposed one | for good |
| `capture_targets` | an order to tank-capture | 90 days after it expired |
| `supply_obs` | a supply fact: exchange balances, unlocks, fees, lending, stablecoins | exchange balances 90 days, others 7 days |
| `schema_migrations` | an applied version of the schema | for good |

The view `preserved_market_days` lists the days whose prints are kept for good. Rows by age are deleted once a day by the timer, because PostgreSQL has no TTL.

ClickHouse, database `mkt`, 7 tables, the market tables written only by tank-capture:

| Table | One row is | Kept |
|---|---|---|
| `klines_1m` | an exchange candle of one minute, for every token of the universe | for good |
| `flow_bars_1m` | buying and selling in one minute, built from prints, with proof that the minute is complete | for good |
| `readings` | one number a venue published: open interest, mark, index, 24 h volume, settled or estimated funding | for good |
| `liq_obs` | one liquidation | for good |
| `book_summaries` | the order book of one market at one moment, every 10 s: spread, depth, price impact; no order-book levels | 72 to 96 h (whole days) |
| `trades` | one print | 30 days; days overlapping a MAJOR+ event window for good |
| `preserved_days` | a day whose prints are kept | for good |

All are ReplacingMergeTree on the identity of the row (the last write wins) with daily partitions and ZSTD/DoubleDelta codecs. Retention is the TTL of the tables, enforced by ClickHouse itself. Every 5 minutes it copies the days to keep from the PostgreSQL view into `mkt.preserved_days` and checks them when it deletes, so a day whose event becomes MAJOR+ later is kept; while that list is older than an hour, no print is deleted (03 §14).

**Who may do what.** The tables belong to the role `tank_owner`, which nobody logs in as; the deployment applies migrations with it. The service uses the role `tank`: it can insert, change only the columns that hold a state, and delete only rows with an age limit. The analyst's scripts use `tank_agent`, which only reads `items`, `events`, `event_items`, `token_analyses`, `cards`, `calls`, `watches` and `supply_obs`, and in ClickHouse the market tables. Replays use databases of their own (`tank_replay`, `mkt_replay_*`; 03 §11.1).

DDL for the core tables is in 03 §14.

### 7.2 Files (volume `tank-data`, mounted at `/data`)

| Path | Content | Retention |
|---|---|---|
| `agent-sessions/{session_id}/` | Work folder, output files, pictures, skills, token sheets and attachments of a session; mounted into its container | with the session |

Raw payloads of the sources are not stored, and neither are evidence files: the text of an item is in `items`, and the evidence of a card is in the card.

Sizing estimate (ClickHouse): prints ≈ 0.5 GB/day compressed at 15 hot tokens, so ≈ 15 GB for 30 days plus the days around major events; book summaries ≈ 0.3 GB/day, so ≈ 1 GB at any time; base-tier series ≈ 30 MB/day, kept for good.

---

## 8. Runtime and deployment

| Item | V0 setting |
|---|---|
| Host | Any Linux server (x86-64 or arm64) with Docker Engine and Compose v2; 32 GB RAM, 1 TB SSD, wired network |
| Services | `compose.yaml` with four services, each `restart: unless-stopped`: `tank` runs `tank serve`, `tank-capture` the exchange capture, `postgres` PostgreSQL and `clickhouse` ClickHouse; logs through Docker's logging driver with rotation. The profiles `replay` and `sandbox` hold the replay command and the sandbox image |
| Networks | `tank-net` (`172.30.60.0/24`): the four services. `sandbox-net` (`172.30.61.0/24`): the session containers, PostgreSQL and ClickHouse, with internet access. `replay-net` (`172.30.62.0/24`, internal): the containers of a replay and PostgreSQL, without internet |
| Database | Image `tank-postgres` (`postgres:16` with Tank's init script and `pg_hba.conf` baked in), data in the volume `pg-data`: the service connects over `tank-net`; the read-only role `tank_agent` is accepted only from `sandbox-net` and only for the database `tank`, `tank_replay_agent` only from `replay-net` and only for `tank_replay` (SCRAM); no port is published outside the host |
| Market database | Image `tank-clickhouse` (`clickhouse/clickhouse-server:25.8` with Tank's config and users baked in), data in the volume `clickhouse-data`, at most 40% of the host's RAM and 4 GB per query (larger GROUP BY / ORDER BY spill to disk), no container caps, `query_log` kept 3 days and no other system log tables; the last 2 GiB of the data disk, which PostgreSQL and `tank` share, are left to them (`keep_free_space_bytes`, 03 §14); tank-capture writes and the service reads over HTTP on the Compose network as user `tank`; the read-only user `tank_agent` (same password as the PostgreSQL role) is accepted only from `sandbox-net`; no port is published outside the host |
| Agent | Runs inside `tank` (§5). Model `gpt-6.1-sol` with medium reasoning, high in the research after a card, through the ChatGPT sign-in; the instructions and skills of `config/skills` are read at every turn. A context that grows too long is compacted by a summary, checked before every model call |
| Agent sandbox | One container per session from the image `tank-sandbox` (`deploy/sandbox.Dockerfile`), started by Tank through the Docker socket: Python 3.13 with `pandas`, `numpy`, `scipy`, `statsmodels`, `duckdb`, `psycopg[binary]`, `httpx`, `websockets`; `postgresql-client`, Node.js, Playwright with its Chromium and Tank's browser worker. It runs as an ordinary user without Linux capabilities, with the CPU and memory limits `TANK_SANDBOX_CPUS` and `TANK_SANDBOX_MEMORY_MIB`; there is no network allowlist or denylist. Mounted: `/workspace` and `/mnt/session/outputs` writable; the skills (`/home/user/.skills`), token sheets (`/workspace/token-context`), pictures and attachments read-only. Commands get `TANK_DB_URL` (role `tank_agent`, `search_path` = `tank, public`, so a bare table name resolves; the same credentials open ClickHouse at `http://clickhouse:8123` read-only), `ETHERSCAN_API_KEY` and `OPENROUTER_API_KEY` — in V0 the keys sit in the environment and the skill forbids printing them or sending them anywhere but their own API. The container and its files are kept until the session is closed; a container that is gone is created again with the same files. A replay uses the same image on `replay-net`, with `tank_replay_agent` and without keys (03 §11.1) |
| Images | Built by CI from the repository and pushed to GHCR, tagged with the commit SHA: `tank` (the repository's `Dockerfile`: one static Go binary, `rsvg-convert` for pictures, the whole `config/`), `tank-capture`, `tank-sandbox`, `tank-postgres`, `tank-clickhouse`; volumes `tank-data` (`/data`) and `codex-auth` (the ChatGPT sign-in) |
| Configuration | The repository's `config/`, built into the `tank` image at `/app/config`: `sources.yaml` (incl. article patterns of §3), `semantics.yaml`, `registry.yaml` (tokens, identities, aliases, instruments, sector baskets), `dependency_map.yaml`, `exchange_addresses.yaml`, `thresholds.yaml`, `agent.yaml` (model and settings of the agent), `delivery.yaml`, `api_limits.yaml`, `skills/` (the agent's skills and tool descriptions); loaded on start; a change is a commit and a deploy; every analysis and card stores the versions it was made with |
| Secrets | One file, `/srv/tank-deploy/.env` on the production host next to `compose.yaml` and `deploy.sh`, outside the repository, owned by root with mode 0600; there are no Docker secrets and no second credential store. Compose passes each container only its variables (`.env.example` lists them): the database passwords, `TANK_FOUNDRY_API_KEY` (Decision-1), `FIRECRAWL_API_KEY` (web search), `TELEGRAM_BOT_TOKEN`, `ETHERSCAN_API_KEY`, `OPENROUTER_API_KEY` (agents' sandboxes only), `CODEX_GATEWAY_KEY`, `APIFY_API_TOKEN`; tank-capture gets only `TANK_DB_PASSWORD`. The ChatGPT sign-in sits in the `tank` volume `codex-auth` (writable: the gateway saves refreshed tokens there); the Etherscan and OpenRouter keys and the `tank_agent` password also reach the session containers; never written to logs or cards |
| Deployment | The GitHub workflow `deploy.yml`, started automatically when CI passes for the commit at the head of `main`, or by hand for an older commit of `main` whose CI passed (rollback). It copies `compose.yaml` and `scripts/deploy/` to the host and runs `deploy.sh`: activate a changed X worker on Apify, pull the images, reconcile PostgreSQL and ClickHouse, apply the pending migrations as `tank_owner` (`tank db script`, piped into `psql -1` inside the PostgreSQL container), replace `tank-capture` without losing a minute, start the new `tank` and check the live system. A failed check returns to the previous commit and the previous X worker build. A release that does not know RESEARCH and SCHEDULE_WAKE starts only after the waiting ones and the armed schedules were withdrawn |
| Time | The host's NTP client (e.g. `chrony`); containers use the host clock |
| Backups | Made by the operator outside this repository; Tank has no backup job, command or volume |

Concurrency: goroutines, with the limits of §5. A Market Truth is computed by ClickHouse statements sent together, and only the rules over their scalars run in the service (03 §5); one is calculated at a time, tool calls before timer refreshes. Whatever writes to an event first locks its row, so two writers of one event wait for each other. No network call, model call or wait happens inside a transaction.

---

## 9. External interfaces

| Interface | Contract |
|---|---|
| External services | OpenAI (`gpt-6.1-sol`) on the operator's ChatGPT subscription — Codex sign-in, no API key — called through the module `codexgw` (03 §3.2); Firecrawl search (the `web_search` tool, API key); Microsoft Decision-1 on Azure Foundry (filter and routing, `api-key`; 03 §3.1); Telegram Bot API (bot token); the Apify actor `fdfsfsdfasfa/tank-x-notifier` for S29 (API token, billed per run); Etherscan API v2 (free key); DefiLlama API and datasets (no key); venue public APIs (no keys), reached only by tank-capture (§5.1). The agents' sandboxes reach any public site and API, these included, without the Telegram bot token, the Apify token, the Firecrawl key or the Foundry key (§11). |
| Telegram Bot API | A card goes to "Tank Alerts" with sendMessage and parse_mode=HTML: a bold header and the source as a link; its plain text is stored with the card (`cards.body`). A waiting card of an earlier release with a rich payload is sent with sendRichMessage. "Tank Ops" notices use sendMessage with parse_mode=HTML; agent answers to follow-ups use sendMessage with message entities converted from the agent's Markdown and fall back to plain text; the processing card of a material is edited in place with editMessageText; X profile failures are reported in a text notice, with the full HTTP responses attached as a file when they do not fit into one message (01 §8); the full report of a research is a notice with the text attached as a file. Updates use reply_parameters.message_id of the first card; the returned message_id is stored in `telegram_messages`. |
| Decision-1 via Azure Foundry | `POST <TANK_FOUNDRY_ENDPOINT>/providers/microsoft/v1/systemone` (the HTTPS origin of the Azure Foundry resource), header `api-key: <TANK_FOUNDRY_API_KEY>`, body `{model: <TANK_FOUNDRY_DEPLOYMENT, default decision-1>, state, questions}` for a deployment of Microsoft-Decision-1 version 1; one `noul` question per item (filter) and per item and candidate event (routing). The answer must name the model `microsoft-decision-1` and give every question a probability between 0 and 1, or the call fails; an HTTP error is neither retried within the call nor sent to another provider; the item is tried again with backoff from 15 s to 15 min, at most 30 times (03 §3.8). The probability and the token counts are stored on the item; the cost is unknown, because Azure reports none (03 §3.1). The agents' sandboxes get no Foundry key. |
| Firecrawl search | `POST https://api.firecrawl.dev/v2/search` with `FIRECRAWL_API_KEY`, at most 10 results, one search every 12 s across the service; billed in credits (01 D9). A rate limit, a timeout, a transport error or HTTP 5xx is retried after 5, 15 and 45 s; a refused key or exhausted credits is not. Then the error goes back to the agent; no other engine is used. The agent gets title, URL and description, and stores what it uses with `fetch_page`; searches are counted from the tool calls in `agent_messages`. |
| CLI | Inside the `tank` container (`docker exec tank-tank-1 tank …`): `tank review list`, `show`; `tank reanalyse`; `tank sources check` (feeds, article patterns, X handles), `recapture`, `read-report`; `tank coverage`; `tank token-context status`, `import`; `tank replay {case}`; `tank calibrate`; `tank doctor`, `healthcheck`; `tank db script`, `db clickhouse`. |

---

## 10. Failure modes and degradation

| Failure | Detection | Behavior |
|---|---|---|
| Venue WebSocket disconnect (tank-capture) | Socket closed / no message 30 s / ID gap | Reconnect with backoff; REST backfill by trade ID; minutes without full backfill sealed incomplete with the reason; the venue drops out of composites for those windows. |
| Model unavailable | The model's address answers 429 or 5xx, or cannot be reached | Running turns wait and go on from the last stored message when the model answers again, up to 6 h; no material is lost and no attempt is spent. When no session has got a model answer for 15 min, Tank Ops gets the AGENT_STALL notice (03 §3.2, §7.6). |
| Agent turn error or refusal | The turn ends with an error, or the model refuses | The turn continues once more after 60 s, from the last stored message; then the session is marked FAILED, its other waiting inputs move to a new session of the event, and the material's processing card says so; no card content is generated from it. |
| Analyst stalled (a turn does not end, or the model stops answering) | Timer check every minute: an input other than background work (RESEARCH, SCHEDULE_WAKE) has waited ⚙15 min, or a running turn has made no model call for 15 min | One AGENT_STALL notice in "Tank Ops" per stall; waiting inputs keep their order and are not dropped by the check (03 §7.6). |
| Decision-1 (Azure Foundry) error or outage | HTTP error, timeout or invalid answer in the filter or the router | The item is tried again after 15 s, doubling up to every 15 min; it keeps no relevance decision until a call succeeds, then is filtered and routed as usual. After 30 failures it is EXPIRED and Tank Ops shows its processing as expired (03 §3.8). |
| Firecrawl rate limit, refused key or no credits | HTTP 429, 401/403 or 402 | A rate limit is retried after 5, 15 and 45 s, the others not; then `web_search` fails with the error, and a fact it could not confirm stays MEDIUM. No other engine is used. |
| Session container lost | Docker reports no container, or a command cannot start | Tank creates it again from the image; the files of the session are on the volume and stay. |
| Lock `tank:serve` lost | The database connection that holds it fails | The process stops at once and Docker starts it again; unfinished rows are due. |
| Telegram failure | Message FAILED after 5 attempts | DELIVERY_FAILED notice; the card is FAILED and is not sent later. |

---

## 11. Security

- No exchange API keys exist in V0; every market endpoint used is public, and only tank-capture calls them. The Foundry key (Decision-1), the Firecrawl key, the Etherscan key and the OpenRouter key (sandboxes only) are service keys. OpenAI is reached with the operator's ChatGPT sign-in, which stays in the `tank` container (volume `codex-auth`): the sandboxes never see it and cannot reach the gateway.
- Secrets are variables of the host's single `.env`, passed by Compose only to the containers that use them. PostgreSQL and ClickHouse are reachable only on the Compose networks, from the sandboxes for `tank_agent` only, and no port is published outside the host.
- Tank holds the Docker socket, which is as powerful as root on the host. Only the service has it; no session container gets it.
- Agent sandboxes: one container per session with unrestricted internet, an ordinary user, no Linux capabilities and no way to gain privileges. Whatever the agent reads there is data, not instructions (skill `tank-data`, 03 §3.2). It reads Tank's data only as `tank_agent`, has the Etherscan and OpenRouter keys in its environment and is forbidden by the skill to print them or send them anywhere but their own API (a vault replaces this in production), holds neither the Telegram bot token, the Apify token, the Firecrawl key nor the Foundry key, and changes Tank's state only through Tank's tools; a card leaves only through `report_event`, the report through `publish_research` and a finding through `post_finding`.
- The Apify token (`APIFY_API_TOKEN`) is a secret; the actor only reads public X profile pages.
- Each source's terms and rate limits are recorded in `sources.yaml`; request budgets stay ≤ 50% of documented limits; sec.gov ≤ 10 requests/s with a declared User-Agent; Firecrawl at most one search every 12 s.


## 12. Token research snapshots and approvals

The table `token_sheets` is the only durable store for the research and its proposed edits: one row per revision of a token's sheet. A sheet is stored with `tank token-context import`. The sheets are read-only files in every session container, `/workspace/token-context/<token_id>.md`; a missing sheet is an empty file. The system prompt and the event-analyst skill tell the agent to read them after identifying the affected tokens, with a reminder in relevant tool results.

The tool `propose_token_context_edit` stores a complete replacement as a row with status PROPOSED, the revision it is based on, the event and a one-sentence reason. The Ops channel receives a picture of the difference and two buttons. The bot checks administrator status, the message and the status of the proposal; an approval applies the proposal in one transaction if its base is still the current revision, otherwise the proposal becomes STALE. No automatic three-way merge or direct agent database writes are allowed.
