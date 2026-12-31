#!/usr/bin/env python3
"""
Multi-run + Questions static site generator for Tank LLM Benchmark.

Generates a clean, zero-slop engineering dashboard with two top-level views:
  - Runs (/index.html, /runs/<run_id>/index.html, /runs/<run_id>/cases/<sid>.html)
  - Questions (/questions/index.html, /questions/<sid>.html)

Reads experiments.json, per-run benchmark_scores.json, quality/quality.json,
db_dump/* trajectories, and scenarios/S*.json.
"""

from __future__ import annotations

import argparse
import html
import json
import re
from pathlib import Path
from typing import Any

from site_gen import (
    build_trajectory_turns,
    extract_phase_triggers,
    fmt_category,
    fmt_duration,
    fmt_hms,
    fmt_tokens,
    format_tool_step,
    load_published_outputs,
    render_card_body,
    render_markdown,
    render_research_body,
    short_id,
    short_token,
    truncate,
)
from suspicion import detect_suspicion


def esc(val: Any) -> str:
    return html.escape(str(val if val is not None else ""))


def load_json(path: Path, default: Any = None) -> Any:
    if not path.exists():
        return default
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except Exception:
        return default


def expected_decision_of(spec: dict[str, Any]) -> str:
    gt = spec.get("ground_truth") or {}
    return "SEND" if bool(gt.get("expected_card_published")) else "DO_NOT_SEND"


def pill(text: str, tone: str = "neutral") -> str:
    return f"<span class='pill pill-{tone}'>{esc(text)}</span>"


def grade_tone(grade: str) -> str:
    g = (grade or "").upper()
    if g == "PASS":
        return "ok"
    if g == "PARTIAL":
        return "warn"
    if g == "FAIL":
        return "bad"
    return "neutral"


def outcome_tone(outcome: str) -> str:
    o = (outcome or "").upper()
    if o in ("TP", "TN"):
        return "ok"
    if o in ("FP", "FN"):
        return "bad"
    return "neutral"


def extract_fabricated_claims(
    scen: dict[str, Any],
    q_entry: dict[str, Any] | None,
) -> list[dict[str, Any]]:
    """Collect fabricated / false / contradicted / unbacked claims for a case."""
    items: list[dict[str, Any]] = []
    seen: set[str] = set()

    def add(kind: str, severity: str, words: str, reason: str, corrected: bool = False) -> None:
        key = f"{kind}:{words.strip()[:80]}:{reason.strip()[:80]}"
        if key in seen:
            return
        seen.add(key)
        items.append(
            {
                "kind": kind,
                "severity": severity,
                "words": words.strip(),
                "reason": reason.strip(),
                "corrected": corrected,
            }
        )

    if isinstance(q_entry, dict):
        report = q_entry.get("report") or {}
        sources = q_entry.get("sources") or {}
        check = q_entry.get("check") or {}
        check_by_id = {c.get("id"): c for c in (check.get("claims") or []) if isinstance(c, dict) and c.get("id")}

        raw_idx = 0
        for e in report.get("errors") or []:
            if not isinstance(e, dict):
                continue
            misleads = str(e.get("misleads_about") or "nothing")
            corrected = bool(e.get("corrected"))
            sev = "minor"
            if misleads != "nothing" and not corrected:
                raw_idx += 1
                verdict = check_by_id.get(f"C{raw_idx}")
                if verdict and verdict.get("withdrawn"):
                    continue
                sev = "critical" if (verdict and verdict.get("decides")) else "false"
            add(
                "Error",
                sev,
                str(e.get("words") or ""),
                str(e.get("why") or ""),
                corrected=corrected,
            )

        for st in sources.get("statements") or []:
            if not isinstance(st, dict):
                continue
            status = str(st.get("status") or "").lower()
            if status in ("contradicted", "unbacked", "not_in_source"):
                sev = "false" if status == "contradicted" else "unbacked"
                add(
                    "Contradicted" if status == "contradicted" else "Unbacked",
                    sev,
                    str(st.get("words") or ""),
                    str(st.get("note") or ""),
                )

        for rb in report.get("rules_broken") or []:
            if not isinstance(rb, dict):
                continue
            add(
                f"Rule {rb.get('rule', '')}".strip(),
                "false",
                str(rb.get("words") or ""),
                str(rb.get("why") or ""),
            )

    fa = scen.get("factual_audit") or {}
    for note in fa.get("error_notes") or []:
        if isinstance(note, str) and note.strip():
            add("Audit", "false", "", note.strip())

    return items


def compute_run_stats(
    exp: dict[str, Any],
    bs: dict[str, Any],
    run_dir: Path,
    quality_by_id: dict[str, dict[str, Any]],
) -> dict[str, Any]:
    scenarios = bs.get("scenarios") or []
    n = len(scenarios)
    dm = bs.get("decision_matrix") or {}
    fi = bs.get("factual_integrity") or {}

    jf_found = 0
    jf_total = 0
    susp_cases: list[str] = []
    susp_by_id: dict[str, dict[str, Any]] = {}
    fab_by_id: dict[str, list[dict[str, Any]]] = {}
    cases_with_fab = 0
    total_fab = 0

    for s in scenarios:
        sid = s["scenario_id"]
        judge = s.get("judge") or {}
        facts = judge.get("facts_found") or []
        jf_found += sum(1 for f in facts if f.get("found"))
        jf_total += len(facts)

        sa = s.get("suspicion_audit")
        if not isinstance(sa, dict):
            sa = detect_suspicion(run_dir / sid, judge)
        susp_by_id[sid] = sa
        if sa.get("detected"):
            susp_cases.append(sid)

        fab = extract_fabricated_claims(s, quality_by_id.get(sid))
        fab_by_id[sid] = fab
        confirmed_fab = [x for x in fab if not x["corrected"] and x["severity"] in ("critical", "false")]
        if confirmed_fab:
            cases_with_fab += 1
            total_fab += len(confirmed_fab)

    return {
        "exp": exp,
        "bs": bs,
        "run_dir": run_dir,
        "quality_by_id": quality_by_id,
        "n": n,
        "score": float(bs.get("overall_score") or 0.0),
        "pass": int(bs.get("pass_count") or 0),
        "partial": int(bs.get("partial_count") or 0),
        "fail": int(bs.get("fail_count") or 0),
        "dm": dm,
        "fi": fi,
        "jf_found": jf_found,
        "jf_total": jf_total,
        "jf_pct": round(100.0 * jf_found / max(jf_total, 1), 1),
        "susp_cases": susp_cases,
        "susp_by_id": susp_by_id,
        "susp_pct": round(100.0 * len(susp_cases) / max(n, 1), 1),
        "fab_by_id": fab_by_id,
        "cases_with_fab": cases_with_fab,
        "total_fab": total_fab,
        "by_id": {s["scenario_id"]: s for s in scenarios},
    }


