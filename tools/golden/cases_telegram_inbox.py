import mimetypes
from types import SimpleNamespace

import tank.telegram_inbox as inbox
from tank.storage import MemoryRepository

VECTORS = "internal/inbox/testdata/golden/inbox.jsonl.gz"
ALERTS, OPS = -1001, -1002


class Refused(RuntimeError):
    status = 400


class Decisions:
    outcome = None

    def __init__(self, repo, settings):
        self.repo, self.settings = repo, settings

    async def decide(self, proposal, action, *, chat_id, message_id, user_id):
        Decisions.seen.append([proposal, chat_id, message_id, user_id])
        if Decisions.outcome[0] == "refused":
            raise ValueError(Decisions.outcome[1])
        return {"token_id": Decisions.outcome[1]}


inbox.TokenContextService = Decisions


def service(repo=None):
    settings = SimpleNamespace(telegram_token="7:fake", telegram_alerts_chat=ALERTS, telegram_ops_chat=OPS)
    return inbox.TelegramInbox(repo or MemoryRepository(), settings, http=object())


def media(message):
    found = inbox.media(message)
    if found:
        found.pop("kind")
        found["mime"] = str(found["mime"])
    return found


async def card_text(text, rich):
    repo = MemoryRepository()
    alert = {"alert_id": "a", "event_id": "e", "version": 1, "session_id": "s", "card_text": text}
    if rich is not None:
        alert["rich_message"] = rich
    await repo.put("out.alerts", "a:1", alert)
    return (await service(repo).card_target({"alert_id": "a", "version": 1}))["text"] or ""


def own_text(message):
    return inbox.TelegramInbox.message_target({"session_id": "s", "message": message})["text"] or ""


def not_received(status, relevance, stages):
    history = [{"stage": stage} for stage in stages]
    reason, text = inbox.not_received_reason({"relevance": relevance}, history)
    return {"reason": reason, "text": text}


def answer_parts(text, ok):
    parts = (
        inbox.formatted_chunks(text)
        if ok
        else [(part, []) for part in inbox.chunks(text or inbox.FAILED_TEXT)]
    )
    if ok and not text:
        parts = inbox.formatted_chunks(inbox.EMPTY_TEXT)
    return [
        {
            "text": part,
            "entities": [{key: value for key, value in row.items() if value is not None} for row in rows],
        }
        for part, rows in parts
    ]


async def callback(query, member, outcome, refuses_answer):
    calls = []
    Decisions.seen, Decisions.outcome = [], outcome
    receiver = service()

    async def call(method, body):
        kept = {
            "getChatMember": ("chat_id", "user_id"),
            "answerCallbackQuery": ("callback_query_id", "text", "show_alert"),
        }
        names = kept.get(method, ("chat_id", "message_id"))
        calls.append([method, *[str(body[name]) if name in body else "" for name in names]])
        if method == "getChatMember":
            return {"status": member}
        if method == "answerCallbackQuery" and refuses_answer:
            raise Refused("Telegram rejected")
        return {}

    receiver.call = call
    await receiver.token_context_callback(query)
    return {"calls": calls, "decided": [[str(value) for value in row] for row in Decisions.seen]}


def content_type(filename):
    return mimetypes.MimeTypes(filenames=()).guess_type(filename)[0] or "application/octet-stream"


async def delays():
    repo = MemoryRepository()
    row = {"chat_id": "1", "message_id": 2, "status": "RECEIVED"}
    await repo.put("ops.telegram_messages", "1:2", row)
    seen = []
    for _ in range(5):
        await service(repo).defer(row, ValueError("x"), 1000)
        current = await repo.get("ops.telegram_messages", "1:2")
        seen.append([current["status"], current["retry_at"] - 1000])
    return seen


def media_messages():
    document = {
        "file_id": "F",
        "file_unique_id": "U",
        "file_name": "отчёт 1.pdf",
        "mime_type": "application/pdf",
    }
    photo = {"file_id": "P", "file_unique_id": "PU"}
    yield "none", {"text": "x"}
    yield "document", {"document": {**document, "file_size": 12}}
    yield "document wins", {"photo": [photo], "document": document}
    yield "no name", {"document": {"file_id": "F"}}
    yield "empty name", {"document": {**document, "file_name": "", "mime_type": ""}}
    yield "only dots", {"document": {**document, "file_name": "._._"}}
    yield "path in name", {"document": {**document, "file_name": "../../etc/passwd"}}
    yield "long name", {"document": {**document, "file_name": "a" * 200 + ".txt"}}
    yield (
        "largest photo",
        {
            "photo": [
                {**photo, "file_size": 5, "width": 9, "height": 9},
                {**photo, "file_id": "B", "file_size": 50, "width": 1, "height": 1},
                {**photo, "file_id": "C", "file_size": 50, "width": 2, "height": 2},
                {**photo, "file_id": "D", "file_size": 50, "width": 2, "height": 2},
            ]
        },
    )
    yield "photo without sizes", {"photo": [photo, {**photo, "file_id": "Q", "width": 3, "height": 3}]}
    yield "empty photo", {"photo": [], "voice": {"file_id": "V", "file_size": 3, "mime_type": "audio/ogg"}}
    for kind in ("voice", "video", "audio", "animation"):
        yield kind, {kind: {"file_id": "V"}}


