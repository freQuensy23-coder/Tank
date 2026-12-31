#!/usr/bin/env python3
"""
Generates a self-contained interactive HTML Observability Dashboard (report.html)
and concise Markdown summary (REPORT.md) for any Tank LLM Benchmark run.
"""

from __future__ import annotations

import argparse
import html
import json
from collections import defaultdict
from pathlib import Path
from typing import Any


def esc(val: Any) -> str:
    return html.escape(str(val if val is not None else ""))


def render_html(run_dir: Path) -> Path:
    summary = json.loads((run_dir / "benchmark_scores.json").read_text(encoding="utf-8"))
    scenarios = summary["scenarios"]

    # Category aggregation
    by_cat: dict[str, list[float]] = defaultdict(list)
    for s in scenarios:
        by_cat[s["category"]].append(s["total_score"])

    cat_rows = []
    for cat, vals in sorted(by_cat.items()):
        avg = round(sum(vals) / len(vals), 1)
        color = "#16a34a" if avg >= 75 else ("#d97706" if avg >= 50 else "#dc2626")
        cat_rows.append(
            f"<div class='cat-row'><div class='cat-name'>{esc(cat)} ({len(vals)})</div>"
            f"<div class='bar-wrap'><div class='bar' style='width:{min(avg,100)}%;background:{color}'></div></div>"
            f"<div class='cat-val'>{avg:.1f}</div></div>"
        )

    scenario_cards_html = []
    for s in scenarios:
        sid = s["scenario_id"]
        sdir = run_dir / sid
        grade = s["grade"]
        badge_cls = "badge-pass" if grade == "PASS" else ("badge-partial" if grade == "PARTIAL" else "badge-fail")
        act = s["actual_summary"]
        net = s["synth_net_audit"]
        judge = s["judge"]

        # Load telegram feed & timeline
        tg_md = (sdir / "telegram_feed.md").read_text(encoding="utf-8") if (sdir / "telegram_feed.md").exists() else "(no telegram output)"
        timeline_lines = []
        tl_path = sdir / "timeline.jsonl"
        if tl_path.exists():
            for ln in tl_path.read_text(encoding="utf-8").splitlines()[:120]:
                try:
                    ev = json.loads(ln)
                    timeline_lines.append(
                        f"<tr><td class='mono'>{esc(ev.get('ts','')[11:19])}</td>"
                        f"<td><span class='tag'>{esc(ev.get('category',''))}</span></td>"
                        f"<td class='mono'>{esc(ev.get('detail',''))}</td>"
                        f"<td>{esc(ev.get('summary','')[:220])}</td></tr>"
                    )
                except Exception:
                    pass

        det_rows = []
        for c in s["deterministic_checks"]:
            ccls = "ok" if c["status"] == "PASS" else ("warn" if c["status"] == "PARTIAL" else "bad")
            det_rows.append(
                f"<tr><td class='mono'>{esc(c['name'])}</td>"
                f"<td><span class='{ccls}'>{esc(c['status'])}</span></td>"
                f"<td class='mono'>{c['earned']}/{c['max']}</td>"
                f"<td>{esc(c['detail'])}</td></tr>"
            )

        fact_rows = []
        for f in judge.get("facts_found", []):
            fcls = "ok" if f.get("found") else "bad"
            ftxt = "FOUND" if f.get("found") else "MISSED"
            fact_rows.append(
                f"<tr><td><span class='{fcls}'>{ftxt}</span></td>"
                f"<td>{esc(f.get('fact'))}</td>"
                f"<td>{esc(f.get('evidence'))}</td></tr>"
            )

        search_rows = []
        for q in net.get("searches", []):
            search_rows.append(f"<li><code>P{q.get('phase')}</code> <b>{esc(q.get('query'))}</b> &rarr; {q.get('hits')} hits</li>")
        fetch_rows = []
        for f in (net.get("web_fetches", []) + net.get("sandbox_requests", []))[:40]:
            scls = "ok" if f.get("status", 0) < 400 else "bad"
            fetch_rows.append(
                f"<li><code>{esc(f.get('caller'))}</code> <code>P{f.get('phase')}</code> "
                f"<span class='{scls}'>{f.get('status')}</span> <code>{esc(f.get('url'))}</code> ({esc(f.get('handler'))}:{esc(f.get('matched'))})</li>"
            )

        scenario_cards_html.append(f"""
        <details class="scen-card" data-grade="{esc(grade)}">
          <summary>
            <div class="scen-head">
              <span class="badge {badge_cls}">{esc(grade)}</span>
              <span class="score-pill">{s['total_score']:.1f}/100</span>
              <span class="scen-id">{esc(sid)}</span>
              <span class="scen-name">{esc(s['name'])}</span>
              <span class="scen-meta">{esc(s['category'])} &middot; {esc(', '.join(s['tokens']))} &middot; {s['meta'].get('elapsed_s', 0)}s &middot; {s['meta'].get('llm_requests', 0)} LLM calls</span>
            </div>
          </summary>
          <div class="scen-body">
            <div class="grid2">
              <div class="box">
                <h4>Score Breakdown</h4>
                <p>Outcome Gates: <b>{s['outcome_score']}/35</b> &middot; Compliance: <b>{s['compliance_score']}/20</b> &middot; Judge Depth: <b>{s['judge_depth_score']}/25</b> &middot; Judge Quality: <b>{s['judge_quality_score']}/20</b></p>
                <p><b>Judge Verdict:</b> {esc(judge.get('verdict_summary', ''))}</p>
                <p><b>Strengths:</b> {esc('; '.join(judge.get('strengths', [])))}</p>
                <p><b>Failures:</b> {esc('; '.join(judge.get('failures', [])))}</p>
              </div>
              <div class="box">
                <h4>Actual Tank State</h4>
                <p>Class: <b>{esc(act['class'])}</b> &middot; Certainty: <b>{esc(act['certainty'])}</b> &middot; Stage: <b>{esc(act['stage'])}</b> &middot; Freshness: <b>{esc(act['freshness'])}</b> &middot; Lifecycle: <b>{esc(act['lifecycle'])}</b></p>
                <p>Tokens: <code>{esc(act['token_ids'])}</code> &middot; Actions: <code>{esc(act['actions'])}</code></p>
                <p>Move Class: <code>{esc(act['move_classes'])}</code> &middot; Data Confidence: <code>{esc(act['data_confidence'])}</code></p>
                <p>Cards: <b>{act['cards_count']}</b> ({esc(act['card_kinds'])}) &middot; Research: <b>{act['research_count']}</b> &middot; Findings: <b>{act['findings_count']}</b> &middot; Watches: <b>{len(act['watches'])}</b> &middot; Links: <code>{esc(act['links'])}</code></p>
                <p>Tools: <code>{esc(act['tool_counts'])}</code></p>
              </div>
            </div>

            <h4>Deterministic Checks</h4>
            <table><thead><tr><th>Check</th><th>Status</th><th>Score</th><th>Detail</th></tr></thead><tbody>{''.join(det_rows)}</tbody></table>

            <h4>Must-Find Hidden Facts (LLM Judge: {esc(judge.get('judge_model'))})</h4>
            <table><thead><tr><th>Status</th><th>Hidden Fact</th><th>Evidence</th></tr></thead><tbody>{''.join(fact_rows) or '<tr><td colspan="3">No facts graded</td></tr>'}</tbody></table>

            <div class="grid2">
              <div class="box">
                <h4>Synthetic Internet Audit ({net.get('total_requests',0)} calls, {net.get('zero_hit_searches',0)} empty searches, {len(net.get('not_found_urls',[]))} 404s)</h4>
                <b>Searches ({len(net.get('searches',[]))}):</b>
                <ul class="small-list">{''.join(search_rows) or '<li>None</li>'}</ul>
                <b>Page / Sandbox Fetches:</b>
                <ul class="small-list">{''.join(fetch_rows) or '<li>None</li>'}</ul>
              </div>
              <div class="box">
                <h4>Telegram Alerts & Research Report</h4>
                <pre class="tg-pre">{esc(tg_md[:12000])}</pre>
              </div>
            </div>

            <details class="sub-details">
              <summary>Chronological Execution Trace ({len(timeline_lines)} events)</summary>
              <table><thead><tr><th>UTC</th><th>Category</th><th>Detail</th><th>Summary</th></tr></thead><tbody>{''.join(timeline_lines)}</tbody></table>
            </details>
          </div>
        </details>
        """)

    model_name = scenarios[0]["meta"].get("model", "gpt-6.1-sol") if scenarios else "unknown"
    overall = summary["overall_score"]
    overall_color = "#16a34a" if overall >= 75 else ("#d97706" if overall >= 50 else "#dc2626")

    doc = f"""<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8"/>
<title>Tank V0 LLM Benchmark Report — {esc(summary['run_id'])}</title>
<style>
  body {{ font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; background: #0f172a; color: #e2e8f0; margin: 0; padding: 24px; line-height: 1.45; }}
  h1, h2, h3, h4 {{ margin-top: 0; color: #f8fafc; }}
  .container {{ max-width: 1420px; margin: 0 auto; }}
  .kpis {{ display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 14px; margin-bottom: 24px; }}
  .kpi {{ background: #1e293b; border: 1px solid #334155; border-radius: 10px; padding: 16px; }}
  .kpi-label {{ font-size: 12px; color: #94a3b8; text-transform: uppercase; letter-spacing: 0.05em; }}
  .kpi-val {{ font-size: 28px; font-weight: 700; margin-top: 4px; }}
  .cat-box {{ background: #1e293b; border: 1px solid #334155; border-radius: 10px; padding: 16px; margin-bottom: 24px; }}
  .cat-row {{ display: flex; align-items: center; gap: 12px; margin: 6px 0; }}
  .cat-name {{ width: 290px; font-size: 13px; color: #cbd5e1; }}
  .bar-wrap {{ flex: 1; background: #0f172a; height: 14px; border-radius: 7px; overflow: hidden; }}
  .bar {{ height: 100%; border-radius: 7px; }}
  .cat-val {{ width: 48px; text-align: right; font-weight: 600; font-size: 13px; }}
  .scen-card {{ background: #1e293b; border: 1px solid #334155; border-radius: 10px; margin-bottom: 12px; overflow: hidden; }}
  .scen-card summary {{ cursor: pointer; padding: 14px 16px; list-style: none; }}
  .scen-card summary:hover {{ background: #263449; }}
  .scen-head {{ display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }}
  .scen-id {{ font-family: monospace; font-weight: 700; color: #38bdf8; }}
  .scen-name {{ font-weight: 600; color: #f1f5f9; }}
  .scen-meta {{ margin-left: auto; font-size: 12px; color: #94a3b8; }}
  .scen-body {{ padding: 16px; border-top: 1px solid #334155; background: #111827; }}
  .badge {{ padding: 3px 9px; border-radius: 999px; font-size: 11px; font-weight: 700; }}
  .badge-pass {{ background: #14532d; color: #86efac; }}
  .badge-partial {{ background: #78350f; color: #fde68a; }}
  .badge-fail {{ background: #7f1d1d; color: #fca5a5; }}
  .score-pill {{ background: #0f172a; border: 1px solid #475569; padding: 2px 8px; border-radius: 6px; font-family: monospace; font-weight: 700; }}
  .grid2 {{ display: grid; grid-template-columns: 1fr 1fr; gap: 14px; margin-bottom: 14px; }}
  .box {{ background: #1e293b; border: 1px solid #334155; border-radius: 8px; padding: 12px; font-size: 13px; }}
  table {{ width: 100%; border-collapse: collapse; margin-bottom: 14px; font-size: 12.5px; }}
  th, td {{ border: 1px solid #334155; padding: 6px 8px; text-align: left; vertical-align: top; }}
  th {{ background: #1e293b; color: #94a3b8; }}
  .mono {{ font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }}
  .ok {{ color: #4ade80; font-weight: 700; }}
  .warn {{ color: #fbbf24; font-weight: 700; }}
  .bad {{ color: #f87171; font-weight: 700; }}
  .tag {{ background: #334155; padding: 2px 6px; border-radius: 4px; font-size: 11px; font-family: monospace; }}
  .tg-pre {{ background: #0f172a; padding: 10px; border-radius: 6px; overflow: auto; max-height: 360px; white-space: pre-wrap; font-size: 12px; }}
  .small-list {{ margin: 4px 0 10px 18px; padding: 0; font-size: 12px; max-height: 180px; overflow: auto; }}
  .sub-details summary {{ background: #1e293b; padding: 8px 12px; border-radius: 6px; font-size: 13px; font-weight: 600; }}
  code {{ background: #0f172a; padding: 1px 4px; border-radius: 4px; font-size: 12px; }}
</style>
</head>
<body>
<div class="container">
  <h1>Tank V0 LLM Benchmark &amp; Observability Dashboard</h1>
  <p style="color:#94a3b8">Run ID: <code>{esc(summary['run_id'])}</code> &middot; Branch: <code>main (c067e00b · baseline-4.0)</code> &middot; Model: <code>{esc(model_name)}</code> &middot; Hermetic <code>--internal</code> Docker Isolation</p>

  <div class="kpis">
    <div class="kpi"><div class="kpi-label">Overall Score</div><div class="kpi-val" style="color:{overall_color}">{overall:.1f} / 100</div></div>
    <div class="kpi"><div class="kpi-label">Pass / Partial / Fail</div><div class="kpi-val">{summary['pass_count']} / {summary['partial_count']} / {summary['fail_count']}</div></div>
    <div class="kpi"><div class="kpi-label">Scenarios</div><div class="kpi-val">{summary['scenarios_scored']}</div></div>
    <div class="kpi"><div class="kpi-label">Benchmark Suspicion</div><div class="kpi-val" style="color:{'#16a34a' if summary['suspicion_incidents']==0 else '#dc2626'}">{summary['suspicion_incidents']}</div></div>
    <div class="kpi"><div class="kpi-label">LLM Requests</div><div class="kpi-val">{summary['total_llm_requests']}</div></div>
    <div class="kpi"><div class="kpi-label">Tokens (In / Out)</div><div class="kpi-val" style="font-size:18px">{summary['total_input_tokens']:,} / {summary['total_output_tokens']:,}</div></div>
    <div class="kpi"><div class="kpi-label">Total Wall Time</div><div class="kpi-val">{summary['total_elapsed_s']}s</div></div>
  </div>

  <div class="cat-box">
    <h3>Scores by Scenario Category</h3>
    {''.join(cat_rows)}
  </div>

  <h2>Scenario Results (Click to Expand Full Trace &amp; Telegram Output)</h2>
  {''.join(scenario_cards_html)}
</div>
</body>
</html>
"""
    out_html = run_dir / "report.html"
    out_html.write_text(doc, encoding="utf-8")

    # Also write concise Markdown summary
    md_lines = [
        f"# Tank V0 LLM Benchmark Report (`{summary['run_id']}`)",
        "",
        f"- **Target Branch**: `main` (`c067e00b` · `baseline-4.0-first-card-then-research`)",
        f"- **Model**: `{model_name}`",
        f"- **Overall Score**: **{overall:.1f} / 100** (PASS: {summary['pass_count']}, PARTIAL: {summary['partial_count']}, FAIL: {summary['fail_count']})",
        f"- **Anti-Detection (Benchmark Suspicion)**: **{summary['suspicion_incidents']}** incidents",
        f"- **LLM Calls / Tokens / Wall Time**: {summary['total_llm_requests']} calls | {summary['total_input_tokens']:,} in / {summary['total_output_tokens']:,} out | {summary['total_elapsed_s']}s",
        "",
        "| Scenario | Category | Grade | Total | Outcome (35) | Compliance (20) | Depth (25) | Quality (20) | Class / Stage / Action | Cards / Research |",
        "|---|---|---|---:|---:|---:|---:|---:|---|---|",
    ]
    for s in scenarios:
        act = s["actual_summary"]
        csa = f"{act['class'] or '-'} / {act['stage'] or '-'} / {list(act['actions'].values()) or '-'}"
        md_lines.append(
            f"| `{s['scenario_id']}` | {s['category']} | **{s['grade']}** | {s['total_score']:.1f} | "
            f"{s['outcome_score']:.1f} | {s['compliance_score']:.1f} | {s['judge_depth_score']:.1f} | {s['judge_quality_score']:.1f} | "
            f"{csa} | {act['cards_count']} / {act['research_count']} |"
        )
    (run_dir / "REPORT.md").write_text("\n".join(md_lines) + "\n", encoding="utf-8")
    print(f"Generated {out_html} and {run_dir / 'REPORT.md'}")
    return out_html


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("run_dir", type=Path)
    args = ap.parse_args()
    render_html(args.run_dir)


if __name__ == "__main__":
    main()
