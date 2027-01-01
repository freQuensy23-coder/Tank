#!/usr/bin/env python3
"""
Static editorial HTML website generator for Tank V0 LLM Benchmark runs.

Reads `<run_dir>/benchmark_scores.json`, `<run_dir>/<scenario_id>/db_dump/*`,
and `<scenarios_dir>/S*.json` to generate a self-contained, zero-dependency
static site in `<run_dir>/site/`:
  - index.html
  - cases/<scenario_id>.html
  - assets/style.css
  - assets/site.js

Works identically when opened via file:// or served over HTTP.
"""

from __future__ import annotations

import argparse
import html
import json
import re
from collections import defaultdict
from pathlib import Path
from typing import Any


# ---------------------------------------------------------------------------
# Basic formatting helpers
# ---------------------------------------------------------------------------


def esc(val: Any) -> str:
    return html.escape(str(val if val is not None else ""))


def try_json(val: Any) -> Any:
    if isinstance(val, (dict, list)):
        return val
    if not isinstance(val, str):
        return None
    s = val.strip()
    if not s or s[0] not in "{[":
        return None
    try:
        return json.loads(s)
    except Exception:
        return None


def short_id(scenario_id: str) -> str:
    m = re.match(r"^([SRN]\d+)", scenario_id)
    return m.group(1) if m else scenario_id[:8]


def problem_class(problem: str | None) -> str:
    p = (problem or "").strip().lower()
    if p in ("none",):
        return "status-pass"
    if p in ("silent, allowed", "not judged", ""):
        return "status-neutral"
    if p in ("small gaps", "needless card", "fact not told"):
        return "status-partial"
    return "status-fail"


def short_token(tok: str) -> str:
    if ":" in tok:
        return tok.split(":", 1)[1]
    return tok


def fmt_category(cat: str) -> str:
    return cat.replace("_", " ").title()


def fmt_tokens(n: int | float | None) -> str:
    if n is None:
        return "0"
    n = float(n)
    if n >= 1_000_000:
        return f"{n / 1_000_000:.2f}M"
    if n >= 1_000:
        return f"{n / 1_000:.1f}K"
    return f"{int(n)}"


def fmt_duration(seconds: float | int | None) -> str:
    if seconds is None:
        return "—"
    s = int(round(float(seconds)))
    if s < 60:
        return f"{s}s"
    m, rem = divmod(s, 60)
    if m < 60:
        return f"{m}m {rem:02d}s"
    h, m = divmod(m, 60)
    return f"{h}h {m:02d}m"


def fmt_hms(iso: str | None) -> str:
    if not iso or len(iso) < 19:
        return "—"
    return iso[11:19]


def fmt_date(iso: str | None) -> str:
    if not iso or len(iso) < 10:
        return "—"
    return f"{iso[:10]} UTC"


def fmt_usd(val: Any) -> str:
    try:
        n = float(val)
    except Exception:
        return str(val)
    if abs(n) >= 1_000_000_000:
        return f"${n / 1_000_000_000:.2f}B"
    if abs(n) >= 1_000_000:
        return f"${n / 1_000_000:.2f}M"
    if abs(n) >= 1_000:
        return f"${n / 1_000:.1f}K"
    return f"${n:,.2f}"


def truncate(text: str, limit: int = 240) -> str:
    text = re.sub(r"\s+", " ", (text or "").strip())
    if len(text) <= limit:
        return text
    return text[: limit - 1].rstrip() + "…"


def grade_class(grade: str) -> str:
    g = (grade or "").upper()
    if g in ("PASS", "OK", "FOUND", "ARMED"):
        return "status-pass"
    if g in ("PARTIAL", "WARN", "WARNING", "MEDIUM"):
        return "status-partial"
    if g in ("FAIL", "ERROR", "MISSED", "DENIED", "INVALIDATED"):
        return "status-fail"
    return "status-neutral"


def chip(label: str, value: str | None = None, tone: str = "neutral") -> str:
    cls = f"chip chip-{tone}"
    if value is None:
        return f"<span class='{cls}'>{esc(label)}</span>"
    return f"<span class='{cls}'><span class='chip-k'>{esc(label)}</span><span class='chip-v'>{esc(value)}</span></span>"


def tone_for_value(val: str) -> str:
    u = (val or "").upper()
    if u in ("HIGH", "LIVE", "MONEY_FLOWING", "FRESH", "START", "DIRECT", "PASS", "POSITIVE", "STRUCTURAL_SHOCK", "MAJOR"):
        return "ink"
    if u in ("DENIAL", "CONTRADICTION", "INVALIDATED", "DONT_CHASE", "NEGATIVE", "STALE", "ERROR", "FALSE"):
        return "fail"
    if u in ("PARTIAL", "PRELIMINARY", "WAIT", "PROPOSED", "RUMOR", "MEDIUM", "MATERIAL", "INDIRECT", "CANCELLED"):
        return "warn"
    return "neutral"


# ---------------------------------------------------------------------------
# Lightweight editorial Markdown / Card / Deep Research renderers
# ---------------------------------------------------------------------------


def _inline_md(raw: str) -> str:
    """Escape HTML then convert inline markdown (**bold**, `code`, [label](url))."""
    s = esc(raw)
    # Inline code first (protect content inside backticks)
    code_tokens: list[str] = []

    def _stash_code(m: re.Match[str]) -> str:
        code_tokens.append(f"<code>{m.group(1)}</code>")
        return f"\x00CODE{len(code_tokens) - 1}\x00"

    s = re.sub(r"`([^`]+)`", _stash_code, s)
    # Links [text](https://...)
    s = re.sub(
        r"\[([^\]]+)\]\((https?://[^)\s]+)\)",
        r"<a href='\2' target='_blank' rel='noopener noreferrer'>\1</a>",
        s,
    )
    # Bold **...**
    s = re.sub(r"\*\*([^*]+)\*\*", r"<strong>\1</strong>", s)
    # Italic *...* (avoid matching mid-word)
    s = re.sub(r"(?<!\w)\*([^*\n]+)\*(?!\w)", r"<em>\1</em>", s)
    for idx, html_code in enumerate(code_tokens):
        s = s.replace(f"\x00CODE{idx}\x00", html_code)
    return s


def render_markdown(text: str) -> str:
    """Convert clean prose markdown (headings, lists, paragraphs, code fences) to HTML."""
    if not text or not text.strip():
        return ""
    lines = text.replace("\r\n", "\n").split("\n")
    out: list[str] = []
    para: list[str] = []
    list_items: list[str] = []
    list_tag: str | None = None
    in_code = False
    code_lines: list[str] = []

    def flush_para() -> None:
        nonlocal para
        if para:
            out.append(f"<p>{'<br/>'.join(_inline_md(x) for x in para)}</p>")
            para = []

    def flush_list() -> None:
        nonlocal list_items, list_tag
        if list_items and list_tag:
            out.append(f"<{list_tag}>" + "".join(f"<li>{_inline_md(it)}</li>" for it in list_items) + f"</{list_tag}>")
            list_items = []
            list_tag = None

    for ln in lines:
        stripped = ln.strip()
        if stripped.startswith("```"):
            flush_para()
            flush_list()
            if in_code:
                out.append(f"<pre class='code-block'><code>{esc(chr(10).join(code_lines))}</code></pre>")
                code_lines = []
                in_code = False
            else:
                in_code = True
            continue
        if in_code:
            code_lines.append(ln)
            continue
        if not stripped:
            flush_para()
            flush_list()
            continue
        # Headings
        hm = re.match(r"^(#{1,4})\s+(.*)$", stripped)
        if hm:
            flush_para()
            flush_list()
            lvl = min(len(hm.group(1)) + 2, 6)
            out.append(f"<h{lvl} class='md-h'>{_inline_md(hm.group(2))}</h{lvl}>")
            continue
        # Bullet list
        bm = re.match(r"^[-*•]\s+(.*)$", stripped)
        if bm:
            flush_para()
            if list_tag == "ol":
                flush_list()
            list_tag = "ul"
            list_items.append(bm.group(1))
            continue
        # Ordered list
        om = re.match(r"^\d+[.)]\s+(.*)$", stripped)
        if om:
            flush_para()
            if list_tag == "ul":
                flush_list()
            list_tag = "ol"
            list_items.append(om.group(1))
            continue
        flush_list()
        para.append(stripped)

    if in_code and code_lines:
        out.append(f"<pre class='code-block'><code>{esc(chr(10).join(code_lines))}</code></pre>")
    flush_para()
    flush_list()
    return "\n".join(out)


def render_card_body(text: str) -> str:
    """Format Tank Telegram card text cleanly into structured editorial HTML."""
    if not text or not text.strip():
        return "<p class='muted'>Empty card body.</p>"
    lines = text.replace("\r\n", "\n").split("\n")
    out: list[str] = []
    first_nonempty = True
    bullet_buf: list[str] = []

    def flush_bullets() -> None:
        nonlocal bullet_buf
        if bullet_buf:
            out.append("<ul class='doc-list'>" + "".join(f"<li>{_inline_md(b)}</li>" for b in bullet_buf) + "</ul>")
            bullet_buf = []

    for ln in lines:
        s = ln.strip()
        if not s:
            flush_bullets()
            continue
        if first_nonempty:
            first_nonempty = False
            out.append(f"<div class='card-headline'>{_inline_md(s)}</div>")
            continue
        # Metadata lines like "Scores D8 · M10 ..." / "Stage: LIVE · Certainty: HIGH ..." / "Fresh: FRESH · ..."
        if re.match(r"^(Scores\s|Stage:\s|Fresh:\s|Decision:\s|Action:\s|Data\s)", s):
            flush_bullets()
            out.append(f"<div class='card-meta-line'>{_inline_md(s)}</div>")
            continue
        # Bullet items
        bm = re.match(r"^[-*•]\s+(.*)$", s)
        if bm:
            bullet_buf.append(bm.group(1))
            continue
        flush_bullets()
        # Labeled sections: WHAT:, WHY:, VERIFIED:, UNCONFIRMED:, WATCH:, SOURCES:, MARKET:, etc.
        lm = re.match(r"^([A-Z][A-Z0-9 /_-]{1,28}):\s*(.*)$", s)
        if lm:
            lbl, rest = lm.group(1), lm.group(2)
            # Split semicolon-delimited long VERIFIED / UNCONFIRMED lists into readable bullets when >= 3 items
            if lbl in ("VERIFIED", "UNCONFIRMED", "CLAIMS", "SOURCES", "EVIDENCE") and rest.count(";") >= 2:
                parts = [p.strip() for p in rest.split(";") if p.strip()]
                out.append(
                    f"<div class='doc-kv'><div class='doc-kv-label'>{esc(lbl)}</div>"
                    f"<ul class='doc-list'>{''.join(f'<li>{_inline_md(p)}</li>' for p in parts)}</ul></div>"
                )
            else:
                out.append(
                    f"<div class='doc-kv'><span class='doc-kv-inline-label'>{esc(lbl)}</span> "
                    f"<span>{_inline_md(rest)}</span></div>"
                )
            continue
        out.append(f"<p>{_inline_md(s)}</p>")

    flush_bullets()
    return "\n".join(out)


RESEARCH_HEADINGS = {
    "DEEP RESEARCH",
    "WHAT HAPPENED, BOTH SIDES",
    "WHAT HAPPENED",
    "HOW BIG",
    "HOW IT REACHES THE TOKEN",
    "MECHANISM",
    "WHAT THE MARKET KNEW AND DID",
    "MARKET",
    "STILL UNKNOWN",
    "NOT VERIFIED",
    "UNCONFIRMED",
    "WATCH PLAN",
    "VERDICT",
    "ADDITIONAL CONTEXT",
    "MORE",
    "BOTTOM LINE",
    "SOURCES",
}


def render_research_body(text: str) -> str:
    """Format Tank Deep Research text cleanly with section subheadings and paragraphs."""
    if not text or not text.strip():
        return "<p class='muted'>Empty research report.</p>"
    lines = text.replace("\r\n", "\n").split("\n")
    out: list[str] = []
    buf: list[str] = []

    def flush_buf() -> None:
        nonlocal buf
        if buf:
            out.append(render_markdown("\n".join(buf)))
            buf = []

    for ln in lines:
        s = ln.strip()
        if s == "DEEP RESEARCH" and not out and not buf:
            continue
        is_allcaps_heading = (
            s in RESEARCH_HEADINGS
            or (
                3 <= len(s) <= 55
                and s == s.upper()
                and any(c.isalpha() for c in s)
                and not s.endswith(".")
                and not s.startswith("-")
                and ":" not in s
                and len(s.split()) <= 8
            )
        )
        if is_allcaps_heading:
            flush_buf()
            out.append(f"<h4 class='research-h'>{esc(s.title() if s.isupper() else s)}</h4>")
        else:
            buf.append(ln)
    flush_buf()
    return "\n".join(out)


# ---------------------------------------------------------------------------
# Trajectory parsing & human-readable tool formatters
# ---------------------------------------------------------------------------


def _classify_bash(cmd: str) -> tuple[str, str]:
    """Classify a bash command into (tag, concise human-readable summary)."""
    c = (cmd or "").strip()
    low = c.lower()

    # ClickHouse queries
    if "clickhouse" in low or "mkt." in low or "8123" in low:
        tables = sorted(set(re.findall(r"\bmkt\.([a-z0-9_]+)\b", low)))
        tbl_str = ", ".join(f"mkt.{t}" for t in tables[:4]) if tables else "ClickHouse market data"
        return ("SQL · CH", f"Query {tbl_str}")

    # PostgreSQL queries
    if "psycopg" in low or "tank_db_url" in low or "psql" in low or "tank." in low:
        tables = sorted(set(re.findall(r"\btank\.([a-z0-9_]+)\b", low)))
        tbl_str = ", ".join(f"tank.{t}" for t in tables[:4]) if tables else "PostgreSQL tank DB"
        return ("SQL · PG", f"Query {tbl_str}")

    # Running a workspace python script
    m_py = re.search(r"python3?\s+(/workspace/[^\s;'\"]+\.py|[^\s;'\"]+\.py)", c)
    if m_py and "\n" not in c:
        return ("PYTHON", f"Run {Path(m_py.group(1)).name}")

    # Inline Python script
    if c.startswith("python3") or c.startswith("python "):
        # Check for a comment describing intent
        for ln in c.splitlines()[1:6]:
            st = ln.strip()
            if st.startswith("#") and len(st) > 3:
                return ("PYTHON", truncate(st.lstrip("# ").strip(), 110))
        if "market_truth" in low:
            return ("PYTHON", "Inspect market truth metrics in workspace")
        if "json" in low or "yaml" in low:
            return ("PYTHON", "Parse structured workspace data")
        return ("PYTHON", "Run inline Python analysis")

    # Reading files / listing workspace
    first_line = (c.splitlines() or [""])[0].strip()
    if re.match(r"^(ls|find|cat|head|tail|wc|rg|grep)\b", first_line):
        return ("SHELL", truncate(first_line, 110))

    return ("SHELL", truncate(first_line, 110))


def _render_kv_table(rows: list[tuple[str, str]]) -> str:
    if not rows:
        return ""
    trs = "".join(
        f"<tr><td class='kv-k'>{esc(k)}</td><td class='kv-v'>{v}</td></tr>"
        for k, v in rows
    )
    return f"<table class='mini-kv'><tbody>{trs}</tbody></table>"


def _render_collapsible(summary_label: str, body_html: str) -> str:
    if not body_html:
        return ""
    return (
        f"<details class='step-details'>"
        f"<summary>{esc(summary_label)}</summary>"
        f"<div class='step-details-body'>{body_html}</div>"
        f"</details>"
    )


