import httpx

from tank.agents.pipeline import ConfigurationError
from tank.agents.sessions import SessionService
from tank.event_tools import fit_result
from tank.search import SearchError
from tank.settings import Settings
from tank.sources.capture_fetch import CaptureRateLimited

DISPATCH = "internal/eventtools/testdata/golden/dispatch.jsonl.gz"
SECRET = "synthetic-credential-0123456789"
PAGE = httpx.Request("GET", "https://example.com/page")


def fitted(value, limit):
    return fit_result(value, limit)


def failure(kind, text, status, retry_after):
    error = {
        "configuration": lambda: ConfigurationError(text),
        "value": lambda: ValueError(text),
        "key": lambda: KeyError(text),
        "type": lambda: TypeError(text),
        "runtime": lambda: RuntimeError(text),
        "deadline": lambda: TimeoutError(),
        "limited": lambda: CaptureRateLimited(text, request=PAGE, retry_after=retry_after),
        "blocked": lambda: SearchError("BLOCKED", text),
        "status": lambda: httpx.HTTPStatusError(
            text,
            request=PAGE,
            response=httpx.Response(
                status, headers={} if retry_after is None else {"Retry-After": retry_after}
            ),
        ),
        "read-timeout": lambda: httpx.ReadTimeout(text),
        "connect-timeout": lambda: httpx.ConnectTimeout(text),
        "redirects": lambda: httpx.TooManyRedirects(text),
        "connect": lambda: httpx.ConnectError(text),
        "read": lambda: httpx.ReadError(text),
        "protocol": lambda: httpx.RemoteProtocolError(text),
        "decoding": lambda: httpx.DecodingError(text),
    }[kind]()
    service = object.__new__(SessionService)
    service.settings = Settings(openma_api_key=SECRET)
    described, outcome = service.tool_failure(error)
    return dict(described, status=outcome)


def fit_cases():
    long = "Длинный text " * 700
    yield "small", ({"b": [1, 2], "a": "x"}, 40_000)
    yield "small-list", (["x"], 40_000)
    yield "series", ({"rows": [{"n": n, "text": "x" * 40} for n in range(100)], "id": "A"}, 2000)
    yield "fourteen", ({"rows": list(range(14)), "pad": "y" * 400}, 300)
    yield "fifteen", ({"rows": list(range(15)), "pad": "y" * 400}, 700)
    yield "nested", ({"a": [[{"deep": list(range(30))}] * 3] * 20, "text": "z" * 900}, 1200)
    for limit in (100, 1500, 3000, 6000, 12_000):
        yield f"text-{limit}", ({"text": long, "short": "kept", "n": 1.5}, limit)
        yield f"list-{limit}", ([long, long], limit)
    yield "exact", ({"text": "x" * 100}, 111)
    yield "one-over", ({"text": "x" * 100}, 110)
    yield "escaped", ({"text": '"\n\U0001f600' * 900}, 3000)
    yield "text-value", (long, 2500)
    yield "long-list-too-large", (["x" * 300] * 20, 500)
    yield "long-list-of-long-texts", (["x" * 3000] * 20, 6000)


def failure_cases():
    plain = "$.quote: must be text"
    for kind in ("configuration", "value", "key", "type", "runtime", "deadline", "blocked", "read-timeout"):
        yield kind, (kind, plain, None, None)
    for kind in ("connect-timeout", "redirects", "connect", "read", "protocol", "decoding"):
        yield kind, (kind, plain, None, None)
    for text in (
        SECRET,
        "bad https://user:pass@example.com/x",
        "bad https://example.com/?api_key=abc",
        "https://example.com/?api_key=abc",
    ):
        yield f"value-{len(text)}", ("value", text, None, None)
        yield f"key-{len(text)}", ("key", text, None, None)
    for status in (400, 401, 403, 404, 429, 500, 503):
        yield f"status-{status}", ("status", plain, status, None)
    for number, after in enumerate(("30", "", "1.5", "Wed, 21 Oct 2026 07:28:00 GMT", "0", "-1")):
        yield f"status-after-{number}", ("status", plain, 429, after)
    for after in ("30", None):
        yield f"limited-{after}", ("limited", plain, None, after)


def dispatch_cases():
    for function, group in ((fitted, fit_cases), (failure, failure_cases)):
        for name, args in group():
            yield DISPATCH, f"{function.__name__}-{name}", function, args
