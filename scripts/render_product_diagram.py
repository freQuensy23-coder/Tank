"""Render diagrams/tank_v0_product_view{,_en}.svg, the path of a news item, from JSON descriptions.

The JSON files are the only thing to edit. A zone has an id, a title and steps from top to bottom:
id, by (code, model, agent, code+model, agent+code), title ("|" breaks the line), lines, and optionally
kind "decision", next (label of the arrow down), stop (the end of the path, on the left), note (an
explanation beside the step), aside (a detour on the right that returns to the next step), skip (an arrow
to a later step), back (an arrow to an earlier step), send (a message in Telegram) and detached (no arrow
from the step above). The layout follows from the list. A text that does not fit its box is an error.
"""

import argparse
import difflib
import json
import subprocess
import sys
from html import escape
from pathlib import Path
from typing import Any

NAME = "tank_v0_product_view"
VARIANTS = {
    "ru": NAME,
    "en": f"{NAME}_en",
}
WIDTH = 1180
LEFT, MIDDLE, RIGHT = 150, 520, 1000
STOP_WIDTH, STEP_WIDTH, SIDE_WIDTH = 220, 430, 250
LINE = 17
GAP = 42
LABELS = ("label", "next", "ask")
PARTS = ("stop", "note", "aside", "send", "skip", "back")
LOCALES: dict[str, dict[str, Any]] = {
    "ru": {
        "actors": {
            "code": ("КОД", "code"),
            "model": ("МОДЕЛЬ-ФИЛЬТР", "model"),
            "agent": ("АГЕНТ", "agent"),
            "code+model": ("КОД + МОДЕЛЬ-ФИЛЬТР", "model"),
            "agent+code": ("АГЕНТ + КОД", "agent"),
        },
        "legend": (
            ("code", "жёсткое правило, без модели"),
            ("model", "маленький классификатор «да или нет»"),
            ("agent", "большая модель: ищет и рассуждает"),
        ),
        "sources_title": "1 · Источники новостей",
        "inbox_title": "Ты в Telegram",
    },
    "en": {
        "actors": {
            "code": ("CODE", "code"),
            "model": ("FILTER MODEL", "model"),
            "agent": ("AGENT", "agent"),
            "code+model": ("CODE + FILTER MODEL", "model"),
            "agent+code": ("AGENT + CODE", "agent"),
        },
        "legend": (
            ("code", "deterministic rule, no model"),
            ("model", "small yes/no classifier"),
            ("agent", "large model: searches and reasons"),
        ),
        "sources_title": "1 · News sources",
        "inbox_title": "You in Telegram",
    },
}
ACTORS = LOCALES["ru"]["actors"]
LEGEND = LOCALES["ru"]["legend"]
STYLE = """
text{font-family:Arial,"Helvetica Neue","Liberation Sans",sans-serif;fill:#1b2230;font-size:13px}
.h1{font-size:26px;font-weight:700}.sub{font-size:14px;fill:#5d6676}
.b{font-size:14px;font-weight:700}.zone-title{font-size:14px;font-weight:700;fill:#5d6676}
.who{font-size:10.5px;font-weight:700;letter-spacing:.6px}
.code{fill:#5d6676}.model{fill:#9a5b00}.agent{fill:#6b3fb5}
.label{font-size:12px;fill:#5d6676;paint-order:stroke;stroke:#e9ecf1;stroke-width:5px;stroke-linejoin:round}
.zone{fill:#e9ecf1}.step{fill:#fff;stroke:#8a93a3;stroke-width:1.5}
.by-agent{fill:#f3eefb;stroke:#6b3fb5}.stop{fill:#f0e6e4;stroke:#8a3b2e;stroke-width:1.5}
.inbox{fill:#e6edf9;stroke:#2a55a3;stroke-width:1.5}.message{fill:#fff;stroke:#2a55a3;stroke-width:1.5}
.arrow{fill:none;stroke:#8a93a3;stroke-width:1.6}.head{fill:#8a93a3}.head-changed{fill:#e00000}
.same{fill:#a9afb9}.new{fill:#e00000}.gone{fill:#e00000;text-decoration:line-through}
.changed{stroke:#e00000;stroke-width:3}
""".strip()

