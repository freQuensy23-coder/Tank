import copy
import itertools
import json
from pathlib import Path

import yaml

from tank.agents import context
from tank.event_tools import (
    absent_optionals,
    entity_identity,
    name_identities,
    registry_key_for,
    resolve_entity,
    resolve_token,
    resolve_tokens,
    schema_violations,
    token_identities,
)

CONFIG = Path(__file__).resolve().parents[2] / "internal/toolargs/testdata/config"
SCHEMAS = "internal/toolschema/testdata/golden/schemas.jsonl.gz"
IDENTITY = "internal/identity/testdata/golden/identity.jsonl.gz"
TOOLS = {
    row["name"]: row for row in json.loads((CONFIG / "skills/tank-event-analyst/tools.json").read_text())
}
REGISTRY = yaml.safe_load((CONFIG / "registry.yaml").read_text())


def synthetic_violations(schema, value):
    return schema_violations(value, schema)


def synthetic_absent(schema, value):
    return json.dumps(absent_optionals(value, schema), ensure_ascii=False)


def tool_violations(tool, value):
    kept = absent_optionals(value, TOOLS[tool]["input_schema"])
    return {
        "kept": json.dumps(kept, ensure_ascii=False),
        "found": schema_violations(kept, TOOLS[tool]["input_schema"]),
    }


def tool_skeleton(tool):
    return json.dumps(context.schema_skeleton(TOOLS[tool]["input_schema"]), ensure_ascii=False)


def old_reference(schema, value):
    return context.legacy_reference(value, schema)


def example(schema, depth=0):
    if "enum" in schema:
        return next(value for value in schema["enum"] if value is not None)
    if schema.get("anyOf") and "type" not in schema and "properties" not in schema:
        return example(schema["anyOf"][0], depth)
    kinds = schema.get("type", "object")
    kind = kinds if isinstance(kinds, str) else next(kind for kind in kinds if kind != "null")
    if kind == "object":
        return {name: example(field, depth + 1) for name, field in schema.get("properties", {}).items()}
    if kind == "array":
        return [example(schema.get("items", {"type": "string"}), depth + 1)] * max(
            1, schema.get("minItems", 1)
        )
    return {"string": "text", "boolean": True, "integer": 5, "number": 5.5}[kind]


def changes(value, path=()):
    if isinstance(value, dict):
        for key, item in value.items():
            yield (*path, key)
            yield from changes(item, (*path, key))
    elif isinstance(value, list):
        for index, item in enumerate(value[:1]):
            yield (*path, index)
            yield from changes(item, (*path, index))


def changed(value, path, new):
    result = copy.deepcopy(value)
    target = result
    for key in path[:-1]:
        target = target[key]
    if new is None and isinstance(target, dict):
        del target[path[-1]]
    else:
        target[path[-1]] = {"null": None}.get(new, new) if isinstance(new, str) else new
    return result


