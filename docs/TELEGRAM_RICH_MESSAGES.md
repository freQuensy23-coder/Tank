# Telegram card formatting

A new card is one short text message, about five lines: the header with the level, the tokens, the type of source and, for old news, its age in days; what happened; why it matters; "Not confirmed" when there is something; the last line with the link to the source, its time and "deep report in about 30 minutes". It is sent with `sendMessage` as HTML with a bold header and the source as a link. Texts of the agent are escaped, never read as HTML or Markdown. An update has the same shape, starts with `UPDATE` and promises no report.

`report_event` stores the finished message in `tank.cards.body` as plain text, which is also used when a reader asks about it. Cards of earlier releases keep their `rich_message` blocks; one that still waits is sent with `sendRichMessage`. The sender sends exactly this content, also when it tries again. A second message for the same version cannot exist, because its key in `tank.telegram_messages` is unique.

The schema of `report_event` caps every text of a card, so a card always fits one message. Nothing is cut.

Replies and forwarded messages may carry `rich_message` instead of `text`. The receiver turns texts, tables, nested blocks and lists into plain text before it looks for the card and passes the question to the agent.

API references, checked 23 October 2026:

- https://core.telegram.org/bots/api#sendrichmessage
- https://core.telegram.org/bots/api#inputrichblocktable
- https://core.telegram.org/bots/api#richblocktablecell
- https://core.telegram.org/bots/api#rich-message-limits

Tests use a scripted Telegram server. How a card looks in a client has to be seen after a deployment.
