from cases_sources_parsers_markup import document

DAMAGED = "internal/sourceparse/feedparser/testdata/golden/damaged.jsonl.gz"
BODY = (
    '<rss version="2.0"><channel><title>Новости</title>'
    "<item><guid>g</guid><title>Café</title></item></channel></rss>"
)
DOCTYPES = [
    "r&#0;ss",
    "r<bss>",
    "rss&",
    "rss=",
    "r:s&",
    "r:",
    "rss,",
    "rss+",
    "é<",
    "rss [",
    "rss>",
    "r:s:t",
    "r::s",
    "r|",
    "r)",
    "r?",
    "a:1",
    ":r&",
]
UNKNOWN_NAMES = [
    "unicode",
    "x-sjis",
    "x-cp1251",
    "x-gbk",
    "iso88591",
    "koi8",
    "replacement",
    "windows-874",
    "x-user-defined",
]
RDF = (
    '<rdf:RDF {} xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/">'
    '<item rdf:about="urn:uuid:1"><title>One</title></item></rdf:RDF>'
)


def declared(name):
    return f'<?xml version="1.0" encoding="{name}"?>'


def nested(depth):
    links = "".join(f'<!ENTITY a{level} "{f"&a{level - 1};" * 10}">' for level in range(1, depth))
    head = f'<?xml version="1.0"?><!DOCTYPE rss [<!ENTITY a0 "ha">{links}]>'
    return f"{head}{BODY.replace('Café', f'&a{depth - 1};')}".encode()


def cases():
    for name in DOCTYPES:
        yield DAMAGED, f"doctype {name}", document, [f"{declared('utf-8')}<!DOCTYPE {name}{BODY}".encode()]
    for name in UNKNOWN_NAMES:
        yield DAMAGED, f"utf-8 declared as {name}", document, [(declared(name) + BODY).encode()]
    for codec in ("utf-16", "utf-32"):
        yield DAMAGED, f"{codec} declared as unicode", document, [(declared("unicode") + BODY).encode(codec)]
    marked = (declared("utf-8-sig") + BODY).encode("utf-8-sig")
    yield DAMAGED, "utf-8-sig", document, [marked]
    yield DAMAGED, "utf-8-sig without a mark", document, [marked[3:]]
    yield DAMAGED, "a mark and a broken byte", document, [marked.replace("é".encode(), b"\xe9")]
    marked = (declared("windows-1250") + BODY).encode("utf-8-sig")
    yield DAMAGED, "a mark, another name and a broken byte", document, [marked.replace("é".encode(), b"\xe9")]
    for uri in ("http://wellformedweb.org/CommentAPI/", "http://purl.org/rss/1.0/", "http://e.org/own"):
        yield DAMAGED, f"empty prefix of {uri}", document, [RDF.format(f'xmlns:="{uri}"').encode()]
    for depth in (3, 8, 12):
        yield DAMAGED, f"entities nested {depth} deep", document, [nested(depth)]