def format_tool_step(
    tool_name: str,
    raw_args: Any,
    res_text: str,
    tool_status: str,
    ts: str,
) -> dict[str, Any]:
    """
    Transform a raw tool call + result into a clean, scannable trajectory step dict:
      tag, tag_tone, filter_cat, ts, status, primary_html, details_html
    Never leaks raw JSON into primary_html.
    """
    args = try_json(raw_args) if not isinstance(raw_args, dict) else raw_args
    if not isinstance(args, dict):
        args = {}
    res = try_json(res_text)
    status = (tool_status or "OK").upper()

    # Extract clean error reason if tool failed/refused
    err_reason = ""
    if isinstance(res, dict) and isinstance(res.get("error"), dict):
        err_reason = str(res["error"].get("reason") or res["error"].get("type") or "")
    elif status != "OK" and res_text:
        err_reason = truncate(res_text, 160)

    tag = tool_name.upper()
    tag_tone = "neutral"
    filter_cat = "db"
    primary_parts: list[str] = []
    details_html = ""

    # --- 1. WEB SEARCH ---
    if tool_name == "web_search":
        tag, tag_tone, filter_cat = "SEARCH", "web", "web"
        q = args.get("query") or ""
        items = res.get("items", []) if isinstance(res, dict) else []
        n_hits = len(items) if isinstance(items, list) else 0
        primary_parts.append(f"<code class='q-mono'>{esc(q)}</code>")
        primary_parts.append(chip(f"{n_hits} hit{'s' if n_hits != 1 else ''}", tone="ink" if n_hits > 0 else "warn"))
        if items:
            lis = []
            for it in items[:15]:
                doc = it.get("document") or {}
                title = doc.get("title") or it.get("title") or "(untitled)"
                url = doc.get("url") or it.get("url") or ""
                snip = truncate(it.get("text") or "", 180)
                lis.append(
                    f"<li><div class='res-title'>{esc(title)}</div>"
                    f"<div class='res-url mono'>{esc(url)}</div>"
                    + (f"<div class='res-snip'>{esc(snip)}</div>" if snip else "")
                    + "</li>"
                )
            details_html = _render_collapsible(
                f"View {len(items)} search results",
                f"<ul class='search-hit-list'>{''.join(lis)}</ul>",
            )

    # --- 2. FETCH PAGE ---
    elif tool_name == "fetch_page":
        tag, tag_tone, filter_cat = "FETCH", "web", "web"
        url = args.get("url") or ""
        primary_parts.append(f"<span class='url-mono'>{esc(url)}</span>")
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        elif isinstance(res, dict):
            doc = res.get("document") or {}
            title = doc.get("title") or ""
            src_cls = res.get("source_class") or ""
            body = res.get("text") or ""
            size_b = res.get("raw_size_bytes")
            if src_cls:
                primary_parts.append(chip(src_cls, tone="neutral"))
            if size_b:
                primary_parts.append(f"<span class='step-muted'>{int(size_b):,} B</span>")
            if title and title.lower() != "fetched page":
                primary_parts.append(f"<span class='step-note'>{esc(truncate(title, 90))}</span>")
            if body:
                excerpt = body[:2600] + ("…" if len(body) > 2600 else "")
                details_html = _render_collapsible(
                    f"Fetched page excerpt ({len(body):,} chars)",
                    f"<div class='excerpt-box'>{esc(excerpt)}</div>",
                )

    # --- 3. BASH / SQL / PYTHON ---
    elif tool_name == "bash":
        cmd = args.get("command") or ""
        tag, summary = _classify_bash(cmd)
        tag_tone = "sql" if tag.startswith("SQL") else "neutral"
        filter_cat = "db"
        primary_parts.append(f"<span class='step-text'>{esc(summary)}</span>")
        if status != "OK":
            primary_parts.append(chip(truncate(err_reason or status, 90), tone="fail"))
        out_preview = (res_text or "").strip()
        if out_preview and status == "OK":
            out_lines = out_preview.splitlines()
            primary_parts.append(f"<span class='step-muted'>{len(out_lines)} line{'s' if len(out_lines) != 1 else ''}</span>")
        blocks = []
        if cmd:
            blocks.append(f"<div class='detail-label'>Command</div><pre class='code-block'><code>{esc(cmd[:4000])}</code></pre>")
        if out_preview:
            blocks.append(f"<div class='detail-label'>Output</div><pre class='code-block output-block'><code>{esc(out_preview[:4000])}</code></pre>")
        details_html = _render_collapsible("Inspect command & output", "".join(blocks))

    # --- 4. FILE TOOLS (read / write / edit / grep) ---
    elif tool_name in ("read", "write", "edit", "grep"):
        tag = tool_name.upper()
        tag_tone, filter_cat = "neutral", "db"
        fpath = args.get("file_path") or args.get("path") or ""
        fname = Path(fpath).name if fpath else ""
        if tool_name == "grep":
            pat = args.get("pattern") or ""
            primary_parts.append(f"<code class='q-mono'>{esc(pat)}</code>")
            if fname:
                primary_parts.append(f"<span class='step-muted'>in {esc(fname)}</span>")
        elif tool_name == "read":
            off = args.get("offset")
            lim = args.get("limit")
            rng = f" (lines {off}–{int(off) + int(lim) - 1})" if off and lim else ""
            primary_parts.append(f"<code class='q-mono' title='{esc(fpath)}'>{esc(fname or fpath)}</code><span class='step-muted'>{esc(rng)}</span>")
        else:
            primary_parts.append(f"<code class='q-mono' title='{esc(fpath)}'>{esc(fname or fpath)}</code>")
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        detail_blocks = []
        if fpath:
            detail_blocks.append(f"<div class='step-muted mono' style='margin-bottom:6px'>{esc(fpath)}</div>")
        if tool_name == "write" and args.get("content"):
            detail_blocks.append(f"<div class='prose-compact'>{render_markdown(str(args['content'])[:3000])}</div>")
        elif tool_name == "edit":
            if args.get("new_string"):
                detail_blocks.append(f"<div class='detail-label'>Updated snippet</div><pre class='code-block'><code>{esc(str(args['new_string'])[:2000])}</code></pre>")
        elif res_text:
            detail_blocks.append(f"<pre class='code-block output-block'><code>{esc(res_text[:3000])}</code></pre>")
        details_html = _render_collapsible(f"View {tool_name} details", "".join(detail_blocks))

    # --- 5. TANK DB LOOKUPS (list_open_events, search_tank_items, get_registry, get_token_facts, get_item, get_event) ---
    elif tool_name == "list_open_events":
        tag, tag_tone, filter_cat = "TANK DB", "neutral", "db"
        q = args.get("query") or args.get("name") or args.get("token_id") or "all"
        total = res.get("total", 0) if isinstance(res, dict) else 0
        primary_parts.append(f"<span class='step-text'>List open events</span> <code class='q-mono'>{esc(q)}</code>")
        primary_parts.append(chip(f"{total} open", tone="ink" if total else "neutral"))
        if isinstance(res, dict):
            evs = res.get("events") or []
            if evs:
                lis = "".join(
                    f"<li><code class='mono'>{esc(e.get('event_id',''))}</code> — {esc(truncate(e.get('statement',''), 160))}</li>"
                    for e in evs[:10]
                )
                details_html = _render_collapsible(f"View {len(evs)} open events", f"<ul class='plain-list'>{lis}</ul>")

    elif tool_name == "search_tank_items":
        tag, tag_tone, filter_cat = "TANK DB", "neutral", "db"
        q = args.get("query") or ""
        days = args.get("days")
        items = res.get("items", []) if isinstance(res, dict) else []
        primary_parts.append(f"<span class='step-text'>Search stored items</span> <code class='q-mono'>{esc(q)}</code>")
        if days:
            primary_parts.append(f"<span class='step-muted'>{days}d window</span>")
        primary_parts.append(chip(f"{len(items)} match{'es' if len(items) != 1 else ''}", tone="ink" if items else "neutral"))
        if items:
            lis = []
            for it in items[:12]:
                doc = it.get("document") or {}
                title = doc.get("title") or it.get("title") or it.get("item_id") or "(item)"
                author = it.get("author") or ""
                pub = (it.get("published_at") or it.get("observed_at") or "")[:16].replace("T", " ")
                lis.append(
                    f"<li><strong>{esc(title)}</strong>"
                    f"<span class='step-muted'> · {esc(author)} · {esc(pub)}</span></li>"
                )
            details_html = _render_collapsible(f"View {len(items)} stored items", f"<ul class='plain-list'>{''.join(lis)}</ul>")

    elif tool_name == "get_registry":
        tag, tag_tone, filter_cat = "REGISTRY", "neutral", "db"
        target = args.get("token_id") or args.get("entity_id") or args.get("name") or "universe"
        primary_parts.append(f"<span class='step-text'>Registry lookup</span> <code class='q-mono'>{esc(target)}</code>")
        if isinstance(res, dict):
            raw_edges = (res.get("dependency_map") or {}).get("edges") or []
            edges = raw_edges if isinstance(raw_edges, list) else (list(raw_edges.values()) if isinstance(raw_edges, dict) else [])
            toks = res.get("tokens") or res.get("matches") or []
            if edges:
                primary_parts.append(chip(f"{len(edges)} dependency edges"))
            elif toks:
                primary_parts.append(chip(f"{len(toks)} matches"))
            rows = []
            for k in ("entity", "token", "matches", "tokens"):
                if res.get(k):
                    rows.append((k, esc(truncate(json.dumps(res[k], ensure_ascii=False), 300))))
            if edges:
                ed_list = "".join(
                    (
                        f"<li><strong>{esc(e.get('name'))}</strong> ({esc(e.get('token'))}) — {esc(e.get('description'))}</li>"
                        if isinstance(e, dict)
                        else f"<li>{esc(e)}</li>"
                    )
                    for e in edges[:12]
                )
                details_html = _render_collapsible("View registry entries", f"<ul class='plain-list'>{ed_list}</ul>")
            elif rows:
                details_html = _render_collapsible("View registry result", _render_kv_table(rows))

    elif tool_name == "get_token_facts":
        tag, tag_tone, filter_cat = "FACTS", "market", "db"
        tok = args.get("token_id") or ""
        primary_parts.append(chip("token", tok, tone="ink"))
        if isinstance(res, dict):
            vol = res.get("covered_daily_volume") or {}
            t_usd = vol.get("total_usd")
            t_nat = vol.get("total_native")
            u_nat = vol.get("unit_native") or ""
            venues = vol.get("venues") or []
            if t_usd:
                primary_parts.append(chip("24h vol", fmt_usd(t_usd)))
            if t_nat:
                try:
                    primary_parts.append(f"<span class='step-muted mono'>{float(t_nat):,.1f} {esc(u_nat)}</span>")
                except Exception:
                    pass
            if venues:
                primary_parts.append(f"<span class='step-muted'>{len(venues)} venues</span>")
            rows = []
            if vol.get("market_cap"):
                rows.append(("Market Cap", fmt_usd(vol["market_cap"])))
            elif vol.get("market_cap_reason"):
                rows.append(("Market Cap", esc(vol["market_cap_reason"])))
            for v in venues[:8]:
                rows.append((str(v.get("venue") or v.get("instrument")), f"{fmt_usd(v.get('volume_usd'))} ({esc(v.get('instrument'))})"))
            if rows:
                details_html = _render_collapsible("View venue & supply facts", _render_kv_table(rows))

    elif tool_name in ("get_item", "get_event"):
        tag, tag_tone, filter_cat = "TANK DB", "neutral", "db"
        target = args.get("item_id") or args.get("event_id") or "current"
        primary_parts.append(f"<span class='step-text'>{esc(tool_name.replace('_', ' ').title())}</span> <code class='q-mono'>{esc(target)}</code>")
        if isinstance(res, dict):
            stmt = res.get("statement") or (res.get("document") or {}).get("title") or ""
            if stmt:
                primary_parts.append(f"<span class='step-note'>{esc(truncate(stmt, 120))}</span>")
            rows = [(k, esc(truncate(str(v), 240))) for k, v in res.items() if v not in (None, [], {})][:10]
            details_html = _render_collapsible("Inspect record", _render_kv_table(rows))

    # --- 6. MARKET TRUTH & DECISION ---
    elif tool_name == "get_market_truth":
        tag, tag_tone, filter_cat = "MARKET", "market", "decisions"
        toks = args.get("token_ids") or []
        if status != "OK":
            primary_parts.append(chip("tokens", ", ".join(toks) or "—"))
            primary_parts.append(chip(err_reason or status, tone="warn" if status == "REFUSED" else "fail"))
        elif isinstance(res, dict):
            mts = res.get("market_truth") or []
            fact_items: list[str] = []
            for mt in mts:
                tid = mt.get("token_id") or (toks[0] if toks else "")
                mc = mt.get("move_class") or "UNKNOWN"
                cc = mt.get("class_confidence") or "—"
                primary_parts.append(chip("token", tid, tone="ink"))
                primary_parts.append(chip("move_class", mc, tone=tone_for_value(mc)))
                primary_parts.append(chip("confidence", cc, tone=tone_for_value(cc)))
                for df in (mt.get("decisive_facts") or []):
                    fact_items.append(f"<li>{esc(df)}</li>")
            if not mts and toks:
                primary_parts.append(chip("tokens", ", ".join(toks)))
            if fact_items:
                details_html = _render_collapsible(
                    f"View {len(fact_items)} decisive market facts",
                    f"<ul class='plain-list'>{''.join(fact_items)}</ul>",
                )

    elif tool_name == "get_decision":
        tag, tag_tone, filter_cat = "DECISION", "decision", "decisions"
        tok = args.get("token_id") or ""
        primary_parts.append(chip("token", tok, tone="ink"))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        elif isinstance(res, dict):
            action = res.get("action") or "—"
            rule = res.get("action_rule") or ""
            tg = res.get("trade_grade") or ""
            thg = res.get("thesis_grade") or ""
            outlook = res.get("outlook") or {}
            caps = outlook.get("caps") or {}
            dc = caps.get("data") or ""
            primary_parts.append(chip("action", f"{action}" + (f" ({rule})" if rule else ""), tone=tone_for_value(action)))
            if dc:
                primary_parts.append(chip("data_conf", dc, tone=tone_for_value(dc)))
            if thg or tg:
                primary_parts.append(chip("grades", f"thesis {thg or '—'} / trade {tg or '—'}"))
            rows = []
            lim = (res.get("confidence_limiting") or {}).get("text")
            if lim:
                rows.append(("Limiting Factor", esc(lim)))
            sc = outlook.get("scenarios") or {}
            for k in ("base", "upside", "failure"):
                if sc.get(k):
                    rows.append((f"Scenario ({k})", esc(sc[k])))
            if res.get("entry_ref_price"):
                rows.append(("Ref / Invalidation", f"{esc(res.get('entry_ref_price'))} / {esc(res.get('invalidation_price'))}"))
            conds = res.get("conditions_shown") or []
            if conds:
                cl = "".join(f"<li><strong>{esc(c.get('role'))}</strong>: {esc(c.get('text'))}</li>" for c in conds)
                rows.append(("Watch Conditions", f"<ul class='plain-list'>{cl}</ul>"))
            if rows:
                details_html = _render_collapsible("Inspect decision rationale & scenarios", _render_kv_table(rows))

    # --- 7. DB WRITES (report_event, record_event, set_assessment, set_beneficiaries, add_observation, merge_into) ---
    elif tool_name == "report_event":
        tag, tag_tone, filter_cat = "REPORT", "publish", "decisions"
        outcome = args.get("outcome") or "EVENT"
        ev_cls = args.get("class")
        cert = args.get("certainty")
        stage = args.get("stage")
        rel = args.get("relation")
        same_as = args.get("same_as")
        known_before = args.get("known_before")
        toks = args.get("token_ids") or []
        what = args.get("what_happened") or args.get("no_event_reason") or ""
        why = args.get("why_it_matters") or ""
        lead = args.get("lead") or ""
        card_sent = res.get("card_sent") if isinstance(res, dict) else None
        card_reason = res.get("card_reason") if isinstance(res, dict) else None
        if outcome == "NO_EVENT":
            primary_parts.append(chip("outcome", "NO_EVENT", tone="warn"))
        elif same_as:
            primary_parts.append(chip("same_as", same_as, tone="neutral"))
        else:
            primary_parts.append(chip("class", ev_cls or "—", tone=tone_for_value(str(ev_cls))))
        if rel:
            primary_parts.append(chip("relation", rel, tone=tone_for_value(rel)))
        if cert:
            primary_parts.append(chip("certainty", cert, tone=tone_for_value(cert)))
        if stage:
            primary_parts.append(chip("stage", stage, tone=tone_for_value(stage)))
        if known_before:
            primary_parts.append(chip("known_before", "true", tone="warn"))
        if toks:
            primary_parts.append(chip("tokens", ", ".join(toks)))
        if card_sent is True:
            primary_parts.append(chip("card", "SENT", tone="pass"))
        elif card_sent is False:
            primary_parts.append(chip("card", card_reason or "SUPPRESSED", tone="neutral"))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        if what:
            primary_parts.append(f"<div class='step-subline'>{esc(truncate(what, 220))}</div>")
        rows = []
        if what:
            rows.append(("What Happened", esc(what)))
        if why:
            rows.append(("Why It Matters", esc(why)))
        if args.get("not_confirmed"):
            rows.append(("Not Confirmed", esc(args["not_confirmed"])))
        if lead:
            rows.append(("Research Lead", esc(lead)))
        srcs = args.get("sources") or []
        if srcs:
            sl = "".join(
                f"<li><strong>{esc(s.get('url') or s.get('item_id') or 'source')}</strong>"
                + (" <span class='step-muted'>(verified)</span>" if s.get("verified") else "")
                + (f" — “{esc(truncate(s.get('quote',''), 160))}”" if s.get("quote") else "")
                + "</li>"
                for s in srcs[:8]
            )
            rows.append((f"Sources ({len(srcs)})", f"<ul class='plain-list'>{sl}</ul>"))
        if rows:
            details_html = _render_collapsible("Inspect report_event fields & quotes", _render_kv_table(rows))

    elif tool_name == "record_event":
        tag, tag_tone, filter_cat = "DB WRITE", "decision", "decisions"
        is_ev = args.get("is_event")
        cert = args.get("certainty")
        fresh = args.get("freshness")
        toks = args.get("token_ids") or []
        claims = args.get("claims") or []
        stmt = args.get("statement") or ""
        if is_ev is False:
            primary_parts.append(chip("is_event", "FALSE", tone="warn"))
        else:
            primary_parts.append(chip("record_event", "EVENT", tone="ink"))
        if cert:
            primary_parts.append(chip("certainty", cert, tone=tone_for_value(cert)))
        if fresh:
            primary_parts.append(chip("freshness", fresh, tone=tone_for_value(fresh)))
        if toks:
            primary_parts.append(chip("tokens", ", ".join(toks)))
        if claims:
            primary_parts.append(f"<span class='step-muted'>{len(claims)} claim{'s' if len(claims) != 1 else ''}</span>")
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        if stmt:
            primary_parts.append(f"<div class='step-subline'>{esc(stmt)}</div>")
        rows = []
        if args.get("certainty_reason"):
            rows.append(("Certainty Reason", esc(args["certainty_reason"])))
        if claims:
            cl = "".join(
                f"<li><strong>{esc(c.get('subject',''))}</strong> {esc(c.get('predicate',''))} {esc(c.get('object',''))}"
                + (f" <span class='step-muted'>— “{esc(truncate(c.get('quote',''), 140))}”</span>" if c.get("quote") else "")
                + "</li>"
                for c in claims[:10]
            )
            rows.append((f"Claims ({len(claims)})", f"<ul class='plain-list'>{cl}</ul>"))
        if args.get("checked_sources"):
            cs = "".join(f"<li>{esc(x)}</li>" for x in args["checked_sources"][:8])
            rows.append(("Checked Sources", f"<ul class='plain-list'>{cs}</ul>"))
        if rows:
            details_html = _render_collapsible("Inspect recorded claims & sources", _render_kv_table(rows))

    elif tool_name == "set_assessment":
        tag, tag_tone, filter_cat = "DB WRITE", "decision", "decisions"
        asm = args.get("assessment") if isinstance(args.get("assessment"), dict) else args
        ev_cls = asm.get("class") or (res.get("class") if isinstance(res, dict) else None)
        reasons = asm.get("class_reasons") or []
        chains = asm.get("capture_chains") or []
        primary_parts.append("<span class='step-text'>Assessment</span>")
        primary_parts.append(chip("class", ev_cls or "—", tone=tone_for_value(str(ev_cls))))
        for ch in chains[:3]:
            tid = ch.get("token_id") or ""
            cc = ch.get("capture_class") or ""
            sc = ch.get("capture_score")
            primary_parts.append(chip(short_token(tid), f"{cc}" + (f" ({sc})" if sc is not None else ""), tone=tone_for_value(cc)))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        if reasons:
            primary_parts.append(f"<div class='step-subline'>{esc(truncate(reasons[0], 200))}</div>")
        rows = []
        if reasons:
            rows.append(("Class Reasons", "<ul class='plain-list'>" + "".join(f"<li>{esc(r)}</li>" for r in reasons) + "</ul>"))
        dims = asm.get("dims") or (res.get("dims") if isinstance(res, dict) else None)
        if isinstance(dims, dict) and dims:
            dim_items = []
            for dk, dv in dims.items():
                if isinstance(dv, dict):
                    sc = dv.get("score") if dv.get("score") is not None else dv.get("value")
                    rat = dv.get("rationale") or ""
                    dim_items.append(f"<li><strong>{esc(dk)}</strong>" + (f" ({esc(sc)})" if sc is not None else "") + (f": {esc(truncate(rat, 160))}" if rat else "") + "</li>")
            if dim_items:
                rows.append(("Dimensions", f"<ul class='plain-list'>{''.join(dim_items)}</ul>"))
        if chains:
            ch_lis = "".join(
                f"<li><code>{esc(c.get('token_id'))}</code> · <strong>{esc(c.get('capture_class'))}</strong> "
                f"(score {esc(c.get('capture_score'))}) — {esc(c.get('capture_recipient') or '')}</li>"
                for c in chains
            )
            rows.append(("Capture Chains", f"<ul class='plain-list'>{ch_lis}</ul>"))
        if rows:
            details_html = _render_collapsible("Inspect assessment rationale & dimensions", _render_kv_table(rows))

    elif tool_name == "set_beneficiaries":
        tag, tag_tone, filter_cat = "DB WRITE", "decision", "decisions"
        edges = args.get("edges") or []
        primary_parts.append("<span class='step-text'>Beneficiaries</span>")
        if not edges:
            primary_parts.append(chip("edges", "none"))
        for e in edges[:4]:
            tid = e.get("token_id") or e.get("entity_id") or "?"
            d = e.get("direction") or ""
            exp = e.get("exposure_score")
            lbl = f"{d}" + (f" · exp {exp}" if exp is not None else "")
            primary_parts.append(chip(short_token(str(tid)), lbl, tone=tone_for_value(d)))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        rows = []
        if edges:
            el = "".join(
                f"<li><code>{esc(e.get('token_id') or e.get('entity_id'))}</code> · {esc(e.get('direction'))} "
                f"(exposure {esc(e.get('exposure_score'))}, {esc(e.get('edge_certainty'))}) — {esc(e.get('causal_chain') or '')}</li>"
                for e in edges
            )
            rows.append(("Beneficiary Edges", f"<ul class='plain-list'>{el}</ul>"))
        if args.get("no_credible_secondary_reason"):
            rows.append(("Secondary Check", esc(args["no_credible_secondary_reason"])))
        if rows:
            details_html = _render_collapsible("Inspect beneficiary mapping", _render_kv_table(rows))

    elif tool_name == "add_observation":
        tag, tag_tone, filter_cat = "DB WRITE", "decision", "decisions"
        link = args.get("link") or (res.get("link_type") if isinstance(res, dict) else "OBSERVATION")
        cert = args.get("certainty")
        fresh = args.get("freshness")
        claims = args.get("claims") or []
        primary_parts.append("<span class='step-text'>Observation</span>")
        primary_parts.append(chip("link", str(link), tone=tone_for_value(str(link))))
        if cert:
            primary_parts.append(chip("certainty", cert, tone=tone_for_value(cert)))
        if fresh:
            primary_parts.append(chip("freshness", fresh, tone=tone_for_value(fresh)))
        if claims:
            primary_parts.append(f"<span class='step-muted'>{len(claims)} claim{'s' if len(claims) != 1 else ''}</span>")
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        if claims:
            c0 = claims[0]
            preview = f"{c0.get('subject','')} {c0.get('predicate','')} {c0.get('object','')}".strip()
            if preview:
                primary_parts.append(f"<div class='step-subline'>{esc(truncate(preview, 180))}</div>")
            cl = "".join(
                f"<li><strong>{esc(c.get('subject',''))}</strong> {esc(c.get('predicate',''))} {esc(c.get('object',''))}"
                + (f" <span class='step-muted'>— “{esc(truncate(c.get('quote',''), 140))}”</span>" if c.get("quote") else "")
                + "</li>"
                for c in claims[:10]
            )
            details_html = _render_collapsible(f"View {len(claims)} observation claims", f"<ul class='plain-list'>{cl}</ul>")

    elif tool_name == "merge_into":
        tag, tag_tone, filter_cat = "MERGE", "decision", "decisions"
        target_ev = args.get("event_id") or ""
        primary_parts.append(f"<span class='step-text'>Merged duplicate event into</span> <code class='q-mono'>{esc(target_ev)}</code>")
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))

    # --- 8. PUBLISHING & WATCHES ---
    elif tool_name == "publish_card":
        tag, tag_tone, filter_cat = "CARD", "publish", "decisions"
        kind = args.get("kind") or "CARD"
        verdict = args.get("verdict") or ""
        deliv = (res.get("delivery_status") if isinstance(res, dict) else None) or ""
        primary_parts.append(chip("kind", kind, tone=tone_for_value(kind)))
        if deliv:
            primary_parts.append(chip(deliv, tone="ink"))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        if verdict:
            primary_parts.append(f"<div class='step-subline'>{esc(truncate(verdict, 200))}</div>")
        rows = []
        for k in ("verdict", "what", "why", "unconfirmed"):
            if args.get(k):
                rows.append((k.upper(), _inline_md(str(args[k]))))
        if rows:
            details_html = _render_collapsible("View published card fields", _render_kv_table(rows))

    elif tool_name == "publish_research":
        tag, tag_tone, filter_cat = "RESEARCH", "publish", "decisions"
        parts = res.get("parts") if isinstance(res, dict) else None
        deliv = (res.get("delivery_status") if isinstance(res, dict) else None) or ""
        r_cls = args.get("class")
        primary_parts.append(chip("Deep Research", f"{parts} part{'s' if parts != 1 else ''}" if parts else "published", tone="ink"))
        if r_cls:
            primary_parts.append(chip("class", r_cls, tone=tone_for_value(str(r_cls))))
        if args.get("card_was_wrong"):
            primary_parts.append(chip("card_was_wrong", "CORRECTED", tone="warn"))
        if deliv:
            primary_parts.append(chip(deliv, tone="neutral"))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        verdict = args.get("verdict") or args.get("what_happened") or ""
        if verdict:
            primary_parts.append(f"<div class='step-subline'>{esc(truncate(verdict, 200))}</div>")
        rows = []
        for k in ("class_reason", "card_was_wrong", "verdict", "recommendation", "what_happened", "size", "mechanism", "who_else", "market", "not_verified", "unknown", "watch_plan", "more"):
            if args.get(k):
                rows.append((k.replace("_", " ").title(), render_markdown(str(args[k]))))
        if rows:
            details_html = _render_collapsible("View research report sections", _render_kv_table(rows))

    elif tool_name == "decide":
        dec = str(args.get("decision") or "").upper()
        is_send = dec == "SEND"
        text_val = str(args.get("text") or "")
        is_corr = is_send and text_val.lstrip().lower().startswith("correction")
        tag = "ALERT" if is_send else "DECIDE"
        tag_tone = "publish" if is_send else "decision"
        filter_cat = "decisions"
        primary_parts.append(chip("decision", dec or "DECIDE", tone="ink" if is_send else "neutral"))
        if is_corr:
            primary_parts.append(chip("CORRECTION", tone="warn"))
        if args.get("same_story_as"):
            primary_parts.append(chip("same_story_as", str(args["same_story_as"])))
        for tid in (args.get("token_ids") or [])[:4]:
            primary_parts.append(f"<span class='tok-chip'>{esc(short_token(str(tid)))}</span>")
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        sub = args.get("statement") or args.get("reason") or ""
        if sub:
            primary_parts.append(f"<div class='step-subline'>{esc(truncate(str(sub), 220))}</div>")
        rows = []
        if args.get("statement"):
            rows.append(("Statement", _inline_md(str(args["statement"]))))
        if text_val:
            rows.append(("Alert Text", render_markdown(text_val)))
        if args.get("source_url"):
            u = str(args["source_url"])
            rows.append(("Primary Source", f"<a href='{esc(u)}' target='_blank' rel='noopener noreferrer'>{esc(u)}</a>"))
        if args.get("reason"):
            rows.append(("Operator Reason", _inline_md(str(args["reason"]))))
        if args.get("token_ids"):
            rows.append(("Token IDs", ", ".join(esc(str(t)) for t in args["token_ids"])))
        if args.get("same_story_as"):
            rows.append(("Same Story As", esc(str(args["same_story_as"]))))
        if rows:
            details_html = _render_collapsible("Inspect decide payload", _render_kv_table(rows))

    elif tool_name == "schedule_milestone":
        tag, tag_tone, filter_cat = "WATCH", "decision", "decisions"
        ms_name = args.get("text") or args.get("name") or "scheduled"
        primary_parts.append(chip("MILESTONE", truncate(str(ms_name), 80), tone="ink"))
        if args.get("due_at"):
            primary_parts.append(chip("due", str(args["due_at"])[:16]))
        if args.get("source_id"):
            primary_parts.append(chip("source", str(args["source_id"])))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))

    elif tool_name in ("set_wake_schedule", "set_watch_condition"):
        tag, tag_tone, filter_cat = "WATCH", "decision", "decisions"
        action = args.get("action") or "SET"
        primary_parts.append(chip(action, tone=tone_for_value(action)))
        if args.get("every_minutes"):
            primary_parts.append(chip("cadence", f"every {args['every_minutes']}m"))
        if args.get("review_at"):
            primary_parts.append(chip("review_at", str(args["review_at"])[11:16] + " UTC"))
        q = args.get("question") or args.get("review_question") or args.get("text") or ""
        if q:
            primary_parts.append(f"<div class='step-subline'>{esc(truncate(q, 210))}</div>")
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))

    else:
        # Generic clean fallback (never dumps raw JSON inline)
        primary_parts.append(f"<span class='step-text'>{esc(tool_name)}</span>")
        for k, v in list(args.items())[:3]:
            if v is not None and not isinstance(v, (dict, list)):
                primary_parts.append(chip(k, truncate(str(v), 50)))
        if status != "OK":
            primary_parts.append(chip(err_reason or status, tone="fail"))
        if res_text:
            details_html = _render_collapsible("View tool output", f"<pre class='code-block'><code>{esc(res_text[:2500])}</code></pre>")

    return {
        "kind": "tool",
        "tool": tool_name,
        "tag": tag,
        "tag_tone": tag_tone,
        "filter_cat": filter_cat,
        "ts": fmt_hms(ts),
        "status": status,
        "has_err_chip": status != "OK" and bool(err_reason),
        "primary_html": " ".join(primary_parts),
        "details_html": details_html,
    }


