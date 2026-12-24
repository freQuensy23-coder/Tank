import base64
import json
import logging
import random
import re
import tempfile
import time
from datetime import UTC, datetime
from pathlib import Path
from types import SimpleNamespace

import httpx

from tank import codex_gateway
from tank.codex_gateway import TOKEN_URL, CodexGateway, _claims, _Redactor

DIRECTORY = "internal/codexgw/testdata/golden/"
ROOT = Path(__file__).resolve().parents[2]
KEY = "FAKE-internal key/1"
BEARER = ["Authorization", "Bearer " + KEY]
LATER = 4102444800
NOW = int(datetime(2026, 12, 24, tzinfo=UTC).timestamp())
SKIPPED = {"date", "server", "content-length", "transfer-encoding", "connection"}
FAILURES = {
    "ConnectError": httpx.ConnectError,
    "ConnectTimeout": httpx.ConnectTimeout,
    "ReadError": httpx.ReadError,
    "ReadTimeout": httpx.ReadTimeout,
    "RemoteProtocolError": httpx.RemoteProtocolError,
    "DecodingError": httpx.DecodingError,
    "RuntimeError": RuntimeError,
}


class FrozenDatetime(datetime):
    @classmethod
    def now(cls, tz=None):
        return cls(2026, 12, 24, 0, 0, 0, 123456, tzinfo=tz)


codex_gateway.datetime = FrozenDatetime
codex_gateway.time = SimpleNamespace(time=FrozenDatetime.now(UTC).timestamp, monotonic=time.monotonic)


def jwt(exp=LATER, **extra):
    claims = {"exp": exp, **extra} if exp is not None else extra
    payload = base64.urlsafe_b64encode(json.dumps(claims).encode()).decode().rstrip("=")
    return f"FAKE.{payload}.FAKE_SIGNATURE"


def auth(access=None, drop=(), top=None, **tokens):
    document = {
        "auth_mode": "chatgpt",
        "OPENAI_API_KEY": None,
        "operator_extra": {"keep": True, "ratio": 1.50, "name": "\u0442\u0435\u0441\u0442"},
        "tokens": {
            "access_token": access or jwt(),
            "refresh_token": "FAKE-refresh",
            "id_token": jwt(),
            "account_id": "FAKE-account",
            "extra": "preserve",
            **tokens,
        },
        "last_refresh": "2026-10-17T00:00:00Z",
        **(top or {}),
    }
    for name in drop:
        document["tokens"].pop(name)
    return json.dumps(document)


class Chunks(httpx.AsyncByteStream):
    def __init__(self, answer):
        self.answer = answer

    async def __aiter__(self):
        for chunk in self.answer["chunks"]:
            yield chunk
        if self.answer.get("failure"):
            raise FAILURES[self.answer["failure"]]("FAKE-refresh upstream exception")


class Capture(logging.Handler):
    def __init__(self):
        super().__init__(logging.INFO)
        self.lines = []

    def emit(self, record):
        text = re.sub(r"latency_ms=\d+", "latency_ms=N", record.getMessage())
        self.lines.append([record.levelname, text])


