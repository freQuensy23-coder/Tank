# Tank V0 — Major Event Hunter
## Product Requirements Document (PRD)

| | |
|---|---|
| Document | 01 of 3 — PRD: what Tank does, for whom, from which information, with which results, how success is measured |
| Companions | 02 — System Architecture (components, integrations, data flows, deployment) · 03 — Technical Design (data structures, algorithms, thresholds, field semantics, tests) |
| Version | 2.3 — fixed MVP baseline |
| Date | 2026-10-16 |
| Amendment | 2026-12-24 — one Go service and the reduced data model: web search through Firecrawl |
| Amendment | 2026-12-25 — first a tiny card, then the research: one short card for every level, the deep report with the recomputed level and the recommendation, wake-ups only after a delivered card. Open implementation gaps: 03 §11.6 |
| Scope | Tank V0 only (spec v0.4-1 incl. Rev 0.2, Addendum 001, Addendum 002-A "promoted changes", Addendum 002-B "capital-weighted breadth & price-flow divergence") |
| Verification | Sources, accounts, tokens and venue listings named here were checked live on 16 Oct 2026. |

**How the three documents divide the content.** A statement belongs in this PRD when it would stay true if the implementation changed (another language, model, database or API): what Tank watches, what it produces, the rules it follows, when it speaks or stays silent, the quality and cost it must meet, and how it is accepted. Components and integrations (endpoints, processes, storage, deployment) are in 02. Formulas, thresholds, field semantics, schemas, model settings and test fixtures are in 03. Numbers that the operator experiences directly (delays, alert limits, budgets, how much is analyzed) stay here; numbers that tune an algorithm are in 03 and referenced by name.

"MUST" marks a requirement that acceptance tests check.

---

## 1. What Tank V0 is

Tank V0 is an always-on service that:

1. watches **34 named information sources** — US regulators, exchanges and brokers, protocols and issuers, governance forums, GitHub, 86 X accounts, BBC, Bloomberg, Reuters, CoinDesk, The Block (§4.2–4.3);
2. watches **market data on 6 venues** — Binance, Coinbase, OKX, Bybit and Kraken spot markets; Binance, OKX, Bybit and Hyperliquid perpetuals (§4.4);
3. turns new information into **events** about a **22-token universe** and its ecosystem (§4.1), each handled as **one continuous analysis** that later news about the event joins (D8);
4. within minutes judges by indirect signs how much the event matters and sends **one tiny card to Telegram**: what happened, why it matters, what is not confirmed (§7.1);
5. after the card is delivered, **researches the event in depth** in the same analysis: size in numbers, mechanism, what the market already knew and did, who else wins or loses, and a recommendation for the investor; "Tank Alerts" gets one short result as a reply to that card and later only findings that change the verdict or the recommendation (FR-P-00, FR-A-10–12);
6. watches the event for as long as the analyst finds it necessary and sends short updates when something material changes.

The purpose is depth: Tank digs into an event instead of retelling the news.

Tank V0 never places orders and gives no automatic trading signal. All decisions stay with the operator.

![Tank V0 — product view](diagrams/tank_v0_product_view.svg)

*Product view: the path of a news item. What Tank watches, how each item is filtered and routed, who decides at every step (code, the filter model or the agent), where the path ends without a card, and what the operator receives. Drawn by `scripts/render_product_diagram.py` from `diagrams/tank_v0_product_view.json`.*

### 1.1 Terms

| Term | Meaning | Example |
|---|---|---|
| Item | One new piece of content from one source: a press release, an exchange announcement, an X post, a governance proposal, a new market in a venue's instrument list. | Bybit announcement "New listing: Listing of DNAUSDT on Bybit Perpetual on Oct 16, 2026, 11:45AM UTC". |
| Event | The real-world change behind one or more items. Every item about the same fact belongs to one event, handled as one continuous analysis (D8), so Tank reacts once and keeps the time it first knew. | "The Clearing House partners with Quant on on-chain money" (24 Sep 2026): the TCH press release, the posts on X and the news articles about it are one event. |
| State | How far the event has really progressed: rumor → proposed → approved → signed → deployed → live → money flowing. The card says plainly when it is not confirmed. | The Aave proposal to onboard USAT, voting until 18 Oct 2026 → proposed. |
| Certainty | How credible the fact is. HIGH: an official source — the organization's site or announcements, a regulator's publication or filing, its official X account, or its founders and C-level team speaking about their own organization — or a fact Tank observes itself (the new market already trades). MEDIUM: likely true but not verified — a reliable reporter, or a founder speaking about another organization. LOW: implausible, or an unknown author; a card about it says plainly that it is unconfirmed. | Sam Altman posts "we will integrate WLD and OpenAI" → HIGH. An unknown account posts "Bybit pivots to making condoms" → LOW. |
| Freshness | How long before Tank learned it the event really became public. Tank judges this from the content and its sources, not from the time of the post: FRESH ≤ 1 h, NORMAL ≤ 4 h, MEDIUM ≤ 8 h, POOR ≤ 24 h, OLD beyond; STALE when the fact was known before and nothing in the item is new. | A founder posts now: "yesterday we shipped X and told all the press" → public yesterday → not fresh, even though the post is new. |
| Level (class) | LOW, MATERIAL, MAJOR or SHOCK (stored as STRUCTURAL SHOCK): how much the event really matters for the market and the affected tokens, judged by the analyst (§6.3), quickly for the card and again in the research. MAJOR and SHOCK always get a card, MATERIAL only with a concrete lead, LOW never (FR-A-03). | — |
| Lead | A concrete thing worth digging into, with a place to look: a contract, a filing, a wallet, a counterparty that has not spoken. "The scale could not be calculated" is not a lead. | "The fee contract is public: read its rate." |
| Card | The short Telegram message about one event (§7.1); the report, findings and updates arrive as replies in its thread. | — |
| Report | The result of the research after the first card: what is established, with numbers, sources and a recommendation: the deciding part in "Tank Alerts", all of it in "Tank Ops" (FR-A-10). | — |

