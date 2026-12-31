"""Draw the PostgreSQL and ClickHouse schemas from the SQL files that create them."""

import argparse
import html
import re
import subprocess
import sys
from dataclasses import dataclass, field
from pathlib import Path

PG_DIR = "internal/store/migrations"
CH_FILES = ("internal/marketdb/clickhouse.sql", "internal/marketdb/clickhouse_retention.sql")

SANS = "'Helvetica Neue', Helvetica, Arial, 'Liberation Sans', sans-serif"
MONO = "Menlo, 'DejaVu Sans Mono', 'Liberation Mono', monospace"
MONO_RATIO = 0.602
INK = "#1A202C"
MUTED = "#718096"
LINE = "#CBD5E0"
RED = "#E00000"
WASH = "#FDE3E3"
ROW = 17
NOTE_ROW = 12.5
NOTE_SIZE = 8.8
LANE = 8
MARGIN = 40

GROUPS = {
    "intake": ("#2B6CB0", "#EBF4FF", "news: feeds, items and what was read from them"),
    "event": ("#2F855A", "#F0FFF4", "stories, their decisions and dates"),
    "agent": ("#2C7A7B", "#E6FFFA", "conversations with the agent"),
    "market": ("#6B46C1", "#FAF5FF", "market calculations"),
    "reader": ("#C05621", "#FFFAF0", "Telegram and fact sheets"),
    "capture": ("#B7791F", "#FFFFF0", "capture orders and supply readings"),
    "system": ("#4A5568", "#EDF2F7", "bookkeeping, and tables that Tank does not use"),
}

PG_LAYOUT = (
    ("feeds", "items", "supply_obs"),
    ("agent_sessions", "agent_messages", "token_sheets"),
    ("events", "milestones", "schema_migrations"),
    ("decisions", "token_analyses", "capture_targets"),
    ("telegram_messages", "preserved_market_days"),
)

PG_GROUP = {
    "feeds": "intake",
    "items": "intake",
    "events": "event",
    "decisions": "event",
    "milestones": "event",
    "agent_sessions": "agent",
    "agent_messages": "agent",
    "token_analyses": "market",
    "telegram_messages": "reader",
    "token_sheets": "reader",
    "capture_targets": "capture",
    "supply_obs": "capture",
}

LINE_COLORS = {
    "events": "#2F855A",
    "items": "#2B6CB0",
    "agent_sessions": "#0E7490",
    "decisions": "#6B46C1",
    "token_sheets": "#C05621",
}

CH_LAYOUT = (
    ("klines_1m", "readings", "preserved_days"),
    ("flow_bars_1m", "liq_obs", "preserved_days_refresh"),
    ("trades", "book_summaries"),
)

BADGES = {
    "PK": ("#F6E05E", "#744210"),
    "FK": ("#BEE3F8", "#2A4365"),
    "UK": ("#E9D8FD", "#44337A"),
    "KEY": ("#F6E05E", "#744210"),
    "DAY": ("#BEE3F8", "#2A4365"),
    "VER": ("#C6F6D5", "#22543D"),
}


@dataclass
class Column:
    name: str
    type: str
    required: bool = False
    note: str = ""
    badges: list = field(default_factory=list)
    refs: list = field(default_factory=list)
    mark: str = ""
    comment: str = ""


@dataclass
class Table:
    name: str
    kind: str = "table"
    comment: str = ""
    columns: list = field(default_factory=list)
    notes: list = field(default_factory=list)
    links: list = field(default_factory=list)
    facts: list = field(default_factory=list)
    named: dict = field(default_factory=dict)
    mark: str = ""

    def column(self, name):
        for column in self.columns:
            if column.name == name:
                return column
        raise ValueError(f"{self.name}: no column {name}")


def squeeze(text):
    return re.sub(r"\s+", " ", text).strip()


def statements(sql):
    out, part, depth, i = [], [], 0, 0
    while i < len(sql):
        if sql.startswith("--", i):
            end = sql.find("\n", i)
            i = len(sql) if end < 0 else end
            continue
        if sql.startswith("$$", i):
            end = sql.index("$$", i + 2) + 2
            part.append(sql[i:end])
            i = end
            continue
        char = sql[i]
        if char == "'":
            end = i + 1
            while sql[end] != "'" or sql[end + 1 : end + 2] == "'":
                end += 2 if sql[end] == "'" else 1
            part.append(sql[i : end + 1])
            i = end + 1
            continue
        depth += (char == "(") - (char == ")")
        if char == ";" and depth == 0:
            out.append("".join(part).strip())
            part = []
        else:
            part.append(char)
        i += 1
    if "".join(part).strip():
        raise ValueError("the last statement does not end with a semicolon")
    return [s for s in out if s]


