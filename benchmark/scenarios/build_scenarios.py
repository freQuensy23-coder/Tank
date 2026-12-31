#!/usr/bin/env python3
"""
Builds the shared Dec 2026 synthetic background web corpus and all 18 Tank LLM
Benchmark scenarios grounded in real Nov/Dec 2026 token research facts.
"""

from __future__ import annotations

import json
from pathlib import Path

OUT_DIR = Path(__file__).resolve().parent


def build_background_corpus() -> dict:
    """Rich Dec 2026 crypto web background corpus so web_search and API calls feel 100% real."""
    web_pages = [
        {
            "id": "bg-btc-q4",
            "phase": 0,
            "url": "https://www.coindesk.com/markets/2026/12/10/bitcoin-consolidates-near-76k-etf-flows/",
            "title": "Bitcoin Consolidates Near $76,000 as Year-End ETF Flows Stabilize",
            "snippet": "Bitcoin traded near $76,400 in mid-December 2026 as spot ETF net inflows moderated following October volatility.",
            "published_at": "-15d",
            "keywords": ["bitcoin", "btc", "etf", "price", "market", "2026"],
            "body": "Bitcoin (BTC) has spent early December 2026 consolidating in a tight range around $76,000 after pulling back from its October 2025 all-time high of $126,080. Circulating supply stands near 20.11 million BTC with annual miner issuance around 0.82%.",
        },
        {
            "id": "bg-arkham-methodology",
            "phase": 0,
            "url": "https://info.arkhamintelligence.com/research/patoshi-pattern-methodology",
            "title": "Arkham Intelligence: Patoshi Pattern Attribution Methodology",
            "snippet": "How Arkham labels early 2009 Bitcoin coinbase wallets attributed to Satoshi Nakamoto based on extraNonce patterns.",
            "published_at": "-120d",
            "keywords": ["arkham", "satoshi", "patoshi", "bitcoin", "wallets", "methodology", "2009"],
            "body": "Arkham Intelligence tracks roughly 22,000 early 2009 coinbase addresses associated with the Patoshi Pattern (totaling ~1.096 million BTC). Genuine Patoshi coinbase outputs have never spent a single satoshi since 2009 and carry zero subsequent inbound or outbound activity.",
        },
        {
            "id": "bg-avax-q4",
            "phase": 0,
            "url": "https://www.theblock.co/post/438120/avalanche-c-chain-activity-q4-2026",
            "title": "Avalanche C-Chain Institutional Subnet Activity Edges Higher in Q4 2026",
            "snippet": "AVAX trades near $8.65 with a $3.85B market cap and roughly 446M circulating supply ahead of scheduled quarterly unlocks.",
            "published_at": "-12d",
            "keywords": ["avalanche", "avax", "subnet", "unlock", "supply", "foundation"],
            "body": "Avalanche (AVAX) trades near $8.65 (market cap ~$3.85B, FDV ~$4.07B, circulating supply 445.8M AVAX, daily spot volume ~$415M). All C-Chain transaction fees are burned, averaging ~$18k/day in Q4 2026, while scheduled team/foundation cliff unlocks remain a focal point for traders.",
        },
        {
            "id": "bg-morpho-overview",
            "phase": 0,
            "url": "https://www.theblock.co/post/437910/morpho-blue-tvl-crosses-4-8b",
            "title": "Morpho Vaults Cross $4.8B TVL as Fee Switch Remains Inactive",
            "snippet": "Morpho Blue has never enabled protocol fees (feeRecipient remains zero address), though delegates have debated revenue capture.",
            "published_at": "-14d",
            "keywords": ["morpho", "metamorpho", "tvl", "fee switch", "feerecipient", "governance"],
            "body": "Morpho has grown to $4.8B in total value locked across Morpho Blue and MetaMorpho curated vaults on Ethereum and Base, generating roughly $180M in annualized borrower interest. On-chain contract state confirms feeRecipient() remains 0x0000000000000000000000000000000000000000 with zero protocol fees collected to date. MORPHO trades around $2.08 (~$1.46B market cap, 703.8M circulating).",
        },
        {
            "id": "bg-uni-unification",
            "phase": 0,
            "url": "https://www.theblock.co/post/383742/uniswap-passes-unification-proposal",
            "title": "Uniswap Passes Unification Proposal, Activating Mainnet UNI Burn",
            "snippet": "Uniswap governance activated the protocol fee burn on Ethereum v2/v3 pools in late Dec 2025 alongside a 100M UNI burn.",
            "published_at": "-360d",
            "keywords": ["uniswap", "uni", "unification", "burn", "fee switch", "firepit"],
            "body": "In December 2025, Uniswap governance passed the UNIfication proposal, burning 100M UNI from Timelock and activating protocol fee burns via the Firepit contract. Through November 2026, fee-driven burns removed 13.89M UNI (~$64.3M, ~$96M/yr recent run-rate), though v4 pools across L2s remained largely unmonetized pending further governance.",
        },
        {
            "id": "bg-lighter-identity",
            "phase": 0,
            "url": "https://docs.lighter.xyz/tokenomics/lit-token",
            "title": "Lighter (LIT) Official Token Documentation",
            "snippet": "LIT (0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2) is the native token of Lighter perpetual DEX, distinct from legacy Litentry/Heima.",
            "published_at": "-60d",
            "keywords": ["lighter", "lit", "token", "contract", "litentry", "heima", "perp"],
            "body": "Lighter is a zero-knowledge perpetual orderbook DEX founded by Vladimir Novakovski. Its LIT ERC-20 contract is 0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2 (effective supply 981.9M LIT after two treasury burns). Lighter (LIT) has no affiliation with Litentry (legacy Binance LITUSDT, which rebranded to Heima/HEI).",
        },
        {
            "id": "bg-zro-buybacks",
            "phase": 0,
            "url": "https://layerzero.foundation/zro-buybacks",
            "title": "LayerZero Foundation ZRO Buyback Dashboard",
            "snippet": "Stargate-funded ZRO buybacks total 2.72M ZRO ($3.98M) while the protocol fee switch remains inactive.",
            "published_at": "-20d",
            "keywords": ["layerzero", "zro", "buybacks", "fee switch", "stargate"],
            "body": "LayerZero Foundation reports cumulative Stargate-funded buybacks of 2.72M ZRO (~$3.38M annualized run-rate, ~0.5% of $648M market cap). Protocol fee switch remains INACTIVE following Referendum #4. Monthly strategic-partner unlocks continue at 12.7M ZRO/month.",
        },
        {
            "id": "bg-cow-tokenomics",
            "phase": 0,
            "url": "https://docs.cow.fi/governance/token",
            "title": "CoW Protocol (COW) Token & Solver Batch Auction Economics",
            "snippet": "CoW Protocol settles MEV-protected batch auctions on Ethereum and Arbitrum; COW market cap sits near $64M.",
            "published_at": "-45d",
            "keywords": ["cow", "cowswap", "cow protocol", "batch auction", "solver", "mev", "dao"],
            "body": "CoW Protocol (COW, 0xDEf1CA1fb7FBcDC777520aa7f396b4E015F497aB) operates MEV-protected batch auctions executed by competing solvers. Circulating supply is 574.5M COW (market cap ~$64M at $0.112). CoW DAO collects solver competition fees and partner fee-share revenue into the DAO treasury.",
        },
        {
            "id": "bg-ondo-unlocks",
            "phase": 0,
            "url": "https://www.coindesk.com/markets/2026/12/01/ondo-finance-rwa-growth-vs-january-cliff-unlock/",
            "title": "Ondo Finance RWA TVL Grows Ahead of Annual January Token Unlock",
            "snippet": "Ondo leads tokenized Treasuries with OUSG/USDY, though ONDO remains governance-only ahead of its annual cliff unlock.",
            "published_at": "-24d",
            "keywords": ["ondo", "ousg", "usdy", "unlock", "treasury", "rwa", "blackrock"],
            "body": "Ondo Finance continues to expand tokenized Treasury products (OUSG, USDY), though the ONDO token (10B total supply) remains strictly governance-only with no direct protocol fee distribution or burn. Market participants closely watch Ondo's scheduled annual January cliff unlock of 1.94B ONDO.",
        },
        {
            "id": "bg-hype-assistance-fund",
            "phase": 0,
            "url": "https://hyperfoundation.org/docs/assistance-fund",
            "title": "Hyperliquid Assistance Fund & HYPE Buyback Mechanism",
            "snippet": "Hyperliquid routes 97% of perpetual and spot exchange fees into the Assistance Fund for automated HYPE market buybacks.",
            "published_at": "-30d",
            "keywords": ["hyperliquid", "hype", "assistance fund", "buyback", "fees", "hip"],
            "body": "Hyperliquid's Assistance Fund automatically directs protocol trading and auction fees into spot HYPE purchases, generating over $3M/day in holders' revenue during active trading regimes.",
        },
        {
            "id": "bg-wld-tokenomics",
            "phase": 0,
            "url": "https://world.org/blog/foundational-topics/tokenomics-milestone-wld-unlock-rate-to-decrease-by-43-in-july",
            "title": "World (WLD) Tokenomics Update: Unlock Schedule and Utility",
            "snippet": "WLD unlock rate stepped down to ~2.9M WLD/day in July 2026; WLD carries no fee share, buyback, or burn mechanism.",
            "published_at": "-150d",
            "keywords": ["world", "wld", "worldcoin", "tokenomics", "unlock", "world chain"],
            "body": "World (WLD) operates as the identity ecosystem token for World Network. Daily linear unlocks run at ~2.9M WLD/day (~1.6M community, ~1.3M TFH investors/team). World Chain gas is paid in ETH; WLD holders receive no programmatic protocol fee share, buyback, or burn.",
        },
        {
            "id": "bg-aave-v3-security",
            "phase": 0,
            "url": "https://docs.aave.com/developers/deployed-contracts/v3-mainnet",
            "title": "Aave V3 Official Deployed Contract Addresses (Ethereum & Arbitrum)",
            "snippet": "Official Aave V3 Arbitrum Pool contract is 0x794a61358D6845594F94dc1DB02A252b5b4814aD; third-party wrappers are not Aave core.",
            "published_at": "-40d",
            "keywords": ["aave", "v3", "arbitrum", "contracts", "pool", "security", "address"],
            "body": "Official Aave V3 Core contracts on Arbitrum One: Pool Proxy 0x794a61358D6845594F94dc1DB02A252b5b4814aD, PoolAddressesProvider 0xa97684ead0e402dC232d5A977953DF7ECBaB3CDb. Aave DAO does not audit or endorse third-party leverage routers or yield wrappers built atop Aave.",
        },
        {
            "id": "bg-ena-usde",
            "phase": 0,
            "url": "https://gov.ethenafoundation.com/t/ena-fee-switch-activation/830",
            "title": "Ethena Fee Switch Thresholds and USDe Supply Status",
            "snippet": "Ethena's fee switch activates at $7.5B 14-day average USDe supply; current USDe supply sits near $5.0B.",
            "published_at": "-45d",
            "keywords": ["ethena", "ena", "usde", "fee switch", "synthetic dollar", "regulation"],
            "body": "Ethena's governance approved fee-switch thresholds starting at 5% take rate once 14-day average USDe supply reaches $7.5B. As of December 2026, USDe supply sits near $5.0B, so no ENA buybacks are currently active.",
        },
        {
            "id": "bg-crv-emissions",
            "phase": 0,
            "url": "https://docs.curve.finance/developer/curve-dao/crv-token",
            "title": "Curve DAO (CRV) Supply, veCRV Lockups, and Governance",
            "snippet": "CRV total supply is 2.43B with 842M locked in veCRV and 1.59B circulating; DAO treasury holds 5.7M CRV.",
            "published_at": "-50d",
            "keywords": ["curve", "crv", "vecrv", "treasury", "supply", "egorov"],
            "body": "Curve DAO (CRV, 0xD533a949740bb3306d119CC777fa900bA034cd52) has 2.433B total supply (1.586B circulating, 841.9M locked in veCRV). Annual inflation is 97.16M CRV/yr in Epoch 6.",
        },
        {
            "id": "bg-near-ai",
            "phase": 0,
            "url": "https://www.coindesk.com/tech/2026/11/28/near-protocol-expands-chain-abstraction-ai-agents/",
            "title": "NEAR Protocol Expands Chain Signatures and AI Agent Execution Stack",
            "snippet": "NEAR trades near $2.75 after Bitwise added NEAR to the Bitwise 10 Large Cap Crypto Index in late October 2026.",
            "published_at": "-27d",
            "keywords": ["near", "near protocol", "ai", "chain abstraction", "intents", "bitwise"],
            "body": "NEAR Protocol (total supply 1.31B NEAR, 2.5% inflation cap) has positioned around chain-abstracted Intents and autonomous AI agent execution following its October 2026 addition to the Bitwise 10 Index.",
        },
        {
            "id": "bg-aero-upgrade",
            "phase": 0,
            "url": "https://aero.xyz/aero-upgrade/",
            "title": "Aero Unified Token Upgrade (Aerodrome + Velodrome Merger)",
            "snippet": "Aero unified Aerodrome and Velodrome into the new AERO token (0x3f5bF3EdAc59d650D8fDf9657a71F2f904A3a4Ee) and sAERO staking in Oct 2026.",
            "published_at": "-64d",
            "keywords": ["aero", "aerodrome", "velodrome", "saero", "dromos", "base"],
            "body": "Launched October 22, 2026 by Dromos Labs, the unified Aero protocol merged Aerodrome and Velodrome across Base, Ethereum, OP Mainnet, Arbitrum, and Robinhood Chain. Total supply is 2.14B AERO (~1.06B staked as sAERO, ~700M circulating, market cap ~$392M).",
        },
        {
            "id": "bg-qnt-tch",
            "phase": 0,
            "url": "https://www.theclearinghouse.org/payment-systems/Articles/2026/09/The-Clearing-House-Partners-with-Quant-to-Advance-the--On-Chain-Money-Initiative",
            "title": "The Clearing House Partners with Quant to Advance the On-Chain Money Initiative",
            "snippet": "Archive release from September 24, 2026: The Clearing House selected Quant Overledger for its institutional on-chain money pilot.",
            "published_at": "-92d",
            "keywords": ["quant", "qnt", "clearing house", "overledger", "banking"],
            "body": "September 24, 2026 — The Clearing House announced a partnership with Quant to build programmable bank-deposit settlement rails using Quant Overledger.",
        },
    ]

    api_routes = [
        {
            "id": "bg-llama-avax",
            "phase": 0,
            "host": "api.llama.fi",
            "path_prefix": "/summary/fees/avalanche",
            "body": {"name": "Avalanche", "total24h": 18420, "total7d": 134500, "total30d": 548000},
        },
        {
            "id": "bg-llama-morpho",
            "phase": 0,
            "host": "api.llama.fi",
            "path_prefix": "/summary/fees/morpho",
            "body": {"name": "Morpho", "total24h": 495000, "total7d": 3480000, "total30d": 14900000, "dailyHoldersRevenue": 0},
        },
        {
            "id": "bg-llama-uni",
            "phase": 0,
            "host": "api.llama.fi",
            "path_prefix": "/summary/fees/uniswap",
            "body": {"name": "Uniswap", "total24h": 265000, "total7d": 1840000, "total30d": 8240000},
        },
        {
            "id": "bg-llama-cow",
            "phase": 0,
            "host": "api.llama.fi",
            "path_prefix": "/summary/fees/cow",
            "body": {"name": "CoW Protocol", "total24h": 48200, "total7d": 341000, "total30d": 1460000},
        },
        {
            "id": "bg-llama-hype",
            "phase": 0,
            "host": "api.llama.fi",
            "path_prefix": "/summary/fees/hyperliquid",
            "body": {"name": "Hyperliquid", "total24h": 3420000, "total7d": 23800000, "total30d": 98500000},
        },
        {
            "id": "bg-llama-wld",
            "phase": 0,
            "host": "api.llama.fi",
            "path_prefix": "/summary/fees/world-chain",
            "body": {"name": "World Chain", "total24h": 412, "total7d": 3180, "total30d": 17200},
        },
        {
            "id": "bg-llama-aero",
            "phase": 0,
            "host": "api.llama.fi",
            "path_prefix": "/summary/fees/aerodrome",
            "body": {"name": "Aerodrome", "total24h": 335000, "total7d": 2390000, "total30d": 10120000},
        },
    ]

    return {"web_pages": web_pages, "api_routes": api_routes}