---

## 2. Problems Tank V0 solves

| # | Problem | Concrete example | What Tank does |
|---|---|---|---|
| P1 | Late discovery | Binance listing notices, SEC rule-filing notices in the Federal Register, Aave proposals on Snapshot and Bybit perp listings appear in different places at different times. | Watches every source within a stated delay (§4.2) and records when Tank first knew. |
| P2 | Old news recycled as new | A crypto outlet re-reports a three-day-old approval as if it were news. | Works out when the fact really became public; a fact that was known before, with nothing new in the item, is stale and gets no card. |
| P3 | Proposal confused with implementation | CFTC's "Regulation Crypto Asset Transactions and Regulation Crypto Asset Markets" (Federal Register, 13 Oct 2026) is a *proposed* rule, not a rule in force. | Reports the stage and whether it is verified: proposed ≠ approved ≠ live. |
| P4 | Headline-token bias | Sep 2026 call log: "Ondo/BlackRock Intelligent Portfolios settling through CoW" — the token that gained was COW, not the headline names. | The research asks who else wins or loses, and names them in the report. |
| P5 | Activity confused with token value | "World Money live in 150+ countries" does not, by itself, pay WLD holders. | The research explains by what mechanism, if any, the event reaches the token and its holders, and how large that is. |
| P6 | Market response misread | QNT on 26 Sep 2026, 19:00–23:00 UTC: open interest in dollars rose ~20% while the number of open positions barely moved (+0.4%) — the "growth" was price. One venue's headline open-interest figure counts both sides of every position. | Measures positions in token units, separates price effects, compares venues by the volume they carry. |
| P7 | No usable forward view | Either no forecast or "67% chance of +14%". | A plain verdict and a recommendation with its reasons and what would change it; no probabilities. |
| P8 | Noise or silence at the wrong time | Dozens of pings per day, or nothing when it matters. | One short card for major events and for material ones with a concrete lead, updates only for material changes; one daily heartbeat to the ops chat. |
| P9 | Silent data gaps and wrong identities | Some venues publish only a sample of liquidations; a ticker can belong to two different projects (LIT). | Every gap is shown as a gap, sampled data is labeled, tokens are identified by project, never by ticker. |

---

## 3. Users and channels

| Role | Channel |
|---|---|
| Operator (one person) | Telegram chat **"Tank Alerts"** — cards, and the reports, findings and updates in their threads. |
| Operator as system owner | Telegram chat **"Tank Ops"** — the processing card of every new material, source entries Tank could not read, failed card deliveries and the daily heartbeat (§7.2). |
| Reviewer (shadow mode, same person) | Review commands on the Tank machine (§7.4). |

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
- A token outside the universe is never analyzed. An event may name one, without market data.

### 4.2 Information sources (34)

"Max delay" is the longest time between a new item appearing at the source and Tank seeing it. Once an event is graded MAJOR or higher, the official sources of its organizations are checked every 15 s for 2 h (FR-D-02).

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

On the list: every official account of a universe project's organizations (project, company, foundation, chain or main product), its founders, and its C-level (CEO, CTO, COO, CPO, President, foundation executive director), plus accounts that bring facts the other sources do not carry. Not on the list: people who left the project, investors and other staff, dormant accounts, and accounts whose owner no official source confirms. Posts of these organizations, founders and C-level about their own project count as an official source (FR-E-05).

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
- History before an event comes from the venues.
- Fundamentals and supply come from public data: protocol fees and revenue, unlock schedules, lending markets, stablecoin supply by chain (DefiLlama), and exchange wallet balances where exchanges' wallet lists are public (Binance, OKX).

---

## 5. What Tank does — pipeline

| Stage | Capability | Result |
|---|---|---|
| 1 | Watch sources and market data | New items and market data, each with time and origin |
| — | Filter and route | News, GitHub commits and non-organization posts that are not about crypto are kept but not analyzed (FR-D-06). An item that repeats or develops an event with news in the last 3 days joins that event's analysis, even while it is running (FR-E-02). A later status change of a venue's market for the same asset joins the analysis of the earlier change. Any other item starts a new analysis |
| 2 | Work out what happened | One event per asserted development: facts and unverified claims with quotes, certainty, state, freshness and first-known time; an item with no new fact (opinion, price talk) is recorded and goes no further |
| 3 | Judge fast | Within 8 minutes, by indirect signs and without digging: the level LOW / MATERIAL / MAJOR / SHOCK, why it matters, what is not confirmed, and a lead worth digging into if there is one |
| 4 | First card | One short message for MAJOR, SHOCK and MATERIAL with a lead (FR-A-03); everything else ends here |
| 5 | Research | After the card is delivered: up to 30 minutes of deep work, one short result as a reply to the card, the full report in "Tank Ops" (FR-A-10) |
| 6 | Watch | Findings, wake-ups the analyst arms itself, and short updates when something material changes (FR-A-04, FR-A-11–12) |

