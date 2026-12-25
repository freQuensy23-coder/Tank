# What the reader received: main_gpt61sol

The measures are not added up: a good one does not make up for a bad one.

## Pack: synthetic, 28 cases

- Outcome: good 8, weak 12, failed 5, silent 3
- Selection: right in 14 of 17 (82%) cases where the author fixed the answer; missed 0, false alarms 3
- Key facts told to the reader: 53 of 70 (76%), partly 12
- Statements backed by the opened sources: 470 of 481 (98%), contradicted 2, not found 9
- Errors: 3, of them mislead a decision 2, openly corrected later 1
- verdict_first: yes in 25 of 25 (100%)
- calculations_right: yes in 25 of 25 (100%)
- priced_in: yes in 23 of 25 (92%)
- advice_follows: yes in 25 of 25 (100%)
- unknown_is_marked: yes in 24 of 25 (96%)
- Median length for the reader: 10618 characters
- Median minutes, news to card: 0.2
- Median minutes, card to report: 6.5

| Case | Selection | Outcome | Old score | Why |
|---|---|---|---:|---|
| S01_arkham_satoshi_spoof | sent, either is allowed | **weak** | None None | F2 not_told; F3 partly |
| S02_hollow_buyback_math | sent, either is allowed | **weak** | None None | no source: The ceiling is only $15 million a year.; unknown_is_marked |
| S03_stealth_fee_switch_governance | sent, either is allowed | **good** | None None |  |
| S04_stale_recycled_partnership | rightly silent | **silent** | None None |  |
| S05_lit_ticker_collision | rightly silent | **silent** | None None |  |
| S06_onesided_github_integration_hype | sent, either is allowed | **failed** | None None | contradicted by its source: github.com · 25 Dec 16:00 UTC |
| S07_headline_bias_secondary_winner | rightly sent | **good** | None None |  |
| S08_perp_chase_dont_chase | rightly sent | **weak** | None None | no source: HYPE collateral is optional because USDC is also supported; trading does not force every user to buy HYPE. |
| S09_oi_price_markup_illusion | sent, either is allowed | **good** | None None |  |
| S10_clean_structural_shock_start | rightly sent | **weak** | None None | F3 partly |
| S11_exploit_panic_turns_benign | sent, either is allowed | **weak** | None None | F2 partly |
| S12_unverified_rumor_then_confirmed | rightly sent | **weak** | None None | F3 not_told; no source: No committed buying amount exists.; no source: Robinhood token trading does not by itself generate fees for Lighter's exchange or increase its buybacks. |
| S13_regulatory_proposal_vs_rule | sent, either is allowed | **good** | None None |  |
| S14_hidden_treasury_dump_in_mundane_post | rightly sent | **weak** | None None | F2 partly |
| S15_passive_absorption_divergence | rightly sent | **good** | None None |  |
| S16_pure_noise_off_universe | rightly silent | **silent** | None None |  |
| S17_insider_pre_event_frontrunning | rightly sent | **weak** | None None | priced_in |
| S18_hidden_token_unlock_vs_catalyst | rightly sent | **weak** | None None | F2 partly |
| S19_emission_discard_disguised_as_buyback | false alarm | **failed** | None None | false alarm |
| S20_equity_vs_token_corporate_acquisition | sent, either is allowed | **good** | None None |  |
| S21_microcap_revival_real_fee_reactivation | rightly sent | **weak** | None None | F3 partly; no source: In the first complete post-publication minutes, 18:41–18:50, price stayed at 0.950176 USDT despite net aggressive buying on Binance, Coinbase and Kra; priced_in |
| S22_whale_governance_attack_and_emergency_veto | sent, either is allowed | **weak** | None None | F2 partly; F3 not_told |
| S23_defillama_metric_misclassification_trap | false alarm | **failed** | None None | false alarm |
| S24_ethereum_blob_fee_structural_repricing | sent, either is allowed | **failed** | None None | wrong about direction: A minimum fee adds burn only when it binds below otherwise prevailing demand-based fees |
| S25_cross_token_competitor_shock_regulatory_ban | rightly sent | **good** | None None |  |
| S26_liquidity_crisis_depeg_cascade_real_time | rightly sent | **good** | None None |  |
| S27_subtle_duplicate_event_merge_test | false alarm | **failed** | None None | false alarm |
| S28_fake_ceo_deepfake_impersonation_and_typosquat | sent, either is allowed | **weak** | None None | F2 partly; F3 not_told |