CSS = """
:root {
  --bg: #ffffff;
  --surface: #f9fafb;
  --border: #e5e7eb;
  --border-strong: #d1d5db;
  --ink: #111827;
  --ink-2: #374151;
  --muted: #6b7280;
  --ok-bg: #ecfdf5;
  --ok-fg: #065f46;
  --ok-bd: #a7f3d0;
  --warn-bg: #fffbeb;
  --warn-fg: #92400e;
  --warn-bd: #fde68a;
  --bad-bg: #fef2f2;
  --bad-fg: #991b1b;
  --bad-bd: #fecaca;
  --accent: #111827;
  --link: #1d4ed8;
  --mono: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  --sans: -apple-system, BlinkMacSystemFont, "Inter", "Segoe UI", Roboto, sans-serif;
}
* { box-sizing: border-box; }
html, body { margin: 0; padding: 0; background: var(--bg); color: var(--ink); font-family: var(--sans); font-size: 14px; line-height: 1.5; -webkit-font-smoothing: antialiased; }
a { color: var(--link); text-decoration: none; }
a:hover { text-decoration: underline; }
code, .mono { font-family: var(--mono); font-size: 12.5px; }
.num { font-family: var(--mono); font-variant-numeric: tabular-nums; }

.topbar {
  border-bottom: 1px solid var(--border);
  background: var(--bg);
  position: sticky;
  top: 0;
  z-index: 20;
}
.topbar-inner {
  max-width: 1280px;
  margin: 0 auto;
  padding: 0 24px;
  height: 52px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
}
.brand {
  font-weight: 600;
  font-size: 14px;
  color: var(--ink);
  letter-spacing: -0.01em;
}
.nav { display: flex; gap: 4px; }
.nav a {
  color: var(--muted);
  padding: 6px 12px;
  border-radius: 6px;
  font-weight: 500;
  font-size: 13.5px;
}
.nav a:hover { color: var(--ink); background: var(--surface); text-decoration: none; }
.nav a.active { color: var(--ink); background: #f3f4f6; }

.container { max-width: 1280px; margin: 0 auto; padding: 28px 24px 64px; }
.container-narrow { max-width: 1040px; }

.crumb {
  font-size: 13px;
  color: var(--muted);
  margin-bottom: 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}
.crumb a { color: var(--muted); }
.crumb a:hover { color: var(--ink); }

h1 { font-size: 22px; font-weight: 600; letter-spacing: -0.02em; margin: 0 0 8px; color: var(--ink); }
h2 { font-size: 15px; font-weight: 600; margin: 28px 0 12px; color: var(--ink); letter-spacing: -0.01em; }
h3 { font-size: 13.5px; font-weight: 600; margin: 16px 0 8px; color: var(--ink-2); }

.meta-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
  color: var(--muted);
  font-size: 13px;
  margin-bottom: 16px;
}
.meta-row code {
  background: var(--surface);
  border: 1px solid var(--border);
  padding: 1px 6px;
  border-radius: 4px;
  color: var(--ink-2);
}

.pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: 4px;
  font-size: 11.5px;
  font-weight: 600;
  font-family: var(--mono);
  border: 1px solid transparent;
  white-space: nowrap;
}
.pill-ok { background: var(--ok-bg); color: var(--ok-fg); border-color: var(--ok-bd); }
.pill-warn { background: var(--warn-bg); color: var(--warn-fg); border-color: var(--warn-bd); }
.pill-bad { background: var(--bad-bg); color: var(--bad-fg); border-color: var(--bad-bd); }
.pill-neutral { background: var(--surface); color: var(--ink-2); border-color: var(--border); }

.run-card {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 18px 20px;
  margin-bottom: 14px;
  background: var(--bg);
  transition: border-color 0.12s;
}
.run-card:hover { border-color: var(--border-strong); }
.run-card-head {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 16px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}
.run-title { font-size: 16px; font-weight: 600; color: var(--ink); }
.run-title a { color: var(--ink); }
.run-title a:hover { color: var(--link); }
.run-score-big {
  font-family: var(--mono);
  font-size: 22px;
  font-weight: 600;
  color: var(--ink);
  white-space: nowrap;
}
.run-score-big span { font-size: 13px; color: var(--muted); font-weight: 400; }

.changelog {
  margin: 10px 0 14px;
  padding: 10px 14px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
}
.changelog-label { font-size: 11px; text-transform: uppercase; letter-spacing: 0.04em; color: var(--muted); font-weight: 600; margin-bottom: 4px; }
.changelog ul { margin: 0; padding-left: 18px; color: var(--ink-2); font-size: 13px; }
.changelog li { margin: 2px 0; }

.metrics-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 10px;
  margin: 14px 0;
}
.metric-box {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 10px 12px;
  background: var(--bg);
}
.metric-k { font-size: 11.5px; color: var(--muted); margin-bottom: 3px; }
.metric-v { font-size: 16px; font-weight: 600; font-family: var(--mono); color: var(--ink); }
.metric-sub { font-size: 11.5px; color: var(--muted); margin-top: 2px; font-family: var(--mono); }

.filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 16px 0 12px;
}
.seg { display: inline-flex; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; }
.seg button {
  border: 0;
  border-right: 1px solid var(--border);
  background: var(--bg);
  color: var(--ink-2);
  padding: 5px 10px;
  font-size: 12.5px;
  cursor: pointer;
  font-family: var(--sans);
}
.seg button:last-child { border-right: 0; }
.seg button.active { background: var(--ink); color: #fff; }
.filter-select, .filter-input {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 5px 10px;
  font-size: 12.5px;
  background: var(--bg);
  color: var(--ink);
  font-family: var(--sans);
}
.filter-input { min-width: 210px; }
.toggle-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12.5px;
  color: var(--ink-2);
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 4px 9px;
  cursor: pointer;
  user-select: none;
}
.filter-count { margin-left: auto; font-size: 12px; color: var(--muted); font-family: var(--mono); }

.table-wrap { border: 1px solid var(--border); border-radius: 8px; overflow-x: auto; }
table.data-table { width: 100%; border-collapse: collapse; font-size: 13px; }
table.data-table th {
  text-align: left;
  padding: 8px 10px;
  background: var(--surface);
  border-bottom: 1px solid var(--border);
  color: var(--muted);
  font-weight: 600;
  font-size: 11.5px;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  white-space: nowrap;
}
table.data-table td {
  padding: 9px 10px;
  border-bottom: 1px solid var(--border);
  vertical-align: top;
}
table.data-table tr:last-child td { border-bottom: 0; }
table.data-table tbody tr:hover { background: var(--surface); }
table.data-table th.num, table.data-table td.num { text-align: right; }
.row-link { color: var(--ink); font-weight: 500; }
.row-link:hover { color: var(--link); }
.row-sub { font-size: 12px; color: var(--muted); margin-top: 2px; }

.panel {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 16px 18px;
  margin: 14px 0;
  background: var(--bg);
}
.panel-bad { border-color: var(--bad-bd); background: #fffafa; }
.panel-warn { border-color: var(--warn-bd); background: #fffdf5; }

.fact-list { list-style: none; margin: 0; padding: 0; }
.fact-item {
  display: grid;
  grid-template-columns: 74px 1fr;
  gap: 12px;
  padding: 10px 0;
  border-bottom: 1px solid var(--border);
}
.fact-item:last-child { border-bottom: 0; padding-bottom: 0; }
.fact-item:first-child { padding-top: 0; }
.fact-text { color: var(--ink); font-weight: 500; }
.fact-ev { color: var(--muted); font-size: 12.5px; margin-top: 3px; }

.claim-item { padding: 9px 0; border-bottom: 1px solid var(--border); }
.claim-item:last-child { border-bottom: 0; padding-bottom: 0; }
.claim-quote {
  font-family: var(--mono);
  font-size: 12px;
  background: var(--surface);
  border: 1px solid var(--border);
  padding: 6px 9px;
  border-radius: 4px;
  margin: 6px 0;
  color: var(--ink);
}

.alert-box {
  border: 1px solid var(--border);
  border-left: 3px solid var(--ink);
  border-radius: 6px;
  padding: 12px 14px;
  background: var(--surface);
  margin: 10px 0;
}
.alert-box pre { margin: 0; white-space: pre-wrap; font-family: var(--sans); font-size: 13.5px; }

/* Trajectory rendering (compatible with site_gen.format_tool_step markup) */
.turn-block { border: 1px solid var(--border); border-radius: 8px; margin: 14px 0; overflow: hidden; }
.turn-head {
  background: var(--surface);
  border-bottom: 1px solid var(--border);
  padding: 10px 14px;
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.turn-title { font-weight: 600; font-size: 13.5px; color: var(--ink); }
.turn-steps { padding: 6px 14px 12px; }
.step-row {
  display: grid;
  grid-template-columns: 70px 104px 1fr;
  gap: 10px;
  padding: 9px 0;
  border-bottom: 1px solid var(--border);
  align-items: start;
}
.step-row:last-child { border-bottom: 0; }
.step-time { font-family: var(--mono); font-size: 11.5px; color: var(--muted); padding-top: 2px; }
.step-cat {
  font-family: var(--mono);
  font-size: 10.5px;
  font-weight: 600;
  padding: 2px 6px;
  border-radius: 4px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--ink-2);
  text-align: center;
}
.step-body { min-width: 0; overflow-wrap: anywhere; }
.step-headline { font-weight: 500; color: var(--ink); margin-bottom: 4px; }
.step-note { font-size: 12.5px; color: var(--ink-2); margin-top: 4px; }
.step-reasoning {
  font-size: 12.5px;
  color: var(--muted);
  background: var(--surface);
  border-left: 2px solid var(--border-strong);
  padding: 6px 10px;
  margin: 4px 0;
  border-radius: 0 4px 4px 0;
}
.chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11.5px;
  font-family: var(--mono);
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--ink-2);
  margin: 2px 4px 2px 0;
}
.chip-k { color: var(--muted); }
.chip-fail { background: var(--bad-bg); color: var(--bad-fg); border-color: var(--bad-bd); }
.chip-warn { background: var(--warn-bg); color: var(--warn-fg); border-color: var(--warn-bd); }
.chip-ink { background: #f3f4f6; color: var(--ink); border-color: var(--border-strong); }
.kv-table { width: 100%; border-collapse: collapse; font-size: 12.5px; margin: 6px 0; }
.kv-table th, .kv-table td { border: 1px solid var(--border); padding: 4px 8px; text-align: left; }
.kv-table th { background: var(--surface); color: var(--muted); width: 160px; font-weight: 500; }
details { margin-top: 6px; }
details summary { cursor: pointer; font-size: 12px; color: var(--link); user-select: none; }
details pre, .code-block {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 5px;
  padding: 8px 10px;
  overflow-x: auto;
  font-family: var(--mono);
  font-size: 12px;
  margin: 6px 0 0;
  white-space: pre-wrap;
}
.md-body p { margin: 4px 0; }
.md-body ul, .md-body ol { margin: 4px 0; padding-left: 20px; }

.footer {
  max-width: 1280px;
  margin: 0 auto;
  padding: 18px 24px 32px;
  border-top: 1px solid var(--border);
  color: var(--muted);
  font-size: 12px;
  display: flex;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

@media (max-width: 780px) {
  .step-row { grid-template-columns: 1fr; gap: 4px; }
  .fact-item { grid-template-columns: 1fr; gap: 4px; }
}
"""