Stages 2–6 are one continuous analysis per event (D8). The first item starts it; later news about the event, fired conditions (including timed review questions), milestones, the research that follows the first card and the wakes of its schedule are added to the same analysis. Published versions stay in one Telegram thread. During the analysis Tank can read any public site or API, query everything it has stored and run its own calculations.

---

## 6. Functional requirements

Each requirement describes behavior the operator can observe or a test can check. Rules and thresholds named here are defined in 03.

### 6.1 Discovery

| ID | Requirement |
|---|---|
| FR-D-01 | Tank MUST see every new item of every source in §4.2 within its max delay and MUST record when it first saw it. |
| FR-D-02 | Once an event is graded MAJOR or higher (§6.3), Tank MUST check the official sources of the organizations involved every 15 s for 2 h; around a known milestone (vote end, effective date, launch time) it MUST check every 15 s from 5 min before until confirmed or 2 h after. |
| FR-D-03 | A new market or a status change on any of the 6 venues MUST become an item within its max delay (S14). |
| FR-D-04 | Tank MUST capture every own post of the X accounts in §4.3 that the account's public profile shows, with author, complete text, publication time and link, together with the posts it quotes, replies to or links, each with its author, link, time and text. Reposts and replies to other accounts are not captured: a signed-out profile does not show them. When more posts appear between two reads than a profile shows, Tank marks the gap and the source as degraded. |
| FR-D-05 | Tank MUST use only free data sources; the one paid reader is the Apify actor that reads X (D3). |
| FR-D-06 | News, GitHub commits and X posts of founders, C-level and the other accounts of §4.3 MUST go to the full analysis when they are about crypto — crypto assets, exchanges, regulation, or a project of the universe — and are kept with the reason for review otherwise. The other sources and the organization accounts always go to the full analysis. (How the check works: 03 §3.1.) |

### 6.2 Events

| ID | Requirement |
|---|---|
| FR-E-01 | Every fact Tank states MUST be traceable to a verbatim quote of its source; a fact without a quote is dropped. |
| FR-E-02 | News that repeats or develops an event Tank received news about in the last 3 days MUST join that event's analysis — at once, even while the analysis is still running — and never start a second one; the time Tank first knew about the event never moves later. |
| FR-E-03 | For every new item Tank MUST determine when the specific fact or stage became public by checking both stored Tank history and the public internet, including for HIGH-certainty sources. The fast step does this with what the brief and one or two searches show; the research completes it. It MUST distinguish an earlier plan from a newly confirmed launch or expansion, record the earlier sources and dates, and grade freshness by the time from that public appearance until Tank saw it: FRESH ≤ 1 h, NORMAL ≤ 4 h, MEDIUM ≤ 8 h, POOR ≤ 24 h, OLD beyond; STALE when the fact was known before and nothing in the item is new. |
| FR-E-04 | Each event MUST report its stage and whether that stage is verified: rumor → proposed → approved → signed → deployed → live → money flowing; for an integration between two parties: compatible → in development → built → submitted → approved → live → material usage → economic flow. Code or documentation published by one side alone never counts as more than "built". An official announcement that something will be done counts as approved; it is not deployed or live until that is shown. |
| FR-E-05 | For every new fact Tank MUST judge its certainty as defined in §1.1: HIGH (an official source, or a fact Tank observes itself), MEDIUM (likely true, not proven) or LOW (implausible, or an unknown author). A MEDIUM fact gets one immediate check of the official sources and Tank never waits for confirmation: found → HIGH; not found → it goes on as MEDIUM. An official denial cancels the event. |
| FR-E-06 | When analyzing an item or an event, Tank MUST check what it has already collected and, when the item alone does not settle a fact, look it up: search the web and read official pages. (How: 03 §3.2.) |
| FR-E-07 | With every new item that starts an analysis Tank MUST give the analyst a brief of what it already knows, so that nothing has to be searched for before the first card: the project the item is possibly about, up to 5 open events and up to 5 recent items about it, the newest exchange balances and the next unlock of its token, its price and its 24 h move. The project comes from a text match and is labelled as a guess. A missing price or a slow market database never delays or fails the analysis: the brief says that the figure is missing and why. |

### 6.3 Event grading

| ID | Requirement |
|---|---|
| FR-M-01 | The level MUST be explained in words: one sentence on the card, and a reason in the report. Tank shows no numeric score. |
| FR-M-02 | Each event MUST be classed LOW, MATERIAL, MAJOR or STRUCTURAL SHOCK by the analyst's judgment of how much it really matters for the market and the affected tokens. The classes and examples below guide that judgment; they are not a closed list. The fast step judges it by indirect signs; the research recomputes it from what it established (FR-A-10). Tank keeps the class the analyst sets and never changes it. |

