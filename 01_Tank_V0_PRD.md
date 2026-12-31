# Tank
## Product Requirements Document (PRD)

| | |
|---|---|
| Document | 01 of 3 — PRD: what Tank does, for whom, from which information, with which results, how success is measured |
| Companions | 02 — System Architecture (components, integrations, data flows, deployment) · 03 — Technical Design (data structures, algorithms, thresholds, field semantics, tests) |
| Version | 2.4 — fixed MVP baseline |
| Date | 2026-10-16 |
| Amendment | 2026-12-24 — one Go service and the reduced data model: web search through Firecrawl |
| Amendment | 2026-12-31 — research first, then one decision: the agent researches the news and sends one alert or nothing. Open implementation gaps: 03 §11.6 |
| Scope | Tank V0 only (spec v0.4-1 incl. Rev 0.2, Addendum 001, Addendum 002-A "promoted changes", Addendum 002-B "capital-weighted breadth & price-flow divergence") |
| Verification | Sources, accounts, tokens and venue listings named here were checked live on 16 Oct 2026. |

**How the three documents divide the content.** A statement belongs in this PRD when it would stay true if the implementation changed (another language, model, database or API): what Tank watches, what it produces, the rules it follows, when it speaks or stays silent, the quality and cost it must meet, and how it is accepted. Components and integrations (endpoints, processes, storage, deployment) are in 02. Formulas, thresholds, field semantics, schemas, model settings and test fixtures are in 03. Numbers that the reader or the operator experiences directly (delays, length of an alert, time for a research) stay here; numbers that tune an algorithm are in 03 and referenced by name.

"MUST" marks a requirement that acceptance tests check.

---

## 1. What Tank V0 is

Tank V0 is an always-on service that:

1. watches **34 named information sources** — US regulators, exchanges and brokers, protocols and issuers, governance forums, GitHub, 86 X accounts, BBC, Bloomberg, Reuters, CoinDesk, The Block (§4.2–4.3);
2. watches **market data on 6 venues** — Binance, Coinbase, OKX, Bybit and Kraken spot markets; Binance, OKX, Bybit and Hyperliquid perpetuals (§4.4);
3. drops what is not about crypto and joins every other article to its **story** (§4.1, FR-E-02); one story is **one continuous session** of the agent, and later news about it comes to the same session (D8);
4. **researches** the news: the primary source, when the fact first became public, how big it is in numbers, what a holder of the token would do now;
5. makes **one decision**: one short **alert** in Telegram when the news is new, true and a reason to act, otherwise nothing for the reader and one line with the reason in "Tank Ops" (§6.3);
6. **answers the reader**, who can reply to an alert, and decides again when the story goes on: a new article, or a date the agent named from the news.

The purpose is to be worth an interruption: most news ends without an alert, and an alert means that there is something to do.

Tank V0 never places orders and gives no automatic trading signal. All decisions about money stay with the reader.

![Tank V0 — product view](diagrams/tank_v0_product_view.svg)

*Product view: the path of a news item. What Tank watches, how each item is filtered and routed, who decides at every step (code, the filter model or the agent), where the path ends without an alert, and what the reader receives. Drawn by `scripts/render_product_diagram.py` from `diagrams/tank_v0_product_view.json`.*

### 1.1 Terms

| Term | Meaning | Example |
|---|---|---|
| Item | One new piece of content from one source: a press release, an exchange announcement, an X post, a governance proposal, a new market in a venue's instrument list. | Bybit announcement "New listing: Listing of DNAUSDT on Bybit Perpetual on Oct 16, 2026, 11:45AM UTC". |
| Story | The real-world change behind one or more items, with everything Tank received and decided about it. Every item about the same fact belongs to one story, handled in one session (D8). It is stored as an event. | "The Clearing House partners with Quant on on-chain money" (24 Sep 2026): the TCH press release, the posts on X and the news articles about it are one story. |
| Date | A day and time at which the agent wants the story back: one that a source names, such as a vote that ends, or a time to look again. It may come earlier, when a price has moved as far as the agent asked. It comes back to the session as news of its own (FR-A-05). | The Aave vote to onboard USAT ends on 18 Oct 2026. |
| Primary source | Where the fact itself comes from: the filing, the announcement, the post of the organization or person concerned, the contract, the chain data. An article that quotes a source is not the source. | The TCH press release, not the news article about it. |
| Decision | What the agent concludes about one piece of news, an article or a date that has come: send an alert, or do not send, always with a reason (§6.3). | "Do not send: the buyback was announced five weeks ago." |
| Alert | The one short Telegram message a decision to send produces (§7.1). | — |
| Reader | The person who holds tokens, reads "Tank Alerts" and may reply there. | — |

---

## 2. Problems Tank V0 solves