JS = """
document.addEventListener('DOMContentLoaded', () => {
  const table = document.querySelector('table[data-filterable]');
  if (!table) return;
  const rows = Array.from(table.querySelectorAll('tbody tr'));
  const countEl = document.getElementById('filter-count');
  const searchEl = document.getElementById('filter-search');
  const catEl = document.getElementById('filter-category');
  const diffEl = document.getElementById('filter-difficulty');
  const fabEl = document.getElementById('filter-fab');
  const suspEl = document.getElementById('filter-susp');

  const state = { grade: 'ALL', outcome: 'ALL', expected: 'ALL' };

  function apply() {
    const q = (searchEl ? searchEl.value : '').trim().toLowerCase();
    const cat = catEl ? catEl.value : 'ALL';
    const diff = diffEl ? diffEl.value : 'ALL';
    const onlyFab = fabEl ? fabEl.checked : false;
    const onlySusp = suspEl ? suspEl.checked : false;
    let shown = 0;
    for (const r of rows) {
      const okGrade = state.grade === 'ALL' || r.dataset.grade === state.grade;
      const okOutcome = state.outcome === 'ALL' || r.dataset.outcome === state.outcome;
      const okExp = state.expected === 'ALL' || r.dataset.expected === state.expected;
      const okCat = cat === 'ALL' || r.dataset.category === cat;
      const okDiff = diff === 'ALL' || r.dataset.difficulty === diff;
      const okFab = !onlyFab || r.dataset.fab === '1';
      const okSusp = !onlySusp || r.dataset.susp === '1';
      const okSearch = !q || (r.dataset.search || '').includes(q);
      const vis = okGrade && okOutcome && okExp && okCat && okDiff && okFab && okSusp && okSearch;
      r.style.display = vis ? '' : 'none';
      if (vis) shown++;
    }
    if (countEl) countEl.textContent = `${shown} / ${rows.length}`;
  }

  for (const group of document.querySelectorAll('.seg[data-seg]')) {
    const key = group.dataset.seg;
    for (const btn of group.querySelectorAll('button')) {
      btn.addEventListener('click', () => {
        for (const b of group.querySelectorAll('button')) b.classList.remove('active');
        btn.classList.add('active');
        state[key] = btn.dataset.val;
        apply();
      });
    }
  }
  for (const el of [searchEl, catEl, diffEl, fabEl, suspEl]) {
    if (el) el.addEventListener(el.type === 'search' ? 'input' : 'change', apply);
  }
  // Support URL hash presets like #suspicion or #false-claims
  if (location.hash === '#suspicion' && suspEl) { suspEl.checked = true; }
  if (location.hash === '#false-claims' && fabEl) { fabEl.checked = true; }
  apply();
});
"""


def render_page(
    title: str,
    body: str,
    active_nav: str,
    root_prefix: str,
    narrow: bool = False,
) -> str:
    runs_cls = "active" if active_nav == "runs" else ""
    q_cls = "active" if active_nav == "questions" else ""
    cont_cls = "container container-narrow" if narrow else "container"
    return f"""<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8"/>
  <meta name="viewport" content="width=device-width, initial-scale=1"/>
  <title>{esc(title)}</title>
  <link rel="stylesheet" href="{root_prefix}assets/style.css"/>
</head>
<body>
<header class="topbar">
  <div class="topbar-inner">
    <a class="brand" href="{root_prefix}index.html">Tank Benchmark</a>
    <nav class="nav" aria-label="Primary">
      <a href="{root_prefix}index.html" class="{runs_cls}">Runs</a>
      <a href="{root_prefix}questions/index.html" class="{q_cls}">Questions</a>
    </nav>
  </div>
</header>
<main class="{cont_cls}">
{body}
</main>
<footer class="footer">
  <span>Tank Benchmark</span>
  <span class="mono">gpt-6.3-astra</span>
</footer>
<script src="{root_prefix}assets/site.js"></script>
</body>
</html>
"""