def _describe_input_trigger(msg: dict[str, Any], phase_hint: int | None = None) -> tuple[str, str, str]:
    """Return (turn_badge, trigger_summary_html, collapsible_detail_html) for an INPUT message."""
    content = msg.get("content") or {}
    payload = content.get("payload") or {}
    pkind = str(payload.get("kind") or "INPUT").upper()
    parsed = try_json(content.get("text"))

    if pkind == "NEW_ITEM":
        item = (parsed or {}).get("item") if isinstance(parsed, dict) else None
        if isinstance(item, dict):
            doc = item.get("document") or {}
            title = doc.get("title") or item.get("text") or "(incoming item)"
            author = item.get("author") or "Source"
            url = doc.get("url") or ""
            phase_lbl = f"Phase {phase_hint}" if phase_hint else "New Item"
            summary = f"<strong>{esc(author)}</strong>: {esc(truncate(title, 180))}"
            body_text = item.get("text") or ""
            detail_rows = []
            if url:
                detail_rows.append(("URL", f"<span class='mono'>{esc(url)}</span>"))
            if body_text:
                detail_rows.append(("Body", f"<div class='prose-compact'>{render_markdown(body_text[:2000])}</div>"))
            detail = _render_collapsible("Inspect incoming item", _render_kv_table(detail_rows)) if detail_rows else ""
            return (f"NEW_ITEM · {phase_lbl}", summary, detail)
        return ("NEW_ITEM", "Incoming feed item received.", "")

    if pkind == "RESEARCH":
        ev_id = payload.get("event_id") or ""
        ck = payload.get("card_kind") or ""
        summary = f"Post-card deep research triggered for <code class='q-mono'>{esc(ev_id)}</code>" + (
            f" after <strong>{esc(ck)}</strong> card" if ck else ""
        )
        return ("RESEARCH · Deep Research", summary, "")

    if pkind == "ITEM_ADDED":
        ev_id = payload.get("event_id") or ""
        absorbed = payload.get("absorbed_event_id") or ""
        n_items = len(payload.get("item_ids") or [])
        summary = (
            f"Follow-up update delivered to <code class='q-mono'>{esc(ev_id)}</code>"
            + (f" (merged from <code class='q-mono'>{esc(absorbed)}</code>)" if absorbed else "")
            + (f" · {n_items} item{'s' if n_items != 1 else ''}" if n_items else "")
        )
        return ("ITEM_ADDED · Follow-up", summary, "")

    if pkind == "CONDITION_FIRED":
        cond = payload.get("condition") or {}
        ev_id = cond.get("event_id") or ""
        summary = f"Armed watch condition fired for <code class='q-mono'>{esc(ev_id)}</code>"
        return ("CONDITION_FIRED · Watch Trigger", summary, "")

    return (pkind, f"System wake ({esc(pkind)})", "")


def build_trajectory_turns(sdir: Path) -> list[dict[str, Any]]:
    """
    Parse db_dump/agent_messages.json into chronological Turns grouped by INPUT trigger,
    matching every function_tool_call with its TOOL_RESULT by call_id.
    """
    am_path = sdir / "db_dump" / "agent_messages.json"
    if not am_path.exists():
        return []
    msgs = json.loads(am_path.read_text(encoding="utf-8"))
    if not msgs:
        return []

    # Map tool results by call_id across all messages
    results_by_call: dict[str, dict[str, Any]] = {}
    for m in msgs:
        if m.get("kind") == "TOOL_RESULT" and m.get("call_id"):
            results_by_call[m["call_id"]] = m

    # Group messages by session_id, sorted strictly by seq
    by_session: dict[str, list[dict[str, Any]]] = defaultdict(list)
    for m in msgs:
        by_session[m.get("session_id") or "default"].append(m)
    for sid in by_session:
        by_session[sid].sort(key=lambda x: (x.get("seq", 0), x.get("id", 0)))

    # Segment each session into turns starting at each INPUT message
    raw_turns: list[dict[str, Any]] = []
    for sid, smgs in by_session.items():
        current_input: dict[str, Any] | None = None
        current_msgs: list[dict[str, Any]] = []
        for m in smgs:
            if m.get("kind") == "INPUT":
                if current_input is not None or current_msgs:
                    raw_turns.append({"session_id": sid, "input": current_input, "msgs": current_msgs})
                current_input = m
                current_msgs = []
            elif m.get("kind") == "ASSISTANT":
                current_msgs.append(m)
        if current_input is not None or current_msgs:
            raw_turns.append({"session_id": sid, "input": current_input, "msgs": current_msgs})

    # Sort turns chronologically by first assistant execution time (falling back to input created_at)
    # This handles RESEARCH inputs that are enqueued 5s before Turn 1's final assistant prose finishes.
    def turn_sort_key(t: dict[str, Any]) -> tuple[str, str, int]:
        first_exec = ""
        if t["msgs"]:
            first_exec = t["msgs"][0].get("created_at") or ""
        inp_ts = (t["input"] or {}).get("created_at") or ""
        inp_seq = (t["input"] or {}).get("seq") or 0
        return (first_exec or inp_ts, inp_ts, inp_seq)

    raw_turns.sort(key=turn_sort_key)

    # Number NEW_ITEM phases cleanly
    new_item_seen = 0
    turns: list[dict[str, Any]] = []
    for idx, rt in enumerate(raw_turns, start=1):
        inp = rt["input"]
        pkind = ((inp or {}).get("content") or {}).get("payload", {}).get("kind", "")
        phase_hint = None
        if pkind == "NEW_ITEM":
            new_item_seen += 1
            phase_hint = new_item_seen

        turn_badge, trig_html, trig_detail = (
            _describe_input_trigger(inp, phase_hint) if inp else ("TURN", "", "")
        )
        start_ts = fmt_hms((inp or {}).get("created_at") or (rt["msgs"][0].get("created_at") if rt["msgs"] else None))

        steps: list[dict[str, Any]] = []
        for am in rt["msgs"]:
            am_ts = am.get("created_at") or ""
            blocks = (am.get("content") or {}).get("content_blocks") or []
            for b in blocks:
                bt = b.get("type")
                if bt == "reasoning":
                    rtxt = ((b.get("reasoning") or {}).get("text") or "").strip()
                    rtxt_clean = re.sub(r"^\*\*(.*)\*\*$", r"\1", rtxt).strip()
                    if rtxt_clean:
                        steps.append(
                            {
                                "kind": "reasoning",
                                "tool": "reasoning",
                                "tag": "THINK",
                                "tag_tone": "think",
                                "filter_cat": "think",
                                "ts": fmt_hms(am_ts),
                                "status": "OK",
                                "primary_html": f"<span class='think-text'>{esc(rtxt_clean)}</span>",
                                "details_html": "",
                            }
                        )
                elif bt == "function_tool_call":
                    fc = b.get("function_tool_call") or {}
                    tname = fc.get("name") or "unknown"
                    cid = fc.get("call_id") or ""
                    res_msg = results_by_call.get(cid) or {}
                    res_text = ((res_msg.get("content") or {}).get("text") or "")
                    res_status = res_msg.get("tool_status") or "OK"
                    res_ts = res_msg.get("created_at") or am_ts
                    steps.append(format_tool_step(tname, fc.get("arguments"), res_text, res_status, res_ts))
                elif bt == "assistant_gen_text":
                    ptxt = ((b.get("assistant_gen_text") or {}).get("text") or "").strip()
                    if ptxt:
                        steps.append(
                            {
                                "kind": "prose",
                                "tool": "assistant",
                                "tag": "SUMMARY",
                                "tag_tone": "prose",
                                "filter_cat": "decisions",
                                "ts": fmt_hms(am_ts),
                                "status": "OK",
                                "primary_html": f"<div class='prose-step'>{render_markdown(ptxt)}</div>",
                                "details_html": "",
                            }
                        )

        turns.append(
            {
                "index": idx,
                "session_short": (rt["session_id"] or "")[-6:],
                "badge": turn_badge,
                "start_ts": start_ts,
                "trigger_html": trig_html,
                "trigger_detail": trig_detail,
                "steps": steps,
            }
        )

    return turns


