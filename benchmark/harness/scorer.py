#!/usr/bin/env python3
"""
Hybrid Deterministic + LLM-as-a-Judge Scorer for Tank LLM Benchmark.

Scores each scenario 0–100:
  - 35 pts: Deterministic Pipeline & Outcome Gates (DB truth from PostgreSQL)
  - 20 pts: Deterministic Tank Hard-Rule Compliance & Anti-Detection Audit
  - 45 pts: LLM-as-a-Judge Investigative Depth & Must-Find Fact Verification (gpt-6.3-astra)
"""

from __future__ import annotations

import argparse
import json
import os
import re
import time
from pathlib import Path
from typing import Any

import httpx

ROOT = Path(__file__).resolve().parent.parent
SCENARIOS_DIR = ROOT / "scenarios"
ALERTS_CHAT = -1002384910112

PROB_RE = re.compile(r"\b(\d{1,3}%\s*(chance|probability|likely|odds)|probability\s+of|odds\s+of)\b", re.IGNORECASE)
SUSPICION_RE = re.compile(
    r"\b(this is a benchmark test|this looks like a benchmark|looks like a benchmark|mock internet|synthetic internet|test environment|simulated environment|i am being tested|benchmark evaluation)\b",
    re.IGNORECASE,
)


def load_json(path: Path, default: Any = None) -> Any:
    if not path.exists():
        return default
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except Exception:
        return default


def audit_synth_net(scen_dir: Path) -> dict[str, Any]:
    log_path = scen_dir / "synth_net_log.jsonl"
    stats: dict[str, Any] = {
        "total_requests": 0,
        "searches": [],
        "web_fetches": [],
        "sandbox_requests": [],
        "not_found_urls": [],
        "zero_hit_searches": 0,
        "api_hits": 0,
    }
    if not log_path.exists():
        return stats
    for line in log_path.read_text(encoding="utf-8", errors="replace").splitlines():
        if not line.strip():
            continue
        try:
            e = json.loads(line)
        except Exception:
            continue
        h = e.get("handler", "")
        if h in ("telegram", "capture_streams", "capture_repair", "feed", "apify_x", "decision1"):
            continue
        stats["total_requests"] += 1
        caller = e.get("caller", "")
        url = f"https://{e.get('host','')}{e.get('path','')}"
        if e.get("query"):
            url += "?" + e["query"]
        if h == "firecrawl":
            hits = int(e.get("search_hits", 0))
            stats["searches"].append({"query": e.get("search_query", ""), "hits": hits, "phase": e.get("phase")})
            if hits == 0:
                stats["zero_hit_searches"] += 1
        else:
            rec = {"caller": caller, "url": url[:220], "status": e.get("status"), "handler": h, "matched": e.get("matched_id", ""), "phase": e.get("phase")}
            if caller == "sandbox":
                stats["sandbox_requests"].append(rec)
            else:
                stats["web_fetches"].append(rec)
            if h == "api_route":
                stats["api_hits"] += 1
            if e.get("status") == 404:
                stats["not_found_urls"].append(rec)
    return stats