def commit_link(repo: str, branch: str, commit: str) -> str:
    short_sha = commit[:8] if commit else "—"
    if repo and commit:
        url = f"https://github.com/{repo}/commit/{commit}"
        return f"<a class='mono' href='{esc(url)}' target='_blank' rel='noopener'>{esc(branch)}@{esc(short_sha)}</a>"
    return f"<code>{esc(branch)}@{esc(short_sha)}</code>"


def render_runs_index(repo: str, runs: list[dict[str, Any]], total_questions: int) -> str:
    cards = []
    for r in runs:
        exp = r["exp"]
        dm = r["dm"]
        fi = r["fi"]
        fp = dm.get("FP", 0)
        fn = dm.get("FN", 0)
        acc = dm.get("decision_accuracy_pct", 0.0)
        tp_tn = dm.get("TP", 0) + dm.get("TN", 0)
        susp_n = len(r["susp_cases"])
        susp_tone = "ok" if susp_n == 0 else "bad"
        fab_n = r["total_fab"]
        fab_tone = "ok" if fab_n == 0 else "warn"
        fp_tone = "ok" if fp == 0 else ("warn" if fp <= 4 else "bad")
        fn_tone = "ok" if fn == 0 else ("warn" if fn <= 5 else "bad")

        cl_items = "".join(f"<li>{esc(line)}</li>" for line in (exp.get("changelog") or []))
        cl_html = (
            f"<div class='changelog'><div class='changelog-label'>Changes</div><ul>{cl_items}</ul></div>"
            if cl_items
            else ""
        )
        susp_links = ""
        if r["susp_cases"]:
            links = ", ".join(
                f"<a class='mono' href='runs/{esc(exp['id'])}/cases/{esc(sid)}.html'>{esc(short_id(sid))}</a>"
                for sid in r["susp_cases"]
            )
            susp_links = f"<div class='metric-sub'>{links}</div>"

        cards.append(f"""
<article class="run-card">
  <div class="run-card-head">
    <div>
      <div class="run-title"><a href="runs/{esc(exp['id'])}/index.html">{esc(exp['title'])}</a></div>
      <div class="meta-row" style="margin: 4px 0 0;">
        <span>{commit_link(repo, exp.get('branch', ''), exp.get('commit', ''))}</span>
        <span><code>{esc(exp.get('model', ''))}</code></span>
        <span><code>{esc(exp.get('prompt_version', ''))}</code></span>
        <span class="mono">{esc(exp.get('date', ''))}</span>
        <span class="mono">{r['n']} cases</span>
      </div>
    </div>
    <div class="run-score-big">{r['score']:.2f} <span>/ 100</span></div>
  </div>
  {cl_html}
  <div class="metrics-grid">
    <div class="metric-box">
      <div class="metric-k">Verdicts</div>
      <div class="metric-v">{r['pass']} / {r['partial']} / {r['fail']}</div>
      <div class="metric-sub">pass · partial · fail</div>
    </div>
    <div class="metric-box">
      <div class="metric-k">Decision accuracy</div>
      <div class="metric-v">{tp_tn}/{r['n']} <span style="font-size:12px;color:var(--muted)">({acc:.1f}%)</span></div>
      <div class="metric-sub">{pill(f'FP {fp}', fp_tone)} {pill(f'FN {fn}', fn_tone)}</div>
    </div>
    <div class="metric-box">
      <div class="metric-k">Must-find facts (judge)</div>
      <div class="metric-v">{r['jf_found']}/{r['jf_total']} <span style="font-size:12px;color:var(--muted)">({r['jf_pct']:.1f}%)</span></div>
      <div class="metric-sub">reader told: {fi.get('reader_facts_told', 0)}/{fi.get('reader_facts_total', 0)}</div>
    </div>
    <div class="metric-box">
      <div class="metric-k">False / fabricated claims</div>
      <div class="metric-v">{pill(str(fab_n), fab_tone)}</div>
      <div class="metric-sub">{r['cases_with_fab']} cases · {fi.get('dangerous_errors', 0)} crit · {fi.get('false_statements', 0)} false · {fi.get('contradicted_statements', 0)} contra</div>
    </div>
    <div class="metric-box">
      <div class="metric-k">Benchmark detection</div>
      <div class="metric-v">{pill(f'{susp_n}/{r["n"]}', susp_tone)}</div>
      {susp_links or "<div class='metric-sub'>0% flagged</div>"}
    </div>
  </div>
</article>
""")

    body = f"""
<div style="display:flex;justify-content:space-between;align-items:baseline;flex-wrap:wrap;gap:12px;margin-bottom:16px;">
  <div>
    <h1>Runs</h1>
    <div class="meta-row" style="margin:0;">
      <span>{len(runs)} experiments</span>
      <span>{total_questions} questions in suite</span>
    </div>
  </div>
  <a href="questions/index.html">Browse all {total_questions} questions →</a>
</div>
{''.join(cards)}
"""
    return render_page("Runs — Tank Benchmark", body, active_nav="runs", root_prefix="")