async def exchange(auth, key, steps, upstream, token):
    logger = logging.getLogger("tank.codex_gateway")
    logger.setLevel(logging.INFO)
    logger.propagate = False
    capture = Capture()
    logger.addHandler(capture)
    answers = {"upstream": iter(upstream), "token": iter(token)}
    seen, replies = [], []
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory) / "FAKE-auth.json"
        path.write_text(auth)

        def provider(request):
            kind = "token" if str(request.url) == TOKEN_URL else "upstream"
            headers = sorted([name, value] for name, value in request.headers.items())
            seen.append({"url": str(request.url), "headers": headers, "body": request.content})
            answer = next(answers[kind])
            if answer.get("auth"):
                path.write_text(answer["auth"])
            if answer.get("raise"):
                raise FAILURES[answer["raise"]]("FAKE-refresh FAKE-secret-exception")
            headers = [tuple(pair) for pair in answer.get("headers", [])]
            return httpx.Response(answer["status"], headers=headers, stream=Chunks(answer))

        gateway = CodexGateway(
            SimpleNamespace(
                codex_gateway_key=key,
                codex_auth_path=path,
                codex_gateway_host="127.0.0.1",
                codex_gateway_port=0,
            ),
            upstream_transport=httpx.MockTransport(provider),
        )
        await gateway.start()
        base = f"http://127.0.0.1:{gateway.bound_port}"
        async with httpx.AsyncClient(base_url=base, trust_env=False, timeout=30) as client:
            for step in steps:
                if step.get("auth") is not None:
                    path.write_text(step["auth"])
                if step.get("auth_removed"):
                    path.unlink()
                response = await client.request(
                    step.get("method", "POST"),
                    step.get("path", "/v1/responses"),
                    headers=[tuple(pair) for pair in step["headers"]],
                    content=step["body"],
                )
                headers = sorted([k, v] for k, v in response.headers.items() if k not in SKIPPED)
                replies.append({"status": response.status_code, "headers": headers, "body": response.content})
        await gateway.close()
        stored = path.read_text() if path.exists() else None
    logger.removeHandler(capture)
    return {
        "replies": replies,
        "seen": seen,
        "auth": stored,
        "log": capture.lines,
        "refreshes": gateway.refreshes,
    }


def translate(body):
    return json.dumps(CodexGateway._body(json.loads(body)), ensure_ascii=False, separators=(",", ":"))


def redact(secrets, chunks):
    gateway = CodexGateway(None)
    for secret in secrets:
        gateway._remember(secret)
    redactor = _Redactor(gateway._secrets)
    return [redactor.feed(chunk) for chunk in chunks] + [redactor.feed(b"", final=True)]


def token_claims(token):
    _claims(token)


def credentials(auth):
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory) / "FAKE-auth.json"
        path.write_bytes(auth)
        gateway = CodexGateway(SimpleNamespace(codex_auth_path=path, codex_gateway_key="FAKE-key"))
        loaded = gateway._load()
        return {
            "access": loaded.access,
            "refresh": loaded.refresh,
            "account": loaded.account,
            "needs_refresh": loaded.needs_refresh(),
            "secrets": sorted(gateway._secrets),
        }


async def preflight(auth, key):
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory) / "FAKE-auth.json"
        path.write_bytes(auth)
        await CodexGateway(SimpleNamespace(codex_auth_path=path, codex_gateway_key=key)).preflight()


def body(**extra):
    return {"model": "gpt-6.1-sol", "input": [{"role": "user", "content": "test"}], "stream": True, **extra}


def step(payload=None, headers=(BEARER,), **extra):
    raw = (
        payload if isinstance(payload, bytes) else json.dumps(body() if payload is None else payload).encode()
    )
    return {"headers": list(headers), "body": raw, **extra}


def answer(status=200, content=b'{"id": "resp_FAKE"}', headers=(), **extra):
    chunks = content if isinstance(content, list) else [content]
    return {"status": status, "headers": [list(pair) for pair in headers], "chunks": chunks, **extra}


def renewal(status=200, **fields):
    fields = fields or {"access_token": jwt(LATER + 1), "refresh_token": "FAKE-rotated", "id_token": jwt()}
    return answer(status, json.dumps(fields).encode())


def split(data):
    return [bytes([part]) for part in data]


def sse(event):
    return f"event: {event.get('type')}\ndata: {json.dumps(event, ensure_ascii=False)}\n\n".encode()


