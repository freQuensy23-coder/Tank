from datetime import timedelta
from decimal import Decimal

from cases_f_bytes_shared import AT

from tank import time_precision, util


def parse_time(value):
    return util.parse_time(value)


def iso(value):
    return util.iso(value)


def bucket_size(kind, size):
    if kind == "tuple":
        return tuple(size)
    if kind == "microseconds":
        return timedelta(microseconds=size)
    return size


def normalize(precision, kind, size):
    return time_precision.normalize_precision(precision, bucket_size=bucket_size(kind, size))


def bucket_microseconds(precision):
    return time_precision.bucket_duration(precision) // timedelta(microseconds=1)


def timestamp(value, precision, reason, anchor):
    return time_precision.Timestamp(value, precision, reason, anchor).fields("at")


def boundary(value, precision):
    return time_precision.chosen_boundary(value, precision=precision).fields("at")


def collection(value):
    return time_precision.collection_clock(value).fields("created_at")


def propagate(record, field, aliases, size, missing_reason):
    options = {"precision_aliases": tuple(aliases), "bucket_size": size}
    if missing_reason is not None:
        options["missing_reason"] = missing_reason
    stamp = time_precision.propagate_timestamp(record, field, **options)
    return {
        "fields": stamp.fields(field),
        "other": stamp.fields("other"),
        "bounds": time_precision.interval_bounds(stamp),
        "later": time_precision.offset_schedule(stamp, timedelta(hours=1, microseconds=1)).fields(field),
        "again": time_precision.propagate_timestamp(stamp.fields(field), field) == stamp,
    }


TIMES = [
    *(
        "2026",
        "20261224",
        "1766534400",
        "1766534400.5",
        1766534400123,
        1766534400123456,
        "1766534400123",
        1766534400.123456,
    ),
    *(
        100000000000,
        100000000001,
        100000000000000,
        100000000000001,
        "2026-12-24",
        "2026-12-24T01:02:03",
        "2026-12-24T01:02:03+03:00",
    ),
    *(
        "2026-12-24 01:02:03.1234567Z",
        True,
        False,
        "-5",
        "",
        "abc",
        "1.2.3",
        None,
        ".",
        "5.",
        ".5",
        "..",
        "²",
        "1²",
        "١٢٣",
        "𝟙𝟚",
    ),
    *(
        "2026-10-18T24:00:00Z",
        "2026-12-31T24:00",
        "9999-12-31T24:00",
        "2026-10-18T24:00:01",
        "2026-10-18T24:01",
        "2026-02-28T24:00",
    ),
    *(
        "2026-10-18T01:02Z",
        "20261018T010203Z",
        "20261018T0102",
        "2026-10-18T01",
        "2026-W01",
        "2026-W53-7",
        "2025-W53-1",
        "2020W537",
    ),
    *(
        "2026W011",
        "2026W01",
        "2026-W01-1T10:00",
        "2026-W01T10:00",
        "2026-W01-10:00",
        "2026W01110",
        "2026W0111030",
        "0001-W01-1",
        "9999-W53-1",
    ),
    *(
        "9999-W52-7",
        "9999-W52-5",
        "0000-W01-1",
        "2026-W00-1",
        "2026-W01-0",
        "2026-W01-8",
        "2026-W1-1",
        "2026-W01-",
        "2026-W01-1-",
    ),
    *(
        "2026-13-01",
        "2026-00-10",
        "2026-02-29",
        "2024-02-29",
        "2026-04-31",
        "2026-01-00",
        "0000-01-01",
        "0001-01-01",
        "9999-12-31",
    ),
    *(
        "0001-01-01T00:00:00+01:00",
        "9999-12-31T23:59:59-01:00",
        "2026-01-01T25:00",
        "2026-01-01T00:60",
        "2026-01-01T00:00:60",
    ),
    *(
        "2026-01-01T00:00+24:00",
        "2026-01-01T00:00-24:00",
        "2026-01-01T00:00+23:60",
        "2026-01-01T00:00-99:99:99.999999",
    ),
    *(
        "2026-01-01T00:00+23:59:59.999999",
        "2026-01-01T00:00+00:00:00.000001",
        "2026-01-01T00:00-00:00:01.5",
        "2026-13-01T00:00+25:00",
    ),
    *(
        "2026-01-01T10Z+",
        "2026-01-01T10ZZ",
        "2026-01-01é10",
        "2026-01-01😀10:30",
        "2026-01-0110",
        "2026-01-01T",
        "20260101T",
        "2026-01-01Z",
    ),
    *(
        "2026-01-01T10:3",
        "2026-01-01T1030",
        "2026-01-01T10:30:45,5",
        "2026-01-01T10:30:45.",
        "2026-01-01T10:30.5",
        "2026-01-01T10.5",
    ),
    *(
        "2026-01-01T10:30:45.1234567890+0130",
        "2026-01-01T103045.25-01",
        "2026-01-01T10:3045",
        "2026-01-01T1030:45",
        "2026-01-01T10:30:45+1",
    ),
    *(
        "2026-01-01T10:30:45 +01:00",
        "2026-01-01T10:30:45z",
        " 2026-01-01",
        "2026-01-01 ",
        "2026-1-1",
        "26-01-01",
        "2026/01/01",
        "2026-01",
        "2026-01T",
    ),
    *(
        "Thu, 24 Dec 2026 00:00:00 GMT",
        "2026-12-24T00:00:00.000Z",
        "2026-12-24T00:00:00.000001Z",
        "2026-12-24T00:00:00.0000009Z",
    ),
    *(
        float("nan"),
        float("inf"),
        float("-inf"),
        1e14,
        1.5e14,
        1e300,
        1e23,
        1e24,
        1e25,
        -1e24,
        1e11,
        253402300799.0,
        "253402300800",
        253402300799999,
    ),
    *(
        253402300800000,
        -62135596800,
        -62135596801,
        -62135596800000,
        10**400,
        0,
        -0.0,
        0.1,
        1e-7,
        5e-7,
        1.5e-6,
        2.5e-6,
        -0.5,
        -1.5e-6,
        "1e5",
    ),
    *(
        [1],
        {"a": 1},
        Decimal("1766534400.25"),
        Decimal("-5"),
        Decimal("1E+20"),
        "9" * 400,
        "0" * 400,
        "2026-12-24T00:00:00Z\n",
        "Z",
        "ZZZZZZZ",
    ),
]


