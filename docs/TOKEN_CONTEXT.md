# Token sheets

A token sheet is a research note in Markdown about one token, at most 180 KB. The rows of `tank.token_sheets` are the only copy. Each approved row has a revision, 1, 2, 3 and so on; the highest is the current one. A token without a row has an empty sheet.

- `tank token-context status` lists the tokens and their revisions.
- `tank token-context import TOKEN_ID FILE` stores a file as the next revision.

A session gets the current sheets when it starts, as read-only files `/workspace/token-context/<token_id>.md`, and keeps these revisions to its end. The agent must read the sheets of the affected tokens before it judges what the news means for them.

The agent changes a sheet only with `propose_token_context_edit`:

1. The proposal must name 1 to 10 web pages it relies on (`evidence_urls`). The agent must have read each of them with `fetch_page` in this session. It replaces lines in place: headings and section titles stay, no block gets more lines, and the text grows by at most 1,000 characters. Only an explicit request of the reader allows more.
2. Tank Ops shows the reason in one sentence, a picture of the difference, and two buttons. A proposal whose picture does not fit one Telegram image (360 rows of 110 characters) is refused.
3. Only an administrator of the chat can decide. An approval becomes the next revision. If the sheet has changed since the proposal was made, the proposal becomes STALE and nothing is written.