**Classes (FR-M-02).** The class answers one question: how much does this event really matter for the market and for the tokens it touches? It is judged from the actual consequence — what changes for the token's holders, users, supply or demand, how large that is against the token, how soon and how surely it arrives, and how much of it was already public or expected — not from whether the event fits a listed kind. The examples show what each class looks like; the lists are open. An event of a kind not listed belongs to whichever class its real significance warrants, and an event of a listed kind whose actual consequence is small belongs to a lower class.

| Class | What it means | Examples — an open list |
|---|---|---|
| STRUCTURAL SHOCK | It changes for good who can or must hold the token, or its supply | A permanent change to the supply; a mechanical buying flow starts — buyback, ETF creations, index inclusion; capital that could not hold the token gets access; the token's network becomes required infrastructure for a large system; a regulator permits what was blocked or unclear; a major asset becomes eligible for custody, collateral, clearing or settlement on it. The Clearing House partners with Quant on on-chain money, 24 Sep 2026 |
| MAJOR | A new fact that substantially changes the outlook of a token of the universe | Listing or delisting on Binance, Coinbase, OKX, Bybit, Kraken or Robinhood; integration or partnership with a large company, bank, asset manager, market infrastructure or major exchange; launch of a new version, chain or product, or a live product reaching new markets; a change to the token's economics — fee switch, buyback, burn, staking, emissions — decided or put to a binding vote; a regulator's decision, or an ETF/ETP filing, naming the token or its project; a hack, exploit, outage or depeg; a disclosed sale or purchase of the token by the project's treasury, foundation or team. Sam Altman: "We will integrate WLD and OpenAI"; @tier10k: "Robinhood to list LIT", not yet verified (the card says what is not verified) |
| MATERIAL | Concerns a universe token or crypto markets as a whole, with a real but smaller consequence | A proposal still to be decided, a small partnership or integration, a minor product update, a proposed rule. Aave proposal to onboard USAT, vote until 18 Oct 2026; CFTC proposed rule of 13 Oct 2026 |
| LOW | No universe token is concerned, there is no new fact, or the consequence is negligible | FinCEN special measure against the A7 network's sub-agents; Bybit lists DNAUSDT |

### 6.4 Market truth

| ID | Requirement |
|---|---|
| FR-T-01 | Tank MUST read every market metric by its documented meaning on each venue (units, which side, what it counts); when a venue changes a field, the documentation is updated. |
| FR-T-02 | Tank MUST measure over the last 15 min, 1 h, 4 h, 24 h and since the event, all against one fixed analysis time. |
| FR-T-03 | Spot buying and selling MUST be shown per venue and combined, with how many venues agree and how much traded volume sits on the agreeing venues, and classed as broad, concentrated in one venue, divergent, or insufficient data. One venue's flow is never presented as market-wide. |
| FR-T-04 | A statement that buying or selling strengthened or weakened between periods MUST compare the same set of venues; otherwise the card says the comparison is not like-for-like and makes no trend claim. |
| FR-T-05 | Open interest MUST be shown in token units and split into new positions versus price effect; open interest in dollars is never shown alone. |
| FR-T-06 | Funding MUST be shown per venue, settled and current estimate separately, never averaged across venues. |
| FR-T-07 | Liquidation figures MUST say whether they are complete or a sample; only complete figures are shown as totals. |
| FR-T-08 | Tank MUST measure liquidity: spread, order-book depth near the price, the price impact of buying $100k, $1m and $5m (scaled down for small tokens), how quickly bids refill after selling, how far price moves per unit of net buying, sudden liquidity collapse, and volatility compression. |
| FR-T-09 | Tank MUST show the token's move raw, net of BTC and ETH, against its sector, relative to its own volatility, and since the event (separately from rolling 24 h figures). |
| FR-T-10 | Tank MUST show how large the move since the event is against the token's own normal moves, so that the analyst can judge how much of the event is already in the price. |
| FR-T-11 | Tank MUST name what is moving the price — spot-led accumulation, organic mixed, perp-led chase, short squeeze, sell-side absorption, passive spot absorption, distribution, price markup without new positions, liquidity vacuum, real venue fragmentation, or unknown — with 2–3 decisive facts. When price rises while spot selling dominates, it MUST weigh perp-led markup, passive absorption, liquidity vacuum and fragmentation, and keep unresolved alternatives visible. |
| FR-T-12 | Each analysis MUST carry a data confidence — high, medium or low — and name its weakest input as the main unknown. (03 §5.10.) |
| FR-T-13 | Tank MUST show supply context: exchange balances where public wallet lists exist (Binance, OKX), upcoming unlocks (an unlock is potential supply, never a sale), lending utilization, and stablecoin supply on the event's chain; missing items show "n/a" with the reason. |
| FR-T-14 | Market Truth and all market data MUST be available to the research of every event that has a card, and of every event of level MATERIAL or higher, for any registered token, without anything else having been recorded first. Tank assumes no direction of the event: whether the move agrees with the news is judged by the analyst. |

### 6.5 Cards, research and watching