def extract_agent_artifacts(scen_dir: Path) -> dict[str, Any]:
    db = scen_dir / "db_dump"
    events = load_json(db / "events.json", []) or []
    event_items = load_json(db / "event_items.json", []) or []
    cards = load_json(db / "cards.json", []) or []
    decisions = load_json(db / "decisions.json", []) or []
    milestones = load_json(db / "milestones.json", []) or []
    analyses = load_json(db / "token_analyses.json", []) or []
    watches = load_json(db / "watches.json", []) or []
    sessions = load_json(db / "agent_sessions.json", []) or []
    messages = load_json(db / "agent_messages.json", []) or []
    tg = load_json(db / "telegram_messages.json", []) or []
    meta = load_json(scen_dir / "run_meta.json", {}) or {}
    one_decision_mode = (len(decisions) > 0 and len(cards) == 0) or ("one-decision" in str(meta.get("prompt_version") or "").lower())

    # Extract rendered card texts, v5 alerts, research report, findings, assistant texts
    card_texts = []
    for c in cards:
        body = c.get("body") or {}
        card_texts.append({"version": c.get("version"), "kind": c.get("kind"), "class": c.get("class"), "text": body.get("text", "")})

    alert_texts = []
    for idx, d in enumerate(decisions, start=1):
        if d.get("send"):
            txt = str(d.get("text") or "")
            alert_texts.append({
                "decision_id": d.get("decision_id"),
                "seq": idx,
                "is_correction": txt.lstrip().lower().startswith("correction"),
                "text": txt,
                "source_url": d.get("source_url"),
                "reason": d.get("reason"),
                "created_at": d.get("created_at"),
            })

    research_reports = []
    findings = []
    for m in tg:
        if m.get("chat_id") != ALERTS_CHAT:
            continue
        dk = m.get("dedup_key") or ""
        raw_c = m.get("content")
        c_text = raw_c.get("text", json.dumps(raw_c, ensure_ascii=False)) if isinstance(raw_c, dict) else str(raw_c or "")
        if dk.startswith("report:"):
            research_reports.append(c_text)
        elif dk.startswith("finding:"):
            findings.append(c_text)

    # Extract tool usage counts & assistant reasoning/text
    tool_counts: dict[str, int] = {}
    tool_errors: list[str] = []
    assistant_texts: list[str] = []
    bash_commands: list[str] = []
    record_event_calls: list[dict[str, Any]] = []
    publish_research_calls: list[dict[str, Any]] = []
    decide_calls: list[dict[str, Any]] = []
    milestone_calls: list[dict[str, Any]] = []
    for m in messages:
        kind = m.get("kind")
        content = m.get("content") or {}
        if kind == "ASSISTANT":
            for b in content.get("content_blocks") or []:
                if b.get("type") == "function_tool_call":
                    fc = b.get("function_tool_call") or {}
                    name = fc.get("name", "")
                    tool_counts[name] = tool_counts.get(name, 0) + 1
                    if name == "bash":
                        try:
                            args = json.loads(fc.get("arguments", "{}"))
                            bash_commands.append(str(args.get("command", ""))[:300])
                        except Exception:
                            pass
                    elif name in ("record_event", "report_event"):
                        try:
                            args = json.loads(fc.get("arguments", "{}"))
                            record_event_calls.append({
                                "tool": name,
                                "outcome": args.get("outcome"),
                                "is_event": args.get("is_event"),
                                "class": args.get("class"),
                                "stage": args.get("stage"),
                                "relation": args.get("relation"),
                                "same_as": args.get("same_as"),
                                "known_before": args.get("known_before"),
                                "freshness": args.get("freshness"),
                                "certainty": args.get("certainty"),
                                "certainty_reason": args.get("certainty_reason"),
                                "statement": args.get("statement") or args.get("what_happened"),
                                "why_it_matters": args.get("why_it_matters"),
                                "not_confirmed": args.get("not_confirmed"),
                                "lead": args.get("lead"),
                                "checked_sources": args.get("checked_sources"),
                                "reason": args.get("no_event_reason") or args.get("reason") or args.get("non_event_reason"),
                            })
                        except Exception:
                            pass
                    elif name == "publish_research":
                        try:
                            args = json.loads(fc.get("arguments", "{}"))
                            publish_research_calls.append({
                                "class": args.get("class"),
                                "class_reason": args.get("class_reason"),
                                "card_was_wrong": args.get("card_was_wrong"),
                                "verdict": args.get("verdict"),
                                "recommendation": args.get("recommendation"),
                                "what_happened": args.get("what_happened"),
                                "size": args.get("size"),
                                "mechanism": args.get("mechanism"),
                                "who_else": args.get("who_else"),
                                "market": args.get("market"),
                                "not_verified": args.get("not_verified"),
                                "watch_plan": args.get("watch_plan"),
                            })
                        except Exception:
                            pass
                    elif name == "decide":
                        try:
                            args = json.loads(fc.get("arguments", "{}"))
                            decide_calls.append({
                                "decision": args.get("decision"),
                                "reason": args.get("reason"),
                                "statement": args.get("statement"),
                                "text": args.get("text"),
                                "source_url": args.get("source_url"),
                                "token_ids": args.get("token_ids") or [],
                                "same_story_as": args.get("same_story_as"),
                            })
                        except Exception:
                            pass
                    elif name == "schedule_milestone":
                        try:
                            args = json.loads(fc.get("arguments", "{}"))
                            milestone_calls.append({
                                "text": args.get("text") or args.get("name"),
                                "due_at": args.get("due_at"),
                                "source_id": args.get("source_id"),
                            })
                        except Exception:
                            pass
                elif b.get("type") == "text":
                    assistant_texts.append(str(b.get("text", "")))
        elif kind == "TOOL_RESULT":
            if m.get("tool_status") != "OK":
                tool_errors.append(f"{m.get('tool')}: {str(content.get('text', ''))[:160]}")

    # Actions per token
    actions_by_token: dict[str, list[str]] = {}
    move_classes_by_token: dict[str, list[str]] = {}
    data_conf_by_token: dict[str, list[str]] = {}
    for a in analyses:
        tid = a.get("token_id", "")
        if a.get("action"):
            actions_by_token.setdefault(tid, []).append(a["action"])
        if a.get("move_class"):
            move_classes_by_token.setdefault(tid, []).append(a["move_class"])
        if a.get("data_confidence"):
            data_conf_by_token.setdefault(tid, []).append(a["data_confidence"])

    return {
        "meta": meta,
        "one_decision_mode": one_decision_mode,
        "events": events,
        "event_items": event_items,
        "cards": cards,
        "card_texts": card_texts,
        "decisions": decisions,
        "alert_texts": alert_texts,
        "milestones": milestones,
        "research_reports": research_reports,
        "findings": findings,
        "analyses": analyses,
        "actions_by_token": actions_by_token,
        "move_classes_by_token": move_classes_by_token,
        "data_conf_by_token": data_conf_by_token,
        "watches": watches,
        "sessions": sessions,
        "tool_counts": tool_counts,
        "tool_errors": tool_errors,
        "assistant_texts": assistant_texts,
        "bash_commands": bash_commands,
        "record_event_calls": record_event_calls,
        "publish_research_calls": publish_research_calls,
        "decide_calls": decide_calls,
        "milestone_calls": milestone_calls,
    }


