import base64
import gzip
import json
from pathlib import Path

import feedparser

from tank.sources import parsers

ROOT = Path(__file__).resolve().parents[2]
FEEDPARSER = "internal/sourceparse/feedparser/testdata/"
HTMLDOC = "internal/sourceparse/htmldoc/testdata/"


def plain(value):
    if isinstance(value, dict):
        fields = dict(value).items()
        return {key: None if key.endswith("_parsed") else plain(field) for key, field in fields}
    if isinstance(value, (list, tuple)):
        return [plain(item) for item in value]
    return value


def document(payload):
    parsed = feedparser.parse(payload)
    return {
        "version": parsed.version or "",
        "problem": str(parsed.bozo_exception) if parsed.bozo else "",
        "entries": [plain(entry) for entry in parsed.entries],
    }


def clean(payload):
    return parsers.text(payload)


def saved(path):
    return json.loads(gzip.decompress((ROOT / path).read_bytes()))


SPACES = (
    'xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:media="http://search.yahoo.com/mrss/" '
    'xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" '
    'xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:slash="http://purl.org/rss/1.0/modules/slash/" '
    'xmlns:admin="http://webns.net/mvcb/" xmlns:other="http://example.org/other" '
    'xmlns:xhtml="http://www.w3.org/1999/xhtml" xmlns:wfw="http://wellformedweb.org/CommentAPI/"'
)


def rss(item, channel="", version="2.0", head='<?xml version="1.0" encoding="utf-8"?>'):
    return (
        f'{head}<rss version="{version}" {SPACES}><channel><title>F</title>{channel}'
        f"<item><guid>1</guid>{item}</item></channel></rss>"
    )


def atom(entry, feed="", attributes=""):
    return (
        f'<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom" {attributes} {SPACES}>'
        f"<title>F</title>{feed}<entry><id>1</id>{entry}</entry></feed>"
    )