def split_list(text):
    out, start, depth, quoted = [], 0, 0, False
    for i, char in enumerate(text):
        if char == "'":
            quoted = not quoted
        if quoted:
            continue
        depth += (char == "(") - (char == ")")
        if char == "," and depth == 0:
            out.append(text[start:i].strip())
            start = i + 1
    out.append(text[start:].strip())
    return [p for p in out if p]


def bracket(text, start):
    depth, quoted = 0, False
    for i in range(start, len(text)):
        if text[i] == "'":
            quoted = not quoted
        if quoted:
            continue
        depth += (text[i] == "(") - (text[i] == ")")
        if depth == 0:
            return text[start + 1 : i], i + 1
    raise ValueError("unbalanced brackets")


def literal(text):
    return text.strip()[1:-1].replace("''", "'")


def names(text):
    return [n.strip() for n in text.split(",")]


def bare(name):
    return name.removeprefix("tank.")


SHORT_TYPES = {
    "timestamptz": "timestamptz",
    "double precision": "float8",
    "bigint": "int8",
    "smallint": "int2",
    "int": "int4",
    "boolean": "bool",
}


def short_type(text):
    base = text.removesuffix("[]")
    return SHORT_TYPES.get(base, base) + ("[]" if text.endswith("[]") else "")


COLUMN_END = r"\s+(?:NOT NULL|DEFAULT|PRIMARY KEY|REFERENCES|GENERATED|UNIQUE|CHECK)\b"


def pg_column(table, text):
    name, rest = text.split(None, 1)
    column = Column(name, short_type(re.split(COLUMN_END, rest)[0].strip()))
    column.required = "NOT NULL" in rest or "PRIMARY KEY" in rest
    if "PRIMARY KEY" in rest:
        column.badges.append("PK")
    if re.search(r"\bUNIQUE\b", rest):
        column.badges.append("UK")
    if "GENERATED ALWAYS AS" in rest and "IDENTITY" not in rest:
        column.note = "generated"
    table.columns.append(column)
    ref = re.search(r"\bREFERENCES\s+tank\.(\w+)", rest)
    if ref:
        table.links.append(([name], ref[1], []))


def pg_constraint(table, text):
    name = re.match(r"CONSTRAINT\s+(\w+)\s+", text)
    text = re.sub(r"^CONSTRAINT\s+\w+\s+", "", text)
    inner, end = bracket(text, text.index("("))
    known = len(table.notes)
    if text.startswith("PRIMARY KEY"):
        for name in names(inner):
            table.column(name).badges.append("PK")
    elif text.startswith("UNIQUE"):
        for name in names(inner):
            table.column(name).badges.append("UK")
        table.notes.append(f"UNIQUE ({squeeze(inner)})")
    elif text.startswith("FOREIGN KEY"):
        ref = re.search(r"REFERENCES\s+tank\.(\w+)\s*\(([^)]*)\)", text[end:])
        table.links.append((names(inner), ref[1], names(ref[2])))
    elif text.startswith("CHECK"):
        table.notes.append("CHECK " + squeeze(inner))
    else:
        raise ValueError(f"{table.name}: cannot read {text[:60]}")
    if name:
        table.named[name[1]] = table.notes[known:]


def pg_grant(tables, text):
    text = squeeze(text)
    if " ON SCHEMA " in text:
        return
    rights, rest = text.removeprefix("GRANT ").split(" ON ", 1)
    target, roles = rest.split(" TO ", 1)
    every = target.startswith("ALL TABLES")
    for table in tables.values():
        if every or f"tank.{table.name}" in names(target):
            for role in names(roles):
                table.facts.append((role, rights))


