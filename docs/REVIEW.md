# Review of decisions

`tank review list` reads stored records only. It sends no message and calls no model and no external API. It lists the decisions of the agent, oldest first: the story, the article or date, sent or not, the text and its source, the reason, and the delivery of the alert.

`tank review list --since ISO --until ISO [--event-id E] [--sent=true|false] [--limit N] [--after CURSOR]`

- A period includes its start and excludes its end.
- `--event-id` keeps one story. `--sent=true` keeps the decisions to send, `--sent=false` the others.
- A page has at most 10,000 rows. For the next one, pass `next_after` of the answer as `--after`: the time and the ID of the last decision.

What the reviewer checks every day and every week is in 03 §11.5. Tank computes no metrics, no outcomes and no verdicts, and stores no labels.