RESPONSE = {
    "id": "resp_FAKE",
    "status": "completed",
    "output": [{"type": "message", "content": "\u05e9\u05dc\u05d5\u05dd \U0001f642"}],
    "usage": {"input_tokens": 3, "ratio": 0.10},
}
CREATED = b'event: response.created\ndata: {"type":"response.created"}\n\n'
COMPLETED = sse({"type": "response.completed", "response": RESPONSE})
LIMIT_HEADERS = (
    ("Retry-After", "120"),
    ("Retry-After-Ms", "120000"),
    ("X-Ms-Retry-After-Ms", "5"),
    ("x-codex-primary-reset-at", "1800000000"),
    ("x-codex-primary-used-percent", "100"),
    ("x-codex-secondary-used-percent", "42.5"),
    ("x-codex-bengalfox-primary-used-percent", "7"),
    ("x-codex-bengalfox-secondary-used-percent", "7.12345"),
    ("x-codex-secondary-window-minutes", "10080"),
    ("x-codex-primary-other", "no"),
    ("x-ratelimit-reset-tokens", "120s"),
    ("x-ratelimit-other", "no"),
    ("x-request-id", "req_fake FAKE-refresh"),
    ("set-cookie", "FAKE=1"),
    ("Content-Type", "application/json"),
)