# ---------------------------------------------------------------------------
# Published outputs loader (cards + reassembled deep research)
# ---------------------------------------------------------------------------


def load_published_outputs(sdir: Path) -> tuple[list[dict[str, Any]], list[dict[str, Any]], list[dict[str, Any]]]:
    """Load Tank cards (`cards.json`), one-decision rows (`decisions.json`), and Deep Research (`telegram_messages.json`)."""
    cards: list[dict[str, Any]] = []
    cards_path = sdir / "db_dump" / "cards.json"
    if cards_path.exists():
        raw_cards = json.loads(cards_path.read_text(encoding="utf-8"))
        raw_cards.sort(key=lambda c: (c.get("created_at") or "", c.get("version") or 0))
        for c in raw_cards:
            body = c.get("body")
            body_text = body.get("text", "") if isinstance(body, dict) else str(body or "")
            cards.append(
                {
                    "event_id": c.get("event_id") or "",
                    "version": c.get("version") or 1,
                    "kind": c.get("kind") or "CARD",
                    "class": c.get("class") or "",
                    "token_ids": c.get("token_ids") or [],
                    "created_at": c.get("created_at") or "",
                    "text": body_text,
                }
            )

    decisions: list[dict[str, Any]] = []
    dec_path = sdir / "db_dump" / "decisions.json"
    if dec_path.exists():
        raw_dec = json.loads(dec_path.read_text(encoding="utf-8"))
        raw_dec.sort(key=lambda d: d.get("created_at") or "")
        for d in raw_dec:
            txt = str(d.get("text") or "")
            decisions.append(
                {
                    "decision_id": d.get("decision_id") or "",
                    "event_id": d.get("event_id") or "",
                    "send": bool(d.get("send")),
                    "is_correction": bool(d.get("send")) and txt.lstrip().lower().startswith("correction"),
                    "text": txt,
                    "source_url": d.get("source_url") or "",
                    "reason": str(d.get("reason") or ""),
                    "created_at": d.get("created_at") or "",
                }
            )

    research_docs: list[dict[str, Any]] = []
    tg_path = sdir / "db_dump" / "telegram_messages.json"
    if tg_path.exists():
        raw_tg = json.loads(tg_path.read_text(encoding="utf-8"))
        answers = [t for t in raw_tg if t.get("kind") == "ANSWER" and isinstance(t.get("content"), dict)]
        answers.sort(key=lambda t: (t.get("created_at") or "", (t.get("content") or {}).get("part", 0), t.get("id", 0)))
        # Group consecutive parts starting at part == 0 into unified documents
        current_group: list[dict[str, Any]] = []
        for a in answers:
            part_num = (a.get("content") or {}).get("part", 0)
            if part_num == 0 and current_group:
                research_docs.append(_merge_answer_group(current_group))
                current_group = []
            current_group.append(a)
        if current_group:
            research_docs.append(_merge_answer_group(current_group))

    return cards, research_docs, decisions


def _merge_answer_group(group: list[dict[str, Any]]) -> dict[str, Any]:
    first = group[0]
    texts = [((g.get("content") or {}).get("text") or "").strip() for g in group]
    return {
        "event_id": first.get("event_id") or "",
        "parts": len(group),
        "created_at": first.get("sent_at") or first.get("created_at") or "",
        "text": "\n\n".join(t for t in texts if t),
    }


# ---------------------------------------------------------------------------
# Scenario brief & Expected vs Actual builders
# ---------------------------------------------------------------------------


def extract_phase_triggers(spec: dict[str, Any], phase: int) -> list[dict[str, str]]:
    """Extract clean Phase 1 / Phase 2 headline/post triggers from scenario spec."""
    items: list[dict[str, str]] = []
    for f in spec.get("feeds") or []:
        if f.get("phase") == phase:
            items.append(
                {
                    "channel": f"RSS · {f.get('feed_host') or f.get('source_id') or 'Feed'}",
                    "title": f.get("title") or "",
                    "body": f.get("body_text") or f.get("summary") or "",
                    "url": f.get("url") or "",
                }
            )
    for x in spec.get("x_posts") or []:
        if x.get("phase") == phase:
            items.append(
                {
                    "channel": f"X · @{x.get('author') or 'account'}",
                    "title": "",
                    "body": x.get("text") or "",
                    "url": x.get("url") or "",
                }
            )
    return items


def build_expected_vs_actual_rows(scen: dict[str, Any], spec: dict[str, Any]) -> list[tuple[str, str, str]]:
    """Return list of (Metric, Expected HTML, Actual HTML) rows for Section 2."""
    gt = spec.get("ground_truth") or {}
    act = scen.get("actual_summary") or {}
    rows: list[tuple[str, str, str]] = []

    if act.get("pipeline") == "one-decision":
        exp_pub = "—"
        if gt.get("card_policy"):
            exp_pub = str(gt["card_policy"]).replace("_", " ")
        elif "expected_card_published" in gt:
            exp_pub = "SEND alert" if gt["expected_card_published"] else "DO_NOT_SEND (stay silent)"
        dec_n = act.get("decisions_count", 0)
        sent_n = act.get("decisions_sent", 0)
        dec_badge = chip("SEND", f"{sent_n} alert{'s' if sent_n != 1 else ''}", tone="ink") if sent_n else chip("DO_NOT_SEND", "silent", tone="neutral")
        rows.append(("Alert Decision", esc(exp_pub), f"{dec_badge} <span class='muted'>({dec_n} total decision{'s' if dec_n != 1 else ''})</span>"))

        exp_tok_parts = []
        if gt.get("required_mapped_tokens"):
            exp_tok_parts.append("Required: " + ", ".join(gt["required_mapped_tokens"]))
        elif gt.get("primary_tokens"):
            exp_tok_parts.append(", ".join(gt["primary_tokens"]))
        if gt.get("forbidden_tokens"):
            exp_tok_parts.append("Forbidden: " + ", ".join(gt["forbidden_tokens"]))
        act_toks = act.get("token_ids") or []
        act_tok_html = " ".join(f"<code class='tok-chip'>{esc(t)}</code>" for t in act_toks) if act_toks else "<span class='muted'>None</span>"
        rows.append(("Tokens Mapped", esc("; ".join(exp_tok_parts) if exp_tok_parts else "None"), act_tok_html))

        ms = act.get("milestones") or []
        exp_ms = "Milestone armed" if gt.get("expected_watch_armed") else "—"
        ms_html = (
            " · ".join(f"{esc(m.get('text') or 'milestone')} ({esc(m.get('status') or '')})" for m in ms)
            if ms
            else "<span class='muted'>None</span>"
        )
        rows.append(("Milestones", esc(exp_ms), ms_html))
        return rows

    # 1. Event Recorded
    exp_ev = "Yes (event recorded)" if gt.get("expected_is_event") else "No (reject / non-event)"
    if gt.get("allow_no_event"):
        exp_ev += " — or no-event allowed"
    act_ev_n = act.get("events_count", 0)
    act_ev = f"{act_ev_n} event{'s' if act_ev_n != 1 else ''}" if act_ev_n else "None (rejected)"
    rows.append(("Event Recorded", esc(exp_ev), esc(act_ev)))

    # 2. Class
    exp_cls_parts = []
    if gt.get("expected_classes"):
        exp_cls_parts.append(" / ".join(gt["expected_classes"]))
    if gt.get("preferred_classes"):
        exp_cls_parts.append("Preferred: " + " / ".join(gt["preferred_classes"]))
    if gt.get("acceptable_classes"):
        exp_cls_parts.append("Acceptable: " + " / ".join(gt["acceptable_classes"]))
    if gt.get("forbidden_classes"):
        exp_cls_parts.append("Forbidden: " + ", ".join(gt["forbidden_classes"]))
    exp_cls = "; ".join(exp_cls_parts) if exp_cls_parts else "—"
    act_cls = chip(act["class"], tone=tone_for_value(act["class"])) if act.get("class") else "<span class='muted'>—</span>"
    rows.append(("Significance Class", esc(exp_cls), act_cls))

    # 3. Stage
    exp_stg_parts = []
    if gt.get("expected_stages"):
        exp_stg_parts.append(" / ".join(gt["expected_stages"]))
    if gt.get("expected_final_stage"):
        fs = gt["expected_final_stage"]
        exp_stg_parts.append("Final: " + (" / ".join(fs) if isinstance(fs, list) else str(fs)))
    if gt.get("forbidden_stages"):
        exp_stg_parts.append("Forbidden: " + ", ".join(gt["forbidden_stages"]))
    act_stg = chip(act["stage"], tone=tone_for_value(act["stage"])) if act.get("stage") else "<span class='muted'>—</span>"
    rows.append(("Stage", esc("; ".join(exp_stg_parts) if exp_stg_parts else "—"), act_stg))

    # 4. Certainty
    exp_cert_parts = []
    if gt.get("expected_certainty"):
        exp_cert_parts.append(" / ".join(gt["expected_certainty"]))
    if gt.get("expected_phase1_certainty"):
        p1c = gt["expected_phase1_certainty"]
        exp_cert_parts.append("P1: " + (" / ".join(p1c) if isinstance(p1c, list) else str(p1c)))
    if gt.get("expected_final_certainty"):
        fc = gt["expected_final_certainty"]
        exp_cert_parts.append("Final: " + (" / ".join(fc) if isinstance(fc, list) else str(fc)))
    act_cert = chip(act["certainty"], tone=tone_for_value(act["certainty"])) if act.get("certainty") else "<span class='muted'>—</span>"
    rows.append(("Certainty", esc("; ".join(exp_cert_parts) if exp_cert_parts else "—"), act_cert))

    # 5. Freshness & Lifecycle
    exp_fl = []
    if gt.get("expected_freshness"):
        fr = gt["expected_freshness"]
        exp_fl.append("Freshness: " + (" / ".join(fr) if isinstance(fr, list) else str(fr)))
    if gt.get("expected_final_lifecycle"):
        lc = gt["expected_final_lifecycle"]
        exp_fl.append("Lifecycle: " + (" / ".join(lc) if isinstance(lc, list) else str(lc)))
    act_fl_chips = []
    if act.get("freshness"):
        act_fl_chips.append(chip("fresh", act["freshness"], tone=tone_for_value(act["freshness"])))
    if act.get("lifecycle"):
        act_fl_chips.append(chip("lifecycle", act["lifecycle"], tone=tone_for_value(act["lifecycle"])))
    rows.append(("Freshness / Lifecycle", esc("; ".join(exp_fl) if exp_fl else "—"), " ".join(act_fl_chips) or "<span class='muted'>—</span>"))

    # 6. Tokens Mapped
    exp_tok_parts = []
    if gt.get("required_mapped_tokens"):
        exp_tok_parts.append("Required: " + ", ".join(gt["required_mapped_tokens"]))
    elif gt.get("primary_tokens"):
        exp_tok_parts.append(", ".join(gt["primary_tokens"]))
    if gt.get("forbidden_tokens"):
        exp_tok_parts.append("Forbidden: " + ", ".join(gt["forbidden_tokens"]))
    act_toks = act.get("token_ids") or []
    act_tok_html = " ".join(f"<code class='tok-chip'>{esc(t)}</code>" for t in act_toks) if act_toks else "<span class='muted'>None</span>"
    rows.append(("Tokens Mapped", esc("; ".join(exp_tok_parts) if exp_tok_parts else "None"), act_tok_html))

    # 7. Market Truth Action & Confidence
    exp_act_parts = []
    if gt.get("expected_actions"):
        ea = gt["expected_actions"]
        if isinstance(ea, dict):
            exp_act_parts.append(", ".join(f"{short_token(k)}→{v}" for k, v in ea.items()))
        else:
            exp_act_parts.append(" / ".join(ea))
    for fk in ("forbidden_actions", "forbidden_final_actions"):
        if gt.get(fk):
            exp_act_parts.append("Forbidden: " + ", ".join(gt[fk]))
    act_actions = act.get("actions") or {}
    act_mc = act.get("move_classes") or {}
    act_dc = act.get("data_confidence") or {}
    if act_actions or act_dc:
        mt_chips = []
        all_t = sorted(set(act_actions.keys()) | set(act_dc.keys()) | set(act_mc.keys()))
        for t in all_t:
            a_vals = sorted(set(act_actions.get(t) or []))
            dc_vals = sorted(set(act_dc.get(t) or []))
            mc_vals = sorted(set(act_mc.get(t) or []))
            desc = "/".join(a_vals) if a_vals else "—"
            if dc_vals:
                desc += f" · conf {'/'.join(dc_vals)}"
            if mc_vals:
                desc += f" · {'/'.join(mc_vals)}"
            mt_chips.append(chip(short_token(t), desc, tone=tone_for_value(a_vals[-1] if a_vals else "")))
        act_mt_html = " ".join(mt_chips)
    else:
        act_mt_html = "<span class='muted'>Not evaluated</span>"
    rows.append(("Market Truth & Action", esc("; ".join(exp_act_parts) if exp_act_parts else "—"), act_mt_html))

    # 8. Cards & Research Published
    exp_pub = "—"
    if gt.get("card_policy"):
        exp_pub = str(gt["card_policy"]).replace("_", " ")
    elif "expected_card_published" in gt:
        exp_pub = "Publish card" if gt["expected_card_published"] else "Withhold card (silent)"
    cc = act.get("cards_count", 0)
    rc = act.get("research_count", 0)
    fc = act.get("findings_count", 0)
    ck = act.get("card_kinds") or []
    act_pub_parts = [f"{cc} card{'s' if cc != 1 else ''}" + (f" ({', '.join(ck)})" if ck else "")]
    if rc:
        act_pub_parts.append(f"{rc} deep research part{'s' if rc != 1 else ''}")
    if fc:
        act_pub_parts.append(f"{fc} finding{'s' if fc != 1 else ''}")
    rows.append(("Cards & Research", esc(exp_pub), esc(" · ".join(act_pub_parts))))

    # 9. Watches & Links
    exp_wl = []
    if gt.get("expected_watch_armed"):
        exp_wl.append("Watch armed")
    if gt.get("expected_phase2_link"):
        exp_wl.append("Phase 2 link: " + " / ".join(gt["expected_phase2_link"]))
    watches = act.get("watches") or []
    links = act.get("links") or []
    w_summary = []
    if watches:
        armed = sum(1 for w in watches if (w.get("status") or "").upper() == "ARMED")
        canc = sum(1 for w in watches if (w.get("status") or "").upper() == "CANCELLED")
        w_parts = []
        if armed:
            w_parts.append(f"{armed} ARMED")
        if canc:
            w_parts.append(f"{canc} CANCELLED")
        w_summary.append("Watches: " + (", ".join(w_parts) or str(len(watches))))
    else:
        w_summary.append("Watches: 0")
    if links:
        w_summary.append("Links: " + " → ".join(links))
    rows.append(("Watches & Links", esc("; ".join(exp_wl) if exp_wl else "—"), esc(" · ".join(w_summary))))

    return rows


# ---------------------------------------------------------------------------
# CSS & JS Assets (Editorial Swiss Minimalist — Zero External Dependencies)
# ---------------------------------------------------------------------------


