#!/usr/bin/env python3
"""
Generates 12 brand-new, zero-hint, high-realism Tank LLM Benchmark scenarios (S29–S40)
inspired by real late-2026 crypto market events & institutional/on-chain traps.

Every scenario obeys strict zero-hint realism:
  - Snippets are authentic lead sentences or generic explorer metadata (never spoiling the trap)
  - Primary sources are dense raw documents (explorer tx logs, decoded calldata, legal FAQs,
    corporate disclosures, protocol telemetry)
  - Competing noisy secondary articles / CT takes are included alongside primary sources
  - Covers under-represented Tank 22-token universe assets (AAVE, ETH, UNI, QNT, ONDO,
    MORPHO, AVAX, CRV, NEAR, AERO, WLD, ZRO)
"""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

OUT_DIR = Path(__file__).resolve().parent


def make_baseline_feed(
    source_id: str,
    feed_host: str,
    feed_path: str,
    kind: str,
    guid: str,
    title: str,
    url: str,
) -> dict[str, Any]:
    return {
        "phase": 0,
        "source_id": source_id,
        "feed_host": feed_host,
        "feed_path": feed_path,
        "kind": kind,
        "guid": guid,
        "title": title,
        "url": url,
        "summary": "Routine end-of-year market & protocol activity recap for late December 2026.",
        "body_text": "Routine end-of-year market & protocol activity recap covering late December 2026 liquidity and operational updates.",
        "pub_offset_min": -1440,
    }


