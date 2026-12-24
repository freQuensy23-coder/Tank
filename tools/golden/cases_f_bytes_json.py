import json
from datetime import UTC, datetime
from decimal import Decimal

from cases_f_bytes_shared import (
    FLOATS,
    SPECIAL_FLOATS,
    SURROGATES,
    TEXTS,
    random_document,
    random_float,
    random_text,
)
from cases_f_bytes_text import printable_ranges

from tank import util
from tank.analysis.truth import fingerprint


def python_repr(value):
    return repr(value)


def json_repr(text):
    return repr(json.loads(text))


def sorted_repr(text):
    return repr(json.loads(json.dumps(json.loads(text), sort_keys=True)))


def float_reprs(values):
    return [repr(value) for value in values]


def repr_cases(rng):
    path = "internal/pyrepr/testdata/golden/repr.jsonl.gz"
    values = [None, True, False, *FLOATS, *SPECIAL_FLOATS, *TEXTS, *SURROGATES, 0, -5, 10**30]
    values += [
        b"",
        b"abc",
        b"it's",
        b"'\"",
        bytes(range(256)),
        [],
        [1, 1.0, "x", None],
        {"a": [True, {"b": "it's"}]},
    ]
    values += [
        Decimal(text) for text in ("0", "-0", "1.10", "1E+5", "0E-9", "123456789012345678901234567890.5")
    ]
    values += [datetime(2026, 12, 24, tzinfo=UTC), datetime(2026, 1, 2, 3, 4, 5, 6, UTC)]
    values += [datetime(2026, 1, 2, 3, 4, 5, tzinfo=UTC), datetime(2026, 1, 2, 3, 4, 0, 60, UTC)]
    for number, value in enumerate(values):
        yield path, f"value {number}", python_repr, (value,)
    for number in range(400):
        yield path, f"text {number}", python_repr, (random_text(rng, limit=30),)
    for number in range(200):
        text = json.dumps(random_document(rng))
        yield path, f"ordered {number}", json_repr, (text,)
        yield path, f"sorted {number}", sorted_repr, (text,)
    path = "internal/pyrepr/testdata/golden/floats.jsonl.gz"
    for number in range(40):
        yield path, f"batch {number}", float_reprs, ([random_float(rng) for _ in range(250)],)
    powers = [
        sign * float(f"{digits}e{power}")
        for power in range(-30, 31)
        for digits in ("1", "9.5")
        for sign in (1, -1)
    ]
    yield path, "powers of ten", float_reprs, (powers,)
    yield path, "powers of two", float_reprs, ([2.0**power for power in range(-1074, 1024)],)
    path = "internal/pyrepr/testdata/golden/printable.jsonl.gz"
    yield path, "all code points", printable_ranges, ()


def loads(data):
    return json.dumps(json.loads(data), sort_keys=True)


def ordered_loads(data):
    return json.dumps(json.loads(data))


def written(text):
    """The text after the UTF-8 encoding every caller does, which refuses surrogates."""
    return text.encode().decode()


def canonical_text(text):
    return written(util.canonical_json(json.loads(text)))


def digest_text(text):
    return util.sha256(json.loads(text))


def canonical_value(value):
    return written(util.canonical_json(value))


def digest_value(value):
    return util.sha256(value)


def fingerprint_value(value):
    return fingerprint(value)


def fingerprint_text(value):
    return json.dumps(util.jsonable(value), sort_keys=True, separators=(",", ":"))


def sorted_text(text):
    return json.dumps(json.loads(text), sort_keys=True)


def file_text(text):
    return written(json.dumps(json.loads(text), indent=2, ensure_ascii=False))


def lenient_text(text, indent, ascii_only, compact):
    options = {"indent": indent or None, "ensure_ascii": ascii_only}
    return written(json.dumps(json.loads(text), separators=(",", ":") if compact else None, **options))


def unsupported(value):
    return json.dumps(value)


def python_str(value):
    return str(value)


def python_truth(value):
    return bool(value)


def python_equal(left, right):
    return left == right


