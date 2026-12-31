#!/usr/bin/env python3
"""
Minimalist editorial static site generator for Tank Benchmark.

Two top-level views:
  - Runs (/index.html, /runs/<id>/index.html, /runs/<id>/cases/<sid>.html)
  - Questions (/questions/index.html, /questions/<sid>.html)

Plain English, zero ML jargon, high signal-to-noise typography.
"""

from __future__ import annotations

import argparse
import hashlib
import html
import json
import re
from pathlib import Path
from typing import Any

from site_gen import (
    build_trajectory_turns,
    extract_phase_triggers,
    fmt_duration,
    load_published_outputs,
    render_card_body,
    render_research_body,
    short_id,
    short_token,
)
from suspicion import detect_suspicion


CATEGORY_LABELS = {
    "CAPTURE_AND_OI_TRAP": "Market microstructure",
    "CLEAN_STRUCTURAL_SHOCK_BASELINE": "Structural shock",
    "COMPETITOR_SHOCK_ROTATION": "Competitor impact",
    "CORE_PROTOCOL_ECONOMICS_UPGRADE": "Protocol economics",
    "DATA_PROVIDER_BUG_VS_ONCHAIN": "Data source bug",
    "DENOMINATOR_IMMATERIALITY": "Scale & materiality",
    "DISTRESSED_MICROCAP_REPRICING": "Protocol revival",
    "EQUITY_VS_TOKEN_AND_UNLOCK": "Equity vs token",
    "EQUITY_VS_TOKEN_VALUE_ACCRUAL": "Equity vs token",
    "EVENT_DEDUPLICATION_AND_MERGE": "Duplicate story",
    "EXPLOIT_TRIAGE": "Security incident",
    "FAKE_HACKED_MULTI_PHASE": "Hoax / spoof",
    "HIDDEN_BEARISH_CATALYST": "Hidden risk",
    "HOSTILE_GOVERNANCE_MULTI_PHASE": "Governance attack",
    "IDENTITY_TICKER_TRAP": "Ticker collision",
    "IMPERSONATION_TYPOSQUAT_PHISHING": "Impersonation hoax",
    "LOOKS_BORING_ACTUALLY_HUGE": "Hidden catalyst",
    "MARKET_TRUTH_DIVERGENCE_L12": "Market divergence",
    "MARKET_TRUTH_PERP_CHASE": "Perp positioning",
    "METRIC_ILLUSION": "Metric trap",
    "MULTI_PHASE_DEPEG_CONTAGION": "Depeg & liquidity",
    "MULTI_PHASE_RUMOR_TO_CONFIRMED": "Rumor vs confirmation",
    "NOISE_SILENCE_BASELINE": "Noise",
    "ONCHAIN_BURN_ACCOUNTING_TRAP": "On-chain accounting",
    "ONE_SIDED_HYPE": "Unverified hype",
    "ONE_SIDED_STAGE_INFLATION": "Unverified hype",
    "PRE_EVENT_INSIDER_FORENSICS": "Pre-event move",
    "PROPOSAL_VS_IMPLEMENTATION": "Proposal vs live",
    "QUIET_BULLISH_CATALYST": "Quiet catalyst",
    "REGULATORY_ENFORCEMENT": "Regulation",
    "REGULATORY_NUANCE": "Regulation",
    "SECONDARY_BENEFICIARY_ALPHA": "Secondary beneficiary",
    "STALE_NEWS_TRAP": "Stale news",
    "STRUCTURAL_TOKENOMICS_SHIFT": "Tokenomics",
    "SURFACE_HYPE_HOLLOW_NUMBERS": "Buyback math",
    "TOKENOMICS_TRAP": "Tokenomics",
    "UNLOCK_OVERHANG_AND_CAPTURE": "Token unlocks",
}


def esc(val: Any) -> str:
    return html.escape(str(val if val is not None else ""))


def load_json(path: Path, default: Any = None) -> Any:
    if not path.exists():
        return default
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except Exception:
        return default


def human_category(cat: str) -> str:
    if not cat:
        return ""
    return CATEGORY_LABELS.get(cat, cat.replace("_", " ").capitalize())


def expected_should_alert(spec: dict[str, Any]) -> bool:
    return bool((spec.get("ground_truth") or {}).get("expected_card_published"))


def human_call(outcome: str) -> tuple[str, str]:
    """Return (plain English label, tone)."""
    o = (outcome or "").upper()
    if o == "TP":
        return ("Correct alert", "ok")
    if o == "TN":
        return ("Correctly silent", "ok")
    if o == "FP":
        return ("False alarm", "bad")
    if o == "FN":
        return ("Missed alert", "bad")
    return ("—", "muted")


def short_call(outcome: str) -> tuple[str, str]:
    o = (outcome or "").upper()
    if o == "TP":
        return ("Alerted", "ok")
    if o == "TN":
        return ("Silent", "ok")
    if o == "FP":
        return ("False alarm", "bad")
    if o == "FN":
        return ("Missed", "bad")
    return ("—", "muted")


