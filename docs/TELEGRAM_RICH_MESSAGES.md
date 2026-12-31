# Telegram message formatting

**Alerts.** An alert is the text of the decision, an empty line and the link `Source`. It is sent with `sendMessage` as HTML. The text of the agent is escaped, never read as HTML or Markdown. The schema of `decide` allows at most 900 characters, so an alert always fits one message and nothing is cut. The sender builds it from the row of `tank.decisions`, also when it tries again. A second message for the same decision cannot exist, because its key in `tank.telegram_messages` is unique.

**Answers.** The agent writes Markdown. Tank turns it into message entities and splits it at Telegram's limit; a heading stays with its text. If Telegram rejects the entities, the same text is sent without them.

**Messages from readers.** Replies and forwarded messages may carry `rich_message` instead of `text`. The receiver turns texts, tables, nested blocks and lists into plain text before it finds the session and passes the question to the agent.

API references, checked 23 October 2026:

- https://core.telegram.org/bots/api#sendmessage
- https://core.telegram.org/bots/api#messageentity
- https://core.telegram.org/bots/api#rich-message-limits

Tests use a scripted Telegram server. How a message looks in a client has to be seen after a deployment.