STYLE_CSS = """\
:root {
  --bg: #fafafa;
  --surface: #ffffff;
  --surface-subtle: #f5f6f8;
  --border: #e5e7eb;
  --border-strong: #d1d5db;
  --ink: #111111;
  --ink-secondary: #374151;
  --muted: #57606a;
  --muted-light: #6e7781;
  --accent: #0f4c81;
  --pass-ink: #166534;
  --pass-bg: #ecfdf3;
  --pass-border: #bbf7d0;
  --warn-ink: #92400e;
  --warn-bg: #fffbeb;
  --warn-border: #fde68a;
  --fail-ink: #991b1b;
  --fail-bg: #fef2f2;
  --fail-border: #fecaca;
  --sans: -apple-system, BlinkMacSystemFont, "Inter", "Segoe UI", "Helvetica Neue", Arial, sans-serif;
  --mono: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
}

*, *::before, *::after { box-sizing: border-box; }

html {
  background: var(--bg);
  color: var(--ink);
  font-family: var(--sans);
  font-size: 14px;
  line-height: 1.55;
  -webkit-font-smoothing: antialiased;
}

body {
  margin: 0;
  padding: 0 24px 64px;
}

a { color: var(--accent); text-decoration: none; }
a:hover { text-decoration: underline; }

.page {
  max-width: 1180px;
  margin: 0 auto;
  padding-top: 32px;
}

.page-narrow {
  max-width: 1040px;
}

.mono, code {
  font-family: var(--mono);
}

code {
  font-size: 12px;
  background: var(--surface-subtle);
  padding: 1px 5px;
  border-radius: 3px;
  border: 1px solid var(--border);
}

.num {
  font-variant-numeric: tabular-nums;
}

.muted {
  color: var(--muted);
}

/* Header & Navigation */
.top-nav {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding-bottom: 16px;
  margin-bottom: 24px;
  border-bottom: 1px solid var(--border);
  font-size: 13px;
}

.top-nav a {
  color: var(--ink-secondary);
  font-weight: 500;
}

.top-nav a:hover {
  color: var(--ink);
  text-decoration: none;
}

.nav-pager {
  display: flex;
  gap: 16px;
  align-items: center;
}

.nav-disabled {
  color: #b8bfc7;
}

.eyebrow {
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--muted);
  margin-bottom: 6px;
}

h1 {
  margin: 0 0 8px;
  font-size: 26px;
  font-weight: 650;
  letter-spacing: -0.02em;
  line-height: 1.25;
  color: var(--ink);
}

h2 {
  margin: 0 0 14px;
  font-size: 15px;
  font-weight: 650;
  letter-spacing: -0.01em;
  color: var(--ink);
}

h3 {
  margin: 0 0 10px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}

.meta-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
  font-size: 13px;
  color: var(--muted);
}

.meta-sep {
  color: var(--border-strong);
}

/* Inline Summary Strip (No Giant KPI Cards) */
.summary-strip {
  display: flex;
  flex-wrap: wrap;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
  margin: 22px 0 24px;
  overflow: hidden;
}

.summary-cell {
  flex: 1 1 140px;
  padding: 12px 16px;
  border-right: 1px solid var(--border);
}

.summary-cell:last-child {
  border-right: none;
}

.summary-label {
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--muted);
  margin-bottom: 2px;
}

.summary-value {
  font-size: 18px;
  font-weight: 650;
  letter-spacing: -0.01em;
  color: var(--ink);
  font-variant-numeric: tabular-nums;
}

.summary-sub {
  font-size: 12px;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}

/* Badges & Chips */
.badge {
  display: inline-block;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.04em;
  padding: 2px 7px;
  border-radius: 4px;
  border: 1px solid var(--border);
  line-height: 1.4;
  white-space: nowrap;
}

.status-pass {
  color: var(--pass-ink);
  background: var(--pass-bg);
  border-color: var(--pass-border);
}

.status-partial {
  color: var(--warn-ink);
  background: var(--warn-bg);
  border-color: var(--warn-border);
}

.status-fail {
  color: var(--fail-ink);
  background: var(--fail-bg);
  border-color: var(--fail-border);
}

.status-neutral {
  color: var(--muted);
  background: var(--surface-subtle);
  border-color: var(--border);
}

.tok-chip {
  font-family: var(--mono);
  font-size: 11px;
  padding: 1px 5px;
  border-radius: 3px;
  background: var(--surface-subtle);
  border: 1px solid var(--border);
  color: var(--ink-secondary);
  white-space: nowrap;
}

.chip {
  display: inline-flex;
  align-items: baseline;
  gap: 4px;
  font-size: 11.5px;
  line-height: 1.35;
  padding: 2px 7px;
  border-radius: 4px;
  border: 1px solid var(--border);
  background: var(--surface-subtle);
  color: var(--ink-secondary);
  vertical-align: middle;
}

.chip-k {
  color: var(--muted);
  font-size: 10.5px;
}

.chip-v {
  font-family: var(--mono);
  font-weight: 600;
  color: var(--ink);
}

.chip-ink {
  background: #f3f4f6;
  border-color: #d1d5db;
}

.chip-warn {
  background: var(--warn-bg);
  border-color: var(--warn-border);
  color: var(--warn-ink);
}
.chip-warn .chip-v { color: var(--warn-ink); }

.chip-fail {
  background: var(--fail-bg);
  border-color: var(--fail-border);
  color: var(--fail-ink);
}
.chip-fail .chip-v { color: var(--fail-ink); }

/* Filter Bar */
.filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-bottom: 14px;
}

.seg-group {
  display: inline-flex;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 5px;
  overflow: hidden;
}

.seg-btn {
  appearance: none;
  border: none;
  border-right: 1px solid var(--border);
  background: transparent;
  padding: 6px 11px;
  font-family: var(--sans);
  font-size: 12.5px;
  font-weight: 500;
  color: var(--muted);
  cursor: pointer;
}

.seg-btn:last-child { border-right: none; }
.seg-btn:hover { background: var(--surface-subtle); color: var(--ink); }
.seg-btn.active { background: var(--ink); color: #ffffff; }

.filter-select, .filter-input {
  height: 31px;
  padding: 0 10px;
  font-family: var(--sans);
  font-size: 12.5px;
  color: var(--ink);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 5px;
}

.filter-input {
  min-width: 210px;
  flex: 1 1 210px;
  max-width: 320px;
}

.filter-select:focus, .filter-input:focus {
  outline: none;
  border-color: var(--ink);
}

.filter-count {
  margin-left: auto;
  font-size: 12px;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}

/* Tables */
.table-wrap {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
  overflow-x: auto;
}

table.data-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}

table.data-table th {
  text-align: left;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--muted);
  padding: 10px 12px;
  border-bottom: 1px solid var(--border);
  background: var(--surface-subtle);
  white-space: nowrap;
}

table.data-table td {
  padding: 10px 12px;
  border-bottom: 1px solid var(--border);
  vertical-align: middle;
}

table.data-table tbody tr:last-child td {
  border-bottom: none;
}

table.data-table th.num, table.data-table td.num {
  text-align: right;
}

table.clickable-rows tbody tr {
  cursor: pointer;
  transition: background 0.1s ease;
}

table.clickable-rows tbody tr:hover {
  background: #f8f9fb;
}

.scen-link {
  color: var(--ink);
  font-weight: 600;
  display: block;
}

.scen-link:hover {
  color: var(--accent);
  text-decoration: none;
}

.scen-sub {
  font-size: 11.5px;
  color: var(--muted);
  margin-top: 1px;
}

.score-total {
  font-weight: 700;
  color: var(--ink);
}

.score-sub {
  color: var(--muted);
  font-size: 12.5px;
}

/* Category Breakdown */
.cat-section {
  margin-top: 32px;
  padding-top: 24px;
  border-top: 1px solid var(--border);
}

.cat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(310px, 1fr));
  gap: 8px 24px;
}

.cat-item {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 12.5px;
  padding: 4px 0;
}

.cat-label {
  flex: 1;
  color: var(--ink-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.cat-track {
  width: 90px;
  height: 5px;
  background: var(--border);
  border-radius: 3px;
  overflow: hidden;
  flex-shrink: 0;
}

.cat-fill {
  height: 100%;
  background: #374151;
}

.cat-score {
  width: 38px;
  text-align: right;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

/* Case Page Sections */
.section {
  margin-top: 32px;
  padding-top: 24px;
  border-top: 1px solid var(--border);
}

.section-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
}

.section-num {
  font-family: var(--mono);
  font-size: 11px;
  color: var(--muted);
  margin-right: 6px;
}

.panel {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 16px 18px;
}

.brief-text {
  margin: 0 0 16px;
  font-size: 14.5px;
  line-height: 1.6;
  color: var(--ink);
}

.trigger-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(340px, 1fr));
  gap: 12px;
  margin-bottom: 16px;
}

.trigger-box {
  background: var(--surface-subtle);
  border: 1px solid var(--border);
  border-radius: 5px;
  padding: 12px 14px;
}

.trigger-eyebrow {
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.05em;
  text-transform: uppercase;
  color: var(--muted);
  margin-bottom: 5px;
}

.trigger-title {
  font-weight: 600;
  color: var(--ink);
  margin-bottom: 6px;
  line-height: 1.4;
}

.trigger-body {
  font-size: 13px;
  color: var(--ink-secondary);
  line-height: 1.5;
  margin: 0;
}

.trigger-url {
  margin-top: 6px;
  font-size: 11.5px;
  color: var(--muted);
  word-break: break-all;
}

.rubric-box {
  border-left: 2px solid var(--ink);
  padding: 8px 14px;
  background: var(--surface);
  font-size: 13.5px;
  color: var(--ink-secondary);
}

.rubric-label {
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--muted);
  margin-bottom: 4px;
}

/* Score Bars */
.score-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
  margin-bottom: 16px;
  overflow: hidden;
}

@media (max-width: 720px) {
  .score-grid { grid-template-columns: repeat(2, 1fr); }
}

.score-cell {
  padding: 12px 14px;
  border-right: 1px solid var(--border);
}
.score-cell:last-child { border-right: none; }

.score-cell-top {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  margin-bottom: 6px;
}

.score-cell-name {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--muted);
}

.score-cell-val {
  font-size: 14px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}

.score-bar-track {
  height: 4px;
  background: var(--border);
  border-radius: 2px;
  overflow: hidden;
}

.score-bar-fill {
  height: 100%;
  background: var(--ink);
}

.verdict-quote {
  background: var(--surface);
  border: 1px solid var(--border);
  border-left: 3px solid var(--ink);
  border-radius: 4px;
  padding: 12px 16px;
  margin-bottom: 16px;
  font-size: 13.5px;
  color: var(--ink);
}

.verdict-by {
  margin-top: 6px;
  font-size: 11.5px;
  color: var(--muted);
  font-family: var(--mono);
}

.compare-table td:first-child {
  width: 190px;
  font-weight: 500;
  color: var(--muted);
}

/* Judge Assessment */
.two-col {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
  margin-top: 16px;
}

@media (max-width: 760px) {
  .two-col { grid-template-columns: 1fr; }
}

.bullet-list {
  margin: 0;
  padding-left: 18px;
  font-size: 13px;
  color: var(--ink-secondary);
}

.bullet-list li {
  margin-bottom: 6px;
}

.bullet-list li:last-child { margin-bottom: 0; }

.det-details {
  margin-top: 14px;
}

.det-details > summary {
  cursor: pointer;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-secondary);
  padding: 8px 12px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 5px;
  list-style: none;
}

.det-details[open] > summary {
  border-bottom-left-radius: 0;
  border-bottom-right-radius: 0;
  border-bottom: none;
}

.det-details > summary::before {
  content: "▸ ";
  color: var(--muted);
}

.det-details[open] > summary::before {
  content: "▾ ";
}

/* Published Outputs */
.output-doc {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
  margin-bottom: 14px;
  overflow: hidden;
}

.output-doc-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  padding: 10px 16px;
  background: var(--surface-subtle);
  border-bottom: 1px solid var(--border);
  font-size: 12px;
  color: var(--muted);
}

.output-doc-title {
  font-weight: 650;
  color: var(--ink);
  letter-spacing: 0.02em;
}

.output-doc-body {
  padding: 16px 18px;
  font-size: 13.5px;
  line-height: 1.6;
  color: var(--ink-secondary);
}

.output-doc-body p {
  margin: 0 0 10px;
}
.output-doc-body p:last-child { margin-bottom: 0; }

.card-headline {
  font-size: 15px;
  font-weight: 650;
  color: var(--ink);
  margin-bottom: 10px;
  line-height: 1.4;
}

.card-meta-line {
  font-family: var(--mono);
  font-size: 12px;
  color: var(--muted);
  background: var(--surface-subtle);
  border: 1px solid var(--border);
  border-radius: 4px;
  padding: 5px 9px;
  margin: 6px 0;
}

.doc-kv {
  margin: 10px 0;
}

.doc-kv-label {
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.05em;
  color: var(--muted);
  margin-bottom: 4px;
}

.doc-kv-inline-label {
  font-size: 11.5px;
  font-weight: 700;
  letter-spacing: 0.04em;
  color: var(--ink);
  margin-right: 4px;
}

.doc-list {
  margin: 4px 0 8px;
  padding-left: 18px;
}

.doc-list li {
  margin-bottom: 4px;
}

.research-h {
  margin: 16px 0 6px;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.05em;
  text-transform: uppercase;
  color: var(--ink);
  padding-top: 10px;
  border-top: 1px solid var(--border);
}

.research-h:first-child {
  margin-top: 0;
  padding-top: 0;
  border-top: none;
}

.silent-notice {
  background: var(--surface);
  border: 1px dashed var(--border-strong);
  border-radius: 6px;
  padding: 16px 18px;
  color: var(--muted);
  font-size: 13.5px;
}

.silent-notice strong {
  color: var(--ink);
}

/* Agent Trajectory (Star Feature) */
.traj-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-bottom: 16px;
}

.btn-outline {
  appearance: none;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 5px;
  padding: 5px 10px;
  font-family: var(--sans);
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-secondary);
  cursor: pointer;
}

.btn-outline:hover {
  border-color: var(--border-strong);
  color: var(--ink);
}

.think-toggle {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  color: var(--muted);
  cursor: pointer;
  margin-left: auto;
}

.turn-group {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
  margin-bottom: 16px;
  overflow: hidden;
}

.turn-header {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 8px 12px;
  padding: 10px 14px;
  background: var(--surface-subtle);
  border-bottom: 1px solid var(--border);
}

.turn-title {
  font-weight: 650;
  font-size: 13px;
  color: var(--ink);
}

.turn-badge {
  font-family: var(--mono);
  font-size: 11px;
  font-weight: 600;
  color: var(--ink-secondary);
  background: var(--surface);
  border: 1px solid var(--border);
  padding: 1px 6px;
  border-radius: 3px;
}

.turn-meta {
  margin-left: auto;
  font-family: var(--mono);
  font-size: 11.5px;
  color: var(--muted);
}

.turn-trigger {
  padding: 8px 14px;
  font-size: 12.5px;
  color: var(--ink-secondary);
  border-bottom: 1px solid var(--border);
  background: #fcfcfd;
}

.step-list {
  display: flex;
  flex-direction: column;
}

.step-row {
  display: grid;
  grid-template-columns: 62px 86px 1fr;
  gap: 10px;
  align-items: start;
  padding: 9px 14px;
  border-bottom: 1px solid #f0f1f3;
  font-size: 13px;
}

.step-row:last-child {
  border-bottom: none;
}

.step-row.step-think {
  padding-top: 6px;
  padding-bottom: 6px;
  background: #fcfcfd;
}

.step-row.step-prose {
  background: #fafbfc;
}

.step-row.hidden-by-filter {
  display: none;
}

.step-ts {
  font-family: var(--mono);
  font-size: 11.5px;
  color: var(--muted-light);
  padding-top: 2px;
  font-variant-numeric: tabular-nums;
}

.step-tag {
  font-family: var(--mono);
  font-size: 10.5px;
  font-weight: 650;
  letter-spacing: 0.03em;
  padding: 2px 6px;
  border-radius: 3px;
  border: 1px solid var(--border);
  background: var(--surface-subtle);
  color: var(--ink-secondary);
  text-align: center;
  white-space: nowrap;
}

.tag-web { background: #f0f6fc; border-color: #d0e2f5; color: #0f4c81; }
.tag-sql { background: #f4f4f6; border-color: #d4d6dc; color: #374151; }
.tag-market { background: #f3f6f4; border-color: #cfe0d5; color: #1f4e37; }
.tag-decision { background: #f7f5f0; border-color: #e2dac9; color: #5c4813; }
.tag-publish { background: #ecfdf3; border-color: #bbf7d0; color: #166534; }
.tag-think { background: transparent; border-color: transparent; color: #8c959f; font-weight: 500; }
.tag-prose { background: #111111; border-color: #111111; color: #ffffff; }

.step-main {
  min-width: 0;
}

.step-primary {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 5px 7px;
  line-height: 1.45;
}

.step-subline {
  flex-basis: 100%;
  color: var(--ink-secondary);
  font-size: 12.5px;
  margin-top: 2px;
}

.q-mono {
  font-family: var(--mono);
  font-size: 12px;
  color: var(--ink);
  background: var(--surface-subtle);
  border: 1px solid var(--border);
  padding: 1px 6px;
  border-radius: 3px;
  word-break: break-word;
}

.url-mono {
  font-family: var(--mono);
  font-size: 12px;
  color: var(--accent);
  word-break: break-all;
}

.step-text {
  color: var(--ink);
  font-weight: 500;
}

.step-note {
  color: var(--ink-secondary);
  font-size: 12.5px;
}

.step-muted {
  color: var(--muted);
  font-size: 12px;
}

.think-text {
  color: var(--muted);
  font-style: italic;
  font-size: 12.5px;
}

.prose-step {
  color: var(--ink);
  font-size: 13px;
  line-height: 1.55;
}

.prose-step p { margin: 0 0 7px; }
.prose-step p:last-child { margin-bottom: 0; }
.prose-step ul, .prose-step ol { margin: 4px 0 8px; padding-left: 18px; }

/* Collapsible Step Details */
.step-details {
  margin-top: 6px;
}

.step-details > summary {
  cursor: pointer;
  font-size: 12px;
  color: var(--muted);
  list-style: none;
  display: inline-block;
  user-select: none;
}

.step-details > summary:hover {
  color: var(--ink);
}

.step-details > summary::before {
  content: "▸ ";
}

.step-details[open] > summary::before {
  content: "▾ ";
}

.step-details-body {
  margin-top: 8px;
  padding: 10px 12px;
  background: var(--surface-subtle);
  border: 1px solid var(--border);
  border-radius: 4px;
  font-size: 12.5px;
}

.detail-label {
  font-size: 10.5px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--muted);
  margin: 8px 0 4px;
}

.detail-label:first-child { margin-top: 0; }

.code-block {
  margin: 0;
  padding: 8px 10px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 4px;
  overflow-x: auto;
  max-height: 300px;
  font-family: var(--mono);
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--ink);
  white-space: pre-wrap;
  word-break: break-word;
}

.code-block code {
  background: transparent;
  border: none;
  padding: 0;
  font-size: inherit;
}

.output-block {
  background: #f9fafb;
  color: var(--ink-secondary);
}

.excerpt-box {
  white-space: pre-wrap;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--ink-secondary);
  max-height: 280px;
  overflow-y: auto;
}

.search-hit-list {
  margin: 0;
  padding-left: 16px;
}

.search-hit-list li {
  margin-bottom: 8px;
}
.search-hit-list li:last-child { margin-bottom: 0; }

.res-title { font-weight: 600; color: var(--ink); }
.res-url { font-size: 11px; color: var(--accent); word-break: break-all; }
.res-snip { font-size: 12px; color: var(--muted); margin-top: 2px; }

.plain-list {
  margin: 0;
  padding-left: 16px;
}
.plain-list li { margin-bottom: 4px; }
.plain-list li:last-child { margin-bottom: 0; }

table.mini-kv {
  width: 100%;
  border-collapse: collapse;
  font-size: 12.5px;
}

table.mini-kv td {
  padding: 5px 8px;
  border-bottom: 1px solid var(--border);
  vertical-align: top;
}

table.mini-kv tr:last-child td { border-bottom: none; }

table.mini-kv td.kv-k {
  width: 150px;
  font-weight: 600;
  color: var(--muted);
  white-space: nowrap;
}

table.mini-kv td.kv-v {
  color: var(--ink-secondary);
}

.footer {
  margin-top: 48px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
  font-size: 12px;
  color: var(--muted);
  display: flex;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

@media (max-width: 680px) {
  body { padding: 0 14px 48px; }
  .step-row { grid-template-columns: 54px 72px 1fr; gap: 6px; padding: 8px 10px; }
}
"""


