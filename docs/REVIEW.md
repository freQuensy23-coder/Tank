# Review of cards

`tank review` reads stored records only. It sends no message and calls no model and no external API. A period includes its start and excludes its end.

- `tank review list --since ISO --until ISO [--event-id E] [--limit N] [--after CURSOR]` lists the cards and updates of the period, oldest first. For the next page, pass `next_after` of the answer as `--after`.
- `tank review show EVENT_ID [--version N]` shows the versions of the card of an event: the frozen evidence, the delivery, and labels where a row has them.

What the reviewer checks every day and every week is in 03 §11.5. Tank computes no metrics, no outcomes and no verdicts, and stores no labels.