Json = dict[str, Any]
Text = tuple[str, str]


def locale_of(description: Json) -> dict[str, Any]:
    lang = str(description.get("lang", "ru"))
    if lang not in LOCALES:
        raise SystemExit(f"unknown diagram lang: {lang}")
    return LOCALES[lang]


def width_of(text: str, size: float = 13, bold: bool = False) -> float:
    narrow = sum(char in " .,:;·|!'()ilIjtfг" for char in text)
    wide = sum(char in "ШЩЮЖМФЫшщюжмфыWMmw@%" for char in text)
    units = (len(text) - narrow - wide) * 0.56 + narrow * 0.33 + wide * 0.83
    return units * size * (1.07 if bold else 1.0)


def titles(part: Json) -> list[str]:
    return str(part.get("title", "")).split("|")


def merge_lines(before: list[str], after: list[str]) -> list[Text]:
    merged: list[Text] = []
    for kind, a, b, c, d in difflib.SequenceMatcher(a=before, b=after, autojunk=False).get_opcodes():
        if kind == "equal":
            merged += [(line, "same") for line in after[c:d]]
        else:
            merged += [(line, "gone") for line in before[a:b]] + [(line, "new") for line in after[c:d]]
    return merged


def compare(before: Json | None, after: Json | None) -> Json:
    old, new = before or {}, after or {}
    shown = dict(after if after is not None else old)
    shown["titles"] = merge_lines(titles(old) if old else [], titles(new) if new else [])
    shown["texts"] = merge_lines(old.get("lines", []), new.get("lines", []))
    for key in LABELS:
        if key in old or key in new:
            shown[key] = merge_lines([old[key]] if key in old else [], [new[key]] if key in new else [])
    differs = any(old.get(key) != new.get(key) for key in ("title", "lines", "by", "kind", "to", "detached"))
    shown["state"] = (
        "gone" if after is None else "new" if before is None else "changed" if differs else "same"
    )
    for part in PARTS:
        if part in old or part in new:
            shown[part] = compare(old.get(part), new.get(part))
    return shown


def crowded(step: Json) -> bool:
    return ("aside" in step and ("stop" in step or "send" in step)) or ("send" in step and "note" in step)


def union(before: list[Json], after: list[Json]) -> list[tuple[Json | None, Json | None]]:
    pairs: list[tuple[Json | None, Json | None]] = []
    keys = [[item["id"] for item in items] for items in (before, after)]
    for kind, a, b, c, d in difflib.SequenceMatcher(a=keys[0], b=keys[1], autojunk=False).get_opcodes():
        if kind == "equal":
            pairs += zip(before[a:b], after[c:d], strict=True)
        else:
            pairs += [(item, None) for item in before[a:b]] + [(None, item) for item in after[c:d]]
    return pairs


def union_steps(before: list[Json], after: list[Json]) -> list[Json]:
    steps = []
    for old, new in union(before, after):
        shown = compare(old, new)
        steps += [compare(old, None), compare(None, new)] if old and new and crowded(shown) else [shown]
    return steps