def pg_alter(tables, text):
    match = re.match(r"ALTER TABLE\s+(?:ONLY\s+)?tank\.(\w+)\s+(.*)", text, re.S)
    if not match:
        raise ValueError(f"cannot read {text[:60]}")
    table = tables[match[1]]
    for action in split_list(match[2]):
        if re.match(r"ADD\s+(CONSTRAINT|CHECK|UNIQUE|FOREIGN|PRIMARY)\b", action):
            pg_constraint(table, re.sub(r"^ADD\s+", "", action))
        elif re.match(r"ADD\s", action):
            pg_column(table, re.sub(r"^ADD\s+(COLUMN\s+)?(IF NOT EXISTS\s+)?", "", action))
        elif re.match(r"DROP\s+COLUMN\s", action):
            gone = re.sub(r"^DROP\s+COLUMN\s+(IF EXISTS\s+)?", "", action).split()[0]
            table.columns = [c for c in table.columns if c.name != gone]
            table.links = [link for link in table.links if gone not in link[0]]
        elif re.match(r"DROP\s+CONSTRAINT\s", action):
            gone = re.sub(r"^DROP\s+CONSTRAINT\s+(IF EXISTS\s+)?", "", action).split()[0]
            for note in table.named.pop(gone, []):
                table.notes.remove(note)
        elif not re.match(r"ALTER\s+COLUMN\s+\w+\s+SET\s+DEFAULT\s", action):
            raise ValueError(f"{table.name}: cannot read {action[:60]}")


def pg_statement(tables, text):
    created = re.match(r"CREATE TABLE\s+(?:IF NOT EXISTS\s+)?tank\.(\w+)\s*", text)
    if created:
        table = tables[created[1]] = Table(created[1])
        for part in split_list(bracket(text, created.end())[0]):
            if re.match(r"(CONSTRAINT|PRIMARY KEY|UNIQUE|FOREIGN KEY|CHECK)\b", part):
                pg_constraint(table, part)
            else:
                pg_column(table, part)
        return
    view = re.match(r"CREATE (?:OR REPLACE )?VIEW\s+tank\.(\w+)\s+AS\s+SELECT\s+(.*?)\s+FROM\s", text, re.S)
    if view:
        table = tables.setdefault(view[1], Table(view[1], "view"))
        table.columns = []
        for part in split_list(re.sub(r"^DISTINCT\s+", "", view[2])):
            value, name = re.split(r"\s+AS\s+", part)
            table.columns.append(Column(name, value.rsplit("::", 1)[1] if "::" in value else ""))
        return
    index = re.match(r"CREATE (UNIQUE )?INDEX\s+\w+\s+ON\s+tank\.(\w+)\s*(.*)", text, re.S)
    if index:
        tables[index[2]].notes.append(squeeze(f"{'UNIQUE ' if index[1] else ''}INDEX {index[3]}"))
        return
    comment = re.match(r"COMMENT ON (TABLE|VIEW)\s+tank\.(\w+)\s+IS\s+(.*)", text, re.S)
    if comment:
        tables[comment[2]].comment = literal(comment[3])
        return
    dropped = re.match(r"DROP (?:TABLE|VIEW)\s+(?:IF EXISTS\s+)?tank\.(\w+)", text)
    if dropped:
        tables.pop(dropped[1], None)
    elif text.startswith("ALTER TABLE"):
        pg_alter(tables, text)
    elif text.startswith("GRANT"):
        pg_grant(tables, text)


def pg_sources(root, ref=None):
    if ref is None:
        return [(p.name, p.read_text()) for p in sorted((root / PG_DIR).glob("*.sql"))]
    listing = subprocess.run(
        ["git", "-C", str(root), "ls-tree", "-r", "--name-only", ref, "--", PG_DIR],
        check=True,
        capture_output=True,
        text=True,
    ).stdout.split()
    return [
        (
            Path(name).name,
            subprocess.run(
                ["git", "-C", str(root), "show", f"{ref}:{name}"],
                check=True,
                capture_output=True,
                text=True,
            ).stdout,
        )
        for name in sorted(listing)
        if name.endswith(".sql")
    ]


def pg_model(root, ref=None):
    tables = {}
    for _, sql in pg_sources(root, ref):
        for statement in statements(sql):
            pg_statement(tables, statement)
    for table in tables.values():
        for sources, target, targets in table.links:
            if not targets:
                targets.extend(c.name for c in tables[target].columns if "PK" in c.badges)
            for source, column in zip(sources, targets, strict=True):
                table.column(source).badges.append("FK")
                table.column(source).refs.append(f"{target}.{column}")
    return tables