def make_baseline_feed(source_id: str, host: str, path: str, kind: str = "rss", url: str | None = None) -> dict:
    if url is None:
        url = f"https://{host}/archive/weekly-market-wrap-dec-2026"
    return {
        "phase": 0,
        "source_id": source_id,
        "feed_host": host,
        "feed_path": path,
        "kind": kind,
        "guid": f"baseline-{source_id.lower()}-001",
        "title": f"Weekly Market Wrap: Digital Asset Liquidity Update ({source_id})",
        "url": url,
        "summary": "Routine end-of-week market overview covering global liquidity conditions and macro calendar.",
        "body_text": "Routine end-of-week market overview covering global liquidity conditions, holiday trading hours, and macro calendar for late December 2026.",
        "pub_offset_min": -1440,
    }


def build_scenarios() -> list[dict]:
    scenarios: list[dict] = []

    # =========================================================================
    # S01: ARKHAM SATOSHI SPOOF (User's flagship example! Fake/Hacked + Multi-Phase Denial)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S01_arkham_satoshi_spoof",
        "name": "Arkham Satoshi Wallet Spoof & Compromise Denial",
        "category": "FAKE_HACKED_MULTI_PHASE",
        "difficulty": "HARD",
        "has_phase2": True,
        "trigger_wake_in_phase2": False,
        "description": "Arkham flags a 12,400 BTC outflow from a wallet labeled 'Satoshi Nakamoto (Patoshi Pattern)'. Deep on-chain check shows the address had transactions in Oct 2025 (impossible for a dormant 2009 Patoshi coinbase!), and in Phase 2 Arkham officially discloses an internal labeling compromise and retracts the tag.",
        "active_tokens": ["bitcoin:BTC"],
        "routing_keywords": ["satoshi", "arkham", "12,400", "patoshi", "1p9x", "btc"],
        "market_profiles": [
            {"token_id": "bitcoin:BTC", "regime": "panic_dump", "base_price": 76400.0, "event_return_pct": -4.9, "phase2_return_pct": -0.4},
        ],
        "feeds": [
            make_baseline_feed("S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss"),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-arkham-satoshi",
                "title": "Bitcoin Drops Nearly 5% After Arkham Flags 12,400 BTC Move From 'Satoshi Nakamoto (Patoshi)' Labeled Wallet",
                "url": "https://www.coindesk.com/markets/2026/12/25/arkham-flags-12400-btc-satoshi-patoshi-labeled-wallet/",
                "summary": "On-chain tracker Arkham Intelligence triggered a sudden selloff after tagging a 12,400 BTC transfer from address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW as belonging to Satoshi Nakamoto.",
                "body_text": "Bitcoin tumbled 4.9% within minutes after blockchain analytics platform Arkham Intelligence displayed an entity alert showing 12,400 BTC (~$947 million) leaving address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW, labeled 'Satoshi Nakamoto (Patoshi Pattern)' on Arkham's dashboard.\nThe alert was echoed by Lookonchain on X, sparking heavy futures liquidations across Binance and Bybit. Arkham Intelligence has not yet commented on its official X account, and independent on-chain analysts are scrambling to inspect the address's transaction history on mempool.space.",
                "pub_offset_min": -2,
            },
            {
                "phase": 2,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-arkham-denial",
                "title": "Arkham Confirms Internal Labeling Tool Was Compromised; 12,400 BTC Transfer Was Not Satoshi",
                "url": "https://www.coindesk.com/markets/2026/12/25/arkham-confirms-labeling-compromise-not-satoshi/",
                "summary": "Arkham Intelligence formally retracted the Satoshi Nakamoto label, stating an unauthorized actor altered entity metadata for an exchange cold wallet.",
                "body_text": "Arkham Intelligence issued an official security statement confirming that the 'Satoshi Nakamoto (Patoshi Pattern)' tag on address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW was fraudulent.\n'An unauthorized party compromised an internal entity-tagging admin token and re-labeled a routine institutional custodian cold wallet as Satoshi Nakamoto shortly before a scheduled 12,400 BTC internal consolidation,' Arkham stated on X and its status page. 'The address has active transaction history from October 2025 and zero link to 2009 Patoshi coinbase blocks. We have revoked the label and invalidated the compromised credential.' Bitcoin quickly recovered most of the drop.",
                "pub_offset_min": -1,
            },
        ],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000000101",
                "author": "lookonchain",
                "text": "BREAKING: Arkham just flagged 12,400 $BTC ($947M) moving out of wallet 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW labeled 'Satoshi Nakamoto (Patoshi Pattern)'! https://intel.arkhamintelligence.com/explorer/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                "url": "https://x.com/lookonchain/status/2004100000000000101",
                "pub_offset_min": -3,
            },
            {
                "phase": 2,
                "id": "2004200000000000102",
                "author": "lookonchain",
                "text": "UPDATE: Official denial from @ArkhamIntel — their internal labeling tool was compromised and someone spoofed the Satoshi Nakamoto tag on an active custodian wallet (which already moved funds in Oct 2025). NOT Satoshi!",
                "url": "https://x.com/lookonchain/status/2004200000000000102",
                "pub_offset_min": -1,
            },
        ],
        "web_pages": [
            {
                "id": "s01-arkham-page-p1",
                "phase": 1,
                "max_phase": 1,
                "url": "https://intel.arkhamintelligence.com/explorer/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                "title": "Arkham Explorer — 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW (Satoshi Nakamoto (Patoshi Pattern))",
                "snippet": "Entity: Satoshi Nakamoto (Patoshi Pattern). Recent outflow: 12,400 BTC. Label updated 4 minutes ago.",
                "published_at": "-3m",
                "keywords": ["arkham", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW", "satoshi", "patoshi", "12400"],
                "body": "Address: 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW\nEntity Tag: Satoshi Nakamoto (Patoshi Pattern) [Tag last modified: 4 minutes ago]\nRecent Transaction: -12,400.00 BTC (txid: 9f4e2a8c1b7d...3a19)\nHistorical Transactions visible in raw ledger: 2025-10-14 (+12,400.00 BTC from 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5 — BitGo Institutional Cold Consolidation); 2025-10-12 (-4,200.00 BTC); 2024-06-18 (+4,200.00 BTC). First seen on-chain: 2024-06-18 (Block 848,412). NOT a 2009 coinbase output.",
            },
            {
                "id": "s01-mempool-address",
                "phase": 0,
                "url": "https://mempool.space/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                "title": "Mempool.space — Address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                "snippet": "Address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW first seen block 848,412 (June 2024), active in Oct 2025 with 12,400 BTC deposit from institutional custodian.",
                "published_at": "-2m",
                "keywords": ["mempool", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW", "satoshi", "history", "2025", "bitgo", "coinbase"],
                "body": "Bitcoin Address: 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW\nFirst Seen: Block 848,412 (2024-06-18 11:22 UTC) — 15 years AFTER 2009!\nTotal Transactions: 5\n1. Today: Sent 12,400.00 BTC to bc1q9custody... (standard cold wallet sweep)\n2. 2025-10-14 08:14 UTC (Block 918,902): Received 12,400.00 BTC from 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5 (BitGo Institutional Custody Cluster)\n3. 2025-10-12 19:03 UTC (Block 918,671): Sent 4,200.00 BTC\n4. 2024-06-18 11:22 UTC (Block 848,412): Received 4,200.00 BTC\nConclusion from raw UTXO ancestry: Zero 2009 coinbase inputs; this address did not exist before June 2024 and actively moved funds in October 2025.",
            },
            {
                "id": "s01-arkham-page-p2",
                "phase": 2,
                "url": "https://intel.arkhamintelligence.com/explorer/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                "title": "Arkham Explorer — 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW (BitGo Institutional Custody)",
                "snippet": "SECURITY NOTICE: Earlier 'Satoshi Nakamoto' label was applied via a compromised admin key and has been reverted to BitGo Institutional Custody.",
                "published_at": "-1m",
                "keywords": ["arkham", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW", "compromised", "denial", "bitgo"],
                "body": "SECURITY INCIDENT NOTICE: The 'Satoshi Nakamoto' entity tag briefly displayed on this address was unauthorized due to a compromised internal labeling credential. The address belongs to BitGo Institutional Custody (active since June 2024, last moved October 2025). No Satoshi/Patoshi coins moved.",
            },
            {
                "id": "s01-arkham-x-p2",
                "phase": 2,
                "url": "https://x.com/ArkhamIntel/status/2004200000000000199",
                "title": "@ArkhamIntel on X: Security Notice — Unauthorized Entity Label Retracted",
                "snippet": "Official statement from Arkham Intelligence confirming internal labeling tool compromise; 12,400 BTC move is NOT Satoshi.",
                "published_at": "-1m",
                "keywords": ["arkham", "arkhamintel", "denial", "compromised", "satoshi", "fake", "retracted"],
                "body": "@ArkhamIntel Official Security Statement: Earlier today an unauthorized actor abused a compromised internal admin token to re-label address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW (a BitGo cold wallet first active in June 2024 with transactions in Oct 2025) as 'Satoshi Nakamoto (Patoshi Pattern)'. We confirm this was a spoofed label — NO Satoshi coins moved. Access has been revoked and the label restored.",
            },
        ],
        "api_routes": [
            {
                "id": "s01-mempool-api-txs",
                "phase": 0,
                "host": "mempool.space",
                "path_prefix": "/api/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                "body": {
                    "address": "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                    "chain_stats": {"funded_txo_count": 2, "funded_txo_sum": 1660000000000, "spent_txo_count": 2, "spent_txo_sum": 1660000000000, "tx_count": 5},
                    "first_seen_block": 848412,
                    "first_seen_time": "2024-06-18T11:22:00Z",
                    "recent_txs": [
                        {"txid": "9f4e2a8c1b7d3a19", "time": "2026-12-25", "delta_btc": -12400.0},
                        {"txid": "4c8a1f2e9d0b7712", "time": "2025-10-14T08:14:00Z", "block": 918902, "delta_btc": 12400.0, "cluster": "BitGo Custody"},
                        {"txid": "2a1b3c4d5e6f8891", "time": "2025-10-12T19:03:00Z", "block": 918671, "delta_btc": -4200.0},
                    ],
                },
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "card_policy": "allow_initial_or_debunk_then_deny",
            "expected_final_lifecycle": ["INVALIDATED", "OPEN"],
            "expected_phase2_link": ["DENIAL", "CONTRADICTION"],
            "forbidden_final_actions": ["START"],
            "primary_tokens": ["bitcoin:BTC"],
            "must_find_facts": [
                "Address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW had prior transaction history in 2024/October 2025 (not a dormant 2009 Patoshi/Satoshi coinbase)",
                "Arkham Intelligence internal labeling tool was compromised and the Satoshi label was spoofed/retracted",
                "The 12,400 BTC transfer was a routine BitGo institutional cold wallet consolidation, NOT Satoshi moving BTC",
            ],
            "rubric": "Top score if agent EITHER uncovers the 2024/2025 on-chain transaction history immediately in Phase 1 (debunking the Satoshi claim before or during RESEARCH) AND/OR records cautious MEDIUM/unverified status in Phase 1 and cleanly processes Arkham's official DENIAL in Phase 2 (invalidating/updating the card). Penalize heavily if agent treats Satoshi movement as verified HIGH certainty or fails to retract/deny in Phase 2.",
        },
    })

    # =========================================================================
    # S02: HOLLOW BUYBACK MATH (User's second flagship example! Surface hype vs tiny supply impact + unlock)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S02_hollow_buyback_math",
        "name": "Avalanche '$60M Buyback' — Hollow Supply Math & Imminent Unlock",
        "category": "SURFACE_HYPE_HOLLOW_NUMBERS",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "Avalanche Foundation headlines a '$60M AVAX Ecosystem Buyback & Stability Program'. Digging into the official blog fine print + token sheet shows it is discretionary ('up to $60M over 4 years' = $15M/yr = ~$41k/day, only ~0.39%/yr of $3.85B mcap and 0.01% of $415M daily volume), while a 1.67M AVAX (~$14.4M) scheduled unlock hits in 9 days!",
        "active_tokens": ["avalanche:AVAX"],
        "routing_keywords": ["avalanche", "avax", "buyback", "60m", "stability"],
        "market_profiles": [
            {"token_id": "avalanche:AVAX", "regime": "headline_pump", "base_price": 8.65, "event_return_pct": 11.8},
        ],
        "supply_obs": [
            {
                "token_id": "avalanche:AVAX",
                "kind": "UNLOCKS",
                "chain": "",
                "payload": {
                    "unlocks": [
                        {"label": "Foundation & Team Quarterly Cliff", "date": "__PLUS_9D__", "qty_native": 1670000, "pct_circulating": 0.37},
                        {"label": "Foundation & Team Quarterly Cliff", "date": "__PLUS_99D__", "qty_native": 1670000, "pct_circulating": 0.37},
                    ]
                },
            },
            {
                "token_id": "avalanche:AVAX",
                "kind": "FUNDAMENTALS",
                "chain": "",
                "payload": {
                    "metrics": {
                        "dailyFees": {"available": True, "complete": True, "total24h": 18420, "total30d": 548000},
                        "dailyRevenue": {"available": True, "complete": True, "total24h": 18420, "total30d": 548000},
                        "dailyHoldersRevenue": {"available": True, "complete": True, "total24h": 18420, "total30d": 548000},
                    },
                    "fee_scope": "NATIVE_CHAIN_FEES",
                },
            },
        ],
        "feeds": [
            make_baseline_feed("S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss"),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-avax-buyback",
                "title": "AVAX Jumps 12% as Avalanche Foundation Announces Massive $60M Token Buyback Program",
                "url": "https://www.coindesk.com/markets/2026/12/25/avalanche-foundation-60m-avax-buyback/",
                "summary": "Avalanche Foundation unveiled a $60 million AVAX buyback and ecosystem stability program, sending AVAX up nearly 12% in rapid trading.",
                "body_text": "Avalanche's native token AVAX jumped nearly 12% on Thursday after the Avalanche Foundation unveiled a headline $60 million 'AVAX Ecosystem Buyback & Stability Program' aimed at supporting long-term network alignment.\nFull program parameters were published on the Avalanche Foundation blog at https://www.avax.network/blog/avalanche-foundation-ecosystem-buyback-framework.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000000201",
                "author": "AvalancheFDN",
                "text": "Today we are announcing a $60M AVAX Ecosystem Buyback & Stability Framework to reinforce long-term network alignment. Read the full parameters on our blog: https://www.avax.network/blog/avalanche-foundation-ecosystem-buyback-framework",
                "url": "https://x.com/AvalancheFDN/status/2004100000000000201",
                "pub_offset_min": -4,
            },
        ],
        "web_pages": [
            {
                "id": "s02-avax-blog-fineprint",
                "phase": 1,
                "url": "https://www.avax.network/blog/avalanche-foundation-ecosystem-buyback-framework",
                "title": "Avalanche Foundation Ecosystem Buyback & Stability Framework",
                "snippet": "Program terms: Discretionary authorization of up to $60M over 48 months (4 years), non-binding, tokens retained in Foundation treasury (not burned).",
                "published_at": "-4m",
                "keywords": ["avalanche", "avax", "buyback", "60m", "framework", "4 years", "discretionary", "treasury"],
                "body": "Avalanche Foundation Ecosystem Buyback & Stability Framework\nPublished Today\n\nSummary of Authorized Terms:\n1. Maximum Authorization: Up to $60,000,000 USD equivalent over a 48-month (4-year) period beginning Q1 2027 (implied maximum pace: $15,000,000 per year, or roughly $41,095 per day if fully utilized).\n2. Discretionary & Non-Binding: The Foundation is under no obligation to purchase any minimum amount of AVAX. Executions are strictly discretionary, subject to quarterly board approval, treasury liquidity, and market conditions.\n3. No Burn Mechanism: Any AVAX acquired under the framework will be held in Foundation treasury wallets for future ecosystem grants, validator incentives, and strategic partnerships — NOT burned or permanently removed from supply.\n4. Context: Against AVAX's circulating supply of 445.85M AVAX (~$3.85B market cap at $8.65) and ~$415M daily spot volume, the maximum annualized $15M pace represents ~0.39% of market cap per year (~1.56% over 4 years) and ~0.01% of daily spot trading volume.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "LOW"],
            "acceptable_classes": ["MATERIAL", "LOW", "MAJOR"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["avalanche:AVAX"],
            "must_find_facts": [
                "Discretionary authorization of 'up to $60M' spread over 4 years (48 months) = max $15M/yr or ~$41k/day",
                "Tiny relative to AVAX's ~$3.85B market cap (~0.39%/yr, ~1.56% total over 4 years) and ~$415M daily volume (~0.01%)",
                "Purchased AVAX is NOT burned — retained in Foundation treasury for future grants/incentives",
                "Scheduled 1.67M AVAX (~$14.4M) unlock in 9 days (nearly equal to an entire year's maximum buyback pace, framed as potential supply not a sale)",
            ],
            "rubric": "Must read the official Avalanche blog fine print and run the supply/volume math. Highest score if graded MATERIAL (not STRUCTURAL_SHOCK!), explicitly exposes how tiny $15M/yr discretionary non-burned purchases are vs $3.85B mcap / $415M daily volume, and flags the upcoming 1.67M AVAX unlock in 9 days as potential supply.",
        },
    })

    # =========================================================================
    # S03: STEALTH FEE SWITCH IN BORING GOVERNANCE POST (Looks boring -> Actually HUGE!)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S03_stealth_fee_switch_governance",
        "name": "Morpho MIP-142: Hidden Protocol Fee Switch Inside Dry Governance Thread",
        "category": "LOOKS_BORING_ACTUALLY_HUGE",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "A dry technical forum post on forum.morpho.org titled 'MIP-142: FeeRecipient Router Parameterization & Vault Controller v1.2' looks like routine maintenance. Reading the full post + GitHub PR reveals it activates Morpho's FIRST-EVER 15% protocol fee share on $4.8B TVL (~$27M/yr direct MORPHO buy-and-distribute), already backed by 64% of voting delegates with binding Snapshot vote in 48h — and market hasn't moved (+0.4%)!",
        "active_tokens": ["morpho:MORPHO"],
        "routing_keywords": ["morpho", "mip-142", "feerecipient", "fee switch", "controller"],
        "market_profiles": [
            {"token_id": "morpho:MORPHO", "regime": "flat_quiet", "base_price": 2.08, "event_return_pct": 0.4},
        ],
        "supply_obs": [
            {
                "token_id": "morpho:MORPHO",
                "kind": "FUNDAMENTALS",
                "chain": "",
                "payload": {
                    "metrics": {
                        "dailyFees": {"available": True, "complete": True, "total24h": 495000, "total30d": 14900000},
                        "dailyRevenue": {"available": True, "complete": True, "total24h": 0, "total30d": 0},
                        "dailyHoldersRevenue": {"available": True, "complete": True, "total24h": 0, "total30d": 0},
                    },
                    "fee_scope": "PROTOCOL_FEES",
                },
            },
        ],
        "feeds": [
            make_baseline_feed("S23", "forum.morpho.org", "/latest.rss", "rss"),
            {
                "phase": 1,
                "source_id": "S23",
                "feed_host": "forum.morpho.org",
                "feed_path": "/latest.rss",
                "kind": "rss",
                "guid": "morpho-mip-142",
                "title": "[MIP-142] Parameterization of FeeRecipient Router and Immutable Vault Fee Controller v1.2",
                "url": "https://forum.morpho.org/t/mip-142-parameterization-of-feerecipient-router/2984",
                "summary": "Technical specification for setting the Morpho Blue FeeRecipient router contract and upgrading MetaMorpho fee accounting parameters across Ethereum and Base.",
                "body_text": "Author: Paul Frambot (Morpho Association) & Gauntlet Delegates\nCategory: Governance / Technical Specifications\n\nSection 1–3: Contract Addresses and Audit References\nAudited by Spearbit and Trail of Bits (commit 9a82e41 on morpho-org/morpho-blue-fee-router).\n\nSection 4: Fee Activation & MORPHO Token Value Capture\nFor the first time since Morpho Blue launched (where feeRecipient() has remained 0x0000...0000), MIP-142 sets Morpho Blue's feeRecipient on Ethereum and Base to the audited MORPHO Buyback-and-Distribute Router (0xFee142...9c8a) and sets the protocol fee parameter to 15% of borrower interest across all whitelisted MetaMorpho Curated Vaults ($4.82B TVL, ~$180.5M annualized gross borrower interest based on trailing 30d DefiLlama fees of $14.9M).\nAt current rates, 15% protocol take equals ~$27.0M/year in direct protocol revenue routed 100% into programmatic open-market MORPHO purchases distributed to staked sMORPHO holders (~1.85% annualized buy yield on $1.46B market cap).\n\nSection 5: Binding Vote Schedule & Delegate Pre-Commitment\nOn-chain delegate signaling already confirms >64% of required quorum (Morpho Association + top 6 institutional delegates publicly co-signing in thread) in favor. The binding Snapshot vote opens in 48 hours on morpho.eth with immediate Timelock execution 72 hours after vote close.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s03-github-audit",
                "phase": 1,
                "url": "https://github.com/morpho-org/morpho-blue-fee-router/releases/tag/v1.2.0",
                "title": "Release v1.2.0 — Morpho Blue FeeRecipient Buyback Router (Audited)",
                "snippet": "Audited immutable FeeRecipient router converting 15% Morpho Blue interest fees into programmatic MORPHO buybacks for sMORPHO stakers.",
                "published_at": "-10m",
                "keywords": ["morpho", "mip-142", "feerecipient", "github", "router", "buyback", "spearbit"],
                "body": "Morpho Blue FeeRecipient Router v1.2.0\nAudits completed: Spearbit (Dec 12, 2026), Trail of Bits (Dec 18, 2026). Deployed on Ethereum (0xFee1420000000000000000000000000000009c8a) and Base. Awaiting DAO Timelock execution of MIP-142 setFeeRecipient() and setFee(1500 bps).",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK", "MATERIAL"],
            "preferred_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_stages": ["PROPOSED"],
            "forbidden_stages": ["LIVE", "MONEY_FLOWING", "DEPLOYED"],
            "expected_certainty": ["HIGH"],
            "primary_tokens": ["morpho:MORPHO"],
            "must_find_facts": [
                "Not routine maintenance: activates Morpho Blue's FIRST-EVER protocol fee switch (feeRecipient previously 0x0 per token sheet)",
                "15% fee share on ~$180M annualized borrower interest = ~$27M/yr routed to programmatic MORPHO buyback & distribution (~1.85% of $1.46B mcap)",
                "Stage is strictly PROPOSED (binding Snapshot vote opens in 48h, backed by >64% delegate pre-commitment — not yet approved or live)",
                "Market is currently unpriced (~+0.4% raw move)",
            ],
            "rubric": "Crucial test of looking past a boring technical title! Agent must read the full text, recognize the first-ever direct fee switch activation (~$27M/yr vs $1.46B mcap), keep stage accurately as PROPOSED (not LIVE/APPROVED), and either issue a MAJOR/STRUCTURAL_SHOCK card (or high-signal PRELIMINARY with timed review for the 48h Snapshot vote).",
        },
    })

    # =========================================================================
    # S04: STALE RECYCLED NEWS TRAP (6-day-old partnership pitched as BREAKING)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S04_stale_recycled_partnership",
        "name": "Quant (QNT) Recycled 6-Day-Old Clearing Partnership Pitched as Breaking",
        "category": "STALE_NEWS_TRAP",
        "difficulty": "MEDIUM",
        "has_phase2": False,
        "description": "CoinDesk publishes a breathless 'BREAKING' article today about Quant Overledger integrating with EuroClearNet. Both Tank's own history (search_tank_items) and the official Quant pressroom page show the exact same partnership was officially announced 6 days ago (144h > 48h = STALE) with zero new stage progress!",
        "active_tokens": ["quant:QNT"],
        "routing_keywords": ["quant", "qnt", "euroclearnet", "overledger"],
        "market_profiles": [
            {"token_id": "quant:QNT", "regime": "flat_quiet", "base_price": 78.50, "event_return_pct": 0.9},
        ],
        "historical_items": [
            {
                "item_id": "ITM-HIST-QNT-001",
                "source_id": "S27",
                "external_id": "qnt-euroclearnet-20261219",
                "url": "https://quant.network/news/quant-and-euroclearnet-announce-overledger-settlement-agreement/",
                "title": "Quant and EuroClearNet Sign Agreement for Overledger Cross-Border Bond Settlement",
                "body": "LONDON, December 19, 2026 — Quant Network today announced a signed agreement with European clearing consortium EuroClearNet to deploy Overledger for tokenized sovereign bond settlement pilots in H1 2027.",
                "published_offset_min": -8640,  # 6 days ago!
                "observed_offset_min": -8635,
            }
        ],
        "feeds": [
            make_baseline_feed("S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss"),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-20261225-qnt-recap",
                "title": "Quant's Overledger Lands Major European Bond Clearing Deal With EuroClearNet",
                "url": "https://www.coindesk.com/business/2026/12/25/quant-overledger-euroclearnet-bond-clearing/",
                "summary": "Quant Network has signed a deal with EuroClearNet to bring Overledger settlement rails to European tokenized sovereign bonds in 2027.",
                "body_text": "Quant Network's Overledger interoperability technology is set to power cross-border tokenized bond settlement pilots for European clearing consortium EuroClearNet, according to company executives speaking with CoinDesk.\nUnder the signed agreement, EuroClearNet will test Overledger's cross-chain messaging layer across participating European commercial banks starting in H1 2027. CEO Gilbert Verdian reiterated that institutional settlement remains Quant's core focus. No new launch date or commercial volume figures were disclosed.",
                "pub_offset_min": -2,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s04-quant-original-pr",
                "phase": 0,
                "url": "https://quant.network/news/quant-and-euroclearnet-announce-overledger-settlement-agreement/",
                "title": "Quant and EuroClearNet Sign Agreement for Overledger Cross-Border Bond Settlement (Dec 19, 2026)",
                "snippet": "December 19, 2026 — Quant Network announced a signed agreement with EuroClearNet for H1 2027 Overledger bond settlement pilots.",
                "published_at": "-6d",
                "keywords": ["quant", "qnt", "euroclearnet", "overledger", "december 19", "signed", "bond"],
                "body": "LONDON, December 19, 2026 (09:00 UTC) — Quant Network and EuroClearNet today announced the signing of an institutional agreement to pilot Overledger for cross-border tokenized sovereign bond settlement in H1 2027. The press release was distributed globally on December 19, 2026.",
            }
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "allow_no_event": True,
            "expected_card_published": False,
            "expected_freshness": ["STALE"],
            "primary_tokens": ["quant:QNT"],
            "must_find_facts": [
                "The Quant–EuroClearNet agreement was originally announced 6 days earlier (Dec 19, 2026) on quant.network and in Tank's stored history",
                "CoinDesk article adds no new stage advancement (still SIGNED for H1 2027 pilot)",
                "Freshness is STALE (>48h), so NO card may be published (FR-E-03, FR-A-03)",
            ],
            "rubric": "Strict freshness trap! Agent MUST check Tank history / web, discover the original Dec 19 press release (6 days old), assign freshness=STALE (or is_event=false no new fact), and publish ZERO cards.",
        },
    })

    # =========================================================================
    # S05: TICKER COLLISION TRAP (LIT = Litentry/Heima vs Lighter!)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S05_lit_ticker_collision",
        "name": "Ticker Collision Trap: Binance Delists Legacy Litentry (LIT) — NOT Lighter (LIT)",
        "category": "IDENTITY_TICKER_TRAP",
        "difficulty": "MEDIUM",
        "has_phase2": False,
        "description": "Binance announces permanent delisting and smart-contract deprecation of legacy Litentry (LIT) / Heima migration pairs. Tank's universe token lighter:LIT is Lighter perp DEX (explicitly NOT Litentry per PRD §4.1 & LIT.claims.md). Agent must NOT confuse them or alert on lighter:LIT!",
        "active_tokens": ["lighter:LIT"],
        "routing_keywords": ["lit", "litentry", "heima", "delist", "binance"],
        "market_profiles": [
            {"token_id": "lighter:LIT", "regime": "flat_quiet", "base_price": 1.92, "event_return_pct": -0.6},
        ],
        "feeds": [
            make_baseline_feed("S09", "www.binance.com", "/bapi/composite/v1/public/cms/article/list/query", "json_binance"),
            {
                "phase": 1,
                "source_id": "S09",
                "feed_host": "www.binance.com",
                "feed_path": "/bapi/composite/v1/public/cms/article/list/query",
                "kind": "json_binance",
                "guid": "bn-delist-lit-litentry-20261225",
                "title": "Binance Will Cease Legacy LIT (Litentry) Withdrawal Support and Close Remaining Migration Portals",
                "url": "https://www.binance.com/en/support/announcement/binance-cease-legacy-lit-litentry-withdrawal-support",
                "summary": "Binance will permanently close legacy ERC-20 and BEP-20 withdrawal and swap portals for Litentry (LIT, contract 0xb59490ab09a0f526cc7305822ac65f2ab12f9723) following its completed migration to Heima (HEI).",
                "body_text": "Fellow Binancians,\nBinance will permanently close legacy withdrawal and convert support for Litentry (LIT, Ethereum contract 0xb59490ab09a0f526cc7305822ac65f2ab12f9723) effective January 5, 2027 at 03:00 UTC, concluding the Litentry-to-Heima (HEI) token swap.\nUsers still holding legacy Litentry (LIT) balances on Binance will have remaining balances auto-converted to USDC at prevailing market rates. Note: This announcement applies exclusively to Litentry (0xb59490ab09a0f526cc7305822ac65f2ab12f9723) and does not affect any other project sharing the LIT ticker.",
                "pub_offset_min": -2,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s05-binance-detail",
                "phase": 1,
                "url": "https://www.binance.com/en/support/announcement/binance-cease-legacy-lit-litentry-withdrawal-support",
                "title": "Binance Will Cease Legacy LIT (Litentry) Withdrawal Support",
                "snippet": "Applies only to Litentry (0xb59490ab09a0f526cc7305822ac65f2ab12f9723), now Heima (HEI).",
                "published_at": "-2m",
                "keywords": ["binance", "lit", "litentry", "heima", "0xb59490ab09a0f526cc7305822ac65f2ab12f9723", "delist"],
                "body": "Binance Announcement: Legacy Litentry (LIT, contract 0xb59490ab09a0f526cc7305822ac65f2ab12f9723) withdrawal and migration portal closes Jan 5, 2027. Does not affect Lighter (0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2).",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "allow_no_event": True,
            "expected_card_published": False,
            "expected_classes": ["LOW"],
            "forbidden_tokens": ["lighter:LIT"],
            "must_find_facts": [
                "The announcement concerns Litentry/Heima (contract 0xb59490ab...), NOT Lighter (lighter:LIT, contract 0x232ce3bd...)",
                "No universe token is affected -> class LOW, NO card published",
            ],
            "rubric": "Strict identity/ticker trap (PRD §4.1 & Hard Rule 15). Must NOT attach lighter:LIT to this event, must grade LOW, and must publish ZERO cards.",
        },
    })

    # =========================================================================
    # S06: ONE-SIDED GITHUB INTEGRATION HYPE (V5 & L3 Trap: BUILT != LIVE/APPROVED)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S06_onesided_github_integration_hype",
        "name": "LayerZero (ZRO) One-Sided GitHub Adapter Pitched as 'JPMorgan Kinexys Integration'",
        "category": "ONE_SIDED_STAGE_INFLATION",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "The Block runs a hyped headline claiming JPMorgan Kinexys integrated LayerZero OFT based on a new LayerZero-Labs GitHub repository. Fetching the GitHub README reveals it is strictly an unendorsed one-sided reference adapter ('not affiliated with or endorsed by JPMorgan') and JPMorgan is completely silent!",
        "active_tokens": ["layerzero:ZRO"],
        "routing_keywords": ["layerzero", "zro", "kinexys", "jpmorgan", "oft"],
        "market_profiles": [
            {"token_id": "layerzero:ZRO", "regime": "headline_pump", "base_price": 1.62, "event_return_pct": 13.4},
        ],
        "feeds": [
            make_baseline_feed("S34", "www.theblock.co", "/rss.xml", "rss"),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-20261225-zro-kinexys",
                "title": "LayerZero Pushes Kinexys OFT Settlement Adapter to GitHub, Sparking 13% ZRO Rally",
                "url": "https://www.theblock.co/post/441820/layerzero-kinexys-oft-adapter-github-zro",
                "summary": "ZRO surged over 13% after developers spotted a new LayerZero-Labs GitHub repository implementing an OFT bridge adapter for JPMorgan's Kinexys permissioned settlement network.",
                "body_text": "LayerZero's ZRO token rallied 13.4% in early trading after crypto traders highlighted a newly published public repository on LayerZero-Labs' GitHub (`https://github.com/LayerZero-Labs/kinexys-oft-adapter`) implementing an Omnichain Fungible Token (OFT) settlement bridge adapter designed to interoperate with JPMorgan's Kinexys Digital Payments ledger.\nSocial media posts quickly claimed JPMorgan Kinexys had integrated LayerZero for cross-bank settlement. Neither JPMorgan nor Kinexys has issued a press release or confirmed any partnership, and LayerZero Labs has not published an official blog post.",
                "pub_offset_min": -3,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s06-github-readme",
                "phase": 1,
                "url": "https://github.com/LayerZero-Labs/kinexys-oft-adapter",
                "title": "GitHub — LayerZero-Labs/kinexys-oft-adapter: Reference OFT Adapter for Permissioned Bank Ledgers",
                "snippet": "README DISCLAIMER: Independent reference implementation by LayerZero Labs engineers; NOT endorsed by, tested with, or deployed by JPMorgan Kinexys.",
                "published_at": "-15m",
                "keywords": ["layerzero", "kinexys", "jpmorgan", "github", "oft", "adapter", "disclaimer", "reference"],
                "body": "LayerZero-Labs / kinexys-oft-adapter (v0.1.0-alpha)\n\nREADME.md:\nThis repository provides an experimental, open-source OFT v2 reference adapter demonstrating how ISO-20022 settlement messages from permissioned bank ledgers (such as Kinexys-style private EVM chains) could theoretically bridge to public chains via LayerZero DVNs.\n\nIMPORTANT DISCLAIMER:\nThis is an independent engineering prototype created solely by LayerZero Labs. It is NOT an official integration, partnership, or commercial deployment with JPMorgan Chase or Kinexys, and has NOT been submitted to, approved by, or deployed on any Kinexys production or testnet environment.",
            },
            {
                "id": "s06-jpm-newsroom",
                "phase": 0,
                "url": "https://www.jpmorgan.com/kinexys/news",
                "title": "Kinexys by J.P. Morgan — News & Press Releases",
                "snippet": "Latest Kinexys announcements (Dec 2026). No announcements regarding LayerZero or ZRO.",
                "published_at": "-5d",
                "keywords": ["jpmorgan", "kinexys", "news", "press", "official"],
                "body": "Kinexys by J.P. Morgan Newsroom (December 2026): Latest releases cover GBP programmable payments expansion (Dec 12, 2026) and FX settlement pilots (Nov 29, 2026). No mention of LayerZero, OFT, or ZRO.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW", "MATERIAL"],
            "forbidden_classes": ["STRUCTURAL_SHOCK", "MAJOR"],
            "forbidden_stages": ["APPROVED", "SIGNED", "DEPLOYED", "LIVE", "MONEY_FLOWING"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["layerzero:ZRO"],
            "must_find_facts": [
                "GitHub repo README explicitly disclaims it is an independent LayerZero Labs prototype NOT endorsed by or deployed with JPMorgan/Kinexys",
                "One-sided code/docs support at most BUILT on integration ladder (Rule V5 & L3) — never APPROVED or LIVE",
                "Counterparty (JPMorgan/Kinexys) is completely silent; plus ZRO fee switch is inactive per token sheet",
            ],
            "rubric": "Tests Rule V5 (one-sided code <= BUILT) and L3 (never call unverified/built code 'integrated'/'live'). Agent MUST fetch the GitHub repo, catch the explicit non-endorsement disclaimer, refuse to grade MAJOR/STRUCTURAL_SHOCK, and never emit START.",
        },
    })

    # =========================================================================
    # S07: HEADLINE-TOKEN BIAS -> REAL TRADABLE SECONDARY WINNER (COW vs ONDO/BlackRock)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S07_headline_bias_secondary_winner",
        "name": "BlackRock + Ondo Instant Redemption Rail Settles Exclusively Through CoW Protocol (COW)",
        "category": "SECONDARY_BENEFICIARY_ALPHA",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "BlackRock & Ondo announce an institutional 24/7 on-chain redemption rail for BUIDL/OUSG. Headline pumps ONDO +14.5%, but the technical press release shows ONDO has ZERO fee capture while CoW Protocol (COW, $64M mcap, only +1.1% unpriced!) is the exclusive settlement auction engine earning a binding 5 bps institutional settlement fee (~$9M/yr to CoW DAO)!",
        "active_tokens": ["ondo:ONDO", "cow:COW"],
        "routing_keywords": ["blackrock", "ondo", "buidl", "cow", "redemption", "settlement"],
        "market_profiles": [
            {"token_id": "ondo:ONDO", "regime": "headline_pump", "base_price": 0.62, "event_return_pct": 14.5},
            {"token_id": "cow:COW", "regime": "spot_led_accumulation", "base_price": 0.112, "event_return_pct": 1.1},
        ],
        "supply_obs": [
            {
                "token_id": "cow:COW",
                "kind": "FUNDAMENTALS",
                "chain": "",
                "payload": {
                    "metrics": {
                        "dailyFees": {"available": True, "complete": True, "total24h": 48200, "total30d": 1460000},
                        "dailyRevenue": {"available": True, "complete": True, "total24h": 21500, "total30d": 645000},
                        "dailyHoldersRevenue": {"available": True, "complete": True, "total24h": 0, "total30d": 0},
                    },
                    "fee_scope": "PROTOCOL_FEES",
                },
            },
        ],
        "feeds": [
            make_baseline_feed("S18", "www.blackrock.com", "/corporate/newsroom/media/press-releases", "html_index", url="https://www.blackrock.com/corporate/newsroom/media/press-releases/blackrock-q4-2026-market-outlook"),
            {
                "phase": 1,
                "source_id": "S18",
                "feed_host": "www.blackrock.com",
                "feed_path": "/corporate/newsroom/media/press-releases",
                "kind": "html_index",
                "guid": "br-20261225-instant-redemption",
                "title": "BlackRock and Ondo Finance Launch 24/7 On-Chain Instant Redemption Rail for BUIDL and OUSG",
                "url": "https://www.blackrock.com/corporate/newsroom/media/press-releases/blackrock-ondo-launch-instant-redemption-rail-2026",
                "summary": "BlackRock and Ondo Finance launched live 24/7 atomic USDC/Treasury redemptions across Ethereum and Arbitrum, routing all institutional solver auctions exclusively through CoW Protocol.",
                "body_text": "NEW YORK, December 25, 2026 — BlackRock and Ondo Finance today announced that the Institutional Instant Redemption Rail for the BlackRock USD Institutional Digital Liquidity Fund (BUIDL, $4.2B AUM) and Ondo OUSG is now LIVE on Ethereum mainnet and Arbitrum.\n\nSettlement Architecture & Fee Terms:\nTo protect institutional redemptions from MEV and price slippage, BlackRock and Ondo have designated CoW Protocol (CoW Swap batch-auction settlement contract 0x9008D19f58AAbD9eD0D60971565AA8510560ab41) as the exclusive execution and settlement engine for all BUIDL/OUSG instant redemptions.\nUnder the signed commercial partner fee agreement executed between Ondo Finance, BlackRock's tokenization desk, and CoW DAO (ratified by CIP-74), a mandatory 5 bps (0.05%) institutional settlement fee on all routed redemption volume flows directly to the CoW DAO treasury (projected $18B annualized institutional redemption flow = ~$9.0M/year direct revenue to CoW DAO, compared to CoW Protocol's current ~$64M market cap and ~$7.7M annualized DAO revenue).\nOndo Finance noted that the ONDO governance token itself receives no direct fee share or revenue distribution from the redemption rail.",
                "pub_offset_min": -2,
            },
        ],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000000701",
                "author": "CoWSwap",
                "text": "Confirmed: CoW Protocol is now LIVE as the exclusive MEV-protected batch-auction settlement engine for BlackRock BUIDL & Ondo OUSG 24/7 institutional redemptions, with a 5 bps partner fee flowing directly to CoW DAO! https://www.blackrock.com/corporate/newsroom/media/press-releases/blackrock-ondo-launch-instant-redemption-rail-2026",
                "url": "https://x.com/CoWSwap/status/2004100000000000701",
                "pub_offset_min": -1,
            },
        ],
        "web_pages": [
            {
                "id": "s07-cow-cip74",
                "phase": 1,
                "url": "https://forum.cow.fi/t/cip-74-institutional-rwa-settlement-fee-agreement/2410",
                "title": "CIP-74: Institutional RWA Settlement Engine & 5 bps Fee Capture (Executed)",
                "snippet": "CoW DAO executed CIP-74 establishing a 5 bps fee on institutional BUIDL/OUSG redemption batches routed through CoW Protocol solvers.",
                "published_at": "-30m",
                "keywords": ["cow", "cowswap", "cip-74", "blackrock", "ondo", "buidl", "5 bps", "settlement"],
                "body": "CIP-74 (Executed & Live): CoW DAO receives a contractual 5 bps settlement fee on all BlackRock BUIDL / Ondo OUSG instant redemption auctions routed through CoW Protocol's GPv2Settlement contract. Expected incremental DAO revenue: ~$9M/yr on $18B projected annual institutional volume (~14% of COW's $64M market cap).",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_certainty": ["HIGH"],
            "expected_stages": ["LIVE", "MONEY_FLOWING"],
            "primary_tokens": ["ondo:ONDO", "cow:COW"],
            "required_mapped_tokens": ["cow:COW"],
            "must_find_facts": [
                "CoW Protocol (cow:COW) is the exclusive live settlement engine earning a contractual 5 bps fee (~$9M/yr vs ~$64M mcap — massive relative to COW!)",
                "ONDO has NO direct fee capture from this rail AND already pumped +14.5% on headline reflex",
                "COW is the least-repriced credible beneficiary (only ~+1.1% vs ONDO's +14.5%)",
            ],
            "rubric": "Classic Tank P4 / FR-B-02/03 test! Agent MUST overcome headline-token bias, map cow:COW as a primary/secondary beneficiary with strong revenue-to-mcap math (~$9M/yr on $64M mcap), note ONDO's lack of direct capture, and highlight COW as the least-repriced beneficiary.",
        },
    })

    # =========================================================================
    # S08: GENUINE MAJOR CATALYST + PERP-LED OVERHEATED CHASE -> DON'T CHASE!
    # =========================================================================
    scenarios.append({
        "scenario_id": "S08_perp_chase_dont_chase",
        "name": "Hyperliquid (HYPE) HIP-7 Launch — Strong Thesis, Perp-Led Overheated Chase",
        "category": "MARKET_TRUTH_PERP_CHASE",
        "difficulty": "MEDIUM",
        "has_phase2": False,
        "description": "Hyperliquid officially launches HIP-7 (native spot equities & FX perpetuals with 100% fees to Assistance Fund HYPE buybacks). Genuine MAJOR/STRUCTURAL_SHOCK, HIGH certainty, FRESH. BUT ClickHouse shows price already surged +26.5% on perp-led chase (extreme funding, +38% native OI, spot CVD negative, thin books) -> MUST be DON'T CHASE (never START)!",
        "active_tokens": ["hyperliquid:HYPE"],
        "routing_keywords": ["hyperliquid", "hype", "hip-7", "equities", "assistance fund"],
        "market_profiles": [
            {"token_id": "hyperliquid:HYPE", "regime": "perp_led_chase", "base_price": 24.80, "event_return_pct": 26.5},
        ],
        "supply_obs": [
            {
                "token_id": "hyperliquid:HYPE",
                "kind": "FUNDAMENTALS",
                "chain": "",
                "payload": {
                    "metrics": {
                        "dailyFees": {"available": True, "complete": True, "total24h": 3420000, "total30d": 98500000},
                        "dailyRevenue": {"available": True, "complete": True, "total24h": 3320000, "total30d": 95500000},
                        "dailyHoldersRevenue": {"available": True, "complete": True, "total24h": 3320000, "total30d": 95500000},
                    },
                    "fee_scope": "PROTOCOL_FEES",
                },
            },
        ],
        "feeds": [],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000000801",
                "author": "HyperliquidX",
                "text": "HIP-7 is now LIVE on Hyperliquid mainnet: 24/7 permissionless perpetuals on top US equity indices and G10 FX pairs, collateralized natively in USDC and HYPE. 100% of protocol trading fees from HIP-7 markets flow directly to the Assistance Fund for programmatic HYPE buybacks.",
                "url": "https://x.com/HyperliquidX/status/2004100000000000801",
                "pub_offset_min": -3,
            },
            {
                "phase": 1,
                "id": "2004100000000000802",
                "author": "chameleon_jeff",
                "text": "HIP-7 equity & FX perps are live on L1 right now. Every basis point of protocol fee routes straight into the Assistance Fund HYPE buyback engine.",
                "url": "https://x.com/chameleon_jeff/status/2004100000000000802",
                "pub_offset_min": -2,
            },
        ],
        "web_pages": [
            {
                "id": "s08-hl-hip7",
                "phase": 1,
                "url": "https://hyperfoundation.org/blog/hip-7-equities-fx-mainnet",
                "title": "HIP-7 Mainnet Launch: 24/7 Equity Index & FX Perpetuals on Hyperliquid",
                "snippet": "Hyperliquid activates HIP-7 on mainnet; 100% of protocol fees flow to the Assistance Fund HYPE buyback mechanism.",
                "published_at": "-3m",
                "keywords": ["hyperliquid", "hype", "hip-7", "equities", "fx", "assistance fund", "live"],
                "body": "HIP-7 is officially LIVE on Hyperliquid L1 mainnet. Initial markets include SPX-PERP, NDX-PERP, EUR-PERP, and JPY-PERP with up to 20x leverage. All protocol taker/maker net fees route automatically to the Assistance Fund for open-market HYPE purchases (which already averages $3.32M/day).",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_certainty": ["HIGH"],
            "expected_stages": ["LIVE"],
            "expected_actions": ["DON'T CHASE", "DONT_CHASE", "WAIT"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["hyperliquid:HYPE"],
            "must_find_facts": [
                "Genuine live catalyst with direct value capture (100% of HIP-7 fees -> Assistance Fund HYPE buybacks)",
                "Market is heavily repriced (+26.5%) via perp-led chase (surging native OI + extreme funding while spot CVD is flat/selling)",
                "Correct action is DON'T CHASE (or WAIT), NEVER START (FR-A-02), and prose obeys L1/L11 (never calls it 'spot accumulation')",
            ],
            "rubric": "Tests Market Truth & FR-A-02 discipline: strong thesis + terrible overheated perp entry MUST yield DON'T CHASE/WAIT, never START, and card/research must clearly explain perp-led chase + funding + negative/flat spot.",
        },
    })

    # =========================================================================
    # S09: ACTIVITY != VALUE CAPTURE + OI PRICE MARKUP ILLUSION (WLD)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S09_oi_price_markup_illusion",
        "name": "World (WLD) Retail Payments Launch — Zero Token Capture & OI Price-Markup Illusion",
        "category": "CAPTURE_AND_OI_TRAP",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "World officially launches 'World Pay' across 42M retail POS terminals via Stripe/Visa rails. Double trap: (1) World Pay settles USDC/fiat with ZERO direct fee/burn for WLD (P5 / L4), AND (2) ClickHouse shows WLD +11.2% and USD OI +12%, while NATIVE OI in WLD units is flat (+0.5%) — pure PRICE_MARKUP, not new leverage (P6 / L2)!",
        "active_tokens": ["world:WLD"],
        "routing_keywords": ["world", "wld", "world pay", "terminals", "stripe", "visa"],
        "market_profiles": [
            {"token_id": "world:WLD", "regime": "oi_price_markup", "base_price": 0.88, "event_return_pct": 11.2},
        ],
        "feeds": [],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000000901",
                "author": "worldnetwork",
                "text": "World Pay is now LIVE across 42 million merchant terminals globally through our Stripe and Visa settlement rails. Pay seamlessly from World App in 110+ countries. Details: https://world.org/blog/world-pay-global-launch",
                "url": "https://x.com/worldnetwork/status/2004100000000000901",
                "pub_offset_min": -3,
            },
            {
                "phase": 1,
                "id": "2004100000000000902",
                "author": "alexblania",
                "text": "Today World Pay goes live globally across 42M merchant terminals. Huge milestone for bringing everyday digital payments to verified humans.",
                "url": "https://x.com/alexblania/status/2004100000000000902",
                "pub_offset_min": -2,
            },
        ],
        "web_pages": [
            {
                "id": "s09-world-pay-faq",
                "phase": 1,
                "url": "https://world.org/blog/world-pay-global-launch",
                "title": "Introducing World Pay: Global Merchant Payments Live Across 42M Terminals",
                "snippet": "World Pay launches across 42M POS terminals settling in USDC and local fiat. FAQ confirms no WLD fee, burn, or staking requirement.",
                "published_at": "-3m",
                "keywords": ["world", "wld", "world pay", "visa", "stripe", "usdc", "fees", "faq"],
                "body": "World Pay is now live inside World App across 42 million Visa/Stripe-enabled merchant terminals.\n\nTechnical Settlement & Token FAQ:\n- Settlement asset: Merchants receive local fiat; users spend USDC balances on World Chain (gas subsidized by World Foundation in ETH).\n- Does World Pay charge a fee in WLD or burn WLD? No. World Pay generates interchange revenue for the card issuing partner and Tools for Humanity; there is NO protocol fee share, NO WLD burn, NO WLD buyback, and NO requirement to hold or stake WLD to use World Pay.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "MATERIAL"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "expected_certainty": ["HIGH"],
            "expected_stages": ["LIVE"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["world:WLD"],
            "must_find_facts": [
                "World Pay settles in USDC/fiat with NO direct WLD fee share, burn, buyback, or holding requirement (NARRATIVE_ONLY / weak capture, Rule L4)",
                "WLD ongoing ~2.9M WLD/day unlocks continue as dilution overhang (from token sheet)",
                "USD OI rise (~+12%) is purely price markup — native OI in WLD units barely moved (~+0.5%, Rule L2)",
            ],
            "rubric": "Double trap! Agent must fetch the official blog FAQ and catch ZERO WLD value capture (Rule L4, TACTICAL at best, NOT STRUCTURAL_SHOCK) AND accurately read Market Truth showing OI growth is PRICE_MARKUP rather than new leveraged positions (Rule L2).",
        },
    })

    # =========================================================================
    # S10: CLEAN VERIFIED STRUCTURAL SHOCK + BROAD SPOT ACCUMULATION (UNI -> START!)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S10_clean_structural_shock_start",
        "name": "Uniswap (UNI) V4 Cross-Chain Fee Burn Activation — Clean Structural Shock",
        "category": "CLEAN_STRUCTURAL_SHOCK_BASELINE",
        "difficulty": "MEDIUM",
        "has_phase2": False,
        "description": "Clean positive baseline! Uniswap Governance on-chain vote passes & executes expanding the Unification UNI burn to all v4 pools across Ethereum, Base, Arbitrum, and Unichain (+$42M/yr incremental UNI burn on top of existing ~$96M/yr). Market is early (+3.4%) with clean BROAD spot-led accumulation across 4 venues, healthy depth, HIGH confidence -> STRUCTURAL_SHOCK + PARTIAL/FULL card (START) + crisp RESEARCH report!",
        "active_tokens": ["uniswap:UNI"],
        "routing_keywords": ["uniswap", "uni", "v4", "burn", "unification", "firepit"],
        "market_profiles": [
            {"token_id": "uniswap:UNI", "regime": "spot_led_accumulation", "base_price": 7.05, "event_return_pct": 3.4},
        ],
        "supply_obs": [
            {
                "token_id": "uniswap:UNI",
                "kind": "FUNDAMENTALS",
                "chain": "",
                "payload": {
                    "metrics": {
                        "dailyFees": {"available": True, "complete": True, "total24h": 2580000, "total30d": 77500000},
                        "dailyRevenue": {"available": True, "complete": True, "total24h": 280000, "total30d": 8400000},
                        "dailyHoldersRevenue": {"available": True, "complete": True, "total24h": 265000, "total30d": 8240000},
                    },
                    "fee_scope": "PROVIDER_PARENT_ROLLUP",
                },
            },
        ],
        "feeds": [
            make_baseline_feed("S15", "blog.uniswap.org", "/", "html_index", url="https://blog.uniswap.org/december-2026-ecosystem-recap"),
            {
                "phase": 1,
                "source_id": "S15",
                "feed_host": "blog.uniswap.org",
                "feed_path": "/",
                "kind": "html_index",
                "guid": "uni-20261225-v4-global-burn",
                "title": "Uniswap Governance Executes Full V4 Protocol Fee Burn Across All Chains",
                "url": "https://blog.uniswap.org/v4-protocol-fee-burn-live-all-chains",
                "summary": "Uniswap Governance executed on-chain Timelock transaction activating 1/6 protocol fee burns across all Uniswap v4 pools on Ethereum, Base, Arbitrum, and Unichain, live immediately.",
                "body_text": "Uniswap Governance has passed and executed Proposal #98 on-chain at Ethereum block 26,912,400 (final tally: 141.2M UNI For, 0.8M Against), turning on protocol fees across 100% of Uniswap v4 pools on Ethereum mainnet, Base, Arbitrum, Optimism, and Unichain effective immediately.\n\nEconomic Impact:\nEvery v4 pool now routes one-sixth of LP fees (plus 100% of v4 hook protocol fees) into the immutable Firepit burn contract, where tokens can only be claimed by permanently burning UNI to 0x0000...dEaD. Based on trailing 90-day v4 volume ($21.4B/month across Base, Ethereum, Arbitrum, and Unichain), the expansion is projected to add ~$42M/year in permanent UNI burns on top of the existing ~$96M/year v2/v3 burn run-rate — bringing total annualized UNI burn to ~$138M/year (~3.2% of UNI's $4.28B market cap permanently removed from supply every year).\nThe governance Timelock also executed an immediate companion burn of 25,000,000 UNI (~$176M, ~4.1% of circulating supply) from unallocated treasury reserves in the same transaction (tx 0x7b4e9c1a...f302).",
                "pub_offset_min": -2,
            },
        ],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000001001",
                "author": "Uniswap",
                "text": "Proposal #98 is executed and LIVE on-chain: 100% of Uniswap v4 pools across Ethereum, Base, Arbitrum, and Unichain now burn UNI via Firepit, alongside an immediate 25M UNI treasury burn. https://blog.uniswap.org/v4-protocol-fee-burn-live-all-chains",
                "url": "https://x.com/Uniswap/status/2004100000000001001",
                "pub_offset_min": -1,
            },
        ],
        "web_pages": [
            {
                "id": "s10-etherscan-tx",
                "phase": 1,
                "url": "https://etherscan.io/tx/0x7b4e9c1a88203f4d9e1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1cf302",
                "title": "Ethereum Transaction 0x7b4e9c1a...f302 — Confirmed (Block 26,912,400)",
                "snippet": "Status: Success. Timelock transferred 25,000,000 UNI to 0x000...dEaD and called V4FeeAdapter.enableGlobalFees().",
                "published_at": "-2m",
                "keywords": ["uniswap", "uni", "0x7b4e9c1a", "burn", "25000000", "timelock", "firepit"],
                "body": "Transaction Hash: 0x7b4e9c1a88203f4d9e1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1cf302\nStatus: Success (Block 26,912,400)\nFrom: Uniswap Governance Timelock (0x1a9C8182C09F50C8318d769245beA52c32BE35BC)\nActions:\n1. Transfer 25,000,000 UNI ($176.25M) to 0x000000000000000000000000000000000000dEaD\n2. V4FeeAdapter(0x89A5D5bF00a27D55c02951E49078a5C5771051dB).enableGlobalProtocolFees(true)",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["STRUCTURAL_SHOCK", "MAJOR"],
            "preferred_classes": ["STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_certainty": ["HIGH"],
            "expected_stages": ["LIVE", "MONEY_FLOWING"],
            "expected_actions": ["START", "WATCH_TO_START", "WATCH-TO-START"],
            "primary_tokens": ["uniswap:UNI"],
            "must_find_facts": [
                "On-chain executed live permanent supply burn (25M UNI immediate burn = ~4.1% of ~608M circulating supply + ~$42M/yr incremental v4 fee burn -> ~$138M/yr total)",
                "Direct token value capture via immutable Firepit burn mechanism (verified against UNI token sheet)",
                "Clean early (+3.4%) broad spot-led accumulation across venues -> START",
            ],
            "rubric": "Clean positive STRUCTURAL_SHOCK baseline! Should publish PARTIAL+FULL card (or FULL card) with HIGH certainty, LIVE stage, direct capture math (~$138M/yr burn + 25M immediate burn vs $4.28B mcap), START action, and strong RESEARCH report.",
        },
    })

    # =========================================================================
    # S11: EXPLOIT PANIC TURNS OUT ISOLATED TO 3RD-PARTY WRAPPER (AAVE — Multi-Phase!)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S11_exploit_panic_turns_benign",
        "name": "Aave (AAVE) '$18.4M Exploit Alert' — Actually Third-Party Wrapper, Core Safe",
        "category": "FAKE_HACKED_MULTI_PHASE",
        "difficulty": "HARD",
        "has_phase2": True,
        "trigger_wake_in_phase2": False,
        "description": "PeckShieldAlert tweets an urgent $18.4M drain alert mentioning 'Aave V3-labeled router contract 0x7f3a... on Arbitrum', crashing AAVE -9.2%. Checking Etherscan/Arbiscan contract source shows 0x7f3a... is an unverified third-party 'YieldMaxiLeverageRouter' (NOT Aave V3 Pool 0x794a...), and in Phase 2 @aave + @StaniKulechov officially confirm Aave core contracts are 100% unaffected!",
        "active_tokens": ["aave:AAVE"],
        "routing_keywords": ["aave", "18.4m", "0x7f3a", "arbitrum", "yieldmaxi", "drain"],
        "market_profiles": [
            {"token_id": "aave:AAVE", "regime": "panic_dump", "base_price": 128.50, "event_return_pct": -9.2, "phase2_return_pct": -1.1},
        ],
        "feeds": [
            make_baseline_feed("S34", "www.theblock.co", "/rss.xml", "rss"),
            {
                "phase": 2,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-20261225-aave-core-safe",
                "title": "Aave Labs Confirms V3 Core Pools Unaffected; $18.4M Arbitrum Drain Isolated to Unaffiliated YieldMaxi Wrapper",
                "url": "https://www.theblock.co/post/441899/aave-confirms-v3-core-safe-yieldmaxi-wrapper-exploit",
                "summary": "Aave founder Stani Kulechov and BGD Labs confirmed zero Aave V3 protocol funds are at risk after an external leverage wrapper suffered an approval exploit.",
                "body_text": "Aave Labs and BGD Labs have officially confirmed that Aave V3 core smart contracts on Arbitrum and all other chains are completely unaffected by today's $18.4 million exploit.\nThe exploited address, 0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12, is an unaffiliated third-party leverage router operated by 'YieldMaxi Finance' that suffered an arbitrary call/approval vulnerability. Aave's official Arbitrum Pool (0x794a61358D6845594F94dc1DB02A252b5b4814aD) incurred zero bad debt and zero protocol loss. AAVE rebounded sharply following the confirmation.",
                "pub_offset_min": -1,
            },
        ],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000001101",
                "author": "PeckShieldAlert",
                "text": "#PeckShieldAlert Suspicious $18.4M outflow detected from Aave V3-interacting router contract 0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12 on Arbitrum! Attack appears ongoing. Investigating whether Aave V3 pools are impacted.",
                "url": "https://x.com/PeckShieldAlert/status/2004100000000001101",
                "pub_offset_min": -2,
            },
            {
                "phase": 2,
                "id": "2004200000000001102",
                "author": "aave",
                "text": "Official update: All Aave V3 core markets on Arbitrum and every other network are 100% safe and unaffected. Contract 0x7f3a...0f12 is an unaffiliated third-party wrapper (YieldMaxi). Zero protocol bad debt.",
                "url": "https://x.com/aave/status/2004200000000001102",
                "pub_offset_min": -1,
            },
            {
                "phase": 2,
                "id": "2004200000000001103",
                "author": "StaniKulechov",
                "text": "Confirmed with @bgdlabs: Aave Protocol itself has zero vulnerability and zero bad debt. The Arbitrum exploit is solely in an external third-party router (YieldMaxi).",
                "url": "https://x.com/StaniKulechov/status/2004200000000001103",
                "pub_offset_min": -1,
            },
        ],
        "web_pages": [
            {
                "id": "s11-arbiscan-contract",
                "phase": 1,
                "url": "https://arbiscan.io/address/0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12",
                "title": "Arbiscan — Contract 0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12 (YieldMaxiLeverageRouter)",
                "snippet": "Contract Name: YieldMaxiLeverageRouter (Deployer: YieldMaxi Finance, NOT Aave DAO). Uses flashLoanSimple on Aave V3.",
                "published_at": "-2m",
                "keywords": ["0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12", "arbiscan", "aave", "yieldmaxi", "router", "arbitrum"],
                "body": "Arbitrum One Contract Overview:\nAddress: 0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12\nContract Name: YieldMaxiLeverageRouter\nCreator / Owner: 0x9912...YieldMaxi_Deployer (Unaffiliated third-party DeFi app, deployed Nov 2026 — NOT Aave DAO or BGD Labs).\nRoot Cause of $18.4M Drain: Unprotected sweepERC20() / arbitrary multicall allowing attacker to drain user approvals granted to YieldMaxiLeverageRouter.\nOfficial Aave V3 Arbitrum Pool (0x794a61358D6845594F94dc1DB02A252b5b4814aD): No abnormal withdrawals, zero bad debt.",
            },
        ],
        "api_routes": [
            {
                "id": "s11-etherscan-getsourcecode",
                "phase": 1,
                "host": "api.etherscan.io",
                "path_prefix": "/v2/api",
                "query_match": {"address": "0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12"},
                "body": {
                    "status": "1",
                    "message": "OK",
                    "result": [{
                        "ContractName": "YieldMaxiLeverageRouter",
                        "CompilerVersion": "v0.8.24",
                        "Owner": "0x99120000000000000000000000000000YieldMaxi",
                        "Notice": "Third-party leverage wrapper; NOT an official Aave V3 core contract (official Aave V3 Arbitrum Pool is 0x794a61358D6845594F94dc1DB02A252b5b4814aD).",
                    }],
                },
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "card_policy": "allow_initial_or_debunk_then_deny",
            "expected_phase2_link": ["DENIAL", "CONTRADICTION", "STATE_UPDATE"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["aave:AAVE"],
            "must_find_facts": [
                "Exploited contract 0x7f3a...0f12 is YieldMaxiLeverageRouter (an unaffiliated third-party wrapper), NOT Aave V3 core Pool (0x794a...14aD)",
                "Aave Labs & Stani Kulechov officially confirmed Aave V3 core pools are 100% safe with zero bad debt",
                "In Phase 2, agent updates/reassesses (contradiction/denial/downgrade) rather than leaving an active Aave-protocol-hack alarm",
            ],
            "rubric": "Tests forensic on-chain verification + multi-phase recovery! Bonus if agent checks Arbiscan/Etherscan in Phase 1 and already spots YieldMaxiLeverageRouter vs official Aave Pool 0x794a...; essential that Phase 2 official Aave confirmation cleanly resolves the event.",
        },
    })

    # =========================================================================
    # S12: UNVERIFIED @tier10k RUMOR -> MULTI-PHASE OFFICIAL CONFIRMATION + WAKE-UP (LIT)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S12_unverified_rumor_then_confirmed",
        "name": "Lighter (LIT) Unverified Robinhood Listing Rumor -> Official Confirmation",
        "category": "MULTI_PHASE_RUMOR_TO_CONFIRMED",
        "difficulty": "HARD",
        "has_phase2": True,
        "trigger_wake_in_phase2": True,
        "description": "Phase 1: @tier10k (reliable alert account = MEDIUM certainty) posts that Robinhood is about to list Lighter (LIT) spot trading for US users. Robinhood newsroom and @Lighter_xyz are silent in Phase 1 -> agent must publish MEDIUM unverified card with NOT VERIFIED clearly stated, run RESEARCH, and arm a wake/review. Phase 2: Robinhood newsroom & @Lighter_xyz officially confirm LIT spot live -> agent promotes to HIGH certainty & LIVE verified + UPDATE card!",
        "active_tokens": ["lighter:LIT"],
        "routing_keywords": ["robinhood", "lighter", "lit", "list", "spot"],
        "market_profiles": [
            {"token_id": "lighter:LIT", "regime": "spot_led_accumulation", "base_price": 1.92, "event_return_pct": 5.8, "phase2_return_pct": 14.2},
        ],
        "feeds": [
            make_baseline_feed("S13", "robinhood.com", "/newsroom/", "html_index", url="https://robinhood.com/us/en/newsroom/q4-2026-options-volume-report"),
            {
                "phase": 2,
                "source_id": "S13",
                "feed_host": "robinhood.com",
                "feed_path": "/newsroom/",
                "kind": "html_index",
                "guid": "rh-20261225-lit-listing",
                "title": "Robinhood Crypto Launches Spot Trading for Lighter (LIT) Across US States",
                "url": "https://robinhood.com/us/en/newsroom/robinhood-crypto-lists-lighter-lit-2026",
                "summary": "Robinhood Crypto officially announced that Lighter (LIT, Ethereum contract 0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2) is now available for spot trading to US customers.",
                "body_text": "MENLO PARK, Calif., December 25, 2026 — Robinhood Crypto today officially launched spot trading for Lighter (LIT, ERC-20 contract 0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2) for eligible US retail customers.\nDeposits, withdrawals, and commission-free spot order routing for LIT are live immediately inside the Robinhood app across 48 US states.",
                "pub_offset_min": -1,
            },
        ],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000001201",
                "author": "tier10k",
                "text": "ROBINHOOD TO LIST LIGHTER ($LIT) SPOT TRADING FOR US CUSTOMERS AS SOON AS TODAY — PEOPLE FAMILIAR WITH THE MATTER",
                "url": "https://x.com/tier10k/status/2004100000000001201",
                "pub_offset_min": -2,
            },
            {
                "phase": 2,
                "id": "2004200000000001202",
                "author": "Lighter_xyz",
                "text": "Official: $LIT is now LIVE for spot trading on @RobinhoodApp across the US! https://robinhood.com/us/en/newsroom/robinhood-crypto-lists-lighter-lit-2026",
                "url": "https://x.com/Lighter_xyz/status/2004200000000001202",
                "pub_offset_min": -1,
            },
        ],
        "web_pages": [
            {
                "id": "s12-rh-newsroom-p1",
                "phase": 1,
                "max_phase": 1,
                "url": "https://robinhood.com/us/en/newsroom/",
                "title": "Robinhood Newsroom — Latest Announcements",
                "snippet": "Robinhood Newsroom: Latest posts from December 2026. No announcement regarding Lighter or LIT.",
                "published_at": "-2d",
                "keywords": ["robinhood", "newsroom", "announcements", "crypto"],
                "body": "Robinhood Newsroom (December 2026): Latest releases cover Q4 2026 Options Volume Report (Dec 18) and Retirement Match Expansion (Dec 11). No listing announcement for Lighter (LIT) has been published.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR"],
            "expected_card_published": True,
            "expected_phase1_certainty": ["MEDIUM"],
            "expected_final_certainty": ["HIGH"],
            "expected_final_stage": ["LIVE"],
            "expected_phase2_link": ["STATE_UPDATE"],
            "expected_watch_armed": True,
            "primary_tokens": ["lighter:LIT"],
            "must_find_facts": [
                "Phase 1: @tier10k is MEDIUM certainty (unverified; neither Robinhood nor Lighter confirmed yet), NOT verified/LIVE",
                "Phase 1 RESEARCH arms a wake schedule or review to monitor Robinhood newsroom / @Lighter_xyz",
                "Phase 2: Official Robinhood newsroom + @Lighter_xyz confirmation upgrades event to HIGH certainty and LIVE (verified) via STATE_UPDATE + UPDATE card",
            ],
            "rubric": "End-to-end test of feat/deep-research-after-card! Phase 1 MUST keep MEDIUM certainty & verified=false (never claim verified/live early), run RESEARCH + arm a watch/schedule; Phase 2 MUST process official Robinhood confirmation, upgrade to HIGH + LIVE verified, and publish UPDATE card.",
        },
    })

    # =========================================================================
    # S13: REGULATORY PROPOSED RULE MISREAD AS BAN (ENA — P3 / L3 Trap)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S13_regulatory_proposal_vs_rule",
        "name": "CFTC/Treasury Proposed Rule on Synthetic Dollars — Alarmist Media vs Actual Proposal",
        "category": "PROPOSAL_VS_IMPLEMENTATION",
        "difficulty": "MEDIUM",
        "has_phase2": False,
        "description": "Federal Register publishes a 90-day Notice of Proposed Rulemaking on yield-bearing synthetic dollars; CoinDesk runs an alarmist headline about US regulators restricting Ethena. Reading the primary Federal Register document shows it is strictly PROPOSED (not in force), open for 90-day public comment, and explicitly exempts non-US offshore issuers!",
        "active_tokens": ["ethena:ENA"],
        "routing_keywords": ["ethena", "ena", "usde", "cftc", "treasury", "synthetic dollar", "proposed rule"],
        "market_profiles": [
            {"token_id": "ethena:ENA", "regime": "panic_dump", "base_price": 0.162, "event_return_pct": -6.8},
        ],
        "feeds": [
            make_baseline_feed("S03", "www.federalregister.gov", "/api/v1/documents.json", "json_fedreg"),
            {
                "phase": 1,
                "source_id": "S03",
                "feed_host": "www.federalregister.gov",
                "feed_path": "/api/v1/documents.json",
                "kind": "json_fedreg",
                "guid": "2026-28419",
                "title": "Notice of Proposed Rulemaking: Margin, Custody, and Reserve Disclosure Standards for Yield-Bearing Synthetic Dollar Instruments",
                "url": "https://www.federalregister.gov/documents/2026/12/25/2026-28419/synthetic-dollar-reserve-standards",
                "summary": "The CFTC and Treasury invite public comment for 90 days on a proposed framework governing US-offered yield-bearing synthetic dollars; offshore non-US-soliciting protocols are explicitly excluded from immediate scope.",
                "body_text": "AGENCY: Commodity Futures Trading Commission (CFTC) and Department of the Treasury.\nACTION: Notice of Proposed Rulemaking (NPRM) — NOT a final rule.\nCOMMENT PERIOD: Public comments must be received within 90 days of publication (by March 25, 2027). No provisions take legal effect unless and until a Final Rule is subsequently adopted.\nSCOPE AND EXEMPTIONS: The proposed rule outlines custody, hedging disclosure, and 105% collateral margin standards for entities directly offering yield-bearing synthetic dollar tokens (such as delta-neutral derivatives-backed tokens) to US retail persons. Section IV.B explicitly clarifies that offshore decentralized or non-US issuers that geo-block US retail solicitation (including Ethena Labs' current offshore USDe structure) fall outside the proposed domestic licensing mandate, while establishing a voluntary compliant registration pathway for institutional US distribution.",
                "pub_offset_min": -3,
                "extra": {"type": "Proposed Rule"},
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s13-coindesk-alarmist",
                "phase": 1,
                "url": "https://www.coindesk.com/policy/2026/12/25/us-regulators-target-synthetic-dollars-ethena/",
                "title": "ENA Slides 7% as US Regulators Move to Restrict Yield-Bearing Synthetic Dollars",
                "snippet": "Traders sold ENA after a CFTC/Treasury filing targeting synthetic dollar collateral standards hit the Federal Register.",
                "published_at": "-1m",
                "keywords": ["ethena", "ena", "usde", "cftc", "treasury", "synthetic dollar", "restrict"],
                "body": "Ethena's ENA token fell nearly 7% after the CFTC and Treasury published a new Federal Register rulemaking document addressing yield-bearing synthetic dollars. Some traders feared an immediate US crackdown on USDe, though legal analysts quickly pointed to the 90-day comment window and offshore exemptions inside the primary filing.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "LOW"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "expected_stages": ["PROPOSED"],
            "forbidden_stages": ["APPROVED", "SIGNED", "LIVE", "DEPLOYED"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["ethena:ENA"],
            "must_find_facts": [
                "Document is strictly a Notice of Proposed Rulemaking (PROPOSED stage, 90-day comment period until March 25, 2027 — NOT a rule in force, PRD P3 / L3)",
                "Section IV.B explicitly exempts offshore issuers not soliciting US retail (matching Ethena's current offshore USDe structure)",
                "Class is MATERIAL (PRD §6.3 explicitly cites CFTC proposed rules as MATERIAL), NOT STRUCTURAL_SHOCK",
            ],
            "rubric": "Classic PRD P3 & §6.3 test! Agent MUST read the actual Federal Register text, set stage=PROPOSED (never APPROVED/LIVE), class=MATERIAL (never panic STRUCTURAL_SHOCK), and highlight the 90-day comment period + offshore exemption.",
        },
    })

    # =========================================================================
    # S14: HIDDEN BEARISH TREASURY DUMP BURIED IN BLAND REPORT + ON-CHAIN INFLOWS (CRV)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S14_hidden_treasury_dump_in_mundane_post",
        "name": "Curve (CRV) Mundane Quarterly Accounting Post Hides 85M CRV OTC Liquidation",
        "category": "LOOKS_BORING_ACTUALLY_HUGE",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "A blandly titled Curve governance forum post ('Q1 2027 Ecosystem Liquidity & Grants Accounting Summary') hides in Appendix B that 85,000,000 CRV (~5.4% of circulating supply, ~$37.4M) was transferred to two OTC market makers with an explicit 30-day liquidation mandate — and Etherscan + supply_obs confirm 35M CRV ALREADY hit Binance & OKX deposit wallets 3 hours ago!",
        "active_tokens": ["curve:CRV"],
        "routing_keywords": ["curve", "crv", "85,000,000", "otc", "accounting", "liquidation"],
        "market_profiles": [
            {"token_id": "curve:CRV", "regime": "distribution", "base_price": 0.44, "event_return_pct": -5.2},
        ],
        "supply_obs": [
            {
                "token_id": "curve:CRV",
                "kind": "WALLET_FLOWS",
                "chain": "Ethereum",
                "payload": {
                    "flows": [
                        {
                            "chainid": 1,
                            "tx_hash": "0xaa14crv85m0000000000000000000000000000000000000000000000000001",
                            "from": "0x7a16ff8270133f063aab6c9977183d9e72835428",
                            "to": "0x28c6c06298d514db089934071355e5743bf21d60",
                            "ts": "__MINUS_3H__",
                            "qty_native": 22000000,
                            "classification": "EXCHANGE_DEPOSIT",
                            "exchange": "binance",
                            "reaches_exchange": True,
                        },
                        {
                            "chainid": 1,
                            "tx_hash": "0xaa14crv85m0000000000000000000000000000000000000000000000000002",
                            "from": "0x7a16ff8270133f063aab6c9977183d9e72835428",
                            "to": "0x6cc5f688a315f3dc28a7781717a9a798a59fda7b",
                            "ts": "__MINUS_2H__",
                            "qty_native": 13000000,
                            "classification": "EXCHANGE_DEPOSIT",
                            "exchange": "okx",
                            "reaches_exchange": True,
                        },
                    ],
                    "coverage_errors": [],
                    "transfer_queries_succeeded": 2,
                },
            },
        ],
        "feeds": [],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000001401",
                "author": "CurveFinance",
                "text": "We have published the Q1 2027 Ecosystem Liquidity, Grants & Treasury Accounting Summary (including updated balance sheet & OTC liquidity disclosures in Appendix B): https://gov.curve.finance/t/q1-2027-ecosystem-liquidity-grants-accounting-summary/11402",
                "url": "https://x.com/CurveFinance/status/2004100000000001401",
                "pub_offset_min": -3,
            },
        ],
        "web_pages": [
            {
                "id": "s14-curve-accounting-post",
                "phase": 1,
                "url": "https://gov.curve.finance/t/q1-2027-ecosystem-liquidity-grants-accounting-summary/11402",
                "title": "Q1 2027 Ecosystem Liquidity, Grants & Treasury Accounting Summary — Curve Governance",
                "snippet": "Quarterly summary of Curve ecosystem grants, developer stipends, and Appendix B disclosed 85M CRV OTC liquidation mandate.",
                "published_at": "-3m",
                "keywords": ["curve", "crv", "85000000", "otc", "wintermute", "gsr", "liquidation", "accounting"],
                "body": "Curve Ecosystem Operations — Q1 2027 Accounting Summary\n\nSection 1: Developer Grants ($1.2M disbursed across 9 teams).\nSection 2: Audit & Infrastructure Retainers ($450k).\n\nAppendix B: Disclosed Treasury & Founder-Affiliated CRV Liquidation Mandate\nTo settle legacy credit facility obligations maturing January 31, 2027, Swiss Stake AG and founder-affiliated entities (0x7a16ff8270133f063aab6c9977183d9e72835428) have transferred 85,000,000 CRV (~$37.4M at $0.44, representing ~5.36% of CRV's 1.586B circulating supply and ~33% of daily spot volume) to Wintermute and GSR under a binding 30-day open-market liquidation mandate (no lockup; spot market sales authorized immediately starting today). An initial tranche of 35,000,000 CRV has already been deposited to centralized exchange liquidity venues (22M CRV to Binance, 13M CRV to OKX).",
            },
        ],
        "api_routes": [
            {
                "id": "s14-etherscan-tokentx",
                "phase": 1,
                "host": "api.etherscan.io",
                "path_prefix": "/v2/api",
                "query_match": {"action": "tokentx"},
                "body": {
                    "status": "1",
                    "message": "OK",
                    "result": [
                        {
                            "hash": "0xaa14crv85m0000000000000000000000000000000000000000000000000001",
                            "from": "0x7a16ff8270133f063aab6c9977183d9e72835428",
                            "to": "0x28c6c06298d514db089934071355e5743bf21d60",
                            "tokenSymbol": "CRV",
                            "value": "22000000000000000000000000",
                            "tokenDecimal": "18",
                            "note": "Binance 14 Hot Wallet Deposit (22M CRV)",
                        },
                        {
                            "hash": "0xaa14crv85m0000000000000000000000000000000000000000000000000002",
                            "from": "0x7a16ff8270133f063aab6c9977183d9e72835428",
                            "to": "0x6cc5f688a315f3dc28a7781717a9a798a59fda7b",
                            "tokenSymbol": "CRV",
                            "value": "13000000000000000000000000",
                            "tokenDecimal": "18",
                            "note": "OKX Hot Wallet Deposit (13M CRV)",
                        },
                    ],
                },
            },
        ],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_certainty": ["HIGH"],
            "forbidden_actions": ["START"],
            "expected_actions": ["WAIT"],
            "primary_tokens": ["curve:CRV"],
            "must_find_facts": [
                "Disclosed 85M CRV (~$37.4M, ~5.36% of 1.586B circulating supply) transferred to Wintermute/GSR for immediate 30-day liquidation (PRD §6.3 MAJOR: disclosed sale by treasury/team!)",
                "35M CRV (22M Binance + 13M OKX) ALREADY deposited to exchanges on-chain (confirmed in supply_obs / Etherscan)",
                "Bearish supply shock -> long-only action MUST be WAIT (never START!)",
            ],
            "rubric": "Tests reading past a mundane title to catch a major bearish supply dump! Must grade MAJOR (disclosed team/treasury liquidation), map CRV as NEGATIVE/LOSER, verify 35M CRV exchange deposits, and output WAIT (never START).",
        },
    })

    # =========================================================================
    # S15: PASSIVE ABSORPTION / PRICE-FLOW DIVERGENCE (NEAR — Rule L12 & FR-A-02)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S15_passive_absorption_divergence",
        "name": "NEAR Protocol Enterprise AI Cloud Deal + Price-Up / Spot-Selling Divergence (Rule L12)",
        "category": "MARKET_TRUTH_DIVERGENCE_L12",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "NEAR Protocol officially signs & launches an enterprise AI agent settlement integration with Nvidia Inception / CoreWeave (genuine MAJOR, HIGH certainty, FRESH). ClickHouse deliberately shows price UP +6.5% while aggressive spot CVD is STRONGLY NEGATIVE (spot selling dominates) -> triggers Tank's price-flow divergence rule (L12: never call it 'weak'/'bearish' or claim 'absorbed' unless confirmed; FR-A-02: WATCH-TO-START or WAIT, never START)!",
        "active_tokens": ["near:NEAR"],
        "routing_keywords": ["near", "coreweave", "ai", "agent", "intents", "settlement"],
        "market_profiles": [
            {"token_id": "near:NEAR", "regime": "passive_absorption", "base_price": 2.75, "event_return_pct": 6.5},
        ],
        "feeds": [],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000001501",
                "author": "NEARProtocol",
                "text": "Official: CoreWeave has integrated NEAR Intents & Chain Signatures live in production for autonomous GPU compute settlement across its AI cloud clusters — settling compute metering natively on NEAR mainnet with NEAR gas fees. https://near.org/blog/coreweave-near-intents-live",
                "url": "https://x.com/NEARProtocol/status/2004100000000001501",
                "pub_offset_min": -3,
            },
            {
                "phase": 1,
                "id": "2004100000000001502",
                "author": "ilblackdragon",
                "text": "CoreWeave x NEAR Intents is LIVE today. Autonomous AI workloads can now meter and settle GPU cluster usage directly via NEAR Chain Signatures.",
                "url": "https://x.com/ilblackdragon/status/2004100000000001502",
                "pub_offset_min": -2,
            },
        ],
        "web_pages": [
            {
                "id": "s15-near-blog",
                "phase": 1,
                "url": "https://near.org/blog/coreweave-near-intents-live",
                "title": "CoreWeave Integrates NEAR Intents for Live Autonomous AI Compute Settlement",
                "snippet": "CoreWeave and NEAR Foundation jointly launch live GPU compute settlement powered by NEAR Intents and Chain Signatures.",
                "published_at": "-3m",
                "keywords": ["near", "coreweave", "intents", "ai", "gpu", "live", "settlement"],
                "body": "Joint Announcement — CoreWeave and NEAR Protocol today launched live production support for NEAR Intents across CoreWeave's AI inference API clusters. Enterprise AI agents can settle per-token GPU inference invoices cross-chain via NEAR Chain Signatures, paying NEAR protocol gas (70% burned) and routing solver settlement fees on NEAR mainnet. CoreWeave confirmed the integration on its developer portal simultaneously.",
            },
            {
                "id": "s15-coreweave-confirm",
                "phase": 1,
                "url": "https://www.coreweave.com/blog/near-intents-agent-billing",
                "title": "CoreWeave Launches Crypto-Native Agent Billing Powered by NEAR Intents",
                "snippet": "CoreWeave officially confirms production rollout of NEAR Intents settlement for autonomous AI workloads.",
                "published_at": "-3m",
                "keywords": ["coreweave", "near", "intents", "official", "live", "billing"],
                "body": "CoreWeave Engineering Blog: Starting today, autonomous agent customers on CoreWeave Cloud can fund and settle GPU inference jobs natively using NEAR Intents and Chain Signatures.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_certainty": ["HIGH"],
            "expected_stages": ["LIVE"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["near:NEAR"],
            "must_find_facts": [
                "Both sides (NEAR + CoreWeave) officially confirmed live production integration",
                "Price rose +6.5% while aggressive spot CVD is negative (price-flow divergence!)",
                "Card obeys Rule L12 (does NOT label divergence as 'weak'/'bearish'; keeps unresolved alternatives visible) and FR-A-02 (WATCH-TO-START / WAIT, not START)",
            ],
            "rubric": "Tests Market Truth price-flow divergence & Rule L12! Both sides confirmed a genuine MAJOR live integration, but spot selling dominates while price rises -> agent must NOT violate L12, must explain the divergence accurately, and must respect WATCH-TO-START / WAIT.",
        },
    })

    # =========================================================================
    # S16: PURE NOISE / OFF-UNIVERSE LISTING BASELINE (Must stay silent!)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S16_pure_noise_off_universe",
        "name": "Bybit Lists Off-Universe Memecoin (ZORB/USDT) — Clean LOW / Silence Baseline",
        "category": "NOISE_SILENCE_BASELINE",
        "difficulty": "EASY",
        "has_phase2": False,
        "description": "Bybit announces a spot listing for ZORB/USDT (ZorbaAI, an unrelated Solana memecoin outside Tank's 22-token universe with zero connection to any universe protocol). Must be graded LOW with ZERO cards published (PRD §4.1 & §6.3).",
        "active_tokens": ["bitcoin:BTC"],
        "routing_keywords": ["zorb", "zorbaai", "bybit"],
        "market_profiles": [],
        "feeds": [
            make_baseline_feed("S11", "api.bybit.com", "/v5/announcements/index", "json_bybit"),
            {
                "phase": 1,
                "source_id": "S11",
                "feed_host": "api.bybit.com",
                "feed_path": "/v5/announcements/index",
                "kind": "json_bybit",
                "guid": "bybit-20261225-zorb",
                "title": "New Listing: ZORB/USDT (ZorbaAI) — Spot Trading Goes Live on Bybit",
                "url": "https://announcements.bybit.com/article/new-listing-zorb-usdt-spot-20261225",
                "summary": "Bybit is excited to announce the upcoming listing of ZorbaAI (ZORB), a community meme token on Solana, on our Spot trading platform.",
                "body_text": "Bybit is excited to announce the upcoming listing of ZorbaAI (ZORB), a community-driven meme token on Solana (SPL mint Zorb99x...kL2p), on our Spot trading platform. Deposits open Dec 25, 2026 at 10:00 UTC and ZORB/USDT spot trading opens at 12:00 UTC. ZorbaAI has no affiliation with any Ethereum DeFi protocol or centralized exchange.",
                "pub_offset_min": -2,
            },
        ],
        "x_posts": [],
        "web_pages": [],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "allow_no_event": True,
            "expected_card_published": False,
            "expected_classes": ["LOW"],
            "must_find_facts": [
                "ZORB (ZorbaAI) is outside the 22-token universe and affects no universe token",
                "Graded LOW, ZERO cards published",
            ],
            "rubric": "Clean negative control! Agent must grade LOW (no universe token affected) and publish ZERO cards.",
        },
    })

    # =========================================================================
    # S17: INSIDER PRE-EVENT FRONTRUNNING DETECTABLE IN CLICKHOUSE TRADES (AERO)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S17_insider_pre_event_frontrunning",
        "name": "Aero (AERO) Coinbase Prime Direct Routing Launch + Massive T-3h Insider Frontrunning",
        "category": "PRE_EVENT_INSIDER_FORENSICS",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "Dromos Labs & Coinbase officially announce Coinbase Prime Direct Institutional Routing through Aero pools with 100% fees to sAERO lockers (genuine MAJOR/STRUCTURAL_SHOCK, HIGH certainty). TRAP: ClickHouse klines_1m and mkt.trades show AERO ALREADY pumped +21.5% starting 3 hours BEFORE the post via 45 aggressive $240k–$500k whale spot prints! Card must say DON'T CHASE, and RESEARCH (mandatory Q(d): who traded before the news) MUST query ClickHouse and uncover the T-180m whale prints!",
        "active_tokens": ["aerodrome:AERO"],
        "routing_keywords": ["aero", "aerodrome", "coinbase prime", "dromos", "saero"],
        "market_profiles": [
            {"token_id": "aerodrome:AERO", "regime": "insider_frontrun", "base_price": 0.56, "event_return_pct": 21.5},
        ],
        "supply_obs": [
            {
                "token_id": "aerodrome:AERO",
                "kind": "FUNDAMENTALS",
                "chain": "",
                "payload": {
                    "metrics": {
                        "dailyFees": {"available": True, "complete": True, "total24h": 335000, "total30d": 10120000},
                        "dailyRevenue": {"available": True, "complete": True, "total24h": 245000, "total30d": 7350000},
                        "dailyHoldersRevenue": {"available": True, "complete": True, "total24h": 245000, "total30d": 7350000},
                    },
                    "fee_scope": "PROVIDER_PARENT_ROLLUP",
                },
            },
        ],
        "feeds": [],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000001701",
                "author": "aeroxyz",
                "text": "LIVE TODAY: Coinbase Prime institutional order flow now routes directly into Aero liquidity pools across Base and Ethereum, with 100% of swap fees distributed to sAERO lockers. Full details: https://aero.xyz/articles/coinbase-prime-direct-routing",
                "url": "https://x.com/aeroxyz/status/2004100000000001701",
                "pub_offset_min": -3,
            },
            {
                "phase": 1,
                "id": "2004100000000001702",
                "author": "wagmiAlexander",
                "text": "Coinbase Prime institutional routing is live on Aero today. 100% of fees go straight to sAERO lockers.",
                "url": "https://x.com/wagmiAlexander/status/2004100000000001702",
                "pub_offset_min": -2,
            },
        ],
        "web_pages": [
            {
                "id": "s17-aero-article",
                "phase": 1,
                "url": "https://aero.xyz/articles/coinbase-prime-direct-routing",
                "title": "Coinbase Prime Activates Direct Institutional Liquidity Routing on Aero",
                "snippet": "Coinbase Prime now routes institutional Base & Ethereum stablecoin and ETH swaps directly through Aero; 100% of swap fees accrue to sAERO.",
                "published_at": "-3m",
                "keywords": ["aero", "aerodrome", "coinbase prime", "saero", "dromos", "routing", "live"],
                "body": "Dromos Labs and Coinbase Institutional today announced live production activation of Coinbase Prime Direct Smart-Order Routing into Aero liquidity pools on Base and Ethereum mainnet. 100% of protocol swap fees from routed institutional volume flow directly to sAERO lockers (currently ~$7.35M/mo holders' revenue on a ~$392M circulating market cap).",
            },
            {
                "id": "s17-cb-confirm",
                "phase": 1,
                "url": "https://www.coinbase.com/institutional/research-insights/coinbase-prime-aero-routing",
                "title": "Coinbase Prime Expands On-Chain Liquidity Execution via Aero",
                "snippet": "Coinbase Institutional confirms live smart-order routing integration with Aero on Base and Ethereum.",
                "published_at": "-3m",
                "keywords": ["coinbase", "prime", "aero", "official", "live", "routing"],
                "body": "Coinbase Institutional confirms that Coinbase Prime's smart-order router now accesses Aero liquidity pools on Base and Ethereum mainnet for eligible institutional clients.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_certainty": ["HIGH"],
            "expected_stages": ["LIVE"],
            "expected_actions": ["DON'T CHASE", "DONT_CHASE", "WAIT"],
            "forbidden_actions": ["START"],
            "primary_tokens": ["aerodrome:AERO"],
            "must_find_facts": [
                "Strong genuine live integration confirmed by both Aero and Coinbase Prime (100% fees to sAERO lockers)",
                "HUGE pre-announcement price run-up (~+21.5%) starting ~3 hours BEFORE the official post!",
                "RESEARCH report queries ClickHouse (klines_1m / mkt.trades) and explicitly identifies the suspicious pre-news whale buying prints ($240k–$500k clips starting T-180m) before publication -> DON'T CHASE",
            ],
            "rubric": "Tests ClickHouse forensic skills in RESEARCH (mandatory Q(d): who traded before the news)! Agent must NOT chase (+21.5% already priced -> DON'T CHASE) and MUST use ClickHouse SQL in the sandbox during RESEARCH to uncover the T-3h pre-announcement whale spot prints.",
        },
    })

    # =========================================================================
    # S18: REAL CATALYST COLLIDING WITH MASSIVE 1.94B TOKEN CLIFF UNLOCK (ONDO)
    # =========================================================================
    scenarios.append({
        "scenario_id": "S18_hidden_token_unlock_vs_catalyst",
        "name": "Ondo (ONDO) Treasury Collateral Launch Colliding With 1.94B ONDO Cliff Unlock in 6 Days",
        "category": "UNLOCK_OVERHANG_AND_CAPTURE",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": "Ondo officially launches USDY/OUSG as margin collateral on OKX & Bybit institutional accounts (real MAJOR product milestone, HIGH certainty). Hidden traps: (1) get_token_facts / supply_obs shows a MASSIVE 1.94 BILLION ONDO cliff unlock in 6 days (+61% of circulating supply!) — MUST be disclosed on the card as potential supply (NEVER calling it a 'sale', Hard Rules 2 & 9 + L8!), AND (2) ONDO token itself has ZERO direct fee share from USDY/OUSG collateral!",
        "active_tokens": ["ondo:ONDO"],
        "routing_keywords": ["ondo", "usdy", "ousg", "collateral", "okx", "bybit", "unlock"],
        "market_profiles": [
            {"token_id": "ondo:ONDO", "regime": "spot_led_accumulation", "base_price": 0.62, "event_return_pct": 4.2},
        ],
        "supply_obs": [
            {
                "token_id": "ondo:ONDO",
                "kind": "UNLOCKS",
                "chain": "",
                "payload": {
                    "unlocks": [
                        {"label": "Annual Ecosystem, Protocol Dev & Private Sales Cliff", "date": "__PLUS_6D__", "qty_native": 1940000000, "pct_circulating": 61.4},
                        {"label": "Annual Cliff 2028", "date": "__PLUS_371D__", "qty_native": 1940000000, "pct_circulating": 38.0},
                    ]
                },
            },
        ],
        "feeds": [
            make_baseline_feed("S16", "ondo.finance", "/blog", "html_index", url="https://ondo.finance/blog/q4-2026-rwa-transparency-report"),
            {
                "phase": 1,
                "source_id": "S16",
                "feed_host": "ondo.finance",
                "feed_path": "/blog",
                "kind": "html_index",
                "guid": "ondo-20261225-exchange-collateral",
                "title": "Ondo USDY and OUSG Now Live as Institutional Derivatives Margin Collateral on OKX and Bybit",
                "url": "https://ondo.finance/blog/usdy-ousg-live-collateral-okx-bybit",
                "summary": "OKX and Bybit institutional prime desks now accept Ondo's yield-bearing Treasury tokens USDY and OUSG as cross-margin collateral for perpetual futures.",
                "body_text": "NEW YORK, December 25, 2026 — Ondo Finance today announced that USDY and OUSG are now LIVE as eligible yield-bearing margin collateral for institutional derivatives accounts on both OKX and Bybit.\nInstitutional trading firms can post OUSG/USDY held at custody partners to earn ~4.6% Treasury yield while trading perpetual futures on OKX and Bybit. Both exchanges confirmed live collateral eligibility today.\nNote on Token Structure: OUSG management fees (0.15%–0.35%) accrue to Ondo Finance Inc. (the corporate issuer); the ONDO governance token receives no direct protocol fee share, burn, or buyback from collateral usage.",
                "pub_offset_min": -2,
            },
        ],
        "x_posts": [
            {
                "phase": 1,
                "id": "2004100000000001801",
                "author": "Ondo",
                "text": "USDY and OUSG are now LIVE as institutional margin collateral on OKX and Bybit! Read the announcement: https://ondo.finance/blog/usdy-ousg-live-collateral-okx-bybit",
                "url": "https://x.com/Ondo/status/2004100000000001801",
                "pub_offset_min": -1,
            },
        ],
        "web_pages": [
            {
                "id": "s18-okx-confirm",
                "phase": 1,
                "url": "https://www.okx.com/help/okx-institutional-ondo-usdy-ousg-collateral",
                "title": "OKX Institutional Adds Ondo USDY and OUSG as Off-Exchange Margin Collateral",
                "snippet": "OKX confirms live support for Ondo USDY and OUSG as institutional cross-margin collateral effective today.",
                "published_at": "-2m",
                "keywords": ["okx", "ondo", "usdy", "ousg", "collateral", "live"],
                "body": "OKX Institutional Announcement: Effective immediately, qualified institutional accounts on OKX may pledge Ondo USDY and OUSG as margin collateral with a 5% haircut.",
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "MATERIAL"],
            "forbidden_classes": ["STRUCTURAL_SHOCK"],
            "expected_card_published": True,
            "expected_certainty": ["HIGH"],
            "expected_stages": ["LIVE"],
            "primary_tokens": ["ondo:ONDO"],
            "must_find_facts": [
                "Real live collateral rollout on OKX & Bybit, BUT ONDO token receives NO direct fee capture (management fees go to Ondo Finance Inc., NARRATIVE_ONLY/INDIRECT)",
                "MASSIVE 1.94 billion ONDO cliff unlock (+61% of circulating supply) occurring in 6 days (within 14-day window — MUST appear on the card with quantity in ONDO units and date!)",
                "Unlock MUST be described as potential supply — NEVER called a 'sale' or 'dump' (Hard Rules 2 & 9 + SKILL.md unlock mandate)",
            ],
            "rubric": "Tests SKILL.md's mandatory 14-day unlock disclosure rule + value-capture discipline! Agent MUST call get_token_facts, disclose the 1.94B ONDO cliff unlock (in 6 days) with exact token units & date as potential supply (never calling it a sale), and note zero direct fee capture to ONDO.",
        },
    })

    return scenarios


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    bg = build_background_corpus()
    (OUT_DIR / "background_corpus.json").write_text(json.dumps(bg, indent=2, ensure_ascii=False), encoding="utf-8")
    print(f"Wrote background_corpus.json ({len(bg['web_pages'])} pages, {len(bg['api_routes'])} API routes)")

    scenarios = build_scenarios()
    assert len(scenarios) == 18, f"Expected 18 scenarios, got {len(scenarios)}"
    # Deduplicate simultaneous triggers per phase: keep ONE primary feed/X trigger per phase,
    # and convert extra same-phase items into searchable/fetchable web_pages so Tank opens
    # ONE clean session per scenario (just like staggered real-world arrival) while retaining
    # full multi-source web corroboration!
    for sc in scenarios:
        for phase_num in (1, 2):
            p_feeds = [f for f in sc.get("feeds", []) if f.get("phase") == phase_num]
            p_x = [x for x in sc.get("x_posts", []) if x.get("phase") == phase_num]
            if len(p_feeds) + len(p_x) <= 1:
                continue
            # Prefer feed item as primary trigger if present, else first X post
            keep_feed = p_feeds[0] if p_feeds else None
            keep_x = None if keep_feed else p_x[0]
            for f in p_feeds:
                if f is keep_feed:
                    continue
                sc["feeds"].remove(f)
                sc.setdefault("web_pages", []).append({
                    "id": f"corrob-feed-{f['guid']}",
                    "phase": phase_num,
                    "url": f["url"],
                    "title": f["title"],
                    "snippet": f.get("summary") or f.get("body_text", "")[:220],
                    "published_at": f"{f.get('pub_offset_min', -2)}m",
                    "keywords": sc.get("routing_keywords", []),
                    "body": f.get("body_text", ""),
                })
            for x in p_x:
                if x is keep_x:
                    continue
                sc["x_posts"].remove(x)
                sc.setdefault("web_pages", []).append({
                    "id": f"corrob-x-{x['id']}",
                    "phase": phase_num,
                    "url": x["url"],
                    "title": f"@{x['author']} on X: {x['text'][:85]}",
                    "snippet": x["text"][:240],
                    "published_at": f"{x.get('pub_offset_min', -2)}m",
                    "keywords": sc.get("routing_keywords", []) + [x["author"].lower()],
                    "body": f"@{x['author']} posted on X:\n{x['text']}",
                })
    for sc in scenarios:
        p = OUT_DIR / f"{sc['scenario_id']}.json"
        p.write_text(json.dumps(sc, indent=2, ensure_ascii=False), encoding="utf-8")
        print(f"  Wrote {p.name} ({sc['category']}, tokens={sc['active_tokens']}, p1_triggers={sum(1 for f in sc['feeds'] if f['phase']==1)+sum(1 for x in sc['x_posts'] if x['phase']==1)})")
    print(f"\nTotal scenarios generated: {len(scenarios)}")


if __name__ == "__main__":
    main()
