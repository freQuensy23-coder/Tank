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

## Replay input packets

`tank replay F-NN` (Technical Design §11.1) reads `<data_dir>/replay/inputs/F-NN.json`. `load_inputs` in `src/tank/replay.py` checks the packet before anything runs.

Required top-level fields:

| Field | Content |
|---|---|
| `cutoff` | The latest instant the replay may see |
| `config_version`, `code_version` | Must equal the versions of the running code |
| `registry` | The registry snapshot; a fresh session requires it to equal the running registry |
| `config` | The configuration snapshots by name (`thresholds`, `semantics`, `dependency_map`, `openma`; a fresh session requires each one present to equal the running file) and the replay inputs below |
| `records` | A list of `{collection, key, available_at, record}` |
| `tool_results` | Captured external results for the captured-tools diagnostic: `{call_id, tool, arguments, available_at, result}`, or `{method, url, status_code, available_at, result}` for an HTTP answer |

`assembled_at` and `input_sha256` (the digest of the packet without this field) are optional. An authored reference packet (`replay_mode` `FIXTURE_REFERENCE_RECONSTRUCTION`) has further fields, checked in `src/tank/fixture_reference.py`.

Replay inputs by mode:

- **Fresh session** (`tank replay`, and `tank bundle reproduce` by default): `config.replay_messages`, the original messages in time order. Without it, the messages come from the `message_log` of the one `ops.agent_sessions` record, or of the one named by `config.replay_source_session_id`. Results of `web_search` and `fetch_page` come from the `ops.tool_calls` records of that session, not from `tool_results`; a reference packet takes them from `tool_results`.
- **Captured tools** (`replay_bundle`, and `tank bundle reproduce --mode captured-tools`): `config.replay_tool_calls`, an ordered list of `{call_id, tool, arguments, context, available_at}`. The arguments follow the current tool schemas.

Market data comes from records of the collection `replay.market_snapshots`. Each holds one complete normalized snapshot, and Market Truth gets it only for its exact `token_id` and `cutoff`. There is no network fallback: a missing snapshot or captured result is an error, and in a reference packet a missing search or page is a tool error to the agent.

### Late receipts

No observation and no end of a bar bucket may be later than the cutoff. A bar with `open_time` needs `interval_s`; only a `mkt.klines_1m` record has a fixed 60 seconds. Market data collected after the cutoff keeps its real receipt times and needs a top-level `assembled_at` at or after all of them. An unlock record collected late also needs `schedule_as_of` no later than the cutoff and `evidence_mode` `HISTORICAL_RECONSTRUCTION` on its row. The output then carries `evidence_mode=HISTORICAL_RECONSTRUCTION` and is not latency evidence. Other records and tool results have no such exception outside a reference packet.

### Outcomes and name maps

Sealed outcomes stay outside the packet; `evaluate_frozen` reads them only after the output is frozen. `prepare_masked_packet` replaces names through a one-to-one map, leaves the original capture unchanged and writes the map outside the replay input directory. The loader refuses a packet that contains outcomes or a private name map. A masked run is a behavior check, not performance evidence.

### Repositories

A replay needs an empty database of its own, given with `--database-url`. It freezes its inputs and output in `<data_dir>/replay/bundles/<sha256 of the packet's canonical JSON>/`. `tank bundle reproduce <sha256>` runs them again and needs a second empty database.
