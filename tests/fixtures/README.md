# Test fixtures

Retained inputs for the Python tests. Do not edit or regenerate the payloads: tests and manifests bind many of them by SHA256.

## Files the tests read

| Path | Read by |
|---|---|
| `manifest.json` | `test_fixture_reference.py` (cutoff literals of the replay cases) |
| `authoritative-definitions-v1.json` | `test_fixture_reference.py` |
| `retained-market/` | Market captures. `scripts/ci/stage_retained_fixtures.py` checks and unpacks them into `fixture_check/data` for `test_truth.py` and `test_truth_oi_sql.py` |
| `supplementary-sources/` | Source captures. Its `stage.py` unpacks them for the Anchorage, DTCC and Uniswap source tests |
| `s13-cms-recovery/`, `s22-paxos-newsroom/`, `treasury-authored/` | `test_source_cms_recovery.py`, `test_source_paxos_newsroom.py`, `test_source_treasury_authored.py` |
| `openma/` | `test_agents_openma_codec.py` |
| `telegram-near-answer.md` | `test_telegram_answer_markdown.py` |

## Replay evidence

`manifest.json` lists the 27 replay cases F-01 to F-27 with their assertions from Technical Design §11.3 and the evidence recorded for each. Most of the evidence files it references are not in the tree, and no test runs the acceptance check over this manifest. A manifest entry does not mean that its case passed.

`tests/fixture_acceptance.py` is the evaluator for completed replay runs. `test_fixture_acceptance_controls.py` tests it on small synthetic inputs only, so a pass there says nothing about the historical cases.

`components/`, `history/`, `market/`, `authoritative-definitions-v2.json` and `assertion_audit_history.json` are retained records that no test reads.