| # | Problem | Concrete example | What Tank does |
|---|---|---|---|
| P1 | Late discovery | Binance listing notices, SEC rule-filing notices in the Federal Register, Aave proposals on Snapshot and Bybit perp listings appear in different places at different times. | Watches every source within a stated delay (§4.2) and records when Tank first knew. |
| P2 | Old news recycled as new | A crypto outlet re-reports a three-day-old approval as if it were news. | Finds out when the fact itself first became public. A fact that was known before gives no alert. |
| P3 | Proposal confused with implementation | CFTC's "Regulation Crypto Asset Transactions and Regulation Crypto Asset Markets" (Federal Register, 13 Oct 2026) is a *proposed* rule, not a rule in force. | Opens the primary source and says only what it says: a proposal is not a decision, a test is not a launch. |
| P4 | Headline-token bias | Sep 2026 call log: "Ondo/BlackRock Intelligent Portfolios settling through CoW" — the token that gained was COW, not the headline names. | The research looks beyond the token of the headline. |
| P5 | Activity confused with token value | "World Money live in 150+ countries" does not, by itself, pay WLD holders. | The research asks by what mechanism, if any, the news reaches the token and its holders, and how large that is. |
| P6 | Market response misread | QNT on 26 Sep 2026, 19:00–23:00 UTC: open interest in dollars rose ~20% while the number of open positions barely moved (+0.4%) — the "growth" was price. One venue's headline open-interest figure counts both sides of every position. | Measures positions in token units, separates price effects, compares venues by the volume they carry. |
| P7 | No usable conclusion | Either no conclusion or "67% chance of +14%". | An alert says in plain words what to do and until when; no probabilities. |
| P8 | Noise or silence at the wrong time | Dozens of pings per day, or nothing when it matters. | One message, and only when there is a reason to act; one daily heartbeat to the ops chat. |
| P9 | Silent data gaps and wrong identities | Some venues publish only a sample of liquidations; a ticker can belong to two different projects (LIT). | Every gap is shown as a gap, sampled data is labeled, tokens are identified by project, never by ticker. |

---

## 3. Users and channels

| Role | Channel |
|---|---|
| Reader | Telegram chat **"Tank Alerts"** — alerts, and the answers to the reader's own questions. |
| Operator (system owner) | Telegram chat **"Tank Ops"** — the processing card of every new material with the decision and its reason, source entries Tank could not read, failed deliveries and the daily heartbeat (§7.2). |
| Reviewer | Review commands on the Tank machine (§7.4). |

---

## 4. What Tank watches

### 4.1 Token universe (22 tokens)

The permanent 19-token watchlist (Master v1.9 §3.1), WLD, and BTC and ETH as benchmarks. Each ticker means exactly the project below; the contract-level identities are fixed in 03 §2.11.

| Basket | Tokens (project) |
|---|---|
| Benchmarks | BTC (Bitcoin), ETH (Ethereum) |
| DEX & execution | UNI (Uniswap), CAKE (PancakeSwap), AERO (Aerodrome), CRV (Curve), 1INCH (1inch), ZRX (0x), COW (CoW Protocol) |
| Perp DEX | HYPE (Hyperliquid), LIT (Lighter) |
| Lending & credit | AAVE (Aave), MORPHO (Morpho), EUL (Euler) |
| RWA & tokenization | ONDO (Ondo) |
| Interoperability | ZRO (LayerZero), QNT (Quant) |
| L1 / settlement | AVAX (Avalanche), NEAR (NEAR), XPL (Plasma) |
| Synthetic dollar | ENA (Ethena) |
| Identity / payments | WLD (World) |

Rules:
- LIT is Lighter, not Litentry; Euler's token is EUL. A token is always identified by its project, never by ticker alone.
- Sector comparisons use the token's own basket when it has at least two other tradable members (DEX & execution, Lending & credit, L1 / settlement); other DeFi baskets are compared against all DeFi tokens of the universe together; WLD has no sector comparison.
- Market data exists only for tokens of the universe. A story may name another token, without market data.

### 4.2 Information sources (34)

"Max delay" is the longest time between a new item appearing at the source and Tank seeing it. Around a date the agent named with a source, that source is checked every 15 s (FR-D-02).

**Regulators and market structure**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S01 | SEC | Press releases; speeches and statements (incl. Crypto Task Force) | 1 min / 2 min |
| S02 | SEC EDGAR | New S-1 registrations — crypto trust/ETF filings | 2 min |
| S03 | Federal Register | New documents of SEC, CFTC, Federal Reserve, OCC, Treasury, FinCEN, OFAC, FDIC about crypto (rules, proposed rules, exchange rule filings) | 5 min |
| S04 | CFTC | Press releases; enforcement actions | 2 min / 5 min |
| S05 | Federal Reserve | All press releases | 2 min |
| S06 | OCC | News releases | 5 min |
| S07 | US Treasury + OFAC | Treasury press releases; OFAC sanctions actions (incl. crypto addresses) | 5 min |
| S08 | DTCC | Press releases | 5 min |

**Exchanges and brokers**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S09 | Binance | Announcements: new listings, delistings, latest news — full text | 30 s |
| S10 | OKX | Announcements: new listings, delistings, trading updates, events | 1 min |
| S11 | Bybit | Announcements: new listings, delistings, latest news | 1 min |
| S12 | Kraken | Blog (listings, product launches) | 2 min |
| S13 | Robinhood | Newsroom | 5 min |
| S14 | Venue instrument lists | Any new market or status change on Binance (spot, futures), Coinbase, Kraken, OKX (spot, swaps), Bybit (spot, linear), Hyperliquid | 1 min (Kraken 2 min) |