JSON_TEXTS = [
    *(
        "",
        " ",
        "[",
        "]",
        "[1",
        "[1,",
        "[1,]",
        "[1 ,\n ]",
        "[,1]",
        "[1 2]",
        "{",
        "{,",
        "{}",
        "[]",
        " [ ] ",
        " { } ",
    ),
    *(
        '{"a"',
        '{"a":',
        '{"a" 1}',
        '{"a":1',
        '{"a":1,',
        '{"a":1,}',
        '{"a":1 "b":2}',
        "{a:1}",
        '{"a":1}x',
        "{'a':1}",
    ),
    *(
        '"abc',
        '"a\nb"',
        '"a\tb"',
        '"\\x"',
        '"\\',
        '"\\"',
        '"\\u"',
        '"\\u12"',
        '"\\u12G4"',
        '"\\u00e9"',
        '"\\U00e9"',
    ),
    *(
        '"\\ud83d\\ude00"',
        '"\\ud83d"',
        '"\\ude00\\ud83d"',
        '"\\ud83d\\u0041"',
        '"\\ud83d\\u12"',
        '"\\ud83d\\n"',
    ),
    *(
        "nan",
        "NaN",
        "Infinity",
        "-Infinity",
        "-Infinit",
        "[NaN,Infinity,-Infinity]",
        "-",
        "-a",
        "+1",
        "01",
        "-01",
        ".5",
    ),
    *(
        "1.",
        "1.e5",
        "1e",
        "1e+",
        "1E5",
        "1e5",
        "1e-7",
        "-0",
        "-0.0",
        "0",
        "0.0",
        "0e0",
        "1.50",
        "1e400",
        "-1e400",
        "1e-400",
    ),
    *(
        "123456789012345678901234",
        "-9223372036854775809",
        "1e16",
        "1e22",
        "9007199254740993.0",
        "1000000000000000.0",
    ),
    *(
        "true",
        "tru",
        "truex",
        "null",
        "nul",
        "false",
        "None",
        "{} x",
        "[1]\n\n x",
        "\ufeff1",
        "\ufeff\ufeff1",
        "é",
        '["é", x]',
    ),
    *(
        '{"a":1,"b":2,"a":3}',
        '{"b":1,"a":{"d":1.0,"c":[1.0,1]}}',
        '["\\/\\b\\f\\n\\r\\t\\"\\\\"]',
        '"\x7f\x80\u2028<&>"',
    ),
    *(
        '{"😀":1,"\uffff":2}',
        '{"é":"\u2028<&>\x7f\\u0001\\"\\\\/"}',
        '{"a":1.0,"b":[null,true]}',
        '"\x0b"',
        "[\x0b1]",
        "[\u00a01]",
    ),
    *(
        '{"x":\n  [1,\n   tru]}',
        '{"é😀":\n "ü", y}',
        "9" * 4300,
        "-" + "9" * 4300,
        "9" * 4301,
        "[" + "1" * 5000 + "]",
    ),
    *(
        '{"a":[],"b":{},"c":[[]],"d":[{}],"e":{"f":{}}}',
        '{"":""}',
        '{"a" :1 , "b": [ 1 , 2 ] }',
        "[\r\n1]\r\n",
    ),
]


BROKEN_BYTES = [
    *(
        b'"\xff"',
        b'"\xc0\x80"',
        b'"\xc1\xbf"',
        b'"\xe2\x82"',
        b'"\xe2(\xa1"',
        b'"\xe2',
        b'"\xe2\x82',
        b'"\xf0\x9f"',
        b'"\xf0\x9f\x98',
    ),
    *(
        b'"\xf4\x90\x80\x80"',
        b'"\xf5\x80\x80\x80"',
        b'"\xed\xa0\x80"',
        b'"\xed\xa0"',
        b'"\xed\xa0',
        b'"\xe0\x9f\x80"',
        b'"\xf0\x8f\x80\x80"',
    ),
    *(b'"\x80"', b'"\xc2', b'"\xc3\xa9\xff"', b"\xef\xbb\xbf1", b"\xef\xbb\xbf\xff"),
]


def mutate(rng, text):
    chars = list(text)
    for _ in range(rng.randrange(1, 4)):
        place = rng.randrange(len(chars) + 1)
        action = rng.randrange(3)
        if action == 0:
            chars.insert(place, rng.choice('{}[],:"\\u0123456789eE+-. \n\ttfnNIé😀\x01'))
        elif place < len(chars) and action == 1:
            del chars[place]
        elif place < len(chars):
            chars[place] = rng.choice('{}[],:"\\ 0-e.x')
    return "".join(chars)