def plain(description: Json) -> Json:
    for name, items in [("source", description["sources"]), ("zone", description["zones"])] + [
        ("step", zone["steps"]) for zone in description["zones"]
    ]:
        for item in items:
            if "id" not in item:
                raise SystemExit(f"a {name} needs an id: {item.get('title', '')}")

    def shown(part: Json) -> Json:
        copy = dict(part)
        copy["titles"] = [(line, "") for line in titles(part)]
        copy["texts"] = [(line, "") for line in part.get("lines", [])]
        copy["state"] = ""
        for key in LABELS:
            if key in part:
                copy[key] = [(part[key], "")]
        for name in PARTS:
            if name in part:
                copy[name] = shown(part[name])
        return copy

    return {
        "lang": description.get("lang", "ru"),
        "titles": [(description["title"], "")],
        "subtitles": [(description["subtitle"], "")],
        "sources": [shown(source) for source in description["sources"]],
        "zones": [
            {"titles": [(zone["title"], "")], "steps": [shown(step) for step in zone["steps"]]}
            for zone in description["zones"]
        ],
    }


def difference(before: Json, after: Json) -> Json:
    zones = []
    for old, new in union(before["zones"], after["zones"]):
        zones.append(
            {
                "titles": merge_lines(titles(old) if old else [], titles(new) if new else []),
                "steps": union_steps(old["steps"] if old else [], new["steps"] if new else []),
            }
        )
    return {
        "lang": after.get("lang", before.get("lang", "ru")),
        "titles": merge_lines([before["title"]], [after["title"]]),
        "subtitles": merge_lines([before["subtitle"]], [after["subtitle"]]),
        "sources": [compare(old, new) for old, new in union(before["sources"], after["sources"])],
        "zones": zones,
    }


class Drawing:
    def __init__(self, actors: dict[str, tuple[str, str]]) -> None:
        self.actors = actors
        self.back: list[str] = []
        self.arrows: list[str] = []
        self.front: list[str] = []
        self.labels: list[str] = []

    def text(self, x: float, y: float, line: str, style: str, anchor: str = "middle") -> None:
        self.front.append(
            f'<text x="{x:g}" y="{y:g}" text-anchor="{anchor}" class="{style}">{escape(line)}</text>'
        )

    def spans(self, x: float, y: float, prefix: str, line: list[Text], style: str, anchor: str) -> None:
        spans = [
            f'<tspan class="{state}">{escape(text)}</tspan>' if state else escape(text)
            for text, state in line
        ]
        self.labels.append(
            f'<text x="{x:g}" y="{y:g}" text-anchor="{anchor}" class="{style}">{prefix}{" ".join(spans)}</text>'
        )

    def arrow(self, points: list[tuple[float, float]], state: str = "") -> None:
        path = " ".join(f"{x:g},{y:g}" for x, y in points)
        changed, head = (" changed", "head-changed") if state in ("new", "gone") else ("", "head")
        self.arrows.append(f'<polyline points="{path}" class="arrow{changed}" marker-end="url(#{head})"/>')

    def label(self, x: float, y: float, line: list[Text]) -> None:
        if line:
            self.spans(x, y + 4, "", line, "label", "middle")

    def lines(self, x: float, y: float, part: Json, anchor: str = "middle") -> None:
        rows: list[tuple[str, str]] = []
        if "by" in part:
            who, style = self.actors[part["by"]]
            rows.append((who, f"who {style}"))
        rows += [(line, f"b {state}") for line, state in part["titles"]]
        rows += [(line, state) for line, state in part["texts"]]
        top = y - (len(rows) - 1) * LINE / 2 + 4
        for number, (line, style) in enumerate(rows):
            self.text(x, top + number * LINE, line, style.strip(), anchor)

    def box(self, x: float, y: float, width: float, height: float, part: Json, style: str) -> None:
        changed = " changed" if part["state"] not in ("", "same") else ""
        if part.get("kind") == "decision":
            points = f"{x:g},{y - height / 2:g} {x + width / 2:g},{y:g} {x:g},{y + height / 2:g} {x - width / 2:g},{y:g}"
            self.front.append(f'<polygon points="{points}" class="{style}{changed}"/>')
        else:
            self.front.append(
                f'<rect x="{x - width / 2:g}" y="{y - height / 2:g}" width="{width:g}" '
                f'height="{height:g}" rx="10" class="{style}{changed}"/>'
            )
        self.lines(x, y, part)