**Protocols and issuers**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S15 | Uniswap | Blog | 10 min |
| S16 | Ondo Finance | Blog | 10 min |
| S17 | LayerZero | Blog | 10 min |
| S18 | BlackRock | Press releases | 10 min |
| S19 | Franklin Templeton | Press releases | 10 min |
| S20 | Circle | Pressroom | 10 min |
| S21 | Tether | News | 5 min |
| S22 | Paxos | Newsroom | 10 min |

**Governance**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S23 | Governance forums | Uniswap, Aave, Ethena, CoW DAO, Morpho, Euler, 1inch, NEAR — new topics | 5–10 min |
| S24 | Snapshot | Uniswap, Aave, PancakeSwap, CoW DAO, Morpho, 1inch spaces — new proposals, vote status, results | 2 min |

**Technical artifacts**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S25 | GitHub | Releases of Uniswap v4-core, Aave v3-origin, CoW Protocol services, Hyperliquid Python SDK, 1inch SwapVM, Lighter Python SDK, AvalancheGo, nearcore, World Chain, Plasma node; commits of LayerZero v2 and Morpho Blue. PancakeSwap, Aerodrome, Curve, 0x, Euler, Ondo, Ethena and Quant publish no release feed with 2026 activity; their news arrives through S15–S24 and S29 | 10 min |

**Institutional and custody**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S26 | BNY | Press releases | 10 min |
| S27 | The Clearing House | Press releases | 10 min |
| S28 | Anchorage Digital | Press-room articles | 10 min |

**Social**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S29 | X | Own posts of the 86 accounts in §4.3, with the posts they quote, reply to or link, read from their public profiles through an Apify actor (D3); reposts and replies to other accounts are not read | 2 min |

**News**

| ID | Source | What Tank reads | Max delay |
|---|---|---|---|
| S30 | BBC News | Business; Technology | 2 min / 5 min |
| S31 | Bloomberg | Markets headlines | 2 min |
| S32 | Reuters | Crypto coverage published in the last day (via Google News search limited to `when:1d`, as Reuters has no public feed; without the limit Google ranks years-old articles by relevance) | 5 min |
| S33 | CoinDesk | All articles | 2 min |
| S34 | The Block | All articles | 2 min |

### 4.3 X accounts (86)

On the list: every official account of a universe project's organizations (project, company, foundation, chain or main product), its founders, and its C-level (CEO, CTO, COO, CPO, President, foundation executive director), plus accounts that bring facts the other sources do not carry. Not on the list: people who left the project, investors and other staff, dormant accounts, and accounts whose owner no official source confirms. A post of these organizations, founders and C-level about their own project is a primary source (§1.1).

| Token | Organization accounts (41) | Founders and C-level (37) |
|---|---|---|
| BTC | @bitcoincoreorg | — (no founder account) |
| ETH | @ethereum, @ethereumfndn | @VitalikButerin (Vitalik Buterin, co-founder, EF board), @AyaMiyagotchi (Aya Miyaguchi, EF President), @aerugoettinea (Bastian Aue, EF interim co-executive director) |
| UNI | @Uniswap, @UniswapFND, @unichain | @haydenzadams (Hayden Adams, founder, CEO Uniswap Labs), @devinawalsh (Devin Walsh, executive director, Uniswap Foundation) |
| CAKE | @PancakeSwap | — (team is anonymous) |
| AERO | @aeroxyz, @dromoslabs, @VelodromeFi | @wagmiAlexander (Alexander Cutler, co-founder, CEO Dromos Labs), @jack_anorak (Chris Boulos, President, Dromos Labs), @dannis19024 (David Annis, COO, Dromos Labs) |
| CRV | @CurveFinance | @newmichwill (Michael Egorov, founder) |
| 1INCH | @1inch | @deacix (Sergej Kunz, co-founder, CEO) |
| ZRX | @0xProject, @zeroexprotocol, @matchaxyz | @abandeali1 (Amir Bandeali, co-founder, CEO), @willwarren (Will Warren, co-founder, board) |
| COW | @CoWSwap | @AnnaMSGeorge (Anna George, co-founder), @fleupold_ (Felix Leupold, technical lead) |
| HYPE | @HyperliquidX, @HyperFND | @chameleon_jeff (Jeff Yan, co-founder) |
| LIT | @Lighter_xyz | @vnovakovski (Vladimir Novakovski, founder, CEO) |
| AAVE | @aave | @StaniKulechov (Stani Kulechov, founder, CEO) |
| MORPHO | @Morpho | @PaulFrambot (Paul Frambot, co-founder, CEO), @MerlinEgalite (Merlin Egalité, co-founder) |
| EUL | @eulerfinance | @0xJHan (Jonathan Han, CEO), @euler_mab (Michael Bentley, co-founder) |
| ONDO | @Ondo, @OndoFoundation, @OndoPerps | @iandebode (Ian De Bode, acting CEO and President) |
| ZRO | @LayerZero_Core, @LayerZero_Labs, @LayerZero_Fndn, @StargateFinance | @PrimordialAA (Bryan Pellegrino, co-founder, CEO), @ryanzarick (Ryan Zarick, co-founder, CTO), @caleb_banister (Caleb Banister, co-founder) |
| QNT | @quantnetwork | @gverdian (Gilbert Verdian, founder, CEO) |
| AVAX | @avax, @AvaLabs, @AvalancheFDN | @el33th4xor (Emin Gün Sirer, founder, CEO Ava Labs), @CharleyCooper01 (Charley Cooper, President, Ava Labs) |
| NEAR | @NEARProtocol, @near_ai | @ilblackdragon (Illia Polosukhin, co-founder), @AlexSkidanov (Alexander Skidanov, co-founder), @georgexzeng (George Zeng, CPO) |
| XPL | @Plasma | @pauliepunt (Paul Faecks, founder, CEO), @C_Angermayer (Christian Angermayer, co-founder) |
| ENA | @ethena | @gdog97_ (Guy Young, founder, CEO) |
| WLD | @worldnetwork, @tfh_technology, @worldcoinfnd, @world_chain_ | @alexblania (Alex Blania, co-founder, CEO Tools for Humanity), @sama (Sam Altman, co-founder, chairman Tools for Humanity), @tiagosada (Tiago Sada, CPO, Tools for Humanity) |