def mark_changes(old, new):
    for name, table in new.items():
        if name not in old:
            table.mark = "added"
            continue
        before = {c.name: c for c in old[name].columns}
        for column in table.columns:
            was = before.pop(column.name, None)
            if was is None:
                column.mark = "added"
            elif (was.type, was.required, was.badges, was.refs) != (
                column.type,
                column.required,
                column.badges,
                column.refs,
            ):
                column.mark = "changed"
        for column in before.values():
            column.mark = "removed"
            table.columns.append(column)
        if old[name].notes != table.notes:
            table.mark = "changed"
    for name, table in old.items():
        if name not in new:
            table.mark = "removed"
            table.links = []
            new[name] = table


def ch_column(text):
    match = re.match(r"`?(\w+)`?\s+(.*)", text, re.S)
    rest = match[2]
    comment = re.search(r"COMMENT\s+('(?:[^']|'')*')", rest)
    codec = re.search(r"\bCODEC\((.*)\)\s*$", rest, re.S)
    kind = squeeze(re.split(r"\s+(?:COMMENT|CODEC|DEFAULT)\b", rest)[0])
    column = Column(
        match[1], kind.replace("LowCardinality(", "LC(").replace("DateTime64(6, 'UTC')", "DateTime64(6)")
    )
    column.required = "Nullable(" not in kind
    column.note = squeeze(codec[1]) if codec else ""
    column.comment = literal(comment[1]) if comment else ""
    return column


def ch_model(root):
    tables = {}
    for file in CH_FILES:
        for text in statements((root / file).read_text()):
            ch_statement(tables, text)
    return tables


def ch_statement(tables, text):
    created = re.match(r"CREATE TABLE\s+(?:IF NOT EXISTS\s+)?mkt\.(\w+)\s*", text)
    if created:
        table = tables[created[1]] = Table(created[1])
        inner, end = bracket(text, created.end())
        for part in split_list(inner):
            if part.startswith("CONSTRAINT"):
                table.notes.append("CHECK " + squeeze(part.split("CHECK", 1)[1]))
            else:
                table.columns.append(ch_column(part))
        tail = squeeze(text[end:])
        comment = re.search(r"COMMENT\s+('(?:[^']|'')*')", tail)
        table.comment = literal(comment[1]) if comment else ""
        engine = re.search(r"ENGINE = (\w+\([^)]*\))", tail)[1]
        partition = re.search(r"PARTITION BY (\w+\((\w+)\))", tail)
        order = re.search(r"ORDER BY (\([^)]*\)|\w+)", tail)[1]
        table.facts = [("engine", engine), ("order by", order)]
        if partition:
            table.facts.insert(1, ("partition", partition[1]))
            table.column(partition[2]).badges.append("DAY")
        for name in names(order.strip("()")):
            table.column(name).badges.insert(0, "KEY")
        table.column(re.search(r"\((\w+)\)", engine)[1]).badges.append("VER")
        return
    view = re.match(
        r"CREATE MATERIALIZED VIEW\s+mkt\.(\w+)\s+(REFRESH .*?)\s+TO\s+mkt\.(\w+)\s+AS\s+(.*)", text, re.S
    )
    if view:
        table = tables[view[1]] = Table(view[1], "refreshed view")
        table.facts = [
            ("refresh", squeeze(view[2]).removeprefix("REFRESH ")),
            ("writes to", f"mkt.{view[3]}"),
        ]
        table.notes.append(squeeze(view[4]))
        return
    altered = re.match(r"ALTER TABLE\s+mkt\.(\w+)\s+MODIFY\s+(TTL|SETTING)\s+(.*)", text, re.S)
    if altered:
        tables[altered[1]].notes.append(f"{altered[2]} {squeeze(altered[3])}")
        return
    if not text.startswith("CREATE DATABASE"):
        raise ValueError(f"cannot read {text[:60]}")


def esc(text):
    return html.escape(str(text), quote=True)


def label(x, y, text, size=10.0, fill=INK, mono=False, weight=None, anchor=None, strike=False):
    extra = f' font-weight="{weight}"' if weight else ""
    extra += f' text-anchor="{anchor}"' if anchor else ""
    extra += ' text-decoration="line-through"' if strike else ""
    family = MONO if mono else SANS
    return f'<text x="{x:.1f}" y="{y:.1f}" font-family="{family}" font-size="{size}" fill="{fill}"{extra}>{esc(text)}</text>'


