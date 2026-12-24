# Review of cards and outcomes

`tank review` reads stored records only. It sends no message and calls no model and no external API. A period includes its start and excludes its end.

- `tank review list --since ISO --until ISO [--event-id E] [--limit N] [--after CURSOR]` lists the cards and updates of the period, oldest first. For the next page, pass `next_after` of the answer as `--after`.
- `tank review show EVENT_ID [--version N]` shows the versions of the card of an event: the frozen evidence, the delivery, and how the price really moved until the outlook horizon.
- `tank review label EVENT_ID LABEL --reviewer R [--version N] [--miss-reason REASON] [--notes TEXT]` stores what a person thinks:
  - a card gets CATCH, LATE, FALSE_ALARM or NOISE; without `--version` it is the latest version;
  - an event without a card gets CORRECT_SILENCE, or MISS with a reason.

  Labels are added to `reviews` of the card or the event; none is replaced, the latest counts.
- `tank review metrics --since ISO --until ISO [--checks-file F]` gives S1–S9 (01 PRD). Over a week, together with `review list` and the MISS labels, this is the weekly miss audit (03 §11.5).

## Metrics

Each metric has its value, the number of cases that could be judged, the number that should have been, and the share. Where something is missing the status is UNVERIFIED, also for an empty period; it is never guessed.

- S1: the time from public to known counts the events of S01–S24 that became known in the period and have an EXACT public time; the time from known to sent counts for each event its first ordinary card that was sent, if it was made in the period. Preliminary cards and later versions do not count.
- S2 compares the age with 48 hours. A public time that is known only to the hour or the day counts only if its whole range is on one side.
- S6 counts the token blocks shown on cards. S7 counts MAJOR+ events and leaves out the ones checked as having no secondary beneficiary.
- S8 counts ordinary cards only; preliminary cards are reviewed separately.
- S9 needs intact evidence, a delivery and an explicit check.

S3, S4, S5, S7 and S9 need a person. `--checks-file` names a JSON list; each entry has `event_id`, `reviewer`, `reason`, for a card also `version`, and any of these fields, true or false:

| Field | Metric |
|---|---|
| `state_overstated` | S3 |
| `usd_oi_new_positions` | S4 |
| `accumulation_without_checks` | S5 |
| `secondary_exists`, `secondary_accepted` | S7; the only ones allowed without `version` |
| `reproducible_verdict` | S9 |

Two entries for the same card, or an unknown field, are refused.

## Realized outcome

The outcome is calculated each time `review show` runs and is not stored. It starts at the cutoff of the decision and ends at its best horizon, and uses the frozen entry price and the 1-minute flow bars of the frozen reference market: the return, and the largest move up and down on the way. If a minute of the period is missing or incomplete, the result is UNAVAILABLE with a reason. An outcome whose horizon has not passed is PENDING.

The direction is judged by the return minus frozen beta times the return of BTC, compared with the frozen normal range of the horizon: above it BULLISH, below it BEARISH, inside it NEUTRAL. If beta, the range or the BTC price is not in the frozen evidence, the direction stays open; nothing is estimated from later prices.

Neither outcomes nor checks change a threshold.
