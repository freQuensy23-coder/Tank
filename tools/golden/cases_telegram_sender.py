import json
from email import message_from_bytes
from email.policy import HTTP
from types import SimpleNamespace

import httpx
from record import NOW

import tank.delivery
from tank.delivery import DeliveryError, DeliveryService
from tank.storage import MemoryRepository
from tank.telegram_inbox import TelegramInbox, utf16_prefix
from tank.util import iso

OUTBOX = "internal/outbox/testdata/golden/requests.jsonl.gz"
CLIENT = "internal/telegram/testdata/golden/client.jsonl.gz"
TOKEN = "1:fake"
ALERTS, OPS = -1001, -1002
PICTURE = b"\x89PNG preview"

tank.delivery.diff_png = lambda token, old, new: PICTURE + "|".join((token, old, new)).encode()


def settings():
    return SimpleNamespace(
        telegram_token=TOKEN, telegram_alerts_chat=ALERTS, telegram_ops_chat=OPS, ops_progress_delay_s=0
    )


def fields_of(request):
    head = b"Content-Type: " + request.headers["content-type"].encode() + b"\r\n\r\n"
    parts = {}
    for part in message_from_bytes(head + request.content, policy=HTTP).iter_parts():
        name = part.get_param("name", header="content-disposition")
        content = part.get_payload(decode=True)
        filename = part.get_filename()
        if filename is None:
            text = content.decode()
            parts[name] = json.loads(text) if name in {"reply_parameters", "reply_markup"} else text
        else:
            parts[name] = {"filename": filename, "type": part.get_content_type(), "content": content}
    return parts


def seen(request):
    path = request.url.path.replace(TOKEN, "TOKEN")
    if request.method == "GET":
        return {"method": "GET", "path": path}
    kind = request.headers["content-type"].split(";")[0]
    body = json.loads(request.content) if kind == "application/json" else fields_of(request)
    return {"method": "POST", "path": path, "type": kind, "body": body}


def transport(requests, answers=()):
    left = list(answers)

    def send(request):
        requests.append(seen(request))
        status, body = left.pop(0) if left else (200, {"ok": True, "result": {"message_id": 42}})
        if isinstance(body, bytes):
            return httpx.Response(status, content=body)
        return httpx.Response(status, json=body)

    return httpx.AsyncClient(transport=httpx.MockTransport(send))


async def delivered(repo, payload, answers=()):
    requests = []
    async with transport(requests, answers) as http:
        await DeliveryService(repo, settings(), http=http).deliver(payload)
    return requests


async def card(text, rich, reply):
    repo = MemoryRepository()
    alert = {"alert_id": "a", "event_id": "e", "decisions": [], "kind": "FULL"}
    if reply is not None:
        await repo.put("out.alerts", "a:1", {**alert, "version": 1, "card_text": "x"}, immutable=True)
        await repo.put(
            "out.deliveries",
            "d",
            {
                "alert_id": "a",
                "version": 1,
                "channel": "telegram:alerts",
                "status": "SENT",
                "attempt": 1,
                "message_ref": str(reply),
                "at": iso(NOW),
            },
            immutable=True,
        )
    row = {**alert, "version": 2, "card_text": text}
    if rich is not None:
        row["rich_message"] = rich
    await repo.put("out.alerts", "a:2", row, immutable=True)
    return await delivered(repo, {"alert_id": "a", "version": 2})


async def notice(text, filename, document):
    repo = MemoryRepository()
    row = {"notice_id": "n", "kind": "HEARTBEAT", "subject_id": "s", "text": text}
    if document is not None:
        row["document"] = {"filename": filename, "text": document}
    await repo.put("out.ops_notices", "n", row, immutable=True)
    return await delivered(repo, {"notice_id": "n"})


async def proposal(sheet, token, before, after, reason):
    repo = MemoryRepository()
    await repo.put(
        "out.ops_notices",
        "n",
        {"notice_id": "n", "kind": "TOKEN_CONTEXT_PROPOSAL", "subject_id": str(sheet), "text": reason},
        immutable=True,
    )
    await repo.put(
        "reg.token_context_proposals",
        str(sheet),
        {
            "proposal_id": str(sheet),
            "token_id": token,
            "old_markdown": before,
            "updated_markdown": after,
            "reason": reason,
        },
    )
    return await delivered(repo, {"notice_id": "n"})


