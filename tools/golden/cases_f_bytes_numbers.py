from decimal import Decimal, localcontext
from statistics import mean

from cases_f_bytes_shared import FLOATS, SPECIAL_FLOATS, random_float

from tank.analysis.truth import exact_context


def decimal_of(value):
    return Decimal(str(value))


def exactly(operation, values):
    with localcontext() as context:
        context.prec = 128
        exact_context(*values)
        return operation(*values)


def quotient(left, right):
    return exactly(lambda a, b: a / b, (left, right))


def wide(operation, *values):
    with localcontext() as context:
        context.prec = 5000
        return operation(*values)


def add(left, right):
    return wide(lambda a, b: a + b, left, right)


def subtract(left, right):
    return wide(lambda a, b: a - b, left, right)


def multiply(left, right):
    return wide(lambda a, b: a * b, left, right)


def total(values):
    return wide(lambda *items: sum(items, Decimal(0)), *values)


def decimal_mean(values):
    return exactly(lambda *items: mean(items), values)


def float_mean(values):
    return mean(values)


def to_float(value):
    return float(value)


def format_decimal(value, spec):
    return format(value, spec)


def format_float(value, spec):
    return format(value, spec)


def round_float(value, digits):
    return round(value, digits)


SPECS = [
    *(
        "+,.2f",
        "+.3g",
        "+.2%",
        "+.4%",
        ".1%",
        ".0%",
        "+,.0f",
        ",.0f",
        ".0f",
        ".2f",
        ".4f",
        ",.2f",
        ".6f",
        "+.0f",
        "+.1f",
    ),
    *(
        ".2e",
        "+.0e",
        ".3g",
        ".1g",
        ".0g",
        ".6g",
        "+,.3g",
        "g",
        "f",
        "%",
        "e",
        ".10f",
        ".28f",
        ",.3%",
        ".12g",
        "+,.12g",
    ),
]


def random_decimal(rng):
    digits = rng.randrange(10 ** rng.randrange(1, 32))
    return Decimal(f"{rng.choice(['', '-'])}{digits}E{rng.randrange(-24, 12)}")


def number_cases(rng):
    path = "internal/num/testdata/golden/arithmetic.jsonl.gz"
    texts = [
        *(
            "abc",
            "",
            " ",
            "1__2",
            "_1",
            "1_",
            " 1 ",
            "\u0661\u0662",
            "\x1c1",
            ".",
            ".5",
            "5.",
            "+5",
            "-5",
            "1e5",
            "1E-5",
        ),
        *(
            "1e0000000000001",
            "1e-0000000000000",
            "1e",
            "1e+",
            "e5",
            "1 2",
            "0x10",
            "1,000",
            "--1",
            "1.2.3",
            "\u00a01.10\u3000",
            "00.10",
        ),
        *("-0", "-0.00", "0e5", "1e+05", "True", "None", "𝟙𝟚", "²", "1\n"),
    ]
    scalars = [None, True, 5, -7, 10**40, *FLOATS]
    for number, value in enumerate([*texts, *scalars]):
        yield path, f"parse {number}", decimal_of, (value,)
    edges = [
        Decimal(text)
        for text in ("0", "-0", "0E+5", "0E-7", "1", "-1", "3", "7", "1E+3", "1E-30", "1E+60", "0.1", "2.50")
    ]
    pairs = [(left, right) for left in edges for right in edges]
    pairs += [(random_decimal(rng), random_decimal(rng)) for _ in range(500)]
    for number, pair in enumerate(pairs):
        yield path, f"add {number}", add, pair
        yield path, f"subtract {number}", subtract, pair
        yield path, f"multiply {number}", multiply, pair
        yield path, f"divide {number}", quotient, pair
    for number in range(200):
        values = [random_decimal(rng) for _ in range(number % 9)]
        yield path, f"sum {number}", total, (values,)
        yield path, f"mean {number}", decimal_mean, (values,)
        yield path, f"float mean {number}", float_mean, ([random_float(rng) for _ in range(number % 9)],)
    yield path, "float mean nan", float_mean, ([1.0, float("nan")],)
    yield path, "float mean inf", float_mean, ([1.0, float("inf")],)
    yield path, "float mean both", float_mean, ([float("-inf"), 2.0, float("inf")],)
    for number, value in enumerate(
        edges + [random_decimal(rng) for _ in range(400)] + [Decimal("1E+400"), Decimal("-1E-400")]
    ):
        yield path, f"float {number}", to_float, (value,)
    path = "internal/num/testdata/golden/format.jsonl.gz"
    decimals = [
        *(
            "0",
            "-0",
            "0.00",
            "0.0",
            "-0.004",
            "0.1000",
            "0.9995",
            "0.00000012345",
            "2.675",
            "1234.565",
            "0E+3",
            "0E-9",
        ),
        *(
            "1E+3",
            "1E+10",
            "123456789.987654321",
            "-999.5",
            "999.5",
            "9.995",
            "0.5",
            "1.5",
            "2.5",
            "-0.5",
            "0.0000005",
            "0.000001",
        ),
        *(
            "0.0000009996",
            "99.95",
            "12345",
            "-1234567.891",
            "0.005",
            "1E-40",
            "12345678901234567890123456789.5",
        ),
    ]
    for spec in SPECS:
        for number, value in enumerate(
            [Decimal(text) for text in decimals] + [random_decimal(rng) for _ in range(25)]
        ):
            yield path, f"decimal {spec} {number}", format_decimal, (value, spec)
        for number, value in enumerate(FLOATS + SPECIAL_FLOATS + [random_float(rng) for _ in range(40)]):
            yield path, f"float {spec} {number}", format_float, (value, spec)
    path = "internal/num/testdata/golden/round.jsonl.gz"
    for digits in (0, 1, 2, 3, 4, 6, 8, 12, 20, 400, -1, -2, -5):
        for number, value in enumerate(FLOATS + SPECIAL_FLOATS + [random_float(rng) for _ in range(30)]):
            yield path, f"{digits} digits {number}", round_float, (value, digits)
        for number in range(20):
            yield (
                path,
                f"{digits} digits, tie {number}",
                round_float,
                (number * 5 + 0.0 if digits < 0 else number / 8, digits),
            )
