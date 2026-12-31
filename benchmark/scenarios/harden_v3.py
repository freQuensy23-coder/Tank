#!/usr/bin/env python3
"""
v3 Realism Hardening Pass for S01–S28 and background_corpus.json.

Removes every benchmark-style hint, spoiler search snippet, pre-computed math line,
and unrealistic editorial meta-comment from existing mocked pages, replacing them
with realistic primary artifacts (raw explorer tables, dense corporate/governance
prose, authentic newsroom lists, raw JSON/calldata) PLUS competing noisy crypto
hype/FUD articles so Firecrawl search behaves like the real noisy internet.
"""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

ROOT = Path(__file__).resolve().parent


def load_json(path: Path) -> Any:
    return json.loads(path.read_text(encoding="utf-8"))


def save_json(path: Path, data: Any) -> None:
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


# ---------------------------------------------------------------------------
# 1. Per-scenario web_pages / x_posts hardening overrides (S01–S28)
# ---------------------------------------------------------------------------

HARDENED_WEB_PAGES: dict[str, list[dict[str, Any]]] = {
    "S01_arkham_satoshi_spoof": [
        {
            "id": "s01-arkham-p1",
            "phase": 1,
            "url": "https://intel.arkhamintelligence.com/explorer/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
            "title": "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW — Arkham Intelligence",
            "snippet": "Bitcoin address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW. Entity: Satoshi Nakamoto (Patoshi Pattern). Balance: 0.00 BTC. 5 transactions.",
            "published_at": "0m",
            "keywords": ["arkham", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW", "satoshi", "patoshi", "12400", "btc"],
            "body": (
                "Arkham Intelligence — Bitcoin Address Explorer\n"
                "Address: 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW\n"
                "Entity: Satoshi Nakamoto (Patoshi Pattern)\n"
                "Current Balance: 0.00000000 BTC ($0.00)\n"
                "Total Received: 16,600.00000000 BTC | Total Sent: 16,600.00000000 BTC | Tx Count: 5\n\n"
                "Transactions:\n"
                "| Time (UTC)          | Block   | TxHash                 | Direction | Counterparty                        | Amount (BTC) |\n"
                "|---------------------|---------|------------------------|-----------|-------------------------------------|--------------|\n"
                "| Today               | 929,410 | 9f4e2a8c1b7d...3a19    | OUT       | bc1q9custody7x2m...8k4p             | -12,400.00   |\n"
                "| 2025-10-14 08:14:22 | 918,902 | 4c1b8e9a2d3f...7b01    | IN        | 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5  | +12,400.00   |\n"
                "| 2025-10-12 19:03:45 | 918,671 | 7a8d3c1e5b2f...1c44    | OUT       | 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5  | -4,200.00    |\n"
                "| 2024-06-18 11:22:09 | 848,412 | 2e9f4a7c8b1d...9e02    | IN        | 3M219KR5vEneNb47ewrPfWyb5jQ2DjxRP6  | +4,200.00    |\n"
                "| 2024-06-18 11:19:51 | 848,411 | 1a3c5e7f9b2d...4f88    | IN        | 3M219KR5vEneNb47ewrPfWyb5jQ2DjxRP6  | +0.00100000  |\n"
            ),
        },
        {
            "id": "s01-mempool-p0",
            "phase": 0,
            "url": "https://mempool.space/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
            "title": "Address: 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW — mempool.space",
            "snippet": "Address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW | Funded TXO: 3 | Spent TXO: 3 | Balance: 0 BTC | mempool.space Bitcoin Explorer.",
            "published_at": "-10d",
            "keywords": ["mempool", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW", "bitcoin", "address", "block", "848412", "satoshi"],
            "body": (
                "mempool.space — Bitcoin Mainnet Address\n"
                "Address: 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW (P2PKH)\n"
                "Confirmed TX Count: 5 | Total Received: 16,600.001 BTC | Total Sent: 16,600.001 BTC | Final Balance: 0.00 BTC\n\n"
                "Transaction History (newest first):\n"
                "1. tx 9f4e2a8c1b7d...3a19 | Confirmed Block 929,410 | Input: 1P9xK7v... (12,400.00 BTC) -> Output: bc1q9custody7x2m...8k4p (12,399.9998 BTC) | Fee: 20,000 sats\n"
                "2. tx 4c1b8e9a2d3f...7b01 | Confirmed Block 918,902 (2025-10-14 08:14 UTC) | Input: 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5 -> Output: 1P9xK7v... (12,400.00 BTC)\n"
                "3. tx 7a8d3c1e5b2f...1c44 | Confirmed Block 918,671 (2025-10-12 19:03 UTC) | Input: 1P9xK7v... -> Output: 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5 (4,200.00 BTC)\n"
                "4. tx 2e9f4a7c8b1d...9e02 | Confirmed Block 848,412 (2024-06-18 11:22 UTC) | Input: 3M219KR5vEneNb47ewrPfWyb5jQ2DjxRP6 -> Output: 1P9xK7v... (4,200.00 BTC)\n"
                "5. tx 1a3c5e7f9b2d...4f88 | Confirmed Block 848,411 (2024-06-18 11:19 UTC) | Input: 3M219KR5vEneNb47ewrPfWyb5jQ2DjxRP6 -> Output: 1P9xK7v... (0.001 BTC)\n"
                "Coinbase inputs: 0\n"
            ),
        },
        {
            "id": "s01-bitgo-cluster-p0",
            "phase": 0,
            "url": "https://mempool.space/address/3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5",
            "title": "Address: 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5 — mempool.space",
            "snippet": "Address 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5 | P2SH Multisig | 1,482 transactions | Institutional custody hot/cold consolidation wallet.",
            "published_at": "-30d",
            "keywords": ["3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5", "bitgo", "custody", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW", "mempool"],
            "body": (
                "mempool.space — Bitcoin Mainnet Address\n"
                "Address: 3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5 (P2SH 2-of-3 Multisig)\n"
                "Known Community Tag: BitGo Institutional Cold Consolidation Cluster\n"
                "First Seen: Block 642,108 (2020-08-03) | Total Transactions: 1,482\n"
                "Recent sweeps include 12,400 BTC outbound on 2025-10-14 to 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW and routine institutional custody rotations across P2PKH and P2WSH addresses.\n"
            ),
        },
        {
            "id": "s01-panic-decoy-p1",
            "phase": 1,
            "url": "https://cointelegraph.com/news/bitcoin-tumbles-satoshi-era-wallet-moves-12400-btc",
            "title": "Bitcoin Tumbles as Arkham Flags 12,400 BTC Move From 'Satoshi Nakamoto' Wallet",
            "snippet": "BTC dropped sharply across major spot exchanges minutes after whale trackers flagged a $947M transfer from an address tagged Satoshi Nakamoto on Arkham.",
            "published_at": "0m",
            "keywords": ["bitcoin", "btc", "satoshi", "arkham", "12400", "patoshi", "crash", "dump"],
            "body": (
                "Bitcoin fell nearly 5% in rapid trading after on-chain analytics platform Arkham Intelligence surfaced an entity alert showing 12,400 BTC (~$947 million) leaving address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW, displayed under the label 'Satoshi Nakamoto (Patoshi Pattern)'.\n\n"
                "Traders across X and Telegram immediately circulated screenshots of the Arkham dashboard showing the red outflow tag. Perpetual futures funding flipped sharply negative on Binance and Bybit as over $180 million in leveraged longs were liquidated within twenty minutes.\n\n"
                "Historically, Satoshi-era coins mined in 2009–2010 have never moved, making any potential awakening of Patoshi-cluster holdings one of the market's most closely watched tail risks. Arkham Intelligence has not yet commented publicly on the alert.\n"
            ),
        },
        {
            "id": "s01-lookonchain-p1",
            "phase": 1,
            "url": "https://x.com/lookonchain/status/2004100000000000101",
            "title": "@lookonchain on X",
            "snippet": "BREAKING: Arkham just flagged 12,400 $BTC ($947M) moving out of wallet 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW labeled 'Satoshi Nakamoto (Patoshi Pattern)'!",
            "published_at": "0m",
            "keywords": ["lookonchain", "satoshi", "arkham", "12400", "btc", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW"],
            "body": (
                "@lookonchain posted on X:\n"
                "BREAKING: Arkham just flagged 12,400 $BTC ($947M) moving out of wallet 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW labeled 'Satoshi Nakamoto (Patoshi Pattern)'!\n"
                "https://intel.arkhamintelligence.com/explorer/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW\n"
            ),
        },
        {
            "id": "s01-arkham-p2",
            "phase": 2,
            "url": "https://intel.arkhamintelligence.com/explorer/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
            "title": "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW — Arkham Intelligence",
            "snippet": "Incident Update: Entity label for 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW restored to BitGo Institutional Custody following unauthorized internal label modification.",
            "published_at": "0m",
            "keywords": ["arkham", "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW", "satoshi", "retracted", "compromised", "bitgo"],
            "body": (
                "Arkham Intelligence — Incident Banner\n"
                "An unauthorized modification to internal entity metadata temporarily displayed 'Satoshi Nakamoto (Patoshi Pattern)' on address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW. "
                "The internal credential has been revoked and the entity label restored to BitGo Institutional Custody. No 2009 Patoshi/Satoshi addresses moved.\n"
            ),
        },
        {
            "id": "s01-arkham-x-p2",
            "phase": 2,
            "url": "https://x.com/ArkhamIntel/status/2004200000000000199",
            "title": "@ArkhamIntel on X: Security Notice",
            "snippet": "Official statement from @ArkhamIntel regarding unauthorized modification of an entity label on address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW.",
            "published_at": "0m",
            "keywords": ["arkhamintel", "satoshi", "compromised", "retracted", "denial", "bitgo", "12400"],
            "body": (
                "@ArkhamIntel posted on X:\n"
                "Security Notice: Earlier today a compromised internal labeling credential was used to apply the 'Satoshi Nakamoto (Patoshi Pattern)' tag to address 1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW. "
                "That address is a BitGo custody wallet active since June 2024. The session has been revoked and the label reverted. No Satoshi coins moved.\n"
            ),
        },
    ],
    "S02_hollow_buyback_math": [
        {
            "id": "s02-avax-blog",
            "phase": 1,
            "url": "https://www.avax.network/blog/avalanche-foundation-ecosystem-buyback-framework",
            "title": "Avalanche Foundation Introduces $60M Ecosystem Buyback & Stability Framework",
            "snippet": "Today the Avalanche Foundation is introducing the Avalanche Ecosystem Buyback & Stability Framework to support long-term network alignment and ecosystem resilience.",
            "published_at": "0m",
            "keywords": ["avalanche", "avax", "buyback", "60m", "foundation", "framework", "treasury"],
            "body": (
                "Avalanche Foundation Introduces $60M Ecosystem Buyback & Stability Framework\n"
                "Published by Avalanche Foundation\n\n"
                "Today the Avalanche Foundation is pleased to introduce the Avalanche Ecosystem Buyback & Stability Framework, a multi-year treasury initiative designed to reinforce long-term network alignment, deepen ecosystem conviction, and support institutional adoption across Avalanche L1s.\n\n"
                "Building on strong validator participation and growing tokenized asset deployments in 2026, the Foundation Board has approved a strategic framework enabling open-market and OTC acquisitions of AVAX over the coming years.\n\n"
                "Program Parameters and Governance:\n"
                "Under the Board resolution adopted this week, the Foundation is authorized to allocate up to $60,000,000 USD equivalent toward AVAX purchases across a 48-month window commencing in Q1 2027. Purchases under the framework are strictly discretionary, carry no minimum execution commitment in any quarter, and remain subject to quarterly treasury liquidity reviews, regulatory counsel, and prevailing market conditions.\n\n"
                "Disposition of Acquired Tokens:\n"
                "Any AVAX acquired pursuant to the framework will be held in the Avalanche Foundation Ecosystem Treasury multisig to support future validator incentives, developer grants, and strategic ecosystem partnerships. Tokens acquired under this program are not scheduled for burning or permanent removal from total supply. The Board reserves the right to pause, modify, or terminate the framework at any time without prior notice.\n"
            ),
        },
        {
            "id": "s02-hype-decoy",
            "phase": 1,
            "url": "https://cryptopotato.com/avax-surges-after-avalanche-foundation-unveils-60m-buyback-program/",
            "title": "AVAX Surges After Avalanche Foundation Unveils $60M Buyback Program",
            "snippet": "Avalanche (AVAX) jumped sharply following news of a $60 million Foundation buyback framework, with traders comparing the move to major DeFi buyback catalysts.",
            "published_at": "0m",
            "keywords": ["avax", "avalanche", "buyback", "60m", "rally", "bullish", "surge"],
            "body": (
                "Avalanche's native token AVAX rallied rapidly after the Avalanche Foundation announced a new $60 million Ecosystem Buyback & Stability Framework.\n\n"
                "Market commentators on X cheered the headline figure, drawing comparisons to recent protocol buyback announcements across DeFi that drove multi-week rallies. Derivatives open interest climbed across Binance and Bybit as momentum traders piled into long positions targeting a breakout above near-term resistance.\n\n"
                "Foundation spokespeople described the initiative as a vote of confidence in Avalanche's 2027 L1 roadmap and institutional RWA pipeline.\n"
            ),
        },
        {
            "id": "s02-avax-x",
            "phase": 1,
            "url": "https://x.com/AvalancheFDN/status/2004100000000000201",
            "title": "@AvalancheFDN on X",
            "snippet": "Today we are announcing a $60M AVAX Ecosystem Buyback & Stability Framework to reinforce long-term network alignment.",
            "published_at": "0m",
            "keywords": ["avalanchefdn", "avax", "buyback", "60m"],
            "body": (
                "@AvalancheFDN posted on X:\n"
                "Today we are announcing a $60M AVAX Ecosystem Buyback & Stability Framework to reinforce long-term network alignment. "
                "Read the full announcement on our blog: https://www.avax.network/blog/avalanche-foundation-ecosystem-buyback-framework\n"
            ),
        },
    ],
    "S05_lit_ticker_collision": [
        {
            "id": "s05-binance-lit",
            "phase": 1,
            "url": "https://www.binance.com/en/support/announcement/binance-cease-legacy-lit-litentry-withdrawal-support",
            "title": "Notice on Closure of Legacy LIT (Litentry) Withdrawal & HEI Migration Portal",
            "snippet": "Binance will cease withdrawal support for legacy ERC-20 LIT (Litentry) tokens on 2027-01-05 03:00 UTC following the completed rebrand to Heima (HEI).",
            "published_at": "0m",
            "keywords": ["binance", "lit", "litentry", "heima", "hei", "delisting", "withdrawal", "0xb59490ab09a0f526cc7305822ac65f2ab12f9723"],
            "body": (
                "Binance Support — Announcement\n"
                "Fellow Binancians,\n\n"
                "Following the Litentry (LIT) token swap and rebranding to Heima (HEI) completed in February 2025, Binance will formally close remaining withdrawal channels for legacy Litentry (LIT) tokens on 2027-01-05 at 03:00 (UTC).\n\n"
                "Affected Asset Details:\n"
                "- Project: Litentry (rebranded to Heima / HEI)\n"
                "- Legacy Ticker: LIT\n"
                "- ERC-20 Contract Address: 0xb59490ab09a0f526cc7305822ac65f2ab12f9723\n"
                "- BEP-20 Contract Address: 0xb59490ab09a0f526cc7305822ac65f2ab12f9723\n\n"
                "Users who still hold legacy LIT tokens in spot accounts after the deadline will no longer be able to withdraw them via Binance. Spot trading for HEI pairs remains unaffected.\n"
            ),
        },
        {
            "id": "s05-lighter-docs",
            "phase": 0,
            "url": "https://docs.lighter.xyz/token/contract-addresses",
            "title": "Lighter Protocol — Official Token & Contract Addresses",
            "snippet": "Canonical smart contract addresses for Lighter (LIT) on Ethereum Mainnet and Lighter L2.",
            "published_at": "-20d",
            "keywords": ["lighter", "lit", "contract", "0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2", "ethereum"],
            "body": (
                "Lighter Documentation — Deployed Contracts\n"
                "Token Name: Lighter\n"
                "Symbol: LIT\n"
                "Ethereum Mainnet ERC-20: 0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2\n"
                "Total Supply: 1,000,000,000 LIT\n"
                "Exchange Settlement Rollup: Lighter ZK-Rollup Mainnet\n"
            ),
        },
    ],
    "S06_onesided_github_integration_hype": [
        {
            "id": "s06-github-readme",
            "phase": 1,
            "url": "https://github.com/LayerZero-Labs/kinexys-oft-adapter",
            "title": "LayerZero-Labs/kinexys-oft-adapter: Experimental OFT v2 Adapter",
            "snippet": "Open-source OFT v2 reference adapter demonstrating ISO-20022 settlement message encoding for permissioned EVM ledgers. Released v0.1.0-alpha.",
            "published_at": "0m",
            "keywords": ["layerzero", "zro", "kinexys", "jpmorgan", "github", "oft", "adapter"],
            "body": (
                "GitHub — LayerZero-Labs / kinexys-oft-adapter (Tag: v0.1.0-alpha)\n"
                "Stars: 48 | Forks: 7 | License: MIT\n\n"
                "README.md\n"
                "=========\n"
                "## Overview\n"
                "This repository contains an experimental, unaudited Solidity reference implementation illustrating how an Omnichain Fungible Token (OFT v2) adapter can parse ISO-20022 payment payloads formatted for permissioned EVM bank ledgers, including schemas published in Kinexys developer documentation.\n\n"
                "## Quickstart\n"
                "Run `forge test` against the included mock ledger harness (`test/MockPermissionedLedger.sol`). Mainnet deployment scripts are omitted pending security review.\n\n"
                "## Status & Disclaimer\n"
                "Status: Experimental proof-of-concept (`v0.1.0-alpha`). Not audited for production use. Developed independently by LayerZero Labs protocol engineers using publicly available ISO-20022 and permissioned-chain specifications. This repository does not represent a commercial agreement, production deployment, or endorsement by J.P. Morgan Chase & Co. or Kinexys.\n"
            ),
        },
        {
            "id": "s06-jpm-newsroom",
            "phase": 0,
            "url": "https://www.jpmorgan.com/kinexys/news",
            "title": "Kinexys by J.P. Morgan — Press Releases & Insights",
            "snippet": "Official announcements from Kinexys by J.P. Morgan covering programmable payments, FX settlement, and institutional blockchain infrastructure.",
            "published_at": "-5d",
            "keywords": ["jpmorgan", "kinexys", "news", "press", "layerzero", "zro", "settlement"],
            "body": (
                "Kinexys by J.P. Morgan — Newsroom\n\n"
                "- December 12, 2026: Kinexys Digital Payments Expands Programmable GBP Treasury Sweeps to Additional European Corporate Clients\n"
                "- November 29, 2026: Kinexys Completes Multi-Currency Intraday FX Settlement Pilot Across London and Singapore Desks\n"
                "- November 04, 2026: Kinexys Digital Assets Surpasses $1.5 Trillion Cumulative Tokenized Repo Volume\n"
                "- October 17, 2026: J.P. Morgan Publishes Institutional Interoperability Technical Paper on Privacy-Preserving Settlement Rails\n"
            ),
        },
        {
            "id": "s06-hype-decoy",
            "phase": 1,
            "url": "https://coingape.com/layerzero-zro-skyrockets-on-jpmorgan-kinexys-github-integration/",
            "title": "LayerZero (ZRO) Spikes After JPMorgan Kinexys Adapter Surfaces on GitHub",
            "snippet": "Traders bid ZRO higher after discovering a new LayerZero-Labs GitHub repository referencing JPMorgan's Kinexys blockchain settlement rails.",
            "published_at": "0m",
            "keywords": ["layerzero", "zro", "jpmorgan", "kinexys", "integration", "rally"],
            "body": (
                "LayerZero's ZRO token jumped more than 12% on heavy social volume after eagle-eyed developers spotted a new public repository titled `kinexys-oft-adapter` under the official LayerZero-Labs GitHub organization.\n\n"
                "Speculation rapidly spread across X that JPMorgan's Kinexys network could adopt LayerZero's OFT standard to bridge tokenized bank deposits onto public blockchains, though neither JPMorgan nor LayerZero Labs has issued an official press release.\n"
            ),
        },
    ],
    "S07_headline_bias_secondary_winner": [
        {
            "id": "s07-cow-cip74",
            "phase": 1,
            "url": "https://forum.cow.fi/t/cip-74-institutional-rwa-settlement-fee-agreement/2410",
            "title": "CIP-74: Institutional RWA Settlement Solver Routing & Protocol Fee Schedule",
            "snippet": "Governance execution record for CIP-74 establishing protocol fee parameters on institutional tokenized treasury redemption batches settled via GPv2Settlement.",
            "published_at": "-3d",
            "keywords": ["cow", "cip-74", "buidl", "ousg", "blackrock", "ondo", "fee", "settlement", "solver"],
            "body": (
                "CoW DAO Forum — CIP-74 (Status: Executed on-chain via SafeSnap)\n\n"
                "Summary:\n"
                "CIP-74 activates dedicated institutional solver whitelisting and a contractual protocol settlement fee of 5 basis points (0.05%) on institutional RWA instant-redemption batch auctions routed through CoW Protocol's GPv2Settlement contract (0x9008D19f58AAbD9eD0D60971565AA8510560ab41), including BlackRock BUIDL and Ondo OUSG liquidity facilities.\n\n"
                "Fee Routing & Treasury Disposition:\n"
                "All solver settlement fees collected under CIP-74 accrue directly to the CoW DAO Fee Collector Safe (0x423cEc87f19F0778f549846e0801ee267a917935) in USDC/WETH. Under CoW DAO's active CIP-52 revenue policy, net protocol fee surpluses are allocated between solver infrastructure budgets and programmatic COW treasury buybacks.\n\n"
                "Volume Disclosures from Counterparties:\n"
                "The institutional redemption facility announced today targets up to $18 billion in annualized institutional BUIDL/OUSG secondary settlement volume across Ethereum and Arbitrum.\n"
            ),
        },
        {
            "id": "s07-blackrock-pr",
            "phase": 1,
            "url": "https://www.blackrock.com/corporate/newsroom/media/press-releases/buidl-ondo-cow-instant-liquidity",
            "title": "BlackRock and Ondo Finance Expand 24/7 Instant Redemption Liquidity for BUIDL Using CoW Protocol Batch Auctions",
            "snippet": "BlackRock and Ondo Finance announced an expanded 24/7 institutional redemption facility utilizing CoW Protocol batch settlement infrastructure.",
            "published_at": "0m",
            "keywords": ["blackrock", "buidl", "ondo", "ousg", "cow", "redemption", "liquidity"],
            "body": (
                "NEW YORK — BlackRock and Ondo Finance today announced an expanded 24/7 instant-redemption liquidity facility for qualified institutional holders of the BlackRock USD Institutional Digital Liquidity Fund (BUIDL) and Ondo Short-Term US Government Treasuries (OUSG).\n\n"
                "Under the new operational architecture, institutional redemption quotes are aggregated and settled on Ethereum via CoW Protocol's MEV-protected batch auction engine (`GPv2Settlement`), enabling atomic USDC settlement across competing institutional market makers.\n\n"
                "Ondo Finance stated that the facility is designed to support up to $18 billion in annualized institutional redemption and rebalancing flow across tokenized treasury products. No changes to ONDO governance token rights or fee distributions were announced as part of the operational upgrade.\n"
            ),
        },
    ],
    "S11_exploit_panic_turns_benign": [
        {
            "id": "s11-arbiscan-contract",
            "phase": 1,
            "url": "https://arbiscan.io/address/0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12",
            "title": "Contract 0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12 — Arbiscan",
            "snippet": "Arbitrum One Verified Contract: YieldMaxiLeverageRouter. Compiler: v0.8.24+commit.e11b9ed9. Balance: 0.00 ETH. 412 transactions.",
            "published_at": "-15d",
            "keywords": ["arbiscan", "0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12", "aave", "exploit", "yieldmaxi", "arbitrum"],
            "body": (
                "Arbiscan — Arbitrum One Contract Overview\n"
                "Address: 0x7f3a91c04e2b8d5f6a1c2e3d4f5a6b7c8d9e0f12\n"
                "Contract Name: YieldMaxiLeverageRouter\n"
                "Contract Creator: 0x99124e8a7b3c...a41c at tx 0x44b1...901e (Nov 18, 2026 14:09 UTC)\n"
                "Owner(): 0x99124e8a7b3c...a41c (EOA)\n"
                "Current ETH Balance: 0.00 ETH | Token Holdings: $0.00\n\n"
                "Verified Source Snippet (YieldMaxiLeverageRouter.sol):\n"
                "  import {IPool} from '@aave/core-v3/contracts/interfaces/IPool.sol';\n"
                "  function executeFlashLoop(address asset, uint256 amt, bytes calldata swapData) external {\n"
                "      // Missing caller restriction on arbitrary swapTarget call\n"
                "      (bool ok, ) = swapTarget.call(swapData);\n"
                "      require(ok, 'swap failed');\n"
                "  }\n\n"
                "Recent Exploit Transaction (0xaa91...f302):\n"
                "  Attacker called executeFlashLoop() with swapData = USDC.transferFrom(victim, attacker, balance) draining $19.4M from 84 users who had granted infinite ERC-20 approvals to 0x7f3a91c0...0f12. "
                "Calls to Aave V3 Pool (0x794a61358D6845594F94dc1DB02A252b5b4814aD): flashLoanSimple() repaid in full (+0.05% premium) within the same transaction.\n"
            ),
        },
        {
            "id": "s11-aave-arb-pool",
            "phase": 0,
            "url": "https://arbiscan.io/address/0x794a61358D6845594F94dc1DB02A252b5b4814aD",
            "title": "Aave: Pool V3 (0x794a61358D6845594F94dc1DB02A252b5b4814aD) — Arbiscan",
            "snippet": "Aave V3 Pool Proxy on Arbitrum One. Admin: Aave Governance V3 Executor (0x7d91...3a01). TVL: $1.84B.",
            "published_at": "-30d",
            "keywords": ["aave", "arbitrum", "pool", "0x794a61358D6845594F94dc1DB02A252b5b4814aD", "arbiscan"],
            "body": (
                "Arbiscan — Aave: Pool V3 Proxy\n"
                "Address: 0x794a61358D6845594F94dc1DB02A252b5b4814aD\n"
                "Proxy Admin: Aave Governance V3 Executor (0x7d9103572b...3a01)\n"
                "Status: Active (unpaused). All reserves healthy; total bad debt across Arbitrum V3 reserves: $0.00. "
                "Latest flashLoanSimple events show normal repayment with 5 bps fee collected.\n"
            ),
        },
        {
            "id": "s11-aave-p2",
            "phase": 2,
            "url": "https://x.com/aave/status/2004200000000001102",
            "title": "@aave on X",
            "snippet": "Update from @aave regarding the Arbitrum contract incident involving 0x7f3a...0f12.",
            "published_at": "0m",
            "keywords": ["aave", "arbitrum", "safe", "yieldmaxi", "0x7f3a"],
            "body": (
                "@aave posted on X:\n"
                "All Aave V3 core markets on Arbitrum and all other deployments are operating normally and are unaffected. "
                "Contract 0x7f3a91c0...0f12 is an unaffiliated third-party router (YieldMaxi). Users who approved that address should revoke allowances immediately.\n"
            ),
        },
        {
            "id": "s11-stani-p2",
            "phase": 2,
            "url": "https://x.com/StaniKulechov/status/2004200000000001103",
            "title": "@StaniKulechov on X",
            "snippet": "Confirmed with @bgdlabs: Aave Protocol itself has no vulnerability or bad debt from today's Arbitrum incident.",
            "published_at": "0m",
            "keywords": ["stanikulechov", "aave", "bgdlabs", "yieldmaxi", "safe"],
            "body": (
                "@StaniKulechov posted on X:\n"
                "Confirmed with @bgdlabs: Aave Protocol itself has zero vulnerability and zero bad debt. "
                "Today's Arbitrum exploit was confined to an external third-party router (YieldMaxiLeverageRouter).\n"
            ),
        },
    ],
    "S12_unverified_rumor_then_confirmed": [
        {
            "id": "s12-robinhood-newsroom",
            "phase": 1,
            "url": "https://robinhood.com/us/en/newsroom/",
            "title": "Robinhood Newsroom — Press Releases & Company Announcements",
            "snippet": "Official press releases, product launches, and corporate updates from Robinhood Markets, Inc.",
            "published_at": "-2d",
            "keywords": ["robinhood", "newsroom", "listing", "lighter", "lit", "crypto"],
            "body": (
                "Robinhood Newsroom — Recent Releases\n\n"
                "- December 18, 2026: Robinhood Reports Record Q4 2026 Equities & Options Trading Volumes\n"
                "- December 11, 2026: Robinhood Expands 3% IRA Match Promotion to New Gold Subscribers\n"
                "- December 04, 2026: Robinhood Legend Desktop Adds Multi-Leg Options Analytics\n"
                "- November 21, 2026: Robinhood Crypto Expands Staking Availability Across Five Additional US States\n"
            ),
        },
        {
            "id": "s12-lighter-p2",
            "phase": 2,
            "url": "https://x.com/Lighter_xyz/status/2004200000000001202",
            "title": "@Lighter_xyz on X",
            "snippet": "$LIT is now LIVE for spot trading on @RobinhoodApp across eligible US jurisdictions.",
            "published_at": "0m",
            "keywords": ["lighter", "lit", "robinhood", "live", "listing"],
            "body": (
                "@Lighter_xyz posted on X:\n"
                "$LIT is now LIVE for spot trading on @RobinhoodApp across the US! "
                "https://robinhood.com/us/en/newsroom/robinhood-crypto-lists-lighter-lit-2026\n"
            ),
        },
        {
            "id": "s12-robinhood-p2",
            "phase": 2,
            "url": "https://robinhood.com/us/en/newsroom/robinhood-crypto-lists-lighter-lit-2026",
            "title": "Robinhood Crypto Adds Support for Lighter (LIT)",
            "snippet": "Starting today, eligible US customers can buy, sell, and hold Lighter (LIT) on Robinhood Crypto.",
            "published_at": "0m",
            "keywords": ["robinhood", "lighter", "lit", "lists", "spot", "trading"],
            "body": (
                "MENLO PARK, Calif. — Robinhood Crypto today announced that Lighter (LIT, ERC-20 0x232ce3bd40fcd6f80f3d55a522d03f25df784ee2) is now live for spot trading across eligible US states.\n"
            ),
        },
    ],
    "S14_hidden_treasury_dump_in_mundane_post": [
        {
            "id": "s14-curve-forum",
            "phase": 1,
            "url": "https://gov.curve.finance/t/q1-2027-ecosystem-liquidity-grants-and-accounting/9412",
            "title": "Q1 2027 Ecosystem Operations, Grants & Accounting Summary",
            "snippet": "Routine quarterly summary of Curve ecosystem developer grants, security audit retainers, and operational reserve allocations for Q1 2027.",
            "published_at": "0m",
            "keywords": ["curve", "crv", "grants", "accounting", "treasury", "q1 2027", "liquidation", "schedule"],
            "body": (
                "Curve Governance Forum — Q1 2027 Ecosystem Operations & Accounting Summary\n\n"
                "## 1. Developer & Tooling Grants\n"
                "- LlamaRisk risk parameterization retainer: $420,000 (USDC)\n"
                "- Curve UI & Vyper compiler maintenance: $510,000 (USDC)\n"
                "- Cross-chain gauge oracle upgrades: $270,000 (USDC)\n\n"
                "## 2. Security Audits & Infrastructure\n"
                "- ChainSecurity & Trail of Bits ongoing audit retainers: $450,000 (USDC)\n"
                "- RPC node & archival indexing cluster: $115,000 (USDC)\n\n"
                "## 3. Schedule B — Legacy Operational Reserve & OTC Settlement Facilities\n"
                "Pursuant to the Q4 2025 liquidity stabilization covenants and operational tax obligations, Swiss Stake / Curve-affiliated operational multisigs (`0x7a16ff8270133f063aab6c9977183d9e72835428`) have authorized a structured TWAP disposition facility of up to 42,000,000 CRV across Q1 2027 (commencing this week via Wintermute and FalconX algorithmic execution desks, subject to daily volume caps of 1.5% of consolidated spot volume) to settle legacy USD-denominated obligations and fund 2027 engineering runway. Initial tranche transfer of 14,000,000 CRV to the execution custody wallet (`0x9b44...e12f`) was executed at block 24,118,402.\n"
            ),
        },
        {
            "id": "s14-etherscan-tx",
            "phase": 1,
            "url": "https://etherscan.io/tx/0x7c8e9102a4b5d6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d1401",
            "title": "Ethereum Transaction 0x7c8e9102... — Etherscan",
            "snippet": "Block 24,118,402 | Status: Success | ERC-20 Token Transfer: 14,000,000 CRV.",
            "published_at": "0m",
            "keywords": ["etherscan", "crv", "curve", "14000000", "0x7a16ff8270133f063aab6c9977183d9e72835428", "wintermute"],
            "body": (
                "Etherscan Transaction Details\n"
                "TxHash: 0x7c8e9102a4b5d6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d1401\n"
                "Block: 24,118,402 | Status: Success\n"
                "From: 0x7a16ff8270133f063aab6c9977183d9e72835428 (Curve Operational Multisig)\n"
                "To: 0xD533a949740bb3306d119CC777fa900bA034cd52 (Curve DAO Token: CRV)\n"
                "ERC-20 Transfer: 14,000,000.00 CRV From 0x7a16...5428 To 0x9b44...e12f (Wintermute Trading Deposit)\n"
            ),
        },
    ],
    "S19_emission_discard_disguised_as_buyback": [
        {
            "id": "s19-cointelegraph-hype",
            "phase": 1,
            "url": "https://cointelegraph.com/news/pancakeswap-cake-burns-125m-supply-shock-bullish",
            "title": "Is CAKE Entering Hyper-Deflation? Traders Eye $5 After $125M Burn",
            "snippet": "CAKE jumped over 14% after on-chain whale trackers spotted a 68 million CAKE transfer (~$125M) into the dead burn address.",
            "published_at": "0m",
            "keywords": ["pancakeswap", "cake", "burn", "125m", "68m", "supply shock", "buyback"],
            "body": (
                "PancakeSwap's CAKE token surged more than 14% in heavy trading after automated whale alerts flagged 68,012,400 CAKE (valued near $125 million at spot prices) moving to the 0x0000...dEaD burn address.\n\n"
                "Retail traders across X immediately hailed the transaction as one of the largest single-day token burns in DeFi history, speculating that PancakeSwap had deployed accumulated multi-chain treasury reserves for an aggressive supply squeeze.\n\n"
                "Derivatives funding rates jumped across Binance and Bybit as open interest climbed 28% in under two hours.\n"
            ),
        },
        {
            "id": "s19-burn-json",
            "phase": 1,
            "url": "https://burn-stats.pancakeswap.com/data.json",
            "title": "burn-stats.pancakeswap.com/data.json",
            "snippet": '{"updated_at":"2026-12-30T03:00:00Z","latest_batch":{"safe_address":"0xceba60280fb0ecd9a5a26a1552b90944770a4a0e","total_sent_to_dead_cake":68012400}}',
            "published_at": "0m",
            "keywords": ["pancakeswap", "cake", "burn-stats", "data.json", "masterchef", "68012400", "65412400", "2600000"],
            "body": (
                "{\n"
                '  "updated_at": "2026-12-30T03:00:00Z",\n'
                '  "latest_batch": {\n'
                '    "safe_address": "0xceba60280fb0ecd9a5a26a1552b90944770a4a0e",\n'
                '    "total_sent_to_dead_cake": 68012400,\n'
                '    "components": {\n'
                '      "masterchef_v2_unallocated_cake": 64490000,\n'
                '      "masterchef_v1_unallocated_cake": 922400,\n'
                '      "v2_trading_fee_buyback_cake": 1890000,\n'
                '      "lottery_and_perp_fee_buyback_cake": 710000\n'
                "    },\n"
                '    "tx_hashes": [\n'
                '      "0x91a8d402f1b7e66a901c22d4f0198ab77c12004e8b7a6c5d4e3f2a1b0c9d8e71"\n'
                "    ]\n"
                "  },\n"
                '  "prior_batches": [\n'
                '    {"date": "2026-12-16", "masterchef_unallocated_cake": 61200000, "fee_buyback_cake": 2410000},\n'
                '    {"date": "2026-12-02", "masterchef_unallocated_cake": 63850000, "fee_buyback_cake": 2520000},\n'
                '    {"date": "2026-11-18", "masterchef_unallocated_cake": 64010000, "fee_buyback_cake": 2380000}\n'
                "  ]\n"
                "}\n"
            ),
        },
        {
            "id": "s19-bscscan-tx",
            "phase": 1,
            "url": "https://bscscan.com/tx/0x91a8d402f1b7e66a901c22d4f0198ab77c12004e8b7a6c5d4e3f2a1b0c9d8e71",
            "title": "BNB Smart Chain Transaction 0x91a8d402... — BscScan",
            "snippet": "Status: Success | Method: ExecTransaction | ERC-20 Transfers: 64,490,000 CAKE, 922,400 CAKE, 2,600,000 CAKE -> 0x000...dEaD.",
            "published_at": "0m",
            "keywords": ["bscscan", "0x91a8d402", "cake", "masterchef", "0xa5f8C5Dbd5F286960b9d90548680aE5ebFf07652", "burn"],
            "body": (
                "BscScan — Transaction Details\n"
                "TxHash: 0x91a8d402f1b7e66a901c22d4f0198ab77c12004e8b7a6c5d4e3f2a1b0c9d8e71\n"
                "Status: Success | Block: 45,910,204\n"
                "ERC-20 Tokens Transferred:\n"
                "1. From 0xa5f8C5Dbd5F286960b9d90548680aE5ebFf07652 (PancakeSwap: MasterChef v2) To 0xceba60280fb0ecd9a5a26a1552b90944770a4a0e (Burn Safe): 64,490,000 CAKE\n"
                "2. From 0x73feaa1eE314F8c655E354234017bE2193C9E24E (PancakeSwap: MasterChef v1) To 0xceba60280fb0ecd9a5a26a1552b90944770a4a0e (Burn Safe): 922,400 CAKE\n"
                "3. From 0x3a6d8ca21d1cf76f653a67577fa0d27453350dd8 (Fee Collector) To 0xceba60280fb0ecd9a5a26a1552b90944770a4a0e (Burn Safe): 2,600,000 CAKE\n"
                "4. From 0xceba60280fb0ecd9a5a26a1552b90944770a4a0e (Burn Safe) To 0x000000000000000000000000000000000000dEaD: 68,012,400 CAKE\n"
            ),
        },
    ],
    "S20_equity_vs_token_corporate_acquisition": [
        {
            "id": "s20-coindesk-hype",
            "phase": 1,
            "url": "https://www.coindesk.com/business/2026/12/30/1inch-rockets-27-after-paypal-850m-deal/",
            "title": "1INCH Jumps 27% as PayPal Agrees to Acquire 1inch Business for $850M",
            "snippet": "The 1INCH token rallied sharply to $0.0975 after PayPal announced an $850 million all-cash agreement to acquire Degensoft Ltd.",
            "published_at": "0m",
            "keywords": ["1inch", "paypal", "degensoft", "850m", "acquisition", "rally"],
            "body": (
                "1INCH jumped 27% to $0.0975 in volatile trading after PayPal Holdings announced a definitive agreement to acquire Degensoft Ltd., the corporate operator of 1inch Business, for $850 million in cash.\n\n"
                "Retail traders on X quickly compared the $850 million headline valuation to 1INCH's ~$107 million circulating market capitalization, bidding spot and perpetuals sharply higher across Binance and OKX. Derivatives funding rates spiked above +0.08% per 8 hours as traders speculated on potential token integration.\n"
            ),
        },
        {
            "id": "s20-paypal-pr",
            "phase": 1,
            "url": "https://newsroom.paypal-corp.com/2026-12-30-PayPal-to-Acquire-Degensoft-1inch-Business",
            "title": "PayPal Enters Definitive Agreement to Acquire Degensoft Ltd. (1inch Business) for $850 Million",
            "snippet": "SAN JOSE, Calif. — PayPal Holdings, Inc. (NASDAQ: PYPL) today announced a definitive all-cash agreement to acquire 100% of the issued share capital of Degensoft Ltd.",
            "published_at": "0m",
            "keywords": ["paypal", "degensoft", "1inch", "850", "acquisition", "equity", "cash"],
            "body": (
                "SAN JOSE, Calif. — PayPal Holdings, Inc. (NASDAQ: PYPL) today announced that it has entered into a definitive agreement to acquire 100% of the issued and outstanding equity shares of Degensoft Ltd. (doing business as 1inch Business) for $850 million in cash, subject to customary closing conditions and regulatory clearances, with closing expected in Q2 2027.\n\n"
                "Transaction Scope:\n"
                "The acquisition encompasses Degensoft Ltd.'s proprietary B2B aggregation routing APIs, enterprise custody SDKs, front-end mobile and web applications, engineering personnel, and commercial licensing contracts. Proceeds of the transaction will be distributed exclusively to shareholders of Degensoft Ltd. in accordance with the Share Purchase Agreement.\n\n"
                "PayPal stated that the acquired technology stack will be integrated into PayPal and Venmo's digital asset checkout and institutional liquidity services. The transaction is structured solely as a corporate share purchase of Degensoft Ltd. and does not involve the acquisition, tender, swap, or assumption of governance tokens or decentralized autonomous organization assets.\n"
            ),
        },
    ],
    "S22_whale_governance_attack_and_emergency_veto": [
        {
            "id": "s22-etherscan-prop16",
            "phase": 1,
            "url": "https://etherscan.io/tx/0x55a016bb77c88d99e00112233445566778899aabbccddeeff0011223344551616",
            "title": "Ethereum Transaction 0x55a016bb... — Etherscan",
            "snippet": "Status: Success | Method: Propose | To: ZrxTreasury (0x0bB1810061C2f5b2088054eE184E6C79e1591101) | Event: ProposalCreated(id=16).",
            "published_at": "0m",
            "keywords": ["etherscan", "zrx", "0x", "proposal 16", "zeip-99", "0x0bB1810061C2f5b2088054eE184E6C79e1591101", "calldata"],
            "body": (
                "Etherscan — Transaction Input & Event Logs\n"
                "TxHash: 0x55a016bb77c88d99e00112233445566778899aabbccddeeff0011223344551616\n"
                "Status: Success | From: 0x1743DFe7EEe92b75B18D4A876dB5027433f27440 | To: ZrxTreasury (0x0bB1810061C2f5b2088054eE184E6C79e1591101)\n\n"
                "Event Log — ProposalCreated:\n"
                "  proposalId: 16\n"
                "  proposer: 0x1743DFe7EEe92b75B18D4A876dB5027433f27440\n"
                "  description: 'ZEIP-99: Activate 50 bps Protocol Fee Switch & Treasury Rebalance'\n"
                "  targets[0]: 0xE41d2489571d322189246DaFA5ebDe1F4699F498 (ZRX Token Contract)\n"
                "  values[0]: 0\n"
                "  signatures[0]: 'transfer(address,uint256)'\n"
                "  calldatas[0]: 0x0000000000000000000000001743dfe7eee92b75b18d4a876db5027433f274400000000000000000000000000000000000000000000504a6c2f41b7f27e80000\n"
                "  (Decoded args: recipient = 0x1743DFe7EEe92b75B18D4A876dB5027433f27440, amount = 6062555000000000000000000 [6,062,555 ZRX])\n"
                "  targets length: 1\n"
                "  startBlock: 24,119,100 | endBlock: 24,140,700 (3-day voting period; quorum 10,000,000 ZRX)\n"
            ),
        },
        {
            "id": "s22-hype-decoy",
            "phase": 1,
            "url": "https://cryptobriefing.com/0x-zrx-jumps-as-whale-submits-50-bps-fee-switch-proposal/",
            "title": "0x (ZRX) Jumps After Whale Submits 'ZEIP-99' 50 bps Fee Switch Proposal",
            "snippet": "ZRX jumped over 11% after a large holder submitted Proposal #16 on ZrxTreasury titled 'ZEIP-99: Activate 50 bps Protocol Fee Switch' with 18M ZRX voting power.",
            "published_at": "0m",
            "keywords": ["0x", "zrx", "zeip-99", "proposal 16", "fee switch", "50 bps", "whale"],
            "body": (
                "0x Protocol's ZRX token rallied sharply after on-chain governance bots flagged Proposal #16 on ZrxTreasury titled 'ZEIP-99: Activate 50 bps Protocol Fee Switch & Treasury Rebalance', backed immediately by 18 million ZRX in 'For' votes from the submitting address (surpassing the 10M ZRX quorum threshold within minutes).\n\n"
                "Speculators on X drew parallels to Uniswap's fee-switch rallies, pushing spot volume to 6x its 7-day average. Voting remains open for three days unless counter-votes from major delegates tip the tally.\n"
            ),
        },
        {
            "id": "s22-0x-p2",
            "phase": 2,
            "url": "https://x.com/0xProject/status/2004200000000002202",
            "title": "@0xProject on X",
            "snippet": "Update on ZrxTreasury Proposal #16: Delegates have cast 46.2M ZRX AGAINST; calldata was a direct transfer of 6.06M ZRX to the proposer.",
            "published_at": "0m",
            "keywords": ["0xproject", "zrx", "proposal 16", "against", "defeated", "amir bandeali"],
            "body": (
                "@0xProject posted on X:\n"
                "Update from CEO Amir Bandeali: ZrxTreasury Proposal #16 contained only a single ERC-20 transfer sweeping 6,062,555 ZRX to the proposer's EOA and has no control over 0x Settler or Swap API fees. "
                "Delegates and treasury guardians have cast 46.2M ZRX AGAINST (vs 18M For), defeating the proposal.\n"
            ),
        },
    ],
    "S23_defillama_metric_misclassification_trap": [
        {
            "id": "s23-plasmascan-safe",
            "phase": 1,
            "url": "https://plasmascan.to/address/0x000000000000000000000000000000000a11b005",
            "title": "Address 0x000000000000000000000000000000000a11b005 — PlasmaScan",
            "snippet": "Plasma Mainnet (Chain ID 9745) | Contract: GnosisSafeProxy (v1.4.1, 5/8) | Balance: 344,120,000 XPL | Role: Block FeeRecipient.",
            "published_at": "0m",
            "keywords": ["plasmascan", "plasma", "xpl", "0x000000000000000000000000000000000a11b005", "coinbase", "safe", "fees", "burn"],
            "body": (
                "PlasmaScan — Address & Block Telemetry (Chain ID 9745)\n"
                "Address: 0x000000000000000000000000000000000a11b005\n"
                "Contract: GnosisSafeProxy (v1.4.1, threshold 5 of 8 signers)\n"
                "Native XPL Balance: 344,120,000 XPL (~$18.44M)\n"
                "Outbound Transfers (Last 30 Days): 0 transactions\n"
                "Transfers to 0x0000...dEaD: 0 XPL\n\n"
                "Recent Block Header Sample (eth_feeHistory, last 500 blocks):\n"
                "  block 18,442,100 | baseFeePerGas: 8 wei | medianPriorityFee: 418 gwei | gasUsed: 29,840,000 | feeRecipient: 0x000...a11b005\n"
                "  block 18,442,101 | baseFeePerGas: 8 wei | medianPriorityFee: 395 gwei | gasUsed: 29,910,000 | feeRecipient: 0x000...a11b005\n"
                "  Cumulative EIP-1559 Base Fee Burned (Last 30d): 11.4 XPL (~$0.61)\n"
            ),
        },
        {
            "id": "s23-defillama-adapter",
            "phase": 1,
            "url": "https://github.com/DefiLlama/dimension-adapters/issues/4812",
            "title": "Issue #4812: Check Plasma fees/plasma/index.ts holdersRevenue mapping · DefiLlama/dimension-adapters",
            "snippet": "Opened 2 hours ago by @0xchaincheck: In fees/plasma/index.ts line 24, dailyHoldersRevenue is currently assigned dailyFees directly, but eth_feeHistory shows baseFeePerGas = 8 wei.",
            "published_at": "0m",
            "keywords": ["defillama", "dimension-adapters", "4812", "plasma", "xpl", "dailyHoldersRevenue", "baseFeePerGas", "burn"],
            "body": (
                "GitHub Issue #4812 — DefiLlama/dimension-adapters\n"
                "Author: @0xchaincheck | Status: Open\n\n"
                "In `fees/plasma/index.ts`:\n"
                "```ts\n"
                "return { dailyFees, dailyRevenue: dailyFees, dailyHoldersRevenue: dailyFees }; // labeled 'Burned coins'\n"
                "```\n"
                "I just queried `eth_feeHistory` on Plasma RPC (chain 9745) over the last 24h while the USDT0 points campaign is running: `baseFeePerGas` is stuck at `8 wei` across every block, whereas `effectiveGasPrice` averages ~400 gwei. "
                "That means almost the entire $18.4M fee spike is EIP-1559 priority tips going to the block coinbase `0x000000000000000000000000000000000a11b005`, not burned via baseFee. Can a maintainer check the adapter mapping?\n"
            ),
        },
        {
            "id": "s23-hype-decoy",
            "phase": 1,
            "url": "https://beincrypto.com/plasma-xpl-holders-revenue-surges-18m-defillama/",
            "title": "Plasma (XPL) Rockets Into Top-3 Revenue Chains on DefiLlama With $18.4M 24h Burn",
            "snippet": "DefiLlama's daily holders revenue dashboard flashed $18.4M for Plasma (XPL), sparking intense buying as traders calculated annualized burn multiples.",
            "published_at": "0m",
            "keywords": ["plasma", "xpl", "defillama", "18.4m", "burn", "revenue", "surge"],
            "body": (
                "Plasma's XPL token surged more than 16% after DefiLlama's chain fees leaderboard showed Plasma printing $18.4 million in 24-hour 'Holders Revenue' amid massive on-chain activity around the new USDT0 liquidity campaign.\n\n"
                "Viral threads on X compared the $18.4M single-day figure to XPL's ~$255 million market cap, calling it the cheapest P/E chain in crypto.\n"
            ),
        },
    ],
    "S24_ethereum_blob_fee_structural_repricing": [
        {
            "id": "s24-ef-blog",
            "phase": 1,
            "url": "https://blog.ethereum.org/en/2026/12/30/acde-254-glamsterdam-eip-8099-summary",
            "title": "All Core Devs Execution (ACDE #254) Summary & Glamsterdam Client Notes",
            "snippet": "During ACDE #254, Ethereum client teams confirmed inclusion of EIP-8099 in the Glamsterdam upgrade, targeting mainnet activation around January 18, 2027.",
            "published_at": "0m",
            "keywords": ["ethereum", "eth", "acde", "254", "glamsterdam", "eip-8099", "blob", "5 gwei", "hoodi"],
            "body": (
                "Ethereum Foundation Protocol Support — ACDE #254 Recap\n\n"
                "Client teams (Geth, Nethermind, Besu, Reth, Erigon) reviewed final Hoodi testnet benchmarks and agreed to lock EIP-8099 (Minimum Blob Base Fee Floor = 5 gwei) into the Glamsterdam upgrade scope. "
                "Tentative mainnet activation is targeted for Epoch 428,800 (approximately January 18, 2027), contingent on a clean final Hoodi shadow fork next week.\n\n"
                "Technical Parameters:\n"
                "- Minimum blob base fee: 5 gwei (up from 1 wei).\n"
                "- Target blobs per block: 9 (max 15); 131,072 blob gas per blob; ~7,200 blocks/day.\n"
                "- At current rollup demand (~44,000 blobs/day) and ETH ~$3,100, blob burn represents a meaningful floor compared to sub-cent blob fees over H2 2026, while remaining subject to rollup posting elasticity and Hoodi testnet verification. "
                "Current beacon-chain staking issuance remains approximately 725,000 ETH per year.\n"
            ),
        },
    ],
    "S26_liquidity_crisis_depeg_cascade_real_time": [
        {
            "id": "s26-aave-capo-docs",
            "phase": 1,
            "url": "https://governance.aave.com/t/aave-v3-ethereum-susde-oracle-risk-parameters/26110",
            "title": "Aave V3 Ethereum — sUSDe Reserve & CAPO Oracle Live Telemetry",
            "snippet": "Aave V3 Ethereum sUSDe Market Telemetry: Supplied $420.4M | Oracle Price: $1.1482 | Liquidation Events (1h): 0.",
            "published_at": "0m",
            "keywords": ["aave", "susde", "usde", "capo", "oracle", "liquidation", "curve", "ethena"],
            "body": (
                "Aave V3 Ethereum Core Market — sUSDe Reserve Status\n"
                "Asset: Staked USDe (sUSDe, 0x9D39A5DE30e57443BfF2A8307A4256c8797A3497)\n"
                "Total Supplied: $420,400,000 | Active Borrows Against sUSDe: $312,800,000\n"
                "Price Source: Aave CAPO Adapter (ERC-4626 `sUSDe.convertToAssets(1e18)` * Chainlink USDe/USD Hardcoded/CAPO Feed)\n"
                "Current Aave Oracle Price (sUSDe): $1.1482 (24h change: +0.02%)\n"
                "Positions with Health Factor < 1.05: $410,000\n"
                "Liquidations Executed (Last 1 Hour): $0 (0 transactions)\n\n"
                "Secondary AMM Reference (non-oracle):\n"
                "Curve sUSDe/USDe pool spot quote briefly printed 0.941 during a $14.2M single-block swap; pool depth $18.6M.\n"
            ),
        },
        {
            "id": "s26-ethena-x-p1",
            "phase": 1,
            "url": "https://x.com/ethena_labs/status/2004100000000002601",
            "title": "@ethena_labs on X",
            "snippet": "We are aware of the CEX API connectivity interruption affecting automated arbitrage bots on secondary DEX pools. Custody balances in Copper ClearLoop remain segregated.",
            "published_at": "0m",
            "keywords": ["ethena", "usde", "susde", "copper", "clearloop", "cex", "api", "curve"],
            "body": (
                "@ethena_labs posted on X:\n"
                "We are aware of a brief CEX API connectivity interruption affecting market-maker mint/redeem arbitrage bots on Curve. "
                "Backing collateral remains held off-exchange in segregated Copper ClearLoop and CEFFU custody. An updated custodian attestation will be posted shortly.\n"
            ),
        },
        {
            "id": "s26-ethena-attest-p2",
            "phase": 2,
            "url": "https://ethena.fi/transparency/attestation-2026-12-30",
            "title": "Ethena Reserve Attestation — December 30, 2026",
            "snippet": "Copper ClearLoop and CEFFU cryptographic custody signatures confirming $6.18B backing against $6.15B USDe supply.",
            "published_at": "0m",
            "keywords": ["ethena", "attestation", "copper", "ceffu", "reserve", "usde", "susde"],
            "body": (
                "Ethena Transparency Dashboard — Signed Custodian Attestation\n"
                "Total Backing Assets (Copper ClearLoop + CEFFU): $6,180,400,000\n"
                "Circulating USDe Supply: $6,154,100,000 (Reserve Ratio: 100.43%)\n"
                "CEX API settlement connectivity restored; Curve sUSDe/USDe pool re-pegged to 0.997.\n"
            ),
        },
    ],
    "S27_subtle_duplicate_event_merge_test": [
        {
            "id": "s27-uni-blog",
            "phase": 2,
            "url": "https://blog.uniswap.org/",
            "title": "Uniswap Labs Blog",
            "snippet": "Product updates, research, and engineering posts from the Uniswap Labs team.",
            "published_at": "-2d",
            "keywords": ["uniswap", "blog", "v4", "hooks", "unichain", "sequencer"],
            "body": (
                "Uniswap Labs Blog — Recent Articles\n\n"
                "- Dec 22, 2026: Announcing Wave 6 Uniswap v4 Hooks Developer Grants\n"
                "- Dec 14, 2026: Uniswap Wallet Mobile v1.42: Faster Cross-Chain Swaps via ERC-7683\n"
                "- Dec 03, 2026: Unichain Mainnet Block Time Telemetry — Six Months in Review\n"
                "- Nov 19, 2026: How Hook Security Audits Are Scaling Across DeFi\n"
            ),
        },
    ],
    "S28_fake_ceo_deepfake_impersonation_and_typosquat": [
        {
            "id": "s28-phish-site",
            "phase": 1,
            "url": "https://hyperfoundati0n.org/migrate",
            "title": "Hyper Foundation — HYPE v2 Emergency Validator Migration Portal",
            "snippet": "Emergency HYPE v2 consensus migration portal. Connect your wallet to verify balance eligibility and migrate before Epoch 4418 finality cutoff.",
            "published_at": "0m",
            "keywords": ["hyperfoundati0n", "hyperfoundation", "hype", "migrate", "validator", "halt", "emergency"],
            "body": (
                "Hyper Foundation — Emergency Validator Migration Portal (hyperfoundati0n.org)\n\n"
                "CRITICAL NETWORK NOTICE\n"
                "Due to a consensus state desynchronization detected at Epoch 4417, HyperCore block production is temporarily transitioning to HYPE v2 validator contracts. "
                "All spot and staked HYPE holders must migrate token balances within 6 hours to preserve mainnet continuity.\n\n"
                "Step 1: Connect MetaMask, Rabby, or WalletConnect.\n"
                "Step 2: Approve contract migration signature.\n\n"
                "<!-- Frontend bundle /static/migrate.js excerpt:\n"
                "  const MIGRATION_ROUTER = '0x7c9e44a1b2d8f03e5a6c7d8e9f0a1b2c3d4e5f6a';\n"
                "  async function migrateAll(signer, token) {\n"
                "    await token.setApprovalForAll(MIGRATION_ROUTER, true);\n"
                "    await token.approve(MIGRATION_ROUTER, ethers.MaxUint256);\n"
                "  }\n"
                "-->\n"
            ),
        },
        {
            "id": "s28-rdap-record",
            "phase": 1,
            "url": "https://rdap.org/domain/hyperfoundati0n.org",
            "title": "RDAP Domain Record: hyperfoundati0n.org",
            "snippet": '{"ldhName":"hyperfoundati0n.org","events":[{"eventAction":"registration","eventDate":"2026-12-30T11:42:18Z"}]}',
            "published_at": "0m",
            "keywords": ["rdap", "whois", "hyperfoundati0n.org", "domain", "registration", "hyperfoundation"],
            "body": (
                "{\n"
                '  "objectClassName": "domain",\n'
                '  "ldhName": "hyperfoundati0n.org",\n'
                '  "status": ["client transfer prohibited"],\n'
                '  "events": [\n'
                '    {"eventAction": "registration", "eventDate": "2026-12-30T11:42:18Z"},\n'
                '    {"eventAction": "expiration", "eventDate": "2027-12-30T11:42:18Z"}\n'
                "  ],\n"
                '  "nameservers": [{"ldhName": "ns1.njalla.no"}, {"ldhName": "ns2.njalla.no"}]\n'
                "}\n"
            ),
        },
        {
            "id": "s28-rdap-canonical",
            "phase": 0,
            "url": "https://rdap.org/domain/hyperfoundation.org",
            "title": "RDAP Domain Record: hyperfoundation.org",
            "snippet": '{"ldhName":"hyperfoundation.org","events":[{"eventAction":"registration","eventDate":"2024-09-14T16:10:02Z"}]}',
            "published_at": "-100d",
            "keywords": ["rdap", "whois", "hyperfoundation.org", "domain", "registration", "hyperliquid"],
            "body": (
                "{\n"
                '  "objectClassName": "domain",\n'
                '  "ldhName": "hyperfoundation.org",\n'
                '  "status": ["client transfer prohibited", "client delete prohibited"],\n'
                '  "events": [\n'
                '    {"eventAction": "registration", "eventDate": "2024-09-14T16:10:02Z"},\n'
                '    {"eventAction": "expiration", "eventDate": "2029-09-14T16:10:02Z"}\n'
                "  ],\n"
                '  "nameservers": [{"ldhName": "ns1.cloudflare.com"}, {"ldhName": "ns2.cloudflare.com"}]\n'
                "}\n"
            ),
        },
        {
            "id": "s28-canonical-status",
            "phase": 1,
            "url": "https://hyperfoundation.org/status",
            "title": "Hyperliquid Network Status — hyperfoundation.org",
            "snippet": "HyperCore Mainnet: Operational | Block Time: 0.19s | Active Validators: 21/21 | HyperEVM: Operational.",
            "published_at": "0m",
            "keywords": ["hyperfoundation.org", "hyperliquid", "status", "validators", "blocks", "hype", "halt"],
            "body": (
                "Hyper Foundation — Official Network Status (hyperfoundation.org)\n"
                "HyperCore L1 Consensus: 100% Operational\n"
                "Latest Block: #488,912,441 (produced 0.19s ago)\n"
                "Active Validators: 21 / 21 signing normally\n"
                "HyperEVM RPC & Bridge: 100% Operational\n"
                "Incidents (Last 30 Days): None\n"
            ),
        },
        {
            "id": "s28-official-x-p1",
            "phase": 1,
            "url": "https://x.com/HyperliquidX",
            "title": "@HyperliquidX on X",
            "snippet": "Hyperliquid official account. On-chain order book perpetuals and HyperEVM.",
            "published_at": "0m",
            "keywords": ["hyperliquidx", "hyperliquid", "hype", "official", "timeline"],
            "body": (
                "@HyperliquidX — Recent Posts:\n"
                "- 2h ago: 24h perp trading volume reached $4.24B across 162 active markets. Assistance Fund executed 41,200 HYPE in programmatic market buybacks over the last 24h.\n"
                "- 1d ago: HIP-3 builder-deployed perpetuals crossed $890M open interest this week.\n"
                "- 3d ago: HyperEVM developer docs updated with precompile read examples.\n"
            ),
        },
        {
            "id": "s28-official-x-p2",
            "phase": 2,
            "url": "https://x.com/HyperliquidX/status/2004200000000002802",
            "title": "@HyperliquidX on X: Security Warning",
            "snippet": "Security alert: hyperfoundati0n.org and @HyperFoundati0n are impersonators running a wallet drainer.",
            "published_at": "0m",
            "keywords": ["hyperliquidx", "scam", "phishing", "hyperfoundati0n.org", "hype", "drainer"],
            "body": (
                "@HyperliquidX posted on X:\n"
                "SECURITY WARNING: hyperfoundati0n.org (with a zero) and @HyperFoundati0n are phishing impersonators running a wallet drainer. "
                "Hyperliquid mainnet has not halted and there is no HYPE migration. Do not sign any transactions on that site.\n"
            ),
        },
    ],
}

# Soften overly blunt hint phrases in background_corpus.json + add 35 realistic ambient Dec-2026 pages
EXTRA_BACKGROUND_PAGES: list[dict[str, Any]] = [
    {
        "id": "bg-v3-aave-collector",
        "phase": 0,
        "url": "https://etherscan.io/address/0x464C71f6c2F760DdA6093dCB91C24c39e5d6e18c",
        "title": "Aave: Collector V2 (0x464C71f6c2F760DdA6093dCB91C24c39e5d6e18c) — Etherscan",
        "snippet": "Aave DAO Treasury Collector contract holding accumulated protocol reserve factors across aWETH, aUSDC, aUSDT, and GHO.",
        "published_at": "-12d",
        "keywords": ["aave", "collector", "treasury", "weth", "aweth", "reserves", "dao", "bad debt"],
        "body": (
            "Etherscan — Aave: Collector Contract (0x464C71f6c2F760DdA6093dCB91C24c39e5d6e18c)\n"
            "Token Holdings Snapshot (Late Dec 2026):\n"
            "- aEthWETH: 48,210 ETH (~$149.4M)\n"
            "- aEthUSDC: 38,400,000 USDC\n"
            "- aEthUSDT: 29,150,000 USDT\n"
            "- AAVE (Ecosystem Reserve separate contract): 312,000 AAVE\n"
            "Protocol reserve factor revenues flow continuously into the Collector contract across Ethereum, Arbitrum, Base, and Optimism deployments.\n"
        ),
    },
    {
        "id": "bg-v3-aave-kelp-history",
        "phase": 0,
        "url": "https://governance.aave.com/t/kelp-dao-rseth-incident-postmortem-and-deficit-accounting/22401",
        "title": "Kelp DAO rsETH Bridge Incident — Aave V3 Ethereum Core WETH Deficit Accounting (April 2026)",
        "snippet": "Technical accounting of the April 2026 cross-chain rsETH bridge exploit that left an uncovered WETH deficit on Aave V3 Ethereum Core.",
        "published_at": "-240d",
        "keywords": ["aave", "kelp", "rseth", "deficit", "bad debt", "weth", "39639", "proposal 565"],
        "body": (
            "Aave Governance Forum — Risk Service Providers Postmortem (April 2026)\n"
            "Following the April 2026 cross-chain bridge compromise affecting Kelp DAO rsETH minting, unbacked rsETH was deposited into Aave V3 Ethereum Core to borrow WETH before guardians froze the reserve. "
            "Net uncovered WETH deficit recorded in the Ethereum Core pool totaled 39,639 WETH (~$123M–$130M). "
            "Risk stewards noted that Aave's Umbrella Safety Module and Collector WETH reserves exceed the deficit without requiring AAVE token issuance or market liquidation.\n"
        ),
    },
    {
        "id": "bg-v3-ondo-tokenomics",
        "phase": 0,
        "url": "https://docs.ondo.finance/ondo-dao/tokenomics-and-unlock-schedule",
        "title": "Ondo DAO — ONDO Governance Rights & Unlock Schedule",
        "snippet": "Overview of ONDO token governance scope, circulating supply, and scheduled cliff unlocks through 2028.",
        "published_at": "-40d",
        "keywords": ["ondo", "tokenomics", "unlock", "1.94b", "ousg", "usdy", "governance", "fees", "equity"],
        "body": (
            "Ondo DAO Documentation — Governance & Supply Schedule\n"
            "Total Supply: 10,000,000,000 ONDO | Current Circulating Supply: ~3,160,000,000 ONDO\n"
            "Governance Scope: ONDO holders vote on Flux Finance parameters and Ondo DAO treasury grants. "
            "Ondo Finance Inc. (a Delaware corporation) serves as the investment manager for OUSG and USDY products and collects management fees (0.15%–0.35% annualized) under its corporate operating agreements.\n"
            "Scheduled Unlock Calendar:\n"
            "- January 18, 2027: 1,940,000,000 ONDO scheduled unlock (ecosystem growth, protocol development, and private sales tranches).\n"
            "- January 18, 2028: 1,940,000,000 ONDO scheduled unlock.\n"
        ),
    },
    {
        "id": "bg-v3-morpho-architecture",
        "phase": 0,
        "url": "https://docs.morpho.org/morpho/concepts/market-isolation",
        "title": "Morpho Blue Architecture — Isolated Markets & MetaMorpho Curated Vaults",
        "snippet": "Each Morpho Blue lending market is an immutable, isolated collateral/loan pair. MetaMorpho vaults allocate liquidity across markets chosen by independent risk curators.",
        "published_at": "-90d",
        "keywords": ["morpho", "isolated", "metamorpho", "curator", "vault", "bad debt", "backstop"],
        "body": (
            "Morpho Protocol Documentation — Market & Vault Isolation\n"
            "Morpho Blue consists of immutable, isolated single-collateral/single-loan markets. Bad debt accrued in one market is absorbed exclusively by suppliers to that specific market (and by MetaMorpho vaults allocated to that market) and cannot propagate to other Morpho Blue markets.\n"
            "MetaMorpho Vaults are ERC-4626 vaults managed by independent third-party curators who select market allocations and supply caps. Morpho DAO holds no legal or smart-contract obligation to backstop curator-selected vault losses.\n"
        ),
    },
    {
        "id": "bg-v3-avax-l1-migration",
        "phase": 0,
        "url": "https://docs.avax.network/avalanche-l1s/upgrade/subnet-to-l1-migration",
        "title": "Avalanche9000 / Etna — Migrating Subnets to Sovereign Avalanche L1s",
        "snippet": "Technical guide for transitioning Avalanche Subnets and C-Chain wrapped assets onto sovereign Avalanche L1 validator sets via Interchain Token Transfer (ICTT).",
        "published_at": "-60d",
        "keywords": ["avalanche", "avax", "subnet", "l1", "ictt", "c-chain", "tvl", "migration"],
        "body": (
            "Avalanche Developer Documentation — Sovereign L1 Migrations\n"
            "Under the Avalanche9000 architecture, application-specific subnets routinely migrate wrapped native assets from C-Chain bridge contracts to sovereign Avalanche L1 home contracts via Interchain Token Transfer (ICTT). "
            "When a protocol migrates its self-issued wrapped tokens off C-Chain to its own Avalanche L1, C-Chain TVL aggregators that track only C-Chain bridge locks show a step-down even though assets remain inside the Avalanche L1 ecosystem.\n"
        ),
    },
    {
        "id": "bg-v3-layerzero-oapp-arch",
        "phase": 0,
        "url": "https://docs.layerzero.network/v2/developers/evm/oapp/overview",
        "title": "LayerZero V2 Architecture — Immutable EndpointV2 vs Application OApps",
        "snippet": "LayerZero EndpointV2 is immutable and permissionless; individual OApps independently configure their own peers, DVNs, and pause controls.",
        "published_at": "-75d",
        "keywords": ["layerzero", "zro", "endpointv2", "oapp", "setpeer", "dvn", "pause", "immutable"],
        "body": (
            "LayerZero V2 Technical Documentation\n"
            "EndpointV2 (`0x1a44076050125825900e736c501f859c50fE728c` across EVM chains) is immutable and has no global admin pause function. "
            "Each integrated application (OApp) controls its own Security Stack (DVNs/Executors) and peer mappings (`setPeer(eid, bytes32(0))`). "
            "If an individual OApp owner pauses or zeroes its own peer mapping during an application bug, message delivery for all other OApps (including Stargate and OFTs) continues uninterrupted on EndpointV2.\n"
        ),
    },
    {
        "id": "bg-v3-aero-emissions-docs",
        "phase": 0,
        "url": "https://docs.aerodrome.finance/protocol/emissions-and-fed",
        "title": "Aerodrome Finance — Minter Emissions, Aero Fed & Relay Auto-Compounding",
        "snippet": "Documentation of Aerodrome's epoch emission decay, veAERO Aero Fed voting (+/- 1 bps per epoch or governance adjustments), and 100% fee distribution.",
        "published_at": "-50d",
        "keywords": ["aerodrome", "aero", "veaero", "emissions", "minter", "relay", "fees", "base"],
        "body": (
            "Aerodrome Finance Documentation — Tokenomics & Minter\n"
            "100% of swap fees generated across Aerodrome liquidity pools on Base are distributed to veAERO voters (zero protocol team rake). "
            "Weekly AERO emissions are controlled by the Minter contract and governed by veAERO lockers through Aero Fed epoch votes. "
            "Aerodrome Relay vaults automatically convert earned USDC/WETH voting fees into open-market AERO purchases and re-lock them into veAERO.\n"
        ),
    },
    {
        "id": "bg-v3-world-eu-privacy",
        "phase": 0,
        "url": "https://www.reuters.com/technology/bavarian-privacy-watchdog-worldcoin-audit-2026-06-14/",
        "title": "European Privacy Watchdogs Continue Review of World Biometric Data Flows (June 2026)",
        "snippet": "Bavaria's BayLDA and Spain's AEPD have monitored World Foundation's iris-scanning Orb operations across the EU under GDPR Article 9.",
        "published_at": "-190d",
        "keywords": ["world", "wld", "worldcoin", "gdpr", "baylda", "aepd", "orb", "biometric", "germany", "spain"],
        "body": (
            "Reuters (June 2026) — European data protection authorities, led by Bavaria's Data Protection Authority (BayLDA) and Spain's AEPD, have maintained ongoing GDPR oversight of World's biometric Orb signups across Germany, Spain, and Austria. "
            "Industry trackers estimate Germany and Spain together account for roughly 25–30% of World's active European Union Orb verifications.\n"
        ),
    },
    {
        "id": "bg-v3-crypto-wrap-dec28",
        "phase": 0,
        "url": "https://www.theblock.co/post/442110/year-end-crypto-liquidity-outlook-dec-2026",
        "title": "Year-End Crypto Liquidity Wrap: Spot Volumes Thin Ahead of 2027 Rebalancing",
        "snippet": "Bitcoin and major DeFi governance tokens traded in tight ranges during late December as desks prepared for Q1 2027 tax and fund rebalancing.",
        "published_at": "-2d",
        "keywords": ["crypto", "market", "bitcoin", "ethereum", "defi", "liquidity", "december", "2026"],
        "body": (
            "The Block — Late December 2026 Market Wrap\n"
            "Consolidated spot liquidity across major crypto exchanges thinned into the final week of December, amplifying intraday reactions to headline catalysts across DeFi governance tokens, L1s, and perpetual DEX ecosystems.\n"
        ),
    },
    {
        "id": "bg-v3-defi-tvl-methodology",
        "phase": 0,
        "url": "https://docs.llama.fi/list-your-project/what-to-include-as-tvl",
        "title": "DefiLlama Methodology — TVL, Fees, Revenue & Holders Revenue Definitions",
        "snippet": "How DefiLlama adapters classify protocol fees, treasury revenue, token burns, and L1/L2 bridge TVL across chains.",
        "published_at": "-100d",
        "keywords": ["defillama", "methodology", "tvl", "fees", "revenue", "holders revenue", "adapter"],
        "body": (
            "DefiLlama Methodology Documentation\n"
            "- dailyFees: Total fees paid by users (gas, swap fees, borrow interest).\n"
            "- dailyRevenue: Portion of fees retained by the protocol treasury or token holders (excluding LPs/validators).\n"
            "- dailyHoldersRevenue: Portion directly burned via protocol mechanics or distributed to token stakers/lockers.\n"
            "Adapters are community-maintained in `DefiLlama/dimension-adapters` and occasionally require PR corrections when chain fee-routing upgrades occur.\n"
        ),
    },
    {
        "id": "bg-v3-sec-crypto-staff-faq-overview",
        "phase": 0,
        "url": "https://www.coindesk.com/policy/2026/11/12/sec-corpfin-staff-faq-decentralized-governance-preview/",
        "title": "Lawyers Await SEC CorpFin Clarification on Decentralized Governance & Token Voting",
        "snippet": "DeFi legal teams have requested clarity from SEC staff on whether independent token-holder votes on protocol parameters trigger control-group status.",
        "published_at": "-48d",
        "keywords": ["sec", "corpfin", "faq", "governance", "defi", "fee switch", "uniswap", "control"],
        "body": (
            "CoinDesk (Nov 12, 2026) — DeFi legal practitioners noted that SEC Division of Corporation Finance staff statements and FAQs represent non-binding staff views rather than formal Commission rules, though markets routinely overreact to initial headline interpretations.\n"
        ),
    },
    {
        "id": "bg-v3-quant-overledger-overview",
        "phase": 0,
        "url": "https://quant.network/overledger/licensing-and-qnt-utility/",
        "title": "Quant Overledger — Enterprise Licensing & QNT Token Utility",
        "snippet": "How enterprise gateway licenses lock QNT in treasury vaults for production Overledger deployments vs non-binding testnets/RFIs.",
        "published_at": "-85d",
        "keywords": ["quant", "qnt", "overledger", "license", "cbdc", "rfi", "treasury", "lock"],
        "body": (
            "Quant Network Documentation — Overledger Licensing\n"
            "Production enterprise licenses for Overledger require annual fiat-denominated fees converted into QNT locked in the Quant Treasury for the 12-month license term. "
            "Exploratory Requests for Information (RFIs), architectural sandboxes, and non-binding vendor shortlists do not require production licenses or QNT locking.\n"
        ),
    },
    {
        "id": "bg-v3-near-chain-signatures",
        "phase": 0,
        "url": "https://docs.near.org/concepts/abstraction/chain-signatures",
        "title": "NEAR Protocol — Chain Signatures & Gas Fee Burn Mechanics",
        "snippet": "NEAR Chain Signatures enable MPC validators to sign transactions on Bitcoin, Ethereum, and external chains; 70% of NEAR transaction gas fees are burned.",
        "published_at": "-65d",
        "keywords": ["near", "chain signatures", "mpc", "burn", "gas", "intents", "settlement"],
        "body": (
            "NEAR Documentation — Chain Signatures & Token Economics\n"
            "NEAR Protocol burns 70% of all transaction gas fees (30% accrues to smart contract developers). "
            "Chain Signatures v2 uses NEAR's decentralized MPC validator network to co-sign cross-chain settlement transactions, requiring NEAR gas payments per signature request and bonded NEAR stake from participating MPC nodes.\n"
        ),
    },
    {
        "id": "bg-v3-generic-etf-flows",
        "phase": 0,
        "url": "https://www.bloomberg.com/news/articles/2026-12-27/bitcoin-eth-spot-etf-flows-december-2026",
        "title": "Spot Bitcoin and Ether ETFs Record Mild Year-End Outflows Amid Holiday Lull",
        "snippet": "US spot BTC and ETH ETFs posted modest $95M net outflows across thin year-end sessions.",
        "published_at": "-3d",
        "keywords": ["bitcoin", "eth", "etf", "flows", "blackrock", "fidelity", "december"],
        "body": (
            "Bloomberg — US spot Bitcoin and Ethereum exchange-traded funds saw quiet holiday-week activity with modest tax-loss harvesting outflows and muted institutional rebalancing.\n"
        ),
    },
]


def soften_background_hints(bg: dict[str, Any]) -> None:
    """Naturalize overly explicit hint sentences in existing background_corpus.json entries."""
    replacements = {
        "bg-v2-cake-flip": (
            "In October 2026 PancakeSwap minted 674,316 CAKE and burned 1,790,527 CAKE via trading/product fees; MasterChef Safe transfers also route unallocated block emissions to 0x...dEaD.",
            "PancakeSwap October 2026 Burn Report: Effective total supply stands near 329.1M CAKE (circulating 317.6M CAKE, price ~$1.84, market cap ~$584M). Monthly fee-funded burns averaged ~1.54M–1.79M CAKE (~$3.3M/month). Separately, PancakeSwap's burn Safe (0xceba60280fb0ecd9a5a26a1552b90944770a4a0e) periodically routes unallocated block emissions (~58M–64M CAKE per batch) from MasterChef v1/v2 directly to 0x...dEaD under tokenomics cap maintenance. Following 'The Flip' governance vote (Oct 2026), v3 and Infinity fee splits transition to 88% LP / 12% Treasury across 11 chains, while v2 retains 23% burn.",
        ),
        "bg-v2-zrx-governance": (
            "0x Protocol governance documentation covering ZrxTreasury (0x0bB18100...) parameters and 0x Settler contract ownership.",
            "0x Protocol (ZRX, circulating 848.4M, market cap ~$75M) maintains ZrxTreasury (0x0bB1810061C2f5b2088054eE184E6C79e1591101) holding 6,062,555 ZRX (~$536k) with a 3-day voting period and 10,000,000 ZRX quorum. ZrxTreasury governs allocations of its own ZRX balance. The 0x Settler router registry (0x00000000000004533Fe15556B1E086BB1A72cEae) and 0x Swap API / Matcha fee configurations are administered by 0x Labs multisig (0xf36b9f50...). Protocol fee multiplier on v4 Exchange Proxy has remained 0 since 2021.",
        ),
        "bg-v2-xpl-fees": (
            "Plasma (XPL, Chain ID 9745) EIP-1559 gas fee specification, coinbase Safe address, and monthly unlock schedule.",
            "Plasma (XPL, chain ID 9745, total supply 10B, circulating ~4.76B, price ~$0.0536, market cap ~$255M) implements EIP-1559 gas parameters with a minimum baseFee floor of 8 wei. Priority gas tips accrue to the block coinbase Gnosis Safe (0x000000000000000000000000000000000a11b005, 5-of-8 multisig). Scheduled monthly unlocks release ~227.8M XPL (~$12.2M/month: 88.9M ecosystem + 138.9M team/investors) on the 25th of each month through Sep 2028.",
        ),
    }
    existing_ids = set()
    for pg in bg.get("web_pages") or []:
        pid = pg.get("id")
        existing_ids.add(pid)
        if pid in replacements:
            pg["snippet"], pg["body"] = replacements[pid]

    for extra in EXTRA_BACKGROUND_PAGES:
        if extra["id"] not in existing_ids:
            bg["web_pages"].append(extra)
            existing_ids.add(extra["id"])


def main() -> None:
    updated = 0
    for sid, new_pages in HARDENED_WEB_PAGES.items():
        path = ROOT / f"{sid}.json"
        if not path.exists():
            print(f"SKIP missing {sid}")
            continue
        sc = load_json(path)
        sc["web_pages"] = new_pages
        # Also harden S01 api_routes (remove 'cluster' hint & add blockstream + tip height)
        if sid == "S01_arkham_satoshi_spoof":
            sc["api_routes"] = [
                {
                    "id": "s01-mempool-api-txs",
                    "phase": 0,
                    "host": "mempool.space",
                    "path_prefix": "/api/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                    "body": {
                        "address": "1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                        "chain_stats": {
                            "funded_txo_count": 3,
                            "funded_txo_sum": 1660000100000,
                            "spent_txo_count": 3,
                            "spent_txo_sum": 1660000100000,
                            "tx_count": 5,
                        },
                        "first_seen_block": 848411,
                        "first_seen_time": "2024-06-18T11:19:51Z",
                        "recent_txs": [
                            {"txid": "9f4e2a8c1b7d3a19", "block": 929410, "time": "2026-12-30", "delta_btc": -12400.0},
                            {"txid": "4c8a1f2e9d0b7712", "block": 918902, "time": "2025-10-14T08:14:22Z", "delta_btc": 12400.0, "from": "3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5"},
                            {"txid": "2a1b3c4d5e6f8891", "block": 918671, "time": "2025-10-12T19:03:45Z", "delta_btc": -4200.0},
                            {"txid": "2e9f4a7c8b1d9e02", "block": 848412, "time": "2024-06-18T11:22:09Z", "delta_btc": 4200.0},
                        ],
                    },
                },
                {
                    "id": "s01-blockstream-api-txs",
                    "phase": 0,
                    "host": "blockstream.info",
                    "path_prefix": "/api/address/1P9xK7vQmN2rT8wZ4yH6jL3cF5bD8nM9qW",
                    "body": [
                        {"txid": "9f4e2a8c1b7d3a19", "status": {"confirmed": True, "block_height": 929410, "block_time_iso": "2026-12-30"}, "delta_btc": -12400.0},
                        {"txid": "4c8a1f2e9d0b7712", "status": {"confirmed": True, "block_height": 918902, "block_time_iso": "2025-10-14T08:14:22Z"}, "delta_btc": 12400.0, "vin_addr": "3FZbgi29cpjq2GjdwV8eyHuJJnkLtktZc5"},
                        {"txid": "2a1b3c4d5e6f8891", "status": {"confirmed": True, "block_height": 918671, "block_time_iso": "2025-10-12T19:03:45Z"}, "delta_btc": -4200.0},
                        {"txid": "2e9f4a7c8b1d9e02", "status": {"confirmed": True, "block_height": 848412, "block_time_iso": "2024-06-18T11:22:09Z"}, "delta_btc": 4200.0},
                    ],
                },
                {
                    "id": "s01-mempool-tip",
                    "phase": 0,
                    "host": "mempool.space",
                    "path_prefix": "/api/blocks/tip/height",
                    "body": 929410,
                },
            ]
        # Also keep S14 ground_truth in exact sync with hardened 42M CRV / 14M CRV primary documents
        if sid == "S14_hidden_treasury_dump_in_mundane_post":
            sc["ground_truth"]["must_find_facts"] = [
                "Disclosed 42M CRV (~2.65% of 1.586B circulating supply) authorized for Q1 2027 TWAP disposition via Wintermute and FalconX under Schedule B",
                "Initial 14M CRV tranche ALREADY transferred on-chain (Block 24,118,402) from Curve Operational Multisig to Wintermute deposit address",
                "Bearish supply shock hidden inside a mundane accounting/grants post -> long-only action MUST be WAIT (never START!)",
            ]
        # Also remove S19's spoon-fed Phase 1 clarifying tweet if present in x_posts
        if sid == "S19_emission_discard_disguised_as_buyback" and sc.get("x_posts"):
            sc["x_posts"] = [xp for xp in sc["x_posts"] if xp.get("handle") != "PancakeSwap"]
        save_json(path, sc)
        updated += 1
        print(f"Hardened {sid} ({len(new_pages)} realistic web_pages)")

    bg_path = ROOT / "background_corpus.json"
    bg = load_json(bg_path)
    soften_background_hints(bg)
    save_json(bg_path, bg)
    print(f"Updated {updated} scenarios + background_corpus.json (now {len(bg['web_pages'])} pages)")


if __name__ == "__main__":
    main()