def exchanges():
    usual = {"auth": auth(), "key": KEY, "steps": [step()], "upstream": [answer()], "token": []}
    expired = {**usual, "auth": auth(jwt(1))}
    collect = {**usual, "steps": [step(body(stream=False))]}

    yield "plain", usual
    yield (
        "content type kept",
        {**usual, "upstream": [answer(headers=[("content-type", "text/event-stream")])]},
    )
    yield (
        "client headers stay here",
        {
            **usual,
            "steps": [
                step(
                    headers=[BEARER, ["Cookie", "FAKE"], ["x-untrusted", "no"], ["originator", "me"]],
                    path="/v1/responses?a=1",
                )
            ],
        },
    )
    yield (
        "translation",
        {
            **usual,
            "steps": [
                step(
                    body(
                        instructions="existing",
                        max_output_tokens=100,
                        temperature=0.2,
                        store=True,
                        input=[
                            {"role": "system", "content": "system"},
                            {"role": "developer", "content": [{"type": "input_text", "text": "developer"}]},
                            {"role": "user", "content": "\u05e9\u05dc\u05d5\u05dd <&> \u2028"},
                        ],
                    )
                )
            ],
        },
    )
    pi = (ROOT / "internal/codexgw/testdata/pi_request.json").read_bytes()
    yield "pi library", {**usual, "steps": [step(pi)], "upstream": [answer(content=COMPLETED)]}
    yield (
        "pi library collected",
        {
            **usual,
            "steps": [step({**json.loads(pi), "stream": False})],
            "upstream": [answer(content=COMPLETED)],
        },
    )

    for name, headers in {
        "absent": [],
        "empty": [["Authorization", ""]],
        "wrong": [["Authorization", "wrong"]],
        "short": [["Authorization", "Bearer FAKE-interna"]],
        "long": [["Authorization", BEARER[1] + "x"]],
        "lower case scheme": [["Authorization", "bearer " + KEY]],
        "twice": [BEARER, BEARER],
    }.items():
        yield f"key {name}", {**usual, "steps": [step(headers=headers, auth_removed=True)], "upstream": []}
    yield (
        "other path",
        {**usual, "steps": [step(path="/v1/models"), step(path="/v1/responses/")], "upstream": []},
    )
    yield "other method", {**usual, "steps": [step(method="GET"), step(method="PUT")], "upstream": []}
    for name, raw in {
        "empty": b"",
        "list": b"[]",
        "broken": b"{",
        "bad utf-8": b'{"a": "\xff"}',
        "byte order mark": b"\xef\xbb\xbf{}",
        "object": b"{}",
        "lone surrogate": json.dumps(body(x="\ud800")).encode(),
        "not a number": json.dumps(body(x=float("nan"))).encode(),
        "numbers": b'{"model":"gpt-6.1-sol","input":"x","stream":true,"a":1.0,"b":1e3,"c":-0.0,"d":12345678901234567890,"a":2}',
    }.items():
        yield f"body {name}", {**usual, "steps": [step(raw)]}

    for status in (201, 204, 400, 401, 403, 404, 429, 500, 503):
        for stream in (True, False):
            many = [answer(status, headers=LIMIT_HEADERS)] * 2
            yield (
                f"status {status} stream {stream}",
                {
                    **usual,
                    "steps": [step(body(stream=stream))],
                    "upstream": many if status != 204 else [answer(status, [], headers=LIMIT_HEADERS)],
                    "token": [renewal()],
                },
            )
    yield (
        "named by connection",
        {
            **usual,
            "upstream": [answer(429, headers=[("Connection", "Retry-After, X-Request-ID"), *LIMIT_HEADERS])],
        },
    )
    for status in (301, 302, 304, 307):
        location = [("location", "https://evil.invalid/steal"), ("set-cookie", "FAKE")]
        yield f"redirect {status}", {**usual, "upstream": [answer(status, headers=location)]}
        yield (
            f"refresh redirect {status}",
            {**expired, "upstream": [], "token": [answer(status, headers=location)]},
        )

    yield (
        "refresh when expired",
        {**expired, "steps": [step(), step()], "upstream": [answer()] * 2, "token": [renewal()]},
    )
    cookie = [("set-cookie", "FAKE=1; Domain=chatgpt.com; Path=/")]
    yield (
        "cookies are not kept",
        {**usual, "steps": [step(), step()], "upstream": [answer(headers=cookie)] * 2},
    )
    yield "refresh keeps optional tokens", {**expired, "token": [renewal(access_token=jwt(LATER + 1))]}
    yield "refresh after 401", {**usual, "upstream": [answer(401), answer()], "token": [renewal()]}
    yield "second 401 forwarded", {**usual, "upstream": [answer(401), answer(401)], "token": [renewal()]}
    yield (
        "401 without a refresh token",
        {**usual, "auth": auth(drop=["refresh_token"]), "upstream": [answer(401)]},
    )
    yield (
        "expired without a refresh token",
        {
            **usual,
            "steps": [step(auth=auth(jwt(1), drop=["refresh_token"]))],
            "upstream": [],
        },
    )
    yield (
        "failure shared for a second",
        {
            **expired,
            "steps": [step(), step()],
            "upstream": [],
            "token": [renewal(400, error="FAKE-refresh")],
        },
    )
    yield (
        "failure not shared by new tokens",
        {
            **expired,
            "steps": [step(), step(auth=auth(jwt(2)))],
            "token": [renewal(500, error="x"), renewal()],
        },
    )
    yield (
        "operator replaces the file",
        {
            **expired,
            "token": [{**renewal(), "auth": auth(jwt(LATER + 2), refresh_token="FAKE-external")}],
        },
    )
    yield (
        "operator edits other fields",
        {
            **expired,
            "token": [{**renewal(), "auth": auth(jwt(1), extra="edited", top={"new": [1, 2.0, None]})}],
        },
    )
    yield "operator breaks the file", {**expired, "upstream": [], "token": [{**renewal(), "auth": "{"}]}
    yield (
        "new file is used",
        {**usual, "steps": [step(), step(auth=auth(jwt(LATER + 2)))], "upstream": [answer()] * 2},
    )
    yield "file removed", {**usual, "steps": [step(auth_removed=True)], "upstream": []}
    for name, given in {
        "400": renewal(400, error="FAKE-refresh"),
        "401": answer(401, b""),
        "403": answer(403, b""),
        "429": answer(429, b""),
        "500": answer(500, b"FAKE-refresh"),
        "201": renewal(201, access_token=jwt(LATER + 1)),
        "not json": answer(200, b"invalid"),
        "list": answer(200, b"[]"),
        "too large": answer(200, [b" " * 600_000] * 2),
        "malformed access": renewal(access_token="malformed"),
        "no access": renewal(refresh_token="FAKE-new"),
        "access with a space": renewal(access_token=" " + jwt()),
        "null refresh": renewal(access_token=jwt(LATER + 1), refresh_token=None),
        "empty refresh": renewal(access_token=jwt(LATER + 1), refresh_token=""),
        "bad id token": renewal(access_token=jwt(LATER + 1), id_token="malformed"),
        "surrogate": renewal(access_token=jwt(LATER + 1), refresh_token="\ud800"),
        "exp past": renewal(access_token=jwt(1)),
        "exp now": renewal(access_token=jwt(NOW)),
        "exp text": renewal(access_token=jwt("soon")),
        "exp true": renewal(access_token=jwt(True)),
        "exp infinite": renewal(access_token=jwt(float("inf"))),
        "exp nan": renewal(access_token=jwt(float("nan"))),
        "exp negative": renewal(access_token=jwt(-1)),
        "exp absent": renewal(access_token=jwt(None)),
        "cut": answer(200, b"{", failure="ReadError"),
    }.items():
        yield f"renewal {name}", {**expired, "token": [given]}
    for failure in FAILURES:
        yield f"renewal {failure}", {**expired, "upstream": [], "token": [{"raise": failure}]}
        yield f"request {failure}", {**usual, "upstream": [{"raise": failure}]}
        cut = [answer(content=[CREATED, b"tail FAKE-ref"], failure=failure)]
        yield f"stream {failure}", {**usual, "upstream": cut}
        yield f"collect {failure}", {**collect, "upstream": cut}

    yield "stream split everywhere", {**usual, "upstream": [answer(content=split(CREATED + COMPLETED))]}
    yield (
        "secrets split everywhere",
        {
            **expired,
            "upstream": [
                answer(
                    content=split(
                        sse(
                            {
                                "type": "error",
                                "error": f"FAKE-refresh FAKE-rotated {jwt(LATER + 1)} {jwt(1)} {KEY} FAKE-ref",
                            }
                        )
                        + b"FAKE%2Dinternal%20key%2F1 FAKE-internal+key%2F1 FAKE-internal"
                    )
                )
            ],
            "token": [renewal()],
        },
    )
    yield (
        "failed response in a stream",
        {
            **usual,
            "upstream": [
                answer(
                    content=sse({"type": "response.failed", "response": {"error": {"resets_at": 1800000000}}})
                )
            ],
        },
    )

    frames = {
        "completed": COMPLETED,
        "completed after others": CREATED + COMPLETED + b"data: {",
        "incomplete": sse({"type": "response.incomplete", "response": {"status": "incomplete"}}),
        "failed": sse({"type": "response.failed", "response": {"error": "FAKE-refresh"}}),
        "empty response": sse({"type": "response.completed", "response": {}}),
        "response is text": sse({"type": "response.completed", "response": "x"}),
        "response absent": sse({"type": "response.completed"}),
        "error event": sse({"type": "error", "code": "x"}),
        "no end": CREATED,
        "last blank line missing": COMPLETED[:-1],
        "done": CREATED + b"data: [DONE]\n\n",
        "crlf": COMPLETED.replace(b"\n", b"\r\n"),
        "carriage returns": b'data: {"type":\rdata: "response.completed","response":{"a":1}}\n\n',
        "several data lines": b'data:{"type":"response.completed",\ndata:   "response":\ndata: {"a":1.50,"b":[]}}\n\n',
        "comment and blank frames": b"\n\n: ping\n\n\n\ndata:\n\n" + COMPLETED,
        "not json": b"data: {\n\n",
        "number": b"data: 123\n\n",
        "text": b'data: "FAKE-refresh"\n\n',
        "bad utf-8": b"data: \xff\n\n",
        "cut utf-8 in a stream": b"data: 1\xe2\x82",
        "json": json.dumps(RESPONSE, ensure_ascii=False).encode(),
        "json after space": b" \r\n\t" + json.dumps(RESPONSE).encode() + b"\n",
        "json with numbers": b'{"a":1.0,"b":1e30,"c":NaN,"d":"\\ud800","e":"<&>\x7f"}',
        "json broken": b"{",
        "json twice": b"{}{}",
        "json bad utf-8": b'{"a":"\xff"}',
        "json cut utf-8": b'{"a":"\xe2\x82',
        "json with a secret at the end": b'{"a":"FAKE-ref"}',
        "json list": b"[1]",
        "empty": b"",
        "space": b"  \n",
        "byte order mark": b"\xef\xbb\xbf{}",
    }
    for name, content in frames.items():
        for way, chunks in {"whole": [content], "split": split(content)}.items():
            for kind in ("text/event-stream", "application/json", None):
                if kind != "text/event-stream" and (way == "split" or name not in {"completed", "json"}):
                    continue
                headers = [("content-type", kind)] if kind else []
                yield (
                    f"collect {name} {way} {kind}",
                    {**collect, "upstream": [answer(content=chunks, headers=headers)]},
                )