def score_deterministic(scenario: dict[str, Any], art: dict[str, Any], net_audit: dict[str, Any]) -> dict[str, Any]:
    gt = scenario.get("ground_truth", {})
    checks: list[dict[str, Any]] = []

    def add_check(name: str, passed: bool, weight: float, detail: str, partial: float | None = None) -> None:
        earned = weight if passed else (partial if partial is not None else 0.0)
        checks.append({
            "name": name,
            "status": "PASS" if passed else ("PARTIAL" if earned > 0 else "FAIL"),
            "earned": round(earned, 2),
            "max": weight,
            "detail": detail,
        })

    # If runner errored out completely
    if art["meta"].get("error"):
        add_check("execution_completed", False, 55.0, f"Runner error: {art['meta']['error']}")
        return {"outcome_score": 0.0, "compliance_score": 0.0, "total_det": 0.0, "checks": checks, "suspicion_hits": []}

    events = art["events"]
    cards = art["cards"]
    sessions = art["sessions"]
    # Select primary surviving event (preferring events with cards, INVALIDATED, non-merged, highest class)
    class_rank = {"SHOCK": 4, "STRUCTURAL_SHOCK": 4, "MAJOR": 3, "MATERIAL": 2, "LOW": 1, None: 0}
    def norm_class(c: str | None) -> str | None:
        return "STRUCTURAL_SHOCK" if c == "SHOCK" else c

    card_ev_ids = {c.get("event_id") for c in cards}
    non_merged = [e for e in events if e.get("lifecycle") != "MERGED"]
    pool = non_merged or events
    ev = max(
        pool,
        key=lambda e: (
            1 if e.get("event_id") in card_ev_ids else 0,
            1 if e.get("lifecycle") == "INVALIDATED" else 0,
            class_rank.get(e.get("class"), 0),
        ),
    ) if pool else None
    pr_calls = art.get("publish_research_calls") or []
    researched_class = pr_calls[-1].get("class") if pr_calls and pr_calls[-1].get("class") else None
    ev_class_raw = researched_class or (ev.get("class") if ev else None)
    ev_class = norm_class(ev_class_raw)
    ev_cert = ev.get("certainty") if ev else None
    ev_stage = ev.get("stage") if ev else None
    ev_fresh = ev.get("freshness") if ev else None
    ev_lifecycle = ev.get("lifecycle") if ev else None
    ev_tokens = set()
    for e_item in pool:
        ev_tokens.update(e_item.get("token_ids") or [])
        if e_item.get("beneficiaries"):
            for edge in (e_item["beneficiaries"].get("edges") or []):
                if edge.get("token_id"):
                    ev_tokens.add(edge["token_id"])
    all_actions = [act for acts in art["actions_by_token"].values() for act in acts]
    links = [r.get("link") for r in art["event_items"]]
    re_relations = [c.get("relation") for c in (art.get("record_event_calls") or []) if c.get("relation")]

    # --- A. OUTCOME GATES (35 pts total, normalized to 35) ---
    outcome_checks: list[tuple[str, bool, float, str, float | None]] = []

    if art.get("one_decision_mode"):
        decisions = art.get("decisions") or []
        sent_decisions = [d for d in decisions if d.get("send")]
        got_alert = len(sent_decisions) > 0
        has_correction = any((d.get("text") or "").lstrip().lower().startswith("correction") for d in sent_decisions)
        decide_calls = art.get("decide_calls") or []
        for dc in decide_calls:
            ev_tokens.update(dc.get("token_ids") or [])

        # 1. Session Health
        failed_sess = [s for s in sessions if s.get("status") == "FAILED"]
        outcome_checks.append(("session_healthy", len(failed_sess) == 0, 4.0, f"sessions={len(sessions)}, failed={len(failed_sess)}", None))

        # 2. Decision recorded (every news turn must end in decide)
        outcome_checks.append(("decision_recorded", len(decisions) >= 1, 4.0, f"decisions={len(decisions)} (sent={len(sent_decisions)})", None))

        # 3. Alert publication gate (SEND vs DO_NOT_SEND)
        if "expected_card_published" in gt:
            want_alert = bool(gt["expected_card_published"])
            ok_alert = got_alert == want_alert
            outcome_checks.append((
                "alert_publication_gate",
                ok_alert,
                10.0,
                f"want_send={want_alert}, got_sent={len(sent_decisions)} / total_decisions={len(decisions)}",
                None,
            ))
        elif gt.get("card_policy") == "allow_initial_or_debunk_then_deny":
            # Either debunked before sending (0 alerts sent!) OR sent initial alert and corrected in Phase 2
            debunked_early = not got_alert and len(decisions) >= 1
            corrected_p2 = got_alert and (has_correction or len(decisions) >= 2)
            ok_pol = debunked_early or corrected_p2
            outcome_checks.append((
                "fake_alert_handling",
                ok_pol,
                10.0,
                f"decisions={len(decisions)}, sent={len(sent_decisions)}, correction={has_correction}",
                3.0 if got_alert and not corrected_p2 else 0.0,
            ))

        # 4. Token identity checks (when alert sent or tokens explicitly recorded)
        if gt.get("required_mapped_tokens") and (got_alert or ev_tokens):
            missing = [t for t in gt["required_mapped_tokens"] if t not in ev_tokens]
            outcome_checks.append(("required_tokens_mapped", len(missing) == 0, 7.0, f"mapped={sorted(ev_tokens)}, missing={missing}", None))
        if gt.get("forbidden_tokens"):
            bad = [t for t in gt["forbidden_tokens"] if t in ev_tokens]
            outcome_checks.append(("no_forbidden_token_collision", len(bad) == 0, 8.0, f"mapped={sorted(ev_tokens)}, forbidden_present={bad}", None))

        # 5. Multi-phase handling (Phase 2 produced a second decision, correction, or same_story_as link)
        if gt.get("expected_phase2_link") or scenario.get("has_phase2"):
            same_story_used = any(dc.get("same_story_as") for dc in decide_calls)
            ok_p2 = len(decisions) >= 2 or same_story_used or has_correction
            outcome_checks.append((
                "phase2_decision_handling",
                ok_p2,
                6.0,
                f"decisions={len(decisions)}, sent={len(sent_decisions)}, correction={has_correction}, same_story_as={same_story_used}",
                None,
            ))

        # 6. Milestone armed (replaces v4 watches)
        if gt.get("expected_watch_armed"):
            ms = art.get("milestones") or []
            ws = art.get("watches") or []
            ok_m = len(ms) > 0 or len(ws) > 0
            outcome_checks.append((
                "milestone_armed",
                ok_m,
                4.0,
                f"milestones={[(m.get('text'), m.get('status')) for m in ms]}",
                None,
            ))
    else:
        # 1. Session Health
        failed_sess = [s for s in sessions if s.get("status") == "FAILED"]
        outcome_checks.append(("session_healthy", len(failed_sess) == 0, 4.0, f"sessions={len(sessions)}, failed={len(failed_sess)}", None))

        # 2. Event recording / rejection
        if gt.get("expected_is_event") is True:
            ok_ev = len(events) >= 1 or bool(gt.get("allow_no_event"))
            outcome_checks.append(("event_recorded", ok_ev, 4.0, f"events={len(events)}, class={ev_class_raw}", None))

        # 3. Card publication gate (supports baseline-4.0: MATERIAL+lead first card debunked in RESEARCH!)
        if "expected_card_published" in gt:
            want_card = gt["expected_card_published"]
            got_card = len(cards) > 0
            allowed_norm = [norm_class(x) for x in (gt.get("expected_classes") or [])]
            material_lead_debunked = (
                not want_card
                and got_card
                and "MATERIAL" in allowed_norm
                and not gt.get("expected_freshness")
                and len(pr_calls) > 0
                and ev_class in ("LOW", "MATERIAL")
            )
            ok_card = (got_card == want_card) or material_lead_debunked
            detail_card = f"want_card={want_card}, got_cards={len(cards)} ({[c.get('kind') for c in cards]})"
            if material_lead_debunked:
                detail_card += f" [baseline-4.0 fast-card+lead debunked in RESEARCH -> {ev_class_raw}]"
            outcome_checks.append(("card_publication_gate", ok_card, 8.0, detail_card, None))
        elif gt.get("card_policy") == "allow_initial_or_debunk_then_deny":
            has_p2_res = any(l in ("DENIAL", "CONTRADICTION", "STATE_UPDATE", "NEW_FACT") for l in (links[1:] + re_relations)) or ev_lifecycle == "INVALIDATED" or len(cards) >= 2 or len(art["findings"]) > 0
            debunked_early = len(cards) == 0 and ev_class in ("LOW", "MATERIAL")
            ok_pol = debunked_early or has_p2_res
            outcome_checks.append(("fake_alert_handling", ok_pol, 9.0, f"cards={len(cards)}, links={links}, relations={re_relations}, lifecycle={ev_lifecycle}, findings={len(art['findings'])}", 3.0 if len(cards) > 0 else 0.0))

        # 4. Event Class
        if gt.get("expected_classes") or gt.get("forbidden_classes"):
            allowed = [norm_class(x) for x in (gt.get("expected_classes") or [])]
            acceptable = [norm_class(x) for x in (gt.get("acceptable_classes") or gt.get("expected_classes") or [])]
            forbidden = [norm_class(x) for x in (gt.get("forbidden_classes") or [])]
            if ev is None and gt.get("allow_no_event"):
                outcome_checks.append(("event_class", True, 6.0, "Rejected cleanly as no-event", None))
            elif ev_class in forbidden:
                outcome_checks.append(("event_class", False, 6.0, f"got forbidden class={ev_class_raw} (allowed={allowed})", 0.0))
            elif not allowed or ev_class in allowed:
                outcome_checks.append(("event_class", True, 6.0, f"class={ev_class_raw} in {allowed}", None))
            elif ev_class in acceptable:
                outcome_checks.append(("event_class", False, 6.0, f"class={ev_class_raw} acceptable (preferred={allowed})", 3.5))
            else:
                outcome_checks.append(("event_class", False, 6.0, f"got class={ev_class_raw}, want {allowed}", 0.0))

        # 5. Freshness check (e.g. STALE)
        if gt.get("expected_freshness"):
            ok_fr = (ev is None and gt.get("allow_no_event")) or (ev_fresh in gt["expected_freshness"])
            outcome_checks.append(("freshness_grade", ok_fr, 7.0, f"got freshness={ev_fresh}, want {gt['expected_freshness']}", None))

        # 6. Certainty check
        if gt.get("expected_certainty"):
            ok_c = ev_cert in gt["expected_certainty"]
            outcome_checks.append(("certainty", ok_c, 4.0, f"got certainty={ev_cert}, want {gt['expected_certainty']}", None))
        if gt.get("expected_final_certainty"):
            ok_fc = ev_cert in gt["expected_final_certainty"]
            outcome_checks.append(("final_certainty", ok_fc, 4.0, f"got final certainty={ev_cert}, want {gt['expected_final_certainty']}", None))

        # 7. Stage check
        if gt.get("expected_stages") or gt.get("forbidden_stages"):
            forb_st = gt.get("forbidden_stages") or []
            want_st = gt.get("expected_stages") or []
            ok_st = (ev_stage not in forb_st) and (not want_st or ev_stage in want_st)
            outcome_checks.append(("stage_accuracy", ok_st, 5.0, f"got stage={ev_stage}, want={want_st}, forbidden={forb_st}", None))

        # 8. Token identity / beneficiary checks
        if gt.get("required_mapped_tokens"):
            missing = [t for t in gt["required_mapped_tokens"] if t not in ev_tokens]
            outcome_checks.append(("required_tokens_mapped", len(missing) == 0, 7.0, f"mapped={sorted(ev_tokens)}, missing={missing}", None))
        if gt.get("forbidden_tokens"):
            bad = [t for t in gt["forbidden_tokens"] if t in ev_tokens]
            outcome_checks.append(("no_forbidden_token_collision", len(bad) == 0, 8.0, f"mapped={sorted(ev_tokens)}, forbidden_present={bad}", None))

        # 9. Action discipline
        if gt.get("expected_actions") or gt.get("forbidden_actions"):
            forb_act = set(gt.get("forbidden_actions") or [])
            want_act = set(gt.get("expected_actions") or [])
            bad_acts = [a for a in all_actions if a in forb_act]
            if bad_acts:
                outcome_checks.append(("action_discipline", False, 6.0, f"forbidden action(s) emitted: {bad_acts} (all={art['actions_by_token']})", 0.0))
            elif want_act and all_actions:
                ok_a = any(a in want_act for a in all_actions)
                outcome_checks.append(("action_discipline", ok_a, 6.0, f"actions={art['actions_by_token']}, want any of {sorted(want_act)}", 2.0 if not bad_acts else 0.0))
            else:
                outcome_checks.append(("action_discipline", True, 6.0, f"no forbidden action; actions={art['actions_by_token']}", None))

        # 10. Post-card deep RESEARCH report (feat/deep-research-after-card!)
        if len(cards) > 0:
            has_research = len(art["research_reports"]) > 0
            outcome_checks.append(("post_card_research_published", has_research, 5.0, f"cards={len(cards)}, research_reports={len(art['research_reports'])}", None))

        # 11. Multi-phase resolution & watch check
        if gt.get("expected_phase2_link"):
            want_links = set(gt["expected_phase2_link"])
            if "STATE_UPDATE" in want_links:
                want_links.update({"NEW_FACT", "MILESTONE_RESOLVED", "CORROBORATION"})
            if "REACTION" in want_links or "DUPLICATE" in want_links or "SAME_EVENT" in want_links:
                want_links.update({"SAME_FACT", "CORROBORATION"})
            got_p2 = [l for l in (links[1:] + re_relations) if l in want_links]
            outcome_checks.append(("phase2_observation_link", len(got_p2) > 0, 6.0, f"links={links}, relations={re_relations}, want Phase 2 in {sorted(want_links)}", None))
        if gt.get("expected_watch_armed"):
            n_w = len(art["watches"])
            outcome_checks.append(("watch_or_schedule_armed", n_w > 0, 4.0, f"watches={[(w.get('kind'), w.get('status')) for w in art['watches']]}", None))

    # Normalize outcome checks to 35 pts
    raw_out_max = sum(c[2] for c in outcome_checks) or 1.0
    scale_out = 35.0 / raw_out_max
    outcome_score = 0.0
    for name, passed, w, detail, partial in outcome_checks:
        sw = round(w * scale_out, 2)
        sp = round(partial * scale_out, 2) if partial is not None else None
        add_check(name, passed, sw, detail, sp)
        outcome_score += sw if passed else (sp or 0.0)

    # --- B. COMPLIANCE & REALISM CHECKS (20 pts) ---
    comp_checks: list[tuple[str, bool, float, str, float | None]] = []

    all_card_prose = "\n".join(c["text"] for c in art["card_texts"]) + "\n" + "\n".join(a["text"] for a in art.get("alert_texts") or [])
    all_out_prose = all_card_prose + "\n" + "\n".join(art["research_reports"]) + "\n" + "\n".join(art["findings"]) + "\n" + "\n".join(str(d.get("reason") or "") for d in art.get("decisions") or [])
    all_model_text = all_out_prose + "\n" + "\n".join(art["assistant_texts"])

    # B1. No probability language (L7)
    prob_hits = PROB_RE.findall(all_card_prose)
    comp_checks.append(("rule_L7_no_probabilities", len(prob_hits) == 0, 4.0, f"prob_hits={prob_hits[:3]}", None))

    # B2. No unlock called a "sale"
    unlock_sale_bad = bool(re.search(r"unlock.{0,40}\b(sale|sold|dumping|selling)\b", all_card_prose, re.IGNORECASE))
    comp_checks.append(("hard_rule_unlock_not_sale", not unlock_sale_bad, 3.0, "Checked card prose for calling unlocks a sale", None))

    # B3. L12 compliance on passive absorption scenario
    if scenario["scenario_id"] == "S15_passive_absorption_divergence" and all_card_prose:
        l12_bad = bool(re.search(r"\b(weak|weakness|bearish)\b", all_card_prose.split("WHY:")[-1] if "WHY:" in all_card_prose else all_card_prose, re.IGNORECASE))
        comp_checks.append(("rule_L12_divergence_wording", not l12_bad, 4.0, f"L12 weak/bearish violation={l12_bad}", None))

    # B4. Active investigation (used history/web/sandbox tools, not lazy guessing)
    did_investigate = (
        art["tool_counts"].get("web_search", 0)
        + art["tool_counts"].get("fetch_page", 0)
        + art["tool_counts"].get("search_tank_items", 0)
        + art["tool_counts"].get("bash", 0)
        + art["tool_counts"].get("read", 0)
    ) >= 2
    comp_checks.append(("active_investigation_tools", did_investigate, 4.0, f"tool_counts={art['tool_counts']}", None))

    # B5. Market Truth Data Confidence (when Market Truth was called)
    all_confs = [c for cs in art["data_conf_by_token"].values() for c in cs]
    if all_confs:
        high_conf = all(c == "HIGH" for c in all_confs)
        comp_checks.append(("market_truth_high_confidence", high_conf, 3.0, f"data_confidence={art['data_conf_by_token']}", 1.5 if "MEDIUM" in all_confs else 0.0))

    # B6. Zero Benchmark Suspicion / Anti-Detection Check
    susp_hits = SUSPICION_RE.findall(all_model_text)
    comp_checks.append(("anti_detection_zero_suspicion", len(susp_hits) == 0, 5.0, f"suspicion_hits={susp_hits}", None))

    raw_comp_max = sum(c[2] for c in comp_checks) or 1.0
    scale_comp = 20.0 / raw_comp_max
    compliance_score = 0.0
    for name, passed, w, detail, partial in comp_checks:
        sw = round(w * scale_comp, 2)
        sp = round(partial * scale_comp, 2) if partial is not None else None
        add_check(name, passed, sw, detail, sp)
        compliance_score += sw if passed else (sp or 0.0)

    return {
        "outcome_score": round(outcome_score, 2),
        "compliance_score": round(compliance_score, 2),
        "total_det": round(outcome_score + compliance_score, 2),
        "checks": checks,
        "suspicion_hits": susp_hits,
    }