def tool_cases():
    for tool, row in TOOLS.items():
        yield SCHEMAS, f"skeleton-{tool}", tool_skeleton, (tool,)
        whole = example(row["input_schema"])
        yield SCHEMAS, f"whole-{tool}", tool_violations, (tool, whole)
        for given in ({}, [], "text", None, 5, {"zeta": 1, "alpha": 2}):
            yield SCHEMAS, f"root-{tool}-{json.dumps(given)}", tool_violations, (tool, given)
        paths = list(changes(whole))
        step = max(1, len(paths) // 40)
        for number, path in enumerate(paths[::step]):
            for new in (None, "null", "", {"wrong": 1}, 5.0):
                label = f"{tool}-{number}-{'.'.join(map(str, path))}-{json.dumps(new)}"
                yield SCHEMAS, label, tool_violations, (tool, changed(whole, path, new))


def synthetic_cases():
    number = {"type": "number", "minimum": 1, "maximum": 2.5}
    values = {
        "integer": ({"type": "integer"}, [1, 1.0, True, "1", None, -0.0, 10**30]),
        "number": (number, [0.99, 1, 2.5, 2.51, True, 10**400, -(10**400)]),
        "exclusive": (
            {"type": ["number", "null"], "exclusiveMinimum": 0},
            [0, 0.0, -1, 1e-300, None, float("nan")],
        ),
        "enum": ({"enum": ["a", None, 1, "it's"]}, ["a", None, 1, 1.0, True, "b", 0, [], {}]),
        "length": (
            {"type": "string", "minLength": 2, "maxLength": 3},
            ["", "a", "ab", "жжж", "😀😀😀😀", "abcd"],
        ),
        "visible": (
            {"type": "string", "pattern": "\\S"},
            ["", " ", "\u00a0\u2003", "\x1c\x85\x0b", " a", "\u200b"],
        ),
        "bucket": (
            {
                "type": "string",
                "pattern": TOOLS["schedule_milestone"]["input_schema"]["properties"]["due_at_prec"].get(
                    "pattern",
                    "^BUCKET\\((?:[1-9][0-9]*(?:\\.[0-9]+)?|0\\.[0-9]*[1-9][0-9]*)(?:us|ms|s|m|h|d|w)\\)$",
                ),
            },
            ["BUCKET(1m)", "BUCKET(1m)\n", "BUCKET(1m)\n\n", "BUCKET(0.5h)", "BUCKET(0s)", "XBUCKET(1m)"],
        ),
        "file": (
            {"type": "string", "pattern": "^[^/\\\\]+$"},
            ["a.md", "a/b", "a\\b", "a\nb\n", "", "a/b\n"],
        ),
        "items": (
            {"type": "array", "minItems": 2, "items": {"type": "string"}},
            [[], ["a"], ["a", 1], ["a", "b"]],
        ),
        "untyped": ({}, [1, "a", {"b": [None]}]),
        "forms": (
            {
                "type": "object",
                "properties": {"a": {"type": "string"}, "b": {"type": "integer"}},
                "anyOf": [
                    {"required": ["a"]},
                    {"properties": {"b": {"enum": [1, 2]}}, "required": ["b", "c"]},
                ],
                "additionalProperties": False,
            },
            [{}, {"a": "x"}, {"b": 3}, {"b": 1}, {"z": 1, "y'": 2, "a": 5}, {"я": 1, "z": 1}],
        ),
        "open": ({"type": "object", "required": ["k"], "properties": {"k": {}}}, [{"x": 1}, {"k": None}]),
    }
    for label, (schema, given) in values.items():
        for index, value in enumerate(given):
            yield SCHEMAS, f"synthetic-{label}-{index}", synthetic_violations, (schema, value)
    nested = {
        "type": "object",
        "required": ["claims"],
        "properties": {
            "claims": {
                "type": "array",
                "items": {
                    "type": "object",
                    "required": ["quote"],
                    "properties": {"quote": {"type": "string"}, "evidence": {"type": ["array", "null"]}},
                },
            },
            "note": {"type": "string"},
        },
    }
    for index, value in enumerate(
        (
            {"claims": [{"quote": "", "evidence": None}]},
            {"note": "", "claims": None, "other": None},
            {"note": 0, "claims": [{"evidence": "", "quote": None, "x": ""}, None, "", [{"note": ""}]]},
            [{"note": ""}],
            {"claims": {"quote": "", "evidence": ""}},
        )
    ):
        yield SCHEMAS, f"synthetic-absent-{index}", synthetic_absent, (nested, value)
    legacy = {
        "properties": {"event_id": {}, "claims": {"type": "array", "items": {"properties": {"quote": {}}}}},
        "anyOf": [{"properties": {"source": {}}}],
    }
    for index, value in enumerate(
        (
            {"event": {"statement": "x"}},
            {"source": "S01"},
            {"claims": [{"quote": "q"}, {"document": {"url": "u"}}]},
            {"unknown": {"event": 1}, "event_id": {"event": 1}},
            {"entity_or_token": "x", "event": "y"},
            "event",
        )
    ):
        yield SCHEMAS, f"synthetic-old-{index}", old_reference, (legacy, value)


def entity(name, entity_id, text):
    return resolve_entity(REGISTRY, name, entity_id, text)


def token(value, text):
    return resolve_token(REGISTRY, value, text)


def tokens(values, text):
    return resolve_tokens(REGISTRY, values, text)


def identities(name):
    return sorted(name_identities(REGISTRY, name))


def key_for(kind, value):
    return registry_key_for(REGISTRY, kind, value)


def named_entity(entity_id, name, text):
    return entity_identity(REGISTRY, entity_id, name, text)


def named_tokens(ids, names, text):
    return token_identities(REGISTRY, ids, names, text)


def identity_cases():
    names = [
        "",
        " ",
        "nobody",
        "$",
        "LIGHTER.XYZ",
        "Lighter",
        "Plasma",
        "plasma chain",
        "Plasma2",
        "xLighter",
    ]
    names += [
        "Straße",
        "UNISWAP LABS",
        "ﬁnance",
        "the Lighter exchange",
        "Lighter-LIT",
        "a:b",
        "UNRESOLVED:Foo",
    ]
    for row in REGISTRY["entities"]:
        names += [row["entity_id"], *row.get("names", []), *row.get("aliases", [])]
        names += [rule["alias"] for rule in row.get("qualified_aliases") or []]
    for row in REGISTRY["tokens"]:
        names += [row["token_id"], row["symbol"], "$" + row["symbol"].lower(), row["project"], row["name"]]
        names += [
            f"{row['project'].lower().replace(' ', '-')}-protocol:{row['symbol']}",
            row["project"] + "-x",
        ]
    texts = ["", "LIT is listed", "xpl", "XPLA _LIT LIT_", "L\u0130T l\u0131t", "(LIT)", "ЖLIT"]
    for index, name in enumerate(dict.fromkeys(names)):
        yield IDENTITY, f"entity-{index}", entity, (name, None, "")
        yield IDENTITY, f"token-{index}", token, (name, "")
        yield IDENTITY, f"names-{index}", identities, (name,)
        for kind in ("token", "entity"):
            yield IDENTITY, f"key-{kind}-{index}", key_for, (kind, name)
        yield IDENTITY, f"named-entity-{index}", named_entity, (None, name, "")
        yield IDENTITY, f"named-tokens-{index}", named_tokens, (["world:WLD", "world:WLD"], [name], "")
    for (index, text), name in itertools.product(
        enumerate(texts), ("Lighter", "Plasma", "Lighter perp", "lighters")
    ):
        yield IDENTITY, f"context-{index}-{name}", entity, (name, None, text)
        yield IDENTITY, f"context-token-{index}-{name}", token, (name, text)
    yield IDENTITY, "entity-known-id", entity, ("nobody", "uniswap", "")
    yield IDENTITY, "entity-unknown-id", entity, ("Uniswap", "nobody", "")
    yield IDENTITY, "tokens-many", tokens, (["$btc", "BTC", None, 5, 5, "x", " x "], "")
    yield IDENTITY, "tokens-none", tokens, (None, "")
    yield IDENTITY, "named-entity-by-id", named_entity, ("anything", None, "")
    yield IDENTITY, "named-entity-nothing", named_entity, (None, None, "")
    yield IDENTITY, "named-tokens-many", named_tokens, (["a:A", "b:B", "a:A"], ["Foo", " Foo ", "Bar's"], "")


def schema_cases():
    yield from tool_cases()
    yield from synthetic_cases()
    yield from identity_cases()