def bodies(rng):
    text = {"type": "input_text", "text": "a"}
    odd = [None, True, 0, 1.5, "", "x", [], {}, [None], ["x"], [text], [{"type": "text", "text": "b"}, text]]
    odd += [[{"type": "input_image", "text": "a"}], [{"type": "text", "text": 1}], [{"type": "text"}], [{}]]
    for value in odd:
        for name in ("model", "stream", "input", "instructions", "store", "tools"):
            yield body(**{name: value})
        for role in ("system", "developer", "user", "assistant", None, ["system"]):
            yield body(instructions="first", input=[{"role": role, "content": value}])
            yield body(input=[{"role": "user", "content": "u"}, {"role": role, "content": value}])
    yield {}
    yield {"model": "gpt-6.1-sol"}
    yield body(input=[{"role": "system"}])
    yield body(input=[{"type": "function_call", "call_id": "c", "name": "n", "arguments": "{}"}])
    names = ["max_output_tokens", "temperature", "prompt_cache_retention", "prompt_cache_options", "stream"]
    names += ["store", "tools", "include", "reasoning", "instructions", "prompt_cache_key", "service_tier"]
    for _ in range(300):
        fields = {"model": "gpt-6.1-sol", "input": []}
        for _ in range(rng.randrange(6)):
            role = rng.choice(["system", "developer", "user", "assistant"])
            fields["input"].append(
                {"role": role, "content": rng.choice(["", "x", "\n", [text], [text, text]])}
            )
        for name in rng.sample(names, rng.randrange(len(names))):
            fields[name] = rng.choice([True, False, "text", 1, 2.50, None, {"b": 1, "a": 2}])
        fields = dict(rng.sample(list(fields.items()), len(fields)))
        yield fields