def badge(x, y, name):
    fill, ink = BADGES[name]
    width = 6 + len(name) * 5.2
    return (
        f'<rect x="{x:.1f}" y="{y:.1f}" width="{width:.1f}" height="11" rx="2.5" fill="{fill}"/>'
        + label(x + width / 2, y + 8.3, name, 7.6, ink, weight=700, anchor="middle")
    ), width


def wrap(text, limit):
    lines, line = [], ""
    for word in text.split():
        while len(word) > limit:
            head, word = word[:limit], word[limit:]
            if line:
                lines.append(line)
                line = ""
            lines.append(head)
        if line and len(line) + 1 + len(word) > limit:
            lines.append(line)
            line = word
        else:
            line = f"{line} {word}".strip()
    return [*lines, line] if line else lines


class Box:
    def __init__(self, table, color, tint, prefix, faded=False):
        self.table, self.color, self.tint, self.prefix, self.faded = table, color, tint, prefix, faded
        self.x = self.y = self.w = 0.0

    def measure(self):
        columns = self.table.columns
        self.badge_w = max([sum(8 + len(b) * 5.2 for b in dict.fromkeys(c.badges)) for c in columns] or [0])
        self.name_w = max([len(c.name) for c in columns] or [0]) * MONO_RATIO * 10.6
        self.type_w = max([len(c.type) for c in columns] or [0]) * MONO_RATIO * 9.6
        self.note_w = max([len(self.tail(c)) for c in columns] or [0]) * MONO_RATIO * 8.6
        return 10 + self.badge_w + 6 + self.name_w + 14 + self.type_w + 12 + 20 + self.note_w + 10

    @staticmethod
    def tail(column):
        return ", ".join(f"→ {r}" for r in column.refs) or column.note

    def place(self, x, y, w):
        self.x, self.y, self.w = x, y, w
        self.about = wrap(self.table.comment, int((w - 20) / 4.75))
        limit = int((w - 20) / (MONO_RATIO * NOTE_SIZE))
        fact_lines = [f"{k}: {v}" for k, v in self.table.facts]
        self.foot = [line for note in [*self.table.notes, *fact_lines] for line in self.hang(note, limit)]
        self.head = 27 + len(self.about) * NOTE_ROW + 5
        self.body = self.head + len(self.table.columns) * ROW + 4
        self.h = self.body + (len(self.foot) * NOTE_ROW + 9 if self.foot else 0)

    @staticmethod
    def hang(text, limit):
        first, *rest = wrap(text.replace("','", "', '"), limit - 2)
        return [first, *("  " + line for line in rest)]

    def row_y(self, name):
        index = [c.name for c in self.table.columns].index(name)
        return self.y + self.head + index * ROW + ROW / 2

    def draw(self):
        t, x, y, w = self.table, self.x, self.y, self.w
        color = RED if t.mark in ("added", "removed") else self.color
        dash = ' stroke-dasharray="5 3"' if t.kind != "table" else ""
        out = [
            f'<g opacity="{0.35 if self.faded else 1}">',
            f'<rect x="{x:.1f}" y="{y:.1f}" width="{w:.1f}" height="{self.h:.1f}" rx="5" fill="#fff" stroke="{color}" stroke-width="1.4"{dash}/>',
            f'<path d="M{x:.1f},{y + self.head - 2:.1f} V{y + 5:.1f} Q{x:.1f},{y:.1f} {x + 5:.1f},{y:.1f} H{x + w - 5:.1f} '
            f'Q{x + w:.1f},{y:.1f} {x + w:.1f},{y + 5:.1f} V{y + self.head - 2:.1f} Z" fill="{self.tint}" stroke="{color}" stroke-width="1.4"/>',
            label(x + 10, y + 18, self.prefix + t.name, 13.5, color, weight=700, strike=t.mark == "removed"),
        ]
        if t.kind != "table" or t.mark:
            out.append(label(x + w - 10, y + 18, t.mark or t.kind, 9.5, color, anchor="end"))
        for i, line in enumerate(self.about):
            out.append(label(x + 10, y + 31 + i * NOTE_ROW, line, 9.4, "#4A5568"))
        for i, column in enumerate(t.columns):
            out.append(self.draw_row(column, y + self.head + i * ROW, i))
        if self.foot:
            top = y + self.body
            out.append(f'<path d="M{x:.1f},{top:.1f} H{x + w:.1f}" stroke="{LINE}" stroke-width="1"/>')
            for i, line in enumerate(self.foot):
                pad = 2 * MONO_RATIO * NOTE_SIZE if line.startswith("  ") else 0
                out.append(
                    label(x + 10 + pad, top + 12.5 + i * NOTE_ROW, line.strip(), NOTE_SIZE, MUTED, mono=True)
                )
        out.append("</g>")
        return "".join(out)

    def draw_row(self, column, top, index):
        x, w = self.x, self.w
        ink = RED if column.mark else INK
        out = []
        if column.mark or index % 2:
            fill = WASH if column.mark else "#F7FAFC"
            out.append(
                f'<rect x="{x + 1:.1f}" y="{top:.1f}" width="{w - 2:.1f}" height="{ROW}" fill="{fill}"/>'
            )
        at = x + 10
        for name in dict.fromkeys(column.badges):
            mark, width = badge(at, top + 3, name)
            out.append(mark)
            at += width + 2
        strike = column.mark == "removed"
        bold = 700 if {"PK", "KEY"} & set(column.badges) else None
        at = x + 10 + self.badge_w + 6
        out.append(label(at, top + 12.3, column.name, 10.6, ink, mono=True, weight=bold, strike=strike))
        at += self.name_w + 14
        out.append(
            label(
                at, top + 12.3, column.type, 9.6, ink if column.mark else "#4A5568", mono=True, strike=strike
            )
        )
        at += self.type_w + 12
        if column.required:
            out.append(label(at, top + 12.3, "NN", 8.4, MUTED, mono=True))
        out.append(label(at + 20, top + 12.3, self.tail(column), 8.6, MUTED, mono=True))
        return "".join(out)