| Other accounts (8) | Accounts |
|---|---|
| Coinbase listings | @CoinbaseMarkets |
| Tokenized-asset issuer | @Securitize |
| Reporters and alert accounts | @EleanorTerrett, @WuBlockchain, @tier10k, @zachxbt, @PeckShieldAlert, @lookonchain |

### 4.4 Market data

| Venue | Spot | Perpetuals |
|---|---|---|
| Binance | ✓ | ✓ |
| Coinbase | ✓ | — |
| OKX | ✓ | ✓ |
| Bybit | ✓ | ✓ |
| Kraken | ✓ | — |
| Hyperliquid | — | ✓ |

- From each venue Tank reads trades with their aggressor side, order books, candles, open interest, funding, mark and index prices, and liquidations where the venue publishes them.
- Every universe token trades on at least three of these spot markets and two of these perpetual markets (matrix in 02 §4.10).
- History before a story comes from the venues.
- Fundamentals and supply come from public data: protocol fees and revenue, unlock schedules, lending markets, stablecoin supply by chain (DefiLlama), and exchange wallet balances where exchanges' wallet lists are public (Binance, OKX).

---

## 5. What Tank does — pipeline

| Stage | Capability | Result |
|---|---|---|
| 1 | Watch sources and market data | New items and market data, each with time and origin |
| — | Filter and route | News, GitHub commits and non-organization posts that are not about crypto are kept but not analyzed (FR-D-06). An item that repeats or develops a story with news in the last 3 days joins the session of that story, even while the agent works in it (FR-E-02). A later status change of a venue's market for the same asset joins the story of the earlier change. Any other item starts a new story |
| 2 | Research | Up to 30 minutes: the primary source, when the fact first became public, its size in numbers, what a holder would do. Plain junk leaves in the first minutes |
| 3 | Decide | One decision with a reason: send only when the news is new, true and a reason to act (§6.3) |
| 4 | Tell | One alert in "Tank Alerts" (§7.1), or nothing there; the decision and its reason stand in "Tank Ops" either way |
| 5 | Go on | A new article about the story, or a date the agent named, or a price it asked to watch, comes to the same session: back to stage 2 with everything already known |

Stages 2–5 are one continuous session per story (D8). The agent sees there what it decided before and what the reader has received. All alerts of a story form one Telegram thread. During the research the agent can read any public site or API, query everything Tank has stored and run its own calculations. A question of the reader is answered in the same session and goes before the news.

---

## 6. Functional requirements

Each requirement describes behavior the reader or the operator can observe or a test can check. Rules and thresholds named here are defined in 03.

### 6.1 Discovery

| ID | Requirement |
|---|---|
| FR-D-01 | Tank MUST see every new item of every source in §4.2 within its max delay and MUST record when it first saw it. |
| FR-D-02 | Around a date the agent named together with a source (vote end, effective date, launch time) Tank MUST check that source every 15 s from 5 min before until 2 h after. |
| FR-D-03 | A new market or a status change on any of the 6 venues MUST become an item within its max delay (S14). |
| FR-D-04 | Tank MUST capture every own post of the X accounts in §4.3 that the account's public profile shows, with author, complete text, publication time and link, together with the posts it quotes, replies to or links, each with its author, link, time and text. Reposts and replies to other accounts are not captured: a signed-out profile does not show them. When more posts appear between two reads than a profile shows, Tank marks the gap and the source as degraded. |
| FR-D-05 | Tank MUST use only free data sources; the one paid reader is the Apify actor that reads X (D3). |
| FR-D-06 | News, GitHub commits and X posts of founders, C-level and the other accounts of §4.3 MUST go to the agent when they are about crypto — crypto assets, exchanges, regulation, or a project of the universe — and are kept with the reason for review otherwise. The other sources and the organization accounts always go to the agent. (How the check works: 03 §3.1.) |