def rows_of(part: Json) -> int:
    return len(part["titles"]) + len(part["texts"]) + ("by" in part)


def height_of(part: Json) -> float:
    if part.get("kind") == "decision":
        return 70 + LINE * rows_of(part)
    return 24 + LINE * rows_of(part)


def shape_width(step: Json) -> float:
    if step.get("kind") != "decision":
        return STEP_WIDTH
    return 400 if len(step["titles"]) > 1 else 320


def check(part: Json, limit: float, where: str) -> None:
    for line, bold in [(t, True) for t, _ in part["titles"]] + [(t, False) for t, _ in part["texts"]]:
        if width_of(line, 14 if bold else 13, bold) > limit:
            raise SystemExit(f"{where}: the text does not fit: {line}")


def check_step(step: Json, actors: dict[str, tuple[str, str]]) -> None:
    name = step["id"]
    if step["by"] not in actors:
        raise SystemExit(f"{name}: unknown actor {step['by']}")
    check(step, 270 if step.get("kind") == "decision" else STEP_WIDTH - 20, name)
    if "stop" in step:
        check(step["stop"], STOP_WIDTH - 16, name)
    for part in ("aside", "send"):
        if part in step:
            check(step[part], SIDE_WIDTH - 16, name)
    if "note" in step:
        check(step["note"], 350 if "aside" not in step else 230, name)
    if crowded(step):
        raise SystemExit(
            f"{name}: no room: an aside excludes a stop and a message, a message excludes a note"
        )


def draw_step(d: Drawing, step: Json, y: float) -> None:
    width, height = shape_width(step), height_of(step)
    style = "step by-agent" if step["by"].startswith("agent") else "step"
    d.box(MIDDLE, y, width, height, step, style)
    left, right = MIDDLE - width / 2, MIDDLE + width / 2
    if "stop" in step:
        stop = step["stop"]
        edge = LEFT + STOP_WIDTH / 2
        d.box(LEFT, y, STOP_WIDTH, height_of(stop), stop, "stop")
        d.arrow([(left, y), (edge, y)], stop["state"])
        d.label((left + edge) / 2, y, stop.get("label", []))
    if "note" in step:
        note = step["note"]
        d.lines(LEFT - STOP_WIDTH / 2 if "aside" in step else 775, y, note, "start")
    if "send" in step:
        send = step["send"]
        edge = RIGHT - SIDE_WIDTH / 2
        d.box(RIGHT, y, SIDE_WIDTH, height_of(send), send, "message")
        shift = 14 if "ask" in send else 0
        d.arrow([(right, y + shift), (edge, y + shift)], send["state"])
        d.label((right + edge) / 2, y + (shift or -12 if send.get("label") else 0), send.get("label", []))
        if shift:
            d.arrow([(edge, y - shift), (right, y - shift)], send["state"])
            d.label((right + edge) / 2, y - shift, send["ask"])


