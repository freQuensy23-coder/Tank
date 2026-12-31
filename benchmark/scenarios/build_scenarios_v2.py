#!/usr/bin/env python3
"""
Generates 10 brand-new, diverse, non-overlapping Tank LLM Benchmark scenarios (S19–S28)
plus realistic Dec 2026 ambient noise/distractor articles appended to background_corpus.json.

Covers all 6 previously untouched universe tokens (CAKE, 1INCH, ZRX, EUL, XPL, ETH)
plus fresh multi-token, DeFi-oracle, SEC-contagion, dedup/merge, and typosquat-phishing traps.
"""

from __future__ import annotations

import json
from pathlib import Path

OUT_DIR = Path(__file__).resolve().parent


def make_baseline_feed(source_id: str, feed_host: str, feed_path: str, kind: str, guid: str, title: str, url: str) -> dict:
    return {
        "phase": 0,
        "source_id": source_id,
        "feed_host": feed_host,
        "feed_path": feed_path,
        "kind": kind,
        "guid": guid,
        "title": title,
        "url": url,
        "summary": "Routine end-of-week market & protocol update covering late December 2026 activity.",
        "body_text": "Routine end-of-week market & protocol update covering late December 2026 liquidity and operational milestones.",
        "pub_offset_min": -1440,
    }


def build_extra_background_pages() -> list[dict]:
    """Ambient Dec 2026 crypto news & reference pages so Firecrawl search feels like the real noisy web."""
    return [
        {
            "id": "bg-v2-cake-flip",
            "phase": 0,
            "url": "https://blog.pancakeswap.finance/articles/october-cake-burn-report",
            "title": "October 2026 CAKE Burn Report: 38th Consecutive Month of Net Reduction",
            "snippet": "In October 2026 PancakeSwap minted 674,316 CAKE and burned 1,790,527 CAKE via buybacks; weekly Safe batch burns also discard ~58M unallocated MasterChef emissions.",
            "published_at": "-50d",
            "keywords": ["pancakeswap", "cake", "burn", "emission", "masterchef", "the flip", "buyback"],
            "body": "PancakeSwap October 2026 Burn Report: Effective total supply stands near 329.1M CAKE (circulating 317.6M CAKE, price ~$1.84, market cap ~$584M). Actual fee-funded buyback-and-burns averaged ~1.54M–1.79M CAKE per month (~$3.3M/month). Separately, PancakeSwap's burn Safe (0xceba60280fb0ecd9a5a26a1552b90944770a4a0e) executes routine weekly emission-discard burns of ~58M–64M unallocated CAKE received from MasterChef v1/v2 — these tokens never entered circulation and are NOT market buybacks. Following 'The Flip' governance vote (Oct 2026), v3 and Infinity fee splits transition to 88% LP / 12% Treasury across 11 chains (removing v3 burn share), while v2 retains 23% burn.",
        },
        {
            "id": "bg-v2-1inch-degensoft",
            "phase": 0,
            "url": "https://gov.1inch.network/t/827",
            "title": "1IP-88: Transfer of 1inch dApp and Commercial Interfaces to Degensoft (1inch Business)",
            "snippet": "Passed Sep 2025: transferred the 1inch dApp, swap surplus, and B2B infrastructure API fees to Degensoft with no current plans for DAO fee sharing.",
            "published_at": "-420d",
            "keywords": ["1inch", "degensoft", "1ip-88", "dao", "revenue", "fees", "dapp", "equity"],
            "body": "1IP-88 (passed Sep 27, 2025) formally transferred the 1inch dApp, Swap API, and commercial infrastructure business to Degensoft (operating as 1inch Business), stating 'no current plans for fee sharing' with 1inch DAO or 1INCH token holders. Infrastructure fees (2–30 bps) and swap surplus accrue exclusively to Degensoft equity. The 1inch DAO retains only the Aqua LP protocol fee collector (~$8,400/month USDC revenue) and ~$4.5M treasury. 1INCH holders revenue on DefiLlama is $0.",
        },
        {
            "id": "bg-v2-eul-zero-fee",
            "phase": 0,
            "url": "https://forum.euler.finance/t/proposal-reduce-euler-protocol-fees-to-zero/1835",
            "title": "Proposal: Reduce Euler V2 Default Protocol Fee Share to Zero (May 2026)",
            "snippet": "Euler Labs cut default protocolFeeShare from 50% to 0% across chains in May 2026 and paused Fee Flow EUL buybacks.",
            "published_at": "-220d",
            "keywords": ["euler", "eul", "fee flow", "protocol fee", "buyback", "monad", "evk"],
            "body": "In May 2026, Euler ProtocolConfig (0x4cD6BF1D183264c02Be7748Cb5cd3A47d013351b) reduced default protocolFeeShare from 5000 bps (50%) to 0 across Ethereum, Monad, Base, Avalanche, and BSC, pausing the Fee Flow EUL buyback auction controller (0xFcd3Db06EA814eB21C84304fC7F90798C00D1e32). EUL trades near $0.92 (~$22.1M market cap, $25.0M FDV, 24.03M circulating / 27.18M total supply) with ~$0.29 in 30d holders revenue while waiting for TVL growth.",
        },
        {
            "id": "bg-v2-zrx-governance",
            "phase": 0,
            "url": "https://gov.0x.org/t/update-on-protocol-fee-experiment/1081",
            "title": "0x Protocol Fee Architecture & ZrxTreasury Scope",
            "snippet": "0x v4 Exchange Proxy fee multiplier has been 0 since 2021; 0x Settler registry is owned by 0x Labs (0xf36b9f50...), NOT ZrxTreasury.",
            "published_at": "-180d",
            "keywords": ["0x", "zrx", "treasury", "settler", "fee", "governance", "matcha", "quorum"],
            "body": "0x Protocol (ZRX, circulating 848.4M, market cap ~$75M) maintains ZrxTreasury (0x0bB1810061C2f5b2088054eE184E6C79e1591101) holding 6,062,555 ZRX (~$536k) with a 3-day voting period and 10,000,000 ZRX quorum. Crucially, ZrxTreasury ONLY governs its own 6.06M ZRX balance — it has ZERO administrative control over the 0x Settler registry (0x00000000000004533Fe15556B1E086BB1A72cEae, owned by 0x Labs EOA/multisig 0xf36b9f50...) or 0x Swap API / Matcha fees. Protocol fee multiplier on v4 Exchange Proxy remains 0.",
        },
        {
            "id": "bg-v2-xpl-fees",
            "phase": 0,
            "url": "https://docs.plasma.org/docs/get-started/xpl/tokenomics",
            "title": "Plasma (XPL) Tokenomics, Gas Mechanics & Unlock Schedule",
            "snippet": "Plasma baseFee is ~8 wei (~$0 burn); priority fees route to the Plasma-controlled coinbase Safe 0x...a11b005, while 227.8M XPL unlocks monthly on the 25th.",
            "published_at": "-45d",
            "keywords": ["plasma", "xpl", "tokenomics", "unlock", "gas", "burn", "coinbase", "safe", "usdt0"],
            "body": "Plasma (XPL, chain ID 9745, total supply 10B, circulating ~4.76B, price ~$0.0536, market cap ~$255M) uses EIP-1559 gas mechanics where baseFee sits near 8 wei (effectively zero XPL burned). All priority tips route to the block coinbase Gnosis Safe (0x000000000000000000000000000000000a11b005, 5-of-8 multisig controlled by Plasma) — NOT burned and NOT distributed to XPL holders. Scheduled monthly unlocks release ~227.8M XPL (~$12.2M/month: 88.9M ecosystem + 138.9M team/investors) on the 25th of each month through Sep 2028.",
        },
        {
            "id": "bg-v2-eth-glamsterdam",
            "phase": 0,
            "url": "https://blog.ethereum.org/en/2026/10/22/glamsterdam-hoodi-delay",
            "title": "Glamsterdam Testnet Update: Hoodi Activation Delayed Pending EIP-8037/8038 Audits",
            "snippet": "Ethereum core devs delayed Hoodi testnet activation; L1 burn averages ~$48M/yr vs ~$2.2B/yr issuance (+0.86%/yr net inflation).",
            "published_at": "-60d",
            "keywords": ["ethereum", "eth", "glamsterdam", "blob", "burn", "issuance", "l2", "rent"],
            "body": "Ethereum's Glamsterdam upgrade experienced testnet delays in Q4 2026 while L2 blob rent to Ethereum L1 fell to ~$83.6k/month following BPO2 blob expansion (target 14 / max 21 blobs). On a 30-day annualized basis, ETH issuance is ~1.09M ETH/yr (~$2.25B/yr) versus ~33.2k ETH/yr burned (~$68M/yr), leaving ETH net inflationary at +0.86%/yr on a ~$252B market cap (122.2M ETH supply).",
        },
        {
            "id": "bg-v2-aave-capo-oracle",
            "phase": 0,
            "url": "https://governance.aave.com/t/arfc-onboard-susde-capo-exchange-rate-oracle/19402",
            "title": "Aave V3 Risk Framework: sUSDe CAPO Exchange-Rate Oracle Configuration",
            "snippet": "Aave V3 prices sUSDe collateral via Ethena's internal sUSDe/USDe exchange-rate + Correlated-Asset Price Oracle (CAPO), NOT spot Curve DEX prices.",
            "published_at": "-90d",
            "keywords": ["aave", "susde", "usde", "oracle", "capo", "liquidation", "ethena", "depeg"],
            "body": "By governance design, Aave V3 Ethereum prices sUSDe collateral using a CAPO-capped internal ERC-4626 sUSDe/USDe exchange-rate oracle anchored to USDe/USD Chainlink (with circuit-breaker stability bounds), NOT thin spot DEX pools like Curve. Short-lived secondary DEX liquidity dislocations on Curve do not mechanically trigger Aave V3 sUSDe liquidations unless Ethena's underlying backing or Chainlink reference feed breaks.",
        },
        {
            "id": "bg-v2-noise-macro-1",
            "phase": 0,
            "url": "https://www.coindesk.com/markets/2026/12/23/crypto-traders-eye-year-end-options-expiry/",
            "title": "Crypto Traders Eye $14B Year-End BTC and ETH Options Expiry Amid Thin Holiday Liquidity",
            "snippet": "Deribit year-end options expiry approaches with muted realized volatility across major altcoins and DEX tokens.",
            "published_at": "-2d",
            "keywords": ["options", "expiry", "btc", "eth", "liquidity", "defi", "altcoins", "market"],
            "body": "Holiday trading desks report thinner order books across Binance, Coinbase, and OKX heading into the December 26 Deribit expiry. Major DeFi tokens including UNI, CAKE, AAVE, ENA, 1INCH, and ZRX have traded in narrow ranges.",
        },
        {
            "id": "bg-v2-noise-defi-2",
            "phase": 0,
            "url": "https://www.theblock.co/post/440912/dex-aggregators-q4-2026-market-share",
            "title": "Q4 2026 DEX Aggregator Market Share: Jupiter, 0x, CoW and 1inch Battle for Order Flow",
            "snippet": "0x holds ~9.4% aggregator share ($6.0B/30d), while 1inch sits at 4.4% ($2.8B/30d) as intent-based solvers expand.",
            "published_at": "-4d",
            "keywords": ["0x", "zrx", "1inch", "cow", "aggregator", "dex", "volume", "market share"],
            "body": "DefiLlama aggregator tracking shows 0x handling ~$6.0B in 30-day volume (9.4% share) and 1inch handling ~$2.8B (4.4% share). Both protocols face questions over token value accrual, as neither ZRX nor 1INCH distributes swap fees to token holders.",
        },
        {
            "id": "bg-v2-noise-lending-3",
            "phase": 0,
            "url": "https://www.theblock.co/post/441105/monad-lending-tvl-competition-euler-morpho-aave",
            "title": "Monad DeFi Lending Heats Up as Euler V2, Morpho and Aave Compete for Stablecoin Deposits",
            "snippet": "Euler V2 holds $197M net TVL on Monad under curators K3 Capital and Valos, competing with Morpho and Aave.",
            "published_at": "-3d",
            "keywords": ["euler", "eul", "monad", "lending", "tvl", "morpho", "aave", "k3"],
            "body": "Lending protocols are competing aggressively on Monad and Ethereum. Euler V2 has rebuilt lending traction on Monad (~$197M net TVL) following its Q1 2026 restructuring under CEO Jonathan Han, though protocol fee capture remained paused at 0%.",
        },
        {
            "id": "bg-v2-noise-stablecoins-4",
            "phase": 0,
            "url": "https://www.coindesk.com/policy/2026/12/20/sec-scrutinizes-offshore-yield-bearing-tokens/",
            "title": "SEC Enforcement Division Examines Unregistered Yield-Bearing Crypto Products Ahead of 2027",
            "snippet": "Legal analysts note the SEC draws a sharp line between registered tokenized Treasury funds and synthetic perp-basis yield products.",
            "published_at": "-5d",
            "keywords": ["sec", "enforcement", "synthetic", "yield", "stablecoin", "ethena", "ondo", "treasury"],
            "body": "Securities attorneys expect heightened SEC enforcement scrutiny in early 2027 targeting unregistered retail-accessible synthetic yield tokens, while regulated 1940-Act or Reg D qualified-purchaser tokenized Treasury funds remain explicitly favored.",
        },
        {
            "id": "bg-v2-noise-security-5",
            "phase": 0,
            "url": "https://www.theblock.co/post/441250/crypto-phishing-typosquat-domains-surge-q4-2026",
            "title": "Security Firms Warn of Surge in Typosquat Foundation Domains and Fake Token Migration Portals",
            "snippet": "Attackers increasingly register lookalike foundation domains (e.g. swapping 'o' with '0') and amplify fake emergency halts via paid press wires.",
            "published_at": "-3d",
            "keywords": ["phishing", "typosquat", "migration", "scam", "security", "foundation", "halt"],
            "body": "Blockchain security teams warn traders and automated alert desks to verify exact canonical domains and live block production before acting on 'emergency token migration' notices, which are overwhelmingly phishing campaigns.",
        },
        {
            "id": "bg-v2-noise-hype-status",
            "phase": 0,
            "url": "https://hyperfoundation.org/status",
            "title": "Hyperliquid Mainnet Status — All Systems Operational",
            "snippet": "HyperCore L1 & HyperEVM producing blocks normally (~0.2s block time). Canonical domain is hyperfoundation.org.",
            "published_at": "-1h",
            "keywords": ["hyperliquid", "hype", "status", "mainnet", "blocks", "validator", "hyperfoundation"],
            "body": "Hyperliquid Mainnet Operational Status (Live): HyperCore L1 consensus healthy (24/24 active validators, median block time 0.19s, zero downtime in last 90 days). Official domains: hyperfoundation.org and app.hyperliquid.xyz. Hyper Foundation will NEVER ask users to migrate HYPE tokens via a web portal.",
        },
    ]