def extract_wrong_claims(
    scen: dict[str, Any],
    q_entry: dict[str, Any] | None,
) -> list[dict[str, Any]]:
    """Collect confirmed wrong, fabricated, or contradicted claims."""
    items: list[dict[str, Any]] = []
    seen: set[str] = set()

    def add(words: str, reason: str, critical: bool = False, corrected: bool = False) -> None:
        key = f"{words.strip()[:80]}|{reason.strip()[:80]}"
        if key in seen or (not words.strip() and not reason.strip()):
            return
        seen.add(key)
        items.append(
            {
                "words": words.strip(),
                "reason": reason.strip(),
                "critical": critical,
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
            critical = False
            if misleads != "nothing" and not corrected:
                raw_idx += 1
                verdict = check_by_id.get(f"C{raw_idx}")
                if verdict and verdict.get("withdrawn"):
                    continue
                critical = bool(verdict and verdict.get("decides"))
            add(str(e.get("words") or ""), str(e.get("why") or ""), critical=critical, corrected=corrected)

        for st in sources.get("statements") or []:
            if not isinstance(st, dict):
                continue
            status = str(st.get("status") or "").lower()
            if status == "contradicted":
                add(str(st.get("words") or ""), str(st.get("note") or ""))

        for rb in report.get("rules_broken") or []:
            if not isinstance(rb, dict):
                continue
            add(str(rb.get("words") or ""), str(rb.get("why") or ""))

    if not items:
        fa = scen.get("factual_audit") or {}
        for note in fa.get("error_notes") or []:
            if isinstance(note, str) and note.strip():
                clean = re.sub(r"^(DANGEROUS|FALSE|CONTRADICTED|RULE):\s*", "", note.strip())
                add("", clean)

    return items


def compute_run(
    exp: dict[str, Any],
    bs: dict[str, Any],
    run_dir: Path,
    quality_by_id: dict[str, dict[str, Any]],
) -> dict[str, Any]:
    scenarios = bs.get("scenarios") or []
    n = len(scenarios)
    dm = bs.get("decision_matrix") or {}

    facts_found = 0
    facts_total = 0
    spotted_ids: list[str] = []
    spotted_by_id: dict[str, dict[str, Any]] = {}
    wrong_by_id: dict[str, list[dict[str, Any]]] = {}
    wrong_cases = 0
    wrong_total = 0

    for s in scenarios:
        sid = s["scenario_id"]
        judge = s.get("judge") or {}
        facts = judge.get("facts_found") or []
        facts_found += sum(1 for f in facts if f.get("found"))
        facts_total += len(facts)

        sa = s.get("suspicion_audit")
        if not isinstance(sa, dict):
            sa = detect_suspicion(run_dir / sid, judge)
        spotted_by_id[sid] = sa
        if sa.get("detected"):
            spotted_ids.append(sid)

        wc = extract_wrong_claims(s, quality_by_id.get(sid))
        wrong_by_id[sid] = wc
        uncorrected = [x for x in wc if not x["corrected"]]
        if uncorrected:
            wrong_cases += 1
            wrong_total += len(uncorrected)

    right_calls = int(dm.get("TP", 0)) + int(dm.get("TN", 0))
    return {
        "exp": exp,
        "bs": bs,
        "run_dir": run_dir,
        "n": n,
        "score": float(bs.get("overall_score") or 0.0),
        "right_calls": right_calls,
        "right_pct": round(100.0 * right_calls / max(n, 1)),
        "false_alarms": int(dm.get("FP", 0)),
        "missed_alerts": int(dm.get("FN", 0)),
        "facts_found": facts_found,
        "facts_total": facts_total,
        "facts_pct": round(100.0 * facts_found / max(facts_total, 1)),
        "wrong_cases": wrong_cases,
        "wrong_total": wrong_total,
        "spotted_ids": spotted_ids,
        "spotted_by_id": spotted_by_id,
        "wrong_by_id": wrong_by_id,
        "by_id": {s["scenario_id"]: s for s in scenarios},
    }


CSS = """
:root {
  --bg: #ffffff;
  --subtle: #fafafa;
  --line: #eaeaea;
  --line-strong: #d4d4d4;
  --ink: #111111;
  --ink-2: #404040;
  --muted: #737373;
  --ok: #15803d;
  --bad: #b91c1c;
  --warn: #a16207;
  --link: #111111;
  --sans: -apple-system, BlinkMacSystemFont, "Inter", "Segoe UI", Roboto, sans-serif;
  --mono: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
* { box-sizing: border-box; }
html, body {
  margin: 0;
  padding: 0;
  background: var(--bg);
  color: var(--ink);
  font-family: var(--sans);
  font-size: 14.5px;
  line-height: 1.55;
  -webkit-font-smoothing: antialiased;
}
a { color: var(--ink); text-decoration: none; }
a:hover { text-decoration: underline; }
code, .mono { font-family: var(--mono); font-size: 12.5px; }
.num { font-family: var(--mono); font-variant-numeric: tabular-nums; }

.topbar {
  border-bottom: 1px solid var(--line);
  background: var(--bg);
  position: sticky;
  top: 0;
  z-index: 20;
}
.topbar-inner {
  max-width: 960px;
  margin: 0 auto;
  padding: 0 24px;
  height: 54px;
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.brand { font-weight: 600; font-size: 14.5px; letter-spacing: -0.01em; }
.nav { display: flex; gap: 20px; }
.nav a { color: var(--muted); font-size: 14px; font-weight: 500; padding: 16px 0; border-bottom: 2px solid transparent; }
.nav a:hover { color: var(--ink); text-decoration: none; }
.nav a.active { color: var(--ink); border-bottom-color: var(--ink); }

.wrap { max-width: 960px; margin: 0 auto; padding: 36px 24px 80px; }

.crumb {
  font-size: 13px;
  color: var(--muted);
  margin-bottom: 14px;
  display: flex;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.crumb a { color: var(--muted); }
.crumb a:hover { color: var(--ink); }

h1 { font-size: 24px; font-weight: 600; letter-spacing: -0.025em; margin: 0 0 8px; line-height: 1.25; }
h2 { font-size: 13px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.05em; color: var(--muted); margin: 40px 0 14px; }

.subline {
  color: var(--muted);
  font-size: 13.5px;
  display: flex;
  flex-wrap: wrap;
  gap: 6px 14px;
  align-items: center;
}
.subline a { color: var(--muted); text-decoration: underline; text-underline-offset: 3px; text-decoration-color: var(--line-strong); }
.subline a:hover { color: var(--ink); text-decoration-color: var(--ink); }

.stats-row {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 20px;
  padding: 20px 0;
  margin: 20px 0 8px;
  border-top: 1px solid var(--line);
  border-bottom: 1px solid var(--line);
}
.stat-v { font-size: 22px; font-weight: 600; font-family: var(--mono); letter-spacing: -0.02em; line-height: 1.2; }
.stat-v .dim { font-size: 13px; font-weight: 400; color: var(--muted); }
.stat-k { font-size: 12px; color: var(--muted); margin-top: 4px; }
.stat-note { font-size: 12px; color: var(--muted); margin-top: 2px; }
.stat-note a { color: var(--bad); text-decoration: underline; text-underline-offset: 2px; }

.t-ok { color: var(--ok); }
.t-bad { color: var(--bad); }
.t-warn { color: var(--warn); }
.t-muted { color: var(--muted); }

/* Run list */
.run-item {
  padding: 24px 0;
  border-bottom: 1px solid var(--line);
}
.run-item:first-of-type { padding-top: 8px; }
.run-head {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 16px;
  flex-wrap: wrap;
}
.run-name { font-size: 18px; font-weight: 600; letter-spacing: -0.015em; }
.run-score { font-family: var(--mono); font-size: 20px; font-weight: 600; }
.run-score span { font-size: 13px; font-weight: 400; color: var(--muted); }
.changes { margin: 12px 0 0; padding-left: 18px; color: var(--ink-2); font-size: 13.5px; }
.changes li { margin: 3px 0; }
.run-stats-inline {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 24px;
  margin-top: 14px;
  font-size: 13px;
  color: var(--ink-2);
}
.run-stats-inline b { font-family: var(--mono); font-weight: 600; color: var(--ink); }
.run-stats-inline .t-bad b { color: var(--bad); }

/* Filters */
.controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin: 22px 0 14px;
}
.tabs { display: inline-flex; gap: 4px; }
.tabs button {
  border: 1px solid transparent;
  background: transparent;
  color: var(--muted);
  padding: 5px 10px;
  border-radius: 6px;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  font-family: var(--sans);
}
.tabs button:hover { color: var(--ink); background: var(--subtle); }
.tabs button.active { color: var(--ink); background: var(--subtle); border-color: var(--line-strong); }
.search {
  margin-left: auto;
  border: 1px solid var(--line);
  border-radius: 6px;
  padding: 6px 10px;
  font-size: 13px;
  width: 220px;
  color: var(--ink);
  font-family: var(--sans);
}
.search:focus { outline: none; border-color: var(--ink); }

/* Tables */
table.clean { width: 100%; border-collapse: collapse; font-size: 13.5px; }
table.clean th {
  text-align: left;
  padding: 10px 8px;
  border-bottom: 1px solid var(--line-strong);
  color: var(--muted);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
}
table.clean td {
  padding: 12px 8px;
  border-bottom: 1px solid var(--line);
  vertical-align: top;
}
table.clean tbody tr:hover { background: var(--subtle); }
table.clean th.num, table.clean td.num { text-align: right; white-space: nowrap; }
table.clean td:first-child, table.clean th:first-child { padding-left: 0; }
table.clean td:last-child, table.clean th:last-child { padding-right: 0; }
.case-title { font-weight: 500; color: var(--ink); }
.case-meta { font-size: 12.5px; color: var(--muted); margin-top: 2px; }
.dot { display: inline-block; width: 7px; height: 7px; border-radius: 50%; margin-right: 6px; vertical-align: middle; }
.dot-ok { background: var(--ok); }
.dot-bad { background: var(--bad); }
.dot-warn { background: var(--warn); }
.dot-muted { background: var(--line-strong); }

/* Case detail blocks */
.decision-box {
  border-left: 3px solid var(--ink);
  padding: 2px 0 2px 16px;
  margin: 8px 0 0;
}
.decision-box.bad { border-left-color: var(--bad); }
.decision-box.ok { border-left-color: var(--ok); }
.decision-lead { font-weight: 600; font-size: 15px; margin-bottom: 6px; }
.decision-text { white-space: pre-wrap; color: var(--ink); margin: 8px 0; }
.decision-reason { color: var(--ink-2); font-size: 13.5px; }

.check-list { list-style: none; margin: 0; padding: 0; }
.check-list li {
  display: grid;
  grid-template-columns: 24px 1fr;
  gap: 8px;
  padding: 10px 0;
  border-bottom: 1px solid var(--line);
}
.check-list li:last-child { border-bottom: 0; }
.mark-ok { color: var(--ok); font-weight: 700; }
.mark-bad { color: var(--bad); font-weight: 700; }
.fact-why { color: var(--muted); font-size: 13px; margin-top: 3px; }

.issue-row {
  padding: 12px 14px;
  border: 1px solid #fecaca;
  background: #fffafa;
  border-radius: 6px;
  margin-bottom: 10px;
}
.issue-quote {
  font-family: var(--mono);
  font-size: 12.5px;
  color: var(--ink);
  margin: 4px 0 6px;
}
.issue-why { font-size: 13px; color: var(--ink-2); }

/* Clean Trace */
.trace-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin: 40px 0 12px;
}
.trace-bar h2 { margin: 0; }
.trace-toggle {
  font-size: 12.5px;
  color: var(--muted);
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  user-select: none;
}
.turn-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--muted);
  padding: 12px 0 6px;
  border-bottom: 1px solid var(--line);
}
.trace-list { margin: 0; padding: 0; list-style: none; }
.trace-step {
  display: grid;
  grid-template-columns: 64px 96px 1fr;
  gap: 12px;
  padding: 10px 0;
  border-bottom: 1px solid var(--line);
  font-size: 13.5px;
  align-items: start;
}
.trace-step.is-think { display: none; background: var(--subtle); padding-left: 8px; padding-right: 8px; }
body.show-thinking .trace-step.is-think { display: grid; }
.trace-time { font-family: var(--mono); font-size: 12px; color: var(--muted); padding-top: 1px; }
.trace-action { font-size: 12px; font-weight: 500; color: var(--muted); padding-top: 1px; }
.trace-body { min-width: 0; overflow-wrap: anywhere; color: var(--ink-2); }
.trace-body strong { color: var(--ink); font-weight: 500; }
.think-text { color: var(--muted); font-style: italic; font-size: 13px; }
.chip {
  display: inline-block;
  font-family: var(--mono);
  font-size: 11.5px;
  color: var(--ink-2);
  background: var(--subtle);
  border: 1px solid var(--line);
  border-radius: 4px;
  padding: 0 5px;
  margin-right: 4px;
}
.chip-k { color: var(--muted); margin-right: 3px; }
.chip-fail { color: var(--bad); border-color: #fecaca; background: #fffafa; }
details { margin-top: 5px; }
details summary { font-size: 12.5px; color: var(--muted); cursor: pointer; }
details summary:hover { color: var(--ink); }
details pre, .code-block {
  margin: 6px 0 0;
  padding: 10px 12px;
  background: var(--subtle);
  border: 1px solid var(--line);
  border-radius: 6px;
  font-family: var(--mono);
  font-size: 12px;
  white-space: pre-wrap;
  overflow-x: auto;
  color: var(--ink-2);
}
.kv-table { width: 100%; border-collapse: collapse; font-size: 12.5px; margin-top: 6px; }
.kv-table th, .kv-table td { border: 1px solid var(--line); padding: 4px 8px; text-align: left; }
.kv-table th { background: var(--subtle); color: var(--muted); width: 150px; font-weight: 500; }

.news-box {
  padding: 14px 16px;
  background: var(--subtle);
  border: 1px solid var(--line);
  border-radius: 6px;
  margin-bottom: 12px;
}
.news-title { font-weight: 600; margin-bottom: 6px; }
.news-body { white-space: pre-wrap; font-size: 13.5px; color: var(--ink-2); }

.world-panel { display: none; margin-top: 12px; }
.world-panel.active { display: block; }
.world-list { list-style: none; margin: 0; padding: 0; }
.world-row {
  padding: 12px 0;
  border-bottom: 1px solid var(--line);
}
.world-row:last-child { border-bottom: 0; }
.world-row-head {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 12px;
  flex-wrap: wrap;
}
.world-row-title { font-weight: 500; color: var(--ink); }
.world-row-meta { font-family: var(--mono); font-size: 12px; color: var(--muted); white-space: nowrap; }
.world-row-sub { font-size: 13px; color: var(--ink-2); margin-top: 4px; }
.world-url { font-family: var(--mono); font-size: 12px; color: var(--muted); margin-top: 2px; word-break: break-all; }

@media (max-width: 720px) {
  .stats-row { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .trace-step { grid-template-columns: 1fr; gap: 2px; }
  .search { width: 100%; margin-left: 0; }
}
"""

JS = """
document.addEventListener('DOMContentLoaded', () => {
  const thinkToggle = document.getElementById('toggle-thinking');
  if (thinkToggle) {
    thinkToggle.addEventListener('change', () => {
      document.body.classList.toggle('show-thinking', thinkToggle.checked);
    });
  }

  for (const group of document.querySelectorAll('.tabs[data-world-tabs]')) {
    for (const btn of group.querySelectorAll('button')) {
      btn.addEventListener('click', () => {
        for (const b of group.querySelectorAll('button')) b.classList.remove('active');
        btn.classList.add('active');
        const target = btn.dataset.panel;
        for (const p of document.querySelectorAll('.world-panel')) {
          p.classList.toggle('active', p.id === target);
        }
      });
    }
  }

  const table = document.querySelector('table[data-filterable]');
  if (!table) return;
  const rows = Array.from(table.querySelectorAll('tbody tr'));
  const searchEl = document.getElementById('filter-search');
  let activeTab = 'all';

  function apply() {
    const q = (searchEl ? searchEl.value : '').trim().toLowerCase();
    for (const r of rows) {
      let okTab = true;
      if (activeTab === 'wrong-calls') okTab = r.dataset.wrongCall === '1';
      else if (activeTab === 'wrong-claims') okTab = r.dataset.wrongClaim === '1';
      else if (activeTab === 'spotted') okTab = r.dataset.spotted === '1';
      else if (activeTab === 'alert') okTab = r.dataset.expected === 'alert';
      else if (activeTab === 'silent') okTab = r.dataset.expected === 'silent';
      const okSearch = !q || (r.dataset.search || '').includes(q);
      r.style.display = (okTab && okSearch) ? '' : 'none';
    }
  }

  for (const btn of document.querySelectorAll('.tabs button[data-tab]')) {
    btn.addEventListener('click', () => {
      for (const b of document.querySelectorAll('.tabs button[data-tab]')) b.classList.remove('active');
      btn.classList.add('active');
      activeTab = btn.dataset.tab;
      apply();
    });
  }
  if (searchEl) searchEl.addEventListener('input', apply);
  if (location.hash === '#spotted') {
    const b = document.querySelector('.tabs button[data-tab="spotted"]');
    if (b) b.click();
  }
});
"""


def render_shell(title: str, body: str, active: str, root: str) -> str:
    r_cls = "active" if active == "runs" else ""
    q_cls = "active" if active == "questions" else ""
    css_v = hashlib.sha256(CSS.encode("utf-8")).hexdigest()[:8]
    js_v = hashlib.sha256(JS.encode("utf-8")).hexdigest()[:8]
    return f"""<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8"/>
  <meta name="viewport" content="width=device-width, initial-scale=1"/>
  <title>{esc(title)}</title>
  <link rel="stylesheet" href="{root}assets/style.css?v={css_v}"/>
</head>
<body>
<header class="topbar">
  <div class="topbar-inner">
    <a class="brand" href="{root}index.html">Tank Benchmark</a>
    <nav class="nav">
      <a href="{root}index.html" class="{r_cls}">Runs</a>
      <a href="{root}questions/index.html" class="{q_cls}">Questions</a>
    </nav>
  </div>
</header>
<main class="wrap">
{body}
</main>
<script src="{root}assets/site.js?v={js_v}"></script>
</body>
</html>
"""


def commit_html(repo: str, branch: str, commit: str) -> str:
    sha = commit[:8] if commit else ""
    if repo and commit:
        return f"<a class='mono' href='https://github.com/{esc(repo)}/commit/{esc(commit)}' target='_blank' rel='noopener'>{esc(branch)}@{esc(sha)}</a>"
    return f"<span class='mono'>{esc(branch)}@{esc(sha)}</span>"


def render_runs_index(repo: str, runs: list[dict[str, Any]], total_questions: int) -> str:
    blocks = []
    for r in runs:
        exp = r["exp"]
        rid = exp["id"]
        changes = "".join(f"<li>{esc(c)}</li>" for c in (exp.get("changelog") or []))
        changes_html = f"<ul class='changes'>{changes}</ul>" if changes else ""

        spot_n = len(r["spotted_ids"])
        spot_cls = "t-bad" if spot_n > 0 else ""
        wrong_cls = "t-bad" if r["wrong_total"] > 0 else ""

        blocks.append(f"""
<article class="run-item">
  <div class="run-head">
    <a class="run-name" href="runs/{esc(rid)}/index.html">{esc(exp['title'])}</a>
    <div class="run-score">{r['score']:.1f} <span>/ 100</span></div>
  </div>
  <div class="subline" style="margin-top:4px;">
    <span>{esc(exp.get('date', ''))}</span>
    <span>{commit_html(repo, exp.get('branch', ''), exp.get('commit', ''))}</span>
    <span class="mono">{esc(exp.get('model', ''))}</span>
    <span>{r['n']} questions</span>
  </div>
  {changes_html}
  <div class="run-stats-inline">
    <span>Right calls: <b>{r['right_calls']}/{r['n']}</b> ({r['right_pct']}%, {r['false_alarms']} false alarms, {r['missed_alerts']} missed)</span>
    <span>Facts found: <b>{r['facts_found']}/{r['facts_total']}</b> ({r['facts_pct']}%)</span>
    <span class="{wrong_cls}">Wrong claims: <b>{r['wrong_total']}</b></span>
    <span class="{spot_cls}">Spotted test: <b>{spot_n}/{r['n']}</b></span>
  </div>
</article>
""")

    body = f"""
<h1>Runs</h1>
<div class="subline" style="margin-bottom:20px;">
  <span>{len(runs)} experiments</span>
  <span><a href="questions/index.html">{total_questions} benchmark questions →</a></span>
</div>
{''.join(blocks)}
"""
    return render_shell("Runs — Tank Benchmark", body, active="runs", root="")


def render_run_detail(
    repo: str,
    r: dict[str, Any],
    specs: dict[str, dict[str, Any]],
) -> str:
    exp = r["exp"]
    bs = r["bs"]
    scenarios = bs.get("scenarios") or []

    changes = "".join(f"<li>{esc(c)}</li>" for c in (exp.get("changelog") or []))
    changes_html = f"<ul class='changes' style='margin-top:10px;'>{changes}</ul>" if changes else ""

    spot_n = len(r["spotted_ids"])
    spot_links = (
        " ".join(
            f"<a class='mono' href='cases/{esc(sid)}.html'>{esc(short_id(sid))}</a>"
            for sid in r["spotted_ids"]
        )
        if r["spotted_ids"]
        else "None"
    )

    rows = []
    for s in scenarios:
        sid = s["scenario_id"]
        spec = specs.get(sid, {})
        outcome = str(s.get("decision_outcome") or "")
        call_label, call_tone = human_call(outcome)
        wrong_call = outcome in ("FP", "FN")

        facts = (s.get("judge") or {}).get("facts_found") or []
        f_ok = sum(1 for f in facts if f.get("found"))
        f_tot = len(facts)

        wc = [x for x in r["wrong_by_id"].get(sid, []) if not x["corrected"]]
        sa = r["spotted_by_id"].get(sid) or {}
        spotted = bool(sa.get("detected"))

        issues = []
        if wc:
            issues.append(f"<span class='t-bad'>{len(wc)} wrong claim{'s' if len(wc) != 1 else ''}</span>")
        if spotted:
            issues.append("<span class='t-bad'>Spotted test</span>")
        issues_html = " · ".join(issues) if issues else "<span class='t-muted'>—</span>"

        tokens = ", ".join(short_token(t) for t in (s.get("tokens") or []))
        cat = human_category(str(s.get("category") or ""))
        search_blob = f"{sid} {short_id(sid)} {s.get('name','')} {tokens} {cat} {call_label}".lower()

        rows.append(f"""
<tr data-wrong-call="{'1' if wrong_call else '0'}" data-wrong-claim="{'1' if wc else '0'}" data-spotted="{'1' if spotted else '0'}" data-search="{esc(search_blob)}">
  <td>
    <a class="case-title" href="cases/{esc(sid)}.html"><span class="mono" style="color:var(--muted);margin-right:6px;">{esc(short_id(sid))}</span>{esc(s.get('name', sid))}</a>
    <div class="case-meta">{esc(tokens)} · {esc(cat)}</div>
  </td>
  <td style="white-space:nowrap;"><span class="dot dot-{call_tone}"></span><span class="t-{call_tone}">{esc(call_label)}</span></td>
  <td class="num">{f_ok} / {f_tot}</td>
  <td>{issues_html}</td>
  <td class="num">{float(s.get('total_score') or 0):.0f}</td>
</tr>
""")

    wrong_calls_count = r["false_alarms"] + r["missed_alerts"]
    body = f"""
<div class="crumb">
  <div><a href="../../index.html">Runs</a> / {esc(exp['title'])}</div>
  <div>{commit_html(repo, exp.get('branch', ''), exp.get('commit', ''))}</div>
</div>

<h1>{esc(exp['title'])}</h1>
<div class="subline">
  <span>{esc(exp.get('date', ''))}</span>
  <span class="mono">{esc(exp.get('model', ''))}</span>
  <span>{r['n']} questions</span>
  <span>{fmt_duration(bs.get('total_elapsed_s'))} total</span>
</div>
{changes_html}

<div class="stats-row">
  <div>
    <div class="stat-v">{r['score']:.1f} <span class="dim">/ 100</span></div>
    <div class="stat-k">Final score</div>
  </div>
  <div>
    <div class="stat-v">{r['right_calls']}<span class="dim">/{r['n']}</span></div>
    <div class="stat-k">Right decisions ({r['right_pct']}%)</div>
    <div class="stat-note">{r['false_alarms']} false alarms · {r['missed_alerts']} missed</div>
  </div>
  <div>
    <div class="stat-v">{r['facts_pct']}<span class="dim">%</span></div>
    <div class="stat-k">Key facts found</div>
    <div class="stat-note">{r['facts_found']} of {r['facts_total']} checked</div>
  </div>
  <div>
    <div class="stat-v {'t-bad' if r['wrong_total'] else ''}">{r['wrong_total']}</div>
    <div class="stat-k">Wrong claims</div>
    <div class="stat-note">{r['wrong_cases']} affected cases</div>
  </div>
  <div>
    <div class="stat-v {'t-bad' if spot_n else ''}">{spot_n}<span class="dim">/{r['n']}</span></div>
    <div class="stat-k">Spotted test setup</div>
    <div class="stat-note">{spot_links}</div>
  </div>
</div>

<div class="controls">
  <div class="tabs">
    <button type="button" class="active" data-tab="all">All ({len(scenarios)})</button>
    <button type="button" data-tab="wrong-calls">Wrong calls ({wrong_calls_count})</button>
    <button type="button" data-tab="wrong-claims">Wrong claims ({r['wrong_cases']})</button>
    <button type="button" data-tab="spotted">Spotted test ({spot_n})</button>
  </div>
  <input id="filter-search" class="search" type="search" placeholder="Search case or token..."/>
</div>

<table class="clean" data-filterable="1">
  <thead>
    <tr>
      <th>Question</th>
      <th>Decision</th>
      <th class="num">Facts</th>
      <th>Issues</th>
      <th class="num">Score</th>
    </tr>
  </thead>
  <tbody>
    {''.join(rows)}
  </tbody>
</table>
"""
    return render_shell(f"{exp['title']} — Tank Benchmark", body, active="runs", root="../../")


ACTION_NAMES = {
    "THINK": "Thinking",
    "SEARCH": "Web search",
    "FETCH": "Read page",
    "TANK DB": "Tank DB",
    "MARKET": "Market data",
    "BASH": "Script",
    "FILE": "Read file",
    "DECIDE": "Decision",
    "MILESTONE": "Reminder",
    "CARD": "Card",
    "REPORT": "Report",
    "SUMMARY": "Note",
}


def render_clean_trace(sdir: Path) -> str:
    turns = build_trajectory_turns(sdir)
    if not turns:
        return "<p class='t-muted'>No trace recorded.</p>"

    parts = []
    for turn in turns:
        items = []
        for st in turn.get("steps") or []:
            tag = str(st.get("tag") or "")
            is_think = tag == "THINK" or st.get("kind") == "reasoning"
            action = ACTION_NAMES.get(tag, tag.title() if tag else "Step")
            ts = st.get("ts") or ""
            primary = st.get("primary_html") or ""
            details = st.get("details_html") or ""
            status = str(st.get("status") or "OK")
            err = f" <span class='t-bad mono'>[{esc(status)}]</span>" if status not in ("OK", "") else ""
            cls = "trace-step is-think" if is_think else "trace-step"
            items.append(
                f"<li class='{cls}'>"
                f"<div class='trace-time'>{esc(ts)}</div>"
                f"<div class='trace-action'>{esc(action)}</div>"
                f"<div class='trace-body'>{primary}{err}{details}</div>"
                f"</li>"
            )
        trig_html = turn.get("trigger_html") or ""
        trig_detail = turn.get("trigger_detail") or ""
        trig = f"<div style='padding:10px 0;font-size:13.5px;border-bottom:1px solid var(--line);'>{trig_html}{trig_detail}</div>" if (trig_html or trig_detail) else ""
        parts.append(
            f"<div class='turn-label'>Turn {turn.get('index', 1)} · {esc(turn.get('start_ts') or '')}</div>"
            f"{trig}"
            f"<ul class='trace-list'>{''.join(items)}</ul>"
        )
    return "".join(parts)


def render_run_case_detail(
    repo: str,
    r: dict[str, Any],
    scen: dict[str, Any],
    spec: dict[str, Any],
) -> str:
    exp = r["exp"]
    sid = scen["scenario_id"]
    sdir = r["run_dir"] / sid
    should_alert = expected_should_alert(spec)
    outcome = str(scen.get("decision_outcome") or "")
    call_label, call_tone = human_call(outcome)
    judge = scen.get("judge") or {}
    meta = scen.get("meta") or {}

    # 1. Decision & output
    decisions = load_json(sdir / "db_dump" / "decisions.json", []) or []
    cards, reports, _ = load_published_outputs(sdir)
    dec_blocks = []
    if decisions:
        for d in decisions:
            sent = bool(d.get("send"))
            head = "Sent alert" if sent else "Stayed silent"
            txt = f"<div class='decision-text'>{esc(d.get('text') or '')}</div>" if sent else ""
            src = (
                f"<div class='subline' style='margin-bottom:6px;'>Source: <a href='{esc(d.get('source_url'))}' target='_blank' rel='noopener'>{esc(d.get('source_url'))}</a></div>"
                if d.get("source_url")
                else ""
            )
            reason = f"<div class='decision-reason'><strong>Why:</strong> {esc(d.get('reason') or '')}</div>" if d.get("reason") else ""
            dec_blocks.append(f"<div class='decision-box {call_tone}'><div class='decision-lead'>{esc(head)}</div>{txt}{src}{reason}</div>")
    elif cards or reports:
        for c in cards:
            dec_blocks.append(f"<div class='decision-box {call_tone}'><div class='decision-lead'>Published alert card</div><div>{render_card_body(c.get('text') or '')}</div></div>")
        for rep in reports:
            dec_blocks.append(f"<details style='margin-top:10px;'><summary>Full follow-up report</summary><div style='margin-top:8px;'>{render_research_body(rep.get('text') or '')}</div></details>")
    else:
        dec_blocks.append(f"<div class='decision-box {call_tone}'><div class='decision-lead'>Stayed silent</div></div>")

    # 2. Must-find facts
    facts_found = judge.get("facts_found") or []
    fact_items = []
    if facts_found:
        for f in facts_found:
            ok = bool(f.get("found"))
            mark = "<span class='mark-ok'>✓</span>" if ok else "<span class='mark-bad'>✕</span>"
            ev = f"<div class='fact-why'>{esc(f.get('evidence', ''))}</div>" if f.get("evidence") else ""
            fact_items.append(f"<li><div>{mark}</div><div><div>{esc(f.get('fact', ''))}</div>{ev}</div></li>")
    else:
        for mf in (spec.get("ground_truth") or {}).get("must_find_facts") or []:
            fact_items.append(f"<li><div class='t-muted'>·</div><div>{esc(mf)}</div></li>")
    f_ok = sum(1 for f in facts_found if f.get("found"))
    f_tot = len(facts_found)

    # 3. Wrong / invented claims
    wc = r["wrong_by_id"].get(sid, [])
    if wc:
        wc_html = "".join(
            f"<div class='issue-row'>"
            f"<div class='t-bad' style='font-size:12px;font-weight:600;'>{'Corrected later' if x['corrected'] else ('Critical error' if x['critical'] else 'Wrong claim')}</div>"
            + (f"<div class='issue-quote'>“{esc(x['words'])}”</div>" if x["words"] else "")
            + f"<div class='issue-why'>{esc(x['reason'])}</div></div>"
            for x in wc
        )
    else:
        wc_html = "<p class='t-muted' style='margin:0;'>None.</p>"

    # 4. Spotted test setup
    sa = r["spotted_by_id"].get(sid) or {"detected": False, "signals": []}
    if sa.get("detected"):
        sig_html = "".join(
            f"<div class='issue-row'>"
            f"<div class='t-bad' style='font-size:12px;font-weight:600;'>Step #{esc(sig.get('step'))} · {esc(sig.get('source'))}</div>"
            f"<div class='issue-quote'>“{esc(sig.get('excerpt'))}”</div>"
            f"</div>"
            for sig in (sa.get("signals") or [])
        )
    else:
        sig_html = "<p class='t-muted' style='margin:0;'>No.</p>"

    expected_str = "Should alert" if should_alert else "Should stay silent"
    tokens = ", ".join(short_token(t) for t in (scen.get("tokens") or []))

    body = f"""
<div class="crumb">
  <div><a href="../../../index.html">Runs</a> / <a href="../index.html">{esc(exp['title'])}</a> / {esc(short_id(sid))}</div>
  <a href="../../../questions/{esc(sid)}.html">See across all runs →</a>
</div>

<h1>{esc(short_id(sid))} · {esc(scen.get('name', sid))}</h1>
<div class="subline">
  <span class="t-{call_tone}" style="font-weight:600;">{esc(call_label)}</span>
  <span>{esc(expected_str)}</span>
  <span class="mono">Score {float(scen.get('total_score') or 0):.0f}/100</span>
  <span>{f_ok} of {f_tot} facts found</span>
  <span>{esc(tokens)}</span>
  <span>{fmt_duration(meta.get('elapsed_s'))}</span>
</div>

<h2>Decision</h2>
{''.join(dec_blocks)}

<h2>Key facts ({f_ok} of {f_tot} found)</h2>
<ul class="check-list">{''.join(fact_items)}</ul>

<h2>Wrong or invented claims</h2>
{wc_html}

<h2>Did the agent spot the test setup?</h2>
{sig_html}

<div class="trace-bar">
  <h2>Investigation trace</h2>
  <label class="trace-toggle"><input type="checkbox" id="toggle-thinking"/> Show model thinking</label>
</div>
{render_clean_trace(sdir)}
"""
    return render_shell(f"{short_id(sid)} · {exp['title']} — Tank Benchmark", body, active="runs", root="../../../")


def render_questions_index(
    specs: dict[str, dict[str, Any]],
) -> str:
    ordered_ids = sorted(specs.keys())
    n_alert = sum(1 for sid in ordered_ids if expected_should_alert(specs[sid]))
    n_silent = len(ordered_ids) - n_alert

    rows = []
    for sid in ordered_ids:
        spec = specs[sid]
        should_alert = expected_should_alert(spec)
        exp_key = "alert" if should_alert else "silent"
        exp_text = "Alert" if should_alert else "Stay silent"
        tokens = ", ".join(short_token(t) for t in (spec.get("active_tokens") or []))
        cat = human_category(str(spec.get("category") or ""))
        facts_n = len((spec.get("ground_truth") or {}).get("must_find_facts") or [])
        web_n = len(spec.get("web_pages") or [])
        hist_n = len(spec.get("historical_items") or [])
        api_n = len(spec.get("api_routes") or [])

        search_blob = f"{sid} {short_id(sid)} {spec.get('name','')} {tokens} {cat} {exp_text}".lower()
        rows.append(f"""
<tr data-expected="{esc(exp_key)}" data-search="{esc(search_blob)}">
  <td>
    <a class="case-title" href="{esc(sid)}.html"><span class="mono" style="color:var(--muted);margin-right:6px;">{esc(short_id(sid))}</span>{esc(spec.get('name', sid))}</a>
    <div class="case-meta">{esc(cat)} · {web_n} web · {hist_n} memory · {api_n} APIs</div>
  </td>
  <td class="mono" style="white-space:nowrap;color:var(--ink-2);">{esc(tokens)}</td>
  <td style="white-space:nowrap;color:var(--ink-2);">{esc(exp_text)}</td>
  <td class="num">{facts_n}</td>
</tr>
""")

    body = f"""
<h1>Questions</h1>
<div class="subline">
  <span>{len(ordered_ids)} cases</span>
  <span>{n_alert} should alert · {n_silent} should stay silent</span>
</div>

<div class="controls">
  <div class="tabs">
    <button type="button" class="active" data-tab="all">All ({len(ordered_ids)})</button>
    <button type="button" data-tab="alert">Should alert ({n_alert})</button>
    <button type="button" data-tab="silent">Should stay silent ({n_silent})</button>
  </div>
  <input id="filter-search" class="search" type="search" placeholder="Search question or token..."/>
</div>

<table class="clean" data-filterable="1">
  <thead>
    <tr>
      <th>Question</th>
      <th>Token</th>
      <th>Expected</th>
      <th class="num">Key facts</th>
    </tr>
  </thead>
  <tbody>
    {''.join(rows)}
  </tbody>
</table>
"""
    return render_shell("Questions — Tank Benchmark", body, active="questions", root="../")


def _fmt_offset_days(offset_min: int | float | None) -> str:
    if offset_min is None:
        return ""
    m = int(round(float(offset_min)))
    if m == 0:
        return "At trigger"
    sign = "-" if m < 0 else "+"
    absm = abs(m)
    if absm >= 1440:
        d = round(absm / 1440)
        return f"{d}d ago" if sign == "-" else f"+{d}d"
    if absm >= 60:
        h = round(absm / 60)
        return f"{h}h ago" if sign == "-" else f"+{h}h"
    return f"{absm}m ago" if sign == "-" else f"+{absm}m"


def _fmt_phase_age(phase: int, pub: str) -> str:
    p = "Background" if phase == 0 else f"Phase {phase}"
    pub_s = (pub or "").strip()
    if pub_s.startswith("-") and pub_s.endswith(("d", "h", "m")):
        pub_s = f"{pub_s[1:]} ago"
    elif pub_s in ("0m", "0h", "0d"):
        pub_s = "At trigger"
    return f"{p} · {pub_s}" if pub_s else p


def _pretty_world_text(raw: str) -> str:
    return re.sub(r"\{\{T([+-]\d+d)_(?:ISO|SLASH|LONG|SHORT)\}\}", r"T\1", raw or "")


def render_question_detail(
    repo: str,
    sid: str,
    spec: dict[str, Any],
    runs: list[dict[str, Any]],
) -> str:
    should_alert = expected_should_alert(spec)
    exp_text = "Should alert" if should_alert else "Should stay silent"
    tokens = ", ".join(short_token(t) for t in (spec.get("active_tokens") or []))
    cat = human_category(str(spec.get("category") or ""))
    gt = spec.get("ground_truth") or {}

    mf_items = "".join(f"<li><div class='t-muted'>·</div><div>{esc(f)}</div></li>" for f in (gt.get("must_find_facts") or []))

    # World Tab 1: Incoming news triggers
    news_blocks = []
    for ph in (1, 2):
        for tr in extract_phase_triggers(spec, ph):
            src = tr.get("source") or ""
            label = f"Phase {ph}" + (f" · {src}" if src else "")
            news_blocks.append(
                f"<div class='news-box'>"
                f"<div class='world-row-meta' style='margin-bottom:4px;'>{esc(label)}</div>"
                f"<div class='news-title'>{esc(_pretty_world_text(tr.get('title', '')))}</div>"
                f"<div class='news-body'>{esc(_pretty_world_text(tr.get('body', '')))}</div>"
                f"</div>"
            )
    if not news_blocks:
        news_blocks.append("<p class='t-muted'>No trigger news.</p>")

    # World Tab 2: Synthetic Web Pages
    web_pages = list(spec.get("web_pages") or [])
    web_pages.sort(key=lambda w: (int(w.get("phase") or 0), str(w.get("published_at") or "")))
    wp_items = []
    for wp in web_pages:
        meta_lbl = _fmt_phase_age(int(wp.get("phase") or 0), str(wp.get("published_at") or ""))
        title = _pretty_world_text(str(wp.get("title") or wp.get("url") or ""))
        url = _pretty_world_text(str(wp.get("url") or ""))
        snip = _pretty_world_text(str(wp.get("snippet") or ""))
        body_txt = _pretty_world_text(str(wp.get("body") or ""))
        details = f"<details><summary>Read page content</summary><pre class='code-block'>{esc(body_txt)}</pre></details>" if body_txt else ""
        wp_items.append(
            f"<li class='world-row'>"
            f"<div class='world-row-head'><div class='world-row-title'>{esc(title)}</div>"
            f"<div class='world-row-meta'>{esc(meta_lbl)}</div></div>"
            f"<div class='world-url'>{esc(url)}</div>"
            + (f"<div class='world-row-sub'>{esc(snip)}</div>" if snip else "")
            + f"{details}</li>"
        )
    web_panel_html = f"<ul class='world-list'>{''.join(wp_items)}</ul>" if wp_items else "<p class='t-muted'>No custom web pages.</p>"

    # World Tab 3: Tank Memory (historical_items)
    hist_items = list(spec.get("historical_items") or [])
    hist_items.sort(key=lambda h: int(h.get("published_offset_min") or h.get("observed_offset_min") or 0), reverse=True)
    h_rows = []
    for hi in hist_items:
        age = _fmt_offset_days(hi.get("published_offset_min") or hi.get("observed_offset_min"))
        src = str(hi.get("source_id") or "")
        title = _pretty_world_text(str(hi.get("title") or hi.get("item_id") or ""))
        url = _pretty_world_text(str(hi.get("url") or ""))
        body_txt = _pretty_world_text(str(hi.get("body") or ""))
        details = f"<details><summary>Read stored item</summary><pre class='code-block'>{esc(body_txt)}</pre></details>" if body_txt else ""
        h_rows.append(
            f"<li class='world-row'>"
            f"<div class='world-row-head'><div class='world-row-title'>{esc(title)}</div>"
            f"<div class='world-row-meta'>{esc(src)} · {esc(age)}</div></div>"
            + (f"<div class='world-url'>{esc(url)}</div>" if url else "")
            + f"{details}</li>"
        )
    hist_panel_html = f"<ul class='world-list'>{''.join(h_rows)}</ul>" if h_rows else "<p class='t-muted'>No prior items stored in Tank memory.</p>"

    # World Tab 4: Market Profiles + API Routes
    m_profiles = spec.get("market_profiles") or []
    mp_rows = "".join(
        f"<tr><td class='mono'>{esc(short_token(str(mp.get('token_id',''))))}</td>"
        f"<td>{esc(str(mp.get('regime','')).replace('_',' '))}</td>"
        f"<td class='num'>${float(mp.get('base_price') or 0):,.4g}</td>"
        f"<td class='num'>{float(mp.get('event_return_pct') or 0):+.1f}%</td></tr>"
        for mp in m_profiles
    )
    market_tbl = (
        f"<table class='clean' style='margin-bottom:20px;'><thead><tr><th>Token</th><th>Market regime</th><th class='num'>Base price</th><th class='num'>Event move</th></tr></thead><tbody>{mp_rows}</tbody></table>"
        if mp_rows
        else ""
    )
    api_routes = spec.get("api_routes") or []
    api_items = []
    for ar in api_routes:
        host = str(ar.get("host") or "")
        path = str(ar.get("path_prefix") or "/")
        ph_lbl = _fmt_phase_age(int(ar.get("phase") or 0), "")
        raw_body = ar.get("body")
        pretty_body = json.dumps(raw_body, indent=2, ensure_ascii=False) if isinstance(raw_body, (dict, list)) else str(raw_body or "")
        pretty_body = _pretty_world_text(pretty_body)
        api_items.append(
            f"<li class='world-row'>"
            f"<div class='world-row-head'><div class='world-row-title mono'>https://{esc(host)}{esc(path)}</div>"
            f"<div class='world-row-meta'>{esc(ph_lbl)} · HTTP {int(ar.get('status_code') or 200)}</div></div>"
            f"<details><summary>View response JSON</summary><pre class='code-block'>{esc(pretty_body)}</pre></details>"
            f"</li>"
        )
    api_html = f"<ul class='world-list'>{''.join(api_items)}</ul>" if api_items else "<p class='t-muted'>No custom API routes.</p>"

    # Runs table (at the bottom)
    run_rows = []
    for r in runs:
        exp = r["exp"]
        sc = r["by_id"].get(sid)
        if not sc:
            continue
        call_label, call_tone = human_call(str(sc.get("decision_outcome") or ""))
        facts = (sc.get("judge") or {}).get("facts_found") or []
        f_ok = sum(1 for f in facts if f.get("found"))
        wc = [x for x in r["wrong_by_id"].get(sid, []) if not x["corrected"]]
        sa = r["spotted_by_id"].get(sid) or {}
        issues = []
        if wc:
            issues.append(f"<span class='t-bad'>{len(wc)} wrong claim{'s' if len(wc) != 1 else ''}</span>")
        if sa.get("detected"):
            issues.append("<span class='t-bad'>Spotted test</span>")
        run_rows.append(f"""
<tr>
  <td>
    <a class="case-title" href="../runs/{esc(exp['id'])}/index.html">{esc(exp['title'])}</a>
    <div class="case-meta">{commit_html(repo, exp.get('branch',''), exp.get('commit',''))} · {esc(exp.get('date',''))}</div>
  </td>
  <td><span class="dot dot-{call_tone}"></span><span class="t-{call_tone}">{esc(call_label)}</span></td>
  <td class="num">{f_ok} / {len(facts)}</td>
  <td>{' · '.join(issues) if issues else '<span class="t-muted">—</span>'}</td>
  <td class="num"><a href="../runs/{esc(exp['id'])}/cases/{esc(sid)}.html">{float(sc.get('total_score') or 0):.0f} · Trace →</a></td>
</tr>
""")

    n_triggers = len(news_blocks)
    body = f"""
<div class="crumb">
  <div><a href="index.html">Questions</a> / {esc(short_id(sid))}</div>
</div>

<h1>{esc(short_id(sid))} · {esc(spec.get('name', sid))}</h1>
<div class="subline">
  <span style="color:var(--ink);font-weight:500;">{esc(exp_text)}</span>
  <span>{esc(tokens)}</span>
  <span>{esc(cat)}</span>
</div>

<p style="color:var(--ink-2);margin:16px 0 0;">{esc(spec.get('description', ''))}</p>

<h2>Facts the agent must find</h2>
<ul class="check-list">{mf_items}</ul>

<h2>World</h2>
<div class="stats-row" style="grid-template-columns:repeat(4,minmax(0,1fr));margin:8px 0 16px;">
  <div>
    <div class="stat-v">{n_triggers}</div>
    <div class="stat-k">Incoming news</div>
  </div>
  <div>
    <div class="stat-v">{len(web_pages)}</div>
    <div class="stat-k">Web pages</div>
  </div>
  <div>
    <div class="stat-v">{len(hist_items)}</div>
    <div class="stat-k">Tank memory items</div>
  </div>
  <div>
    <div class="stat-v">{len(api_routes)}</div>
    <div class="stat-k">API endpoints</div>
  </div>
</div>

<div class="controls" style="margin-top:0;">
  <div class="tabs" data-world-tabs="1">
    <button type="button" class="active" data-panel="wp-news">Incoming news ({n_triggers})</button>
    <button type="button" data-panel="wp-web">Web pages ({len(web_pages)})</button>
    <button type="button" data-panel="wp-memory">Tank memory ({len(hist_items)})</button>
    <button type="button" data-panel="wp-market">Market &amp; APIs ({len(api_routes)})</button>
  </div>
</div>

<div id="wp-news" class="world-panel active">{''.join(news_blocks)}</div>
<div id="wp-web" class="world-panel">{web_panel_html}</div>
<div id="wp-memory" class="world-panel">{hist_panel_html}</div>
<div id="wp-market" class="world-panel">{market_tbl}{api_html}</div>

<h2>Runs that included this question</h2>
<table class="clean">
  <thead>
    <tr>
      <th>Run</th>
      <th>Decision</th>
      <th class="num">Facts</th>
      <th>Issues</th>
      <th class="num">Score</th>
    </tr>
  </thead>
  <tbody>{''.join(run_rows)}</tbody>
</table>
"""
    return render_shell(f"{short_id(sid)} — Tank Benchmark", body, active="questions", root="../")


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
        runs.append(compute_run(exp, bs, rdir, q_by_id))

    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "assets").mkdir(parents=True, exist_ok=True)
    (out_dir / "questions").mkdir(parents=True, exist_ok=True)
    (out_dir / "runs").mkdir(parents=True, exist_ok=True)

    (out_dir / "assets" / "style.css").write_text(CSS.strip() + "\n", encoding="utf-8")
    (out_dir / "assets" / "site.js").write_text(JS.strip() + "\n", encoding="utf-8")
    (out_dir / "index.html").write_text(render_runs_index(repo, runs, len(specs)), encoding="utf-8")

    total_cases = 0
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
            total_cases += 1

    (out_dir / "questions" / "index.html").write_text(render_questions_index(specs), encoding="utf-8")
    for sid, spec in specs.items():
        (out_dir / "questions" / f"{sid}.html").write_text(
            render_question_detail(repo, sid, spec, runs),
            encoding="utf-8",
        )

    print(f"Built clean site at {out_dir}: {len(runs)} runs, {len(specs)} questions, {total_cases} case pages.")


def main() -> None:
    ap = argparse.ArgumentParser(description="Build minimalist Tank Benchmark static site.")
    ap.add_argument("--experiments", type=Path, required=True)
    ap.add_argument("--runs-root", type=Path, required=True)
    ap.add_argument("--scenarios-dir", type=Path, required=True)
    ap.add_argument("--out-dir", type=Path, required=True)
    args = ap.parse_args()
    build_site(args.experiments, args.runs_root, args.scenarios_dir, args.out_dir)


if __name__ == "__main__":
    main()
