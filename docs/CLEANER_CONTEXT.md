# What the model sees, and record IDs

The agent reads text and writes record IDs. An earlier design let it cite records by their description, which broke when a description changed. A description is not an identity, so the model names records by ID and Tank checks every ID. The code is `internal/agent/modelctx` and `internal/toolargs`.

1. **What Tank sends is text.** Messages and tool results carry no record IDs, hashes, versions or storage paths, with one exception: open events are listed with their `event_key` (`EVT-…`), in the brief of a new item and in `list_open_events`, because `same_as` and `merge_into` need it and the sandbox starts too slowly for a first card. An object of the registry is shown as `Name · key`: `World (WLD) · world:WLD`, `binance SPOT BTCUSDT · binance:spot:BTCUSDT`, `Venue instrument lists · S14`. A Market Truth record is too large for this; `get_market_truth` writes it to `/workspace/market_truth/` and answers with the path and the headline fields.
2. **An argument that points at a stored record takes its ID:** `event_id`, `same_as`, `item_id`, `cond_id`; `cond_id` is a `watch_id`. The sources of `report_event` are named by URL and quote. An object of the registry takes its key: `token_id`, `token_ids`, `entity_id`, `instrument_id`, `source_id`.
3. **The model finds IDs itself** with read-only SQL in its container. The data guide of the skill `tank-data`, «Finding record IDs for tool arguments», gives the queries. Registry keys come from the text.
4. **What is obvious stays implicit:** the current event, and the incoming item for `report_event` and `get_item`. An explicit ID is accepted only where another record is meant.
5. **What the model writes itself is text:** statements, verdicts, reports, queries, URLs, names outside the registry. It must not contain record IDs.
6. **Tank checks every ID:** it exists, has the expected kind, and is in the scope of the tool: conditions of the current event, an open other event for `merge_into` and `same_as`. A refusal names the argument and the heading of the guide that helps. Tank never turns a description into a record. A name that the registry knows is refused, and its key asked for; another name is kept as `UNRESOLVED:<name>`.

The public schema of every tool is in `config/skills/tank-event-analyst/tools.json`; arguments are checked against it before anything else happens. `tank.agent_messages` keeps exactly what the model wrote.

Skills and instructions are the current ones at every turn. The hash over them is `prompt_version` and is stored with every session and card, so every edit of `config/skills` changes it.