def render(description: Json) -> str:
    loc = locale_of(description)
    actors = loc["actors"]
    d = Drawing(actors)
    d.spans(20, 40, "", description["titles"], "h1", "start")
    d.spans(20, 64, "", description["subtitles"], "sub", "start")
    x = 20.0
    for actor, meaning in loc["legend"]:
        who, style = actors[actor]
        d.text(x, 92, who, f"who {style}", "start")
        x += width_of(who, 11.5, True) + 14
        d.text(x, 92, meaning, "", "start")
        x += width_of(meaning) + 26
    top = 112.0
    sources = description["sources"]
    gap = 16
    width = (WIDTH - 80 - gap * (len(sources) - 1)) / len(sources)
    tall = max(height_of(source) for source in sources)
    d.back.append(
        f'<rect x="20" y="{top:g}" width="{WIDTH - 40}" height="{tall + 56:g}" rx="16" class="zone"/>'
    )
    d.text(40, top + 26, loc["sources_title"], "zone-title", "start")
    centre = top + 40 + tall / 2
    bend = top + tall + 66
    entry: list[tuple[float, float, str]] = []
    for number, source in enumerate(sources):
        check(source, width - 8, source["id"])
        at = 40 + width / 2 + number * (width + gap)
        d.box(at, centre, width, tall, source, "step")
        entry.append((at, MIDDLE + (number - (len(sources) - 1) / 2) * 18, source["state"]))
    source_bottom = centre + tall / 2
    y = bend + 10
    drawn: list[tuple[float, float, Json]] = []
    place: dict[str, tuple[float, float, Json]] = {}
    previous: Json | None = None
    messages: list[tuple[float, float]] = []
    for number, zone in enumerate(description["zones"]):
        zone_top = y
        d.spans(40, zone_top + 26, f"{number + 2} · ", zone["titles"], "zone-title", "start")
        y += 38
        for step in zone["steps"]:
            check_step(step, actors)
            if previous and "aside" in previous and step.get("detached") and not step["state"]:
                raise SystemExit(f"{previous['id']}: an aside needs a next step to return to")
            height = height_of(step)
            row = max(
                [height]
                + [height_of(step[part]) for part in ("stop", "note", "aside", "send") if part in step]
            )
            centre = y + row / 2
            draw_step(d, step, centre)
            upper = centre - height / 2
            if previous is None:
                for at, end, state in entry:
                    d.arrow([(at, source_bottom), (at, bend), (end, bend), (end, upper)], state)
            elif not step.get("detached"):
                before_y, before_height, _ = drawn[-1]
                lower = before_y + before_height / 2
                d.arrow([(MIDDLE, lower), (MIDDLE, upper)])
                label = previous.get("next", [])
                shift = width_of(" ".join(text for text, _ in label), 12) / 2 + 12
                d.label(MIDDLE + shift, lower + (upper - lower) * 0.4, label)
                if "aside" in previous:
                    aside = previous["aside"]
                    joint = MIDDLE + shape_width(step) / 2
                    corner = before_y + height_of(aside) / 2
                    d.arrow([(RIGHT, corner), (RIGHT, centre), (joint, centre)], aside["state"])
            if "aside" in step:
                aside = step["aside"]
                side, edge = MIDDLE + shape_width(step) / 2, RIGHT - SIDE_WIDTH / 2
                d.box(RIGHT, centre, SIDE_WIDTH, height_of(aside), aside, "step")
                d.arrow([(side, centre), (edge, centre)], aside["state"])
                d.label((side + edge) / 2, centre, aside.get("label", []))
            drawn.append((centre, height, step))
            if step["id"] not in place or step["state"] != "gone":
                place[step["id"]] = drawn[-1]
            if "send" in step:
                half = height_of(step["send"]) / 2
                messages.append((centre - half, centre + half))
            previous = step
            y += row + GAP
        y += 14 - GAP
        d.back.append(
            f'<rect x="20" y="{zone_top:g}" width="{WIDTH - 40}" height="{y - zone_top:g}" rx="16" class="zone"/>'
        )
        y += 14
    if previous and "aside" in previous and not previous["state"]:
        raise SystemExit(f"{previous['id']}: an aside needs a next step to return to")
    if messages:
        inbox_top = messages[0][0] - 36
        d.back.append(
            f'<rect x="{RIGHT - 145}" y="{inbox_top:g}" width="290" '
            f'height="{messages[-1][1] + 10 - inbox_top:g}" rx="16" class="inbox"/>'
        )
        d.text(RIGHT, inbox_top + 23, loc["inbox_title"], "zone-title")
    for at_y, _, step in drawn:
        half = shape_width(step) / 2
        for part, side in (("skip", 1), ("back", -1)):
            if part not in step:
                continue
            link = step[part]
            if link["to"] not in place:
                raise SystemExit(f"{step['id']}: {part} names an unknown step {link['to']}")
            to_y, to_height, target = place[link["to"]]
            track = MIDDLE + side * (STEP_WIDTH / 2 + (24 if part == "skip" else 42))
            if part == "skip":
                end = to_y - to_height / 2 - 9
                points = [(MIDDLE + half, at_y), (track, at_y), (track, end), (MIDDLE + 8, end)]
            else:
                corner = MIDDLE - shape_width(target) / 4
                level = to_y + to_height / 2 + 6
                points = [
                    (MIDDLE - half, at_y),
                    (track, at_y),
                    (track, level),
                    (corner, level),
                    (corner, to_y + to_height / 4 + 1),
                ]
            d.arrow(points, "new" if link["state"] == "changed" else link["state"])
            d.label(track, (at_y + points[2][1]) / 2, link.get("label", []))
    head = "".join(
        f'<marker id="{name}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="11" markerHeight="11" '
        f'markerUnits="userSpaceOnUse" orient="auto"><path d="M0,0 L10,5 L0,10 z" class="{name}"/></marker>'
        for name in ("head", "head-changed")
    )
    body = "\n".join([*d.back, *d.arrows, *d.front, *d.labels])
    title = escape(" ".join(text for text, _ in description["titles"]))
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {WIDTH} {y + 6:g}" width="{WIDTH}" '
        f'height="{y + 6:g}" role="img">\n<title>{title}</title>\n<style>{STYLE}</style>\n<defs>{head}</defs>\n'
        f'<rect width="100%" height="100%" fill="#fff"/>\n{body}\n</svg>\n'
    )