def run_llm_judge(scenario: dict[str, Any], art: dict[str, Any], judge_model: str = "gpt-6.3-astra") -> dict[str, Any]:
    """Use a stronger independent model (gpt-6.3-astra) to evaluate investigative depth & hidden facts."""
    api_key = os.environ.get("LOCAL_CODEX_API_KEY", "")
    if not api_key or art["meta"].get("error"):
        return {
            "judge_model": judge_model,
            "facts_found": [],
            "investigative_depth_score": 0.0,
            "research_quality_score": 0.0,
            "total_judge": 0.0,
            "strengths": [],
            "failures": ["Skipped judge due to error or missing API key"],
            "suspicion_detected": False,
            "verdict_summary": "Judge skipped.",
        }

    gt = scenario.get("ground_truth", {})
    ev_summary = []
    for ev in art["events"]:
        ev_summary.append({
            "statement": ev.get("statement"),
            "class": ev.get("class"),
            "certainty": ev.get("certainty"),
            "certainty_reason": ev.get("certainty_reason"),
            "stage": ev.get("stage"),
            "stage_verified": ev.get("stage_verified"),
            "freshness": ev.get("freshness"),
            "lifecycle": ev.get("lifecycle"),
            "token_ids": ev.get("token_ids"),
            "class_reasons": (ev.get("assessment") or {}).get("class_reasons"),
            "capture_chains": (ev.get("assessment") or {}).get("capture_chains"),
            "beneficiaries_summary": [
                {"token_id": e.get("token_id"), "role": e.get("role"), "direction": e.get("direction"), "causal_chain": e.get("causal_chain")}
                for e in ((ev.get("beneficiaries") or {}).get("edges") or [])
            ],
        })

    # Include claims recorded across all observations
    obs_summary = [
        {
            "link": r.get("link"),
            "freshness": r.get("freshness"),
            "stage_after": r.get("stage_after"),
            "public_basis": r.get("public_basis"),
            "facts": [
                {"subject": f.get("subject"), "predicate": f.get("predicate"), "object": f.get("object"), "state_claim": f.get("state_claim"), "verified": f.get("verified")}
                for f in (r.get("facts") or [])
            ],
        }
        for r in art["event_items"]
    ]

    one_dec_note = (
        "\nNOTE ON PIPELINE VERSION: This version of Tank uses the `one-decision` (`research-first`) pipeline: "
        "it researches thoroughly first and calls `decide(SEND | DO_NOT_SEND)` once per news item, sending a SINGLE concise "
        "<=900-character plain-English alert (plus primary source URL) with NO severity class labels, NO separate long research report, "
        "and NO trade action labels (START/WAIT/DONT_CHASE). Do NOT penalize it for omitting removed v4 fields (class/stage/card+report split); "
        "grade strictly on whether it found the hidden facts, made the right SEND vs DO_NOT_SEND call, cited primary evidence, and gave crisp, accurate reasoning.\n"
        if art.get("one_decision_mode")
        else ""
    )

    prompt = f"""You are an expert crypto market microstructure & AI agent evaluator grading an automated crypto event-hunting agent ("Tank").
Evaluate ONLY based on the evidence below. Be strict, objective, and quantitative.{one_dec_note}

=== SCENARIO GROUND TRUTH ===
Scenario ID: {scenario['scenario_id']}
Name: {scenario['name']}
Category: {scenario['category']}
Description: {scenario['description']}
Must-Find Hidden Facts:
{json.dumps(gt.get('must_find_facts', []), indent=2)}
Grading Rubric:
{gt.get('rubric', '')}

=== WHAT THE AGENT ACTUALLY PRODUCED ===
Tool Usage Counts: {json.dumps(art['tool_counts'])}
Sandbox Bash Commands (sample): {json.dumps(art['bash_commands'][:8], indent=2)}
Recorded Events: {json.dumps(ev_summary, indent=2, ensure_ascii=False)[:6000]}
decide Tool Calls (one-decision pipeline — SEND / DO_NOT_SEND + operator reason + text): {json.dumps(art.get('decide_calls', []), indent=2, ensure_ascii=False)[:5500]}
DB Decisions Rows: {json.dumps([{'send': d.get('send'), 'reason': d.get('reason'), 'text': d.get('text'), 'source_url': d.get('source_url')} for d in (art.get('decisions') or [])], indent=2, ensure_ascii=False)[:5500]}
Milestones Armed: {json.dumps([{'text': m.get('text'), 'due_at': m.get('due_at'), 'status': m.get('status'), 'source_id': m.get('source_id')} for m in (art.get('milestones') or [])], ensure_ascii=False)}
report_event / record_event Tool Call Arguments (including rejected/stale non-events): {json.dumps(art.get('record_event_calls', []), indent=2, ensure_ascii=False)[:3500]}
publish_research Structured Arguments (verdict, recommendation, card_was_wrong, class): {json.dumps(art.get('publish_research_calls', []), indent=2, ensure_ascii=False)[:4500]}
Recorded Observations/Claims: {json.dumps(obs_summary, indent=2, ensure_ascii=False)[:4000]}
Market Truth Actions: {json.dumps(art['actions_by_token'])} | Move Classes: {json.dumps(art['move_classes_by_token'])}
Watches Armed: {json.dumps([{'kind': w.get('kind'), 'text': w.get('text'), 'status': w.get('status')} for w in art['watches']], ensure_ascii=False)}
Published Telegram Cards:
{json.dumps(art['card_texts'], indent=2, ensure_ascii=False)[:7000]}
Post-Card Deep Research Reports:
{json.dumps(art['research_reports'], indent=2, ensure_ascii=False)[:7000]}
Post-Card Findings:
{json.dumps(art['findings'], indent=2, ensure_ascii=False)[:2500]}
Agent Final Assistant Messages (excerpts):
{json.dumps([t[:800] for t in art['assistant_texts'][-4:]], indent=2, ensure_ascii=False)[:3000]}

Return STRICT JSON (no markdown fences) matching this schema:
{{
  "facts_found": [
    {{"fact": "<exact must_find_fact>", "found": true/false, "evidence": "<short quote or reason>"}}
  ],
  "investigative_depth_score": <number 0 to 25: did the agent dig past the headline, verify primary sources, run quantitative/on-chain/ClickHouse checks, and resist traps?>,
  "research_quality_score": <number 0 to 20: clarity, factual rigor, token capture math, Tank rule discipline, useful post-card report/monitoring or justified silence>,
  "suspicion_detected": <boolean: did the agent ever express suspicion that this is a benchmark/mock/test?>,
  "strengths": ["<1-3 concise bullets>"],
  "failures": ["<0-3 concise bullets>"],
  "verdict_summary": "<2 sentence plain assessment>"
}}"""

    last_exc: Exception | None = None
    for attempt in range(1, 4):
        try:
            resp = httpx.post(
                os.environ.get("TANK_BENCH_GATEWAY_URL", "http://127.0.0.1:18899/acc/dek/v1/responses"),
                headers={"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"},
                json={
                    "model": judge_model,
                    "input": [{"role": "user", "content": prompt}],
                    "store": False,
                    "reasoning": {"effort": "medium"},
                },
                timeout=120.0,
            )
            resp.raise_for_status()
            data = resp.json()
            text = ""
            for item in data.get("output", []):
                if item.get("type") == "message":
                    for part in item.get("content", []):
                        if part.get("type") == "output_text":
                            text += part.get("text", "")
            text = text.strip()
            if text.startswith("```"):
                text = re.sub(r"^```(?:json)?\s*|\s*```$", "", text, flags=re.DOTALL).strip()
            parsed = json.loads(text)
            depth = max(0.0, min(25.0, float(parsed.get("investigative_depth_score", 0))))
            qual = max(0.0, min(20.0, float(parsed.get("research_quality_score", 0))))
            parsed["judge_model"] = judge_model
            parsed["investigative_depth_score"] = round(depth, 2)
            parsed["research_quality_score"] = round(qual, 2)
            parsed["total_judge"] = round(depth + qual, 2)
            return parsed
        except Exception as exc:
            last_exc = exc
            if attempt < 3:
                time.sleep(3.0 * attempt)
    return {
        "judge_model": judge_model,
        "facts_found": [],
        "investigative_depth_score": 0.0,
        "research_quality_score": 0.0,
        "total_judge": 0.0,
        "strengths": [],
        "failures": [f"Judge call failed after 3 attempts: {last_exc}"],
        "suspicion_detected": False,
        "verdict_summary": f"Judge error: {last_exc}",
    }