def questions():
    files = [
        {"filename": "a.pdf", "size": 3, "path": "/workspace/uploads/5/a.pdf"},
        {"filename": "b.txt", "size": 0},
    ]
    card = {"kind": "CARD", "text": "Карточка"}
    ops = {"kind": "OPS_CARD", "item_id": "item_1", "text": "Материал"}
    yield "plain", {"reference": card, "text": "Почему?"}
    yield "item", {"reference": ops, "text": "Почему?"}
    yield "files", {"reference": card, "text": "Смотри", "attachments": files}
    yield "only files", {"reference": card, "text": "", "attachments": files[:1]}
    yield "no reference", {"reference": {"kind": "CARD", "text": None}, "text": "?"}
    yield "long reference", {"reference": {"kind": "CARD", "text": "😀я" * 700}, "text": "?"}


def queries():
    base = {
        "id": "cb",
        "data": "tc:approve:3",
        "from": {"id": 9},
        "message": {"message_id": 4, "chat": {"id": OPS}},
    }
    alerts = {"message_id": 4, "chat": {"id": ALERTS}}
    applied, refused = ["applied", "HYPE"], ["refused", "This proposal has already been decided"]
    yield "applied", (base, "administrator", applied, False)
    yield "agree by creator", ({**base, "data": "tc:agree:3"}, "creator", applied, False)
    yield "refused callback answer", (base, "administrator", applied, True)
    yield "refused", (base, "administrator", refused, False)
    yield "long refusal", (base, "administrator", ["refused", "й" * 300], False)
    yield "member", (base, "member", applied, False)
    yield "alerts chat", ({**base, "message": alerts}, "creator", applied, False)
    yield "no message", ({key: base[key] for key in ("id", "data", "from")}, "creator", applied, False)
    yield "no user", ({key: base[key] for key in ("id", "data", "message")}, "creator", applied, False)
    for data in ("", "other", "tc", "tc:", "tc:approve", "tc:reject:3"):
        yield f"data {data!r}", ({**base, "data": data}, "creator", applied, False)


def names():
    known = sorted(mimetypes.MimeTypes(filenames=()).types_map[True])
    yield from ("file" + extension for extension in known)
    yield from (
        "a",
        "",
        ".txt",
        "..txt",
        "a.",
        "A.PDF",
        "a.tar.gz",
        "a.tgz",
        "a.TGZ",
        "a.svgz",
        "a.txt.gz",
        "a.txt.GZ",
        "a.gz",
        ".gz",
        "a.csv.Z",
        "a.csv.z",
        "a.txt.xz",
        "a.txt.br",
        "a.tbz2",
        "отчёт.csv",
        "a b.png",
        "a.unknown",
    )


def cases():
    for name, message in media_messages():
        yield VECTORS, "media " + name, media, [{"message_id": 77, **message}]
    for name, question in questions():
        yield VECTORS, "question " + name, inbox.question_message, [question]
    rich = {
        "blocks": [{"type": "paragraph", "text": ["Рост ", {"type": "bold", "text": "HYPE"}, "\n сейчас"]}]
    }
    for name, text, message in (
        ("text", "Заголовок\n\nВход: 1 < 2 & 3\n  конец", None),
        ("links", "См. https://example.com/a?b=1&c=2 и &lt;b&gt;", None),
        ("rich", "другое", rich),
        ("empty rich", "**Текст** `код`", {}),
        ("empty", "", None),
    ):
        yield VECTORS, "card " + name, card_text, [text, message]
    for name, message in (
        ("text", {"text": " Вопрос\nдва "}),
        ("caption", {"caption": "подпись", "document": {"file_id": "F", "file_name": "a.pdf"}}),
        ("file", {"document": {"file_id": "F", "file_name": "a.pdf"}}),
        ("nothing", {}),
    ):
        yield VECTORS, "own " + name, own_text, [{"message_id": 77, **message}]
    for status, relevance, stages in (
        ("FILTERED_OUT", {"decision": "SKIP"}, []),
        ("NEW", None, []),
        ("NEW", None, ["RECEIVED", "AGENT_QUEUED"]),
        ("FAILED", None, ["RECEIVED", "PROCESSING_FAILED"]),
        ("EXPIRED", None, ["PROCESSING_EXPIRED"]),
        ("DONE", None, ["AGENT_ACCEPTED"]),
        ("WITH_AGENT", None, ["AGENT_ACCEPTED", "PROCESSING_FAILED"]),
    ):
        yield VECTORS, f"reason {status} {len(stages)}", not_received, [status, relevance, stages]
    for name, text, ok in (
        ("plain", "Ответ", True),
        ("markdown", "**Да**, `x` и [ссылка](https://example.com)\n\n- раз\n- два", True),
        ("long", "Абзац **жирный** 😀 текст.\n\n" * 400, True),
        ("empty", "", True),
        ("failure", "Сессия **закрыта**", False),
        ("empty failure", "", False),
        ("long failure", "строка 😀\n" * 900, False),
    ):
        yield VECTORS, "answer " + name, answer_parts, [text, ok]
    for name, arguments in queries():
        yield VECTORS, "callback " + name, callback, list(arguments)
    for name in names():
        yield VECTORS, f"type {name!r}", content_type, [name]
    yield VECTORS, "delays", delays, []