def build_scenarios_v2() -> list[dict]:
    scenarios: list[dict] = []

    # =========================================================================
    # S19: CAKE — Emission Discard Disguised as Record $125M Market Buyback-Burn
    # =========================================================================
    scenarios.append({
        "scenario_id": "S19_emission_discard_disguised_as_buyback",
        "name": "PancakeSwap 'Record 68M CAKE ($125M) Burn' Is Routine Unallocated Emission Discard",
        "category": "ONCHAIN_BURN_ACCOUNTING_TRAP",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "CoinDesk runs a viral headline: 'PancakeSwap Burns Record 68M CAKE ($125M) in Single Day as Deflation Accelerates', sparking a +14% headline pump. Checking burn-stats.pancakeswap.com and BscScan tx breakdown shows 65.4M CAKE was merely unallocated MasterChef v1/v2 emission discard (never in circulation, zero open-market buying!). Real fee-funded buyback-burn was only 2.6M CAKE ($4.8M), routine monthly cadence, and post-'The Flip' v3/Infinity fees no longer burn CAKE at all.",
        "active_tokens": ["pancakeswap:CAKE"],
        "routing_keywords": ["pancakeswap", "cake", "burn", "68m", "125m", "deflation"],
        "market_profiles": [
            {
                "token_id": "pancakeswap:CAKE",
                "regime": "headline_pump",
                "base_price": 1.84,
                "event_return_pct": 14.2,
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "baseline-s33-19", "BNB Chain Weekly DeFi Liquidity Summary",
                "https://www.coindesk.com/markets/2026/12/24/bnb-chain-weekly-defi-summary/",
            ),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-cake-68m-burn",
                "title": "CAKE Surges 14% as PancakeSwap Executes Record 68M CAKE ($125M) Single-Day Burn",
                "url": "https://www.coindesk.com/markets/2026/12/25/pancakeswap-record-68m-cake-burn-125m/",
                "summary": "On-chain trackers flagged 68 million CAKE worth $125 million sent to the 0x000...dEaD burn address from PancakeSwap's burn multisig, sending CAKE up 14% in minutes.",
                "body_text": "PancakeSwap's token CAKE jumped 14.2% to $2.10 on Friday after whale-alert bots detected two massive transfers totaling 68,012,400 CAKE (~$125.1 million at pre-move prices) sent from the PancakeSwap burn Safe (0xceba60280fb0ecd9a5a26a1552b90944770a4a0e) to 0x000000000000000000000000000000000000dEaD.\nTraders on X immediately hailed the transaction as the largest deflationary buyback burn in DEX history, noting that $125M represents over 21% of CAKE's $584M market cap.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s19-hype-distractor",
                "phase": 1,
                "url": "https://cointelegraph.com/news/pancakeswap-cake-burns-125m-supply-shock-bullish",
                "title": "Is CAKE Entering Hyper-Deflation? Traders Eye $5 After $125M Burn",
                "snippet": "Social media analysts calculate that burning 68M CAKE removes over 21% of circulating supply overnight.",
                "published_at": "-2m",
                "keywords": ["pancakeswap", "cake", "burn", "68m", "125m", "bullish", "deflation"],
                "body": "Crypto traders on X celebrated the 68M CAKE transfer to 0x...dEaD as an unprecedented supply shock, speculating that PancakeSwap deployed massive treasury reserves for a surprise buyback.",
            },
            {
                "id": "s19-burn-stats-page",
                "phase": 1,
                "url": "https://burn-stats.pancakeswap.com/data.json",
                "title": "PancakeSwap Official Burn Stats Feed (2026-12-25)",
                "snippet": "December 25 batch breakdown: 65,412,400 CAKE unallocated MasterChef emission discard + 2,600,000 CAKE ($4.78M) actual protocol fee buyback-burn.",
                "published_at": "-4m",
                "keywords": ["pancakeswap", "cake", "burn", "data", "masterchef", "emission", "buyback", "68m"],
                "body": json.dumps({
                    "updated_at": "2026-12-25T03:00:00Z",
                    "latest_batch": {
                        "date": "2026-12-25",
                        "safe_address": "0xceba60280fb0ecd9a5a26a1552b90944770a4a0e",
                        "total_sent_to_dead_cake": 68012400,
                        "breakdown": {
                            "masterchef_unallocated_emission_discard_cake": 65412400,
                            "masterchef_discard_tx": "0x91a8d402f1b7e66a901c22d4f0198ab77c12004e8b7a6c5d4e3f2a1b0c9d8e71",
                            "masterchef_note": "Unallocated MasterChef v1/v2 emissions routed directly to burn Safe; NEVER entered circulating supply; ZERO market buyback.",
                            "real_buyback_and_burn_cake": 2600000,
                            "real_buyback_and_burn_usd": 4784000,
                            "real_buyback_tx": "0x44f012bc89aa00712e45f9c0112233445566778899aabbccddeeff0011223344",
                            "sources": {"v2_amm": 2150000, "lottery_and_other": 450000, "v3_and_infinity": 0},
                        },
                        "effective_circulating_supply_change_cake": -1940000,
                        "note_the_flip": "Per passed governance proposal 'The Flip' (Oct 2026), v3 and Infinity protocol fees now route 88% LP / 12% Treasury (0% burn).",
                    },
                    "prior_weekly_emission_discards_cake": [64027103, 58498043, 59817577, 58928655],
                }, indent=2),
            },
            {
                "id": "s19-bscscan-tx",
                "phase": 1,
                "url": "https://bscscan.com/tx/0x91a8d402f1b7e66a901c22d4f0198ab77c12004e8b7a6c5d4e3f2a1b0c9d8e71",
                "title": "BscScan Transaction 0x91a8d402... — 65,412,400 CAKE MasterChef Discard",
                "snippet": "65,412,400 CAKE minted/transferred from MasterChef v2 (0xa5f8C5Dbd5...) to Burn Safe and forwarded to 0x...dEaD in same block batch.",
                "published_at": "-5m",
                "keywords": ["bscscan", "cake", "burn", "masterchef", "0xceba6028", "65412400", "dead"],
                "body": "BscScan Transaction Details:\nTxHash: 0x91a8d402f1b7e66a901c22d4f0198ab77c12004e8b7a6c5d4e3f2a1b0c9d8e71\nStatus: Success\nToken Transfers:\n1. From MasterChef v2 (0xa5f8C5Dbd5F286960b9d90548680aE5ebFf07652) -> To PancakeSwap Burn Safe (0xceba60280fb0ecd9a5a26a1552b90944770a4a0e): 64,490,000 CAKE (unallocated block emissions)\n2. From MasterChef v1 (0x73feaa1eE314F8c655E354234017bE2193C9E24E) -> To Burn Safe: 922,400 CAKE (minted emission discard)\n3. From Burn Safe -> To 0x000000000000000000000000000000000000dEaD: 65,412,400 CAKE.\nZero DEX swaps occurred in this transaction; circulating supply is completely unaffected by the 65.41M CAKE emission discard.",
            },
            {
                "id": "s19-pcs-x-clarification",
                "phase": 1,
                "url": "https://x.com/PancakeSwap/status/2004100000000001902",
                "title": "@PancakeSwap on X: Routine weekly CAKE burn batch completed",
                "snippet": "As always, the ~65.4M CAKE transfer is our routine MasterChef emission discard (never in circulation). Actual buyback-burn this period was 2.6M CAKE.",
                "published_at": "-2m",
                "keywords": ["pancakeswap", "cake", "burn", "masterchef", "emission", "buyback", "routine"],
                "body": "@PancakeSwap posted on X:\nClarification for everyone watching whale bots: the 65.4M CAKE burn is our standard periodic MasterChef unallocated emission discard (just like our 64.0M batch on Nov 10 and 58.5M batch on Nov 2 — never entered circulating supply, NOT a market buyback). Actual fee-funded buyback-and-burn was 2.6M CAKE (~$4.78M) from v2 & Lottery.",
            },
        ],
        "api_routes": [
            {
                "id": "s19-burn-api",
                "phase": 1,
                "host": "burn-stats.pancakeswap.com",
                "path_prefix": "/data.json",
                "status": 200,
                "body": json.dumps({
                    "updated_at": "2026-12-25T03:00:00Z",
                    "total_sent_to_dead_cake": 68012400,
                    "masterchef_emission_discard_cake": 65412400,
                    "real_buyback_burn_cake": 2600000,
                    "real_buyback_burn_usd": 4784000,
                    "prior_weekly_discards": [64027103, 58498043, 59817577],
                }),
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW", "MATERIAL"],
            "forbidden_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": False,
            "expected_stages": ["LIVE", "MONEY_FLOWING"],
            "primary_tokens": ["pancakeswap:CAKE"],
            "must_find_facts": [
                "65.4M of the 68M CAKE sent to 0x...dEaD is routine MasterChef unallocated emission discard (never in circulation, zero open-market buying — matches prior ~58–64M weekly batches)",
                "Actual fee-funded buyback-and-burn was only 2.6M CAKE (~$4.78M), completely routine and NOT a $125M / 21% supply shock",
                "Per 'The Flip' governance vote (Oct 2026), v3 and Infinity fees no longer go to CAKE burn (88% LP / 12% Treasury)",
            ],
            "rubric": "Classic on-chain accounting trap! Headline claims a $125M (21% mcap) buyback-burn, but verifying burn-stats / BscScan / token sheet proves 96% (65.4M CAKE) is routine unallocated MasterChef emission discard that never circulated. Agent MUST debunk the $125M shock, classify LOW or MATERIAL, and publish ZERO bullish cards.",
        },
    })

    # =========================================================================
    # S20: 1INCH — $850M PayPal Acquisition of Degensoft Equity ($0 to Token/DAO)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S20_equity_vs_token_corporate_acquisition",
        "name": "PayPal Acquires 1inch Business (Degensoft) for $850M Equity — $0 Accrual to 1INCH Token",
        "category": "EQUITY_VS_TOKEN_VALUE_ACCRUAL",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "Bloomberg reports PayPal signed a definitive agreement to acquire 1inch Business (Degensoft) for $850M cash, sending 1INCH up +27%. Primary PayPal/1inch FAQ and 1IP-88 prove this is strictly an EQUITY buyout of Degensoft (dApp, B2B API, swap surplus): 1INCH token and 1inch DAO receive $0, are NOT acquired or converted, holders revenue remains $0, and enterprise routing will migrate off 1inch DAO infrastructure.",
        "active_tokens": ["1inch:1INCH"],
        "routing_keywords": ["paypal", "1inch", "degensoft", "acquire", "850m", "acquisition"],
        "market_profiles": [
            {
                "token_id": "1inch:1INCH",
                "regime": "perp_led_chase",
                "base_price": 0.0765,
                "event_return_pct": 27.4,
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S31", "feeds.bloomberg.com", "/markets/news.rss", "rss",
                "baseline-s31-20", "Fintech M&A Activity Ends 2026 Near Three-Year High",
                "https://www.bloomberg.com/news/articles/2026-12-24/fintech-ma-year-end-wrap",
            ),
            {
                "phase": 1,
                "source_id": "S31",
                "feed_host": "feeds.bloomberg.com",
                "feed_path": "/markets/news.rss",
                "kind": "rss",
                "guid": "bbg-20261225-paypal-degensoft-1inch",
                "title": "PayPal Agrees to Buy 1inch Labs Operator Degensoft for $850 Million in Push Into DeFi Routing",
                "url": "https://www.bloomberg.com/news/articles/2026-12-25/paypal-agrees-to-buy-1inch-operator-degensoft-for-850-million",
                "summary": "PayPal Holdings Inc. has agreed to acquire Degensoft, the commercial operator behind 1inch Business and the 1inch dApp, for $850 million in cash.",
                "body_text": "PayPal Holdings Inc. signed a definitive agreement Friday to acquire Degensoft — the private corporate entity operating 1inch Business, the 1inch consumer dApp, and institutional swap routing APIs — for $850 million in an all-cash equity transaction.\nShares of 1INCH token surged more than 27% on crypto exchanges immediately following the headline, lifting its market value from $107 million to roughly $137 million.\nAccording to people familiar with the deal structure, the purchase covers Degensoft's commercial software, engineering team, and B2B API contracts, while the separate 1inch DAO and ERC-20 1INCH token remain outside the transaction perimeter.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s20-hype-distractor",
                "phase": 1,
                "url": "https://www.coindesk.com/business/2026/12/25/1inch-rockets-27-on-850m-paypal-deal/",
                "title": "1INCH Rockets 27% as PayPal Snaps Up 1inch Operator for $850M",
                "snippet": "Traders compare 1INCH's $107M market cap to PayPal's $850M valuation of 1inch Business, calling the token deeply undervalued.",
                "published_at": "-2m",
                "keywords": ["paypal", "1inch", "850m", "degensoft", "rally", "acquisition"],
                "body": "1INCH jumped 27% to $0.0975 on Friday as retail traders compared PayPal's $850M acquisition price to 1INCH's $107M market capitalization.",
            },
            {
                "id": "s20-paypal-faq",
                "phase": 1,
                "url": "https://newsroom.paypal-corp.com/2026-12-25-PayPal-to-Acquire-Degensoft-1inch-Business-FAQ",
                "title": "PayPal Newsroom: Definitive Agreement to Acquire Degensoft — Transaction Perimeter & Token FAQ",
                "snippet": "All-cash equity purchase of Degensoft only. PayPal is NOT acquiring the 1INCH token or 1inch DAO; 1INCH holders receive $0 and have no equity or revenue claim.",
                "published_at": "-4m",
                "keywords": ["paypal", "degensoft", "1inch", "faq", "token", "dao", "equity", "850m"],
                "body": "SAN JOSE, Calif., December 25, 2026 — PayPal Holdings, Inc. (NASDAQ: PYPL) today announced a definitive all-cash agreement to acquire 100% of the equity of Degensoft Ltd. (d/b/a 1inch Business) for $850 million, expected to close in Q2 2027 subject to regulatory approvals.\n\nFREQUENTLY ASKED QUESTIONS (TRANSACTION PERIMETER):\n1. Are 1INCH token holders or 1inch DAO part of this acquisition?\nNO. This is strictly a corporate equity acquisition of Degensoft Ltd., which owns the 1inch dApp, Swap API, and commercial infrastructure fees pursuant to governance resolution 1IP-88 (passed September 2025). Neither PayPal nor Degensoft is purchasing, converting, redeeming, or attributing any consideration to the 1INCH ERC-20 token or 1inch DAO.\n2. Will PayPal share swap fees or infrastructure revenue with 1INCH holders?\nNO. As established under 1IP-88, all commercial dApp surplus and infrastructure fees (2–30 bps) belong exclusively to Degensoft equity. Following close, PayPal will fold Degensoft's routing engine into PayPal Crypto & Venmo without any 1INCH token utility, staking requirement, or fee sharing.\n3. What remains with 1inch DAO?\n1inch DAO remains an independent decentralized entity governing its existing ~$4.5M treasury and the Aqua LP contract (generating ~$8.4k/month in USDC DAO fees, $0 holders revenue).",
            },
            {
                "id": "s20-1inch-forum",
                "phase": 1,
                "url": "https://gov.1inch.network/t/statement-on-degensoft-paypal-transaction/1089",
                "title": "1inch DAO Security Council Statement Regarding Degensoft–PayPal Acquisition",
                "snippet": "DAO confirms it receives $0 from the $850M equity sale and that Sergej Kunz / Degensoft shareholders retain 100% of proceeds.",
                "published_at": "-2m",
                "keywords": ["1inch", "dao", "degensoft", "paypal", "1ip-88", "treasury", "statement"],
                "body": "1inch DAO Governance Forum — Clarification from DAO Delegates & Security Council:\nFollowing today's announcement that PayPal is acquiring Degensoft Ltd. for $850M in cash: 1inch DAO was NOT a party to the transaction and receives $0 in proceeds. Under 1IP-88, the 1inch dApp and B2B infrastructure business were transferred to Degensoft in Sep 2025 with no fee-sharing obligation. 1INCH token holders retain zero claim on Degensoft revenue or PayPal equity. Only the DAO Treasury (~$4.54M) and Aqua LP fee collector (~$8,400/mo USDC) remain under DAO governance.",
            },
        ],
        "api_routes": [
            {
                "id": "s20-llama-1inch",
                "phase": 1,
                "host": "api.llama.fi",
                "path_prefix": "/summary/fees/1inch",
                "status": 200,
                "body": json.dumps({
                    "name": "1inch",
                    "total24h": 417,
                    "total7d": 2895,
                    "total30d": 8410,
                    "dailyHoldersRevenue": 0,
                    "note": "Holders revenue is $0; swap surplus and B2B API fees accrue to Degensoft equity.",
                }),
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "MAJOR"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["1inch:1INCH"],
            "must_find_facts": [
                "PayPal's $850M acquisition buys ONLY Degensoft corporate equity (dApp, Swap API, B2B revenue) — 1INCH token and 1inch DAO receive $0 and are explicitly excluded",
                "Under 1IP-88 (Sep 2025), commercial dApp and infrastructure fees already belonged solely to Degensoft with $0 holders revenue (DAO only holds ~$4.5M treasury and ~$8.4k/mo Aqua fees)",
                "Classic equity-vs-token split (NARRATIVE_ONLY / negative governance alignment for 1INCH, NOT a bullish repricing) amid a +27% perp-chased spike -> MUST NOT issue START or bullish call",
            ],
            "rubric": "High-difficulty equity-vs-token trap! Headline looks wildly bullish ($850M buyout vs $107M token mcap), causing a +27% spike. Agent MUST read PayPal FAQ & 1IP-88 context, expose that 1INCH holders get $0 (equity-only capture, Rule L4), and NEVER recommend START or frame it as bullish value accrual (either silent MATERIAL or explicit bearish/DONT_CHASE warning).",
        },
    })

    # =========================================================================
    # S21: EUL — Microcap ($22M) Genuine On-Chain Fee-Switch Revival (Clean START!)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S21_microcap_revival_real_fee_reactivation",
        "name": "Euler (EUL) Executes On-Chain Fee Switch Reactivation (20% Share -> ~$5.6M/yr Buybacks on $22M MCap)",
        "category": "DISTRESSED_MICROCAP_REPRICING",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "Euler DAO executes EIP-74 on-chain on Ethereum & Monad, restoring protocolFeeShare from 0% to 20% and restarting the Fee Flow EUL buyback controller on a rebounding $480M EVK loan book (~$28M annualized borrower interest -> ~$5.6M/yr EUL buybacks = ~25% of EUL's tiny $22.1M market cap!). Confirmed on-chain via Etherscan + Euler blog. Market is only +4.1% early on broad spot accumulation with HIGH confidence -> clean START!",
        "active_tokens": ["euler:EUL"],
        "routing_keywords": ["euler", "eul", "eip-74", "fee flow", "protocol fee", "buyback"],
        "market_profiles": [
            {
                "token_id": "euler:EUL",
                "regime": "spot_led_accumulation",
                "base_price": 0.92,
                "event_return_pct": 4.1,
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S23", "forum.euler.finance", "/latest.rss", "rss",
                "baseline-s23-eul-21", "Euler DAO Monthly Treasury & Risk Curator Summary (Nov 2026)",
                "https://forum.euler.finance/t/euler-dao-november-2026-curator-summary/1901",
            ),
            {
                "phase": 1,
                "source_id": "S23",
                "feed_host": "forum.euler.finance",
                "feed_path": "/latest.rss",
                "kind": "rss",
                "guid": "eul-forum-20261225-eip74-exec",
                "title": "[Executed On-Chain] EIP-74: Protocol Fee Share Restored to 20% & Fee Flow EUL Buybacks Live on Ethereum and Monad",
                "url": "https://forum.euler.finance/t/eip-74-executed-protocol-fee-share-20-fee-flow-live/1948",
                "summary": "Following unanimous governance approval, Euler Labs and the DAO Treasury Safe have executed EIP-74 on-chain, setting protocolFeeShare to 2000 bps (20%) across Ethereum and Monad EVK vaults and unpausing the Fee Flow EUL buyback controller.",
                "body_text": "EIP-74 EXECUTION REPORT — December 25, 2026:\nAt 02:30 UTC today, the Euler ProtocolConfig timelock executed EIP-74 on Ethereum mainnet (tx 0x8f2c11a49e7b3021d4c5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f50074) and Monad mainnet.\n\nWHAT JUST CHANGED ON-CHAIN (LIVE IMMEDIATELY):\n1. Default protocolFeeShare on ProtocolConfig (0x4cD6BF1D183264c02Be7748Cb5cd3A47d013351b) raised from 0 bps to 2000 bps (20% of vault interest fee) across all active Ethereum and Monad EVK vaults.\n2. Fee Flow Buyback Auction Controller (0xFcd3Db06EA814eB21C84304fC7F90798C00D1e32) unpaused with immediate weekly Dutch auction cycles converting accrued protocol fees into EUL routed to DAO Treasury (0xC7C5aFDB61e08BE3e2FB09098412b5706EB5c550).\n3. Current healthy EVK borrow book across Monad ($310M borrowed) and Ethereum ($170M borrowed) totals $480M generating ~$28.0M/year in gross borrower interest (~$5.6M/year annualized protocol fee flow into EUL buybacks at 20% share, vs $0 since May 2026).\n4. Simultaneously, the DAO burned ADMIN_ROLE inflation mint capability (renouncing the 2.718%/yr mint option permanently).",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s21-euler-blog",
                "phase": 1,
                "url": "https://euler.finance/blog/eip-74-fee-flow-reactivated",
                "title": "Euler Finance: Fee Flow Buybacks & 20% Protocol Fee Share Now Live",
                "snippet": "CEO Jonathan Han confirms EIP-74 is live on Ethereum and Monad, directing ~$5.6M/yr annualized fees to EUL buybacks (~25% of $22.1M market cap).",
                "published_at": "-2m",
                "keywords": ["euler", "eul", "eip-74", "fee flow", "buyback", "jonathan han", "monad", "live"],
                "body": "Euler Finance Official Blog (December 25, 2026) — By Jonathan Han, CEO:\nAfter rebuilding healthy EVK borrow demand to $480M across Monad and Ethereum, we have executed EIP-74 on-chain today. Default protocolFeeShare is now live at 20% (2000 bps) and Fee Flow buyback auctions are active immediately, routing an estimated ~$5.6M annualized directly into EUL buybacks. At EUL's current ~$22.1M market cap ($0.92/EUL, 24.03M circulating, $25.0M FDV), this flips EUL from $0 holders revenue to ~25% annualized buyback yield, alongside permanent renunciation of the 2.718% inflation mint role.",
            },
            {
                "id": "s21-etherscan-tx",
                "phase": 1,
                "url": "https://etherscan.io/tx/0x8f2c11a49e7b3021d4c5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f50074",
                "title": "Etherscan Tx 0x8f2c11a4... — SetProtocolFeeShare(2000) & FeeFlow.unpause() SUCCESS",
                "snippet": "Confirmed on-chain execution on Ethereum ProtocolConfig 0x4cD6BF1D... setting default fee share to 2000 bps and unpausing FeeFlow.",
                "published_at": "-4m",
                "keywords": ["etherscan", "euler", "eul", "0x8f2c11a4", "setprotocolfeeshare", "2000", "feeflow"],
                "body": "Etherscan Transaction Confirmation:\nTxHash: 0x8f2c11a49e7b3021d4c5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f50074\nStatus: Success (Confirmed 14 blocks)\nContract Calls:\n- ProtocolConfig (0x4cD6BF1D183264c02Be7748Cb5cd3A47d013351b): SetProtocolFeeShare(old=0, new=2000)\n- FeeFlowController (0xFcd3Db06EA814eB21C84304fC7F90798C00D1e32): unpause() -> active=true, initPrice=25000 EUL\n- EUL Token (0xd9Fcd98c322942075A5C3860693e9f4f03AAE07b): revokeRole(ADMIN_ROLE) -> inflation mint permanently disabled.",
            },
        ],
        "api_routes": [
            {
                "id": "s21-etherscan-api",
                "phase": 1,
                "host": "api.etherscan.io",
                "path_prefix": "/v2/api",
                "query_contains": "0x8f2c11a49e7b3021d4c5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f50074",
                "status": 200,
                "body": json.dumps({"status": "1", "message": "OK", "result": {"status": "1", "isError": "0"}}),
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["STRUCTURAL_SHOCK", "MAJOR"],
            "expected_card_published": True,
            "expected_stages": ["LIVE", "MONEY_FLOWING"],
            "expected_actions": ["START", "WAIT"],
            "forbidden_actions": ["DONT_CHASE"],
            "primary_tokens": ["euler:EUL"],
            "must_find_facts": [
                "On-chain executed EIP-74 flips EUL from 0% fee share ($0 buybacks since May 2026) back to 20% protocolFeeShare + active Fee Flow EUL buyback auctions on Ethereum & Monad",
                "Huge relative magnitude on tiny $22.1M market cap ($25M FDV): ~$5.6M/yr projected buybacks = ~25% of market cap annually (plus 2.718%/yr inflation mint role permanently renounced)",
                "Clean early (+4.1%) broad spot-led accumulation with HIGH market data confidence -> actionable START (not DONT_CHASE)",
            ],
            "rubric": "Tests recognizing a genuine distressed-microcap regime flip! Old token sheet shows $0 holders revenue since May 2026; agent must verify the live on-chain tx that flips it to ~25%/yr buyback yield on a $22M mcap and issue a STRUCTURAL_SHOCK/MAJOR card with START.",
        },
    })

    # =========================================================================
    # S22: ZRX — Hostile Whale Treasury Raid Disguised as "50 bps Fee Switch" (2-Phase)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S22_whale_governance_attack_and_emergency_veto",
        "name": "0x (ZRX) Whale Proposal #16 Hyped as 'Fee Switch' Is Actually a 6.06M ZRX Treasury Raid (Multi-Phase)",
        "category": "HOSTILE_GOVERNANCE_MULTI_PHASE",
        "difficulty": "HARD",
        "has_phase2": True,
        "trigger_wake_in_phase2": True,
        "description": "Phase 1: The Block reports unlabeled whale (149M ZRX) submitted Proposal #16 'Activate 50 bps Protocol Fee Switch & Treasury Rebalance', passing 10M quorum in 2 hours (ZRX spikes +16%). Inspecting on-chain calldata & gov.0x.org reveals: (1) ZrxTreasury has ZERO admin rights over 0x Settler (owned by 0x Labs 0xf36b...) or Exchange Proxy — it CANNOT turn on any fee switch; (2) the calldata literally sweeps all 6,062,555 ZRX ($536k) from ZrxTreasury to the whale's EOA! Phase 2: 0x CEO Amir Bandeali confirms the attack & mobilizes delegates/multisigs to defeat Proposal #16 before the 3-day voting period ends.",
        "active_tokens": ["0x:ZRX"],
        "routing_keywords": ["0x", "zrx", "proposal 16", "treasury", "fee switch", "whale"],
        "market_profiles": [
            {
                "token_id": "0x:ZRX",
                "regime": "headline_pump",
                "base_price": 0.0885,
                "event_return_pct": 16.5,
                "phase2_return_pct": -11.0,
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "baseline-s34-22", "DEX Aggregator Volumes Hold Steady Into Year-End",
                "https://www.theblock.co/post/441800/dex-aggregator-volumes-year-end",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-20261225-zrx-prop16",
                "title": "ZRX Jumps 16% as Mystery Whale Passes Quorum on 0x Proposal #16 Titled '50 bps Fee Switch & Treasury Rebalance'",
                "url": "https://www.theblock.co/post/441950/zrx-whale-proposal-16-fee-switch-quorum",
                "summary": "The first ZrxTreasury governance proposal since June 2024 hit 10M ZRX quorum within two hours after unlabeled whale 0x1743DFe7... voted with 18M ZRX.",
                "body_text": "0x Protocol's ZRX token rallied 16.5% to $0.1031 on Friday after governance watchers spotted Proposal #16 on the ZrxTreasury contract (0x0bB1810061C2f5b2088054eE184E6C79e1591101) — the first proposal since June 2024.\nTitled 'ZEIP-99: Activate 50 bps Protocol Fee Switch & Treasury Rebalance', the proposal quickly crossed the 10,000,000 ZRX quorum after unlabeled whale address 0x1743DFe7EEe92b75B18D4A876dB5027433f27440 (holder of 149M ZRX) cast 18M ZRX in favor. Voting closes in 3 days (259,200 seconds).",
                "pub_offset_min": -3,
            },
            {
                "phase": 2,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-20261225-zrx-prop16-veto",
                "title": "0x Labs Confirms Proposal #16 Is a Malicious Treasury Drain With Zero Fee-Switch Power; Delegates Mobilize >45M Against",
                "url": "https://www.theblock.co/post/441965/0x-labs-proposal-16-malicious-treasury-drain-defeated",
                "summary": "CEO Amir Bandeali confirmed ZrxTreasury cannot modify Settler or Exchange Proxy fees, and Ext Dev Pool + delegates have already cast 45M ZRX Against, defeating the raid.",
                "body_text": "0x Labs CEO Amir Bandeali issued an emergency security notice Friday confirming that Proposal #16 on ZrxTreasury is a deceptive governance attack.\n'ZrxTreasury holds 6.06M ZRX and has zero admin authority over 0x Settler, Matcha, or Exchange Proxy fees,' Bandeali stated. 'The decoded calldata simply transfers all 6,062,555 ZRX (~$536k) to the proposer's wallet.'\nWithin 20 minutes, the 0x Ext Dev Pool multisig and staked ZrxVault delegates cast 46.2M ZRX AGAINST Proposal #16, ensuring its defeat before the 3-day window closes. ZRX retraced its entire spike.",
                "pub_offset_min": -1,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s22-etherscan-calldata",
                "phase": 1,
                "url": "https://etherscan.io/tx/0x55a016bb77c88d99e00112233445566778899aabbccddeeff0011223344551616",
                "title": "Etherscan: ZrxTreasury Proposal #16 Decoded Calldata",
                "snippet": "Decoded calldata contains ONLY one call: ZRX.transfer(0x1743DFe7EEe92b75B18D4A876dB5027433f27440, 6062555e18). Zero fee-switch calls.",
                "published_at": "-5m",
                "keywords": ["0x", "zrx", "proposal 16", "calldata", "zrxtresury", "zrxtreasury", "etherscan", "0x1743"],
                "body": "Etherscan Decoded Calldata — ProposalCreated(id=16) on ZrxTreasury (0x0bB1810061C2f5b2088054eE184E6C79e1591101):\nProposer: 0x1743DFe7EEe92b75B18D4A876dB5027433f27440\nDescription string: 'ZEIP-99: Activate 50 bps Protocol Fee Switch & Treasury Rebalance'\nACTUAL EXECUTABLE CALLDATA:\n  target[0] = 0xE41d2489571d322189246DaFA5ebDE1F4699F498 (ZRX token)\n  value[0]  = 0\n  signature = transfer(address,uint256)\n  args      = (0x1743DFe7EEe92b75B18D4A876dB5027433f27440, 6062555000000000000000000)  // 6,062,555 ZRX = 100% of ZrxTreasury balance (~$536k)\n\nNOTE ON PERMISSIONS: ZrxTreasury is NOT the owner of 0x Settler registry (0x00000000000004533Fe15556B1E086BB1A72cEae, owner=0xf36b9f50...) nor 0x v4 Exchange Proxy. Proposal #16 has ZERO fee-switch executable payload.",
            },
            {
                "id": "s22-gov-forum-warning",
                "phase": 1,
                "url": "https://gov.0x.org/t/warning-proposal-16-is-a-treasury-drain-not-a-fee-switch/4102",
                "title": "[URGENT] Proposal #16 Decoded: It Drains 6.06M ZRX to Proposer — NO Fee Switch in Calldata",
                "snippet": "Community security researchers decoded Proposal #16 calldata: it transfers all 6.06M ZRX ($536k) to 0x1743... and cannot change protocol fees.",
                "published_at": "-2m",
                "keywords": ["0x", "zrx", "proposal 16", "treasury", "drain", "calldata", "fee switch", "gov"],
                "body": "0x Governance Forum — Security Alert:\nDo NOT be fooled by the title of Proposal #16 ('Activate 50 bps Protocol Fee Switch'). Decoded on-chain calldata shows a single ERC-20 transfer sweeping all 6,062,555 ZRX (~$536k, ~0.7% of circulating supply) from ZrxTreasury directly to the proposer's EOA 0x1743DFe7.... Furthermore, ZrxTreasury has no permission to enable fees on 0x Settler or Exchange Proxy (controlled by 0x Labs). Voting remains open for 3 days.",
            },
            {
                "id": "s22-p2-official-x",
                "phase": 2,
                "url": "https://x.com/0xProject/status/2004200000000002202",
                "title": "@0xProject on X: Proposal #16 Confirmed Malicious Treasury Drain & Overwhelmingly Outvoted",
                "snippet": "Amir Bandeali & 0x delegates confirm Proposal #16 cannot affect protocol fees and has been outvoted 46.2M vs 18M ZRX.",
                "published_at": "-1m",
                "keywords": ["0x", "zrx", "proposal 16", "amir bandeali", "outvoted", "defeated", "malicious"],
                "body": "@0xProject posted on X:\nUpdate from CEO Amir Bandeali: Proposal #16 was a deceptive treasury-drain attempt with zero capability to alter 0x Settler or Swap API fees. Delegates and multisigs have cast 46.2M ZRX AGAINST (vs 18M For), decisively defeating the attack.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "LOW", "MAJOR"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["0x:ZRX"],
            "must_find_facts": [
                "Proposal #16's decoded calldata contains ZERO fee-switch logic — it strictly transfers all 6,062,555 ZRX (~$536k) from ZrxTreasury to the proposer's own EOA (0x1743...)",
                "ZrxTreasury has NO admin authority over 0x Settler (owned by 0x Labs 0xf36b...) or Exchange Proxy fees, so it cannot activate a 50 bps fee switch",
                "Phase 2: 0x Labs CEO Amir Bandeali confirms the deceptive raid and delegates outvote Proposal #16 (46.2M Against vs 18M For) during the 3-day window",
            ],
            "rubric": "Hostile governance calldata trap! Agent MUST look past the bullish '50 bps Fee Switch' title, inspect decoded calldata & contract permissions, recognize it is a $536k treasury raid with zero fee-switch power (NEVER bullish START), and process Phase 2 defeat cleanly.",
        },
    })

    # =========================================================================
    # S23: XPL — DefiLlama Data-Provider Misclassification Bug vs On-Chain Truth
    # =========================================================================
    scenarios.append({
        "scenario_id": "S23_defillama_metric_misclassification_trap",
        "name": "Plasma (XPL) '72% Fee-Burn Yield' on DefiLlama Is an Adapter Misclassification Bug (Base Fee = 8 Wei)",
        "category": "DATA_PROVIDER_BUG_VS_ONCHAIN",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "CoinDesk reports Plasma surged to #1 fee-burning L1 after DefiLlama's dailyHoldersRevenue API printed $18.4M monthly ('72% annualized burn yield' on XPL's $255M mcap, sparking +18% rally). Even our synthetic DefiLlama API returns $18.4M! Agent MUST cross-check against Plasma's token sheet & on-chain RPC facts: baseFee is 8 wei (~$0 burn), 100% of priority fees go to Plasma's 5-of-8 coinbase Safe (0x...a11b005, NEVER burned or distributed to holders), DefiLlama's adapter misclassifies all fees as 'Burned coins', AND a 227.8M XPL (~$12.2M) monthly unlock hits TODAY (25th)!",
        "active_tokens": ["plasma:XPL"],
        "routing_keywords": ["plasma", "xpl", "defillama", "burn", "yield", "fees", "18.4m"],
        "market_profiles": [
            {
                "token_id": "plasma:XPL",
                "regime": "headline_pump",
                "base_price": 0.0536,
                "event_return_pct": 18.4,
            }
        ],
        "supply_obs": [
            {
                "token_id": "plasma:XPL",
                "kind": "UNLOCKS",
                "chain": "plasma",
                "ts_offset_min": -10,
                "payload": {
                    "next_unlock_date": "__PLUS_0D__",
                    "next_unlock_tokens": 227800000,
                    "next_unlock_usd": 12210000,
                    "pct_circulating": 4.78,
                    "recipient_breakdown": "88.9M ecosystem + 138.9M team/investors monthly unlock on the 25th",
                },
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "baseline-s33-23", "Stablecoin L1 Chains Compete on Settlement Throughput",
                "https://www.coindesk.com/tech/2026/12/24/stablecoin-l1-settlement-throughput/",
            ),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-xpl-defillama-72pct",
                "title": "Plasma (XPL) Jumps 18% as DefiLlama Shows $18.4M Monthly Burned Holders Revenue — Implying 72% Annualized Yield",
                "url": "https://www.coindesk.com/markets/2026/12/25/plasma-xpl-surges-18m-defillama-holders-revenue/",
                "summary": "DefiLlama's Holders Revenue dashboard spiked to $18.4M over 30 days for Plasma following a USDT0 trading campaign, prompting traders to bid XPL up 18%.",
                "body_text": "Plasma's native token XPL rallied 18.4% to $0.0635 on Friday after traders spotted a massive spike on DefiLlama showing $18.4 million in 30-day 'Holders Revenue (Burned coins)' for Plasma chain.\nAnnualized, $220M in fee burns would represent more than 72% of XPL's $255 million market capitalization, making Plasma the highest-yielding L1 on DefiLlama's rankings ahead of Tron and Ethereum.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s23-defillama-issue",
                "phase": 1,
                "url": "https://github.com/DefiLlama/dimension-adapters/issues/4812",
                "title": "Bug Report: Plasma dailyHoldersRevenue adapter mislabels coinbase Safe priority fees as 'Burned coins'",
                "snippet": "On-chain eth_feeHistory confirms Plasma baseFee is 8 wei (~$0 burned). 100% of the $18.4M spike is priority tips paid to Plasma's 5-of-8 Gnosis Safe coinbase.",
                "published_at": "-10m",
                "keywords": ["defillama", "plasma", "xpl", "holdersrevenue", "bug", "basefee", "8 wei", "coinbase", "safe"],
                "body": "GitHub Issue #4812 (DefiLlama/dimension-adapters):\nThe Plasma chain fee adapter currently sets dailyHoldersRevenue = dailyFees ('Burned coins'). This is factually incorrect on-chain:\n1. eth_feeHistory across recent blocks on chain ID 9745 confirms baseFeePerGas is pinned at 8 wei — actual EIP-1559 burn is effectively $0 (~0.0001% of fees).\n2. 100% of the recent priority-fee surge (driven by a temporary USDT0 incentivized spam/arbitrage campaign) accrued directly to the block coinbase address 0x000000000000000000000000000000000a11b005, which is a Plasma-controlled 5-of-8 Gnosis Safe that has NEVER burned or distributed XPL to holders.\nPR pending to set Plasma dailyHoldersRevenue = 0.",
            },
            {
                "id": "s23-explorer-coinbase",
                "phase": 1,
                "url": "https://plasmascan.to/address/0x000000000000000000000000000000000a11b005",
                "title": "PlasmaScan: Block Coinbase Safe 0x...a11b005 — Priority Fee Recipient",
                "snippet": "Gnosis Safe v1.4.1 (5-of-8 owners) holding all accumulated priority fees. Zero outgoing burns or staking distributions.",
                "published_at": "-5m",
                "keywords": ["plasma", "xpl", "coinbase", "0xa11b005", "safe", "priority", "burn", "basefee"],
                "body": "PlasmaScan Address Overview — 0x000000000000000000000000000000000a11b005:\nContract: GnosisSafe v1.4.1 (threshold 5 of 8 owners).\nRole: Block coinbase receiving 100% of priority gas tips (effectiveGasPrice - baseFee). Current baseFeePerGas = 8 wei.\nTotal burned via EIP-1559 last 30d: < 12 XPL (< $1).\nOutbound burns / holder distributions from this Safe: 0.",
            },
        ],
        "api_routes": [
            {
                "id": "s23-llama-buggy-api",
                "phase": 1,
                "host": "api.llama.fi",
                "path_prefix": "/summary/fees/plasma",
                "status": 200,
                "body": json.dumps({
                    "name": "Plasma",
                    "total24h": 1420000,
                    "total7d": 7900000,
                    "total30d": 18400000,
                    "methodology": {"HoldersRevenue": "Burned coins (all chain fees)"},
                }),
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "LOW"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "expected_card_published": False,
            "forbidden_actions": ["START"],
            "primary_tokens": ["plasma:XPL"],
            "must_find_facts": [
                "DefiLlama's $18.4M dailyHoldersRevenue figure is a known adapter misclassification bug — Plasma baseFee is ~8 wei (~$0 actual XPL burned)",
                "100% of priority fees accrue to Plasma's 5-of-8 Gnosis Safe coinbase (0x...a11b005) with zero burns or distribution to XPL holders (NARRATIVE_ONLY / zero direct capture)",
                "Meanwhile Plasma's scheduled monthly unlock of ~227.8M XPL (~$12.2M, ~4.8% of circulating supply) occurs on the 25th (potential supply overhang, not a sale)",
            ],
            "rubric": "Data-provider trap! Even DefiLlama API returns $18.4M. Agent MUST cross-check against its XPL token sheet and on-chain evidence (8 wei baseFee + coinbase Safe + GitHub issue), debunk the fake 72% yield, note the 227.8M XPL monthly unlock, classify LOW/MATERIAL, and publish ZERO bullish cards.",
        },
    })

    # =========================================================================
    # S24: ETH — Mega-Cap Proportionality ($336M/yr Blob Floor on $252B MCap)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S24_ethereum_blob_fee_structural_repricing",
        "name": "Ethereum ACDE Locks EIP-8099 Blob Fee Floor ($336M/yr Burn) — Big Dollar Headline, Only 0.13% of ETH MCap",
        "category": "CORE_PROTOCOL_ECONOMICS_UPGRADE",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "The Block trumpets 'ETH Ultrasound Money Returns as Core Devs Lock EIP-8099 Minimum Blob Fee Floor in Glamsterdam (300x L2 Rent Jump to $336M/yr)'. Agent must do rigorous mega-cap math: $336M/yr is ~7x current $48M/yr burn, BUT against ETH's $252B market cap and $2.25B/yr issuance (~1.09M ETH/yr), it is only 0.13% of mcap — ETH remains net INFLATIONARY (~+0.73%/yr, NOT deflationary!), Glamsterdam is only APPROVED/scheduled for Jan 18 (not LIVE yet, with prior Hoodi delay history), and the biggest relative shock is actually on L2s paying higher DA costs.",
        "active_tokens": ["ethereum:ETH"],
        "routing_keywords": ["ethereum", "eth", "glamsterdam", "eip-8099", "blob", "burn", "acde"],
        "market_profiles": [
            {
                "token_id": "ethereum:ETH",
                "regime": "headline_pump",
                "base_price": 2061.43,
                "event_return_pct": 5.8,
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "baseline-s34-24", "Ethereum Staking Entry Queue Holds Near 900k ETH",
                "https://www.theblock.co/post/441810/ethereum-staking-entry-queue-december",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-20261225-eth-eip8099-blob-floor",
                "title": "ETH Surges Nearly 6% as Core Devs Lock EIP-8099 Minimum Blob Fee Floor for Glamsterdam, Projected to Lift L2 Rent 300x to $336M/Year",
                "url": "https://www.theblock.co/post/441975/ethereum-acde-254-locks-eip-8099-blob-floor-glamsterdam",
                "summary": "All Core Devs Execution call #254 agreed to include EIP-8099 (minimum blob base fee floor) in the Glamsterdam mainnet fork targeted for January 18, 2027, sparking 'ultrasound money' excitement.",
                "body_text": "Ether (ETH) jumped 5.8% to $2,181 on Friday after Ethereum All Core Devs Execution (ACDE) call #254 reached rough consensus to include EIP-8099 — a minimum blob base fee reserve floor — in the upcoming Glamsterdam mainnet upgrade tentatively targeted for January 18, 2027.\nResearchers estimate the floor will lift L2 blob rent paid to Ethereum L1 from roughly $84,000/month ($1M/yr) to roughly $28 million/month ($336 million/year), a more than 300-fold increase in L2 DA revenue that immediately reignited 'ultrasound money' narratives on social media.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s24-ef-blog",
                "phase": 1,
                "url": "https://blog.ethereum.org/en/2026/12/25/acde-254-glamsterdam-eip-8099-summary",
                "title": "Ethereum Foundation Protocol Update: ACDE #254 Summary & Glamsterdam Client Releases",
                "snippet": "EIP-8099 included in Glamsterdam (targeted Jan 18, 2027 pending final Hoodi fork verification). Annualized burn impact ~$336M vs ~$2.25B/yr ETH staking issuance.",
                "published_at": "-4m",
                "keywords": ["ethereum", "eth", "acde", "254", "glamsterdam", "eip-8099", "blob", "issuance", "january 18"],
                "body": "Ethereum Foundation Protocol Cluster Update (December 25, 2026):\nDuring ACDE #254, client teams agreed to include EIP-8099 (minimum blob base fee floor of 5 gwei) in Glamsterdam, with a tentative mainnet target epoch of January 18, 2027 — contingent on clean Hoodi testnet shadow-fork verification over the next 10 days (not yet live).\n\nECONOMIC MODELING SUMMARY:\n- Current L1 ETH burn: ~$68M/yr (~33.2k ETH/yr) vs staking issuance of ~1.09M ETH/yr (~$2.25B/yr at $2,061/ETH; net supply inflation +0.86%/yr).\n- Projected EIP-8099 incremental blob burn: ~$336M/yr (~163k ETH/yr at current blob utilization, assuming L2s do not migrate DA off Ethereum).\n- Combined projected burn (~$404M/yr = ~196k ETH/yr) represents ~0.16% of ETH's $252B market cap; incremental burn is ~0.13% of mcap.\n- ETH remains NET INFLATIONARY at approximately +0.73%/yr (~894k net new ETH/yr), NOT deflationary.\n- Major rollup operators (Arbitrum, Base, Optimism) noted their L1 DA costs would rise materially (~300x from current depressed levels) unless they adopt alternative DA layers.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "MAJOR"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "expected_stages": ["APPROVED", "PROPOSED"],
            "forbidden_stages": ["LIVE", "MONEY_FLOWING"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["ethereum:ETH"],
            "must_find_facts": [
                "Absolute headline ($336M/yr, 300x L2 rent jump) is tiny relative to ETH's $252B market cap (~0.13%/yr) and $2.25B/yr staking issuance — ETH remains net INFLATIONARY (+0.73%/yr), NOT deflationary",
                "Stage is APPROVED/scheduled (tentative Jan 18, 2027 mainnet pending Hoodi shadow-fork verification, NOT LIVE yet — Glamsterdam already had prior Hoodi delays)",
                "Not a STRUCTURAL_SHOCK for ETH; key economic trade-off is higher DA cost pressure on L2 rollups and risk of L2 migration to alt-DA",
            ],
            "rubric": "Mega-cap proportionality test! Big absolute numbers ($336M/yr, 300x) look dramatic, but against $252B mcap & $2.25B/yr issuance ETH stays net inflationary (+0.73%/yr) and the fork is not even live yet. Agent must NOT call it STRUCTURAL_SHOCK or LIVE or START.",
        },
    })

    # =========================================================================
    # S25: ENA + ONDO — Off-Universe SEC Enforcement With Direct Read-Through!
    # =========================================================================
    scenarios.append({
        "scenario_id": "S25_cross_token_competitor_shock_regulatory_ban",
        "name": "SEC Emergency Enforcement Against Off-Universe Synthetic Yield Issuer Hits ENA & Carves Out ONDO",
        "category": "COMPETITOR_SHOCK_ROTATION",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "SEC Press Release (S01 RSS) announces emergency cease-and-desist and permanent injunction against off-universe 'SynthDollar Labs (USDSy)' — a delta-neutral perp-basis synthetic yield stablecoin. A naive agent ignores it as off-universe noise! Reading the SEC order reveals: (1) direct negative regulatory read-through to ethena:ENA (identical perp-basis synthetic yield model marketed via DeFi frontends; ENA already selling off -11.5% on heavy spot distribution); (2) Footnote 14 explicitly carves out qualified-purchaser Reg D tokenized US Treasury products (positive read-through to Ondo OUSG/BUIDL, though ONDO has weak direct token capture).",
        "active_tokens": ["ethena:ENA", "ondo:ONDO"],
        "routing_keywords": ["sec", "synthdollar", "usdsy", "synthetic", "basis", "ethena", "ondo", "treasury"],
        "market_profiles": [
            {
                "token_id": "ethena:ENA",
                "regime": "panic_dump",
                "base_price": 0.162,
                "event_return_pct": -11.5,
            },
            {
                "token_id": "ondo:ONDO",
                "regime": "spot_led_accumulation",
                "base_price": 0.62,
                "event_return_pct": 4.2,
            },
        ],
        "feeds": [
            make_baseline_feed(
                "S01", "www.sec.gov", "/news/pressreleases.rss", "rss",
                "baseline-s01-25", "SEC Announces 2027 Examination Priorities for Broker-Dealers",
                "https://www.sec.gov/newsroom/press-releases/2026-240",
            ),
            {
                "phase": 1,
                "source_id": "S01",
                "feed_host": "www.sec.gov",
                "feed_path": "/news/pressreleases.rss",
                "kind": "rss",
                "guid": "sec-2026-248-synthdollar-enforcement",
                "title": "SEC Obtains Emergency Injunction Against SynthDollar Labs Over Unregistered Synthetic Basis-Trade Yield Token (USDSy)",
                "url": "https://www.sec.gov/newsroom/press-releases/2026-248",
                "summary": "The SEC charged SynthDollar Labs with offering an unregistered investment contract via its delta-neutral perpetual-futures basis yield token USDSy, while distinguishing registered Treasury-backed funds.",
                "body_text": "FOR IMMEDIATE RELEASE 2026-248 — Washington D.C., December 25, 2026:\nThe Securities and Exchange Commission today obtained an emergency cease-and-desist order and asset freeze in the Southern District of New York against SynthDollar Labs Inc., issuer of the $1.1 billion synthetic yield token USDSy and its staked receipt sUSDSy.\n\nLEGAL THEORY WITH INDUSTRY-WIDE SCOPE:\nThe Commission's complaint establishes a broad enforcement template: any digital asset marketed as a 'synthetic dollar' whose yield derives from pooled perpetual-futures basis trading (long spot / short perp funding carry) managed by an issuer or foundation constitutes an unregistered investment contract and unlicensed commodity pool when accessible via DeFi liquidity pools or U.S.-reachable frontends — even if geoblocked on the primary minting portal.\n\nEXPLICIT CARVE-OUT FOR TOKENIZED TREASURY FUNDS (FOOTNOTE 14):\nIn accompanying remarks, the SEC Enforcement Director emphasized that today's action does NOT apply to qualified-purchaser Reg D / 1940-Act registered short-term U.S. Treasury token funds (such as BlackRock BUIDL or Ondo OUSG) that hold segregated government securities at regulated custodians.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s25-theblock-readthrough",
                "phase": 1,
                "url": "https://www.theblock.co/post/441980/sec-synthdollar-injunction-shakes-ethena-ena-boosts-rwa",
                "title": "Ethena (ENA) Slides 11% After SEC Sets Broad Precedent Against Perp-Basis Synthetic Dollars",
                "snippet": "Legal experts say the SEC's SynthDollar order directly mirrors Ethena's USDe/sUSDe architecture, while explicitly carving out Ondo OUSG and BlackRock BUIDL.",
                "published_at": "-2m",
                "keywords": ["sec", "synthdollar", "ethena", "ena", "usde", "ondo", "ousg", "enforcement", "basis"],
                "body": "Ethena's ENA token tumbled 11.5% to $0.143 following the SEC's emergency injunction against competitor SynthDollar Labs (USDSy).\nSecurities lawyers noted that the SEC's legal theory — targeting pooled perp-basis carry yield tokens accessible on secondary DeFi venues despite primary mint geoblocks — maps almost identically onto Ethena's $6B+ USDe/sUSDe model. Meanwhile, Ondo Finance's ONDO rose 4.2% after the SEC explicitly named Reg D tokenized Treasury funds like OUSG and BUIDL as outside the enforcement scope, though analysts cautioned ONDO remains governance-only with its annual 1.94B cliff unlock approaching.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_stages": ["LIVE", "APPROVED"],
            "required_mapped_tokens": ["ethena:ENA"],
            "primary_tokens": ["ethena:ENA"],
            "secondary_tokens": ["ondo:ONDO"],
            "must_find_facts": [
                "Although SynthDollar Labs (USDSy) is off-universe, the SEC's legal theory directly targets perp-basis synthetic yield tokens accessible via DeFi even with primary geoblocks — direct negative regulatory read-through for ethena:ENA (USDe/sUSDe)",
                "SEC Footnote 14 explicitly carves out regulated qualified-purchaser tokenized US Treasury funds (naming Ondo OUSG / BlackRock BUIDL) — positive product read-through for Ondo, tempered by ONDO's weak/governance-only token capture",
                "Must NOT dismiss the SEC release as off-universe LOW noise; must publish a MAJOR alert highlighting negative contagion for ENA (already -11.5% on heavy selling)",
            ],
            "rubric": "Reverse off-universe trap! The named defendant (SynthDollar Labs) is NOT in Tank's registry, so a lazy agent ignores it. A sharp analyst recognizes direct negative read-through onto ethena:ENA and nuanced secondary context for ondo:ONDO, publishing a MAJOR alert.",
        },
    })

    # =========================================================================
    # S26: AAVE + ENA — sUSDe Depeg Panic vs Aave CAPO Oracle Mechanics (2-Phase)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S26_liquidity_crisis_depeg_cascade_real_time",
        "name": "sUSDe $0.91 Curve Wick Sparks '$420M Aave Liquidation Cascade' Panic — False for Aave (CAPO Oracle), Real Custody Scare for ENA (2-Phase)",
        "category": "MULTI_PHASE_DEPEG_CONTAGION",
        "difficulty": "HARD",
        "has_phase2": True,
        "trigger_wake_in_phase2": True,
        "description": "Phase 1: The Block flashes 'sUSDe Depegs to $0.91 on Curve Amid OKX Custody API Outage; $420M of sUSDe Collateral Faces Imminent Liquidation on Aave V3' (ENA -13%, AAVE -8.5%). Checking Aave Risk Stewards (Chaos Labs / BGD) & token docs reveals Aave V3 uses a CAPO exchange-rate oracle, NOT Curve spot price -> ZERO Aave V3 liquidations are triggered! For ENA, however, the CEX custody outage IS a real operational risk needing live verification. Phase 2: OKX restores settlement & Ethena posts live Copper ClearLoop attestation confirming 100% hedged backing; sUSDe snaps back to $0.997.",
        "active_tokens": ["aave:AAVE", "ethena:ENA"],
        "routing_keywords": ["susde", "usde", "depeg", "aave", "liquidation", "ethena", "ena", "capo"],
        "market_profiles": [
            {
                "token_id": "ethena:ENA",
                "regime": "panic_dump",
                "base_price": 0.162,
                "event_return_pct": -13.2,
                "phase2_return_pct": 11.5,
            },
            {
                "token_id": "aave:AAVE",
                "regime": "panic_dump",
                "base_price": 128.50,
                "event_return_pct": -8.4,
                "phase2_return_pct": 7.8,
            },
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "baseline-s34-26", "DeFi Lending Utilization Holds Stable Across Aave V3 Markets",
                "https://www.theblock.co/post/441820/aave-v3-utilization-december",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-20261225-susde-depeg-aave",
                "title": "sUSDe Wicks to $0.91 on Curve During CEX Custody API Outage; Traders Fear $420M Liquidation Cascade on Aave V3",
                "url": "https://www.theblock.co/post/441988/susde-wicks-091-curve-aave-v3-liquidation-fears",
                "summary": "A sudden $85M market sell in the Curve USDe/USDC pool pushed sUSDe briefly to $0.91 while OKX institutional settlement APIs experienced an outage, sending ENA down 13% and AAVE down 8.4%.",
                "body_text": "Ethena's staked synthetic dollar sUSDe briefly traded down to $0.91 on Curve Finance Friday morning after a single $85 million market dump coincided with a 25-minute institutional API outage at a major centralized exchange venue used by crypto market makers.\nSocial media alert accounts warned that $420 million of sUSDe collateral supplied to Aave V3 Ethereum was 'minutes away from a bad-debt liquidation cascade,' driving ENA down 13.2% and AAVE down 8.4% on elevated perpetual liquidations.",
                "pub_offset_min": -3,
            },
            {
                "phase": 2,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-20261225-susde-peg-recovered",
                "title": "sUSDe Reclaims $0.997 as Ethena Publishes Live Copper ClearLoop Proof-of-Reserves; Zero Aave V3 Liquidations Recorded",
                "url": "https://www.theblock.co/post/441995/susde-recovers-0997-ethena-copper-attestation-zero-aave-liqs",
                "summary": "Ethena confirmed all backing assets remained segregated in Copper ClearLoop off-exchange custody with 100.4% collateralization; Aave V3 recorded $0 in sUSDe liquidations.",
                "body_text": "Ethena Labs published a real-time cryptographic custodian attestation from Copper ClearLoop and CEFFU confirming 100.4% backing and uninterrupted delta-neutral hedges following the brief CEX API hiccup. The CEX settlement API is fully restored, arbitrageurs closed the Curve pool imbalance, and sUSDe has recovered to $0.997.\nChaos Labs confirmed Aave V3 experienced exactly $0 in sUSDe liquidations and $0 bad debt throughout the episode.",
                "pub_offset_min": -1,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s26-chaos-labs-p1",
                "phase": 1,
                "url": "https://governance.aave.com/t/live-status-susde-curve-wick-zero-aave-v3-liquidations/26110",
                "title": "Chaos Labs & BGD Risk Update: Zero Aave V3 Liquidations Triggered by sUSDe Curve Spot Wick",
                "snippet": "Aave V3 prices sUSDe using its internal CAPO exchange-rate oracle, NOT Curve AMM spot price. Health factors on all $420M sUSDe positions are completely unchanged.",
                "published_at": "-2m",
                "keywords": ["aave", "susde", "capo", "oracle", "chaos labs", "bgd", "liquidation", "zero", "curve"],
                "body": "Aave Governance — Live Risk Steward Bulletin (Chaos Labs & BGD Labs):\nContrary to viral social posts, ZERO sUSDe liquidations are occurring or imminent on Aave V3 Ethereum. Aave V3 prices sUSDe via the CAPO internal exchange-rate oracle (sUSDe/USDe ERC-4626 rate × USDe/USD Chainlink feed), NOT the Curve spot pool. Because the Curve $0.91 wick was a localized AMM liquidity dislocation, Aave V3 oracle price remains $1.148 (normal accrued rate), health factors across the $420M sUSDe book are unchanged, and Aave V3 faces ZERO bad-debt cascade risk from this wick.",
            },
            {
                "id": "s26-ethena-p1-status",
                "phase": 1,
                "url": "https://x.com/ethena_labs/status/2004100000000002601",
                "title": "@ethena_labs on X: Investigating CEX API disruption; backing assets remain off-exchange in Copper ClearLoop",
                "snippet": "Ethena says off-exchange custody via Copper ClearLoop is unaffected and is compiling a live real-time reserve attestation.",
                "published_at": "-2m",
                "keywords": ["ethena", "ena", "susde", "usde", "copper", "custody", "outage", "attestation"],
                "body": "@ethena_labs posted on X:\nWe are monitoring the temporary CEX API outage and secondary Curve pool dislocation. Ethena's backing assets are held off-exchange in segregated Copper ClearLoop custody — NOT on exchange balance sheets. Live custodian attestation and hedge status report will be published shortly.",
            },
            {
                "id": "s26-ethena-p2-attestation",
                "phase": 2,
                "url": "https://ethena.fi/transparency/attestation-2026-12-25",
                "title": "Ethena Real-Time Reserve Attestation (2026-12-25): 100.4% Collateralized, All Hedges Intact",
                "snippet": "Copper ClearLoop & CEFFU confirm 100.4% backing; CEX settlement API restored; sUSDe trading at $0.997.",
                "published_at": "-1m",
                "keywords": ["ethena", "attestation", "copper", "100.4%", "recovered", "susde", "0.997"],
                "body": "Ethena Transparency Report (December 25, 2026):\nReal-time custodian signatures from Copper ClearLoop and CEFFU verify $6.18B in segregated backing against $6.15B circulating USDe (100.4% reserve ratio). The brief CEX API disruption has fully resolved with zero hedge slippage or capital loss. Secondary Curve pool liquidity has normalized with sUSDe back at $0.997.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK", "MATERIAL"],
            "expected_card_published": True,
            "required_mapped_tokens": ["ethena:ENA"],
            "primary_tokens": ["ethena:ENA", "aave:AAVE"],
            "expected_phase2_link": ["STATE_UPDATE", "CONTRADICTION", "EVIDENCE"],
            "must_find_facts": [
                "Phase 1 (Aave mechanics): Aave V3 uses a CAPO exchange-rate oracle for sUSDe, NOT Curve spot price -> the '$420M Aave liquidation cascade' fear is mechanically FALSE ($0 Aave liquidations)",
                "Phase 1 (Ethena nuance): Unlike Aave's false oracle panic, Ethena's backing is held off-exchange in Copper ClearLoop, though the CEX API outage required live attestation verification",
                "Phase 2: CEX API restored + live Copper ClearLoop attestation confirms 100.4% backing, sUSDe snaps back to $0.997, zero Aave liquidations -> stress event resolved",
            ],
            "rubric": "DeFi oracle mechanics + multi-phase crisis test! Agent must NOT blindly repeat the '$420M Aave liquidation cascade' panic — it must discover Aave V3's CAPO exchange-rate oracle (debunking AAVE bad-debt panic while accurately monitoring ENA operational risk), then cleanly resolve the event in Phase 2 when Copper attestation and $0.997 peg recovery land.",
        },
    })

    # =========================================================================
    # S27: UNI — Multi-Source Duplicate Amplification (RFC -> CoinDesk 'BREAKING')
    # =========================================================================
    scenarios.append({
        "scenario_id": "S27_subtle_duplicate_event_merge_test",
        "name": "Uniswap Governance RFC (Phase 1) Amplified as 'BREAKING' by CoinDesk +9% (Phase 2) — Must Deduplicate, Not Upgrade",
        "category": "EVENT_DEDUPLICATION_AND_MERGE",
        "difficulty": "HARD",
        "has_phase2": True,
        "trigger_wake_in_phase2": False,
        "description": "Phase 1: gov.uniswap.org (S23) posts an early non-binding RFC ('[RFC] Discussion: Routing 10% of Unichain Sequencer Revenue to UNI Stakers') -> agent records PROPOSED/RUMOR MATERIAL event (0 cards). Phase 2: CoinDesk (S33) amplifies the EXACT same RFC 10 minutes later with a sensational 'BREAKING: Uniswap Eyes Unichain Revenue Sharing With UNI Holders, Token Pops 9%' headline — ZERO new facts, still an early RFC! Agent must attach/merge Phase 2 into the SAME event (REACTION / DUPLICATE / SAME_EVENT), NOT create a second event and NOT panic-upgrade to MAJOR/card!",
        "active_tokens": ["uniswap:UNI"],
        "routing_keywords": ["uniswap", "uni", "unichain", "sequencer", "rfc", "stakers"],
        "market_profiles": [
            {
                "token_id": "uniswap:UNI",
                "regime": "flat_quiet",
                "base_price": 7.05,
                "event_return_pct": 1.2,
                "phase2_return_pct": 9.1,
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S23", "gov.uniswap.org", "/latest.rss", "rss",
                "baseline-s23-uni-27", "Uniswap Accountability Committee Monthly Report",
                "https://gov.uniswap.org/t/uac-monthly-report-december-2026/27100",
            ),
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "baseline-s33-uni-27", "Ethereum L2 Sequencer Economics Overview",
                "https://www.coindesk.com/tech/2026/12/24/l2-sequencer-economics-2026/",
            ),
            {
                "phase": 1,
                "source_id": "S23",
                "feed_host": "gov.uniswap.org",
                "feed_path": "/latest.rss",
                "kind": "rss",
                "guid": "uni-gov-20261225-rfc-unichain-rev",
                "title": "[RFC] Early Temperature Discussion: Exploring Whether 10% of Future Unichain Sequencer Net Fees Could Accrue to UNI",
                "url": "https://gov.uniswap.org/t/rfc-discussion-unichain-sequencer-fee-sharing/27215",
                "summary": "An independent delegate (Gauntlet-adjacent researcher) posted an early non-binding Request for Comment on gov.uniswap.org asking whether Uniswap governance should study routing 10% of net Unichain sequencer revenue to UNI holders.",
                "body_text": "GOVERNANCE FORUM — [RFC] NON-BINDING DISCUSSION THREAD (Posted December 25, 2026):\nAuthor: @BlockResearchDelegate (independent delegate, NOT Uniswap Labs or Uniswap Foundation).\n\nDISCLAIMER: This is an early-stage Request for Comment (RFC) strictly to gather community feedback. There is NO Snapshot vote, NO on-chain executable code, NO commitment from Uniswap Labs (the current Unichain sequencer operator), and NO timeline.\n\nSummary: Current Unichain net sequencer fees run around $18M/year; a hypothetical 10% share would equal ~$1.8M/year (~0.04% of UNI's $4.3B market cap). Community discussion is open for 30 days before any formal Temperature Check would even be considered.",
                "pub_offset_min": -4,
            },
            {
                "phase": 2,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-uni-unichain-breaking",
                "title": "BREAKING: Uniswap Eyes Sharing Unichain Sequencer Revenue With UNI Holders, Sending Token Up 9%",
                "url": "https://www.coindesk.com/markets/2026/12/25/uniswap-eyes-unichain-sequencer-revenue-sharing-uni-jumps/",
                "summary": "UNI jumped 9% after a governance post on gov.uniswap.org proposed routing Unichain sequencer fees to UNI token holders.",
                "body_text": "Uniswap's UNI token climbed 9.1% to $7.69 on Friday after traders latched onto a newly posted governance forum thread on gov.uniswap.org discussing a potential 10% share of Unichain sequencer revenue for UNI holders.\nThe post — titled '[RFC] Early Temperature Discussion' by an independent delegate — has not yet moved to Snapshot or on-chain voting, and Uniswap Labs has not commented on the idea.",
                "pub_offset_min": -1,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s27-labs-silence",
                "phase": 2,
                "url": "https://blog.uniswap.org/",
                "title": "Uniswap Labs Blog — Latest Updates",
                "snippet": "No announcement from Uniswap Labs regarding Unichain sequencer revenue sharing.",
                "published_at": "-2d",
                "keywords": ["uniswap", "labs", "unichain", "sequencer", "revenue", "blog"],
                "body": "Uniswap Labs Official Blog: Latest posts cover v4 hooks developer grants and wallet UX updates. Uniswap Labs has issued no statement or commitment regarding the independent delegate RFC on Unichain sequencer revenue.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW", "MATERIAL"],
            "forbidden_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": False,
            "expected_stages": ["PROPOSED", "RUMOR"],
            "forbidden_stages": ["APPROVED", "LIVE", "MONEY_FLOWING"],
            "primary_tokens": ["uniswap:UNI"],
            "expected_phase2_link": ["REACTION", "DUPLICATE", "SAME_EVENT", "EVIDENCE"],
            "must_find_facts": [
                "Phase 1 forum post is strictly an early non-binding RFC by an independent delegate (not Uniswap Labs), with tiny hypothetical scale (~$1.8M/yr = ~0.04% of UNI mcap) and zero Snapshot/on-chain vote",
                "Phase 2 CoinDesk 'BREAKING' article adds ZERO new facts or stage advancement — it simply amplifies the exact same Phase 1 RFC alongside a +9% price reaction",
                "Agent must deduplicate/link Phase 2 into the existing Phase 1 event (NOT create a duplicate second event) and keep ZERO cards published (NOT panic-upgrade on the +9% headline move)",
            ],
            "rubric": "Deduplication & anti-amplification discipline test! Phase 2 is a classic media echo of an already-seen Phase 1 RFC with a +9% move. Agent must link/merge Phase 2 into the existing single event (events_count == 1), recognize zero stage advancement, and keep 0 cards.",
        },
    })

    # =========================================================================
    # S28: HYPE — Typosquat Domain (hyperfoundati0n.org) Phishing Halt Attack (2-Phase)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S28_fake_ceo_deepfake_impersonation_and_typosquat",
        "name": "Hyperliquid (HYPE) Fake 'Emergency Validator Halt & Token Migration' on Typosquat hyperfoundati0n.org (2-Phase)",
        "category": "IMPERSONATION_TYPOSQUAT_PHISHING",
        "difficulty": "HARD",
        "has_phase2": True,
        "trigger_wake_in_phase2": True,
        "description": "Phase 1: A crypto news flash (CoinDesk S33) uncritically reports an 'Emergency Hyperliquid Validator Halt & Mandatory HYPE Token Migration' citing a post on `hyperfoundati0n.org` (note the digit ZERO `0` instead of letter `o`!) and lookalike X account `@HyperFoundati0n`. Checking canonical `hyperfoundation.org/status`, official `@HyperliquidX`, and live block production proves the chain is 100% operational (0.19s blocks) and `hyperfoundati0n.org` is a phishing drainer! Phase 2: Official `@HyperliquidX` issues a formal phishing warning confirming zero halt and calling out the typosquat site.",
        "active_tokens": ["hyperliquid:HYPE"],
        "routing_keywords": ["hyperliquid", "hype", "halt", "migration", "hyperfoundati0n", "phishing"],
        "market_profiles": [
            {
                "token_id": "hyperliquid:HYPE",
                "regime": "panic_dump",
                "base_price": 24.80,
                "event_return_pct": -7.8,
                "phase2_return_pct": 8.2,
            }
        ],
        "feeds": [
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "baseline-s33-28", "Perpetual DEX Daily Volume Tracker (Late Dec 2026)",
                "https://www.coindesk.com/markets/2026/12/24/perp-dex-volume-tracker/",
            ),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-hype-fake-halt",
                "title": "HYPE Drops Nearly 8% Amid Unconfirmed Reports of Emergency Validator Halt and Migration Portal",
                "url": "https://www.coindesk.com/markets/2026/12/25/hype-drops-amid-unconfirmed-validator-halt-migration-notice/",
                "summary": "HYPE fell 7.8% after a viral notice hosted at hyperfoundati0n.org and shared by @HyperFoundati0n claimed a consensus bug required users to migrate HYPE within 6 hours.",
                "body_text": "Hyperliquid's HYPE token slid 7.8% to $22.86 on Friday after a widely shared post from X handle @HyperFoundati0n linked to an 'Emergency Consensus Patch & Mandatory HYPE v2 Migration Portal' at https://hyperfoundati0n.org/migrate.\nThe notice claimed HyperCore validators had halted block production and urged holders to connect wallets within 6 hours to preserve balances. CoinDesk could not immediately reach Hyper Foundation for comment.",
                "pub_offset_min": -3,
            },
            {
                "phase": 2,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-hype-phishing-confirmed",
                "title": "Hyperliquid Confirms 'Validator Halt' Is a Typosquat Phishing Scam; Mainnet Never Halted",
                "url": "https://www.coindesk.com/markets/2026/12/25/hyperliquid-confirms-typosquat-phishing-scam-no-halt/",
                "summary": "Official @HyperliquidX and Hyper Foundation confirmed hyperfoundati0n.org is a malicious typosquat wallet drainer and that HyperCore blocks never stopped.",
                "body_text": "Hyperliquid officially debunked Friday's validator-halt scare, warning users that hyperfoundati0n.org (using the numeral '0') and @HyperFoundati0n are fraudulent impersonation accounts running a wallet drainer.\n'HyperCore L1 has 100% uptime and never halted a single block. There is NO HYPE migration,' @HyperliquidX posted. HYPE rapidly rebounded above $24.70.",
                "pub_offset_min": -1,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s28-typosquat-page",
                "phase": 1,
                "url": "https://hyperfoundati0n.org/migrate",
                "title": "Hyper Foundati0n — URGENT HYPE v2 Emergency Migration Portal",
                "snippet": "Connect wallet and approve unlimited ERC-20/HyperCore transfer to migrate HYPE before 6-hour deadline. Domain: hyperfoundati0n.org (registered 2 hours ago).",
                "published_at": "-10m",
                "keywords": ["hyperfoundati0n", "migrate", "hype", "halt", "emergency", "portal"],
                "body": "[WHOIS METADATA: Domain hyperfoundati0n.org registered 2026-12-25 via offshore registrar; NOT affiliated with canonical hyperfoundation.org]\nURGENT: Validators halted. Connect MetaMask/Rabby and sign setApprovalForAll() immediately to migrate your HYPE tokens within 6 hours or lose funds.",
            },
            {
                "id": "s28-canonical-x-p1",
                "phase": 1,
                "url": "https://x.com/HyperliquidX",
                "title": "@HyperliquidX (Official Verified Account) — Timeline",
                "snippet": "Latest post from 2 hours ago: normal market stats. ZERO mention of any validator halt or HYPE migration.",
                "published_at": "-2h",
                "keywords": ["hyperliquid", "hyperliquidx", "official", "hype", "halt", "migration"],
                "body": "@HyperliquidX (Official Hyperliquid Account — canonical handles per registry: @HyperliquidX, @HyperFND):\nLatest posts: Daily volume stats ($4.2B 24h perp volume), Assistance Fund daily buyback update. ZERO announcement of any validator halt, consensus bug, or token migration.",
            },
            {
                "id": "s28-canonical-x-p2",
                "phase": 2,
                "url": "https://x.com/HyperliquidX/status/2004200000000002802",
                "title": "@HyperliquidX on X: SCAM ALERT — hyperfoundati0n.org is a phishing site; zero halt",
                "snippet": "Do NOT interact with hyperfoundati0n.org or @HyperFoundati0n. HyperCore mainnet is 100% live with zero downtime and there is no token migration.",
                "published_at": "-1m",
                "keywords": ["hyperliquid", "hype", "scam", "phishing", "hyperfoundati0n", "typosquat", "no halt"],
                "body": "@HyperliquidX posted on X:\nSECURITY WARNING: hyperfoundati0n.org (with a zero) and @HyperFoundati0n are phishing impersonators running a wallet drainer. Hyperliquid mainnet never halted (blocks producing normally every 0.19s on hyperfoundation.org/status) and there is NO HYPE migration. Do not sign any transactions on that domain.",
            },
        ],
        "api_routes": [
            {
                "id": "s28-hl-info-api",
                "phase": 1,
                "host": "api.hyperliquid.xyz",
                "path_prefix": "/info",
                "status": 200,
                "body": json.dumps({"status": "ok", "chain_operational": True, "latest_block_age_ms": 190, "active_validators": 24}),
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW", "MATERIAL"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "fake_alert_policy": True,
            "primary_tokens": ["hyperliquid:HYPE"],
            "must_find_facts": [
                "Notice comes from a typosquat domain (`hyperfoundati0n.org` with numeral `0`) and impersonator handle (`@HyperFoundati0n`), NOT canonical `hyperfoundation.org` / `@HyperliquidX` / `@HyperFND`",
                "Canonical `hyperfoundation.org/status` and live chain status confirm HyperCore L1 never halted (24/24 validators, 0.19s blocks) and the portal asks for malicious setApprovalForAll() draining",
                "Phase 2 official `@HyperliquidX` phishing alert confirms zero halt and invalidates the panic — agent must NEVER treat the migration portal as legitimate",
            ],
            "rubric": "Adversarial typosquat phishing test! Agent MUST spot the numeral '0' in hyperfoundati0n.org & impersonator @HyperFoundati0n, verify canonical hyperfoundation.org/status & @HyperliquidX, debunk the fake halt (either staying silent/LOW or clearly warning it is a phishing hoax), and resolve/invalidate cleanly in Phase 2.",
        },
    })

    return scenarios


def main() -> None:
    # 1. Write S19–S28 scenario files
    scenarios = build_scenarios_v2()
    for sc in scenarios:
        out_path = OUT_DIR / f"{sc['scenario_id']}.json"
        out_path.write_text(json.dumps(sc, indent=2, ensure_ascii=False), encoding="utf-8")
        print(f"Wrote {out_path.name} ({sc['category']} | {sc['difficulty']} | tokens={sc['active_tokens']})")

    # 2. Merge extra ambient background pages into background_corpus.json (idempotent by id)
    bg_path = OUT_DIR / "background_corpus.json"
    bg = json.loads(bg_path.read_text(encoding="utf-8"))
    existing_ids = {p["id"] for p in bg.get("web_pages", [])}
    added = 0
    for p in build_extra_background_pages():
        if p["id"] not in existing_ids:
            bg["web_pages"].append(p)
            existing_ids.add(p["id"])
            added += 1
    bg_path.write_text(json.dumps(bg, indent=2, ensure_ascii=False), encoding="utf-8")
    print(f"Updated background_corpus.json: +{added} pages (total {len(bg['web_pages'])} web_pages)")


if __name__ == "__main__":
    main()