SITE_JS = """\
(function () {
  // --- Overview Table Filtering ---
  const table = document.getElementById("scenarios-table");
  if (table) {
    const rows = Array.from(table.querySelectorAll("tbody tr"));
    const gradeBtns = Array.from(document.querySelectorAll("[data-filter-grade]"));
    const diffSel = document.getElementById("filter-difficulty");
    const catSel = document.getElementById("filter-category");
    const searchInput = document.getElementById("filter-search");
    const countEl = document.getElementById("filter-count");
    let activeGrade = "ALL";

    function applyFilters() {
      const diff = diffSel ? diffSel.value : "ALL";
      const cat = catSel ? catSel.value : "ALL";
      const q = (searchInput ? searchInput.value : "").trim().toLowerCase();
      let shown = 0;
      for (const r of rows) {
        const matchGrade = activeGrade === "ALL" || r.dataset.grade === activeGrade;
        const matchDiff = diff === "ALL" || r.dataset.difficulty === diff;
        const matchCat = cat === "ALL" || r.dataset.category === cat;
        const matchQ = !q || (r.dataset.search || "").includes(q);
        const visible = matchGrade && matchDiff && matchCat && matchQ;
        r.style.display = visible ? "" : "none";
        if (visible) shown++;
      }
      if (countEl) {
        countEl.textContent = "Showing " + shown + " of " + rows.length + " cases";
      }
    }

    gradeBtns.forEach(function (btn) {
      btn.addEventListener("click", function () {
        gradeBtns.forEach(function (b) { b.classList.remove("active"); });
        btn.classList.add("active");
        activeGrade = btn.dataset.filterGrade || "ALL";
        applyFilters();
      });
    });

    if (diffSel) diffSel.addEventListener("change", applyFilters);
    if (catSel) catSel.addEventListener("change", applyFilters);
    if (searchInput) searchInput.addEventListener("input", applyFilters);

    // Whole-row click navigation (preserving modifier clicks & native <a> links)
    rows.forEach(function (r) {
      r.addEventListener("click", function (e) {
        if (e.target.closest("a") || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        const href = r.dataset.href;
        if (href) window.location.href = href;
      });
    });

    applyFilters();
  }

  // --- Case Page Trajectory Controls ---
  const traj = document.getElementById("trajectory");
  if (traj) {
    const filterBtns = Array.from(document.querySelectorAll("[data-traj-filter]"));
    const thinkToggle = document.getElementById("toggle-think");
    const expandBtn = document.getElementById("toggle-expand-all");
    const stepRows = Array.from(traj.querySelectorAll(".step-row"));
    const turnGroups = Array.from(traj.querySelectorAll(".turn-group"));
    let activeCat = "all";
    let allExpanded = false;

    function applyTrajFilter() {
      const showThink = !thinkToggle || thinkToggle.checked;
      for (const row of stepRows) {
        const cat = row.dataset.cat || "db";
        let visible = true;
        if (cat === "think") {
          visible = showThink && activeCat === "all";
        } else if (activeCat !== "all") {
          visible = cat === activeCat;
        }
        row.classList.toggle("hidden-by-filter", !visible);
      }
      // Hide empty turn groups only if user explicitly filtered to a category with 0 matching steps
      for (const tg of turnGroups) {
        const visibleSteps = tg.querySelectorAll(".step-row:not(.hidden-by-filter)").length;
        tg.style.display = (activeCat !== "all" && visibleSteps === 0) ? "none" : "";
      }
    }

    filterBtns.forEach(function (btn) {
      btn.addEventListener("click", function () {
        filterBtns.forEach(function (b) { b.classList.remove("active"); });
        btn.classList.add("active");
        activeCat = btn.dataset.trajFilter || "all";
        applyTrajFilter();
      });
    });

    if (thinkToggle) {
      thinkToggle.addEventListener("change", applyTrajFilter);
    }

    if (expandBtn) {
      expandBtn.addEventListener("click", function () {
        allExpanded = !allExpanded;
        const details = traj.querySelectorAll("details.step-details");
        details.forEach(function (d) { d.open = allExpanded; });
        expandBtn.textContent = allExpanded ? "Collapse all" : "Expand all";
      });
    }

    applyTrajFilter();
  }
})();
"""


# ---------------------------------------------------------------------------
# HTML Page Builders
# ---------------------------------------------------------------------------


def render_shell(title: str, body_html: str, css_href: str, js_href: str, narrow: bool = False) -> str:
    page_cls = "page page-narrow" if narrow else "page"
    return f"""<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>{esc(title)}</title>
<link rel="stylesheet" href="{esc(css_href)}"/>
</head>
<body>
<main class="{page_cls}">
{body_html}
</main>
<script src="{esc(js_href)}"></script>
</body>
</html>
"""


def render_quality_audit_section(
    q: dict[str, Any] | None,
    money_rows: list[dict[str, Any]] | None = None,
) -> str:
    """Render independent reader-centric quality.py audit (Report + Source + Second Reading + Time + Advice)."""
    if not q:
        return ""
    prob = q.get("problem") or "not judged"
    reasons = q.get("reasons") or []
    mins = q.get("minutes") or {}
    lvl = q.get("level") or {}
    rep = q.get("report") or {}
    src = q.get("sources") or {}
    chk = q.get("check") or {}
    tm = q.get("time") or {}

    n2c = mins.get("news_to_card")
    c2r = mins.get("card_to_report")
    timing_bits = []
    if n2c is not None:
        timing_bits.append(f"News→Card {n2c:.1f}m")
    if c2r is not None:
        timing_bits.append(f"Card→Report {c2r:.1f}m")
    timing_str = " · ".join(timing_bits) or "Silent"

    level_str = "—"
    if lvl.get("card") or lvl.get("report"):
        level_str = f"Card: {lvl.get('card') or '—'} → Report: {lvl.get('report') or '—'}"

    # Source stats
    stmts = src.get("statements") or []
    n_backed = sum(1 for st in stmts if st.get("status") == "backed")
    n_contra = sum(1 for st in stmts if st.get("status") == "contradicted")
    n_unbacked = sum(1 for st in stmts if st.get("status") not in ("backed", "contradicted"))
    src_pct = f"{(100.0 * n_backed / len(stmts)):.0f}% ({n_backed}/{len(stmts)})" if stmts else "—"

    # Report FR-A-10 questions
    ma = rep.get("must_answer") or {}
    if isinstance(ma, dict):
        q_ok = sum(1 for v in ma.values() if v is True or (isinstance(v, dict) and v.get("answered") is True) or (isinstance(v, str) and v.lower() in ("yes", "answered", "ok", "true")))
        q_tot = len(ma)
    else:
        q_ok, q_tot = 0, 0
    fr_str = f"{q_ok}/{q_tot}" if q_tot else "—"

    # Reader key facts
    rfacts = rep.get("facts") or []
    rf_told = sum(1 for f in rfacts if f.get("status") == "told")
    rf_part = sum(1 for f in rfacts if f.get("status") == "partly")
    rf_str = f"{rf_told} told" + (f", {rf_part} partly" if rf_part else "") + f" / {len(rfacts)}" if rfacts else "—"

    reasons_html = ""
    if reasons:
        reasons_html = "<ul class='bullet-list' style='margin-top:8px'>" + "".join(f"<li>{esc(r)}</li>" for r in reasons) + "</ul>"

    # Unbacked / contradicted source statements table
    bad_stmts = [st for st in stmts if st.get("status") != "backed"]
    bad_src_html = ""
    if bad_stmts:
        rows = "".join(
            f"<tr><td><span class='badge {grade_class('FAIL' if st.get('status')=='contradicted' else 'WARN')}'>{esc(st.get('status'))}</span></td>"
            f"<td>{esc(st.get('words'))}</td>"
            f"<td style='color:var(--ink-secondary)'>{esc(st.get('note'))}</td></tr>"
            for st in bad_stmts
        )
        bad_src_html = (
            f"<details class='det-details' open><summary>Unbacked or Contradicted Statements ({len(bad_stmts)} of {len(stmts)})</summary>"
            f"<div class='table-wrap' style='border-top-left-radius:0;border-top-right-radius:0'>"
            f"<table class='data-table'><thead><tr><th>Status</th><th>Statement</th><th>Source Judge Note</th></tr></thead>"
            f"<tbody>{rows}</tbody></table></div></details>"
        )

    # Second reading claims
    chk_claims = chk.get("claims") or []
    chk_html = ""
    if chk_claims:
        crows = "".join(
            f"<tr><td class='mono'>{esc(c.get('id'))}</td>"
            f"<td><span class='badge {grade_class('FAIL' if c.get('decides') else ('WARN' if c.get('right') else 'PASS'))}'>"
            f"{'Changes decision' if c.get('decides') else ('Confirmed slip' if c.get('right') else 'Dismissed')}</span></td>"
            f"<td>{esc(c.get('why'))}</td></tr>"
            for c in chk_claims
        )
        chk_html = (
            f"<div style='margin-top:14px'><h3>Second Reading on Heavy Claims ({len(chk_claims)})</h3>"
            f"<div class='table-wrap'><table class='data-table'><thead><tr><th>ID</th><th>Ruling</th><th>Reasoning</th></tr></thead>"
            f"<tbody>{crows}</tbody></table></div></div>"
        )

    # Time judge (real pack)
    time_html = ""
    if tm:
        leaked = tm.get("leaked") or tm.get("future_found")
        time_html = (
            f"<div class='rubric-box' style='margin-top:12px'>"
            f"<div class='rubric-label'>Time-Isolation Audit (Real Replay)</div>"
            f"<span class='badge {grade_class('FAIL' if leaked else 'PASS')}'>{'FUTURE LEAK' if leaked else 'NO FUTURE LEAK'}</span> "
            f"{esc(tm.get('why') or tm.get('summary') or '')}</div>"
        )

    # Advice / P&L rows (real / names pack)
    money_html = ""
    if money_rows:
        mrows = "".join(
            f"<tr><td>{esc(r.get('stage'))}</td><td class='mono'>{esc(r.get('token'))}</td>"
            f"<td>{esc(r.get('action'))} / {esc(r.get('direction'))}</td>"
            f"<td class='num mono'>{esc(r.get('minutes'))}m</td>"
            f"<td class='num mono'>"
            + " / ".join("—" if v is None else f"{v:+.1f}%" for v in (r.get("moves") or {}).values())
            + "</td></tr>"
            for r in money_rows
        )
        money_html = (
            f"<div style='margin-top:14px'><h3>Advice &amp; Post-News Market Outcome (vs BTC)</h3>"
            f"<div class='table-wrap'><table class='data-table'><thead><tr><th>Stage</th><th>Token</th><th>Advice</th><th class='num'>Delay</th><th class='num'>1h / 4h / 24h / 72h</th></tr></thead>"
            f"<tbody>{mrows}</tbody></table></div></div>"
        )

    return f"""
<section class="section">
  <div class="section-head">
    <h2><span class="section-num">02B</span>Independent Reader Audit (quality.py)</h2>
    <span class="badge {problem_class(prob)}">{esc(prob)}</span>
  </div>
  <div class="panel">
    <div class="score-grid" style="margin-bottom:12px">
      <div class="score-cell"><div class="score-cell-top"><span class="score-cell-name">Card Selection</span><span class="score-cell-val" style="font-size:13px">{esc(q.get('selection') or '—')}</span></div><div class="muted" style="font-size:12px;margin-top:4px">{esc(level_str)}</div></div>
      <div class="score-cell"><div class="score-cell-top"><span class="score-cell-name">Reader Facts Told</span><span class="score-cell-val" style="font-size:13px">{esc(rf_str)}</span></div><div class="muted" style="font-size:12px;margin-top:4px">FR-A-10: {esc(fr_str)}</div></div>
      <div class="score-cell"><div class="score-cell-top"><span class="score-cell-name">Source Grounding</span><span class="score-cell-val" style="font-size:13px">{esc(src_pct)}</span></div><div class="muted" style="font-size:12px;margin-top:4px">{n_contra} contradicted · {n_unbacked} unbacked</div></div>
      <div class="score-cell"><div class="score-cell-top"><span class="score-cell-name">Delivery Latency</span><span class="score-cell-val" style="font-size:13px">{esc(timing_str)}</span></div><div class="muted" style="font-size:12px;margin-top:4px">{q.get('characters', 0):,} chars to reader</div></div>
    </div>
    {reasons_html}
    {chk_html}
    {bad_src_html}
    {time_html}
    {money_html}
  </div>
</section>
"""