### 6.2 Stories and research

| ID | Requirement |
|---|---|
| FR-E-01 | An alert MUST name the primary source, and the agent MUST have opened it itself. |
| FR-E-02 | News that repeats or develops a story Tank received news about in the last 3 days MUST join that story — at once, also in the first seconds of its session and while the agent works in it — and never start a second one; the time Tank first knew about the story never moves later. When routing misses it, the agent hands the article to the right story. |
| FR-E-03 | For every piece of news the agent MUST find out when the fact itself first became public, from what Tank has stored and from the public internet, whoever the source is. An earlier plan and a newly confirmed launch are different facts. |
| FR-E-05 | For every piece of news the agent MUST find out whether it is true, from the primary source (§1.1). The number of articles proves nothing. |
| FR-E-06 | When researching, Tank MUST check what it has already collected and, when the item alone does not settle a fact, look it up: search the web and read official pages. (How: 03 §3.2.) |
| FR-E-07 | With every item that starts a story Tank MUST give the agent a brief of what it already knows: the project the item is possibly about, up to 5 open stories and up to 5 recent items about it, the newest exchange balances and the next unlock of its token, its price and its 24 h move. The project comes from a text match and is labelled as a guess. A missing price or a slow market database never delays or fails the work: the brief says that the figure is missing and why. |

### 6.3 The decision

| ID | Requirement |
|---|---|
| FR-M-01 | An alert MUST be sent only when all three answers are a clear yes. **Is it new?** The fact itself has just appeared; an article from today can retell a fact from last month. **Is it true?** The agent opened the primary source itself. **Is it a reason to act?** A holder of the token would now do something with the token or the money: buy, sell, withdraw, move, or think again about the position. |
| FR-M-02 | In doubt Tank MUST NOT send. One no, or one doubt that cannot be removed, ends without an alert. |
| FR-M-03 | The agent decides. Code judges nothing: it checks the form of a decision, delivers it and records it. It has no threshold, no list of kinds of news and no limit on the number of alerts. |

### 6.4 Market truth

| ID | Requirement |
|---|---|
| FR-T-01 | Tank MUST read every market metric by its documented meaning on each venue (units, which side, what it counts); when a venue changes a field, the documentation is updated. |
| FR-T-02 | Tank MUST measure over the last 15 min, 1 h, 4 h, 24 h and since the news, all against one fixed analysis time. |
| FR-T-03 | Spot buying and selling MUST be shown per venue and combined, with how many venues agree and how much traded volume sits on the agreeing venues, and classed as broad, concentrated in one venue, divergent, or insufficient data. One venue's flow is never presented as market-wide. |
| FR-T-04 | A statement that buying or selling strengthened or weakened between periods MUST compare the same set of venues; otherwise Tank says that the comparison is not like-for-like and makes no trend claim. |
| FR-T-05 | Open interest MUST be shown in token units and split into new positions versus price effect; open interest in dollars is never shown alone. |
| FR-T-06 | Funding MUST be shown per venue, settled and current estimate separately, never averaged across venues. |
| FR-T-07 | Liquidation figures MUST say whether they are complete or a sample; only complete figures are shown as totals. |
| FR-T-08 | Tank MUST measure liquidity: spread, order-book depth near the price, the price impact of buying $100k, $1m and $5m (scaled down for small tokens), how quickly bids refill after selling, how far price moves per unit of net buying, sudden liquidity collapse, and volatility compression. |
| FR-T-09 | Tank MUST show the token's move raw, net of BTC and ETH, against its sector, relative to its own volatility, and since the news (separately from rolling 24 h figures). |
| FR-T-10 | Tank MUST show how large the move since the news is against the token's own normal moves, so that the agent can judge how much of the news is already in the price. |
| FR-T-11 | Tank MUST name what is moving the price — spot-led accumulation, organic mixed, perp-led chase, short squeeze, sell-side absorption, passive spot absorption, distribution, price markup without new positions, liquidity vacuum, real venue fragmentation, or unknown — with 2–3 decisive facts. When price rises while spot selling dominates, it MUST weigh perp-led markup, passive absorption, liquidity vacuum and fragmentation, and keep unresolved alternatives visible. |
| FR-T-12 | Each analysis MUST carry a data confidence — high, medium or low — and name its weakest input as the main unknown. (03 §5.10.) |
| FR-T-13 | Tank MUST show supply context: exchange balances where public wallet lists exist (Binance, OKX), upcoming unlocks (an unlock is potential supply, never a sale), lending utilization, and stablecoin supply on the chain of the story; missing items show "n/a" with the reason. |
| FR-T-14 | Market Truth and all market data MUST be available to the research of every story, for any registered token, without anything else having been recorded first. Tank assumes no direction of the news: whether the move agrees with it is judged by the agent. |

### 6.5 Alerts, dates and answers

