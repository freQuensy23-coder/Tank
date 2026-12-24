import json
from types import SimpleNamespace

import httpx

from tank.delivery import DeliveryService
from tank.storage import MemoryRepository
from tank.telegram_inbox import TelegramInbox, closed_reason, media, question_id_for

QUESTIONS = "internal/cutover/pg/testdata/golden/questions.jsonl.gz"
SETTINGS = SimpleNamespace(
    telegram_token="t", telegram_alerts_chat="-1001", telegram_ops_chat="-1002", ops_progress_enabled=False
)
AT = "2026-12-23T12:00:00Z"


def telegram(sent):
    def answer(request):
        sent.append(json.loads(request.content))
        result = {"message_id": 700 + len(sent), "date": 5}
        if sent[-1].get("reply_parameters"):
            result["reply_to_message"] = {"message_id": sent[-1]["reply_parameters"]["message_id"]}
        return httpx.Response(200, json={"ok": True, "result": result})

    return httpx.AsyncClient(transport=httpx.MockTransport(answer))


async def answer_parts(question, begun):
    sent, repo = [], MemoryRepository()
    question = {"question_id": "q", "session_id": "s", "chat_id": "5", "reply_to_message_id": 9, **question}
    await repo.put("out.user_questions", "q", question)
    if begun:
        row = {"question_id": "q", "channel": "telegram:answer", "purpose": "ANSWER", "chunk": 99, "status": "FAILED", "at": AT}
        await repo.put("out.deliveries", "d", row)
    async with telegram(sent) as http:
        await TelegramInbox(repo, SETTINGS, http=http).answer({"question_id": "q"})
    return [{"text": body["text"], "entities": body.get("entities") or []} for body in sent]


async def sent_delivery(alert, replied):
    sent, repo = [], MemoryRepository()
    await repo.put("out.alerts", "a:2", alert)
    if replied:
        first = {"alert_id": "a", "event_id": "e", "version": 1, "kind": "FULL", "card_text": "One"}
        await repo.put("out.alerts", "a:1", first)
        row = {"alert_id": "a", "version": 1, "channel": "telegram:alerts", "status": "SENT", "message_ref": "44", "at": AT}
        await repo.put("out.deliveries", "d", {**row, "attempt": 1})
    async with telegram(sent) as http:
        await DeliveryService(repo, SETTINGS, http=http).deliver(
            {"alert_id": "a", "version": 2, "channel": "telegram:alerts"}
        )
    rows = await repo.list("out.deliveries", filters={"version": 2, "status": "SENT"})
    return {**rows[0], "telegram_date": None}


def cases():
    for index, (chat, message) in enumerate([("77", 5), (-1001234567890, 1), (0, 0), ("@name", 2**40)]):
        yield QUESTIONS, f"id-{index}", question_id_for, (chat, message)
    size = {"file_id": "p", "width": 10, "height": 10}
    messages = [
        {},
        {"document": {"file_id": "d", "file_name": "Отчёт 1.pdf", "mime_type": "application/pdf", "file_size": 7}},
        {"document": {"file_id": "d", "file_unique_id": "u", "file_name": "Отчёт"}},
        {"document": {"file_id": "d", "file_name": "a" * 200 + ".txt"}},
        {"photo": [size, {**size, "file_id": "wide", "width": 90}, {**size, "file_id": "same", "width": 90}]},
        {"photo": [{**size, "file_size": 9}, {**size, "file_id": "big", "file_size": 90}], "video": {"file_id": "v"}},
        {"photo": [], "voice": {"file_id": "v", "file_size": None}},
        {"video": {"file_id": "v", "mime_type": ""}},
        {"animation": {"file_id": "v", "file_name": "../x y.gif"}},
        {"audio": {"file_id": "v", "file_name": ""}},
    ]
    for index, message in enumerate(messages):
        yield QUESTIONS, f"media-{index}", media, ({"message_id": 31, **message},)
    ended = {"status": "ENDED"}
    sessions = [
        None, {"replay_run_id": "r", "status": "OPEN"}, {"status": "OPEN"}, {"status": "FAILED"}, ended,
        {**ended, "archive_reason": "MANUAL"}, {"status": "OPEN", "archived_at": AT},
        {"status": "OPEN", "remote_state": {"archived_at": AT}}, {"status": "OPEN", "remote_state": {"status": "terminated"}},
        {**ended, "termination_receipt": {"id": 1}}, {**ended, "archive_reason": "RETENTION"},
    ] + [{**ended, "archive_reason": "RETENTION", "archive_keep_days": days} for days in (0, 1, 2, 7, 11, 21, 111, 121)]
    for index, session in enumerate(sessions):
        yield QUESTIONS, f"closed-{index}", closed_reason, (session,)
    questions = [
        {"answer_status": "ANSWERED", "answer_text": "**Bold** & _it_ `x` [l](https://a.example)"},
        {"answer_status": "ANSWERED", "answer_text": None},
        {"answer_status": "ANSWERED", "answer_text": ("Line \U0001f600 text\n" * 700).strip()},
        {"answer_status": "ANSWERED", "answer_text": "x" * 5000},
        {"answer_status": "FAILED"}, {"answer_status": "FAILED", "reason_text": "Because"}, {"answer_status": "NO_SESSION"},
        {"answer_status": "TERMINATED"}, {"answer_status": "ARCHIVED"},
        {"answer_status": "ANSWERED", "answer_text": "**a**", "answer_delivery_plan": [
            {"text": "a", "entities": [{"type": "bold", "offset": 0, "length": 1}]}, {"text": "b", "entities": []}]},
    ]
    for index, question in enumerate(questions):
        for begun in (False, True):
            yield QUESTIONS, f"answer-{index}-{begun}", answer_parts, (question, begun)
    alert = {"alert_id": "a", "event_id": "e", "version": 2, "kind": "FULL", "card_text": "Two"}
    stamp = {"generated_at": AT, "generated_at_prec": "COLLECTION_ONLY", "generated_at_prec_reason": None}
    for index, more in enumerate([{}, stamp, {**stamp, "delivery_not_before": AT, "delivery_not_before_prec": "COLLECTION_ONLY"}]):
        for replied in (False, True):
            yield QUESTIONS, f"sent-{index}-{replied}", sent_delivery, ({**alert, **more}, replied)