async def item(message, answers):
    repo = MemoryRepository()
    await repo.put(
        "ingest.source_items",
        "i",
        {"item_id": "i", "source_id": "S01", "title": "A < B & 'C'", "url": "https://example.org/a?b=1&c=2"},
    )
    await repo.put(
        "out.ops_notices",
        "n",
        {
            "notice_id": "n",
            "kind": "ITEM_PROGRESS",
            "subject_id": "i",
            "stage": "RECEIVED",
            "reason": "",
            "text": "",
            "format_version": 2,
            "created_at": iso(NOW),
        },
        immutable=True,
    )
    if message is not None:
        from tank.util import sha256

        await repo.put(
            "out.ops_cards",
            sha256({"item_id": "i", "chat_id": str(OPS)}),
            {"item_id": "i", "chat_id": str(OPS), "message_ref": str(message)},
        )
    requests = []
    failure = None
    async with transport(requests, answers) as http:
        try:
            await DeliveryService(repo, settings(), http=http).deliver({"notice_id": "n"})
        except DeliveryError as error:
            failure = {"terminal": error.terminal, "retry_after": error.retry_after}
    cards = await repo.list("out.ops_cards")
    return {"requests": requests, "error": cards[0].get("delivery_error"), "failure": failure}


async def inbox(call, answers=()):
    requests = []
    async with transport(requests, answers) as http:
        result = await call(TelegramInbox(MemoryRepository(), settings(), http=http))
    return requests, result


async def answer(text, entities, reply, answers):
    requests, _ = await inbox(lambda box: box.send(OPS, text, reply, entities=entities), answers)
    return requests


async def file(filename, content, caption, reply):
    requests, _ = await inbox(
        lambda box: box.send_document(OPS, filename, content, caption=caption, reply_to=reply)
    )
    return requests


async def method(name, body, status, response):
    requests, result = await inbox(lambda box: box.call(name, body), [(status, response)])
    return {"requests": requests, "result": result}


async def download(info, status, content):
    requests, result = await inbox(
        lambda box: box.download("f/1"), [(200, {"ok": True, "result": info}), (status, content)]
    )
    return {"requests": requests, "content": result}


async def refused_download(status):
    await inbox(lambda box: box.download("f/1"), [(status, {"ok": False})])


def caption(text):
    return utf16_prefix(text, 1024)


RICH = {
    "blocks": [
        {"type": "paragraph", "text": {"type": "bold", "text": "A <b> & \u2028 \U0001f600"}},
        {"type": "table", "is_bordered": True, "cells": [[{"text": "0", "is_header": True}]]},
    ]
}
CARD = "Fee switch <live> & 'on'\n\n── NOW ──\nWHAT: a > b\nWHY IT MATTERS\nPlain \"text\""
ENTITIES = [
    {"type": "bold", "offset": 0, "length": 2},
    {"type": "pre", "offset": 3, "length": 4, "language": ""},
    {"type": "text_link", "offset": 8, "length": 2, "url": "https://x.y/?a=1&b=<2>"},
]