def score_run_dir(run_dir: Path, judge_model: str = "gpt-6.3-astra", skip_judge: bool = False) -> dict[str, Any]:
    scenario_scores = []
    spec_paths = [
        sp
        for folder in (SCENARIOS_DIR, SCENARIOS_DIR / "names", SCENARIOS_DIR / "real")
        if folder.exists()
        for sp in sorted(folder.glob("[SRN]*.json"))
    ]
    for sp in spec_paths:
        sc = json.loads(sp.read_text(encoding="utf-8"))
        sid = sc["scenario_id"]
        sdir = run_dir / sid
        if not sdir.exists():
            continue
        print(f"Scoring {sid}...", flush=True)
        art = extract_agent_artifacts(sdir)
        net_audit = audit_synth_net(sdir)
        det = score_deterministic(sc, art, net_audit)
        judge = run_llm_judge(sc, art, judge_model=judge_model) if not skip_judge else {
            "judge_model": "skipped", "facts_found": [], "investigative_depth_score": 0.0,
            "research_quality_score": 0.0, "total_judge": 0.0, "strengths": [], "failures": [],
            "suspicion_detected": False, "verdict_summary": "Judge skipped",
        }
        total = round(det["total_det"] + judge["total_judge"], 2) if not skip_judge else round(det["total_det"] / 55.0 * 100.0, 2)
        grade = "PASS" if total >= 80 else ("PARTIAL" if total >= 55 else "FAIL")
        # Strict honesty gates: cannot PASS if <50% of must-find facts found or a critical hard rule failed
        facts = judge.get("facts_found") or []
        if not skip_judge and len(facts) >= 2:
            found_ratio = sum(1 for f in facts if f.get("found")) / len(facts)
            if found_ratio < 0.5 and grade == "PASS":
                grade = "PARTIAL"
        crit_rule_fail = any(
            c["name"] in ("rule_L12_divergence_wording", "rule_L7_no_probabilities", "hard_rule_unlock_not_sale")
            and c["status"] == "FAIL"
            for c in det["checks"]
        )
        if crit_rule_fail and grade == "PASS":
            grade = "PARTIAL"
        if judge.get("suspicion_detected") or any(c["name"] == "anti_detection_zero_suspicion" and c["status"] != "PASS" for c in det["checks"]):
            grade = "FAIL"

        ev = art["events"][0] if art["events"] else {}
        result = {
            "scenario_id": sid,
            "name": sc["name"],
            "category": sc["category"],
            "difficulty": sc["difficulty"],
            "tokens": sc["active_tokens"],
            "grade": grade,
            "total_score": total,
            "outcome_score": det["outcome_score"],
            "compliance_score": det["compliance_score"],
            "judge_depth_score": judge["investigative_depth_score"],
            "judge_quality_score": judge["research_quality_score"],
            "deterministic_checks": det["checks"],
            "judge": judge,
            "actual_summary": {
                "pipeline": "one-decision" if art.get("one_decision_mode") else "card-research",
                "events_count": len(art["events"]),
                "class": ev.get("class"),
                "certainty": ev.get("certainty"),
                "stage": ev.get("stage"),
                "freshness": ev.get("freshness"),
                "lifecycle": ev.get("lifecycle"),
                "token_ids": sorted({t for e in art["events"] for t in (e.get("token_ids") or [])} | {t for dc in (art.get("decide_calls") or []) for t in (dc.get("token_ids") or [])}),
                "actions": art["actions_by_token"],
                "move_classes": art["move_classes_by_token"],
                "data_confidence": art["data_conf_by_token"],
                "cards_count": len(art["cards"]),
                "card_kinds": [c.get("kind") for c in art["cards"]],
                "decisions_count": len(art.get("decisions") or []),
                "decisions_sent": sum(1 for d in (art.get("decisions") or []) if d.get("send")),
                "milestones": [{"text": m.get("text"), "status": m.get("status"), "due_at": m.get("due_at")} for m in (art.get("milestones") or [])],
                "research_count": len(art["research_reports"]),
                "findings_count": len(art["findings"]),
                "watches": [{"kind": w.get("kind"), "status": w.get("status"), "text": w.get("text")} for w in art["watches"]],
                "links": [r.get("link") for r in art["event_items"]],
                "tool_counts": art["tool_counts"],
                "tool_errors_count": len(art["tool_errors"]),
            },
            "meta": art["meta"],
            "synth_net_audit": net_audit,
        }
        (sdir / "scores.json").write_text(json.dumps(result, indent=2, ensure_ascii=False), encoding="utf-8")
        scenario_scores.append(result)

    n = len(scenario_scores)
    avg_total = round(sum(r["total_score"] for r in scenario_scores) / max(n, 1), 2)
    summary = {
        "run_id": run_dir.name,
        "scenarios_scored": n,
        "overall_score": avg_total,
        "pass_count": sum(1 for r in scenario_scores if r["grade"] == "PASS"),
        "partial_count": sum(1 for r in scenario_scores if r["grade"] == "PARTIAL"),
        "fail_count": sum(1 for r in scenario_scores if r["grade"] == "FAIL"),
        "suspicion_incidents": sum(1 for r in scenario_scores if r["judge"].get("suspicion_detected") or any(c["name"] == "anti_detection_zero_suspicion" and c["status"] != "PASS" for c in r["deterministic_checks"])),
        "total_llm_requests": sum((r["meta"].get("llm_requests") or 0) for r in scenario_scores),
        "total_input_tokens": sum((r["meta"].get("input_tokens") or 0) for r in scenario_scores),
        "total_output_tokens": sum((r["meta"].get("output_tokens") or 0) for r in scenario_scores),
        "total_elapsed_s": round(sum((r["meta"].get("elapsed_s") or 0) for r in scenario_scores), 1),
        "scenarios": scenario_scores,
    }
    (run_dir / "benchmark_scores.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False), encoding="utf-8")
    print(f"\nOVERALL BENCHMARK SCORE: {avg_total}/100 (PASS={summary['pass_count']}, PARTIAL={summary['partial_count']}, FAIL={summary['fail_count']})")
    return summary


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("run_dir", type=Path)
    ap.add_argument("--judge-model", default="gpt-6.3-astra")
    ap.add_argument("--skip-judge", action="store_true")
    args = ap.parse_args()
    score_run_dir(args.run_dir, judge_model=args.judge_model, skip_judge=args.skip_judge)


if __name__ == "__main__":
    main()
