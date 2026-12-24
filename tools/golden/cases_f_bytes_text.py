import difflib
import html
import html.entities
import sys

from cases_f_bytes_shared import TEXTS, random_text

from tank.ops_progress import clipped
from tank.telegram_inbox import utf16_length, utf16_prefix


def ranges(test):
    found = []
    for code in range(sys.maxunicode + 1):
        if test(chr(code)):
            if found and found[-1][1] == code - 1:
                found[-1][1] = code
            else:
                found.append([code, code])
    return found


def printable_ranges():
    return ranges(str.isprintable)


def space_ranges():
    return ranges(str.isspace)


def word_ranges():
    return ranges(lambda char: char == "_" or char.isalnum())


def case_mappings(start, end):
    rows = []
    for code in range(start, end):
        char = chr(code)
        if 0xD800 <= code < 0xE000:
            continue
        row = [char.lower(), char.upper(), char.capitalize(), char.casefold()]
        if row != [char] * 4:
            rows.append([code, *row])
    return rows


def is_final(text, at):
    return text.lower()[at] == "ς"


def sigma_context(start, end):
    """How each code point next to a capital sigma decides between the medial and the final form."""
    rows = []
    for code in range(start, end):
        if 0xD800 <= code < 0xE000:
            continue
        char = chr(code)
        row = [is_final(char + "Σ", -1), is_final("A" + char + "Σ", -1)]
        row += [is_final("AΣ" + char, 1), is_final("AΣ" + char + "A", 1)]
        if row != [False, False, True, True]:
            rows.append([code, *row])
    return rows


def strip(text):
    return [text.strip(), text.lstrip(), text.rstrip()]


def strip_chars(text, chars):
    return text.strip(chars)


def split(text):
    return [text.split(), text.splitlines(), " ".join(text.split())]


def cases_of(text):
    return [text.lower(), text.upper(), text.capitalize(), text.casefold()]


def length(text):
    return [len(text), utf16_length(text)]


def cut(text, start, end):
    return text[start:end]


def clip_utf16(text, limit):
    return clipped(text, limit)


def escape(text):
    return html.escape(text)


def unescape(text):
    return html.unescape(text)


def ratio(left, right):
    return difflib.SequenceMatcher(None, left, right).ratio()


def opcodes(left, right):
    return [list(code) for code in difflib.SequenceMatcher(None, left, right).get_opcodes()]


def unified(left, right, context):
    return list(difflib.unified_diff(left, right, fromfile="a/T.md", tofile="b/T.md", n=context, lineterm=""))


def text_cases(rng):
    path = "internal/pytext/testdata/golden/unicode.jsonl.gz"
    yield path, "space", space_ranges, ()
    yield path, "word", word_ranges, ()
    for start in (*range(0, 0x20000, 0x8000), 0xE0000):
        yield path, f"sigma context {start:x}", sigma_context, (start, start + 0x8000)
    for start in range(0, sys.maxunicode + 1, 0x4000):
        yield path, f"case mappings {start:x}", case_mappings, (start, start + 0x4000)
    path = "internal/pytext/testdata/golden/text.jsonl.gz"
    samples = TEXTS + [random_text(rng, limit=40) for _ in range(300)]
    samples += [random_text(rng, "aΣΑσ'.:\u0301 -İ", 9) for _ in range(300)]
    samples += [random_text(rng, " \t\n\r\x0b\x0c\x1c\x1f\x85\u2028ab", 15) for _ in range(300)]
    for number, text in enumerate(samples):
        for function in (strip, split, cases_of, length, escape):
            yield path, f"{function.__name__} {number}", function, (text,)
        yield path, f"strip_chars {number}", strip_chars, (text, "._ é😀a")
        yield path, f"cut {number}", cut, (text, rng.randrange(-15, 15), rng.randrange(-15, 15))
        yield path, f"prefix {number}", utf16_prefix, (text, rng.randrange(12))
        yield path, f"clip {number}", clip_utf16, (" ".join(text.split()), rng.randrange(1, 12))
    path = "internal/pytext/testdata/golden/unescape.jsonl.gz"
    names = sorted(html.entities.html5)
    for start in range(0, len(names), 50):
        chunk = names[start : start + 50]
        yield path, f"entities {start}", unescape, (" ".join("&" + name for name in chunk),)
        yield (
            path,
            f"entities without semicolon {start}",
            unescape,
            (" ".join("&" + name.rstrip(";") for name in chunk),),
        )
        yield (
            path,
            f"entities with a tail {start}",
            unescape,
            (" ".join("&" + name.rstrip(";") + "x;" for name in chunk),),
        )
    codes = [
        *range(0x100),
        0xD7FF,
        0xD800,
        0xDFFF,
        0xE000,
        0xFDCF,
        0xFDD0,
        0xFDEF,
        0xFFFE,
        0xFFFF,
        0x1FFFE,
        0x1F600,
        0x10FFFF,
        0x110000,
    ]
    yield path, "decimal references", unescape, ("".join(f"&#{code};|&#{code}|" for code in codes),)
    yield path, "hexadecimal references", unescape, ("".join(f"&#x{code:x};|&#X{code:X}|" for code in codes),)
    odd = [
        "&",
        "&&amp;",
        "&;",
        "&#;",
        "&#x;",
        "&#xg",
        "& amp;",
        "&amp",
        "&ampamp;",
        "&notit;",
        "&notin;",
        "&NOTIN;",
        "&é;",
        "&ltx",
    ]
    odd += [
        "&" + "a" * 40 + ";",
        "&amp;lt;",
        "&#99999999999999999999;",
        "&#00065;",
        "a&b=c&copy=1",
        "&lt;b&gt;",
        "&quot;&#x27;&#39;&apos;",
    ]
    odd += [
        "&amp" + "é" * 31 + ";",
        "&" + "é" * 32 + ";",
        "&hellip;&nbsp;&mdash;",
        "&acE;&NotEqualTilde;",
        "&semi;x;",
        "&#x1F600",
    ]
    for number, text in enumerate(odd):
        yield path, f"odd {number}", unescape, (text,)
    for number in range(300):
        yield path, f"random {number}", unescape, (random_text(rng, "&&&#x;;amplt0123gé \n<", 25),)
    path = "internal/pytext/testdata/golden/difflib.jsonl.gz"
    for number in range(400):
        alphabet = rng.choice(["ab", "abcdef ", "абвгд ab", "😀xyz"])
        limit = rng.choice([5, 20, 60, 500])
        left = random_text(rng, alphabet, limit)
        right = (
            mutate_lines(rng, list(left), alphabet)
            if rng.random() < 0.7
            else list(random_text(rng, alphabet, limit))
        )
        yield path, f"ratio {number}", ratio, (left, "".join(right))
    yield path, "ratio of long texts", ratio, ("the quick brown fox " * 40, "the quick red fox " * 40)
    for number in range(400):
        words = [f"line {n}" for n in range(rng.choice([3, 8, 400]))] + [""]
        left = [rng.choice(words) for _ in range(rng.choice([0, 1, 6, 30, 260]))]
        right = mutate_lines(rng, left, words)
        yield path, f"opcodes {number}", opcodes, (left, right)
        yield path, f"unified {number}", unified, (left, right, number % 4)


def mutate_lines(rng, items, pool):
    items = list(items)
    for _ in range(rng.randrange(6)):
        place = rng.randrange(len(items) + 1)
        if rng.random() < 0.5:
            items.insert(place, rng.choice(pool))
        elif place < len(items):
            del items[place : place + rng.randrange(1, 4)]
    return items
