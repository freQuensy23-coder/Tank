import copy
import json
import runpy
import xml.etree.ElementTree as ET
from pathlib import Path
from typing import Any

import pytest

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = runpy.run_path(str(ROOT / "scripts/render_product_diagram.py"))
render, plain, difference = SCRIPT["render"], SCRIPT["plain"], SCRIPT["difference"]


@pytest.fixture
def description() -> dict[str, Any]:
    return json.loads((ROOT / "diagrams/tank_v0_product_view.json").read_text(encoding="utf-8"))


def texts(svg: str, style: str) -> list[str]:
    return [
        element.text or ""
        for element in ET.fromstring(svg).iter()
        if element.tag.endswith(("}text", "}tspan")) and style in element.get("class", "").split()
    ]


def test_every_text_of_the_description_is_drawn(description: dict[str, Any]) -> None:
    svg = render(plain(description))
    drawn = {element.text for element in ET.fromstring(svg).iter()}
    for zone in description["zones"]:
        for step in zone["steps"]:
            parts = [step, *(step[name] for name in SCRIPT["PARTS"] if name in step)]
            for part in parts:
                expected = [*part.get("title", "").split("|"), *part.get("lines", [])]
                expected += [part[key] for key in ("label", "next", "ask") if key in part]
                assert {line for line in expected if line} <= drawn


def test_the_same_description_has_no_changes(description: dict[str, Any]) -> None:
    svg = render(difference(description, description))
    assert texts(svg, "new") == texts(svg, "gone") == []
    assert ' changed"' not in svg


def test_a_changed_line_is_shown_old_and_new(description: dict[str, Any]) -> None:
    after = copy.deepcopy(description)
    after["zones"][0]["steps"][0]["lines"] = ["опрос лент раз в минуту"]
    svg = render(difference(description, after))
    assert texts(svg, "gone") == description["zones"][0]["steps"][0]["lines"]
    assert texts(svg, "new") == ["опрос лент раз в минуту"]


def test_an_added_and_a_removed_step_are_both_shown(description: dict[str, Any]) -> None:
    after = copy.deepcopy(description)
    removed = after["zones"][0]["steps"].pop(0)
    after["zones"][1]["steps"].insert(1, {"id": "added", "by": "code", "title": "Новый шаг"})
    svg = render(difference(description, after))
    assert texts(svg, "gone") == [removed["title"], *removed["lines"]]
    assert texts(svg, "new") == ["Новый шаг"]


def test_a_text_wider_than_its_box_is_refused(description: dict[str, Any]) -> None:
    description["zones"][0]["steps"][0]["lines"] = ["слишком длинная строка " * 5]
    with pytest.raises(SystemExit, match="does not fit"):
        render(plain(description))


def test_an_arrow_to_an_unknown_step_is_refused(description: dict[str, Any]) -> None:
    description["zones"][0]["steps"][2]["skip"]["to"] = "nowhere"
    with pytest.raises(SystemExit, match="unknown step nowhere"):
        render(plain(description))


def test_a_moved_step_is_marked_at_both_places(description: dict[str, Any]) -> None:
    after = copy.deepcopy(description)
    steps = after["zones"][0]["steps"]
    steps.insert(2, steps.pop(0))
    svg = render(difference(description, after))
    assert texts(svg, "gone") == texts(svg, "new") == ["Приём", *steps[2]["lines"]]


@pytest.mark.parametrize("last", [True, False])
def test_an_added_or_removed_zone_marks_only_itself(description: dict[str, Any], last: bool) -> None:
    after = copy.deepcopy(description)
    zone = {
        "id": "extra",
        "title": "Новая зона",
        "steps": [{"id": "extra_step", "by": "code", "title": "Шаг"}],
    }
    after["zones"].insert(2 if last else 0, zone)
    assert sorted(texts(render(difference(description, after)), "new")) == ["Новая зона", "Шаг"]
    assert sorted(texts(render(difference(after, description)), "gone")) == ["Новая зона", "Шаг"]


def test_changed_titles_and_arrow_labels_show_both_texts(description: dict[str, Any]) -> None:
    after = copy.deepcopy(description)
    after["title"] = "Другое имя"
    after["zones"][0]["steps"][1]["next"] = "новый"
    svg = render(difference(description, after))
    assert sorted(texts(svg, "gone")) == sorted([description["title"], "да"])
    assert sorted(texts(svg, "new")) == sorted(["Другое имя", "новый"])


def test_a_redirected_arrow_is_red(description: dict[str, Any]) -> None:
    after = copy.deepcopy(description)
    after["zones"][0]["steps"][2]["skip"]["to"] = "same_event"
    assert "url(#head-changed)" in render(difference(description, after))


def test_a_part_replaced_by_one_that_needs_its_place_shows_the_step_twice(
    description: dict[str, Any],
) -> None:
    after = copy.deepcopy(description)
    step = after["zones"][0]["steps"][5]
    del step["aside"]
    step["stop"] = {"label": "да", "title": "Конец"}
    svg = render(difference(description, after))
    assert "Конец" in texts(svg, "new")
    assert "В сессию того события" in texts(svg, "gone")


def test_an_aside_without_a_next_step_is_refused(description: dict[str, Any]) -> None:
    description["zones"] = description["zones"][:1]
    with pytest.raises(SystemExit, match="needs a next step"):
        render(plain(description))


def test_a_step_moved_up_keeps_its_own_arrow(description: dict[str, Any]) -> None:
    after = copy.deepcopy(description)
    steps = after["zones"][0]["steps"]
    steps.insert(1, steps.pop(2))
    svg = render(difference(description, after))
    assert texts(svg, "gone").count("нет") == texts(svg, "new").count("нет") >= 1


@pytest.mark.parametrize("kind", ["sources", "zones"])
def test_an_item_without_an_id_is_refused(description: dict[str, Any], kind: str) -> None:
    del description[kind][0]["id"]
    with pytest.raises(SystemExit, match="needs an id"):
        render(plain(description))


def test_english_diagram_renders_and_matches_russian_structure(description: dict[str, Any]) -> None:
    en = json.loads((ROOT / "diagrams/tank_v0_product_view_en.json").read_text(encoding="utf-8"))
    svg = render(plain(en))
    assert "News Flow in Tank" in svg
    assert "1 · News sources" in svg
    assert "You in Telegram" in svg
    assert "FILTER MODEL" in svg
    assert [s["id"] for s in en["sources"]] == [s["id"] for s in description["sources"]]
    assert [(z["id"], [st["id"] for st in z["steps"]]) for z in en["zones"]] == [
        (z["id"], [st["id"] for st in z["steps"]]) for z in description["zones"]
    ]