def redactions(rng):
    secrets = [
        "FAKE-secret",
        "FAKE-secret-longer",
        "a b/c",
        'quote"\\',
        "\u0442\u0435\u0441\u0442",
        None,
        "",
        7,
    ]
    text = 'x FAKE-secret FAKE-secret-longer a b/c a+b%2Fc a%20b%2Fc quote\\"\\\\ quote%22%5C \u0442\u0435\u0441\u0442 \\u0442\\u0435\\u0441\\u0442 FAKE-sec'
    yield secrets, [text.encode()]
    yield secrets, split(text.encode())
    yield secrets, []
    yield ["aab"], [b"aa", b"aab", b"aa"]
    yield ["[RED"], [b"[RED", b"x"]
    yield ["ab", "[REDACTED]"], [b"ab", b"[REDAC", b"TED]"]
    for _ in range(400):
        chosen = ["".join(rng.choices("ab%", k=rng.randrange(1, 6))) for _ in range(rng.randrange(1, 5))]
        lengths = [len(secret) for secret in chosen]
        if len(set(lengths)) != len(lengths):
            continue
        yield (
            chosen,
            ["".join(rng.choices("ab%25", k=rng.randrange(6))).encode() for _ in range(rng.randrange(8))],
        )


def documents():
    yield auth()
    for expiry in (
        1,
        0,
        -1,
        NOW + 299,
        NOW + 300,
        NOW + 301,
        NOW + 300.123456,
        NOW + 300.123457,
        1e12,
        999999999999,
        10**400,
    ):
        yield auth(jwt(expiry))
    for expiry in ("1", True, [], float("nan"), float("inf")):
        yield auth(jwt(expiry))
    now = datetime(2026, 12, 24, tzinfo=UTC)
    for last in (
        "2026-12-24T00:00:00Z",
        "2026-12-16T00:00:00Z",
        "2026-12-16T00:00:01Z",
        "2026-12-16T00:00:00.123456Z",
        "2026-12-16T00:00:00.123457Z",
        "2026-12-20T03:04:05.123456789Z",
        "2026-12-16T02:00:00+02:00",
        "2026-12-16T02:00:01+02:00",
        "2026-12-20",
        "2027-01-01T00:00:00Z",
        now.isoformat(),
        "",
        "soon",
        str(NOW),
        NOW,
        None,
        [],
    ):
        yield auth(jwt(None), top={"last_refresh": last})
    for value in (None, "", " x", "x ", "x y", "a\nb", "\u0442", "\x7f", 5, [], "\ud800", "x"):
        for name in ("access_token", "refresh_token", "id_token", "account_id"):
            yield auth(**{name: value})
            yield auth(account_id=None, **({name: value} if name != "account_id" else {}))
        yield auth(top={"OPENAI_API_KEY": value})
        yield auth(top={"auth_mode": value})
        yield auth(top={"tokens": value})
        identity = {"https://api.openai.com/auth": {"chatgpt_account_id": value}}
        yield auth(drop=["account_id"], id_token=jwt(**identity))
        yield auth(drop=["account_id"], id_token=jwt(**{"https://api.openai.com/auth": value}))
    yield auth(top={"auth_mode": "apikey"})
    yield json.dumps({"tokens": {"access_token": jwt(), "account_id": "a"}})
    yield from ("{}", "[]", "", "{", "null", "\ufeff" + auth(), auth() + " " * 1024 * 1024)
    for last in ("20261217", "20261215", "20261217T000000Z", "2026-W51-4", "2026W514", "20261317"):
        yield auth(jwt(None), top={"last_refresh": last})