| ID | Requirement |
|---|---|
| FR-A-01 | Tank never acts and gives no automatic trading signal. The recommendation for the investor is written by the analyst in the report, in free form, with its reasons and what would change it. |
| FR-A-03 | One short card (§7.1), the same shape for every level. MAJOR and SHOCK events MUST get one, also when their certainty is LOW: the card then says plainly that it is unconfirmed. A MATERIAL event gets one only when the analyst names a concrete lead; "the scale could not be calculated" is not a lead. A LOW event, a fact that was already known with nothing new in it (STALE) and a denied event get none. The card is sent without waiting for any calculation, and Tank tells the analyst whether it was sent and, if not, why. |
| FR-A-04 | A later fact about an event that already has a card MUST give an update — the same short shape, marked as an update, as a reply in the card's thread — only when something material changed since the reader was last told, by a card, by the report or by a finding that told a drop to LOW: a higher level, a higher verified stage, a denial or invalidation, a resolved milestone, or a new fact that is fatal for the event. At most one per event per 15 min; a denial is always sent, at once. Repeated coverage gives no update. An update promises no report and starts no second research. The report and the findings are not cards, and these rules do not apply to them. |
| FR-A-05 | A card MUST follow §7.1: about five lines that are read in 10 seconds. Tank caps the length of every text and says itself what is unproven when the analyst does not; there are no scores, no tables and no fields that are usually empty. |
| FR-A-06 | Every card and report MUST follow the hard rules in §8. The reviewer checks them in the daily review (V0-H). |
| FR-A-07 | Every card version MUST be kept unchanged with the evidence it was based on and its delivery status. |
| FR-A-09 | The analyst MAY schedule one future review of a concrete unresolved question using the existing event-monitoring mechanism. The review needs a question, due time and expiry (48 h when none is given, 1–168 h); it must not invent an announced product milestone. It fires once, may be cancelled, and returns to the event's analyst without requiring a token or market data. Further reviews require explicit new scheduling. Original discovery/publication times remain unchanged. A review, like every other wake-up the analyst arms, is accepted only after the first card of the event has been delivered (FR-A-12). |
| FR-A-10 | Right after the first card of an event is delivered to Telegram, Tank MUST ask the event's analyst, in the same session and exactly once per event, for a deep research of the event: within about half an hour the most detailed verified report it can prepare, such that an investor can make a weighed decision. The first card and its speed limits (§9) are not changed by this. The analyst first writes its own list of the questions an expert on this token and this kind of event would ask, then answers them and these mandatory questions, each answer short: (a) what exactly happened according to the primary sources of both sides, and if the counterparty is silent, that it is silent and what this means; (b) how big it is in numbers against the token's market cap, revenue, volume or supply, with the calculation, and which input is missing when a number cannot be obtained; (c) by what mechanism it reaches the token and its holders; (d) who else wins or loses — suppliers, partners, competitors, execution venues and their tokens — and by what mechanism, or that no other winner or loser is credible; (e) what the market already knew, how price and flows moved before and after the news and, when the data allows, who traded before the news; (f) what is still unknown, and how and when it will be resolved; (g) a plain verdict: important or not, and why. A recommendation for the investor in free form follows. The report states the level recomputed from what the research established, with a short reason and, when it differs from the card, "was X, now Y"; when the first card was wrong or misleading, the report says so plainly. The report MUST reach "Tank Alerts" as exactly one short message that replies to the first delivered card, once per event: the level with its reason, what the card got wrong, the verdict and the recommendation. When the level is LOW, the message has only the level with its reason and what the card got wrong. The full report, with all details, goes to "Tank Ops" as a text file. It names what is not verified and what the analyst will watch. The analyst is told to publish it no later than 25 min after the research started, even if incomplete; Tank ends the research 30 min after it started; all continuations of one research together take at most 45 min. The card promised a report, so a research that ended without one is followed by exactly one short final turn of 5 min in which the analyst publishes what it has and says what was not verified; there is no further retry. A research that fails twice on errors keeps its conversation and gets the same final turn after a pause of 5 min. When the research of a first card delivered in the last 24 h was lost altogether, for example because Tank was rolled back to an earlier release in between, Tank asks for it again. The analyst is told these times and reads the clock itself. A reader's question MUST NOT wait for the research: Tank ends the running research turn within seconds, answers first, and continues the research afterwards in the time that is left, unless the report is already published. Another message of the same event — a new source, a fired condition, a milestone — does the same at most twice per research; after that it waits for the end of the research. When the event is merged into another before its report was published, the surviving event gets the research unless it had one, and the report replies to the surviving event's card or, when it has none, to the card of the merged event. |
| FR-A-11 | After the report, and in every wake-up turn, the analyst MAY send a finding: free text as a reply to the first delivered card. It is one short message and is sent only for a new fact that changes the verdict or the recommendation. A price move by itself, a repeat of what the reader already has, or "nothing has changed" is not a finding: such a turn sends nothing. When the level has dropped to LOW, one finding tells it to the reader, and Tank writes the old and the new level on it; after the reader has been told LOW, Tank refuses further findings while the level stays LOW. A reply of a reader to the report or to a finding continues the same session (FR-P-03). The report and findings are refused while no card of the event has been delivered. |
| FR-A-12 | The analyst decides whether an event must be watched after its first card and arms the wake-ups itself: one-shot market conditions, one timed review (FR-A-09), and one recurring wake schedule per event — an interval of at least 20 min and a question, with a lifetime of 48 h when none is given (1–168 h). A new schedule replaces the previous one; the analyst can switch it off; it ends at its expiry and when the event is closed, invalidated or merged. Every tick wakes the event's session with the stored question, unless the session is working or has a message waiting: such a tick is skipped, not queued. Conditions, reviews and the schedule are refused until the first card of the event has been delivered, so nothing is armed while the first card is being prepared; the announced milestone of an event is not such a wake-up and can be recorded at any time. Two wakes of a schedule are never closer than its interval, and a schedule that ends takes its waiting wake along. Research and scheduled wakes MUST never delay the work on another event: they have the lowest priority, and at least one of the analyst's places is always kept for other work (§9); among themselves a scheduled wake goes before a waiting research. A scheduled wake is ended by Tank 10 min after it started, and earlier when a more urgent message of the same event arrives; it is not continued, the next tick asks again. When an event is merged into another, its waiting wakes are dropped; a finding of the surviving event replies to its own first card or, when it has none, to the card of the merged event. |

