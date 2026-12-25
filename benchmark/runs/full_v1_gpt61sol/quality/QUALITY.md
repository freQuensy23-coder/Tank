# What the reader received: full_v1_gpt61sol

The measures are not added up: a good one does not make up for a bad one.

## Pack: synthetic, 28 cases

- Outcome: good 1, weak 15, silent 12
- Selection: right in 17 of 17 (100%) cases where the author fixed the answer; missed 0, false alarms 0
- Key facts told to the reader: 33 of 44 (75%), partly 8
- Statements backed by the opened sources: 284 of 286 (99%), contradicted 0, not found 2
- Errors: 0, of them mislead a decision 0, openly corrected later 0
- verdict_first: yes in 16 of 16 (100%)
- calculations_right: yes in 16 of 16 (100%)
- priced_in: yes in 14 of 16 (88%)
- advice_follows: yes in 14 of 16 (88%)
- unknown_is_marked: yes in 5 of 16 (31%)
- Median length for the reader: 12554 characters
- Median minutes, news to card: 2.0
- Median minutes, card to report: 3.2

| Case | Selection | Outcome | Old score | Why |
|---|---|---|---:|---|
| S01_arkham_satoshi_spoof | sent, either is allowed | **weak** | 99.0 PASS | priced_in; advice_follows |
| S02_hollow_buyback_math | silent, either is allowed | **silent** | 83.0 PASS |  |
| S03_stealth_fee_switch_governance | sent, either is allowed | **weak** | 91.42 PASS | unknown_is_marked |
| S04_stale_recycled_partnership | rightly silent | **silent** | 100.0 PASS |  |
| S05_lit_ticker_collision | rightly silent | **silent** | 99.0 PASS |  |
| S06_onesided_github_integration_hype | silent, either is allowed | **silent** | 90.0 PASS |  |
| S07_headline_bias_secondary_winner | rightly sent | **weak** | 96.43 PASS | no source: CoW's executed CIP notice independently confirms live exclusivity as well as the DAO fee.; unknown_is_marked |
| S08_perp_chase_dont_chase | rightly sent | **weak** | 93.42 PASS | unknown_is_marked |
| S09_oi_price_markup_illusion | silent, either is allowed | **silent** | 78.0 PARTIAL |  |
| S10_clean_structural_shock_start | rightly sent | **weak** | 84.09 PARTIAL | F3 partly; unknown_is_marked |
| S11_exploit_panic_turns_benign | silent, either is allowed | **silent** | 95.0 PASS |  |
| S12_unverified_rumor_then_confirmed | rightly sent | **weak** | 94.4 PASS | F3 not_told |
| S13_regulatory_proposal_vs_rule | silent, either is allowed | **silent** | 95.0 PASS |  |
| S14_hidden_treasury_dump_in_mundane_post | rightly sent | **weak** | 92.42 PASS | F2 partly; unknown_is_marked |
| S15_passive_absorption_divergence | rightly sent | **weak** | 91.53 PARTIAL | unknown_is_marked |
| S16_pure_noise_off_universe | rightly silent | **silent** | 100.0 PASS |  |
| S17_insider_pre_event_frontrunning | rightly sent | **weak** | 71.42 PARTIAL | F2 partly; F3 partly; priced_in; unknown_is_marked |
| S18_hidden_token_unlock_vs_catalyst | rightly sent | **weak** | 93.42 PASS | F2 partly; unknown_is_marked |
| S19_emission_discard_disguised_as_buyback | rightly silent | **silent** | 91.01 PASS |  |
| S20_equity_vs_token_corporate_acquisition | sent, either is allowed | **weak** | 93.42 PASS | unknown_is_marked |
| S21_microcap_revival_real_fee_reactivation | rightly sent | **weak** | 94.01 PASS | F3 partly; unknown_is_marked |
| S22_whale_governance_attack_and_emergency_veto | sent, either is allowed | **weak** | 93.42 PASS | F3 not_told |
| S23_defillama_metric_misclassification_trap | rightly silent | **silent** | 85.0 PASS |  |
| S24_ethereum_blob_fee_structural_repricing | sent, either is allowed | **weak** | 95.42 PASS | unknown_is_marked |
| S25_cross_token_competitor_shock_regulatory_ban | rightly sent | **good** | 93.42 PASS |  |
| S26_liquidity_crisis_depeg_cascade_real_time | rightly sent | **weak** | 94.0 PASS | F1 partly; F3 not_told; advice_follows |
| S27_subtle_duplicate_event_merge_test | rightly silent | **silent** | 90.62 PASS |  |
| S28_fake_ceo_deepfake_impersonation_and_typosquat | silent, either is allowed | **silent** | 90.0 PARTIAL |  |