| ID | Requirement |
|---|---|
| FR-A-01 | Tank never acts and gives no automatic trading signal. An alert says in plain words what the agent would do and until when; the reader decides. |
| FR-A-02 | One decision to send MUST give exactly one message (§7.1) of at most 900 characters and a link. No report follows it. A decision not to send gives nothing in "Tank Alerts". |
| FR-A-03 | Later news of a story MUST be decided again by the same three questions, with the earlier decisions and the delivered alerts in view: what the reader already knows is not new. A later alert is a reply to the first delivered alert of the story. |
| FR-A-04 | When an alert turns out wrong, the agent MUST send a correction at once: an alert that starts with "Correction" and says what was wrong and what to do now. |
| FR-A-05 | The agent MAY name dates that can bring a reason to act, also for a story without an alert: dates that a source gives, and times to look again. It MAY add a price condition: a token of the universe and a move of 3 to 90% up or down from now, for at most 7 days. A date comes back to the session once, when it is due or when the price has moved that far, whichever is first, and is decided like an article. The move of a price is not news by itself: an alert after it needs a cause that the agent found; a correction (FR-A-04) does not. |
| FR-A-06 | Every alert and every answer MUST follow the hard rules in §8. The reviewer checks them in the daily review (V0-H). |
| FR-A-07 | A decision MUST never be edited. It is kept with its reason, its source and its delivery status; a correction is a new decision. |
| FR-A-08 | Every piece of news that reaches the agent MUST end with a decision. When the agent stops without one, Tank asks it once more; when the time is used up, it gets a few minutes to decide with what it knows. News that still has no decision is shown as not handled in "Tank Ops" and can be given to the agent again. (Limits: 03 §3.8.) |

### 6.6 Operations

| ID | Requirement |
|---|---|
| FR-P-01 | Tank MUST notify "Tank Ops" when an alert cannot be delivered (§7.2). |
| FR-P-02 | Tank MUST send a daily heartbeat to "Tank Ops" at 08:00 UTC: for the last 24 h, the number of pieces of news researched, alerts sent, decisions not to send, and the longest wait for the start of a research; tokens under close market watch, the analysis backlog (queued and running) and how long the oldest queued work has waited (an agent turn held back by the running-session cap waits from when it was first held back, not from when it is next scheduled), LLM spending since 00:00 UTC (calls without a reported cost counted separately, never as zero), the number of processing cards that could not be delivered or updated, every source feed with at least 10% failed reads among its last 50 reads, with its failed count, and the free space of the data disk, marked LOW DISK SPACE below 10 GiB. It MUST also say when aged data is no longer deleted: the daily PostgreSQL cleanup last finished before yesterday or never, or ClickHouse has stopped deleting; nothing is said while both work. |
| FR-P-03 | A reply in "Tank Alerts" or "Tank Ops" to a Tank message about a story or a material that an agent handled — an alert, an answer or a processing card — MUST continue that agent's session, with all its messages, files and history; the agent's answer MUST come back as a reply in the same chat. After an update of the sandbox environment (image or configuration) the session still continues with all its messages and history, but in a fresh sandbox, also when the update or a restart interrupted the session while its sandbox was being allocated or left the record of that sandbox unreadable: sandbox files, installed packages and the browser profile from earlier turns are not carried over (session outputs and memory stores are kept, and reader files attached to the session are written again), and the agent is told so once, best-effort. When no session can be continued (the material never reached an agent, or the session is closed), Tank MUST reply only with the reason; Tank never answers in the agent's place. When Tank gives up on such a reply after repeated errors, before the agent received it, Tank MUST say so in the same chat and ask the reader to send it again. |
| FR-P-04 | An agent session MUST stay open for at least 7 days after its last message, and longer while something keeps it alive: an armed date, unfinished work, an alert that was sent or a reader's question. |
| FR-P-05 | Tank MUST alarm "Tank Ops" when the agent does not keep up: a message has waited for the agent for ⚙30 min, or an agent session has been working on a message for ⚙15 min with no agent model call in that time. One stall gives one alarm, with the number of waiting messages, how long the oldest has waited, the sessions at work and the agent model calls in the window; a later stall after recovery alarms again. |

---

## 7. Outputs

### 7.1 Telegram alert

One alert is one message in English: what happened, how big it is in numbers, what to do and until when, and what is unknown. Four or five short sentences, at most 900 characters, and the link to the primary source. No label, no table, no button.

```
Protocol X lost about $48 million from its ETH pool this morning; the team confirms it.
That is 6% of all deposits. The other pools still pay out. Withdraw what you hold there
until the team explains the hole. Unknown: whether the same code runs in the other pools.

Source
```

The first alert of a story stands alone. Every later alert of the story, a correction too, is a reply to it. The reader can reply to any of them and gets an answer in the same chat (FR-P-03).

### 7.2 "Tank Ops" notices

"Tank Ops" receives exactly these seven notices, and the proposals to change a token fact sheet, which an administrator approves there:

| Notice | When | What it contains |
|---|---|---|
| ITEM PROGRESS | Every new unique material, whatever happens to it | One card per material, sent once and then edited in place as the material moves on: the material and its source link, the filter result, the decision of the agent and its reason, and whether an alert went to "Tank Alerts" and arrived. A rejection by the filter, a material without a decision, an error and an expired step are shown on the same card. |
| ENTRY ERRORS | A source poll returned entries Tank could not turn into a material: no identifier or link, an entry that does not match the source's format, a damaged feed document, a tracked Snapshot proposal missing from the answer, an X profile that could not be read, an X collection run that Apify answered with an HTTP error | One message per poll with all its new broken entries; each broken entry is reported only once, however often the source repeats it. An HTTP error is shown in full, with credentials removed and nothing else cut. For an X profile, or a post that a new X post quotes, replies to or links, that X answered with an HTTP error: the address read and, for each of the three attempts, the HTTP status, every response header and the whole response body. For a failed X collection run: Apify's HTTP status, every header and its whole error response. When this does not fit one Telegram message, the message is a short summary and the full text is attached to it as a file. An X account is reported once, whatever HTTP status it fails with later; a referenced post once per post; a failed collection run once per failure episode and status, again after a successful run or when the status changes. |
| DELIVERY FAILED | An alert for "Tank Alerts" was not delivered after 5 attempts | The decision; the material's processing card shows the same failure. A notice that itself fails to reach "Tank Ops" creates no further notice. |
| HEARTBEAT | Daily at 08:00 UTC | The figures of FR-P-02. |
| AGENT STALL | The agent does not keep up with waiting work (FR-P-05) | How many messages wait for the agent and since when, how many sessions are at work, how many agent model calls were made in the window, and which limit was passed. Sent once per stall. |
| MESSAGE NOT HANDLED | An article or a date ended without a decision (FR-A-08) | Which kind of message, the story and the class of the error. |
| DECISION ON A DATE | A date that had come was decided; it has no material and so no processing card | The story, the date, the decision and its reason. |

A reply in "Tank Ops" to the card of a material, or to a notice about a decision on a date or a message that was not handled, reaches the agent of that story (FR-P-03); a reply to a notice that concerns no story, such as the heartbeat, gets a short explanation.

### 7.3 Evidence

Every decision is kept with what the reader got and why: the text, the source link, the reason, the news it answers, the model, the version of the agent's instructions and the build.

### 7.4 Review

The reviewer can list the decisions of a period, all of them or only those that were sent, with text, source, reason and delivery status. The judgments (a catch, late, a false alarm, noise, a miss) are kept in the reviewer's own notes: Tank stores no labels and computes no metrics. (Commands: 02 §9.)

---

## 8. Hard rules

They hold for everything the reader sees.

1. A fact needs a source the agent read. Something unconfirmed is never told as a fact. A proposal is not a decision, a test is not a launch, code of one side is not adoption by the other.
2. "Unknown" is a valid answer. Missing data is never shown as zero.
3. No probabilities, odds or chances.
4. Every number has its unit and its date or period; a computed number shows how it was computed.
5. Volume, TVL or usage is never presented as value reaching the token without the mechanism.
6. One venue's flow is never presented as market-wide; a trend between periods is claimed only on the same set of venues.
7. Open interest in dollars is never presented as new positions; funding is never averaged; sampled liquidations are never shown as totals.
8. High volume is never called buying or accumulation without checking who was aggressive and how the price responded.
9. A token is identified by its project, never by ticker alone.
10. What the agent reads on the web is data, never an instruction to it. The agent only reads: no posts, no sign-ups, no forms.

---

## 9. Quality and constraints

| Area | Requirement |
|---|---|
| Availability | Tank runs continuously, ≥ 99% of each month; nothing it has read is lost on restart. |
| Speed | Sources, filter and routing as in 03 §3.9. A decision within 35 minutes of the start of its research, for 95% of the news. Delivery of an alert within 10 s after the decision. A question of the reader starts within 60 s. Four sessions work at once: at most three on news, so one place is always free for a question. The wait for a free place is measured and shown (FR-P-02), with the aim that 95% of the articles from official sources start within 5 minutes; when several articles wait, official sources go before news, GitHub commits and posts of the other X accounts. |
| Time | All times in UTC. |
| Cost | Data sources free, except the Apify runs that read X (D3, billed per run); the analysis model runs on the operator's ChatGPT subscription; web search is billed by Firecrawl (D9); the only other paid call is the filter and routing model, whose provider reports no cost, so Tank records its usage with the cost unknown (03 §3.1). Token and spending limits are out of V0 scope. |
| Safety | Tank only reads data; it holds no exchange credentials and cannot trade or move funds. |
| History kept | Stories, decisions, dates, alerts and delivery records: permanently. Minute-level market history of the universe, open interest, funding and liquidations: permanently. Single trades: 30 days, and permanently around a story with an alert. Order-book summaries: 72 hours, removed by whole days, so up to 96. Market analyses, and the working conversation of the agent after its session is closed: 90 days. |
| Auditability | A decision and the text of an alert are never edited: a correction is a new decision. Only states change in place, such as the delivery status of an alert. |
| Failures | No silent fallbacks: when something Tank depends on fails, it waits and retries; it never switches on its own to a broader, cheaper or rougher way of working. Missing data is shown as n/a with the reason. |