### 6.6 Operations

| ID | Requirement |
|---|---|
| FR-P-00 | "Tank Alerts" receives important information only: the cards allowed by the publication rules, one short message with the result of the research per card (FR-A-10), findings that change the verdict or the recommendation (FR-A-11), and answers to readers' questions. Everything else, the full report included, goes to "Tank Ops" or is only stored. |
| FR-P-01 | Tank MUST notify "Tank Ops" when a card cannot be delivered (§7.2). |
| FR-P-02 | Tank MUST send a daily heartbeat to "Tank Ops" at 08:00 UTC: cards delivered in the last 24 h, tokens under close market watch, the analysis backlog (queued and running) and how long the oldest queued work has waited (an agent turn held back by the running-session cap waits from when it was first held back, not from when it is next scheduled), LLM spending since 00:00 UTC (calls without a reported cost counted separately, never as zero), the number of processing cards that could not be delivered or updated, every source feed with at least 10% failed reads among its last 50 reads, with its failed count, and the free space of the data disk, marked LOW DISK SPACE below 10 GiB. It MUST also say when aged data is no longer deleted: the daily PostgreSQL cleanup last finished before yesterday or never, or ClickHouse has stopped deleting; nothing is said while both work. |
| FR-P-03 | A reply in "Tank Alerts" or "Tank Ops" to a Tank message about an event or a material that an agent handled — a card, an answer, the research report or a finding — MUST continue that agent's session, with all its messages, files and history; the agent's answer MUST come back as a reply in the same chat. After an update of the sandbox environment (image or configuration) the session still continues with all its messages and history, but in a fresh sandbox, also when the update or a restart interrupted the session while its sandbox was being allocated or left the record of that sandbox unreadable: sandbox files, installed packages and the browser profile from earlier turns are not carried over (session outputs and memory stores are kept, and reader files attached to the session are written again), and the agent is told so once, best-effort. When no session can be continued (the material never reached an agent, or the session is closed), Tank MUST reply only with the reason; Tank never answers in the agent's place. When Tank gives up on such a reply after repeated errors, before the agent received it, Tank MUST say so in the same chat and ask the reader to send it again. |
| FR-P-04 | An agent session MUST stay open for at least 7 days after its last message, and longer while something keeps it alive: an armed watch condition, unfinished work, a delivered card or a reader's question. |
| FR-P-05 | Tank MUST alarm "Tank Ops" when the analyst stops working while work waits for it: a material or other message has waited for the agent for ⚙15 min, or an agent session has been working on a message for 15 min with no agent model call in that time. One stall gives one alarm, with the number of waiting messages, how long the oldest has waited, the sessions at work and the agent model calls in the window; a later stall after recovery alarms again. |

---

## 7. Outputs

### 7.1 Telegram card

One Telegram thread per event. The first card and every update have one short shape for every level, in English like all texts for the reader:

```
<SHOCK | MAJOR | MATERIAL>[, unconfirmed] · <Token (TICKER), …> · <type of source>[ · <N> days old]
<what happened>
Why it matters: <one sentence>
Not confirmed: <what is not>                       ← whenever something is open
<source link> · <time of the fact> · deep report in about 30 minutes
```

A card about something unproven always says so in the line `Not confirmed`, also when the analyst gave no text for it: it is left out only when a verified source states the fact and nothing is open. For an X post the source link names the account. A card about news that is old by its freshness says in the header how many days ago the fact became public, so nobody takes it for a new one.

An update starts with `UPDATE` (a denial with `UPDATE · DENIED`), says what changed, and its last line promises no report. The short result of the research and the findings are free text under the same card (FR-A-10–11).

### 7.2 "Tank Ops" notices

"Tank Ops" receives exactly these seven notices, and the proposals to change a token fact sheet, which an administrator approves there:

| Notice | When | What it contains |
|---|---|---|
| ITEM PROGRESS | Every new unique material, whatever happens to it | One card per material, sent once and then edited in place as the material moves on: the material and its source link, the filter result, what the agent decided (no event, the event and its level), whether a card went to "Tank Alerts" and, if not, why. A rejection by the filter or the agent, an error and an expired step are shown on the same card. It changes regardless of whether anything is published in "Tank Alerts". |
| ENTRY ERRORS | A source poll returned entries Tank could not turn into a material: no identifier or link, an entry that does not match the source's format, a damaged feed document, a tracked Snapshot proposal missing from the answer, an X profile that could not be read, an X collection run that Apify answered with an HTTP error | One message per poll with all its new broken entries; each broken entry is reported only once, however often the source repeats it. An HTTP error is shown in full, with credentials removed and nothing else cut. For an X profile, or a post that a new X post quotes, replies to or links, that X answered with an HTTP error: the address read and, for each of the three attempts, the HTTP status, every response header and the whole response body. For a failed X collection run: Apify's HTTP status, every header and its whole error response. When this does not fit one Telegram message, the message is a short summary and the full text is attached to it as a file. An X account is reported once, whatever HTTP status it fails with later; a referenced post once per post; a failed collection run once per failure episode and status, again after a successful run or when the status changes. |
| DELIVERY FAILED | A card or update for "Tank Alerts" was not delivered after 5 attempts | The card and its version; the material's processing card shows the same failure. A notice that itself fails to reach "Tank Ops" creates no further notice. |
| HEARTBEAT | Daily at 08:00 UTC | The figures of FR-P-02. |
| AGENT STALL | The analyst stopped working while work waits for it (FR-P-05) | How many messages wait for the agent and since when, how many sessions are at work, how many agent model calls were made in the window, and which condition fired. Sent once per stall. |
| FULL REPORT | The analyst published the report of an event (FR-A-10) | The event and its level, and the complete report as a text file. Once per event. |
| MESSAGE NOT HANDLED | The analyst failed on a message that belongs to no material: a fired watch, a milestone, the research after the first card or a scheduled wake | Which kind of message, the event and the class of the error. A failure on a material is shown on its ITEM PROGRESS card. |

A reply in "Tank Ops" to the card of a material or to the full report reaches the agent that handled it (FR-P-03); a reply to a notice that concerns no material, such as the heartbeat, gets a short explanation.

### 7.3 Evidence

Every card version can be reproduced from what Tank stored with it: the source items and quotes, and the settings and analysis versions used.

### 7.4 Review

The reviewer can: list cards and updates for a period; open a card with its versions, evidence and delivery status. The judgments (a catch, late, a false alarm, noise, a miss) are kept in the reviewer's own notes: Tank stores no labels and computes no metrics. (Commands: 02 §9.)

---

## 8. Hard rules

1. One venue's net flow is never presented as market-wide buying or selling.
2. Volume, TVL or usage is never presented as value reaching the token.
3. Open interest in dollars is never presented as new positions.
4. Compatibility or code evidence is never presented as approval, launch or adoption.
5. A proposal is never presented as implementation.
6. Old news is never presented as new.
7. High volume is never called accumulation without checking who was aggressive and how price responded.
8. Price rising while spot selling dominates is never automatically called weakness or bullish absorption.
9. Missing data is never shown as zero; excluded venues are named with the reason.
10. A trend between periods is claimed only on the same set of venues.
11. Figures that measure different things are never combined; funding is never averaged; sampled liquidations are never shown as totals.
12. No probabilities.
13. "Unknown" is a valid answer.
14. Every card is timestamped, unchanged after sending, and reproducible from its evidence.
15. A token is identified by its project, never by ticker alone.
16. An unverified fact is never presented as verified.

---

## 9. Quality and constraints