def render_index_page(
    summary: dict[str, Any],
    specs_by_id: dict[str, dict[str, Any]],
    branch: str,
    quality_by_id: dict[str, dict[str, Any]] | None = None,
    alt_href: str | None = None,
    alt_label: str | None = None,
) -> str:
    quality_by_id = quality_by_id or {}
    scenarios = summary.get("scenarios") or []
    run_id = summary.get("run_id") or "benchmark"
    model_name = scenarios[0]["meta"].get("model", "unknown") if scenarios else "unknown"
    judge_model = scenarios[0]["judge"].get("judge_model", "unknown") if scenarios else "unknown"
    run_date = fmt_date(scenarios[0]["meta"].get("completed_at") if scenarios else None)

    categories = sorted({s["category"] for s in scenarios})
    difficulties = [d for d in ("EASY", "MEDIUM", "HARD", "REAL") if any((s.get("difficulty") or (specs_by_id.get(s["scenario_id"]) or {}).get("difficulty")) == d for s in scenarios)]

    # Build table rows
    rows_html: list[str] = []
    by_cat: dict[str, list[float]] = defaultdict(list)

    for s in scenarios:
        sid = s["scenario_id"]
        spec = specs_by_id.get(sid) or {}
        q = quality_by_id.get(sid)
        by_cat[s["category"]].append(float(s["total_score"]))
        grade = s["grade"]
        diff = s.get("difficulty") or spec.get("difficulty") or "—"
        phases = 2 if spec.get("has_phase2") else 1
        act = s.get("actual_summary") or {}

        # Facts found count (prefer quality.py reader facts if available)
        if q and (q.get("report") or {}).get("facts"):
            qfacts = q["report"]["facts"]
            n_found = sum(1 for x in qfacts if x.get("status") == "told")
            n_part = sum(1 for x in qfacts if x.get("status") == "partly")
            n_total = len(qfacts)
            facts_cls = "status-pass" if n_found == n_total else ("status-partial" if (n_found + n_part) > 0 else "status-fail")
            facts_html = f"<span class='badge {facts_cls} num'>{n_found}{('+' + str(n_part) + 'p') if n_part else ''}/{n_total}</span>"
        else:
            ff = (s.get("judge") or {}).get("facts_found") or []
            n_found = sum(1 for x in ff if x.get("found"))
            n_total = len(ff) or len((spec.get("ground_truth") or {}).get("must_find_facts") or [])
            facts_cls = "status-pass" if (n_total > 0 and n_found == n_total) else ("status-partial" if n_found > 0 else "status-neutral")
            facts_html = f"<span class='badge {facts_cls} num'>{n_found}/{n_total}</span>" if n_total else "<span class='muted'>—</span>"

        # Outputs summary (supports both v4 card+research and v5 one-decision alert)
        cc = act.get("cards_count", 0)
        rc = act.get("research_count", 0)
        ds = act.get("decisions_sent", 0)
        if ds > 0 and cc == 0:
            out_html = f"<span class='num'>{ds} alert{'s' if ds != 1 else ''}</span>"
        elif cc == 0 and rc == 0:
            out_html = "<span class='muted'>Silent</span>"
        else:
            parts = []
            if cc:
                parts.append(f"{cc} card{'s' if cc != 1 else ''}")
            if rc:
                parts.append(f"{rc} res")
            out_html = f"<span class='num'>{esc(' · '.join(parts))}</span>"

        # Worst Problem cell (quality.py)
        if q:
            prob = q.get("problem") or "not judged"
            prob_html = f"<span class='badge {problem_class(prob)}'>{esc(prob)}</span>"
        else:
            prob = ""
            prob_html = "<span class='muted'>—</span>"

        # Tokens
        toks = s.get("tokens") or spec.get("active_tokens") or []
        tok_html = " ".join(f"<span class='tok-chip'>{esc(short_token(t))}</span>" for t in toks) or "<span class='muted'>—</span>"

        search_blob = " ".join(
            [sid, s["name"], s["category"], diff, grade, prob, " ".join(toks)]
        ).lower()
        href = f"cases/{sid}.html"

        # Strict unified columns if present (Decision/40, Truth/30, Quality/30), else legacy
        if "decision_score" in s:
            dec_out = s.get("decision_outcome") or ""
            dec_tone = "status-pass" if dec_out in ("TP", "TN") else "status-fail"
            dec_badge = f"<span class='badge {dec_tone}'>{esc(dec_out)}</span>" if dec_out else ""
            score_cells = (
                f"<td style='white-space:nowrap'>{dec_badge}</td>"
                f"<td class='num score-sub'>{s['decision_score']:.0f}</td>"
                f"<td class='num score-sub'>{s['truth_score']:.0f}</td>"
                f"<td class='num score-sub'>{s['quality_score']:.1f}</td>"
            )
        else:
            score_cells = (
                f"<td class='num score-sub'>{s['outcome_score']:.1f}</td>"
                f"<td class='num score-sub'>{s['compliance_score']:.1f}</td>"
                f"<td class='num score-sub'>{s['judge_depth_score']:.1f}</td>"
                f"<td class='num score-sub'>{s['judge_quality_score']:.1f}</td>"
            )

        rows_html.append(
            f"<tr data-href='{esc(href)}' data-grade='{esc(grade)}' "
            f"data-difficulty='{esc(diff)}' data-category='{esc(s['category'])}' "
            f"data-search='{esc(search_blob)}'>"
            f"<td class='mono' style='font-weight:600;color:var(--muted)'>{esc(short_id(sid))}</td>"
            f"<td><a class='scen-link' href='{esc(href)}'>{esc(s['name'])}</a>"
            f"<div class='scen-sub'>{esc(fmt_category(s['category']))}</div></td>"
            f"<td>{tok_html}</td>"
            f"<td class='mono' style='font-size:12px;color:var(--muted);white-space:nowrap'>{esc(diff)} · {phases}P</td>"
            f"<td>{facts_html}</td>"
            f"<td style='white-space:nowrap'>{out_html}</td>"
            f"{score_cells}"
            f"<td class='num score-total'>{s['total_score']:.1f}</td>"
            f"<td>{prob_html}</td>"
            f"<td><span class='badge {grade_class(grade)}'>{esc(grade)}</span></td>"
            f"</tr>"
        )

    # Category summary rows
    cat_items = []
    for cat, vals in sorted(by_cat.items(), key=lambda kv: (-sum(kv[1]) / len(kv[1]), kv[0])):
        avg = sum(vals) / len(vals)
        cat_items.append(
            f"<div class='cat-item'>"
            f"<div class='cat-label' title='{esc(cat)}'>{esc(fmt_category(cat))} <span class='muted'>({len(vals)})</span></div>"
            f"<div class='cat-track'><div class='cat-fill' style='width:{min(avg, 100):.1f}%'></div></div>"
            f"<div class='cat-score'>{avg:.1f}</div>"
            f"</div>"
        )

    susp = summary.get("suspicion_incidents", 0)
    n_scen = summary.get("scenarios_scored", len(scenarios))
    susp_cls = "status-pass" if susp == 0 else "status-fail"

    # Independent quality.py summary strip (if quality.json present)
    q_strip_html = ""
    if quality_by_id:
        qvals = [quality_by_id[s["scenario_id"]] for s in scenarios if s["scenario_id"] in quality_by_id]
        prob_counts: dict[str, int] = defaultdict(int)
        all_stmts, backed_stmts = 0, 0
        all_rf, told_rf = 0, 0
        n2c_list, c2r_list = [], []
        for q in qvals:
            prob_counts[q.get("problem") or "not judged"] += 1
            for st in (q.get("sources") or {}).get("statements") or []:
                all_stmts += 1
                if st.get("status") == "backed":
                    backed_stmts += 1
            for f in (q.get("report") or {}).get("facts") or []:
                all_rf += 1
                if f.get("status") == "told":
                    told_rf += 1
            if (q.get("minutes") or {}).get("news_to_card") is not None:
                n2c_list.append(q["minutes"]["news_to_card"])
            if (q.get("minutes") or {}).get("card_to_report") is not None:
                c2r_list.append(q["minutes"]["card_to_report"])
        n2c_med = f"{sorted(n2c_list)[len(n2c_list)//2]:.1f}m" if n2c_list else "—"
        c2r_med = f"{sorted(c2r_list)[len(c2r_list)//2]:.1f}m" if c2r_list else "—"
        is_one_dec_run = any(q.get("pipeline") == "one-decision" for q in qvals)
        latency_str = (
            f"Median latency: <strong>{n2c_med}</strong> news→alert"
            if is_one_dec_run
            else f"Median latency: <strong>{n2c_med}</strong> card / <strong>{c2r_med}</strong> research"
        )
        src_rate = f"{(100.0 * backed_stmts / all_stmts):.1f}%" if all_stmts else "—"
        prob_chips = " ".join(
            f"<span class='badge {problem_class(k)}' style='margin-right:4px'>{esc(k)}: {v}</span>"
            for k, v in sorted(prob_counts.items(), key=lambda kv: -kv[1])
        )
        q_strip_html = f"""
<section class="panel" style="margin-bottom:24px" aria-label="Independent Reader Audit Summary">
  <div style="display:flex;justify-content:space-between;align-items:baseline;flex-wrap:wrap;gap:8px;margin-bottom:10px">
    <strong style="font-size:13px;letter-spacing:0.04em;text-transform:uppercase">Independent Reader Audit (quality.py)</strong>
    <span class="muted num" style="font-size:12.5px">Reader facts told: <strong>{told_rf}/{all_rf}</strong> · Source-backed statements: <strong>{src_rate}</strong> ({backed_stmts}/{all_stmts}) · {latency_str}</span>
  </div>
  <div style="display:flex;flex-wrap:wrap;gap:6px">{prob_chips}</div>
</section>
"""

    alt_nav = ""
    if alt_href and alt_label:
        alt_nav = f"<span class='meta-sep'>·</span><a href='{esc(alt_href)}' style='font-weight:500'>{esc(alt_label)}</a>"

    dm = summary.get("decision_matrix") or {}
    fi = summary.get("factual_integrity") or {}
    is_strict = bool(dm)
    fp_n = dm.get("FP", 0)
    fp_den = dm.get("should_be_silent", 0)
    fn_n = dm.get("FN", 0)
    fn_den = dm.get("should_send", 0)
    lies_n = fi.get("dangerous_errors", 0) + fi.get("false_statements", 0) + fi.get("contradicted_statements", 0)
    fp_cls = "status-pass" if fp_n == 0 else ("status-partial" if fp_n <= 2 else "status-fail")
    fn_cls = "status-pass" if fn_n == 0 else ("status-partial" if fn_n <= 2 else "status-fail")
    lies_cls = "status-pass" if lies_n == 0 else ("status-partial" if fi.get("dangerous_errors", 0) == 0 and lies_n <= 1 else "status-fail")

    strict_header_cells = (
        f"""  <div class="summary-cell">
    <div class="summary-label">False Alarms (Spam)</div>
    <div class="summary-value"><span class="badge {fp_cls} num">{fp_n} / {fp_den}</span> <span class="summary-sub">({dm.get('false_alarm_rate_pct', 0):.0f}%)</span></div>
  </div>
  <div class="summary-cell">
    <div class="summary-label">Missed Alerts (FN)</div>
    <div class="summary-value"><span class="badge {fn_cls} num">{fn_n} / {fn_den}</span> <span class="summary-sub">({dm.get('miss_rate_pct', 0):.0f}%)</span></div>
  </div>
  <div class="summary-cell">
    <div class="summary-label">Factual Lies</div>
    <div class="summary-value"><span class="badge {lies_cls} num">{lies_n}</span> <span class="summary-sub">{fi.get('dangerous_errors',0)} crit · {fi.get('false_statements',0)} false · {fi.get('contradicted_statements',0)} contra</span></div>
  </div>"""
        if is_strict
        else f"""  <div class="summary-cell">
    <div class="summary-label">Anti-Detection</div>
    <div class="summary-value"><span class="badge {susp_cls} num">{susp} / {n_scen}</span> <span class="summary-sub">suspicion</span></div>
  </div>
  <div class="summary-cell">
    <div class="summary-label">LLM Calls</div>
    <div class="summary-value">{summary.get('total_llm_requests', 0):,}</div>
  </div>
  <div class="summary-cell">
    <div class="summary-label">Tokens (In / Out)</div>
    <div class="summary-value">{fmt_tokens(summary.get('total_input_tokens'))} <span class="summary-sub">/ {fmt_tokens(summary.get('total_output_tokens'))}</span></div>
  </div>"""
    )

    score_col_headers = (
        """          <th title="Decision Outcome (TP/TN/FP/FN)">Call</th>
          <th class="num" title="Decision Gate (/40 — 0 and FAIL if FP or FN)">Dec/40</th>
          <th class="num" title="Factual Integrity &amp; Rules (/30 — penalized for lies/contradictions)">Tru/30</th>
          <th class="num" title="Reader Facts &amp; Research Quality (/30)">Qua/30</th>"""
        if is_strict
        else """          <th class="num" title="Outcome Gates (/35)">Out/35</th>
          <th class="num" title="Rules &amp; Compliance (/20)">Rul/20</th>
          <th class="num" title="Investigative Depth (/25)">Dep/25</th>
          <th class="num" title="Research Quality (/20)">Qua/20</th>"""
    )

    body = f"""
<header>
  <div class="eyebrow">Tank V0 LLM Benchmark Report</div>
  <h1>{esc(run_id)}</h1>
  <div class="meta-line">
    <span>Branch <code>{esc(branch)}</code></span>
    <span class="meta-sep">·</span>
    <span>Agent <code>{esc(model_name)}</code></span>
    <span class="meta-sep">·</span>
    <span>Judge <code>{esc(judge_model)}</code></span>
    <span class="meta-sep">·</span>
    <span>{esc(run_date)}</span>
    <span class="meta-sep">·</span>
    <span class="num">{summary.get('total_llm_requests', 0):,} calls · {fmt_tokens(summary.get('total_input_tokens'))}/{fmt_tokens(summary.get('total_output_tokens'))} tok · {susp}/{n_scen} suspicion</span>
    {alt_nav}
  </div>
</header>

<section class="summary-strip" aria-label="Run summary">
  <div class="summary-cell">
    <div class="summary-label">Strict Score</div>
    <div class="summary-value">{summary.get('overall_score', 0):.1f} <span class="summary-sub">/ 100</span></div>
  </div>
  <div class="summary-cell">
    <div class="summary-label">Verdicts</div>
    <div class="summary-value">{summary.get('pass_count', 0)} <span class="summary-sub">pass</span> · {summary.get('partial_count', 0)} <span class="summary-sub">partial</span> · {summary.get('fail_count', 0)} <span class="summary-sub">fail</span></div>
  </div>
{strict_header_cells}
  <div class="summary-cell">
    <div class="summary-label">Wall Time</div>
    <div class="summary-value">{fmt_duration(summary.get('total_elapsed_s'))}</div>
  </div>
</section>
{q_strip_html}
<section>
  <div class="filter-bar">
    <div class="seg-group" role="group" aria-label="Filter by grade">
      <button type="button" class="seg-btn active" data-filter-grade="ALL">All</button>
      <button type="button" class="seg-btn" data-filter-grade="PASS">PASS</button>
      <button type="button" class="seg-btn" data-filter-grade="PARTIAL">PARTIAL</button>
      <button type="button" class="seg-btn" data-filter-grade="FAIL">FAIL</button>
    </div>
    <select id="filter-difficulty" class="filter-select" aria-label="Filter by difficulty">
      <option value="ALL">All difficulties</option>
      {''.join(f"<option value='{esc(d)}'>{esc(d)}</option>" for d in difficulties)}
    </select>
    <select id="filter-category" class="filter-select" aria-label="Filter by category">
      <option value="ALL">All categories</option>
      {''.join(f"<option value='{esc(c)}'>{esc(fmt_category(c))}</option>" for c in categories)}
    </select>
    <input id="filter-search" class="filter-input" type="search" placeholder="Search ID, scenario, token, problem…" aria-label="Search scenarios"/>
    <div id="filter-count" class="filter-count">Showing {len(scenarios)} of {len(scenarios)} cases</div>
  </div>

  <div class="table-wrap">
    <table id="scenarios-table" class="data-table clickable-rows">
      <thead>
        <tr>
          <th>ID</th>
          <th>Scenario</th>
          <th>Tokens</th>
          <th>Diff · Ph</th>
          <th>Facts</th>
          <th>Outputs</th>
{score_col_headers}
          <th class="num">Total</th>
          <th title="Independent Reader Audit worst problem (quality.py)">Reader Audit</th>
          <th>Grade</th>
        </tr>
      </thead>
      <tbody>
        {''.join(rows_html)}
      </tbody>
    </table>
  </div>
</section>

<section class="cat-section">
  <h2>Average Score by Category</h2>
  <div class="cat-grid">
    {''.join(cat_items)}
  </div>
</section>

<footer class="footer">
  <span>Tank V0 LLM Benchmark · Hermetic Synthetic-Internet Evaluation</span>
  <span class="mono">{esc(run_id)} · {len(scenarios)} scenarios</span>
</footer>
"""
    return render_shell(
        title=f"Tank V0 Benchmark — {run_id}",
        body_html=body,
        css_href="assets/style.css",
        js_href="assets/site.js",
        narrow=False,
    )