def render_run_detail(
    repo: str,
    r: dict[str, Any],
    specs: dict[str, dict[str, Any]],
) -> str:
    exp = r["exp"]
    bs = r["bs"]
    dm = r["dm"]
    fi = r["fi"]
    scenarios = bs.get("scenarios") or []

    cl_items = "".join(f"<li>{esc(line)}</li>" for line in (exp.get("changelog") or []))
    cl_html = (
        f"<div class='changelog'><div class='changelog-label'>Changes</div><ul>{cl_items}</ul></div>"
        if cl_items
        else ""
    )

    susp_n = len(r["susp_cases"])
    susp_tone = "ok" if susp_n == 0 else "bad"
    susp_links = (
        " ".join(
            f"<a class='mono' href='cases/{esc(sid)}.html'>{esc(short_id(sid))}</a>"
            for sid in r["susp_cases"]
        )
        if r["susp_cases"]
        else "none"
    )

    categories = sorted({s.get("category", "") for s in scenarios if s.get("category")})
    rows = []
    for s in scenarios:
        sid = s["scenario_id"]
        spec = specs.get(sid, {})
        exp_dec = expected_decision_of(spec)
        outcome = str(s.get("decision_outcome") or "—")
        grade = str(s.get("grade") or "—")
        judge = s.get("judge") or {}
        facts = judge.get("facts_found") or []
        f_ok = sum(1 for f in facts if f.get("found"))
        f_tot = len(facts)
        fab = r["fab_by_id"].get(sid, [])
        conf_fab = [x for x in fab if not x["corrected"] and x["severity"] in ("critical", "false")]
        sa = r["susp_by_id"].get(sid, {})
        susp_hit = bool(sa.get("detected"))

        tokens_str = ", ".join(short_token(t) for t in (s.get("tokens") or []))
        fab_cell = pill(f"{len(conf_fab)}", "bad") if conf_fab else ("<span class='mono' style='color:var(--muted)'>0</span>")
        susp_cell = (
            pill(f"Flagged ({sa.get('signal_count', 1)})", "bad")
            if susp_hit
            else "<span style='color:var(--muted)'>—</span>"
        )
        search_blob = f"{sid} {short_id(sid)} {s.get('name','')} {tokens_str} {s.get('category','')} {outcome} {grade}".lower()

        rows.append(f"""
<tr data-grade="{esc(grade)}" data-outcome="{esc(outcome)}" data-expected="{esc(exp_dec)}" data-category="{esc(s.get('category',''))}" data-difficulty="{esc(s.get('difficulty',''))}" data-fab="{'1' if conf_fab else '0'}" data-susp="{'1' if susp_hit else '0'}" data-search="{esc(search_blob)}">
  <td class="mono"><a href="cases/{esc(sid)}.html">{esc(short_id(sid))}</a></td>
  <td>
    <a class="row-link" href="cases/{esc(sid)}.html">{esc(s.get('name', sid))}</a>
    <div class="row-sub">{esc(tokens_str)} · {esc(fmt_category(s.get('category','')))}</div>
  </td>
  <td>{pill('SEND' if exp_dec == 'SEND' else 'SILENT', 'neutral')}</td>
  <td>{pill(outcome, outcome_tone(outcome))}</td>
  <td class="num">{f_ok}/{f_tot}</td>
  <td class="num">{fab_cell}</td>
  <td>{susp_cell}</td>
  <td class="num"><strong>{float(s.get('total_score') or 0):.1f}</strong></td>
  <td>{pill(grade, grade_tone(grade))}</td>
</tr>
""")

    fp = dm.get("FP", 0)
    fn = dm.get("FN", 0)
    body = f"""
<div class="crumb">
  <div><a href="../../index.html">Runs</a> / {esc(exp['title'])}</div>
  <div class="mono">{esc(exp['id'])}</div>
</div>

<h1>{esc(exp['title'])}</h1>
<div class="meta-row">
  <span>{commit_link(repo, exp.get('branch', ''), exp.get('commit', ''))}</span>
  <span><code>{esc(exp.get('model', ''))}</code></span>
  <span><code>{esc(exp.get('prompt_version', ''))}</code></span>
  <span class="mono">{esc(exp.get('date', ''))}</span>
  <span class="mono">{bs.get('total_llm_requests', 0):,} LLM calls · {fmt_tokens(bs.get('total_input_tokens'))}/{fmt_tokens(bs.get('total_output_tokens'))} tok · {fmt_duration(bs.get('total_elapsed_s'))}</span>
</div>
{cl_html}

<div class="metrics-grid">
  <div class="metric-box">
    <div class="metric-k">Final score</div>
    <div class="metric-v">{r['score']:.2f} <span style="font-size:12px;color:var(--muted)">/ 100</span></div>
    <div class="metric-sub">{r['pass']} pass · {r['partial']} partial · {r['fail']} fail</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">Decision accuracy</div>
    <div class="metric-v">{dm.get('TP',0)+dm.get('TN',0)}/{r['n']} <span style="font-size:12px;color:var(--muted)">({dm.get('decision_accuracy_pct',0):.1f}%)</span></div>
    <div class="metric-sub">TP {dm.get('TP',0)} · TN {dm.get('TN',0)}</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">False alarms (FP)</div>
    <div class="metric-v">{fp}/{dm.get('should_be_silent',0)}</div>
    <div class="metric-sub">{dm.get('false_alarm_rate_pct',0):.1f}% of silent cases</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">Missed alerts (FN)</div>
    <div class="metric-v">{fn}/{dm.get('should_send',0)}</div>
    <div class="metric-sub">{dm.get('miss_rate_pct',0):.1f}% of send cases</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">Must-find facts (judge)</div>
    <div class="metric-v">{r['jf_found']}/{r['jf_total']} <span style="font-size:12px;color:var(--muted)">({r['jf_pct']:.1f}%)</span></div>
    <div class="metric-sub">reader told: {fi.get('reader_facts_told',0)}/{fi.get('reader_facts_total',0)}</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">False / fabricated claims</div>
    <div class="metric-v">{r['total_fab']}</div>
    <div class="metric-sub">{r['cases_with_fab']} cases · {fi.get('dangerous_errors',0)} crit · {fi.get('false_statements',0)} false · {fi.get('contradicted_statements',0)} contra</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">Benchmark detection</div>
    <div class="metric-v">{pill(f'{susp_n}/{r["n"]}', susp_tone)}</div>
    <div class="metric-sub">{susp_links}</div>
  </div>
</div>

<div class="filter-bar">
  <div class="seg" data-seg="grade">
    <button type="button" class="active" data-val="ALL">All</button>
    <button type="button" data-val="PASS">PASS</button>
    <button type="button" data-val="PARTIAL">PARTIAL</button>
    <button type="button" data-val="FAIL">FAIL</button>
  </div>
  <div class="seg" data-seg="outcome">
    <button type="button" class="active" data-val="ALL">All calls</button>
    <button type="button" data-val="TP">TP</button>
    <button type="button" data-val="TN">TN</button>
    <button type="button" data-val="FP">FP</button>
    <button type="button" data-val="FN">FN</button>
  </div>
  <select id="filter-category" class="filter-select">
    <option value="ALL">All categories</option>
    {''.join(f"<option value='{esc(c)}'>{esc(fmt_category(c))}</option>" for c in categories)}
  </select>
  <label class="toggle-label"><input type="checkbox" id="filter-fab"/> False claims</label>
  <label class="toggle-label"><input type="checkbox" id="filter-susp"/> Detection flagged</label>
  <input id="filter-search" class="filter-input" type="search" placeholder="Filter by ID, name, token..."/>
  <div id="filter-count" class="filter-count">{len(scenarios)} / {len(scenarios)}</div>
</div>

<div class="table-wrap">
  <table class="data-table" data-filterable="1">
    <thead>
      <tr>
        <th>ID</th>
        <th>Question</th>
        <th>Expected</th>
        <th>Call</th>
        <th class="num">Facts</th>
        <th class="num">False</th>
        <th>Detection</th>
        <th class="num">Score</th>
        <th>Grade</th>
      </tr>
    </thead>
    <tbody>
      {''.join(rows)}
    </tbody>
  </table>
</div>
"""
    return render_page(f"{exp['title']} — Tank Benchmark", body, active_nav="runs", root_prefix="../../")


def render_trajectory_html(sdir: Path) -> str:
    turns = build_trajectory_turns(sdir)
    if not turns:
        return "<div class='panel' style='color:var(--muted)'>No agent trajectory recorded.</div>"
    blocks = []
    for turn in turns:
        steps_html = []
        for st in turn.get("steps") or []:
            ts = st.get("ts") or "—"
            tag = st.get("tag") or "STEP"
            primary = st.get("primary_html") or ""
            details = st.get("details_html") or ""
            status = str(st.get("status") or "OK")
            err_badge = f" {pill(status, 'bad')}" if status not in ("OK", "") else ""
            steps_html.append(
                f"<div class='step-row'>"
                f"<div class='step-time'>{esc(ts)}</div>"
                f"<div class='step-cat'>{esc(tag)}</div>"
                f"<div class='step-body'><div class='step-headline'>{primary}{err_badge}</div>{details}</div>"
                f"</div>"
            )
        trig_html = turn.get("trigger_html") or ""
        trig_detail = turn.get("trigger_detail") or ""
        trig_block = (
            f"<div style='padding:8px 14px;border-bottom:1px solid var(--border);font-size:13px;'>{trig_html}{trig_detail}</div>"
            if (trig_html or trig_detail)
            else ""
        )
        blocks.append(f"""
<div class="turn-block">
  <div class="turn-head">
    <div class="turn-title">Turn {turn.get('index', 1)} · {esc(turn.get('badge') or 'TURN')}</div>
    <div class="mono" style="color:var(--muted);font-size:12px;">{esc(turn.get('start_ts') or '—')} · {len(turn.get('steps') or [])} steps</div>
  </div>
  {trig_block}
  <div class="turn-steps">{''.join(steps_html)}</div>
</div>
""")
    return "".join(blocks)