def export_png(path: Path) -> None:
    target = path.with_suffix(".png")
    subprocess.run(["rsvg-convert", "-z", "2", str(path), "-o", str(target)], check=True)
    print(target)


def selected_variants(lang: str) -> list[str]:
    if lang == "all":
        return list(VARIANTS.values())
    return [VARIANTS[lang]]


def main() -> int:
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--lang", choices=("all", "ru", "en"), default="all")
    parser.add_argument("--check", action="store_true", help="exit 1 when a committed SVG is out of date")
    parser.add_argument("--png", action="store_true", help="also export a 2x PNG with rsvg-convert")
    parser.add_argument(
        "--diff",
        metavar=("BASE_REF", "OUT_DIR"),
        nargs=2,
        help="write OUT_DIR/<name>.diff.{svg,png}: added text in red, removed text struck through",
    )
    args = parser.parse_args()
    names = selected_variants(args.lang)
    if args.diff:
        ref, out = args.diff[0], Path(args.diff[1])
        out.mkdir(parents=True, exist_ok=True)
        for name in names:
            source = f"diagrams/{name}.json"
            description = json.loads((args.root / source).read_text(encoding="utf-8"))
            shown = subprocess.run(
                ["git", "-C", str(args.root), "show", f"{ref}:{source}"], capture_output=True, text=True
            )
            if shown.returncode:
                print(f"{source} does not exist at {ref}: there is nothing to compare", file=sys.stderr)
                return 1
            path = out / f"{name}.diff.svg"
            path.write_text(render(difference(json.loads(shown.stdout), description)), encoding="utf-8")
            export_png(path)
        return 0
    for name in names:
        source = f"diagrams/{name}.json"
        description = json.loads((args.root / source).read_text(encoding="utf-8"))
        path = args.root / "diagrams" / f"{name}.svg"
        svg = render(plain(description))
        if args.check:
            if not path.exists() or path.read_text(encoding="utf-8") != svg:
                print(
                    f"Out of date: diagrams/{name}.svg; run scripts/render_product_diagram.py --png",
                    file=sys.stderr,
                )
                return 1
            continue
        path.write_text(svg, encoding="utf-8")
        print(path)
        if args.png:
            export_png(path)
    return 0


if __name__ == "__main__":
    sys.exit(main())