PRECISIONS = [
    *(
        None,
        "UNKNOWN",
        "EXACT",
        "COLLECTION_ONLY",
        "BUCKET",
        "HOUR",
        "DAY",
        "BUCKET_1H",
        "BUCKET_1D",
        "BUCKET_1M",
        "BUCKET(1h)",
    ),
    *(
        "BUCKET(60m)",
        "BUCKET(1.50h)",
        "BUCKET(300s)",
        "BUCKET( 1h )",
        "BUCKET(0s)",
        "BUCKET()",
        "BUCKET(1x)",
        "BUCKET(1h",
        "x",
        "",
    ),
    *(
        "exact",
        "BUCKET(0.0000001s)",
        "BUCKET(1us)",
        "BUCKET(0.5us)",
        "BUCKET(1500ms)",
        "BUCKET(2w)",
        "BUCKET(1h)\n",
        "BUCKET(1h\n)",
        5,
        1.5,
        True,
    ),
    *(
        "BUCKET(1.5s)",
        "BUCKET(00001h)",
        "BUCKET(.5h)",
        "BUCKET(1.h)",
        "BUCKET(1h)x",
        "BUCKET((1h))",
        "BUCKET(12345678901234567890123456789.5us)",
    ),
]


SIZES = [
    *(
        ("none", None),
        ("text", "1h"),
        ("text", "60m"),
        ("text", "30m"),
        ("text", "300s"),
        ("text", " 5m "),
        ("text", "0s"),
        ("text", "5"),
    ),
    *(
        ("text", ""),
        ("text", "-5s"),
        ("raw", 300),
        ("raw", 1.5),
        ("raw", [300, "s"]),
        ("tuple", [3600, "s"]),
        ("tuple", [1.5, "h"]),
    ),
    *(
        ("tuple", [Decimal("3600.0"), "s"]),
        ("tuple", [True, "s"]),
        ("tuple", [None, "s"]),
        ("microseconds", 3600 * 10**6),
    ),
    *(
        ("microseconds", 1500000),
        ("microseconds", 1),
        ("microseconds", 0),
        ("microseconds", -1500000),
        ("microseconds", 90061000001),
    ),
]


def random_time_text(rng):
    date = rng.choice(
        [
            "2026-12-24",
            "20261224",
            "2026-W52-4",
            "2026W524",
            "2026-W52",
            "2024-02-29",
            "1969-12-31",
            "2026W52",
        ]
    )
    clock = rng.choice(
        ["01:02:03", "010203", "01:02", "0102", "01", "23:59:59", "24:00", "24:00:00", "00:00:00"]
    )
    fraction = rng.choice(
        ["", "", "." + "".join(rng.choice("0123456789") for _ in range(rng.randrange(1, 10))), ",5"]
    )
    zone = rng.choice(
        ["", "Z", "+00:00", "+03:00", "-0530", "+01", "+05:30:15", "-00:00:00.5", "+01:00:00.123456"]
    )
    text = date + rng.choice(["T", " ", "t", "_"]) + clock + fraction + zone
    if rng.random() < 0.5:
        return text
    chars = list(text)
    place = rng.randrange(len(chars))
    if rng.random() < 0.5:
        del chars[place]
    else:
        chars[place] = rng.choice("0123456789-:T.WZ+ ")
    return "".join(chars)