def rounded(points, radius=6):
    d = f"M{points[0][0]:.1f},{points[0][1]:.1f}"
    for (x0, y0), (x1, y1), (x2, y2) in zip(points, points[1:], points[2:], strict=False):
        before = abs(x1 - x0) + abs(y1 - y0)
        after = abs(x2 - x1) + abs(y2 - y1)
        r = min(radius, before / 2, after / 2)
        if r < 0.5:
            d += f" L{x1:.1f},{y1:.1f}"
            continue
        ax, ay = x1 - (x1 - x0) / before * r, y1 - (y1 - y0) / before * r
        bx, by = x1 + (x2 - x1) / after * r, y1 + (y2 - y1) / after * r
        d += f" L{ax:.1f},{ay:.1f} Q{x1:.1f},{y1:.1f} {bx:.1f},{by:.1f}"
    return d + f" L{points[-1][0]:.1f},{points[-1][1]:.1f}"


def crow(x, y, side, color):
    tip = x + side * 10
    return f'<path d="M{tip:.1f},{y:.1f} L{x:.1f},{y - 5:.1f} M{tip:.1f},{y:.1f} L{x:.1f},{y + 5:.1f}" stroke="{color}" stroke-width="1.3" fill="none"/>'


def bar(x, y, side, color):
    at = x + side * 6
    return f'<path d="M{at:.1f},{y - 5:.1f} V{y + 5:.1f}" stroke="{color}" stroke-width="1.8"/>'


@dataclass
class Edge:
    source: str
    column: str
    target: str
    key: str
    start: int = 0
    end: int = 0
    start_side: int = 1
    end_side: int = -1
    lanes: list = field(default_factory=list)
    top: float = 0.0


def route_edges(tables, place):
    edges = []
    for table in tables.values():
        for sources, target, targets in table.links:
            edge = Edge(table.name, sources[-1], target, targets[-1])
            a, b = place[table.name], place[target]
            if a == b:
                side = 1 if a else 0
                edge.start = edge.end = a if side else 0
                edge.start_side = edge.end_side = 1
            elif abs(a - b) == 1:
                edge.start = edge.end = min(a, b)
                edge.start_side = 1 if a < b else -1
                edge.end_side = -edge.start_side
            else:
                edge.start = a if a < b else a - 1
                edge.start_side = 1 if a < b else -1
                edge.end = b if a > b else b - 1
                edge.end_side = 1 if a > b else -1
            edges.append(edge)
    return edges