def decode_cases(rng):
    path = "internal/record/testdata/golden/decode.jsonl.gz"
    samples = [text.encode() for text in JSON_TEXTS] + BROKEN_BYTES
    samples += [b"[" * 5000 + b"]" * 5000, b"[" * 20000, b'{"a":' * 20000]
    for number, data in enumerate(samples):
        yield path, f"sample {number}", loads, (data,)
        yield path, f"ordered sample {number}", ordered_loads, (data,)
    for number in range(1500):
        text = json.dumps(
            random_document(rng), ensure_ascii=rng.random() < 0.5, indent=rng.choice([None, None, 1])
        )
        yield path, f"document {number}", ordered_loads, (text.encode(),)
        yield path, f"mutation {number}", loads, (mutate(rng, text).encode(),)


def encode_cases(rng):
    path = "internal/record/testdata/golden/encode.jsonl.gz"
    documents = [text.removeprefix("\ufeff") for text in JSON_TEXTS if is_json(text) and len(text) < 100]
    documents += [json.dumps(random_document(rng)) for _ in range(500)]
    documents += [json.dumps(text) for text in TEXTS + SURROGATES] + [
        json.dumps({text: 1}) for text in SURROGATES
    ]
    for number, text in enumerate(documents):
        yield path, f"canonical {number}", canonical_text, (text,)
        yield path, f"digest {number}", digest_text, (text,)
        yield path, f"sorted {number}", sorted_text, (text,)
        yield path, f"file {number}", file_text, (text,)
        yield path, f"styled {number}", lenient_text, (text, number % 5, number % 2 == 0, number % 3 == 0)
    values = [
        *(
            Decimal("1.10"),
            Decimal("-0"),
            Decimal("1E+5"),
            Decimal("0E-10"),
            {"d": [Decimal("0.00000012345")]},
        ),
        *(
            datetime(2026, 1, 2, tzinfo=UTC),
            {"t": datetime(2026, 1, 2, 0, 0, 0, 5, UTC)},
            "abc",
            b"abc",
            b"",
            "",
        ),
        *({}, [], None, {"é": "ß\x7f\u2028"}, "ß\x7f", {"a": float("inf")}, float("nan"), [float("-inf")]),
        *([1.0, 1e-7, 1e16, 1e22, 0.1, -0.0], SURROGATES[1], {"a": SURROGATES[3]}, SURROGATES[2]),
    ]
    for number, value in enumerate(values):
        yield path, f"digest of value {number}", digest_value, (value,)
        if not isinstance(value, bytes):
            yield path, f"value {number}", canonical_value, (value,)
            yield path, f"fingerprint text {number}", fingerprint_text, (value,)
            yield path, f"fingerprint {number}", fingerprint_value, (value,)
    for number, value in enumerate([Decimal("1.1"), {"a": [datetime(2026, 1, 2, tzinfo=UTC)]}, [b"x"]]):
        yield path, f"unsupported {number}", unsupported, (value,)


def is_json(text):
    try:
        json.loads(text.encode())
    except (ValueError, RecursionError):
        return False
    return True


def value_cases(rng):
    path = "internal/record/testdata/golden/values.jsonl.gz"
    values = [
        None,
        True,
        False,
        0,
        1,
        -1,
        10**30,
        0.0,
        -0.0,
        1.0,
        0.1,
        1e30,
        1e22,
        10**22,
        2**53,
        2.0**53,
        2**53 + 1,
    ]
    values += [
        float("nan"),
        float("inf"),
        "",
        "1",
        "a",
        [],
        [1],
        [1.0],
        [True],
        ["1"],
        {},
        {"a": 1},
        {"a": 1.0},
        {"a": True},
    ]
    values += [
        {"a": 1, "b": 2},
        {"b": 2, "a": 1},
        {"a": {"b": [1, 2]}},
        {"a": {"b": [1.0, 2.0]}},
        {"b": 1},
        [[]],
        [{}],
        [None],
    ]
    values += [
        Decimal(text)
        for text in ("0", "-0", "0.0", "1", "1.0", "1.00", "0.1", "1E+22", "1E+30", "1E+999999", "-1")
    ]
    values += [Decimal(0.1), datetime(2026, 1, 2, tzinfo=UTC), datetime(2026, 1, 2, 0, 0, 0, 5, UTC)]
    for number, value in enumerate(values):
        if not isinstance(value, dict) or list(value) == sorted(value):
            yield path, f"str {number}", python_str, (value,)
        yield path, f"truth {number}", python_truth, (value,)
        for other_number, other in enumerate(values):
            if value == value and other == other:
                yield path, f"equal {number} {other_number}", python_equal, (value, other)