def cases():
    done = {"ok": True, "result": True}
    for name, rich in (("plain", None), ("rich", RICH), ("empty-rich", {})):
        for reply in (None, 77):
            yield OUTBOX, f"card-{name}-{reply}", card, (CARD, rich, reply)
    yield OUTBOX, "notice", notice, ("Delivery failed: <e>:1 & \"x\" 'y'", None, None)
    yield OUTBOX, "notice-document", notice, ("Ошибки <S01>", "entry-errors.txt", "строка <1>\nстрока & 2\r\n")
    yield OUTBOX, "notice-empty-document-name", notice, ("t", "a b.txt", "x")
    yield OUTBOX, "proposal", proposal, (7, "uniswap:UNI", "## Old\n", "## New\n", "Fees <changed> & grew.")
    yield OUTBOX, "proposal-long-reason", proposal, (8, "uniswap:UNI", "", "## New\n", "Причина 😀 " * 30)
    yield OUTBOX, "notice-odd-document-name", notice, ("t", 'a"b\\c\r\nX-Y: 1\t%.txt', "x")
    not_modified = {"ok": False, "description": "Bad Request: Message is NOT modified: same content"}
    limited = {"ok": False, "description": "Too Many Requests", "parameters": {"retry_after": 20}}
    for message in (None, 55):
        yield OUTBOX, f"item-{message}", item, (message, [])
        for label, status, body in (
            ("not-modified", 400, not_modified),
            ("bad", 400, {"ok": False, "description": "Bad Request: chat not found"}),
            ("forbidden", 403, {"ok": False}),
            ("limited", 429, limited),
            ("down", 503, {"ok": False}),
            ("not-ok", 200, {"ok": False}),
            ("no-json", 502, b"<html>"),
        ):
            yield OUTBOX, f"item-{message}-{label}", item, (message, [(status, body)])
    refused = (400, {"ok": False, "description": "can't parse entities"})
    yield OUTBOX, "answer", answer, ("bo pre  li <", ENTITIES, 5, [])
    yield OUTBOX, "answer-plain", answer, ("a < b & c", [], None, [])
    yield OUTBOX, "answer-refused-formatting", answer, ("bo pre  li", ENTITIES, 5, [refused])
    yield OUTBOX, "answer-refused-text", answer, ("bo", [], 5, [refused])
    yield OUTBOX, "answer-refused-twice", answer, ("bo pre  li", ENTITIES, 5, [refused, refused])
    yield OUTBOX, "answer-limited", answer, ("bo pre  li", ENTITIES, 5, [(429, limited)])
    yield OUTBOX, "file", file, ("report.csv", b"a,b\n\x00\xff", "Отчёт <1>", 5)
    yield OUTBOX, "file-without-caption", file, ("data.unknown", b"", None, None)
    yield OUTBOX, "file-odd-name", file, ('отчёт "май"\r\nX-Y: 1.unknown', b"x", None, 5)
    yield OUTBOX, "file-long-caption", file, ("a.txt", b"x", "x" * 1023 + "\U0001f600", 5)
    updates = {"offset": 12, "timeout": 20, "allowed_updates": ["message", "callback_query"]}
    yield CLIENT, "updates", method, ("getUpdates", updates, 200, {"ok": True, "result": []})
    yield CLIENT, "me", method, ("getMe", {}, 200, {"ok": True, "result": {"id": 777}})
    member = {"chat_id": str(OPS), "user_id": "5"}
    found = {"ok": True, "result": {"status": "administrator", "future_field": {"x": 1}}}
    yield CLIENT, "member", method, ("getChatMember", member, 200, found)
    typing = {"chat_id": OPS, "action": "typing"}
    yield CLIENT, "typing", method, ("sendChatAction", typing, 200, done)
    applied = {"callback_query_id": "77", "text": "Applied: uniswap:UNI"}
    yield CLIENT, "callback", method, ("answerCallbackQuery", applied, 200, done)
    alert = {"callback_query_id": "77", "text": "Invalid token-context action", "show_alert": True}
    yield CLIENT, "callback-alert", method, ("answerCallbackQuery", alert, 200, done)
    clear = {"chat_id": OPS, "message_id": 9, "reply_markup": {"inline_keyboard": []}}
    yield CLIENT, "clear", method, ("editMessageReplyMarkup", clear, 200, done)
    for status in (200, 400, 403, 409, 429, 500, 503):
        body = {"ok": False, "description": "secret", "parameters": {"retry_after": 3}}
        yield CLIENT, f"typing-{status}", method, ("sendChatAction", typing, status, body)
    yield CLIENT, "download", download, ({"file_path": "documents/file 1.pdf", "file_size": 3}, 200, b"abc")
    yield CLIENT, "download-unsized", download, ({"file_path": "photos/a.jpg"}, 200, b"")
    size = 20 * 1024 * 1024 + 1
    yield CLIENT, "download-too-large", download, ({"file_path": "a", "file_size": size}, 200, b"")
    for status in (400, 403):
        yield CLIENT, f"download-refused-{status}", refused_download, (status,)