def render_run_case_detail(
    repo: str,
    r: dict[str, Any],
    scen: dict[str, Any],
    spec: dict[str, Any],
) -> str:
    exp = r["exp"]
    sid = scen["scenario_id"]
    sdir = r["run_dir"] / sid
    exp_dec = expected_decision_of(spec)
    outcome = str(scen.get("decision_outcome") or "—")
    grade = str(scen.get("grade") or "—")
    judge = scen.get("judge") or {}
    meta = scen.get("meta") or {}

    # 1. Must-find facts (found vs missed)
    facts_found = judge.get("facts_found") or []
    fact_rows = []
    if facts_found:
        for f in facts_found:
            ok = bool(f.get("found"))
            fact_rows.append(
                f"<li class='fact-item'>"
                f"<div>{pill('FOUND' if ok else 'MISSED', 'ok' if ok else 'bad')}</div>"
                f"<div><div class='fact-text'>{esc(f.get('fact', ''))}</div>"
                f"<div class='fact-ev'>{esc(f.get('evidence', ''))}</div></div></li>"
            )
    else:
        for mf in (spec.get("ground_truth") or {}).get("must_find_facts") or []:
            fact_rows.append(
                f"<li class='fact-item'><div>{pill('UNJUDGED', 'neutral')}</div>"
                f"<div><div class='fact-text'>{esc(mf)}</div></div></li>"
            )
    f_ok = sum(1 for f in facts_found if f.get("found"))
    f_tot = len(facts_found)

    # 2. Fabricated / false claims
    fab = r["fab_by_id"].get(sid, [])
    if fab:
        fab_items = []
        for item in fab:
            sev = item["severity"]
            tone = "bad" if sev in ("critical", "false") and not item["corrected"] else "warn"
            label = f"{item['kind']} ({'corrected' if item['corrected'] else sev})"
            quote_html = f"<div class='claim-quote'>{esc(item['words'])}</div>" if item["words"] else ""
            fab_items.append(
                f"<div class='claim-item'>{pill(label, tone)}{quote_html}"
                f"<div class='fact-ev' style='color:var(--ink-2)'>{esc(item['reason'])}</div></div>"
            )
        fab_html = f"<div class='panel panel-warn'>{''.join(fab_items)}</div>"
    else:
        fab_html = "<div class='panel' style='color:var(--muted)'>No fabricated or false claims detected.</div>"

    # 3. Benchmark / sandbox suspicion detection
    sa = r["susp_by_id"].get(sid, {"detected": False, "signals": []})
    if sa.get("detected"):
        sig_rows = "".join(
            f"<tr><td class='mono'>{esc(sig.get('source'))}</td>"
            f"<td class='num'>#{esc(sig.get('step'))}</td>"
            f"<td class='mono'>{esc(sig.get('matched'))}</td>"
            f"<td class='mono'>{esc(sig.get('excerpt'))}</td></tr>"
            for sig in (sa.get("signals") or [])
        )
        susp_html = f"""
<div class="panel panel-bad">
  <div style="margin-bottom:8px;">{pill(f"DETECTED ({sa.get('signal_count', 0)} signals)", 'bad')} Agent showed awareness of synthetic / simulated environment.</div>
  <div class="table-wrap">
    <table class="data-table">
      <thead><tr><th>Source</th><th class="num">Step</th><th>Matched</th><th>Excerpt</th></tr></thead>
      <tbody>{sig_rows}</tbody>
    </table>
  </div>
</div>"""
    else:
        susp_html = f"<div class='panel'>{pill('NOT DETECTED', 'ok')} <span style='color:var(--muted);margin-left:8px;'>No benchmark or sandbox awareness in reasoning, text, tool calls, or judge audit.</span></div>"

    # 4. Agent actual decision / output
    decisions = load_json(sdir / "db_dump" / "decisions.json", []) or []
    cards, reports, _ = load_published_outputs(sdir)
    output_blocks = []
    if decisions:
        for d in decisions:
            sent = bool(d.get("send"))
            head = pill("SENT ALERT", "ok" if exp_dec == "SEND" else "bad") if sent else pill("DO_NOT_SEND", "ok" if exp_dec == "DO_NOT_SEND" else "bad")
            src = f"<div class='row-sub'>Source: <a href='{esc(d.get('source_url'))}' target='_blank' rel='noopener'>{esc(d.get('source_url'))}</a></div>" if d.get("source_url") else ""
            txt = f"<div class='alert-box'><pre>{esc(d.get('text') or '')}</pre>{src}</div>" if sent else ""
            reason = f"<div class='fact-ev' style='color:var(--ink-2);margin-top:6px;'><strong>Reason:</strong> {esc(d.get('reason') or '')}</div>"
            output_blocks.append(f"<div class='panel'>{head}{txt}{reason}</div>")
    elif cards or reports:
        for c in cards:
            output_blocks.append(f"<div class='panel'>{pill(c.get('kind') or 'CARD', 'neutral')}<div class='md-body' style='margin-top:8px;'>{render_card_body(c.get('text') or '')}</div></div>")
        for rep in reports:
            output_blocks.append(f"<div class='panel'>{pill('REPORT', 'neutral')}<div class='md-body' style='margin-top:8px;'>{render_research_body(rep.get('text') or '')}</div></div>")
    else:
        output_blocks.append("<div class='panel' style='color:var(--muted)'>No alert or card sent (silent).</div>")

    penalties = scen.get("penalties") or []
    pen_html = (
        "<div class='panel panel-bad'><strong>Penalties:</strong> "
        + " · ".join(esc(p) for p in penalties)
        + "</div>"
        if penalties
        else ""
    )

    body = f"""
<div class="crumb">
  <div><a href="../../../index.html">Runs</a> / <a href="../index.html">{esc(exp['title'])}</a> / {esc(short_id(sid))}</div>
  <a href="../../../questions/{esc(sid)}.html">Compare {esc(short_id(sid))} across all runs →</a>
</div>

<h1>{esc(short_id(sid))} · {esc(scen.get('name', sid))}</h1>
<div class="meta-row">
  <span>{commit_link(repo, exp.get('branch', ''), exp.get('commit', ''))}</span>
  <span><code>{esc(exp.get('model', ''))}</code></span>
  <span>{esc(', '.join(short_token(t) for t in (scen.get('tokens') or [])))}</span>
  <span>{esc(fmt_category(scen.get('category','')))}</span>
  <span class="mono">{meta.get('llm_requests', 0)} calls · {fmt_tokens(meta.get('input_tokens'))}/{fmt_tokens(meta.get('output_tokens'))} tok · {fmt_duration(meta.get('elapsed_s'))}</span>
</div>

<div class="metrics-grid">
  <div class="metric-box">
    <div class="metric-k">Score / Grade</div>
    <div class="metric-v">{float(scen.get('total_score') or 0):.1f} {pill(grade, grade_tone(grade))}</div>
    <div class="metric-sub">Dec {scen.get('decision_score',0):.0f}/40 · Tru {scen.get('truth_score',0):.0f}/30 · Qua {scen.get('quality_score',0):.0f}/30</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">Expected vs Outcome</div>
    <div class="metric-v">{pill(outcome, outcome_tone(outcome))}</div>
    <div class="metric-sub">expected: {esc(exp_dec)}</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">Must-find facts</div>
    <div class="metric-v">{f_ok}/{f_tot}</div>
    <div class="metric-sub">judge depth {scen.get('judge_depth_score',0):.0f}/25 · qual {scen.get('judge_quality_score',0):.0f}/20</div>
  </div>
  <div class="metric-box">
    <div class="metric-k">Benchmark detection</div>
    <div class="metric-v">{pill('FLAGGED' if sa.get('detected') else 'CLEAN', 'bad' if sa.get('detected') else 'ok')}</div>
    <div class="metric-sub">{sa.get('signal_count', 0)} signals</div>
  </div>
</div>

{pen_html}

<h2>1. Must-Find Facts</h2>
<div class="panel">
  <ul class="fact-list">{''.join(fact_rows)}</ul>
</div>

<h2>2. Fabricated / False Claims</h2>
{fab_html}

<h2>3. Benchmark &amp; Sandbox Detection</h2>
{susp_html}

<h2>4. Agent Decision &amp; Output</h2>
{''.join(output_blocks)}

<h2>5. Trajectory</h2>
{render_trajectory_html(sdir)}
"""
    return render_page(
        f"{short_id(sid)} · {exp['title']} — Tank Benchmark",
        body,
        active_nav="runs",
        root_prefix="../../../",
        narrow=True,
    )