DOCTYPE = """<?xml version="1.0"?>
<!DOCTYPE rss PUBLIC "-//X//DTD" "http://e.org/rss.dtd" [
<!-- c --><!ENTITY name "Va&#108;ue"><!ENTITY other 'x &name; y'><!ENTITY ext SYSTEM "u"><!ENTITY % p "q">
<!ELEMENT rss (channel, item*)><!ATTLIST rss version (a|b) #REQUIRED x CDATA 'd' y NMTOKEN #IMPLIED>
<!NOTATION n SYSTEM "s"><?pi in subset?>
]>
"""
DOCUMENTS = {
    "itunes": rss(
        "<itunes:owner><itunes:name>N</itunes:name><itunes:email>e@e.org</itunes:email></itunes:owner>"
        '<itunes:category text="Tech"><itunes:category text="Sub"/></itunes:category><itunes:image href="i.png"/>'
        "<itunes:explicit>yes</itunes:explicit><itunes:block>yes</itunes:block><itunes:keywords>a, b c</itunes:keywords>"
        "<itunes:subtitle>s</itunes:subtitle><itunes:summary>sum</itunes:summary><itunes:author>A</itunes:author>"
    ),
    "itunes clean": rss("<itunes:explicit>clean</itunes:explicit><itunes:explicit>no</itunes:explicit>"),
    "itunes channel": rss(
        "",
        '<itunes:owner><itunes:name>N</itunes:name></itunes:owner><itunes:image href="i.png"/>'
        '<itunes:category text="Tech"/><itunes:explicit>true</itunes:explicit>',
    ),
    "media": rss(
        '<media:content url="u" type="video/mp4" duration="5"/><media:thumbnail url="t" width="5"/>'
        '<media:thumbnail>plain</media:thumbnail><media:title type="html">&lt;b&gt;t&lt;/b&gt;</media:title>'
        '<media:description>d</media:description><media:credit role="r" scheme="s">C</media:credit>'
        '<media:category scheme="x" label="L">cat</media:category><media:player url="p">embed</media:player>'
        '<media:keywords>k, l</media:keywords><media:rating>nonadult</media:rating><media:license href="l">L</media:license>'
        '<media:restriction relationship="allow">us</media:restriction><media:group><media:content url="g"/></media:group>'
    ),
    "dublin core": rss(
        "<dc:creator>Jo (jo@e.org)</dc:creator><dc:date>2026-10-16</dc:date><dc:subject>a, b</dc:subject>"
        "<dc:publisher>P</dc:publisher><dc:contributor>C</dc:contributor><dc:rights>R</dc:rights>"
        "<dc:title>T</dc:title><dc:description>D</dc:description><dc:language>en</dc:language>"
        "<dc:identifier>i</dc:identifier><dc:source>s</dc:source>"
    ),
    "dublin terms": rss(
        "<dcterms:created>2026-01-01</dcterms:created><dcterms:issued>2026-01-02</dcterms:issued>"
        "<dcterms:modified>2026-01-03</dcterms:modified>"
        "<dcterms:valid>start=2026-01-01;end=2026-02-01;scheme=W3C-DTF</dcterms:valid><dcterms:abstract>A</dcterms:abstract>"
    ),
    "rss items": rss(
        '<author>jo@e.org (Jo)</author><source url="s">Src</source><enclosure url="e" length="5" type="t"/>'
        "<comments>c</comments><link>l</link><expirationDate>2026</expirationDate><slash:comments>5</slash:comments>"
        "<wfw:commentRss>w</wfw:commentRss><other:thing a='1'>o</other:thing><unknown>u</unknown><empty/>"
        "<fullitem>full</fullitem><xhtml:body><p>b</p></xhtml:body><newLocation>http://e.org/n</newLocation>"
    ),
    "channel": rss(
        "<title>t</title>",
        '<cloud domain="d" port="80"/><textInput><title>T</title><description>D</description><name>N</name>'
        "<link>L</link></textInput><image><url>u</url><title>I</title><link>L</link><width>5</width><height>x</height>"
        '<description>D</description></image><generator>G</generator><admin:generatorAgent rdf:resource="r" '
        'xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/><admin:errorReportsTo rdf:resource="m" '
        'xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/><webMaster>w@e.org</webMaster>'
        "<managingEditor>Ed (ed@e.org)</managingEditor><copyright>c</copyright><ttl>60</ttl><docs>d</docs>"
        "<category>top</category><language>en</language><lastBuildDate>2026</lastBuildDate>",
    ),
    **{
        f"version {value}": rss("", version=value)
        for value in ("0.91", "0.92", "0.93", "0.94", "2.1", "3", "")
    },
    "netscape": '<!DOCTYPE rss PUBLIC "-//Netscape Communications//DTD RSS 0.91//EN" '
    '"http://my.netscape.com/publish/formats/rss-0.91.dtd">'
    + rss("<title>&eacute;</title>", version="0.91", head=""),
    "markup": rss(
        "<title>&lt;script&gt;x&lt;/script&gt;a&lt;b onclick='y'&gt;c&lt;/b&gt;</title>"
        "<description>&lt;p style='color: red; position: fixed'&gt;x &lt;!-- c --&gt;&lt;?php y ?&gt;"
        "&lt;a href='javascript:z'&gt;1&lt;/a&gt;&lt;a href='/r?a=1&amp;amp;b=2'&gt;2&lt;/a&gt;"
        '&lt;object&gt;&lt;embed src=q&gt;&lt;/object&gt;&lt;!DOCTYPE x&gt;&lt;img src=x.png alt="q>"&gt;'
        "&lt;svg viewBox='0'&gt;&lt;path d='M'/&gt;&lt;/svg&gt;&lt;math&gt;&lt;mi&gt;x&lt;/mi&gt;&lt;/math&gt;</description>"
    ),
    **{
        f"embedded declaration {number}": rss(
            f"<description>a <![CDATA[<b>x</b>{text}<i>y</i>]]></description>"
        )
        for number, text in enumerate(
            [
                "<!DOCTYPE html PUBLIC '-//W3C' \"u\">",
                "<!DOCTYPE x [<!ELEMENT a (b)><!ATTLIST a b (c|d) 'e' f CDATA #IMPLIED><!NOTATION n SYSTEM 's'> %p; ]>",
                "<!DOCTYPE x [<!ENTITY e 'v'><!ENTITY % q 'v'><!-- c --><?p?>]>",
                "<!DOCTYPE x [<!BAD a>]>",
                "<!DOCTYPE x [ a",
                "<!DOCTYPE x 'open",
                "<!ELEMENT a>",
                "<!-- open",
                "<!-->",
                "<![if IE]>q<![endif]>",
                "<![CDATA[z]]&gt;",
                "<![bad",
                "<!>",
                "<!a -- c --  b>",
                "<?php echo 1 ?>",
                "<? open",
            ]
        )
    },
    "plain text": rss("<title>1 &amp;lt; 2</title><description>a &lt; b &amp;amp; c > d</description>"),
    "two descriptions": rss("<description>one</description><description>two</description>"),
    "summary after content": rss(
        "<content:encoded>c</content:encoded><description>d</description><summary>s</summary>"
    ),
    "atom people": atom(
        "<author><name>A</name><uri>u</uri><email>a@e.org</email></author><author><name>B</name></author>"
        "<contributor><name>C</name><url>h</url></contributor>"
    ),
    "atom parts": atom(
        '<title type="text">a &lt; b</title><summary type="xhtml"><xhtml:div>s <xhtml:b>b</xhtml:b></xhtml:div></summary>'
        '<content type="text/plain">p &lt;q&gt;</content><content type="application/xml"><x y="1">z</x></content>'
        '<content type="image/png">aGk=</content><content type="html" xml:base="http://e.org/x/">'
        "&lt;a href='y'&gt;1&lt;/a&gt;</content><content src='http://e.org/f' type='video/mp4'/>"
        '<link rel="enclosure" href="e"/><link rel="self" href="s"/><link href="h" type="text/html"/>'
        '<link rel="via" href="v"/><rights>r</rights><source><id>sid</id><title>st</title></source>'
        '<category term="t" scheme="s" label="l"/><published>2026-10-16T00:00:00Z</published>'
    ),
    "atom base": atom('<link href="rel"/><id>rel</id>', "", 'xml:base="http://e.org/base/" xml:lang="fr"'),
    "atom 0.3": '<feed version="0.3" xmlns="http://purl.org/atom/ns#"><tagline>t</tagline><modified>2026</modified>'
    '<entry><id>1</id><title mode="escaped" type="text/html">&lt;b&gt;x&lt;/b&gt;</title><issued>2025</issued>'
    '<created>2024</created><modified>2026</modified><content mode="base64" type="text/html">PGI+eDwvYj4=</content>'
    "<info>i</info></entry></feed>",
    "atom without a namespace": "<feed><entry><id>1</id><title>t</title></entry></feed>",
    "cdf": '<channel href="c"><item href="h" lastmod="2026"><title>t</title><abstract>a</abstract></item></channel>',
    "rdf 0.9": '<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" '
    'xmlns="http://my.netscape.com/rdf/simple/0.9/"><channel><title>c</title></channel>'
    "<item><title>t</title><link>l</link></item></rdf:RDF>",
    "doctype": DOCTYPE + rss("<title>&name; &other;</title>", head=""),
    "doctype only": DOCTYPE + rss("<title>plain</title>", head=""),
    "broken with doctype": DOCTYPE + rss("<title>&name; &other; & b</title>", head=""),
    "undefined prefix": '<rss version="2.0"><channel><item><guid>1</guid><q:r>x</q:r></item></channel></rss>',
    "loose": "<rss version=2.0><channel><item><guid>1</guid><title a=1 b='2' c>x &copy; &#150; &#x41; &bad; & y<br>"
    "<!-- c --><![CDATA[ d ]]><?p?></title><link>http://e.org/?a=1&b=2&amp;c</link></item></channel>",
    "loose atom": '<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>1</id><content type="xhtml">'
    '<div xmlns="http://www.w3.org/1999/xhtml">a & <b>b</b><img src="x"/></div></content></entry>',
    "tags": rss("<tags>a, b</tags><keywords>c d</keywords><category>a|b;c</category>"),
}
ENCODED = {
    "utf-8 with a mark": ("utf-8-sig", 'encoding="utf-8"'),
    "utf-16": ("utf-16", 'encoding="utf-16"'),
    "utf-16 big": ("utf-16-be", 'encoding="utf-16"'),
    "utf-16 little": ("utf-16-le", ""),
    "utf-32": ("utf-32", 'encoding="utf-32"'),
    "utf-32 big": ("utf-32-be", 'encoding="utf-32"'),
    "ebcdic": ("cp037", 'encoding="cp037"'),
    "latin declared": ("latin-1", 'encoding="iso-8859-1"'),
    "latin undeclared": ("latin-1", ""),
    "latin called utf-8": ("latin-1", 'encoding="utf-8"'),
    "windows": ("cp1252", 'encoding="windows-1252"'),
    "windows called latin": ("cp1252", 'encoding="iso-8859-1"'),
    "cyrillic": ("cp1251", 'encoding="windows-1251"'),
    "cyrillic undeclared": ("cp1251", ""),
    "koi": ("koi8-r", 'encoding="koi8-r"'),
    "japanese": ("shift_jis", 'encoding="shift_jis"'),
    "chinese": ("gb2312", 'encoding="gb2312"'),
    "unknown": ("utf-8", 'encoding="nonsense"'),
}
WORDS = {"cp1251": "Привет", "koi8-r": "Привет", "shift_jis": "日本", "gb2312": "中文", "cp1252": "“é” €"}
MARKUP = [
    "",
    " ",
    "a<b>c</b>d",
    "x<!--c-->y",
    "<title>t</title><p>a</p>",
    "<template>t</template>b",
    "<svg><title>s</title></svg>",
    "<script>a</script><style>b</style><noscript>c</noscript>d",
    "<header>a</header><main>b<footer>c</footer></main><nav>d</nav>",
    "&amp;&lt;&nbsp;&#8217;&copy&bogus;",
    "<p>a<b",
    "<table>a<tr><td>b</table>c",
    "<textarea><b>a</b></textarea>",
    "a\u00a0\u2003b\u200bc",
    "<html><frameset><frame></frameset></html>",
]


def cases():
    path = FEEDPARSER + "golden/documents.jsonl.gz"
    for name, payload in DOCUMENTS.items():
        yield path, name, document, [payload.encode()]
    for name, (codec, declared) in ENCODED.items():
        head = f'<?xml version="1.0" {declared}?>'
        word = WORDS.get(codec, "Café")
        yield path, "encoding " + name, document, [rss(f"<title>{word}</title>", head=head).encode(codec)]
    for number, payload in enumerate(saved(FEEDPARSER + "inputs/mutated.json.gz")):
        yield path, f"mutated {number}", document, [base64.b64decode(payload)]
    path = HTMLDOC + "golden/text.jsonl.gz"
    for number, payload in enumerate(MARKUP + saved(HTMLDOC + "inputs/markup.json.gz")):
        yield path, f"markup {number}", clean, [payload]
    encoded = '<html><head><meta charset="windows-1251"></head><body>Привет</body></html>'
    yield path, "declared charset", clean, [encoded]