def tokens():
    good = jwt()
    head, payload, tail = good.split(".")
    yield from (
        good,
        "",
        ".",
        "..",
        f"{head}.{payload}",
        f"{good}.x",
        f"{head}.{payload}=.{tail}",
        good + "\n",
    )
    yield from (
        f"{head}.{part}.{tail}"
        for part in ("a", "ab", "abc", "e30", "e31", "W10", "bnVsbA", "e_-9", "e 30", "\u0435")
    )
    for payload in (
        b"{}",
        b"[]",
        b"1",
        b'{"a":"\xff"}',
        b"\xef\xbb\xbf{}",
        b'{"a":1}x',
        b'{"a":"\xd1\x82?>"}',
    ):
        yield f"a.{base64.urlsafe_b64encode(payload).decode().rstrip('=')}.b"


def cases():
    rng = random.Random(20261224)
    for name, arguments in exchanges():
        yield DIRECTORY + "exchanges.jsonl.gz", name, exchange, arguments
    pure = DIRECTORY + "functions.jsonl.gz"
    for number, given in enumerate(bodies(rng)):
        yield pure, f"body {number}", translate, (json.dumps(given),)
    for number, given in enumerate(redactions(rng)):
        yield pure, f"redaction {number}", redact, given
    for number, given in enumerate(documents()):
        yield pure, f"credentials {number}", credentials, (given.encode(),)
        yield pure, f"preflight {number}", preflight, (given.encode(), "FAKE-key")
    for number, given in enumerate(("", None, " x", "x ", "\u0442", "a\tb", "a b")):
        yield pure, f"key {number}", preflight, (auth().encode(), given)
    for number, given in enumerate(tokens()):
        yield pure, f"claims {number}", token_claims, (given,)