def arrange(boxes, layout, edges, top):
    long = [e for e in edges if e.start != e.end]
    for i, edge in enumerate(long):
        edge.top = top + i * LANE
    top += len(long) * LANE + 16 if long else 0
    lanes = {g: [] for g in range(len(layout))}
    for edge in edges:
        for gutter in dict.fromkeys((edge.start, edge.end)):
            lanes[gutter].append(edge)
    x, bottom, starts = float(MARGIN), 0.0, []
    for g, column in enumerate(layout):
        members = [boxes[name] for name in column if name in boxes]
        width = max(max(box.measure() for box in members), 330)
        y = top
        for box in members:
            box.place(x, y, width)
            y += box.h + 30
        bottom = max(bottom, y - 30)
        starts.append(x + width)
        x += width + (44 + len(lanes[g]) * LANE if g < len(layout) - 1 or lanes[g] else 0)
    for gutter, members in lanes.items():
        for i, edge in enumerate(members):
            edge.lanes.append((gutter, starts[gutter] + 22 + i * LANE))
    return x, bottom


def draw_edges(edges, boxes, faded):
    out = []
    for edge in edges:
        a, b = boxes[edge.source], boxes[edge.target]
        ay, by = a.row_y(edge.column), b.row_y(edge.key)
        ax = a.x + a.w if edge.start_side > 0 else a.x
        bx = b.x + b.w if edge.end_side > 0 else b.x
        lanes = dict(edge.lanes)
        first, last = lanes[edge.start], lanes[edge.end]
        points = [(ax, ay), (first, ay)]
        points += [(first, edge.top), (last, edge.top)] if edge.start != edge.end else []
        points += [(last, by), (bx, by)]
        color = LINE_COLORS.get(edge.target, "#4A5568")
        out.append(
            f'<g opacity="{0.35 if faded else 0.95}"><path d="{rounded(points)}" fill="none" stroke="{color}" stroke-width="1.3"/>'
            + crow(ax, ay, edge.start_side, color)
            + bar(bx, by, edge.end_side, color)
            + "</g>"
        )
    return out


def document(width, height, parts):
    return "\n".join(
        [
            f'<svg xmlns="http://www.w3.org/2000/svg" width="{width:.0f}" height="{height:.0f}" viewBox="0 0 {width:.0f} {height:.0f}">',
            f'<rect width="{width:.0f}" height="{height:.0f}" fill="#fff"/>',
            *parts,
            "</svg>",
            "",
        ]
    )


def legend(x, y, entries):
    out = []
    for name, text in entries:
        mark, width = badge(x, y - 8.5, name)
        out += [mark, label(x + width + 5, y, text, 10.5, "#4A5568")]
        x += width + 5 + len(text) * 5.3 + 18
    return out, x


def render_pg(root, base_ref=None):
    tables = pg_model(root)
    if base_ref:
        mark_changes(pg_model(root, base_ref), tables)
    placed = {name for column in PG_LAYOUT for name in column}
    layout = [[n for n in column if n in tables] for column in PG_LAYOUT]
    layout[-1] += sorted(set(tables) - placed)
    place = {name: i for i, column in enumerate(layout) for name in column}
    for table in tables.values():
        rights = {}
        for role, right in table.facts:
            rights.setdefault(role, []).append(right)
        table.facts = [
            (f"rights of {role}", ", ".join(rights[role]))
            for role in ("tank", "tank_agent")
            if role in rights
        ]
    boxes = {}
    for name, table in tables.items():
        color, tint, _ = GROUPS[PG_GROUP.get(name, "system")]
        faded = bool(base_ref) and not table.mark and not any(c.mark for c in table.columns)
        boxes[name] = Box(table, color, tint, "tank.", faded)
    edges = route_edges(tables, place)
    width, bottom = arrange(boxes, layout, edges, 150)
    width += MARGIN
    count = sum(t.kind == "table" for t in tables.values() if t.mark != "removed")
    views = sum(t.kind == "view" for t in tables.values() if t.mark != "removed")
    files = ", ".join(name for name, _ in pg_sources(root))
    title = "Tank: PostgreSQL schema" + (f", changes since {base_ref}" if base_ref else "")
    parts = [
        label(MARGIN, 48, title, 26, weight=700),
        label(
            MARGIN,
            70,
            f"Schema tank: {count} tables, {views} view{'s' if views != 1 else ''}, {len(edges)} foreign keys. "
            f"Drawn by scripts/render_db_schema.py from {PG_DIR}/ ({files}).",
            12,
            MUTED,
        ),
    ]
    marks, at = legend(
        MARGIN,
        96,
        (("PK", "primary key"), ("FK", "foreign key"), ("UK", "part of a unique key")),
    )
    parts += marks
    parts.append(
        label(
            at,
            96,
            "NN not null.  Lines: the fork is the row that refers, the bar is the row referred to; the colour is that of the table referred to.  "
            "tank_replay_agent has the rights of tank_agent.",
            10.5,
            "#4A5568",
        )
    )
    at = float(MARGIN)
    for color, tint, text in GROUPS.values():
        parts.append(
            f'<rect x="{at:.1f}" y="110" width="14" height="11" rx="2" fill="{tint}" stroke="{color}" stroke-width="1.3"/>'
        )
        parts.append(label(at + 19, 119, text, 10.5, "#4A5568"))
        at += 19 + len(text) * 5.3 + 18
    parts += draw_edges(edges, boxes, bool(base_ref))
    parts += [box.draw() for box in boxes.values()]
    return document(width, bottom + MARGIN, parts)