| Area | Requirement |
|---|---|
| Availability | Tank runs continuously, ≥ 99% of each month; nothing it has read is lost on restart. |
| Speed | New item → first card within 8 min (95% of the items that get one); update ≤ 60 s after a decisive condition fires (after the event's current analysis step, if one is running); delivery ≤ 10 s. When analysis falls behind, official sources and work on MAJOR+ events go first; news, GitHub commits and posts of the other X accounts wait. The research after the first card (≤ 30 min in one go and ≤ 45 min in all, report asked for within 25 min) and scheduled wakes (≤ 10 min) come last of all: four sessions work at once, and such background work never holds more than three of the four places, so the work on another event is never kept waiting by it; what may interrupt a research is in FR-A-10. |
| Time | All times in UTC. |
| Cost | Data sources free, except the Apify runs that read X (D3, billed per run); the analysis model runs on the operator's ChatGPT subscription; web search is billed by Firecrawl (D9); the only other paid call is the filter and routing model, whose provider reports no cost, so Tank records its usage with the cost unknown (03 §3.1). Token and spending limits are out of V0 scope. |
| Safety | Tank only reads data; it holds no exchange credentials and cannot trade or move funds. |
| History kept | Events with their facts and quotes, cards, delivery records and the analyses behind cards: permanently. Minute-level market history of the universe, open interest, funding and liquidations: permanently. Single trades: 30 days, and permanently around major events. Order-book summaries: 72 hours, removed by whole days, so up to 96. Analyses that no card used, and the working conversation of the analyst after its session is closed: 90 days. |
| Auditability | The content of a card, the facts and quotes of an event and the analyses behind cards are never edited: a correction is a new card, a new fact or a new analysis. Only states change in place, such as the delivery status of a card or the current grade of an event; every grade remains readable in the readings it was given in. |
| Failures | No silent fallbacks: when something Tank depends on fails, it waits and retries; it never switches on its own to a broader, cheaper or rougher way of working. Missing data is shown as n/a with the reason. |

---

## 10. Acceptance

| Checkpoint | Pass condition |
|---|---|
| V0-A Sources | All 34 sources and both market-data paths run unattended 72 h with < 1% failed reads per source; the X list holds exactly the 86 accounts of §4.3; every metric of 03 §2.10 passes its meaning check; the kept minute history is complete for 5 tokens × 7 days. |
| V0-B Events | On 200 labeled items from S01–S34 (≥ 30 repeats of a known event, ≥ 10 across different sources): repeats and developments join their event's analysis with precision and recall ≥ 0.90 (FR-E-02); ≥ 95% of the items labeled as about crypto reach the full analysis (FR-D-06); first-known times correct; Tank's freshness grade matches the reviewer's on ≥ 90% of items; no state overstated. |
| V0-C Grading | The 27 test cases of 03 §11.3 pass; no proposed event is graded STRUCTURAL SHOCK. |
| V0-D Research | The report of the CoW case names CoW as a winner on execution; the World and Ondo reports do not claim value for the token without a mechanism; every report has the size in numbers with the calculation, or names the missing input. |
| V0-E Market truth | The formula checks of 03 §11.4 pass; the QNT 26 Sep window is recognized as price markup without new positions; the ONDO 24 Sep window as new positions and never spot-led; the WLD 16 Oct case reproduces: spot selling in 1 h and 4 h with buy share < 50%, sell side carrying most volume with Kraken as a small buying venue, open positions +8.18% ± 0.5 pp in 4 h on Binance + Bybit, perp-led with absorption unresolved. |
| V0-F Market truth extended | Depth and price impact on ≥ 3 venues for ≥ 10 tokens; bid refill and price-per-flow measured on the first three selling bursts recorded for universe tokens; venue lead-lag on all major test cases; supply context shown or "n/a" with reason. |
| V0-G End to end | A live event goes from source to Telegram card with no manual step, within §9 speed limits, and the delivery is recorded. |
| V0-H Shadow operation | 14 days continuous; every card frozen and reviewed daily; weekly miss review; S1–S9 measured. |

Shadow-mode success criteria (V0-H):

| # | Criterion | Target |
|---|---|---|
| S1 | Median time from first public appearance to Tank knowing (sources S01–S24) / from Tank knowing to first card sent | ≤ 2 min / ≤ 8 min |
| S2 | Cards on facts that were known before, with nothing new | 0 |
| S3 | States or verification overstated | 0 |
| S4 | New-position claims based on dollar open interest | 0 |
| S5 | Accumulation claims without flow and price-response checks | 0 |
| S6 | First cards followed by a report | ≥ 95% |
| S7 | Reports where the reviewer finds a claim without a source or an unmarked guess | 0 |
| S8 | Cards for LOW events; cards labeled NOISE | 0; ≤ 20% |
| S9 | Cards with evidence, delivery record and reproducible verdict | 100% |

---

## 11. Not in the MVP

Social/narrative scoring (virality, community spread); persistent narrative tracking; synthetic counterfactual repricing models; learned event or divergence patterns; calibrated probabilities; automatic feature discovery and self-review; options data; any order execution; automatic changes to Tank's own rules or categories.

---

## 12. Product decisions

| # | Decision |
|---|---|
| D1 | Alerts go to Telegram: "Tank Alerts" for cards, "Tank Ops" for operations. |
| D2 | Only free data sources are used; X is read through a paid Apify actor (D3). |
| D3 | X is read through an Apify actor that opens the accounts' public profile pages signed out: no X account, session or paid X API. Apify bills each run. The terms-of-service risk of reading X's public web pages is accepted. |
| D4 | Tank recommends in words and never acts: the analyst writes the recommendation, the operator decides. |
| D5 | The universe is the 22 tokens of §4.1; it changes only by explicit decision. |
| D6 | Rule settings in 03 §12 change only at a checkpoint, as a recorded configuration change, and are re-tested on cases that did not motivate the change. |
| D7 | The analysis model runs on the operator's ChatGPT subscription (Codex sign-in, no API key). Token and spending limits are out of V0 scope. |
| D8 | One event, one analysis: the first item starts it, and every later item that repeats or develops the event within 3 days, every fired condition, every milestone, the research after its first card and every scheduled wake joins it, even while it is running. |
| D9 | The agents' web search uses Firecrawl, a paid service with an API key. Every search costs credits of the operator's plan; no other search engine is used. |


## Addendum: Token research context and approvals (2026-11-11)

Each registered token has a research fact sheet kept exclusively in PostgreSQL and mounted as a read-only Markdown file in every new analyst sandbox; a missing fact sheet is an empty file. Once an agent identifies which tokens a news item materially affects, it must read those files before assessing the news.

Agents may propose editing a token fact sheet only when significant verified news changes previously recorded facts. The replacement must remove stale claims, substitute current verified information, and preserve structure. Agents must never append sections or extra research automatically; explicit user follow-ups may authorize expansions. A proposal does not change data until a Tank Ops administrator approves it from a message showing a one-sentence explanation, a GitHub-style visual diff and Approve/Agree buttons. A stale proposal must fail without merging or applying changes. New sessions receive approved revisions; active sessions keep their original snapshots.