def random_epoch(rng):
    value = (
        rng.choice([1e8, 1.8e9, 1e11, 1.8e12, 1e14, 1.8e15, 2.5e11, 2.6e14])
        * rng.uniform(0.9, 1.1)
        * rng.choice([1, 1, 1, -1])
    )
    return rng.choice([int(value), value, round(value, 3), str(abs(int(value))), str(abs(round(value, 2)))])


def time_cases(rng):
    path = "internal/timeprec/testdata/golden/parse.jsonl.gz"
    values = TIMES + [random_time_text(rng) for _ in range(4000)] + [random_epoch(rng) for _ in range(1000)]
    for number, value in enumerate(values):
        yield path, f"parse {number}", parse_time, (value,)
        if value is not None and (number < len(TIMES) or number % 5 == 0):
            yield path, f"iso {number}", iso, (value,)
    path = "internal/timeprec/testdata/golden/precision.jsonl.gz"
    for precision in PRECISIONS:
        for number, (kind, size) in enumerate(SIZES):
            yield path, f"normalize {precision!r} {number}", normalize, (precision, kind, size)
    texts = [value for value in PRECISIONS if value is None or isinstance(value, str) and value]
    for precision in texts:
        yield path, f"duration {precision!r}", bucket_microseconds, (precision,)
        yield path, f"boundary {precision!r}", boundary, (AT, precision)
        for value in (None, AT):
            for reason in (None, "WHY"):
                for anchor in (None, "START", "END", "UNSPECIFIED", "MIDDLE"):
                    name = f"timestamp {value} {precision!r} {reason} {anchor}"
                    yield path, name, timestamp, (value, precision, reason, anchor)
    for number, value in enumerate([AT, "2026-10-18T03:00:00.5+03:00", 1766534400]):
        yield path, f"collection {number}", collection, (value,)
    path = "internal/timeprec/testdata/golden/propagate.jsonl.gz"
    for number, (record, field, aliases, size, reason) in enumerate(propagations(rng)):
        yield path, f"propagate {number}", propagate, (record, field, aliases, size, reason)


def propagations(rng):
    for field, prefix in (("at", "at"), ("published_at", "published")):
        for precision in (
            None,
            "EXACT",
            "COLLECTION_ONLY",
            "BUCKET",
            "HOUR",
            "BUCKET(1h)",
            "BUCKET(1.5s)",
            "UNKNOWN",
            "x",
        ):
            for value in (AT, None, "bad"):
                yield {field: value, prefix + "_prec": precision}, field, [], None, None
                yield {field: value, field + "_precision": precision}, field, [], None, "WHY"
                yield (
                    {field: value, prefix + "_prec": precision, field + "_bucket_size_s": 3600},
                    field,
                    [],
                    None,
                    None,
                )
                yield {field: {"value": value, "precision": precision}}, field, [], None, None
    yield {}, "at", [], None, None
    declared = [
        None,
        "EXACT",
        "COLLECTION_ONLY",
        "BUCKET",
        "HOUR",
        "BUCKET(1h)",
        "BUCKET(60m)",
        "BUCKET(3600s)",
        "DAY",
        "UNKNOWN",
        "x",
    ]
    anchors = [None, "START", "END", "UNSPECIFIED", "MIDDLE", 5, ""]
    reasons = [None, "", "A", "B"]
    likely = ["BUCKET(1h)", "BUCKET", "HOUR", "EXACT", None]
    for _ in range(4000):
        field = rng.choice(["at", "published_at"])
        record = {}
        value = rng.choice([AT, AT, AT, None, "2026-10-18T05:00:00.25+05:00", 1766534400, "bad"])
        if rng.random() < 0.3:
            nested = {rng.choice(["value", "ts"]): value}
            for key, pool in (
                ("precision", likely),
                ("prec", declared),
                ("precision_reason", reasons),
                ("bucket_anchor", anchors),
            ):
                if rng.random() < 0.4:
                    nested[key] = rng.choice(pool)
            record[field] = nested
        elif rng.random() < 0.95:
            record[field] = value
        names = [field + "_prec", field + "_precision", "published_prec", "timestamp_precision"]
        for name in names:
            if rng.random() < 0.35:
                record[name] = rng.choice(likely if rng.random() < 0.8 else declared)
            if rng.random() < 0.25:
                record[name + "_reason"] = rng.choice(reasons)
        if rng.random() < 0.35:
            record[field + "_bucket_anchor"] = rng.choice(anchors[: 4 if rng.random() < 0.8 else 7])
        if rng.random() < 0.15:
            record[field + "_bucket_size_s"] = rng.choice([3600, 3600.0, "3600", 60, None, 0, "x"])
        if rng.random() < 0.2:
            record[field + "_reason"] = rng.choice(reasons)
        aliases = rng.choice([[], [], ["timestamp_precision"], [field + "_prec", "timestamp_precision"]])
        yield (
            record,
            field,
            aliases,
            rng.choice([None, None, None, "1h", "2h"]),
            rng.choice([None, None, "WHY"]),
        )