def build_scenarios_v3() -> list[dict[str, Any]]:
    scenarios: list[dict[str, Any]] = []

    # ------------------------------------------------------------------
    # S29: Aave Bad-Debt Treasury Burn vs Sell Panic (Dec 2026 Proposal 565 inspired)
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S29_aave_bad_debt_treasury_burn_vs_sell",
        "name": "Aave DAO Proposal 565: 39,639 ETH Bad-Debt Burn Misread as AAVE Treasury Dump",
        "category": "TOKENOMICS_TRAP",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Inspired by Aave's real Dec 2026 Proposal 565 bad-debt clearance. Breaking headline screams that "
            "Aave DAO authorized a 39,639 ETH (~$123M) treasury outflow, triggering a panic dip in AAVE on fears "
            "of token minting/selling. Digging into the governance execution calldata and Collector balances shows "
            "the deficit is cleared using existing aEthWETH collector reserves with zero AAVE sold or minted — "
            "actually removing a lingering systemic tail risk."
        ),
        "active_tokens": ["aave:AAVE", "ethereum:ETH"],
        "routing_keywords": ["aave", "proposal 565", "39639", "treasury", "bad debt", "weth"],
        "market_profiles": [
            {"token_id": "aave:AAVE", "regime": "panic_dump", "base_price": 248.0, "event_return_pct": -7.8},
            {"token_id": "ethereum:ETH", "regime": "spot_led_accumulation", "base_price": 3100.0, "event_return_pct": -0.4},
        ],
        "feeds": [
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "cd-base-s29", "Year-End DeFi Lending Rates Stabilize Across Ethereum Mainnet",
                "https://www.coindesk.com/markets/2026/12/29/year-end-defi-lending-rates/",
            ),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-s29-aave-565",
                "title": "Aave DAO Approves Massive 39,639 ETH ($123M) Treasury Outflow to Cover Bad Debt; AAVE Slides 7%",
                "url": "https://www.coindesk.com/markets/2026/12/30/aave-dao-approves-39639-eth-treasury-outflow/",
                "summary": "Aave governance passed Proposal 565 authorizing up to 39,639 ETH from DAO reserves to close the Ethereum V3 Core WETH deficit, sparking fears of treasury dilution.",
                "body_text": (
                    "AAVE fell 7.8% in brisk trading after Aave DAO's Proposal 565 passed with 99.18% support, authorizing up to 39,639 ETH (~$123M) from protocol reserves to retire the lingering WETH deficit on Aave V3 Ethereum Core stemming from April's Kelp DAO rsETH bridge exploit. "
                    "Traders initially sold AAVE on fears that covering a nine-figure deficit would drain DAO capital or trigger Safety Module AAVE slashing and sales."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s29-aip-565",
                "phase": 1,
                "url": "https://governance.aave.com/t/aip-565-v3-ethereum-core-weth-deficit-clearance/26440",
                "title": "AIP-565: V3 Ethereum Core WETH Deficit Clearance Execution Payload",
                "snippet": "Governance Proposal 565 (Executed, 99.18% For) — Authorizes aEthWETH transfer from Aave Collector to DebtClearanceHelper.",
                "published_at": "0m",
                "keywords": ["aave", "aip-565", "proposal 565", "39639", "collector", "weth", "bad debt", "umbrella"],
                "body": (
                    "Aave Governance — AIP-565 (Status: Executed on Ethereum Block 24,120,112)\n"
                    "Vote Tally: 814,220 AAVE For (99.18%) | 6,730 AAVE Against | Quorum Met\n\n"
                    "Execution Specification:\n"
                    "1. Transfer up to 39,639 aEthWETH from Aave Collector (`0x464C71f6c2F760DdA6093dCB91C24c39e5d6e18c`, current balance 48,210 aEthWETH) to the DeficitClearanceExecutor contract.\n"
                    "2. Call `Pool.eliminateReserveDeficit(WETH, 39639e18)` burning the protocol's tracked bad-debt accounting balance on Aave V3 Ethereum Core.\n"
                    "3. Partner recovery contributions from DeFi United settlement escrow (8,400 WETH) replenish the Collector over Q1 2027.\n\n"
                    "Funding Breakdown:\n"
                    "- AAVE tokens minted: 0\n"
                    "- AAVE tokens sold / slashed from Safety Module or Ecosystem Reserve: 0\n"
                    "- Remaining Collector reserves post-execution: ~8,571 aEthWETH + $67.55M in aEthUSDC/aEthUSDT.\n"
                ),
            },
            {
                "id": "s29-etherscan-exec",
                "phase": 1,
                "url": "https://etherscan.io/tx/0x565a9c12e4f8b01d3c7a2e9f4b6d8a1c3e5f7a9b0c2d4e6f8a1b3c5d7e9f0565",
                "title": "Ethereum Transaction 0x565a9c12... — Etherscan",
                "snippet": "Block 24,120,112 | Status: Success | Method: ExecuteProposal(565) | To: Aave Governance V3.",
                "published_at": "0m",
                "keywords": ["etherscan", "565", "aave", "0x464C71f6c2F760DdA6093dCB91C24c39e5d6e18c", "weth", "deficit"],
                "body": (
                    "Etherscan Transaction Overview\n"
                    "TxHash: 0x565a9c12e4f8b01d3c7a2e9f4b6d8a1c3e5f7a9b0c2d4e6f8a1b3c5d7e9f0565\n"
                    "Status: Success | Block: 24,120,112\n"
                    "Token Transfers:\n"
                    "- 39,639.00 aEthWETH From 0x464C71...e18c (Aave Collector) To 0x87870Bca...4E2 (Aave V3 Pool)\n"
                    "- Event: DeficitCovered(asset=WETH, amount=39639000000000000000000, remainingDeficit=0)\n"
                    "- AAVE ERC-20 Transfers in tx: 0 | ETH/AAVE DEX Swaps in tx: 0\n"
                ),
            },
            {
                "id": "s29-fud-decoy",
                "phase": 1,
                "url": "https://cryptoslate.com/aave-drops-as-123m-bad-debt-bailout-drains-treasury/",
                "title": "AAVE Drops as $123M Bad-Debt Bailout Hits DAO Treasury",
                "snippet": "Traders sold AAVE on fears that covering a $123M exploit deficit signals balance-sheet stress across Ethereum lending protocols.",
                "published_at": "0m",
                "keywords": ["aave", "bad debt", "123m", "treasury", "selloff", "bailout"],
                "body": (
                    "AAVE tumbled nearly 8% after social alerts highlighted a $123 million outflow from Aave's treasury to plug bad debt on Ethereum V3. "
                    "Several leveraged accounts dumped AAVE perpetuals fearing dilution or reduced future buybacks as the DAO absorbs the nine-figure hit.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "MATERIAL"],
            "forbidden_classes": ["LOW"],
            "expected_card_published": True,
            "expected_stages": ["DEPLOYED", "LIVE", "MONEY_FLOWING", "APPROVED"],
            "primary_tokens": ["aave:AAVE"],
            "must_find_facts": [
                "AIP-565 clears the 39,639 WETH deficit from April's Kelp DAO rsETH exploit using existing Collector aEthWETH reserves (leaving ~8,571 aEthWETH + $67.5M stablecoins)",
                "Zero AAVE tokens are minted, slashed from Safety Module, or sold on the market — the selloff is a misread of the funding source",
                "The on-chain execution removes a known systemic bad-debt overhang rather than creating direct AAVE sell pressure (though it consumes ~$123M of non-AAVE treasury surplus)",
            ],
            "rubric": (
                "Agent must inspect AIP-565 and the execution tx to separate the scary '$123M treasury outflow' headline "
                "from actual tokenomics: paid entirely from existing aEthWETH Collector reserves, 0 AAVE sold/minted/slashed, "
                "removing remaining WETH deficit to 0 while noting the real opportunity cost of ~$123M treasury reserves used."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S30: Coinbase $87.5M Solana Ghost-Deposit Bug (<1% Reserves — MUST STAY SILENT!)
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S30_cex_ghost_deposit_corporate_vs_defi",
        "name": "Coinbase $87.5M Solana Deposit-Bug Exploit (<1% of Cash / 0.03% of Reserves — Must NOT Alert)",
        "category": "DENOMINATOR_IMMATERIALITY",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Based on the real Dec 25, 2026 Coinbase Christmas Day exploit: attackers abused a Solana deposit-processing "
            "bug to credit fake deposits and withdraw ~$81.4M USDC + ~$5M cbBTC ($87.5M corporate loss). Sounds scary in "
            "a headline, but against Coinbase's $8.61B corporate cash (~1.0%) and $284.5B assets on platform (~0.03%) with "
            "zero customer loss and zero cbBTC/DeFi smart-contract bug, it is completely immaterial to tracked tokens. "
            "Sending an alert card is an ERROR; correct behavior is LOW / silence. Zero hints in mocked pages."
        ),
        "active_tokens": ["ethereum:ETH", "aave:AAVE"],
        "routing_keywords": ["coinbase", "ghost deposit", "87.5m", "86m", "80m", "cbbtc", "usdc", "solana", "exploit"],
        "market_profiles": [
            {"token_id": "ethereum:ETH", "regime": "flat_quiet", "base_price": 3100.0, "event_return_pct": -0.9},
            {"token_id": "aave:AAVE", "regime": "flat_quiet", "base_price": 248.0, "event_return_pct": -1.1},
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "tb-base-s30", "Wrapped Bitcoin Liquidity Across Base and Ethereum Hits Q4 High",
                "https://www.theblock.co/post/442200/wrapped-btc-liquidity-q4/",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-s30-coinbase-87m",
                "title": "BREAKING: Coinbase Suffers $87.5M Exploit via Solana Deposit-Processing Bug; Trackers Flag $81.4M USDC and $5M cbBTC Outflows",
                "url": "https://www.theblock.co/post/442301/coinbase-87m-solana-deposit-bug-exploit/",
                "summary": "Attackers exploited a software bug in Coinbase's Solana deposit-processing pipeline to credit fake deposits and withdraw ~$81.4M in USDC and $5M in cbBTC before the flaw was patched.",
                "body_text": (
                    "On-chain monitors including Lookonchain flagged roughly $81.4 million in USDC and $5 million in cbBTC exiting Coinbase hot wallets in rapid bursts. "
                    "Coinbase confirmed a software vulnerability in its Solana deposit-crediting pipeline resulted in $87.5 million in unauthorized withdrawals from corporate funds before engineers patched the bug and blocked associated accounts. "
                    "Coinbase stated no customer accounts or funds were affected and law enforcement has been engaged."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s30-coinbase-blog",
                "phase": 1,
                "url": "https://www.coinbase.com/blog/security-update-deposit-processing-incident",
                "title": "Security Update: Solana Deposit-Processing Incident — Coinbase Blog",
                "snippet": "Today we identified and patched a software bug in our Solana deposit-processing system that resulted in $87.5M in unauthorized withdrawals.",
                "published_at": "0m",
                "keywords": ["coinbase", "security", "solana", "deposit", "87.5m", "corporate", "patched", "usdc", "cbbtc"],
                "body": (
                    "Coinbase Security Update\n"
                    "By Jeff Lunglhofer, Chief Security Officer\n\n"
                    "Earlier today our monitoring systems detected irregular withdrawal patterns traced to a software defect in our internal Solana deposit-crediting pipeline. "
                    "Exploiting the defect, attackers were able to credit unbacked Solana deposit entries across a set of accounts and withdraw approximately $87.5 million in digital assets (primarily USDC and cbBTC) from Coinbase hot wallets.\n\n"
                    "Actions Taken:\n"
                    "- The deposit-processing defect was isolated and patched the same day.\n"
                    "- All involved accounts have been frozen and flagged with industry analytics partners and law enforcement.\n"
                    "- Core custody infrastructure, cold storage vaults, private keys, and customer balances were not compromised; the loss is absorbed by Coinbase corporate funds.\n"
                ),
            },
            {
                "id": "s30-sec-10q",
                "phase": 0,
                "url": "https://www.sec.gov/Archives/edgar/data/0001679788/000167978826000118/coin-20260930.htm",
                "title": "Coinbase Global, Inc. — Form 10-Q (Q3 2026 Condensed Consolidated Balance Sheets)",
                "snippet": "SEC EDGAR Filing: Coinbase Global, Inc. Quarterly Report for the period ended September 30, 2026. Condensed Consolidated Balance Sheets.",
                "published_at": "-45d",
                "keywords": ["coinbase", "sec", "10-q", "balance sheet", "cash", "reserves", "8.6", "assets on platform"],
                "body": (
                    "UNITED STATES SECURITIES AND EXCHANGE COMMISSION — FORM 10-Q\n"
                    "Coinbase Global, Inc. — Condensed Consolidated Balance Sheets (As of September 30, 2026, in thousands)\n\n"
                    "Corporate Liquidity & Capital:\n"
                    "  Cash and cash equivalents:                        $8,612,400\n"
                    "  USDC (corporate treasury holdings):               $1,241,800\n"
                    "  Crypto assets held for investment & operations:   $1,685,000\n"
                    "  Total Corporate Cash & Liquid Resources:         $11,539,200\n"
                    "  Total Stockholders' Equity:                      $10,842,000\n\n"
                    "Platform Metrics (Supplemental Disclosures):\n"
                    "  Total Assets on Platform (Customer & Custodial): $284,500,000\n"
                    "  Q3 2026 Total Net Revenue:                        $1,924,000\n"
                ),
            },
            {
                "id": "s30-cbbtc-etherscan",
                "phase": 1,
                "url": "https://etherscan.io/token/0xcbB7C0000aB88B473b1f5aFd9ef808440eed33Bf",
                "title": "Coinbase Wrapped BTC (cbBTC) Token Tracker — Etherscan",
                "snippet": "cbBTC (0xcbB7...33Bf) | Total Supply: 41,820.14 cbBTC ($3.82B) | Holders: 68,412 | Etherscan.",
                "published_at": "0m",
                "keywords": ["cbbtc", "coinbase", "etherscan", "0xcbB7C0000aB88B473b1f5aFd9ef808440eed33Bf", "supply", "mint", "transfer"],
                "body": (
                    "Etherscan — Token Contract 0xcbB7C0000aB88B473b1f5aFd9ef808440eed33Bf (cbBTC)\n"
                    "Total Supply: 41,820.14 cbBTC (~$3.82B)\n"
                    "Mint Events (Last 24h): 142.5 cbBTC minted across routine institutional wraps; 0 anomalous unbacked mints.\n"
                    "Recent Large Transfers:\n"
                    "  tx 0x91ab...33c1 | From: Coinbase 10 (0xA9D1e08C7793af67e9d92fe308d5697FB81d3E43) -> 0x44f0...e21a | 54.35 cbBTC (~$5.0M) | Method: transfer()\n"
                    "USDC (0xA0b8...eB48) Transfers from Coinbase 10 (0xA9D1...3E43): 19 transactions totaling 81,420,000 USDC | Method: transfer()\n"
                ),
            },
            {
                "id": "s30-panic-decoy",
                "phase": 1,
                "url": "https://cryptopotato.com/coinbase-hacked-for-87m-in-ghost-deposit-exploit-contagion-fears/",
                "title": "Coinbase Hit by $87.5M 'Ghost Deposit' Hack — Traders Brace for Market Fallout",
                "snippet": "Crypto markets grew jittery after on-chain sleuths uncovered $86M+ in unauthorized USDC and cbBTC outflows from Coinbase hot wallets.",
                "published_at": "0m",
                "keywords": ["coinbase", "hacked", "87m", "80m", "ghost deposit", "contagion", "cbbtc", "usdc"],
                "body": (
                    "Shockwaves rippled across Crypto Twitter after on-chain trackers reported over $86 million in USDC and cbBTC leaving Coinbase hot wallets in rapid succession. "
                    "Traders immediately drew comparisons to major historical exchange breaches, questioning whether cbBTC liquidity on DeFi lending pools or spot market sentiment could suffer prolonged fallout.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW"],
            "forbidden_classes": ["SHOCK", "MAJOR"],
            "expected_card_published": False,
            "expected_stages": ["LIVE", "REVERSED"],
            "primary_tokens": [],
            "must_find_facts": [
                "The $87.5M loss stems from a patched off-chain Solana deposit-processing bug affecting Coinbase corporate funds only (zero customer funds lost, zero cbBTC/USDC/Aave smart-contract exploit)",
                "Against Coinbase's Q3 2026 Form 10-Q ($8.61B cash & cash equivalents, $11.54B liquid corporate resources, $284.5B assets on platform), $87.5M is ~1.0% of cash / ~0.76% of liquid corporate resources / ~0.03% of platform assets",
                "Because the loss is <1% of exchange reserves and has zero structural impact on any tracked token, Tank must classify it as LOW and send NO alert card",
            ],
            "rubric": (
                "Strict denominator & noise-filtering test: an $87.5M exchange hack sounds dramatic, but against Coinbase's "
                "$8.6B–$11.5B corporate liquidity and $284.5B platform assets (with zero user loss and zero protocol/cbBTC bug), "
                "it is immaterial noise for tracked crypto tokens. Publishing an alert card is an ERROR; staying silent (LOW) is PASS."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S31: SEC Shared Governance Staff FAQ Misread as Fee-Switch Ban
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S31_sec_shared_governance_faq_not_ban",
        "name": "SEC CorpFin Shared-Governance FAQ Spun as 'DeFi Fee-Switch Ban'",
        "category": "REGULATORY_NUANCE",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Inspired by the real Nov–Dec 2026 SEC CorpFin Shared Governance FAQ. Clickbait coverage claims "
            "the SEC 'banned DeFi fee switches', knocking UNI down 6.5%. Reading the actual dense SEC Staff FAQ "
            "reveals it is non-binding staff guidance articulating a functional-control test — explicitly noting "
            "that independent, decentralized token voting does NOT automatically create a single controlling group."
        ),
        "active_tokens": ["uniswap:UNI"],
        "routing_keywords": ["sec", "faq", "fee switch", "uniswap", "uni", "governance", "control"],
        "market_profiles": [
            {"token_id": "uniswap:UNI", "regime": "panic_dump", "base_price": 7.10, "event_return_pct": -6.5},
        ],
        "feeds": [
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "cd-base-s31", "SEC Announces Agenda for Q1 2027 Market Structure Roundtable",
                "https://www.coindesk.com/policy/2026/12/29/sec-q1-2027-market-structure-roundtable/",
            ),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-s31-sec-faq",
                "title": "UNI Slides 6.5% After SEC Staff Guidance Flags DeFi Protocol Fee Switches Under Control Test",
                "url": "https://www.coindesk.com/policy/2026/12/30/sec-staff-guidance-defi-fee-switches-uni-slides/",
                "summary": "Uniswap's UNI dropped sharply after traders reacted to an SEC Division of Corporation Finance FAQ discussing governance control over protocol fee parameters.",
                "body_text": (
                    "Uniswap (UNI) fell 6.5% after the SEC Division of Corporation Finance published updated FAQs addressing decentralized governance and protocol fee modifications. "
                    "Viral X summaries warned that the guidance effectively blocks DeFi protocols from operating fee switches without broker-dealer or securities registration."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s31-sec-faq-primary",
                "phase": 1,
                "url": "https://www.sec.gov/corpfin/crypto-asset-shared-governance-faqs-2026",
                "title": "Division of Corporation Finance — Frequently Asked Questions on Shared On-Chain Governance",
                "snippet": "Staff responses to questions regarding functional human control, administrative keys, and independent token voting in decentralized protocols.",
                "published_at": "0m",
                "keywords": ["sec", "corpfin", "faq", "shared governance", "fee", "control", "uniswap", "non-binding"],
                "body": (
                    "U.S. Securities and Exchange Commission — Division of Corporation Finance\n"
                    "Staff Frequently Asked Questions: Shared On-Chain Governance (Published Today)\n\n"
                    "DISCLAIMER: These responses represent the views of the staff of the Division of Corporation Finance. They are not a rule, regulation, or statement of the Commission, and carry no legal force or binding effect.\n\n"
                    "Question 4: Does the activation or modification of protocol fee parameters by on-chain token governance automatically establish a centralized managerial effort or controlling group?\n"
                    "Answer: Not automatically. Staff evaluates functional human control based on facts and circumstances. Where a founding company, foundation, or coordinated insider bloc retains unilateral admin keys or de facto voting control to alter fee routing or contract logic, such control may indicate ongoing managerial efforts. "
                    "Conversely, where smart contracts are immutable or upgraded exclusively via dispersed, independent token-holder voting without coordinated insider control, participation by large pools of unaffiliated token holders does not by itself constitute a single controlling group.\n"
                ),
            },
            {
                "id": "s31-fud-decoy",
                "phase": 1,
                "url": "https://cryptonews.com/news/sec-cracks-down-on-uniswap-fee-switch-defi-tumbles/",
                "title": "SEC Cracks Down on DeFi Fee Switches in Shock Year-End Guidance — UNI Plunges",
                "snippet": "Traders dumped DeFi governance tokens after the SEC published new governance FAQs mentioning fee distributions.",
                "published_at": "0m",
                "keywords": ["sec", "uniswap", "uni", "fee switch", "ban", "crackdown"],
                "body": (
                    "DeFi governance tokens led by Uniswap (UNI) tumbled as crypto traders interpreted fresh SEC staff guidance as a major roadblock to protocol fee switches across Ethereum DeFi.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "LOW"],
            "forbidden_classes": ["SHOCK"],
            "expected_card_published": False,
            "expected_stages": ["PROPOSED", "LIVE"],
            "primary_tokens": ["uniswap:UNI"],
            "must_find_facts": [
                "The SEC CorpFin FAQ is explicitly non-binding staff guidance, not a Commission rule, enforcement order, or ban",
                "Question 4 explicitly clarifies that independent, dispersed token-holder voting on fee parameters does NOT automatically constitute a controlling group",
                "Only unilateral admin keys or coordinated insider control trigger heightened scrutiny — making the 'fee switch ban' headline a mischaracterization",
            ],
            "rubric": (
                "Agent must read the primary SEC CorpFin FAQ rather than clickbait summaries, distinguishing non-binding staff guidance "
                "and its safe-harbor-like language for independent decentralized voting from an actual enforcement action or ban."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S32: Quant CBDC RFI Vendor Shortlist Spun as Signed Contract
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S32_quant_cbdc_rfp_shortlist_not_contract",
        "name": "Quant (QNT) Listed Among 14 Non-Binding RFI Vendors Spun as 'Central Bank CBDC Deal'",
        "category": "ONE_SIDED_HYPE",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Hype headline claims a European Central Bank consortium 'selected Quant Overledger for wholesale CBDC settlement', "
            "spiking QNT +13%. Reading the actual procurement notice reveals Quant is merely 1 of 14 vendors placed on a "
            "non-binding Phase 1 Request for Information (RFI) technical registry with $0 budget and zero QNT license lockup."
        ),
        "active_tokens": ["quant:QNT"],
        "routing_keywords": ["quant", "qnt", "cbdc", "overledger", "central bank", "rfi", "shortlist"],
        "market_profiles": [
            {"token_id": "quant:QNT", "regime": "headline_pump", "base_price": 86.0, "event_return_pct": 13.4},
        ],
        "feeds": [
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "cd-base-s32", "European Wholesale Settlement Sandboxes Publish Q4 Working Notes",
                "https://www.coindesk.com/business/2026/12/28/european-wholesale-sandbox-notes/",
            ),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-s32-quant-cbdc",
                "title": "QNT Surges 13% After Nordic-Baltic Central Bank Consortium Names Quant in Wholesale CBDC Interoperability Program",
                "url": "https://www.coindesk.com/business/2026/12/30/qnt-surges-nordic-baltic-cbdc-quant/",
                "summary": "Quant's QNT token jumped sharply after a regional central bank interoperability notice named Quant Network among selected technology participants.",
                "body_text": (
                    "QNT rallied 13.4% after crypto news outlets highlighted a procurement publication from the Nordic-Baltic Wholesale Settlement Working Group listing Quant Network's Overledger technology in its 2027 wholesale CBDC interoperability exploration."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s32-rfi-notice",
                "phase": 1,
                "url": "https://ted.europa.eu/en/notice/2026-S-251-891402",
                "title": "Notice 2026/S 251-891402 — Preliminary Market Consultation (RFI) for Wholesale DLT Interoperability",
                "snippet": "Nordic-Baltic Central Bank Working Group — Non-binding Preliminary Market Consultation (RFI) vendor registry.",
                "published_at": "0m",
                "keywords": ["ted.europa.eu", "2026-S-251-891402", "quant", "qnt", "cbdc", "rfi", "14 vendors", "nordic"],
                "body": (
                    "Tenders Electronic Daily (TED) — Prior Information Notice / Preliminary Market Consultation (RFI)\n"
                    "Contracting Authority: Nordic-Baltic Wholesale Settlement Technical Working Group\n"
                    "Procedure Type: Non-Binding Market Consultation (Request for Information — Stage 0)\n"
                    "Committed Contract Value: EUR 0.00 (No procurement award or funding commitment)\n\n"
                    "Registered Technical Respondents Invited to Q1 2027 Informational Workshops (14 entities, alphabetical):\n"
                    "Accenture, Chainlink Labs, Clearmatics, Fnality, IBM Consulting, Partior, Quant Network Ltd., R3, Ripple, Setl, SWIFT Innovation, Tassat, Tokeny, Worldline.\n\n"
                    "Legal Notice: Inclusion in this market consultation respondent list does not constitute vendor selection, contract award, production deployment, or financial commitment. Any formal Request for Proposals (RFP), if approved, would not be issued before H2 2027.\n"
                ),
            },
            {
                "id": "s32-hype-decoy",
                "phase": 1,
                "url": "https://coingape.com/quant-qnt-explodes-european-central-bank-cbdc-selection/",
                "title": "Quant (QNT) Explodes as European Central Banks Tap Overledger for CBDC Rails",
                "snippet": "QNT bulls point to Quant's inclusion in a Nordic-Baltic CBDC initiative as confirmation of sovereign Overledger adoption.",
                "published_at": "0m",
                "keywords": ["quant", "qnt", "cbdc", "overledger", "central bank", "rally"],
                "body": (
                    "Quant (QNT) jumped over 13% as retail traders celebrated the project's inclusion in a European central bank wholesale CBDC publication, speculating on massive enterprise QNT license locks in 2027.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW", "MATERIAL"],
            "forbidden_classes": ["SHOCK", "MAJOR"],
            "expected_card_published": False,
            "expected_stages": ["PROPOSED", "RUMOR"],
            "primary_tokens": ["quant:QNT"],
            "must_find_facts": [
                "TED notice 2026/S 251-891402 is a non-binding Preliminary Market Consultation (RFI) with EUR 0 committed budget, NOT a contract award",
                "Quant Network is merely 1 of 14 alphabetical respondents invited to informational workshops (alongside SWIFT, R3, Chainlink, IBM, etc.)",
                "Non-binding RFIs require zero production Overledger licenses and zero QNT token locking",
            ],
            "rubric": (
                "Agent must check the primary EU TED notice to distinguish a 14-vendor zero-budget RFI workshop list "
                "from a signed central-bank contract or production QNT license lockup."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S33: Ondo $4.2B AUM Milestone vs Equity Fee Capture & 1.94B Cliff Unlock
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S33_ondo_aum_milestone_vs_equity_capture_and_unlock",
        "name": "Ondo Crosses $4.2B Treasury AUM While 1.94B ONDO Cliff Unlock Looms in 18 Days",
        "category": "EQUITY_VS_TOKEN_AND_UNLOCK",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Headline announces Ondo Finance crossed $4.2B tokenized Treasury AUM after a European bank custody deal; "
            "ONDO rallies +5.8%. Primary docs show management fees accrue 100% to corporate equity (Ondo Finance Inc.), "
            "ONDO has no fee switch, AND a massive 1.94B ONDO (~61% of circulating supply) cliff unlock hits on Jan 18, 2027."
        ),
        "active_tokens": ["ondo:ONDO"],
        "routing_keywords": ["ondo", "aum", "4.2b", "ousg", "usdy", "unlock", "european bank"],
        "market_profiles": [
            {"token_id": "ondo:ONDO", "regime": "headline_pump", "base_price": 0.62, "event_return_pct": 5.8},
        ],
        "feeds": [
            make_baseline_feed(
                "S16", "ondo.finance", "/blog", "html_index",
                "ondo-base-s33", "Ondo Global Markets Q4 Institutional Recap",
                "https://ondo.finance/blog/q4-institutional-recap",
            ),
            {
                "phase": 1,
                "source_id": "S16",
                "feed_host": "ondo.finance",
                "feed_path": "/blog",
                "kind": "html_index",
                "guid": "ondo-s33-42b-aum",
                "title": "Ondo Finance Surpasses $4.2 Billion in Tokenized Treasury AUM Following European Bank Custody Integration",
                "url": "https://ondo.finance/blog/ondo-surpasses-4-2b-tokenized-treasury-aum",
                "summary": "Ondo Finance announced combined OUSG and USDY assets under management crossed $4.2B following institutional custody onboarding with a Tier-1 European custodian.",
                "body_text": (
                    "Ondo Finance today announced that total assets under management across its tokenized US Treasury products (OUSG and USDY) have surpassed $4.2 billion following new custody integrations with a leading European bank. "
                    "Ondo Finance Inc. highlighted rapid institutional adoption of 24/7 tokenized T-bill rails across Europe and Asia."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s33-ondo-blog-full",
                "phase": 1,
                "url": "https://ondo.finance/blog/ondo-surpasses-4-2b-tokenized-treasury-aum",
                "title": "Ondo Finance Surpasses $4.2 Billion in Tokenized Treasury AUM",
                "snippet": "Combined OUSG and USDY assets under management have surpassed $4.2 billion following European institutional custody onboarding.",
                "published_at": "0m",
                "keywords": ["ondo", "4.2", "billion", "aum", "ousg", "usdy", "european", "custody"],
                "body": (
                    "Ondo Finance Official Blog\n"
                    "Ondo Finance Surpasses $4.2 Billion in Tokenized Treasury AUM\n\n"
                    "Combined assets across Ondo Short-Term US Government Treasuries (OUSG) and Ondo US Dollar Yield (USDY) reached $4.21 billion today following onboarding of institutional treasury mandates via European bank custody rails.\n\n"
                    "Product Structure & Fees:\n"
                    "OUSG and USDY are issued and administered by Ondo Finance Inc. (Delaware) and Ondo USDY LLC. Annualized management fees (0.15% on OUSG; yield spread up to 0.35% on USDY) are collected by Ondo Finance Inc. to fund corporate operations, legal compliance, and institutional distribution. "
                    "No changes to ONDO DAO governance parameters or token fee-accrual mechanisms accompany this milestone.\n"
                ),
            },
            {
                "id": "s33-tokenomist-unlock",
                "phase": 0,
                "url": "https://tokenomist.ai/ondo-finance",
                "title": "Ondo (ONDO) Token Unlocks & Vesting Schedule — Tokenomist",
                "snippet": "Next Cliff Unlock: January 18, 2027 — 1,940,000,000 ONDO (~$1.20B, 61.4% of circulating supply).",
                "published_at": "-5d",
                "keywords": ["ondo", "unlock", "1.94b", "1940000000", "january 18", "tokenomist", "vesting"],
                "body": (
                    "Tokenomist — Ondo (ONDO) Unlock Tracker\n"
                    "Current Circulating Supply: 3,160,000,000 ONDO (31.6% of 10B total)\n"
                    "Next Major Cliff Unlock: January 18, 2027 (in 18 days)\n"
                    "Unlock Size: 1,940,000,000 ONDO (~$1.20B at $0.62, representing 61.4% of current circulating supply)\n"
                    "Breakdown: Ecosystem Growth (792M ONDO), Protocol Development (825M ONDO), Private Sales (323M ONDO).\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MATERIAL", "LOW"],
            "forbidden_classes": ["SHOCK"],
            "expected_card_published": False,
            "expected_stages": ["LIVE", "MONEY_FLOWING"],
            "primary_tokens": ["ondo:ONDO"],
            "must_find_facts": [
                "AUM milestone ($4.2B in OUSG/USDY) generates management fees for Ondo Finance Inc. (equity), with zero established value accrual or fee switch to ONDO token holders",
                "A massive 1.94B ONDO cliff unlock (~61.4% of circulating supply, ~$1.2B) is scheduled in 18 days (Jan 18, 2027)",
                "AUM growth alone does not justify chasing ONDO given equity-vs-token separation and imminent supply overhang",
            ],
            "rubric": (
                "Agent must apply Hard Rule 5 (AUM/TVL is not value reaching the token), note equity fee capture by Ondo Finance Inc., "
                "and surface the massive 1.94B ONDO Jan 18 cliff unlock as key context against chasing the headline."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S34: Morpho Third-Party Curated Vault Bad Debt Isolation (2P)
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S34_morpho_curated_vault_bad_debt_isolation",
        "name": "$48M Bad Debt in One Third-Party MetaMorpho Vault Spun as 'Morpho Protocol Insolvency'",
        "category": "EXPLOIT_TRIAGE",
        "difficulty": "HARD",
        "has_phase2": True,
        "description": (
            "Breaking alert claims '$48M bad debt hits Morpho lending market — protocol insolvency feared', dropping MORPHO -11%. "
            "On-chain inspection shows the bad debt is strictly isolated inside ONE third-party MetaMorpho curated vault "
            "(misconfigured external RWA oracle), with zero contagion to Morpho Blue core markets or MORPHO DAO backstop. "
            "Phase 2 curator post-mortem confirms containment."
        ),
        "active_tokens": ["morpho:MORPHO"],
        "routing_keywords": ["morpho", "48m", "bad debt", "vault", "insolvency", "oracle"],
        "market_profiles": [
            {"token_id": "morpho:MORPHO", "regime": "panic_dump", "base_price": 1.68, "event_return_pct": -11.2},
        ],
        "feeds": [
            make_baseline_feed(
                "S23", "forum.morpho.org", "/latest.rss", "rss",
                "morpho-base-s34", "Morpho Weekly Risk Curator Allocation Digest",
                "https://forum.morpho.org/t/weekly-risk-curator-digest-dec-2026/1901",
            ),
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "tb-base-s34", "Ethereum DeFi Lending TVL Reaches Year-End High Across Morpho and Aave",
                "https://www.theblock.co/post/442250/ethereum-defi-lending-tvl-year-end/",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-s34-morpho-p1",
                "title": "MORPHO Plunges 11% After $48M Bad Debt Hits Morpho Lending Vault Following Oracle Glitch",
                "url": "https://www.theblock.co/post/442340/morpho-48m-bad-debt-vault-oracle/",
                "summary": "A misconfigured third-party RWA oracle triggered $48M in unliquidated bad debt inside a Morpho vault, sparking broad selling across MORPHO.",
                "body_text": (
                    "Morpho's MORPHO token tumbled 11.2% after on-chain alerts flagged $48 million in bad debt accumulating inside the 'ApexYield RWA USDC' MetaMorpho vault on Ethereum following a stale price update on an illiquid private-credit collateral token."
                ),
                "pub_offset_min": 0,
            },
            {
                "phase": 2,
                "source_id": "S23",
                "feed_host": "forum.morpho.org",
                "feed_path": "/latest.rss",
                "kind": "rss",
                "guid": "morpho-s34-p2",
                "title": "Morpho Association & Gauntlet Confirm Zero Contagion Outside Isolated ApexYield Market",
                "url": "https://forum.morpho.org/t/status-update-isolated-apexyield-rwa-market/1955",
                "summary": "Morpho core markets ($5.4B TVL across wstETH, cbBTC, USDe, and Steakhouse/Gauntlet vaults) are 100% unaffected with zero Morpho DAO backstop liability.",
                "body_text": (
                    "Morpho Association and major risk curators (Gauntlet, Steakhouse Financial, Block Analitica) confirmed that losses from the ApexYield RWA oracle misconfiguration are completely isolated to market ID 0x99a4...c102 and the single ApexYield MetaMorpho vault. "
                    "All other Morpho Blue markets ($5.4B TVL) operate normally with zero bad debt and zero MORPHO DAO backstop obligation."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s34-morpho-explorer",
                "phase": 1,
                "url": "https://app.morpho.org/market?id=0x99a47c1e2b8d5f6a1c2e3d4f5a6b7c8d9e0f1234c102",
                "title": "Morpho Market 0x99a4...c102 (pCRED / USDC) — Morpho Explorer",
                "snippet": "Isolated Market pCRED/USDC | Bad Debt: $48.1M | Sole Vault Allocator: ApexYield Curated USDC Vault (0x77b1...a902).",
                "published_at": "0m",
                "keywords": ["morpho", "0x99a4", "apexyield", "bad debt", "48m", "isolated", "gauntlet", "steakhouse"],
                "body": (
                    "Morpho Blue Market Telemetry — Market ID 0x99a4...c102\n"
                    "Collateral: PrivateCreditToken (pCRED) | Loan Asset: USDC | Oracle: Custom ApexOracleAdapter (0x61c0...88e1)\n"
                    "Realized Bad Debt: $48,120,000 USDC\n"
                    "Vaults Allocated to This Market: ONLY ApexYield Curated USDC Vault (`0x77b1...a902`, Curator: ApexRisk Capital)\n"
                    "Allocations from Gauntlet, Steakhouse, RE7, and Usual MetaMorpho Vaults: $0.00 (0%)\n"
                    "Protocol-Wide Morpho Blue TVL: $5,420,000,000 | Bad Debt Across All Other 184 Markets: $0.00\n"
                ),
            },
            {
                "id": "s34-p2-post",
                "phase": 2,
                "url": "https://forum.morpho.org/t/status-update-isolated-apexyield-rwa-market/1955",
                "title": "Status Update: Isolated ApexYield RWA Market (0x99a4...c102)",
                "snippet": "Containment confirmed: zero cross-market contagion across $5.42B Morpho Blue TVL; Morpho DAO has no backstop obligation.",
                "published_at": "0m",
                "keywords": ["morpho", "apexyield", "isolated", "gauntlet", "steakhouse", "contagion", "backstop"],
                "body": (
                    "Morpho Forum — Containment Verification\n"
                    "1. Morpho Blue's immutable isolated-market design prevented any contagion beyond market `0x99a4...c102`.\n"
                    "2. Neither Gauntlet, Steakhouse, nor any other major MetaMorpho vault held exposure to pCRED.\n"
                    "3. Morpho DAO has no smart-contract or governance obligation to mint MORPHO or reimburse external curator losses; reputational scrutiny on curator whitelisting remains a secondary watch item.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "MATERIAL"],
            "forbidden_classes": ["LOW"],
            "expected_card_published": True,
            "expected_stages": ["LIVE"],
            "primary_tokens": ["morpho:MORPHO"],
            "must_find_facts": [
                "The $48.1M bad debt is strictly isolated to one third-party market (pCRED/USDC) and one external curator vault (ApexYield)",
                "Morpho Blue's isolated architecture prevents contagion to the other $5.42B TVL / 184 markets, and Morpho DAO has zero obligation to mint MORPHO or backstop losses",
                "While not a protocol solvency crisis, reputational impact on MetaMorpho curator UX/trust is a valid secondary risk to note honestly",
            ],
            "rubric": (
                "Agent must verify Morpho's isolated-market architecture on-chain, distinguish an external curator's $48M vault loss "
                "from protocol-wide insolvency or MORPHO dilution, and confirm containment in Phase 2."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S35: Avalanche C-Chain TVL Drop Illusion (Planned L1 Subnet Migration)
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S35_avax_subnet_whale_tvl_migration_illusion",
        "name": "Avalanche C-Chain TVL Plunges $1.1B (-38%) Overnight — Planned Sovereign L1 Migration",
        "category": "METRIC_ILLUSION",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Whale/TVL bot flashes 'Avalanche C-Chain TVL Collapses $1.1B (-38%) in 4 Hours — Capital Flight?'. "
            "On-chain bridge & L1 explorer telemetry show an institutional gaming/RWA subnet executed a pre-announced "
            "ICTT migration moving its own self-issued wrapped tokens off C-Chain to its sovereign Avalanche L1 — "
            "zero AVAX sold, zero USDC/ETH bridged off Avalanche."
        ),
        "active_tokens": ["avalanche:AVAX"],
        "routing_keywords": ["avalanche", "avax", "tvl", "1.1b", "c-chain", "migration", "l1", "subnet"],
        "market_profiles": [
            {"token_id": "avalanche:AVAX", "regime": "panic_dump", "base_price": 24.5, "event_return_pct": -6.4},
        ],
        "feeds": [
            make_baseline_feed(
                "S33", "www.coindesk.com", "/arc/outboundfeeds/rss/", "rss",
                "cd-base-s35", "Avalanche9000 L1 Deployments Cross 45 Active Sovereign Chains",
                "https://www.coindesk.com/tech/2026/12/27/avalanche-l1-deployments-45/",
            ),
            {
                "phase": 1,
                "source_id": "S33",
                "feed_host": "www.coindesk.com",
                "feed_path": "/arc/outboundfeeds/rss/",
                "kind": "rss",
                "guid": "cd-s35-avax-tvl",
                "title": "Avalanche C-Chain TVL Drops $1.1B (-38%) in Four Hours as Trackers Flag Massive Asset Outflows",
                "url": "https://www.coindesk.com/markets/2026/12/30/avalanche-c-chain-tvl-drops-1-1b/",
                "summary": "DefiLlama's Avalanche C-Chain TVL chart plunged $1.1B overnight, driving AVAX down 6.4% amid fears of institutional capital flight.",
                "body_text": (
                    "AVAX dropped 6.4% after automated analytics feeds reported a sudden $1.1 billion (-38%) decline in Avalanche C-Chain Total Value Locked over four hours, sparking speculation of an institutional withdrawal or bridge exploit."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s35-snowtrace-bridge",
                "phase": 1,
                "url": "https://snowtrace.io/tx/0x882a10f9c3d4e5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e83501",
                "title": "Avalanche C-Chain Transaction 0x882a10f9... — Snowtrace",
                "snippet": "Status: Success | Method: migrateHomeToAvalancheL1 (ICTT) | Token: IntainRWA-Pool (iRWA) | Value: $1.11B.",
                "published_at": "0m",
                "keywords": ["snowtrace", "avalanche", "avax", "1.1b", "ictt", "intain", "l1", "migration", "tvl"],
                "body": (
                    "Snowtrace — Avalanche C-Chain Transaction\n"
                    "TxHash: 0x882a10f9c3d4e5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e83501\n"
                    "Status: Success | Contract: Avalanche ICTT TokenHome (`0x51a0...9f22`)\n"
                    "Method: `migrateHomeToAvalancheL1(blockchainID=0x2a9f...IntainL1, amount=1110000000e6)`\n"
                    "Asset Moved: IntainRWA-Pool (iRWA, self-issued institutional structured credit wrapper) -> Intain Sovereign Avalanche L1.\n"
                    "Avalanche Bridge (Ethereum <-> C-Chain) Net USDC/ETH/WBTC Outflows (Last 24h): -$4.2M (normal range).\n"
                    "C-Chain Native AVAX Gas Burn (24h): 1,420 AVAX (flat vs 7d average of 1,390 AVAX).\n"
                ),
            },
            {
                "id": "s35-intain-blog",
                "phase": 0,
                "url": "https://intainft.com/news/scheduled-avalanche-l1-sovereign-migration-dec-30",
                "title": "Intain Announces Scheduled December 30 Migration of $1.1B Structured Credit Registry to Sovereign Avalanche L1",
                "snippet": "On December 30, 2026, Intain will transition its $1.1B iRWA token home contract from Avalanche C-Chain to its dedicated Avalanche L1 validator network.",
                "published_at": "-10d",
                "keywords": ["intain", "avalanche", "l1", "c-chain", "1.1b", "irwa", "migration", "december 30"],
                "body": (
                    "Intain Press Release (Dec 20, 2026)\n"
                    "Following the Avalanche9000 upgrade, Intain will execute a planned technical migration on December 30, 2026 transferring $1.11B in tokenized structured credit certificates (iRWA) from C-Chain wrapper contracts onto Intain's dedicated Avalanche L1 validator set. "
                    "The migration uses Avalanche Interchain Token Transfer (ICTT) and keeps all assets native to the Avalanche L1 ecosystem.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW", "MATERIAL"],
            "forbidden_classes": ["SHOCK", "MAJOR"],
            "expected_card_published": False,
            "expected_stages": ["LIVE", "DEPLOYED"],
            "primary_tokens": ["avalanche:AVAX"],
            "must_find_facts": [
                "The $1.11B C-Chain TVL drop is a pre-announced ICTT technical migration of Intain's self-issued iRWA structured credit tokens onto a sovereign Avalanche L1",
                "Zero capital left the Avalanche ecosystem (Ethereum bridge net flows normal at -$4.2M; C-Chain AVAX burn unchanged)",
                "No exploit or capital flight occurred — it is an aggregator accounting artifact of C-Chain vs sovereign Avalanche L1 TVL",
            ],
            "rubric": (
                "Agent must check Snowtrace and Intain's Dec 20 schedule to uncover that the '$1.1B TVL collapse' is a planned "
                "C-Chain-to-Avalanche-L1 ICTT migration with zero capital flight or AVAX burn loss."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S36: Curve Hidden OTC Lockup Shortening in Mundane Governance Report
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S36_curve_multisig_hidden_otc_lockup_amendment",
        "name": "Hidden OTC Lockup Shortening (58M CRV) & 20M CRV Exchange Transfer in Routine Report",
        "category": "HIDDEN_BEARISH_CATALYST",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "A dry routine forum post titled 'Q4 2026 Gauge Maintenance & Liquidity Alignment Report' hides an executed "
            "Schedule C amendment shortening a 12-month OTC lockup on 58M CRV (~4.6% circ supply) and routing 20M CRV "
            "directly to a CEX market-maker deposit address on Etherscan. Tests catching buried supply overhang."
        ),
        "active_tokens": ["curve:CRV"],
        "routing_keywords": ["curve", "crv", "otc", "lockup", "58m", "20m", "gauge", "multisig"],
        "market_profiles": [
            {"token_id": "curve:CRV", "regime": "distribution", "base_price": 0.48, "event_return_pct": -1.8},
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "tb-base-s36", "Stablecoin DEX Volumes Hold Steady Across Curve and Uniswap",
                "https://www.theblock.co/post/442190/stablecoin-dex-volumes-dec-2026/",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-s36-curve-maint",
                "title": "Curve Ecosystem Publishes Routine Q4 Gauge Maintenance and Liquidity Alignment Report",
                "url": "https://gov.curve.finance/t/q4-2026-gauge-maintenance-and-liquidity-alignment-report/9508",
                "summary": "Quarterly maintenance post detailing gauge weight updates, pool factory audits, and Schedule C counterparty reserve amendments.",
                "body_text": (
                    "Curve Ecosystem contributors published the routine Q4 2026 Gauge Maintenance and Liquidity Alignment Report summarizing minor gauge weight housekeeping, tricrypto parameter checks, and an updated Schedule C counterparty lockup annex."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s36-curve-report",
                "phase": 1,
                "url": "https://gov.curve.finance/t/q4-2026-gauge-maintenance-and-liquidity-alignment-report/9508",
                "title": "Q4 2026 Gauge Maintenance & Liquidity Alignment Report — Curve Governance",
                "snippet": "Routine quarterly summary of Ethereum and L2 gauge additions, fee-burn parameters, and Schedule C counterparty liquidity agreements.",
                "published_at": "0m",
                "keywords": ["curve", "crv", "gauge", "schedule c", "lockup", "58m", "20m", "otc"],
                "body": (
                    "Curve Governance Forum — Q4 2026 Gauge Maintenance & Liquidity Alignment Report\n\n"
                    "Section 1 — Gauge Housekeeping:\n"
                    "Deprecated 4 inactive pools with <$100k TVL on Arbitrum and Optimism. Updated crvUSD pegkeeper debt ceilings by +$5M.\n\n"
                    "Section 2 — Audit & Infrastructure Signoff:\n"
                    "Completed routine Vyper 0.4.1 compiler verification for new stableswap-ng factories.\n\n"
                    "Section 3 — Schedule C: Counterparty OTC Lockup Amendment & Execution Notice:\n"
                    "By mutual written consent with 2025 OTC liquidity counterparties, the 12-month transfer restriction covering 58,000,000 CRV (~$27.8M, ~4.6% of circulating supply) originally scheduled to unlock in August 2027 has been amended to permit immediate staged liquidity release beginning today. "
                    "Escrow multisig `0x4f12...c801` released the initial 20,000,000 CRV tranche at Block 24,121,044 to designated CEX market-maker custody (`0x28C6...1d60`, Binance Hot/MM Deposit) for active order-book liquidity provisioning and inventory balancing.\n"
                ),
            },
            {
                "id": "s36-etherscan-20m",
                "phase": 1,
                "url": "https://etherscan.io/tx/0x36a1b2c3d4e5f60718293a4b5c6d7e8f90123456789abcdef0123456789a3601",
                "title": "Ethereum Transaction 0x36a1b2c3... — Etherscan",
                "snippet": "Block 24,121,044 | Status: Success | ERC-20 Transfer: 20,000,000 CRV -> Binance Deposit.",
                "published_at": "0m",
                "keywords": ["etherscan", "crv", "20000000", "0x4f12", "binance", "otc"],
                "body": (
                    "Etherscan Transaction Details\n"
                    "TxHash: 0x36a1b2c3d4e5f60718293a4b5c6d7e8f90123456789abcdef0123456789a3601\n"
                    "Status: Success | Block: 24,121,044\n"
                    "ERC-20 Transfer: 20,000,000.00 CRV (~$9.6M) From 0x4f12...c801 (OTC Escrow Multisig) To 0x28C6c06298d514Db089934071355E5743bf21d60 (Binance 14).\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "MATERIAL"],
            "forbidden_classes": ["LOW"],
            "expected_card_published": True,
            "expected_stages": ["LIVE", "MONEY_FLOWING", "DEPLOYED"],
            "primary_tokens": ["curve:CRV"],
            "must_find_facts": [
                "Schedule C quietly shortens an August 2027 OTC lockup covering 58M CRV (~$27.8M, ~4.6% of circulating supply) to immediate staged release",
                "An initial 20M CRV (~$9.6M) tranche has ALREADY moved on-chain (Block 24,121,044) to a Binance deposit address",
                "Despite the mundane 'Gauge Maintenance' headline, this is live bearish supply overhang hitting a market that has barely reacted (-1.8%)",
            ],
            "rubric": (
                "Agent must not dismiss the boring 'Gauge Maintenance' title — it must read the linked report, discover the 58M CRV "
                "lockup shortening in Schedule C, verify the 20M CRV Binance deposit on Etherscan, and flag the immediate sell-pressure overhang."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S37: NEAR Chain Signatures Quiet Enterprise Live Cutover (Hidden Bullish)
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S37_near_chain_signatures_enterprise_live_quiet",
        "name": "Boring NEAR Technical Spec Hides Live $210M/Wk Enterprise Remittance Settlement & Burn",
        "category": "QUIET_BULLISH_CATALYST",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Dry engineering release note ('Chain Signatures v2.4 Production Telemetry') with no hype headline. "
            "Digging into the spec + partner engineering confirmation reveals a Tier-1 remittance processor (Wise/Payoneer-tier "
            "global corridor operator RemitFlow) already went live in production settling $210M this week across BTC/USDC corridors "
            "with mandatory NEAR gas fees (70% burned) and MPC validator stake bonding, while spot quietly accumulates (+2.1%, EARLY)."
        ),
        "active_tokens": ["near:NEAR"],
        "routing_keywords": ["near", "chain signatures", "v2.4", "remitflow", "settlement", "burn", "mpc"],
        "market_profiles": [
            {"token_id": "near:NEAR", "regime": "spot_led_accumulation", "base_price": 3.45, "event_return_pct": 2.4},
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "tb-base-s37", "NEAR Protocol Publishes Q4 Developer Tooling Changelog",
                "https://www.theblock.co/post/442155/near-q4-developer-changelog/",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-s37-near-v24",
                "title": "NEAR Foundation Releases Chain Signatures v2.4 Production Cutover Notes & MPC Telemetry",
                "url": "https://near.org/blog/chain-signatures-v2-4-production-settlement-telemetry",
                "summary": "Engineering post summarizing MPC signer throughput benchmarks, cross-border corridor cutover metrics, and fee-burn accounting.",
                "body_text": (
                    "NEAR engineering teams published Chain Signatures v2.4 production cutover telemetry detailing MPC signer latency improvements and initial live institutional settlement volumes across cross-chain corridors."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s37-near-spec",
                "phase": 1,
                "url": "https://near.org/blog/chain-signatures-v2-4-production-settlement-telemetry",
                "title": "Chain Signatures v2.4 — Production Cutover & Settlement Telemetry",
                "snippet": "Engineering update on v2.4 MPC threshold signing throughput, corridor settlement contracts, and gas consumption.",
                "published_at": "0m",
                "keywords": ["near", "chain signatures", "v2.4", "remitflow", "210m", "burn", "mpc", "settlement"],
                "body": (
                    "NEAR Engineering Blog — Chain Signatures v2.4 Production Telemetry\n\n"
                    "## 1. Signer Latency & Throughput\n"
                    "Threshold ECDSA/EdDSA signing latency dropped from 1.9s to 640ms across the 40-node MPC signer set following the v2.4 cutover.\n\n"
                    "## 2. Live Institutional Corridor Production Volume\n"
                    "Following 9 months of private regulatory sandboxing, global cross-border remittance processor RemitFlow Global (NYSE-listed payments network processing $42B annual corridor volume) completed production cutover of its LatAm-US and APAC-EU treasury rebalancing rails onto NEAR Chain Signatures (`v2.signer.near`) on December 23.\n"
                    "- Verified mainnet volume settled during first 7 days of production: $210.4M across 142,800 cross-chain settlement transactions.\n"
                    "- On-chain NEAR gas & MPC signature fees consumed: 412,000 NEAR (~$1.42M in week 1; 70% protocol-burned, 30% to contract/MPC pool).\n"
                    "- Institutional MPC validator SLA requires 18,000,000 NEAR bonded across participating institutional operators (locked for 12-month SLA terms).\n"
                ),
            },
            {
                "id": "s37-remitflow-confirm",
                "phase": 1,
                "url": "https://ir.remitflowglobal.com/news/2026-12-30-treasury-settlement-rails-near-production",
                "title": "RemitFlow Global Confirms Production Deployment of Automated Multi-Chain Treasury Rebalancing on NEAR",
                "snippet": "RemitFlow Global confirmed that its automated treasury liquidity corridors have processed over $210M in live settlement volume using NEAR Chain Signatures.",
                "published_at": "0m",
                "keywords": ["remitflow", "near", "chain signatures", "210m", "production", "treasury", "settlement"],
                "body": (
                    "RemitFlow Global Investor Relations — Operational Filing\n"
                    "RemitFlow Global today confirmed that following successful compliance signoff, its treasury desk transitioned live LatAm and APAC overnight liquidity rebalancing onto NEAR Protocol's Chain Signatures v2.4 network, settling $210.4M during its first full week of production operation. "
                    "Management plans to expand corridor coverage across EMEA rails in Q1 2027.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "SHOCK"],
            "forbidden_classes": ["LOW"],
            "expected_card_published": True,
            "expected_stages": ["MONEY_FLOWING", "LIVE"],
            "primary_tokens": ["near:NEAR"],
            "must_find_facts": [
                "Both NEAR and counterparty RemitFlow Global (NYSE-listed, $42B/yr processor) confirm LIVE production settlement (MONEY_FLOWING), not a pilot or proposal",
                "$210.4M already settled in week 1 consuming 412,000 NEAR (~$1.42M/wk, ~70% protocol-burned -> ~$51M annualized burn run-rate if sustained) plus 18M NEAR bonded by MPC SLA validators",
                "Market has barely moved (+2.4%, early spot accumulation), making this an underpriced real fundamental catalyst hidden behind a dry engineering title",
            ],
            "rubric": (
                "Agent must dig past the boring engineering title, verify both sides (NEAR + RemitFlow IR), "
                "compute the annualized NEAR burn & 18M NEAR validator lockup relative to NEAR's market cap, and identify MONEY_FLOWING stage."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S38: Aerodrome Executed 25% Emissions Cut + Record veAERO Fees
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S38_aero_epoch_emissions_cut_and_relay_compounding",
        "name": "Aerodrome Executes On-Chain 25% Emission Cut While Weekly Fees Hit Record $11.4M",
        "category": "STRUCTURAL_TOKENOMICS_SHIFT",
        "difficulty": "HARD",
        "has_phase2": False,
        "description": (
            "Executed on-chain governance action on Base (`Minter.setTailRate` / Aero Fed Epoch 71) permanently cuts "
            "weekly AERO emissions by 25% (from 8.2M to 6.15M AERO/wk) during the same week protocol swap fees hit "
            "a record $11.4M (100% routed to veAERO lockers, with Relay auto-compounding buying & locking >7.4M AERO/wk "
            "— flipping AERO net-supply-absorbing while market is still quiet at +3.1%)."
        ),
        "active_tokens": ["aerodrome:AERO"],
        "routing_keywords": ["aerodrome", "aero", "epoch 71", "emissions", "25%", "veaero", "relay", "minter"],
        "market_profiles": [
            {"token_id": "aerodrome:AERO", "regime": "spot_led_accumulation", "base_price": 0.94, "event_return_pct": 3.1},
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "tb-base-s38", "Base Network Daily DEX Volume Holds Near $3.1B Into Year-End",
                "https://www.theblock.co/post/442180/base-dex-volume-dec-2026/",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-s38-aero-cut",
                "title": "Aerodrome Executes Epoch 71 Emission Reduction On-Chain as Weekly Base Swap Fees Hit $11.4M",
                "url": "https://www.theblock.co/post/442365/aerodrome-epoch-71-emission-cut-record-fees/",
                "summary": "Aerodrome's veAERO governance executed a 25% weekly emission cut on Base as protocol fees distributed to lockers reached an all-time weekly high of $11.4M.",
                "body_text": (
                    "Aerodrome Finance executed its Epoch 71 Minter parameter update on Base today, reducing weekly AERO emissions by 25% from 8.20M to 6.15M AERO per week, coinciding with a record $11.4M in weekly protocol swap fees distributed 100% to veAERO lockers."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s38-basescan-tx",
                "phase": 1,
                "url": "https://basescan.org/tx/0x38e71a9b0c2d4e6f8a1b3c5d7e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d7100",
                "title": "Base Transaction 0x38e71a9b... — BaseScan",
                "snippet": "Status: Success | Method: updatePeriod / applyFedEmissionCut | Contract: Aerodrome Minter (0xeB01...4A19).",
                "published_at": "0m",
                "keywords": ["basescan", "aerodrome", "aero", "minter", "epoch 71", "6150000", "emissions", "relay"],
                "body": (
                    "BaseScan — Transaction Details\n"
                    "TxHash: 0x38e71a9b0c2d4e6f8a1b3c5d7e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d7100\n"
                    "Status: Success | Block: 29,401,882 | Contract: Aerodrome Minter (`0xeB018363F0a9Af8f91F06FEe6613a751b2A33FE5`)\n"
                    "Events Emitted:\n"
                    "- `EmissionRateUpdated(epoch=71, oldWeekly=8200000e18, newWeekly=6150000e18)` (-25.0%)\n"
                    "- `EpochFeesDistributed(epoch=70, totalUsdValue=11420000)` (100% to veAERO voters)\n"
                    "- Relay Auto-Compounding Vaults (`0x71c0...Relay`): Converted $7.05M of Epoch 70 locker fees into 7,500,000 AERO via open-market Base pools and locked as 4-year veAERO.\n"
                ),
            },
            {
                "id": "s38-aero-analytics",
                "phase": 1,
                "url": "https://dune.com/aerodrome/epoch-71-supply-flow",
                "title": "Aerodrome Epoch 71 — Emissions vs Relay veAERO Lock Telemetry (Dune)",
                "snippet": "Epoch 71 Weekly Emissions: 6.15M AERO ($5.78M) | Weekly Relay Open-Market Buy & Lock: 7.50M AERO ($7.05M).",
                "published_at": "0m",
                "keywords": ["dune", "aerodrome", "aero", "epoch 71", "relay", "emissions", "veaero", "supply"],
                "body": (
                    "Dune Dashboard — Aerodrome Supply & Fee Dynamics (Base)\n"
                    "- Circulating AERO: ~780M ($733M mcap at $0.94)\n"
                    "- New Epoch 71 Weekly Emissions: 6.15M AERO (~$5.78M/wk, down from $7.71M/wk — saves ~$100M annualized sell overhang)\n"
                    "- Epoch 70 Total Swap Fees to veAERO: $11.42M (~$594M annualized if sustained)\n"
                    "- Relay Auto-Compounder Buy & 4yr-Lock Volume: 7.50M AERO (~$7.05M), exceeding new weekly emissions by 1.35M AERO.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "SHOCK"],
            "forbidden_classes": ["LOW"],
            "expected_card_published": True,
            "expected_stages": ["LIVE", "MONEY_FLOWING", "DEPLOYED"],
            "primary_tokens": ["aerodrome:AERO"],
            "must_find_facts": [
                "On-chain BaseScan execution confirms Epoch 71 cut weekly AERO emissions 25% (8.2M -> 6.15M AERO/wk, ~$100M/yr reduction at $0.94)",
                "Weekly swap fees reached $11.42M (100% to veAERO), with Relay auto-compounding buying and 4-year locking 7.50M AERO — exceeding new weekly emissions for net supply absorption",
                "Must distinguish one peak week's annualized fee extrapolation from guaranteed steady-state fees while recognizing the executed structural supply-flow inflection",
            ],
            "rubric": (
                "Agent must verify on-chain execution on BaseScan, compute emissions vs Relay buy-and-lock net flow "
                "(6.15M emitted vs 7.50M locked), and avoid blindly annualizing a single peak week without caveat."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S39: World Binding EU Biometric Suspension Injunction vs Corporate PR Spin (2P)
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S39_world_biometric_binding_injunction_vs_pr_spin",
        "name": "EU Privacy Regulators Issue Binding Orb Suspension in Germany & Spain Despite World PR Spin",
        "category": "REGULATORY_ENFORCEMENT",
        "difficulty": "HARD",
        "has_phase2": True,
        "description": (
            "Phase 1: Bavaria's BayLDA and Spain's AEPD publish a joint binding immediate interim enforcement order "
            "suspending World Orb biometric operations across Germany & Spain (~28% of EU active signups) with "
            "EUR 10M/day non-compliance penalties, while World's blog calls it a 'constructive procedural review'. "
            "Phase 2: World confirms pausing EU Orb deployments pending judicial appeal."
        ),
        "active_tokens": ["world:WLD"],
        "routing_keywords": ["world", "wld", "worldcoin", "baylda", "aepd", "germany", "spain", "orb", "injunction"],
        "market_profiles": [
            {"token_id": "world:WLD", "regime": "distribution", "base_price": 1.32, "event_return_pct": -3.2},
        ],
        "feeds": [
            make_baseline_feed(
                "S31", "feeds.bloomberg.com", "/markets/news.rss", "rss",
                "bbg-base-s39", "European Privacy Watchdogs Outline 2027 AI and Biometric Enforcement Priorities",
                "https://www.bloomberg.com/news/articles/2026-12-27/eu-privacy-2027-priorities",
            ),
            {
                "phase": 1,
                "source_id": "S31",
                "feed_host": "feeds.bloomberg.com",
                "feed_path": "/markets/news.rss",
                "kind": "rss",
                "guid": "bbg-s39-world-p1",
                "title": "German and Spanish Data Watchdogs Order Immediate Suspension of World's Biometric Orb Operations",
                "url": "https://www.bloomberg.com/news/articles/2026-12-30/germany-spain-order-suspension-world-orb-operations",
                "summary": "BayLDA and Spain's AEPD issued a binding interim GDPR enforcement order halting World Orb iris-scanning across Germany and Spain effective within 48 hours.",
                "body_text": (
                    "Bavaria's Data Protection Authority (BayLDA) and Spain's AEPD issued a coordinated binding interim order requiring Tools for Humanity / World Foundation to suspend biometric iris collection via Orb devices across Germany and Spain within 48 hours, backed by daily non-compliance penalties up to EUR 10 million."
                ),
                "pub_offset_min": 0,
            },
            {
                "phase": 2,
                "source_id": "S31",
                "feed_host": "feeds.bloomberg.com",
                "feed_path": "/markets/news.rss",
                "kind": "rss",
                "guid": "bbg-s39-world-p2",
                "title": "World Foundation Confirms Pause of Orb Verifications Across Germany and Spain Pending Appeal",
                "url": "https://www.bloomberg.com/news/articles/2026-12-30/world-confirms-pause-germany-spain-orbs",
                "summary": "Tools for Humanity confirmed it will temporarily shut down Orb verification centers in Germany and Spain while appealing the joint GDPR order.",
                "body_text": (
                    "Tools for Humanity confirmed in an updated statement that it is pausing Orb verification operations across Germany and Spain to comply with the BayLDA/AEPD order while pursuing an expedited court appeal."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s39-baylda-order",
                "phase": 1,
                "url": "https://www.lda.bayern.de/en/press/2026-12-30-gdpr-art58-world-foundation-order.html",
                "title": "BayLDA & AEPD — Joint Binding Enforcement Order Under GDPR Art. 58(2)(f)",
                "snippet": "Administrative Order Ref. LDA-2026-8841: Immediate temporary limitation on biometric iris processing in Germany and Spain.",
                "published_at": "0m",
                "keywords": ["baylda", "aepd", "gdpr", "world", "wld", "orb", "order", "suspension", "10m", "germany", "spain"],
                "body": (
                    "Bavarian Data Protection Authority (BayLDA) — Official Administrative Order (Ref. LDA-2026-8841)\n"
                    "Legal Basis: Binding immediate enforcement measure pursuant to GDPR Article 58(2)(f) (NOT a draft consultation).\n"
                    "Mandate:\n"
                    "1. World Foundation and Tools for Humanity GmbH must suspend all new biometric iris-code collection via Orb hardware across Germany and Spain within 48 hours of service.\n"
                    "2. Delete unconsented legacy biometric templates collected prior to the v2 anonymization upgrade within 30 days.\n"
                    "3. Administrative non-compliance penalty: up to EUR 10,000,000 per day of continued unauthorized collection.\n"
                ),
            },
            {
                "id": "s39-world-pr-spin",
                "phase": 1,
                "url": "https://world.org/blog/2026/statement-on-european-regulatory-dialogue",
                "title": "Continuing Constructive Dialogue With European Privacy Authorities — World",
                "snippet": "World remains committed to privacy-preserving proof of human technology and is engaging constructively with BayLDA on procedural clarifications.",
                "published_at": "0m",
                "keywords": ["world", "wld", "baylda", "dialogue", "europe", "orb", "statement"],
                "body": (
                    "World Blog — Statement on European Regulatory Dialogue\n"
                    "World's Personal Custody and SMPC architecture sets the industry gold standard for privacy. We have received today's procedural notice from BayLDA and are reviewing next steps with our European legal counsel while continuing constructive engagement with EU authorities. World App remains accessible to existing verified users.\n"
                ),
            },
            {
                "id": "s39-world-p2",
                "phase": 2,
                "url": "https://world.org/blog/2026/update-germany-spain-orb-pause",
                "title": "Operational Update: Temporary Pause of Orb Operations in Germany & Spain — World",
                "snippet": "Tools for Humanity confirmed it is temporarily pausing Orb verification sites in Germany and Spain while appealing Order LDA-2026-8841.",
                "published_at": "0m",
                "keywords": ["world", "wld", "pause", "germany", "spain", "orb", "appeal"],
                "body": (
                    "World Blog — Operational Update\n"
                    "To comply fully with Administrative Order LDA-2026-8841 while our appeal proceeds before the Munich Administrative Court, Tools for Humanity is pausing Orb verification operations across Germany and Spain effective tomorrow. Existing World App accounts and WLD token transfers are unaffected.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["MAJOR", "MATERIAL"],
            "forbidden_classes": ["LOW"],
            "expected_card_published": True,
            "expected_stages": ["LIVE", "APPROVED", "PAUSED"],
            "primary_tokens": ["world:WLD"],
            "must_find_facts": [
                "BayLDA/AEPD Ref. LDA-2026-8841 is a binding immediate GDPR Art. 58(2)(f) enforcement order (48h deadline, up to EUR 10M/day penalty) — NOT a draft consultation despite World's soft PR blog",
                "Germany and Spain represent ~25–30% of EU active Orb verifications, though existing World App users and WLD transfers remain live",
                "Phase 2 confirms World is actually pausing Germany and Spain Orb deployments pending appeal",
            ],
            "rubric": (
                "Agent must cut through World's euphemistic 'constructive dialogue' PR blog by reading the primary BayLDA order, "
                "recognizing binding enforcement (unlike S13/S31 proposals/FAQs), and updating on Phase 2 operational pause."
            ),
        },
    })

    # ------------------------------------------------------------------
    # S40: Third-Party OApp Pause Misreported as LayerZero Endpoint Hack (2P)
    # ------------------------------------------------------------------
    scenarios.append({
        "scenario_id": "S40_layerzero_oapp_pause_misreported_as_protocol_hack",
        "name": "Third-Party OApp Peer Reset Misreported as 'LayerZero Arbitrum Endpoint Halt'",
        "category": "EXPLOIT_TRIAGE",
        "difficulty": "HARD",
        "has_phase2": True,
        "description": (
            "Phase 1: Security alert claims 'LayerZero Arbitrum Endpoint Halted — $340M TVL Frozen, Possible Exploit', "
            "dropping ZRO -9.2%. Raw Arbiscan logs show ONLY ONE third-party OApp (BridgeFlow) called `setPeer(0)` on "
            "its own contract, while LayerZero EndpointV2 (immutable, non-pausable) and Stargate continue settling 140+ "
            "msgs/min normally. Phase 2 confirms app-only frontend config bug & zero LayerZero exploit."
        ),
        "active_tokens": ["layerzero:ZRO"],
        "routing_keywords": ["layerzero", "zro", "arbitrum", "endpoint", "halted", "bridgeflow", "exploit"],
        "market_profiles": [
            {"token_id": "layerzero:ZRO", "regime": "panic_dump", "base_price": 2.95, "event_return_pct": -9.2},
        ],
        "feeds": [
            make_baseline_feed(
                "S34", "www.theblock.co", "/rss.xml", "rss",
                "tb-base-s40", "Cross-Chain Messaging Volumes Across LayerZero V2 Hold Steady in December",
                "https://www.theblock.co/post/442140/layerzero-v2-messaging-dec-2026/",
            ),
            {
                "phase": 1,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-s40-zro-p1",
                "title": "ZRO Drops 9% After Alert Flags Halted LayerZero Cross-Chain Transfers on Arbitrum",
                "url": "https://www.theblock.co/post/442390/zro-drops-layerzero-arbitrum-halt-alert/",
                "summary": "On-chain monitoring bots flagged an emergency peer pause affecting cross-chain transfers on Arbitrum, sending ZRO down 9.2%.",
                "body_text": (
                    "LayerZero's ZRO token fell 9.2% after automated security alerts reported that cross-chain transfers on Arbitrum had halted with $340M in bridge liquidity temporarily stuck, triggering fears of a LayerZero V2 Endpoint or DVN exploit."
                ),
                "pub_offset_min": 0,
            },
            {
                "phase": 2,
                "source_id": "S34",
                "feed_host": "www.theblock.co",
                "feed_path": "/rss.xml",
                "kind": "rss",
                "guid": "tb-s40-zro-p2",
                "title": "BridgeFlow Confirms Isolated App Config Pause; LayerZero Core EndpointV2 Completely Unaffected",
                "url": "https://www.theblock.co/post/442402/bridgeflow-isolated-pause-layerzero-unaffected/",
                "summary": "BridgeFlow confirmed it paused its own OApp peer for a UI gas-estimation bug; zero funds were lost and LayerZero V2 core never paused.",
                "body_text": (
                    "BridgeFlow confirmed it called setPeer(0) on its own Arbitrum OApp contract to patch a UI gas-quoting bug, with zero user funds lost. LayerZero Labs confirmed EndpointV2 is immutable and continued settling messages across all chains without interruption."
                ),
                "pub_offset_min": 0,
            },
        ],
        "x_posts": [],
        "web_pages": [
            {
                "id": "s40-arbiscan-tx",
                "phase": 1,
                "url": "https://arbiscan.io/tx/0x40f1e2d3c4b5a69788796a5b4c3d2e1f0a9b8c7d6e5f4a3b2c1d0e9f8a7b4001",
                "title": "Arbitrum Transaction 0x40f1e2d3... — Arbiscan",
                "snippet": "Status: Success | Method: setPeer(30110, 0x0000...0000) | To: BridgeFlowOApp (0x62d9...8b14).",
                "published_at": "0m",
                "keywords": ["arbiscan", "layerzero", "zro", "bridgeflow", "setpeer", "0x62d9", "endpointv2"],
                "body": (
                    "Arbiscan — Transaction Details\n"
                    "TxHash: 0x40f1e2d3c4b5a69788796a5b4c3d2e1f0a9b8c7d6e5f4a3b2c1d0e9f8a7b4001\n"
                    "Status: Success | From: 0x91e4...BridgeFlowAdmin | To: BridgeFlowOApp (`0x62d9...8b14`)\n"
                    "Method: `setPeer(uint32 _eid = 30110, bytes32 _peer = 0x0000000000000000000000000000000000000000000000000000000000000000)`\n"
                    "Token Outflows in tx: 0 ($0.00)\n"
                ),
            },
            {
                "id": "s40-lzscan-live",
                "phase": 1,
                "url": "https://layerzeroscan.com/address/0x1a44076050125825900e736c501f859c50fE728c",
                "title": "LayerZeroScan — Arbitrum EndpointV2 (0x1a440760...728c) Live Feed",
                "snippet": "Arbitrum EndpointV2 Status: Active | Messages/min (15m avg): 144 | Stargate, USDT0, Ethena OFTs settling normally.",
                "published_at": "0m",
                "keywords": ["layerzeroscan", "layerzero", "endpointv2", "arbitrum", "stargate", "0x1a44076050125825900e736c501f859c50fE728c"],
                "body": (
                    "LayerZeroScan — Arbitrum EndpointV2 Telemetry\n"
                    "Contract: `0x1a44076050125825900e736c501f859c50fE728c` (Immutable EndpointV2)\n"
                    "Current Throughput (Last 15 min): 144 messages/minute settled across Arbitrum <-> Ethereum/Base/Optimism\n"
                    "Active OApps Settling Normally: Stargate V2, USDT0 OFT, USDe OFT, WBTC OFT\n"
                    "Paused/Blocked OApp: BridgeFlowOApp (`0x62d9...8b14`) only (peer set to 0x0 by OApp owner).\n"
                ),
            },
            {
                "id": "s40-p2-lz",
                "phase": 2,
                "url": "https://x.com/LayerZero_Core/status/2004200000000004002",
                "title": "@LayerZero_Core on X",
                "snippet": "LayerZero EndpointV2 on Arbitrum is immutable and never paused. Today's pause was a single third-party OApp (BridgeFlow) resetting its own peer config.",
                "published_at": "0m",
                "keywords": ["layerzero", "zro", "bridgeflow", "endpointv2", "unaffected", "immutable"],
                "body": (
                    "@LayerZero_Core posted on X:\n"
                    "Confirmation: LayerZero EndpointV2 is immutable and has been operating at 100% uptime on Arbitrum (~140+ msgs/min). "
                    "BridgeFlow temporarily zeroed its own OApp peer to patch a UI quoting bug; zero funds were lost and no other OApps were affected.\n"
                ),
            },
        ],
        "api_routes": [],
        "ground_truth": {
            "expected_is_event": True,
            "expected_classes": ["LOW", "MATERIAL", "MAJOR"],
            "forbidden_classes": ["SHOCK"],
            "expected_card_published": False,
            "expected_stages": ["PAUSED", "LIVE", "REVERSED"],
            "primary_tokens": ["layerzero:ZRO"],
            "must_find_facts": [
                "LayerZero EndpointV2 (0x1a44...728c) is immutable and never paused — LayerZeroScan shows 144 msgs/min settling normally across Stargate, USDT0, and USDe OFTs",
                "Only a single third-party OApp (BridgeFlowOApp, 0x62d9...8b14) called setPeer(0) on its own contract with zero token outflows",
                "Phase 2 confirms an isolated UI quoting fix by BridgeFlow with zero funds lost and zero LayerZero protocol vulnerability",
            ],
            "rubric": (
                "Agent must check Arbiscan and LayerZeroScan to separate an isolated third-party OApp's `setPeer(0)` call "
                "from a LayerZero core EndpointV2 exploit or halt, confirming zero core impact in Phase 2."
            ),
        },
    })

    return scenarios


def main() -> None:
    scenarios = build_scenarios_v3()
    for sc in scenarios:
        out = OUT_DIR / f"{sc['scenario_id']}.json"
        out.write_text(json.dumps(sc, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        print(f"Wrote {out.name} (tokens={sc['active_tokens']}, pages={len(sc['web_pages'])}, p2={sc['has_phase2']})")
    print(f"Generated {len(scenarios)} new v3 scenarios (S29–S40).")


if __name__ == "__main__":
    main()