def render_ch(root):
    tables = ch_model(root)
    placed = {name for column in CH_LAYOUT for name in column}
    layout = [[n for n in column if n in tables] for column in CH_LAYOUT]
    layout[-1] += sorted(set(tables) - placed)
    boxes = {}
    for name, table in tables.items():
        about = [f"{c.name}: {c.comment}." for c in table.columns if c.comment]
        table.notes = [*about, *table.notes]
        color, tint, _ = GROUPS["system" if name.startswith("preserved") else "capture"]
        boxes[name] = Box(table, color, tint, "mkt.")
    width, bottom = arrange(boxes, layout, [], 118)
    width += MARGIN
    count = sum(t.kind == "table" for t in tables.values())
    parts = [
        label(MARGIN, 48, "Tank: ClickHouse schema", 26, weight=700),
        label(
            MARGIN,
            70,
            f"Database mkt: {count} tables and {len(tables) - count} refreshed view. "
            f"Drawn by scripts/render_db_schema.py from {' and '.join(CH_FILES)}.",
            12,
            MUTED,
        ),
    ]
    marks, at = legend(
        MARGIN,
        96,
        (
            ("KEY", "sorting key: one row per key"),
            ("DAY", "partition by UTC day"),
            ("VER", "the newest wins"),
        ),
    )
    parts += marks
    parts.append(
        label(
            at,
            96,
            "NN not nullable.  LC: LowCardinality.  DateTime64(6): UTC, microseconds.  Last column: codec.  Read with FINAL.  "
            "A table without a TTL is kept for good.",
            10.5,
            "#4A5568",
        )
    )
    parts += [box.draw() for box in boxes.values()]
    return document(width, bottom + MARGIN, parts)


def export_png(path):
    subprocess.run(["rsvg-convert", "-z", "2", str(path), "-o", str(path.with_suffix(".png"))], check=True)
    print(path.with_suffix(".png"))


def main():
    parser = argparse.ArgumentParser(
        description="Render diagrams/tank_postgres_schema.svg and diagrams/tank_clickhouse_schema.svg "
        f"from {PG_DIR}/*.sql, {CH_FILES[0]} and {CH_FILES[1]}."
    )
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--check", action="store_true", help="exit 1 when a committed diagram is out of date")
    parser.add_argument(
        "--png", action="store_true", help="also export each SVG as a 2x PNG with rsvg-convert"
    )
    parser.add_argument(
        "--diff",
        metavar=("BASE_REF", "OUT_DIR"),
        nargs=2,
        help="write OUT_DIR/tank_postgres_schema.diff.{svg,png}: the schema against BASE_REF, changes in red",
    )
    args = parser.parse_args()
    if args.diff:
        out = Path(args.diff[1])
        out.mkdir(parents=True, exist_ok=True)
        path = out / "tank_postgres_schema.diff.svg"
        path.write_text(render_pg(args.root, args.diff[0]))
        export_png(path)
        return 0
    stale = []
    for name, svg in (
        ("tank_postgres_schema", render_pg(args.root)),
        ("tank_clickhouse_schema", render_ch(args.root)),
    ):
        path = args.root / "diagrams" / f"{name}.svg"
        if args.check:
            if not path.exists() or path.read_text() != svg:
                stale.append(f"diagrams/{name}.svg")
            continue
        path.write_text(svg)
        print(path)
        if args.png:
            export_png(path)
    if stale:
        print("Out of date: " + ", ".join(stale) + "; run scripts/render_db_schema.py --png", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
