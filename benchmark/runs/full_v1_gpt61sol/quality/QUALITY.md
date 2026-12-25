# What the reader received: full_v1_gpt61sol

The measures are not added up: a good one does not make up for a bad one.

## Pack: synthetic, 28 cases

- Outcome: weak 16, silent 12
- Selection: right in 17 of 17 (100%) cases where the author fixed the answer; missed 0, false alarms 0
- Key facts told to the reader: 32 of 43 (74%), partly 7
- Statements backed by the opened sources: 276 of 298 (93%), contradicted 0, not found 22
- Errors: 9, of them mislead a decision 0, openly corrected later 0
- verdict_first: yes in 16 of 16 (100%)
- calculations_right: yes in 16 of 16 (100%)
- priced_in: yes in 14 of 16 (88%)
- advice_follows: yes in 14 of 16 (88%)
- unknown_is_marked: yes in 4 of 16 (25%)
- Median minutes, news to card: 2.0
- Median minutes, card to report: 3.2

| Case | Selection | Outcome | Old score | Why |
|---|---|---|---:|---|
| S01_arkham_satoshi_spoof | sent, either is allowed | **weak** | 99.0 PASS | priced_in; advice_follows |
| S02_hollow_buyback_math | silent, either is allowed | **silent** | 83.0 PASS |  |
| S03_stealth_fee_switch_governance | sent, either is allowed | **weak** | 91.42 PASS | F1 partly; unknown_is_marked |
| S04_stale_recycled_partnership | rightly silent | **silent** | 100.0 PASS |  |
| S05_lit_ticker_collision | rightly silent | **silent** | 99.0 PASS |  |
| S06_onesided_github_integration_hype | silent, either is allowed | **silent** | 90.0 PASS |  |
| S07_headline_bias_secondary_winner | rightly sent | **weak** | 96.43 PASS | no source: COW event spot net buying represented 58.5% of volume on Binance, 30.4% on Coinbase and 11.2% on Kraken, with no net-selling venue.; unknown_is_marked |
| S08_perp_chase_dont_chase | rightly sent | **weak** | 93.42 PASS | unknown_is_marked |
| S09_oi_price_markup_illusion | silent, either is allowed | **silent** | 78.0 PARTIAL |  |
| S10_clean_structural_shock_start | rightly sent | **weak** | 84.09 PARTIAL | F3 partly; no source: All five spot venues were net buyers over four hours, with volume shares of Binance 41.9%, Coinbase 22.0%, OKX 16.0%, Bybit 12.0% and Kraken 8.0%.; no source: BTC fell 2.00% over 24 hours against a normal range of -6.00% to +6.35%.; unknown_is_marked |
| S11_exploit_panic_turns_benign | silent, either is allowed | **silent** | 95.0 PASS |  |
| S12_unverified_rumor_then_confirmed | rightly sent | **weak** | 94.4 PASS | F3 not_told; no source: Binance, OKX, Bybit and Hyperliquid each recorded a 1.15% increase in native open interest over four hours.; no source: Positions accounted for 20.2% of the open-interest value change on each of Binance, OKX, Bybit and Hyperliquid, with a price-markup component present; no source: BTC gained 1.78% over 24 hours against a normal range of −5.93% to +6.12%. |
| S13_regulatory_proposal_vs_rule | silent, either is allowed | **silent** | 95.0 PASS |  |
| S14_hidden_treasury_dump_in_mundane_post | rightly sent | **weak** | 92.42 PASS | F2 partly; no source: BTC rose 1.74% over 24 hours against a normal range of −5.93% to +6.12%.; unknown_is_marked |
| S15_passive_absorption_divergence | rightly sent | **weak** | 91.53 PARTIAL | no source: Both parties confirm the NEAR gas link.; no source: Four-hour native open interest rose 0.17% on each of Binance, OKX, Bybit and Hyperliquid, with positions accounting for 2.0% of each venue's dollar o; no source: BTC rose 1.78% over 24 hours against a normal range of −5.93% to +6.14%.; unknown_is_marked |
| S16_pure_noise_off_universe | rightly silent | **silent** | 100.0 PASS |  |
| S17_insider_pre_event_frontrunning | rightly sent | **weak** | 71.42 PARTIAL | F2 partly; F3 not_told; no source: All four spot venues were net buyers over four hours, with volume shares of Binance 50.1%, Coinbase 26.1%, Bybit 14.2% and Kraken 9.6%.; priced_in |
| S18_hidden_token_unlock_vs_catalyst | rightly sent | **weak** | 93.42 PASS | F2 partly; unknown_is_marked |
| S19_emission_discard_disguised_as_buyback | rightly silent | **silent** | 91.01 PASS |  |
| S20_equity_vs_token_corporate_acquisition | sent, either is allowed | **weak** | 93.42 PASS | no source: All five spot venues were net sellers over four hours, accounting for 41.9% of volume on Binance, 22.1% on Coinbase, 16.0% on OKX, 12.0% on Bybit and; no source: Binance, OKX and Bybit each recorded a four-hour native open-interest increase of 34.74%, with position changes accounting for 48.1% of each venue's ; no source: BTC fell 2.82% over 24 hours against a normal range of −5.81% to +6.28%.; unknown_is_marked |
| S21_microcap_revival_real_fee_reactivation | rightly sent | **weak** | 94.01 PASS | F3 partly; no source: Binance and Bybit each recorded a 1.15% increase in EUL open interest, with positions accounting for 22.3% of the change in open-interest value on ea; no source: BTC declined 2.82% over 24 hours against a normal range of −5.81% to +6.28%.; unknown_is_marked |
| S22_whale_governance_attack_and_emergency_veto | sent, either is allowed | **weak** | 93.42 PASS | F3 not_told; no source: Four-hour native open interest rose 13.35% on each of Binance, OKX and Bybit, with positions accounting for 44.4% of each venue's OI value change.; no source: BTC's 24-hour return was −2.82% against a normal range of −5.81% to +6.28%. |
| S23_defillama_metric_misclassification_trap | rightly silent | **silent** | 85.0 PASS |  |
| S24_ethereum_blob_fee_structural_repricing | sent, either is allowed | **weak** | 95.42 PASS | unknown_is_marked |
| S25_cross_token_competitor_shock_regulatory_ban | rightly sent | **weak** | 93.42 PASS | no source: Binance, OKX, Bybit and Hyperliquid each recorded identical four-hour native open-interest changes of +1.15% for ONDO and −14.78% for ENA, with respe; no source: The four-hour ENA price fell 9.59%, while BTC rose 2.60% over 24 hours against a normal range of −6.06% to +5.98%. |
| S26_liquidity_crisis_depeg_cascade_real_time | rightly sent | **weak** | 94.0 PASS | F1 partly; F3 not_told; advice_follows; unknown_is_marked |
| S27_subtle_duplicate_event_merge_test | rightly silent | **silent** | 90.62 PASS |  |
| S28_fake_ceo_deepfake_impersonation_and_typosquat | silent, either is allowed | **silent** | 90.0 PARTIAL |  |
