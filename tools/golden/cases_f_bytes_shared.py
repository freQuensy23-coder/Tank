import struct

AT = "2026-10-18T00:00:00Z"


FLOATS = [
    *(0.0, -0.0, 1.0, -1.0, 0.1, 0.5, 1.5, 2.5, 2.675, 1.005, 1e-7, 1e-5, 1e-4, 0.00012345, 1e15, 1e16, 1e17),
    *(9999999999999998.0, 1e21, 1e22, 1e23, 1.7976931348623157e308, 5e-324, 2.2250738585072014e-308),
    *(123456789.123456789, 9007199254740993.0, 1 / 3, 2 / 3, 100.0, 14400.0, -1234.5, 0.005, 0.015, 0.025),
    *(0.125, 0.375, 0.565, 0.9995, 999.5, 1234.565, 0.045, 1e100, -2.5e-10),
]


SPECIAL_FLOATS = [float("nan"), float("inf"), float("-inf")]


TEXTS = [
    *(
        "",
        "a",
        "abc",
        "it's",
        'say "hi"',
        "both ' and \"",
        "back\\slash",
        "tab\tnew\nline\rend",
        "\x00\x01\x1f\x7f",
    ),
    *(
        "\x80\x85\x9f\xa0\xad",
        "Привет, мир",
        "naïve é",
        "日本語",
        "\u200b\u200e\u2028\u2029\u202f\ufeff",
        "<&>",
    ),
    *(
        "😀",
        "a😀b",
        "👩‍👩‍👧",
        "\U000e0001\U0010ffff",
        "\uffff\ufffe\ufffd",
        "\ue000",
        "\U0002ebf0\u2ffc",
        "e\u0301",
    ),
    *(
        "ΑΣ",
        "Σ",
        "ΟΔΥΣΣΕΥΣ ΣΑΣ",
        "ΑΣ.",
        "ΑΣ'Α",
        "İstanbul",
        "ıI",
        "straße",
        "ẞ",
        "ŉ",
        "ﬁ ﬂ ﬃ",
        "ǅ ǆ Ǆ",
        "ᏣᎳᎩ ꮳꮃꭹ",
    ),
    *(
        "  padded  ",
        "\x1c\x1d\x1e\x1f x \x1c",
        "a \t\n b\u3000c\u00a0d",
        "one\r\ntwo\rthree\n\nfour\x0bfive\x0csix",
    ),
    *(
        "x\x85y\u2028z\u2029",
        "trailing\n",
        "\n",
        "\r\n",
        "snake_case words-and 42",
        "١٢٣ ½ ² Ⅷ",
        "$TOKEN, #tag; @user",
    ),
]


SURROGATES = ["\ud800", "a\udfffb", "\ud83d\ud83d x", "ok \udc00\ud800 end"]


def random_float(rng):
    kind = rng.randrange(5)
    if kind == 0:
        while True:
            value = struct.unpack("<d", rng.randbytes(8))[0]
            if value == value and abs(value) != float("inf"):
                return value
    if kind == 1:
        return round(rng.uniform(-1e6, 1e6), rng.randrange(9))
    if kind == 2:
        return float(f"{rng.randrange(1, 10 ** rng.randrange(1, 18))}e{rng.randrange(-25, 25)}")
    if kind == 3:
        return float(rng.randrange(-(10**18), 10**18))
    return rng.uniform(-1, 1)


def random_text(rng, alphabet="", limit=12):
    pools = [
        "abc XYZ_09",
        "'\"\\/\n\r\t\b\f\x00\x1f\x7f",
        "éßИяΣσς",
        "\u2028\u2029\ufeff\u200b",
        "日本",
        "😀𝒳\U0010ffff",
        "<>&;#",
    ]
    return "".join(rng.choice(alphabet or rng.choice(pools)) for _ in range(rng.randrange(limit)))


def random_document(rng, depth=0):
    kind = rng.randrange(9 if depth < 4 else 7)
    if kind == 0:
        return rng.choice([None, True, False])
    if kind in (1, 2):
        return random_text(rng)
    if kind in (3, 4):
        return random_float(rng)
    if kind in (5, 6):
        return rng.randrange(-(10 ** rng.randrange(1, 30)), 10 ** rng.randrange(1, 30))
    if kind == 7:
        return [random_document(rng, depth + 1) for _ in range(rng.randrange(5))]
    return {random_text(rng): random_document(rng, depth + 1) for _ in range(rng.randrange(6))}