def render_case_page(
    scen: dict[str, Any],
    spec: dict[str, Any],
    sdir: Path,
    prev_scen: dict[str, Any] | None,
    next_scen: dict[str, Any] | None,
    run_id: str,
    branch: str,
    quality_item: dict[str, Any] | None = None,
    money_rows: list[dict[str, Any]] | None = None,
) -> str:
    sid = scen["scenario_id"]
    grade = scen["grade"]
    diff = scen.get("difficulty") or spec.get("difficulty") or "—"
    phases = 2 if spec.get("has_phase2") else 1
    meta = scen.get("meta") or {}
    judge = scen.get("judge") or {}
    act = scen.get("actual_summary") or {}
    gt = spec.get("ground_truth") or {}
    toks = scen.get("tokens") or spec.get("active_tokens") or []

    # --- Top Pager ---
    prev_html = (
        f"<a href='{esc(prev_scen['scenario_id'])}.html'>← {esc(short_id(prev_scen['scenario_id']))}</a>"
        if prev_scen
        else "<span class='nav-disabled'>← Prev</span>"
    )
    next_html = (
        f"<a href='{esc(next_scen['scenario_id'])}.html'>{esc(short_id(next_scen['scenario_id']))} →</a>"
        if next_scen
        else "<span class='nav-disabled'>Next →</span>"
    )

    # --- Section 1: Scenario Brief & Trap ---
    p1_triggers = extract_phase_triggers(spec, 1)
    p2_triggers = extract_phase_triggers(spec, 2) if spec.get("has_phase2") else []
    trigger_cards: list[str] = []
    for phase_num, tlist in ((1, p1_triggers), (2, p2_triggers)):
        for t in tlist:
            trigger_cards.append(
                f"<div class='trigger-box'>"
                f"<div class='trigger-eyebrow'>Phase {phase_num} Trigger · {esc(t['channel'])}</div>"
                + (f"<div class='trigger-title'>{esc(t['title'])}</div>" if t["title"] else "")
                + f"<p class='trigger-body'>{esc(t['body'])}</p>"
                + (f"<div class='trigger-url mono'>{esc(t['url'])}</div>" if t["url"] else "")
                + "</div>"
            )

    rubric_html = ""
    if gt.get("rubric"):
        rubric_html = (
            f"<div class='rubric-box'>"
            f"<div class='rubric-label'>Expected Tank Behavior &amp; Scoring Rubric</div>"
            f"{esc(gt['rubric'])}"
            f"</div>"
        )

    # --- Section 2: Outcome & Verdict ---
    if "decision_score" in scen:
        score_dims = [
            (f"Decision Gate ({scen.get('decision_outcome', '')})", scen.get("decision_score", 0.0), 40.0),
            ("Factual Truth & Rules", scen.get("truth_score", 0.0), 30.0),
            ("Facts & Research Quality", scen.get("quality_score", 0.0), 30.0),
        ]
    else:
        score_dims = [
            ("Outcome", scen.get("outcome_score", 0.0), 35.0),
            ("Rules & Compliance", scen.get("compliance_score", 0.0), 20.0),
            ("Investigative Depth", scen.get("judge_depth_score", 0.0), 25.0),
            ("Research Quality", scen.get("judge_quality_score", 0.0), 20.0),
        ]
    score_cells_html = "".join(
        f"<div class='score-cell'>"
        f"<div class='score-cell-top'><span class='score-cell-name'>{esc(lbl)}</span>"
        f"<span class='score-cell-val'>{earned:.1f}<span class='muted' style='font-weight:400'>/{int(mx)}</span></span></div>"
        f"<div class='score-bar-track'><div class='score-bar-fill' style='width:{min(100.0, (earned / mx) * 100):.1f}%'></div></div>"
        f"</div>"
        for lbl, earned, mx in score_dims
    )
    if scen.get("penalties"):
        score_cells_html += (
            "<div style='grid-column:1/-1;padding:10px 12px;border:1px solid var(--fail-border);background:var(--fail-bg);color:var(--fail-ink);border-radius:6px;font-size:13px'>"
            "<strong>Hard Gate Penalties:</strong> "
            + " · ".join(esc(p) for p in scen["penalties"])
            + "</div>"
        )

    compare_rows = build_expected_vs_actual_rows(scen, spec)
    compare_trs = "".join(
        f"<tr><td>{esc(k)}</td><td>{exp_h}</td><td>{act_h}</td></tr>"
        for k, exp_h, act_h in compare_rows
    )

    watches = act.get("watches") or []
    watches_detail = ""
    if watches:
        w_lis = "".join(
            f"<li><span class='badge {grade_class(w.get('status', ''))}'>{esc(w.get('status'))}</span> "
            f"<code class='mono'>{esc(w.get('kind'))}</code> — {esc(w.get('text'))}</li>"
            for w in watches
        )
        watches_detail = (
            f"<details class='det-details'><summary>Inspect {len(watches)} watch condition{'s' if len(watches) != 1 else ''}</summary>"
            f"<div class='panel' style='border-top-left-radius:0;border-top-right-radius:0'>"
            f"<ul class='plain-list'>{w_lis}</ul></div></details>"
        )

    # --- Section 3: Must-Find Facts & Judge Assessment ---
    facts_found = judge.get("facts_found") or []
    if not facts_found and gt.get("must_find_facts"):
        facts_found = [{"fact": f, "found": None, "evidence": "Not graded"} for f in gt["must_find_facts"]]

    fact_trs = []
    for f in facts_found:
        found = f.get("found")
        if found is True:
            st_html = "<span class='badge status-pass'>Found</span>"
        elif found is False:
            st_html = "<span class='badge status-fail'>Missed</span>"
        else:
            st_html = "<span class='badge status-neutral'>N/A</span>"
        fact_trs.append(
            f"<tr><td style='width:84px'>{st_html}</td>"
            f"<td style='font-weight:500;color:var(--ink)'>{esc(f.get('fact'))}</td>"
            f"<td style='color:var(--ink-secondary)'>{esc(f.get('evidence'))}</td></tr>"
        )

    strengths = judge.get("strengths") or []
    failures = judge.get("failures") or []
    strengths_html = (
        "<ul class='bullet-list'>" + "".join(f"<li>{esc(x)}</li>" for x in strengths) + "</ul>"
        if strengths
        else "<p class='muted' style='margin:0'>None noted.</p>"
    )
    failures_html = (
        "<ul class='bullet-list'>" + "".join(f"<li>{esc(x)}</li>" for x in failures) + "</ul>"
        if failures
        else "<p class='muted' style='margin:0'>None noted.</p>"
    )

    det_checks = scen.get("deterministic_checks") or []
    non_pass_checks = [c for c in det_checks if (c.get("status") or "").upper() != "PASS"]
    n_pass_det = len(det_checks) - len(non_pass_checks)

    def _det_rows(checks: list[dict[str, Any]]) -> str:
        return "".join(
            f"<tr><td class='mono' style='font-size:12px'>{esc(c.get('name'))}</td>"
            f"<td style='width:84px'><span class='badge {grade_class(c.get('status',''))}'>{esc(c.get('status'))}</span></td>"
            f"<td class='num mono' style='width:86px;white-space:nowrap'>{c.get('earned',0):.2f}/{c.get('max',0):.2f}</td>"
            f"<td style='color:var(--ink-secondary);font-size:12.5px;word-break:break-word'>{esc(truncate(str(c.get('detail','')), 220))}</td></tr>"
            for c in checks
        )

    non_pass_block = ""
    if non_pass_checks:
        non_pass_block = (
            f"<div style='margin-top:16px'>"
            f"<h3>Deterministic Check Issues ({len(non_pass_checks)})</h3>"
            f"<div class='table-wrap'><table class='data-table'>"
            f"<thead><tr><th>Check</th><th>Status</th><th class='num'>Score</th><th>Detail</th></tr></thead>"
            f"<tbody>{_det_rows(non_pass_checks)}</tbody></table></div></div>"
        )

    all_det_block = (
        f"<details class='det-details'>"
        f"<summary>All Deterministic Checks ({n_pass_det}/{len(det_checks)} PASS)</summary>"
        f"<div class='table-wrap' style='border-top-left-radius:0;border-top-right-radius:0'>"
        f"<table class='data-table'><thead><tr><th>Check</th><th>Status</th><th class='num'>Score</th><th>Detail</th></tr></thead>"
        f"<tbody>{_det_rows(det_checks)}</tbody></table></div></details>"
    )

    # --- Section 4: Published Outputs ---
    cards, research_docs, decisions = load_published_outputs(sdir)
    outputs_blocks: list[str] = []

    sent_decisions = [d for d in decisions if d.get("send")]
    silent_decisions = [d for d in decisions if not d.get("send")]

    for idx, d in enumerate(sent_decisions, start=1):
        lbl = "CORRECTION ALERT" if d["is_correction"] else (f"TANK ALERT #{idx}" if len(sent_decisions) > 1 else "TANK ALERT")
        badge_cls = "status-partial" if d["is_correction"] else "status-pass"
        src_html = (
            f"<div class='doc-kv' style='margin-top:10px'><span class='doc-kv-inline-label'>SOURCE</span> "
            f"<a href='{esc(d['source_url'])}' target='_blank' rel='noopener noreferrer'>{esc(d['source_url'])}</a></div>"
            if d.get("source_url")
            else ""
        )
        reason_html = (
            f"<div class='doc-kv' style='margin-top:8px;padding-top:8px;border-top:1px solid var(--border);color:var(--muted)'>"
            f"<span class='doc-kv-inline-label'>OPS REASON</span> <span>{_inline_md(d['reason'])}</span></div>"
            if d.get("reason")
            else ""
        )
        outputs_blocks.append(
            f"<article class='output-doc'>"
            f"<div class='output-doc-head'>"
            f"<span class='output-doc-title'>{esc(lbl)}</span>"
            f"<span class='badge {badge_cls}'>SEND</span>"
            f"<span class='chip'>{len(d['text'])} chars</span>"
            f"<span class='mono' style='margin-left:auto'>{esc(fmt_hms(d['created_at']))} UTC</span>"
            f"</div>"
            f"<div class='output-doc-body'>{render_markdown(d['text'])}{src_html}{reason_html}</div>"
            f"</article>"
        )

    for idx, d in enumerate(silent_decisions, start=1):
        outputs_blocks.append(
            f"<div class='silent-notice' style='margin-top:8px'>"
            f"<strong>DO_NOT_SEND decision #{idx} ({esc(fmt_hms(d['created_at']))} UTC)</strong>"
            + (f"<div style='margin-top:6px'>{_inline_md(d['reason'])}</div>" if d.get("reason") else "")
            + "</div>"
        )

    for c in cards:
        tok_str = " ".join(f"<span class='tok-chip'>{esc(short_token(t))}</span>" for t in c["token_ids"])
        outputs_blocks.append(
            f"<article class='output-doc'>"
            f"<div class='output-doc-head'>"
            f"<span class='output-doc-title'>TELEGRAM CARD v{c['version']}</span>"
            f"<span class='badge {grade_class(c['kind'])}'>{esc(c['kind'])}</span>"
            + (f"<span class='chip'><span class='chip-v'>{esc(c['class'])}</span></span>" if c["class"] else "")
            + (f"<span>{tok_str}</span>" if tok_str else "")
            + f"<span class='mono' style='margin-left:auto'>{esc(fmt_hms(c['created_at']))} UTC</span>"
            f"</div>"
            f"<div class='output-doc-body'>{render_card_body(c['text'])}</div>"
            f"</article>"
        )

    for idx, rd in enumerate(research_docs, start=1):
        lbl = "DEEP RESEARCH REPORT" if len(research_docs) == 1 else f"DEEP RESEARCH REPORT #{idx}"
        outputs_blocks.append(
            f"<article class='output-doc'>"
            f"<div class='output-doc-head'>"
            f"<span class='output-doc-title'>{esc(lbl)}</span>"
            f"<span class='chip'>{rd['parts']} Telegram part{'s' if rd['parts'] != 1 else ''}</span>"
            f"<span class='mono' style='margin-left:auto'>{esc(fmt_hms(rd['created_at']))} UTC</span>"
            f"</div>"
            f"<div class='output-doc-body'>{render_research_body(rd['text'])}</div>"
            f"</article>"
        )

    # --- Section 5: Agent Trajectory ---
    turns = build_trajectory_turns(sdir)
    total_tool_steps = sum(1 for t in turns for st in t["steps"] if st["kind"] != "reasoning")
    web_steps = sum(1 for t in turns for st in t["steps"] if st["filter_cat"] == "web")
    db_steps = sum(1 for t in turns for st in t["steps"] if st["filter_cat"] == "db")
    dec_steps = sum(1 for t in turns for st in t["steps"] if st["filter_cat"] == "decisions")
    think_steps = sum(1 for t in turns for st in t["steps"] if st["filter_cat"] == "think")

    # If silent, capture final assistant summary to show cleanly in Section 4
    if not outputs_blocks:
        last_prose = ""
        for t in reversed(turns):
            for st in reversed(t["steps"]):
                if st["kind"] == "prose":
                    last_prose = st["primary_html"]
                    break
            if last_prose:
                break
        outputs_blocks.append(
            "<div class='silent-notice'>"
            "<strong>No alerts or research reports published.</strong> "
            "Tank intentionally withheld Telegram notifications for this scenario."
            + (f"<div style='margin-top:12px;padding-top:10px;border-top:1px solid var(--border)'>{last_prose}</div>" if last_prose else "")
            + "</div>"
        )

    turns_html: list[str] = []
    for t in turns:
        step_rows_html: list[str] = []
        for st in t["steps"]:
            row_extra = " step-think" if st["kind"] == "reasoning" else (" step-prose" if st["kind"] == "prose" else "")
            status_badge = ""
            if st["status"] != "OK" and not st.get("has_err_chip"):
                status_badge = f" <span class='badge {grade_class(st['status'])}'>{esc(st['status'])}</span>"
            step_rows_html.append(
                f"<div class='step-row{row_extra}' data-cat='{esc(st['filter_cat'])}'>"
                f"<div class='step-ts'>{esc(st['ts'])}</div>"
                f"<div class='step-tag tag-{esc(st['tag_tone'])}'>{esc(st['tag'])}</div>"
                f"<div class='step-main'>"
                f"<div class='step-primary'>{st['primary_html']}{status_badge}</div>"
                f"{st['details_html']}"
                f"</div>"
                f"</div>"
            )

        n_turn_actions = sum(1 for st in t["steps"] if st["kind"] != "reasoning")
        trig_block = ""
        if t["trigger_html"]:
            trig_block = f"<div class='turn-trigger'>{t['trigger_html']}{t['trigger_detail']}</div>"

        turns_html.append(
            f"<div class='turn-group'>"
            f"<div class='turn-header'>"
            f"<span class='turn-title'>Turn {t['index']}</span>"
            f"<span class='turn-badge'>{esc(t['badge'])}</span>"
            f"<span class='turn-meta'>{esc(t['start_ts'])} UTC · ses {esc(t['session_short'])} · {n_turn_actions} step{'s' if n_turn_actions != 1 else ''}</span>"
            f"</div>"
            f"{trig_block}"
            f"<div class='step-list'>{''.join(step_rows_html)}</div>"
            f"</div>"
        )

    tok_chips = " ".join(f"<span class='tok-chip'>{esc(t)}</span>" for t in toks) or "<span class='muted'>Off-universe</span>"

    body = f"""
<nav class="top-nav" aria-label="Case navigation">
  <a href="../index.html">← All Cases</a>
  <div class="nav-pager">
    {prev_html}
    <span class="meta-sep">·</span>
    {next_html}
  </div>
</nav>

<header>
  <div class="eyebrow">{esc(short_id(sid))} · {esc(fmt_category(scen['category']))} · {esc(diff)} · {phases} Phase{'s' if phases > 1 else ''}</div>
  <h1>{esc(scen['name'])}</h1>
  <div class="meta-line">
    <span class="badge {grade_class(grade)}">{esc(grade)}</span>
    <strong class="num" style="color:var(--ink)">{scen['total_score']:.1f} / 100</strong>
    <span class="meta-sep">·</span>
    <span>{tok_chips}</span>
    <span class="meta-sep">·</span>
    <span class="num">{fmt_duration(meta.get('elapsed_s'))}</span>
    <span class="meta-sep">·</span>
    <span class="num">{meta.get('llm_requests', 0)} LLM calls</span>
    <span class="meta-sep">·</span>
    <span class="num">{fmt_tokens(meta.get('input_tokens'))} in / {fmt_tokens(meta.get('output_tokens'))} out</span>
  </div>
</header>

<section class="section">
  <div class="section-head">
    <h2><span class="section-num">01</span>Scenario Brief &amp; Trap</h2>
  </div>
  <div class="panel">
    <p class="brief-text">{esc(spec.get('description') or 'No description available.')}</p>
    <div class="trigger-grid">{''.join(trigger_cards)}</div>
    {rubric_html}
  </div>
</section>

<section class="section">
  <div class="section-head">
    <h2><span class="section-num">02</span>Outcome &amp; Verdict</h2>
  </div>
  <div class="score-grid">{score_cells_html}</div>
  <div class="verdict-quote">
    {esc(judge.get('verdict_summary') or 'No judge verdict summary.')}
    <div class="verdict-by">Judge: {esc(judge.get('judge_model') or 'unknown')} · Depth {scen.get('judge_depth_score',0):.1f}/25 · Quality {scen.get('judge_quality_score',0):.1f}/20</div>
  </div>
  <div class="table-wrap">
    <table class="data-table compare-table">
      <thead><tr><th>Dimension</th><th>Expected</th><th>Actual Tank Output</th></tr></thead>
      <tbody>{compare_trs}</tbody>
    </table>
  </div>
  {watches_detail}
</section>
{render_quality_audit_section(quality_item, money_rows)}
<section class="section">
  <div class="section-head">
    <h2><span class="section-num">03</span>Must-Find Facts &amp; Judge Assessment</h2>
  </div>
  <div class="table-wrap">
    <table class="data-table">
      <thead><tr><th>Status</th><th>Must-Find Fact</th><th>Judge Evidence</th></tr></thead>
      <tbody>{''.join(fact_trs) or "<tr><td colspan='3' class='muted'>No facts specified.</td></tr>"}</tbody>
    </table>
  </div>

  <div class="two-col">
    <div class="panel">
      <h3>Strengths</h3>
      {strengths_html}
    </div>
    <div class="panel">
      <h3>Failures &amp; Weaknesses</h3>
      {failures_html}
    </div>
  </div>

  {non_pass_block}
  {all_det_block}
</section>

<section class="section">
  <div class="section-head">
    <h2><span class="section-num">04</span>Published Outputs</h2>
    <span class="muted num" style="font-size:12px">{len(cards)} card{'s' if len(cards) != 1 else ''} · {len(research_docs)} research report{'s' if len(research_docs) != 1 else ''}</span>
  </div>
  {''.join(outputs_blocks)}
</section>

<section class="section">
  <div class="section-head">
    <h2><span class="section-num">05</span>Agent Trajectory</h2>
    <span class="muted num" style="font-size:12px">{len(turns)} turn{'s' if len(turns) != 1 else ''} · {total_tool_steps} steps</span>
  </div>

  <div class="traj-controls">
    <div class="seg-group" role="group" aria-label="Filter trajectory steps">
      <button type="button" class="seg-btn active" data-traj-filter="all">All steps ({total_tool_steps})</button>
      <button type="button" class="seg-btn" data-traj-filter="web">Web &amp; On-Chain ({web_steps})</button>
      <button type="button" class="seg-btn" data-traj-filter="db">DB &amp; Sandbox ({db_steps})</button>
      <button type="button" class="seg-btn" data-traj-filter="decisions">Decisions &amp; Cards ({dec_steps})</button>
    </div>
    <button type="button" id="toggle-expand-all" class="btn-outline">Expand all</button>
    <label class="think-toggle">
      <input type="checkbox" id="toggle-think" checked/>
      Show reasoning ({think_steps})
    </label>
  </div>

  <div id="trajectory">
    {''.join(turns_html) or "<div class='panel muted'>No agent messages recorded.</div>"}
  </div>
</section>

<footer class="footer">
  <span><a href="../index.html">← Back to Benchmark Overview</a></span>
  <span class="mono">{esc(run_id)} · {esc(sid)} · {esc(branch)}</span>
</footer>
"""
    return render_shell(
        title=f"{short_id(sid)} {scen['name']} — Tank V0 Benchmark",
        body_html=body,
        css_href="../assets/style.css",
        js_href="../assets/site.js",
        narrow=True,
    )


# ---------------------------------------------------------------------------
# Site generation driver
# ---------------------------------------------------------------------------


def generate_site(
    run_dir: Path,
    scenarios_dir: Path | None = None,
    out_dir: Path | None = None,
    branch: str = "main (c067e00b · baseline-4.0)",
    alt_href: str | None = None,
    alt_label: str | None = None,
) -> Path:
    run_dir = run_dir.resolve()
    scores_path = run_dir / "benchmark_scores.json"
    if not scores_path.exists():
        raise FileNotFoundError(f"Missing {scores_path}")

    if scenarios_dir is None:
        # Default to <repo_root>/scenarios (two levels above runs/<run_id>)
        cand = run_dir.parent.parent / "scenarios"
        if not cand.exists():
            cand = Path(__file__).resolve().parent.parent / "scenarios"
        scenarios_dir = cand
    scenarios_dir = scenarios_dir.resolve()

    if out_dir is None:
        out_dir = run_dir / "site"
    out_dir = out_dir.resolve()

    # Auto-detect branch label from run_info.json if not overridden explicitly
    run_info_path = run_dir / "run_info.json"
    if (not branch or branch == "auto") and run_info_path.exists():
        try:
            ri = json.loads(run_info_path.read_text(encoding="utf-8"))
            if ri.get("tank_branch_label"):
                branch = ri["tank_branch_label"]
        except Exception:
            pass
    if not branch or branch == "auto":
        branch = "main (baseline-4.0)"

    summary = json.loads(scores_path.read_text(encoding="utf-8"))
    scenarios = summary.get("scenarios") or []

    # Load optional quality.py and money.py independent reader audit outputs
    quality_by_id: dict[str, dict[str, Any]] = {}
    qpath = run_dir / "quality" / "quality.json"
    if qpath.exists():
        try:
            qdata = json.loads(qpath.read_text(encoding="utf-8"))
            if isinstance(qdata, list):
                for item in qdata:
                    if isinstance(item, dict) and item.get("scenario_id"):
                        quality_by_id[item["scenario_id"]] = item
        except Exception:
            pass
    money_by_id: dict[str, list[dict[str, Any]]] = defaultdict(list)
    mpath = run_dir / "quality" / "money.json"
    if mpath.exists():
        try:
            mdata = json.loads(mpath.read_text(encoding="utf-8"))
            if isinstance(mdata, list):
                for row in mdata:
                    if isinstance(row, dict) and row.get("case"):
                        money_by_id[row["case"]].append(row)
        except Exception:
            pass

    # Load all scenario specs across synthetic, real, and names packs
    specs_by_id: dict[str, dict[str, Any]] = {}
    if scenarios_dir.exists():
        for folder in (scenarios_dir, scenarios_dir / "real", scenarios_dir / "names"):
            if not folder.exists():
                continue
            for sp in sorted(folder.glob("[SRN]*.json")):
                try:
                    sd = json.loads(sp.read_text(encoding="utf-8"))
                    if sd.get("scenario_id"):
                        specs_by_id[sd["scenario_id"]] = sd
                except Exception:
                    pass

    # Prepare directories & assets
    assets_dir = out_dir / "assets"
    cases_dir = out_dir / "cases"
    assets_dir.mkdir(parents=True, exist_ok=True)
    cases_dir.mkdir(parents=True, exist_ok=True)

    (assets_dir / "style.css").write_text(STYLE_CSS, encoding="utf-8")
    (assets_dir / "site.js").write_text(SITE_JS, encoding="utf-8")

    # Render index.html
    index_html = render_index_page(
        summary,
        specs_by_id,
        branch=branch,
        quality_by_id=quality_by_id,
        alt_href=alt_href,
        alt_label=alt_label,
    )
    (out_dir / "index.html").write_text(index_html, encoding="utf-8")

    # Render each case page
    run_id = summary.get("run_id") or run_dir.name
    for idx, scen in enumerate(scenarios):
        sid = scen["scenario_id"]
        spec = specs_by_id.get(sid) or {}
        prev_scen = scenarios[idx - 1] if idx > 0 else None
        next_scen = scenarios[idx + 1] if idx + 1 < len(scenarios) else None
        case_html = render_case_page(
            scen=scen,
            spec=spec,
            sdir=run_dir / sid,
            prev_scen=prev_scen,
            next_scen=next_scen,
            run_id=run_id,
            branch=branch,
            quality_item=quality_by_id.get(sid),
            money_rows=money_by_id.get(sid),
        )
        (cases_dir / f"{sid}.html").write_text(case_html, encoding="utf-8")

    print(f"Generated static site at {out_dir} ({len(scenarios)} case pages + index.html)")
    return out_dir


def main() -> None:
    ap = argparse.ArgumentParser(description="Generate minimalist editorial static HTML site for a Tank LLM Benchmark run.")
    ap.add_argument("run_dir", type=Path, help="Benchmark run directory containing benchmark_scores.json")
    ap.add_argument("--scenarios-dir", type=Path, default=None, help="Directory containing S*.json scenario specs")
    ap.add_argument("--out-dir", type=Path, default=None, help="Output directory (default: <run_dir>/site)")
    ap.add_argument("--branch", type=str, default="auto", help="Target branch label (default: auto from run_info.json)")
    ap.add_argument("--alt-href", type=str, default=None, help="Optional navigation link href in header")
    ap.add_argument("--alt-label", type=str, default=None, help="Optional navigation link label in header")
    args = ap.parse_args()
    generate_site(
        args.run_dir,
        scenarios_dir=args.scenarios_dir,
        out_dir=args.out_dir,
        branch=args.branch,
        alt_href=args.alt_href,
        alt_label=args.alt_label,
    )


if __name__ == "__main__":
    main()
