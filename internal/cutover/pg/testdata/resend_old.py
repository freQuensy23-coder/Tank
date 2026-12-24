import asyncio
import json
import os
import re
import types

import httpx

from tank.delivery import DeliveryDeferred, DeliveryService
from tank.storage import PostgresRepository
from tank.telegram_inbox import TelegramInbox


async def main():
    sent = []

    def telegram(request):
        method = request.url.path.rsplit("/", 1)[-1]
        if method.startswith("send"):
            body = request.content.decode("utf-8", "replace")
            if request.headers.get("content-type", "").startswith("application/json"):
                body = json.loads(body)
                body = body.get("text") or json.dumps(body, ensure_ascii=False)
            else:
                body = " ".join(re.findall(r"[ -~]*proposal\.", body))
            sent.append(method + " " + body[:60])
        result = {"message_id": 9000 + len(sent), "date": 1, "id": 5, "status": "member", "chat": {"id": 1}}
        return httpx.Response(200, json={"ok": True, "result": result})

    settings = types.SimpleNamespace(
        telegram_token="t", telegram_alerts_chat="-1001", telegram_ops_chat="-1002", ops_progress_enabled=False,
        config_version="test", code_version="test", load_config=lambda name: {},
    )
    failures = []
    repo = await PostgresRepository(os.environ["OLD_DATABASE_URL"]).open()
    try:
        async with httpx.AsyncClient(transport=httpx.MockTransport(telegram)) as http:
            delivery = DeliveryService(repo, settings, http=http)
            inbox = TelegramInbox(repo, settings, http=http)
            questions = []
            for job in await repo.list("ops.jobs", filters={"status": "QUEUED"}, limit=1000):
                payload = job["payload"]
                if payload.get("kind") == "USER_QUESTION":
                    questions.append(payload["question_id"])
                run = {"DELIVER": delivery.deliver, "TELEGRAM_ANSWER": inbox.answer}.get(job["type"])
                if run:
                    try:
                        await run(payload)
                    except DeliveryDeferred:
                        assert payload.get("notice_id", "").startswith("progress_")
                    except Exception as error:
                        failures.append(type(error).__name__ + ": " + str(error))
            incoming = await repo.list("ops.telegram_messages", filters={"status": "RECEIVED"})
    finally:
        await repo.close()
    received = sorted(row["message"]["text"] for row in incoming)
    print(json.dumps({"sent": sorted(sent), "failures": failures, "questions": sorted(questions), "received": received}, ensure_ascii=False))


asyncio.run(main())