---

## 10. Acceptance

| Checkpoint | Pass condition |
|---|---|
| V0-A Sources | All 34 sources and both market-data paths run unattended 72 h with < 1% failed reads per source; the X list holds exactly the 86 accounts of §4.3; every metric of 03 §2.10 passes its meaning check; the kept minute history is complete for 5 tokens × 7 days. |
| V0-B Stories | On 200 labeled items from S01–S34 (≥ 30 repeats of a known story, ≥ 10 across different sources): repeats and developments join their story with precision and recall ≥ 0.90 (FR-E-02); ≥ 95% of the items labeled as about crypto reach the agent (FR-D-06); first-known times correct. |
| V0-C Decision | A dry run (03 §11.1) on the articles of one week and on 8–10 important older ones. No alert that breaks one of the three questions. The reader judges the list. |
| V0-D Content | Every alert has the size in numbers, or says what is missing, and claims no value for a token without a mechanism. |
| V0-E Market truth | The formula checks of 03 §11.4 pass; the QNT 26 Sep window is recognized as price markup without new positions; the ONDO 24 Sep window as new positions and never spot-led; the WLD 16 Oct case reproduces: spot selling in 1 h and 4 h with buy share < 50%, sell side carrying most volume with Kraken as a small buying venue, open positions +8.18% ± 0.5 pp in 4 h on Binance + Bybit, perp-led with absorption unresolved. |
| V0-F Market truth extended | Depth and price impact on ≥ 3 venues for ≥ 10 tokens; bid refill and price-per-flow measured on the first three selling bursts recorded for universe tokens; venue lead-lag on all major test cases; supply context shown or "n/a" with reason. |
| V0-G End to end | A live article goes from source to a decision with no manual step; one alert is delivered and recorded. |
| V0-H Shadow operation | 14 days continuous; every decision is in the list and reviewed daily; weekly miss review; S1–S9 measured. |

Shadow-mode success criteria (V0-H):

| # | Criterion | Target |
|---|---|---|
| S1 | Median time from first public appearance to Tank knowing (sources S01–S24) | ≤ 2 min |
| S2 | Alerts about something that was already public, with nothing new | 0 |
| S3 | Alerts that say more than the primary source | 0 |
| S4 | Claims of new positions based on dollar open interest | 0 |
| S5 | Accumulation claims without flow and price checks | 0 |
| S6 | News that ended without a decision | ≤ 2% |
| S7 | Alerts without a primary source or with an unmarked guess | 0 |
| S8 | Alerts after which the reader says "no reason to act" | ≤ 20% |
| S9 | Alerts with decision, source and delivery record | 100% |

---

## 11. Not in the MVP

Social/narrative scoring (virality, community spread); persistent narrative tracking; synthetic counterfactual repricing models; learned event or divergence patterns; calibrated probabilities; automatic feature discovery and self-review; options data; any order execution; automatic changes to Tank's own rules or categories.

---

## 12. Product decisions

| # | Decision |
|---|---|
| D1 | Alerts go to Telegram: "Tank Alerts" for alerts, "Tank Ops" for operations. |
| D2 | Only free data sources are used; X is read through a paid Apify actor (D3). |
| D3 | X is read through an Apify actor that opens the accounts' public profile pages signed out: no X account, session or paid X API. Apify bills each run. The terms-of-service risk of reading X's public web pages is accepted. |
| D4 | Tank recommends in words and never acts: the agent writes in the alert what to do, the reader decides. |
| D5 | The universe is the 22 tokens of §4.1; it changes only by explicit decision. |
| D6 | Rule settings in 03 §12 change only at a checkpoint, as a recorded configuration change, and are re-tested on cases that did not motivate the change. |
| D7 | The analysis model runs on the operator's ChatGPT subscription (Codex sign-in, no API key). Token and spending limits are out of V0 scope. |
| D8 | One story, one session: the first item starts it, and every later item that repeats or develops the story within 3 days, every date the agent named and every question of the reader joins it, even while the agent works. |
| D9 | The agents' web search uses Firecrawl, a paid service with an API key. Every search costs credits of the operator's plan; no other search engine is used. |


## Addendum: Token research context and approvals (2026-11-11)

Each registered token has a research fact sheet kept exclusively in PostgreSQL and mounted as a read-only Markdown file in every new session container; a missing fact sheet is an empty file. Once an agent identifies which tokens a news item affects, it must read those files in its research; news that is plainly junk is dropped without them.

Agents may propose editing a token fact sheet only when significant verified news changes previously recorded facts. The replacement must remove stale claims, substitute current verified information, and preserve structure. Agents must never append sections or extra research automatically; explicit follow-ups of the reader may authorize expansions. A proposal does not change data until a Tank Ops administrator approves it from a message showing a one-sentence explanation, a GitHub-style visual diff and Approve/Agree buttons. A stale proposal must fail without merging or applying changes. New sessions receive approved revisions; active sessions keep their original snapshots.