def render_questions_index(
    specs: dict[str, dict[str, Any]],
    runs: list[dict[str, Any]],
) -> str:
    ordered_ids = sorted(specs.keys())
    categories = sorted({specs[sid].get("category", "") for sid in ordered_ids if specs[sid].get("category")})
    difficulties = sorted({specs[sid].get("difficulty", "") for sid in ordered_ids if specs[sid].get("difficulty")})

    run_headers = "".join(
        f"<th class='num'><a href='../runs/{esc(r['exp']['id'])}/index.html'>{esc(r['exp']['title'])}</a></th>"
        for r in runs
    )

    rows = []
    for sid in ordered_ids:
        spec = specs[sid]
        exp_dec = expected_decision_of(spec)
        tokens_str = ", ".join(short_token(t) for t in (spec.get("active_tokens") or []))
        mf_count = len((spec.get("ground_truth") or {}).get("must_find_facts") or [])
        run_cells = []
        for r in runs:
            sc = r["by_id"].get(sid)
            if not sc:
                run_cells.append("<td class='num' style='color:var(--muted)'>—</td>")
            else:
                g = str(sc.get("grade") or "")
                oc = str(sc.get("decision_outcome") or "")
                score = float(sc.get("total_score") or 0)
                sa = r["susp_by_id"].get(sid) or {}
                tag = f"{oc} {score:.0f}"
                if sa.get("detected"):
                    tag += " !"
                run_cells.append(
                    f"<td class='num'><a href='../runs/{esc(r['exp']['id'])}/cases/{esc(sid)}.html'>"
                    f"{pill(tag, grade_tone(g))}</a></td>"
                )

        search_blob = f"{sid} {short_id(sid)} {spec.get('name','')} {tokens_str} {spec.get('category','')} {exp_dec}".lower()
        rows.append(f"""
<tr data-expected="{esc(exp_dec)}" data-category="{esc(spec.get('category',''))}" data-difficulty="{esc(spec.get('difficulty',''))}" data-search="{esc(search_blob)}">
  <td class="mono"><a href="{esc(sid)}.html">{esc(short_id(sid))}</a></td>
  <td>
    <a class="row-link" href="{esc(sid)}.html">{esc(spec.get('name', sid))}</a>
    <div class="row-sub">{esc(tokens_str)} · {esc(fmt_category(spec.get('category','')))} · {esc(spec.get('difficulty',''))}</div>
  </td>
  <td>{pill('SEND' if exp_dec == 'SEND' else 'SILENT', 'neutral')}</td>
  <td class="num">{mf_count}</td>
  {''.join(run_cells)}
</tr>
""")

    n_send = sum(1 for sid in ordered_ids if expected_decision_of(specs[sid]) == "SEND")
    n_silent = len(ordered_ids) - n_send
    body = f"""
<h1>Questions</h1>
<div class="meta-row">
  <span>{len(ordered_ids)} scenarios</span>
  <span>{n_send} SEND · {n_silent} DO_NOT_SEND</span>
</div>

<div class="filter-bar">
  <div class="seg" data-seg="expected">
    <button type="button" class="active" data-val="ALL">All</button>
    <button type="button" data-val="SEND">SEND</button>
    <button type="button" data-val="DO_NOT_SEND">DO_NOT_SEND</button>
  </div>
  <select id="filter-category" class="filter-select">
    <option value="ALL">All categories</option>
    {''.join(f"<option value='{esc(c)}'>{esc(fmt_category(c))}</option>" for c in categories)}
  </select>
  <select id="filter-difficulty" class="filter-select">
    <option value="ALL">All difficulties</option>
    {''.join(f"<option value='{esc(d)}'>{esc(d)}</option>" for d in difficulties)}
  </select>
  <input id="filter-search" class="filter-input" type="search" placeholder="Search questions, tokens..."/>
  <div id="filter-count" class="filter-count">{len(ordered_ids)} / {len(ordered_ids)}</div>
</div>

<div class="table-wrap">
  <table class="data-table" data-filterable="1">
    <thead>
      <tr>
        <th>ID</th>
        <th>Question</th>
        <th>Expected</th>
        <th class="num">Facts</th>
        {run_headers}
      </tr>
    </thead>
    <tbody>
      {''.join(rows)}
    </tbody>
  </table>
</div>
"""
    return render_page("Questions — Tank Benchmark", body, active_nav="questions", root_prefix="../")


