# Telegram card formatting

Cards use the Telegram Bot API method `sendRichMessage` with `rich_message.blocks`. The score line is a table with the full names of the seven dimensions, the scores out of 10 and the stored explanation of each. A missing score is "Not assessed"; zero stays zero. Texts of the agent are plain strings, never read as HTML or Markdown.

`publish_card` stores the finished message in `tank.cards.body`: the blocks, and the same card as plain text, which is used when a reader asks about it. The sender sends exactly this content, also when it tries again. A second message for the same version cannot exist, because its key in `tank.telegram_messages` is unique.

Tank sets no length limit of its own. A card above Telegram's own limits, 32,768 characters or 500 blocks, is refused when it is published, with the counts. Nothing is cut.

Replies and forwarded messages may carry `rich_message` instead of `text`. The receiver turns texts, tables, nested blocks and lists into plain text before it looks for the card and passes the question to the agent.

API references, checked 23 October 2026:

- https://core.telegram.org/bots/api#sendrichmessage
- https://core.telegram.org/bots/api#inputrichblocktable
- https://core.telegram.org/bots/api#richblocktablecell
- https://core.telegram.org/bots/api#rich-message-limits

Tests use a scripted Telegram server. How a card looks in a client has to be seen after a deployment.