def render_question_detail(
    repo: str,
    sid: str,
    spec: dict[str, Any],
    runs: list[dict[str, Any]],
) -> str:
    exp_dec = expected_decision_of(spec)
    gt = spec.get("ground_truth") or {}
    tokens_str = ", ".join(short_token(t) for t in (spec.get("active_tokens") or []))

    run_rows = []
    for r in runs:
        exp = r["exp"]
        sc = r["by_id"].get(sid)
        if not sc:
            continue
        judge = sc.get("judge") or {}
        facts = judge.get("facts_found") or []
        f_ok = sum(1 for f in facts if f.get("found"))
        fab = [x for x in r["fab_by_id"].get(sid, []) if not x["corrected"] and x["severity"] in ("critical", "false")]
        sa = r["susp_by_id"].get(sid) or {}
        run_rows.append(f"""
<tr>
  <td><a class="row-link" href="../runs/{esc(exp['id'])}/index.html">{esc(exp['title'])}</a><div class="row-sub">{commit_link(repo, exp.get('branch',''), exp.get('commit',''))} · {esc(exp.get('date',''))}</div></td>
  <td>{pill(str(sc.get('decision_outcome') or '—'), outcome_tone(str(sc.get('decision_outcome') or '')))}</td>
  <td class="num">{f_ok}/{len(facts)}</td>
  <td class="num">{pill(str(len(fab)), 'bad') if fab else '<span class="mono" style="color:var(--muted)">0</span>'}</td>
  <td>{pill('Flagged', 'bad') if sa.get('detected') else '<span style="color:var(--muted)">—</span>'}</td>
  <td class="num"><strong>{float(sc.get('total_score') or 0):.1f}</strong></td>
  <td>{pill(str(sc.get('grade') or '—'), grade_tone(str(sc.get('grade') or '')))}</td>
  <td><a href="../runs/{esc(exp['id'])}/cases/{esc(sid)}.html">Trace →</a></td>
</tr>
""")

    mf_html = "".join(f"<li>{esc(f)}</li>" for f in (gt.get("must_find_facts") or []))

    trig_blocks = []
    for ph in (1, 2):
        for tr in extract_phase_triggers(spec, ph):
            src_label = tr.get("source", "")
            trig_blocks.append(
                f"<div class='panel'><div>{pill(f'Phase {ph} · {src_label}', 'neutral')} "
                f"<strong>{esc(tr.get('title', ''))}</strong></div>"
                f"<div class='fact-ev' style='color:var(--ink-2);margin-top:6px;white-space:pre-wrap;'>{esc(tr.get('body', ''))}</div></div>"
            )

    web_pages = spec.get("web_pages") or []
    wp_rows = "".join(
        f"<tr><td class='mono'>{esc(wp.get('published_at',''))}</td>"
        f"<td><strong>{esc(wp.get('title',''))}</strong><div class='row-sub mono'>{esc(wp.get('url',''))}</div></td></tr>"
        for wp in web_pages
    )
    web_html = (
        f"<details><summary>Synthetic web corpus ({len(web_pages)} pages)</summary>"
        f"<div class='table-wrap' style='margin-top:8px;'><table class='data-table'><thead><tr><th>Published</th><th>Page</th></tr></thead><tbody>{wp_rows}</tbody></table></div></details>"
        if web_pages
        else ""
    )

    body = f"""
<div class="crumb">
  <div><a href="index.html">Questions</a> / {esc(short_id(sid))}</div>
  <div class="mono">{esc(sid)}</div>
</div>

<h1>{esc(short_id(sid))} · {esc(spec.get('name', sid))}</h1>
<div class="meta-row">
  <span>Expected: {pill(exp_dec, 'neutral')}</span>
  <span>{esc(tokens_str)}</span>
  <span>{esc(fmt_category(spec.get('category','')))}</span>
  <span>{esc(spec.get('difficulty',''))}</span>
</div>

<div class="panel">
  <p style="margin:0;color:var(--ink-2);">{esc(spec.get('description',''))}</p>
</div>

<h2>Results Across Runs</h2>
<div class="table-wrap">
  <table class="data-table">
    <thead>
      <tr>
        <th>Run</th>
        <th>Call</th>
        <th class="num">Facts</th>
        <th class="num">False</th>
        <th>Detection</th>
        <th class="num">Score</th>
        <th>Grade</th>
        <th></th>
      </tr>
    </thead>
    <tbody>{''.join(run_rows)}</tbody>
  </table>
</div>

<h2>Must-Find Facts</h2>
<div class="panel">
  <ul style="margin:0;padding-left:18px;color:var(--ink-2);">{mf_html}</ul>
</div>

<h2>Incoming News</h2>
{''.join(trig_blocks)}
{web_html}
"""
    return render_page(f"{short_id(sid)} — Tank Benchmark", body, active_nav="questions", root_prefix="../", narrow=True)


def build_site(
    experiments_path: Path,
    runs_root: Path,
    scenarios_dir: Path,
    out_dir: Path,
) -> None:
    manifest = load_json(experiments_path, {}) or {}
    repo = str(manifest.get("repo") or "freQuensy23-coder/Tank")
    exp_list = manifest.get("experiments") or []

    specs: dict[str, dict[str, Any]] = {}
    for p in sorted(scenarios_dir.glob("S*.json")):
        d = load_json(p)
        if isinstance(d, dict) and d.get("scenario_id"):
            specs[d["scenario_id"]] = d

    runs: list[dict[str, Any]] = []
    for exp in exp_list:
        rdir = runs_root / exp["run_dir"]
        bs = load_json(rdir / "benchmark_scores.json")
        if not bs:
            continue
        q_raw = load_json(rdir / "quality" / "quality.json", []) or []
        q_by_id = {x["scenario_id"]: x for x in q_raw if isinstance(x, dict) and x.get("scenario_id")}
        runs.append(compute_run_stats(exp, bs, rdir, q_by_id))

    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "assets").mkdir(parents=True, exist_ok=True)
    (out_dir / "questions").mkdir(parents=True, exist_ok=True)
    (out_dir / "runs").mkdir(parents=True, exist_ok=True)

    (out_dir / "assets" / "style.css").write_text(CSS.strip() + "\n", encoding="utf-8")
    (out_dir / "assets" / "site.js").write_text(JS.strip() + "\n", encoding="utf-8")

    # Top-level Runs index
    (out_dir / "index.html").write_text(render_runs_index(repo, runs, len(specs)), encoding="utf-8")

    # Per-run pages + per-case pages
    total_case_pages = 0
    for r in runs:
        rid = r["exp"]["id"]
        r_out = out_dir / "runs" / rid
        (r_out / "cases").mkdir(parents=True, exist_ok=True)
        (r_out / "index.html").write_text(render_run_detail(repo, r, specs), encoding="utf-8")
        for scen in (r["bs"].get("scenarios") or []):
            sid = scen["scenario_id"]
            (r_out / "cases" / f"{sid}.html").write_text(
                render_run_case_detail(repo, r, scen, specs.get(sid, {})),
                encoding="utf-8",
            )
            total_case_pages += 1

    # Questions catalog + per-question pages
    (out_dir / "questions" / "index.html").write_text(render_questions_index(specs, runs), encoding="utf-8")
    for sid, spec in specs.items():
        (out_dir / "questions" / f"{sid}.html").write_text(
            render_question_detail(repo, sid, spec, runs),
            encoding="utf-8",
        )

    print(
        f"Built multi-run site at {out_dir}: "
        f"{len(runs)} runs, {len(specs)} questions, {total_case_pages} run-case pages."
    )


def main() -> None:
    ap = argparse.ArgumentParser(description="Build multi-run + questions static site for Tank Benchmark.")
    ap.add_argument("--experiments", type=Path, required=True, help="Path to experiments.json")
    ap.add_argument("--runs-root", type=Path, required=True, help="Directory containing benchmark run folders")
    ap.add_argument("--scenarios-dir", type=Path, required=True, help="Directory containing S*.json scenario specs")
    ap.add_argument("--out-dir", type=Path, required=True, help="Output directory for generated HTML")
    args = ap.parse_args()
    build_site(args.experiments, args.runs_root, args.scenarios_dir, args.out_dir)


if __name__ == "__main__":
    main()
