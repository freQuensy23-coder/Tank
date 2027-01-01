#!/usr/bin/env python3
"""
End-to-end Benchmark Runner for Tank V0 (feat/deep-research-after-card).

Runs the real Go `tank serve` monolith against:
  - Isolated PostgreSQL 16 (real migrations, real 22-token sheets, supply_obs)
  - Isolated ClickHouse 25.8 (9-day multi-venue market data + live ticker)
  - Isolated `--internal` Docker network (ZERO outbound internet possible!)
  - Real `tank-bench-sandbox:latest` container (bash, read/write/edit/grep/web_fetch)
  - Hermetic `synth-net` HTTP/HTTPS MITM proxy + BM25 search + feeds + APIs
  - Real LLM via local Codex Responses gateway (default: gpt-6.1-sol)
"""

from __future__ import annotations

import argparse
import base64
import concurrent.futures
import json
import os
import random
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import uuid
from datetime import datetime, timedelta, timezone
from functools import partial
from pathlib import Path
from typing import Any

import httpx
import psycopg
import yaml

ROOT = Path(__file__).resolve().parent.parent
CA_DIR = ROOT / "bin" / "ca" if (ROOT / "bin" / "ca" / "egress-root-ca.key").exists() else ROOT / "harness" / "ca"
DEFAULT_LLM_URL = os.environ.get("TANK_BENCH_LLM_URL", "http://127.0.0.1:18899/acc/dek/v1/responses")
SANDBOX_IMAGE = "tank-bench-sandbox:latest"
STOP = threading.Event()
SCENARIOS_DIR = ROOT / "scenarios"
BG_CORPUS = SCENARIOS_DIR / "background_corpus.json"
TOKEN_RESEARCH_DIR = Path(os.environ.get("TANK_BENCH_TOKEN_SHEETS", "/home/private/tank-token-research"))

sys.path.insert(0, str(ROOT / "harness"))
from build_tank import TankBuild, discover_tank_dir, ensure_tank_child  # noqa: E402
from market_seeder import MarketWorld  # noqa: E402
from real_market import RealMarket  # noqa: E402
from search_desk import SearchDesk  # noqa: E402
from sheets_as_of import WRITTEN  # noqa: E402
from time_guard import TimeGuard  # noqa: E402
from token_replay import TokenReplay, markets, renamed  # noqa: E402

PACKS = {"synthetic": SCENARIOS_DIR, "real": SCENARIOS_DIR / "real", "names": SCENARIOS_DIR / "names"}
REPLAY_LEAD_S = 80
POST_NUMBER = re.compile(r"__XID_(-?\d+)(?:_\d+)?__")
REAL_DIR = ROOT / "bin" / "real"
WORLD_LEAD_S = 100
FAKETIME_LIB = "/usr/lib/x86_64-linux-gnu/faketime/libfaketime.so.1"
SYNTHNET_IMAGE = os.environ.get("TANK_BENCH_SYNTHNET_IMAGE", "tank-bench-synthnet:latest")

ALERTS_CHAT = -1002384910112
OPS_CHAT = -1002384910113
ADMIN_PW = "tk_admin_9f3a7c2e1b"
TANK_PW = "tk_svc_4d8e2a6f9c"
AGENT_PW = "tk_ro_7b1c5e9a3d"
REPLAY_PW = "tk_rpl_2e6a8c4f1b"
OMA_PW = "tk_oma_5c9d1e3a7f"


def run_cmd(cmd: list[str], check: bool = True, input_bytes: bytes | None = None) -> subprocess.CompletedProcess[bytes]:
    res = subprocess.run(cmd, input=input_bytes, capture_output=True)
    if check and res.returncode != 0:
        raise RuntimeError(f"Command failed ({res.returncode}): {' '.join(cmd)}\nSTDOUT: {res.stdout.decode(errors='replace')}\nSTDERR: {res.stderr.decode(errors='replace')}")
    return res


def docker_published_port(container: str, port_spec: str) -> str:
    out = run_cmd(["docker", "port", container, port_spec]).stdout.decode().strip().splitlines()[0]
    return out.strip()


class TankGone(RuntimeError):
    """The Tank under test has ended, so nothing is left to wait for."""


def wait_until(desc: str, fn, timeout_s: float = 120.0, poll_s: float = 0.5) -> Any:
    deadline = time.monotonic() + timeout_s
    last_err = None
    while time.monotonic() < deadline:
        if STOP.is_set():
            raise RuntimeError("Stopped by the tester")
        try:
            val = fn()
            if val:
                return val
        except TankGone:
            raise
        except Exception as e:
            last_err = e
        time.sleep(poll_s)
    raise TimeoutError(f"Timed out after {timeout_s}s waiting for: {desc} (last_err={last_err})")


def sheets_for(scenario: dict[str, Any]) -> Path:
    """Choose the token sheets: a real case that is older than the sheets gets its own, without what came later."""
    live = scenario.get("live")
    if not live or datetime.fromisoformat(live["cutoff"]) >= datetime.fromisoformat(WRITTEN):
        return TOKEN_RESEARCH_DIR
    folder = REAL_DIR / "sheets" / scenario["scenario_id"]
    if not folder.exists():
        raise SystemExit(f"{scenario['scenario_id']} is older than the token sheets. Run harness/sheets_as_of.py first.")
    return folder


def check_certificate() -> None:
    """Refuse a run in which the sandbox could not open a page: the proxy and the sandbox have to know one certificate."""
    name = CA_DIR / "egress-root-ca"
    inside = run_cmd(["docker", "run", "--rm", "--entrypoint", "cat", SANDBOX_IMAGE, "/usr/local/share/ca-certificates/egress-root-ca.crt"]).stdout
    keys = {
        run_cmd(["openssl", "pkey", "-in", f"{name}.key", "-pubout"]).stdout,
        run_cmd(["openssl", "x509", "-in", f"{name}.crt", "-noout", "-pubkey"]).stdout,
        run_cmd(["openssl", "x509", "-noout", "-pubkey"], input_bytes=inside).stdout,
    }
    if len(keys) != 1:
        raise SystemExit(f"The certificate in {CA_DIR}, its key and the one inside {SANDBOX_IMAGE} differ. Run harness/build.sh.")


def opened_by_sandbox(audit: Path) -> int:
    """Count the requests that came from inside the sandbox."""
    if not audit.exists():
        return 0
    with audit.open(encoding="utf-8", errors="replace") as lines:
        return sum('"caller":"sandbox"' in line for line in lines)


def _codex_api_key() -> str:
    key = os.environ.get("LOCAL_CODEX_API_KEY", "").strip()
    if key:
        return key
    bashrc = Path.home() / ".bashrc"
    if bashrc.exists():
        for line in bashrc.read_text(encoding="utf-8", errors="ignore").splitlines():
            m = re.match(r"^\s*(?:export\s+)?LOCAL_CODEX_API_KEY=(.+)$", line)
            if m:
                return m.group(1).strip().strip('"').strip("'")
    return ""


def finished(case_dir: Path) -> dict[str, Any] | None:
    """Return the result of a case that already has a clean one, so that a stopped run can go on."""
    path = case_dir / "run_meta.json"
    meta = json.loads(path.read_text(encoding="utf-8")) if path.exists() else {"error": "not run yet"}
    if meta.get("error") or meta.get("warning"):
        return None
    serve_log = case_dir / "serve.log"
    if serve_log.exists():
        txt = serve_log.read_text(encoding="utf-8", errors="ignore")
        if "status=429" in txt or "usage_limit_reached" in txt:
            return None
    return meta


def build_sources_yaml(scenario: dict[str, Any], orig_sources_path: Path) -> str:
    """Build a realistic sources.yaml containing only the sources active in this scenario (fast 2s polling)."""
    with open(orig_sources_path, "r", encoding="utf-8") as f:
        full = yaml.safe_load(f)

    needed_ids: set[str] = set()
    for fi in scenario.get("feeds", []):
        needed_ids.add(fi["source_id"])
    if scenario.get("x_posts"):
        needed_ids.add("S29")
    if not needed_ids:
        needed_ids.add("S33")

    selected = []
    for src in full["sources"]:
        if src["source_id"] in needed_ids:
            s_copy = json.loads(json.dumps(src))
            s_copy["interval_s"] = 2
            for feed in s_copy.get("feeds", []):
                feed["interval_s"] = 2
            # For multi-feed sources like S03 (Federal Register) or S09 (Binance) or S23 (Gov forums),
            # narrow to the matching feed URLs if specified in scenario feeds so polling is fast and clean.
            scen_hosts = {fi["feed_host"].lower().removeprefix("www.") for fi in scenario.get("feeds", []) if fi["source_id"] == src["source_id"]}
            if scen_hosts and len(s_copy.get("feeds", [])) > 1:
                scen_paths = {fi["feed_path"] for fi in scenario.get("feeds", []) if fi["source_id"] == src["source_id"]}
                by_path = [fd for fd in s_copy["feeds"] if fd["url"].endswith(tuple(scen_paths))]
                by_host = [fd for fd in s_copy["feeds"] if any(h in fd["url"].lower() for h in scen_hosts)]
                matching_feeds = [fd for fd in by_path if fd in by_host] or by_path or by_host
                if matching_feeds:
                    s_copy["feeds"] = matching_feeds[:1]
            selected.append(s_copy)

    out_doc = {
        "version": full.get("version", "baseline-2.3"),
        "contact_email": full.get("contact_email", "inbox@ai.com"),
        "evidence_user_agent": full.get("evidence_user_agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36"),
        "sources": selected,
    }
    return yaml.safe_dump(out_doc, sort_keys=False)


def render_telegram_feed(sent_msgs: list[dict[str, Any]], db_telegram: list[dict[str, Any]]) -> str:
    lines = ["# Telegram Output Transcript\n"]
    alerts = [m for m in sent_msgs if m.get("chat_id") == ALERTS_CHAT]
    ops = [m for m in sent_msgs if m.get("chat_id") == OPS_CHAT]

    lines.append(f"## Tank Alerts ({len(alerts)} messages)\n")
    for m in alerts:
        lines.append(f"### [{m['seq']}] {m['method']} (msg_id={m['message_id']}, reply_to={m.get('reply_to', 0)}) @ {m['ts']}")
        body = {}
        try:
            body = json.loads(m.get("raw_body", "{}"))
        except Exception:
            pass
        text = body.get("text") or m.get("text") or ""
        if not text and "message" in body:
            # Rich message payload
            text = json.dumps(body["message"], indent=2, ensure_ascii=False)
        lines.append("```")
        lines.append(text)
        lines.append("```\n")

    lines.append(f"\n## Tank Ops ({len(ops)} messages)\n")
    for m in ops[-10:]:
        lines.append(f"- [{m['seq']}] {m['method']} msg_id={m['message_id']} @ {m['ts']}: `{(m.get('text') or '')[:220]}`")
    return "\n".join(lines)


def build_timeline(out_dir: Path, db_dumps: dict[str, Any]) -> list[dict[str, Any]]:
    """Build a unified chronological timeline across LLM calls, tool calls, synth-net, and Telegram."""
    events: list[dict[str, Any]] = []

    # 1. Agent messages (inputs, assistant tool calls, tool results)
    for m in db_dumps.get("agent_messages") or []:
        kind = m.get("kind")
        ts = m.get("created_at") or ""
        content = m.get("content") or {}
        if kind == "INPUT":
            payload = content.get("payload") or {}
            events.append({
                "ts": ts,
                "category": "INPUT",
                "detail": f"{payload.get('kind', 'INPUT')} (session={m.get('session_id')})",
                "summary": json.dumps(payload, ensure_ascii=False)[:400],
            })
        elif kind == "ASSISTANT":
            blocks = content.get("content_blocks") or []
            tool_names = []
            text_parts = []
            for b in blocks:
                if b.get("type") == "function_tool_call":
                    fc = b.get("function_tool_call") or {}
                    tool_names.append(f"{fc.get('name')}({str(fc.get('arguments', ''))[:160]})")
                elif b.get("type") == "text":
                    text_parts.append(str(b.get("text", ""))[:240])
            events.append({
                "ts": ts,
                "category": "ASSISTANT",
                "detail": ", ".join(tool_names) if tool_names else "final_text",
                "summary": " | ".join(text_parts)[:400] if text_parts else "; ".join(tool_names)[:400],
            })
        elif kind == "TOOL_RESULT":
            events.append({
                "ts": ts,
                "category": "TOOL_RESULT",
                "detail": f"{m.get('tool')} -> {m.get('tool_status')}",
                "summary": str(content.get("text", ""))[:350],
            })

    # 2. Synth-net audit entries (excluding noisy empty feed polls)
    audit_path = out_dir / "synth_net_log.jsonl"
    if audit_path.exists():
        for line in audit_path.read_text(encoding="utf-8", errors="replace").splitlines():
            if not line.strip():
                continue
            try:
                a = json.loads(line)
            except Exception:
                continue
            if a.get("handler") in ("telegram", "capture_streams") and a.get("path", "").endswith("getUpdates"):
                continue
            if a.get("handler") in ("feed", "apify_x", "capture_streams"):
                continue
            events.append({
                "ts": a.get("ts", ""),
                "category": f"NET:{a.get('caller','?')}:{a.get('handler','?')}",
                "detail": f"{a.get('method')} {a.get('host')}{a.get('path')} -> {a.get('status')} (phase={a.get('phase')})",
                "summary": f"q={a.get('search_query')} hits={a.get('search_hits')} matched={a.get('matched_id')}" if a.get("search_query") else f"matched={a.get('matched_id')} query={a.get('query','')[:140]}",
            })

    # 3. Telegram cards, alerts & answers
    decisions_by_id = {d.get("decision_id"): d for d in (db_dumps.get("decisions") or []) if d.get("decision_id")}
    for tm in db_dumps.get("telegram_messages") or []:
        if tm.get("chat_id") == ALERTS_CHAT:
            summary_txt = ""
            if tm.get("kind") == "ALERT" and tm.get("decision_id") in decisions_by_id:
                dec = decisions_by_id[tm["decision_id"]]
                summary_txt = str(dec.get("text") or "")
                if dec.get("source_url"):
                    summary_txt += f" ({dec['source_url']})"
            else:
                summary_txt = str(tm.get("content", ""))
            events.append({
                "ts": tm.get("sent_at") or tm.get("created_at") or "",
                "category": f"TELEGRAM:{tm.get('kind')}",
                "detail": f"status={tm.get('status')} dedup={tm.get('dedup_key')}",
                "summary": summary_txt[:400],
            })

    events.sort(key=lambda x: x.get("ts", ""))
    with open(out_dir / "timeline.jsonl", "w", encoding="utf-8") as f:
        for e in events:
            f.write(json.dumps(e, ensure_ascii=False) + "\n")
    return events


def with_post_numbers(text: str, news_at: float) -> str:
    """Give invented posts on X numbers that belong to their times, because a number tells the time of its post."""

    def number(found: re.Match[str]) -> str:
        moment = int((news_at + int(found[1]) * 60) * 1000)
        return str(((moment - 1288834974657) << 22) | random.Random(found[0]).getrandbits(22))

    return POST_NUMBER.sub(number, text)


def registry_of(scenario: dict[str, Any], tank_dir: Path | None = None) -> dict[str, Any]:
    """Read the registry of Tank, with the token that a case adds."""
    base_dir = tank_dir or discover_tank_dir()
    registry = yaml.safe_load((base_dir / "config" / "registry.yaml").read_text(encoding="utf-8"))
    for section, rows in (scenario.get("registry_add") or {}).items():
        known = {json.dumps(row.get("entity_id")) for row in registry[section]} if section == "entities" else set()
        registry[section] += [row for row in rows if json.dumps(row.get("entity_id")) not in known]
    if "replayed_token" in scenario:
        token_id = scenario["replayed_token"]["token_id"]
        sample = next(i for i in registry["instruments"] if i["market_type"] == "SPOT")
        for market in markets(token_id):
            symbol, name = (renamed(market[k], token_id.split(":")[1]) for k in ("venue_symbol", "instrument_id"))
            registry["instruments"].append(sample | market | {"instrument_id": name, "venue_symbol": symbol})
    return registry


def faked_clock(shift_s: int) -> dict[str, str]:
    """Environment of a program that lives at another time; its waiting times stay real."""
    return {"LD_PRELOAD": FAKETIME_LIB, "FAKETIME": f"{shift_s:+d}", "FAKETIME_DONT_FAKE_MONOTONIC": "1"}


def normalize_synthetic_dates(obj: Any, now_utc: datetime) -> Any:
    """Replace hardcoded synthetic anchor dates (Dec 25 / Dec 30, 2026) and {{T±Nd_*}} tokens with dates relative to now_utc."""
    d_iso = now_utc.strftime("%Y-%m-%d")
    d_slash = now_utc.strftime("%Y/%m/%d")
    d_long = now_utc.strftime("%B %d, %Y").replace(" 0", " ")
    d_short = now_utc.strftime("%b %d").replace(" 0", " ")
    d_med = now_utc.strftime("%B %d").replace(" 0", " ")
    if isinstance(obj, str):
        s = (
            obj.replace("2026-12-25", d_iso)
            .replace("2026/12/25", d_slash)
            .replace("December 25, 2026", d_long)
            .replace("December 25", d_med)
            .replace("Dec 25", d_short)
            .replace("2026-12-30", d_iso)
            .replace("2026/12/30", d_slash)
            .replace("December 30, 2026", d_long)
            .replace("December 30", d_med)
            .replace("Dec 30", d_short)
        )
        if "{{T" in s:
            def _sub_rel(m: re.Match[str]) -> str:
                sign = -1 if m.group(1) == "-" else 1
                days = int(m.group(2))
                fmt = m.group(3)
                dt = now_utc + timedelta(days=sign * days)
                if fmt == "ISO":
                    return dt.strftime("%Y-%m-%d")
                if fmt == "SLASH":
                    return dt.strftime("%Y/%m/%d")
                if fmt == "LONG":
                    return dt.strftime("%B %d, %Y").replace(" 0", " ")
                if fmt == "SHORT":
                    return dt.strftime("%b %d").replace(" 0", " ")
                return dt.strftime("%Y-%m-%d")

            s = re.sub(r"\{\{T([+-])(\d+)d_(ISO|SLASH|LONG|SHORT)\}\}", _sub_rel, s)
        return s
    if isinstance(obj, list):
        return [normalize_synthetic_dates(x, now_utc) for x in obj]
    if isinstance(obj, dict):
        return {k: normalize_synthetic_dates(v, now_utc) for k, v in obj.items()}
    return obj


def _resolve_llm_key(key_env: str = "", key_file: str = "", protocol: str = "responses") -> str:
    if key_file:
        p = Path(key_file).expanduser()
        if p.exists():
            return p.read_text(encoding="utf-8").strip()
    if key_env:
        val = os.environ.get(key_env, "").strip()
        if val:
            return val
        for env_path in (Path.home() / ".hermes" / ".env", Path.home() / ".bashrc"):
            if env_path.exists():
                for line in env_path.read_text(encoding="utf-8", errors="ignore").splitlines():
                    m = re.match(rf"^\s*(?:export\s+)?{re.escape(key_env)}=(.+)$", line)
                    if m:
                        return m.group(1).strip().strip('"').strip("'")
    if protocol == "responses":
        return _codex_api_key()
    return ""


def run_scenario(
    scenario_path: Path,
    out_dir: Path,
    model: str = "gpt-6.3-astra",
    enable_browser: bool = False,
    own_login: bool = False,
    llm_url: str = DEFAULT_LLM_URL,
    reasoning_effort: str = "",
    llm_protocol: str = "responses",
    llm_key: str = "",
    llm_session_header: str = "",
    llm_headers_json: str = "",
    phase1_timeout_s: float = 3000.0,
    research_timeout_s: float = 3000.0,
    phase2_timeout_s: float = 3000.0,
    tank_build: TankBuild | None = None,
) -> dict[str, Any]:
    tank_build = tank_build or ensure_tank_child()
    tank_dir = tank_build.tank_dir
    cfg_src_dir = tank_dir / "config"
    bin_child = tank_build.binary
    build_sha = tank_build.sha
    replay_at = time.time() + REPLAY_LEAD_S
    scenario = json.loads(with_post_numbers(scenario_path.read_text(encoding="utf-8"), replay_at))
    if not scenario.get("live"):
        scenario = normalize_synthetic_dates(scenario, datetime.now(timezone.utc))
    replayed = "replayed_token" in scenario
    sid = scenario["scenario_id"]
    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "scenario_runtime.json").write_text(json.dumps(scenario, indent=2, ensure_ascii=False), encoding="utf-8")
    llm_log_dir = out_dir / "llm_logs"
    llm_log_dir.mkdir(parents=True, exist_ok=True)

    uid = uuid.uuid4().hex[:8]
    net_name = f"tank-bnet-{uid}"
    pg_name = f"tank-bpg-{uid}"
    ch_name = f"tank-bch-{uid}"
    gw_name = f"tank-bgw-{uid}"
    sandbox_prefix = f"tank-sbx-{uid}"

    tmp_dir = Path(tempfile.mkdtemp(prefix=f"tank-bench-{sid}-"))
    live = scenario.get("live")
    news_at = datetime.fromisoformat(live["cutoff"]).timestamp() if live else 0.0
    shift_s = int(news_at - time.time()) - WORLD_LEAD_S if live else 0
    clock = [part for name, value in faked_clock(shift_s).items() for part in ("-e", f"{name}={value}")] if live else []
    sandbox_image = f"tank-bench-sandbox:{uid}" if live else SANDBOX_IMAGE
    helpers: list[SearchDesk | TimeGuard] = []
    if live:
        history = REAL_DIR / "history" / f"{live['history']}.json"
        scenario["historical_items"] = json.loads(history.read_text(encoding="utf-8")) if history.exists() else []
    proc: subprocess.Popen | None = None
    market_world: MarketWorld | None = None
    started_at = time.time()

    print(f"\n[{sid}] Starting isolated benchmark environment (uid={uid}, model={model})...", flush=True)

    try:
        # 1. Create STRICT --internal Docker network (ZERO outbound internet!)
        run_cmd(["docker", "network", "create", "--internal", net_name])
        subnet = run_cmd(["docker", "network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}}", net_name]).stdout.decode().strip()

        # 2. Start PostgreSQL 16 (on default bridge for host access + connected to --internal net as `postgres`)
        run_cmd([
            "docker", "run", "-d", "--name", pg_name,
            "-p", "127.0.0.1::5432",
            "-e", f"POSTGRES_PASSWORD={ADMIN_PW}",
            "-e", "POSTGRES_DB=postgres",
            *(["--user", "postgres", *clock, "tank-bench-postgres:faketime"] if live else ["postgres:16-bookworm"]),
        ])
        run_cmd(["docker", "network", "connect", "--alias", "postgres", net_name, pg_name])
        pg_host_addr = docker_published_port(pg_name, "5432/tcp")

        # 3. Start ClickHouse 25.8 (on default bridge for host access + connected to --internal net as `clickhouse`)
        run_cmd([
            "docker", "run", "-d", "--name", ch_name,
            "-p", "127.0.0.1::8123",
            "-e", "CLICKHOUSE_USER=tank",
            "-e", f"CLICKHOUSE_PASSWORD={ADMIN_PW}",
            "-e", "CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1",
            "-e", f"TANK_DB_PASSWORD={ADMIN_PW}",
            "-e", f"TANK_AGENT_DB_PASSWORD={AGENT_PW}",
            "-v", f"{tank_dir}/deploy/clickhouse/initdb/10-tank-agent.sh:/tank-agent.sh:ro",
            "-v", f"{tank_dir}/internal/marketdb/clickhouse.sql:/clickhouse.sql:ro",
            "clickhouse/clickhouse-server:25.8",
        ])
        run_cmd(["docker", "network", "connect", "--alias", "clickhouse-db" if live else "clickhouse", net_name, ch_name])
        ch_inside = run_cmd(["docker", "inspect", "-f", f'{{{{(index .NetworkSettings.Networks "{net_name}").IPAddress}}}}', ch_name]).stdout.decode().strip()
        ch_host_addr = docker_published_port(ch_name, "8123/tcp")

        # Wait for Postgres and initialize roles + migrations
        wait_until("postgres ready", lambda: run_cmd(["docker", "exec", pg_name, "pg_isready", "-h", "127.0.0.1", "-U", "postgres"], check=False).returncode == 0, timeout_s=60)
        init_sql = f"""
CREATE ROLE tank LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '{TANK_PW}';
CREATE ROLE oma LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '{OMA_PW}';
CREATE ROLE tank_agent LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '{AGENT_PW}';
CREATE ROLE tank_replay_agent LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '{REPLAY_PW}';
ALTER ROLE tank_replay_agent SET default_transaction_read_only = on;
ALTER ROLE tank_agent SET default_transaction_read_only = on;
CREATE DATABASE tank OWNER tank;
REVOKE CONNECT ON DATABASE tank FROM PUBLIC;
GRANT CONNECT ON DATABASE tank TO tank, tank_agent;
"""
        run_cmd(["docker", "exec", "-i", pg_name, "psql", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1"], input_bytes=init_sql.encode())

        # Apply Tank SQL migrations as postgres (non-tank owner role)
        for path in sorted((tank_dir / "internal/store/migrations").glob("*.sql")):
            script = path.read_text(encoding="utf-8") + f"\nINSERT INTO tank.schema_migrations (version) VALUES ('{path.stem}');\n"
            run_cmd(["docker", "exec", "-i", pg_name, "psql", "-U", "postgres", "-d", "tank", "-1", "-v", "ON_ERROR_STOP=1"], input_bytes=script.encode())

        # Wait for ClickHouse and initialize tables + tank_agent user
        wait_until("clickhouse ready", lambda: run_cmd(["docker", "exec", ch_name, "clickhouse-client", "--user", "tank", "--password", ADMIN_PW, "--query", "SELECT 1"], check=False).returncode == 0, timeout_s=60)
        run_cmd(["docker", "exec", ch_name, "bash", "/tank-agent.sh"])
        run_cmd(["docker", "exec", ch_name, "clickhouse-client", "--user", "tank", "--password", ADMIN_PW, "--query", f"ALTER USER tank_agent HOST IP '172.30.60.10', IP '{subnet}'"])
        run_cmd(["docker", "exec", ch_name, "clickhouse-client", "--user", "tank", "--password", ADMIN_PW, "--queries-file", "/clickhouse.sql"])

        pg_tank_url = f"postgresql://tank:{TANK_PW}@{pg_host_addr}/tank"
        pg_admin_url = f"postgresql://postgres:{ADMIN_PW}@{pg_host_addr}/tank"
        ch_url = f"http://tank:{ADMIN_PW}@{ch_host_addr}"

        # 4. Seed PostgreSQL (token_sheets, supply_obs, historical_items) & ClickHouse (9-day multi-venue market data)
        print(f"[{sid}] Seeding PostgreSQL token sheets + supply & ClickHouse 9-day market data...", flush=True)
        registry_path = tmp_dir / "registry.yaml"
        registry_path.write_text(yaml.safe_dump(registry_of(scenario, tank_dir=tank_dir), sort_keys=False, allow_unicode=True), encoding="utf-8")
        market_world = (RealMarket if live else partial(TokenReplay, news_at=replay_at) if replayed else MarketWorld)(
            pg_url=pg_admin_url,
            ch_url=ch_url,
            registry_path=registry_path,
            token_research_dir=sheets_for(scenario),
            scenario_spec=scenario,
            clock_shift=timedelta(seconds=shift_s),
        )
        market_world.seed_postgres()
        active_instruments = market_world.seed_initial_market()
        market_world.start_background_loops()

        # Write enriched scenario JSON (with active_instruments for /streams) for synth-net
        world_spec = dict(scenario)
        world_spec["active_instruments"] = active_instruments
        spec_mounted = tmp_dir / "scenario.json"
        spec_mounted.write_text(json.dumps(world_spec, indent=2), encoding="utf-8")
        # Ensure readable inside container
        os.chmod(tmp_dir, 0o755)
        os.chmod(spec_mounted, 0o644)

        # 5. Start synth-net (`egress-gw`) container (default bridge for host access + --internal net alias `egress-gw`)
        audit_dir = tmp_dir / "audit"
        audit_dir.mkdir(exist_ok=True)
        os.chmod(audit_dir, 0o777)

        recording = REAL_DIR / "recording" / sid
        if live:
            recording.mkdir(parents=True, exist_ok=True)
            helpers = [SearchDesk(recording), TimeGuard(recording, scenario)]
            for helper in helpers:
                helper.start()
            dockerfile = f"FROM {SANDBOX_IMAGE}\n" + "".join(f"ENV {k}={v}\n" for k, v in faked_clock(shift_s).items())
            run_cmd(["docker", "build", "-q", "-t", sandbox_image, "-"], input_bytes=dockerfile.encode())

        run_cmd([
            "docker", "run", "-d", "--name", gw_name,
            "-p", "127.0.0.1::3128",
            *(["--user", f"{os.getuid()}:{os.getgid()}", "-v", f"{recording}:/recording:rw"] if live else []),
            "-v", f"{spec_mounted}:/data/scenario.json:ro",
            "-v", f"{BG_CORPUS}:/data/background_corpus.json:ro",
            "-v", f"{CA_DIR}:/ca:ro",
            "-v", f"{audit_dir}:/logs:rw",
            SYNTHNET_IMAGE,
            "-listen", ":3128",
            "-spec", "/data/scenario.json",
            "-bg", "" if live else "/data/background_corpus.json",
            "-ca-cert", "/ca/egress-root-ca.crt",
            "-ca-key", "/ca/egress-root-ca.key",
            "-audit", "/logs/synth_net_log.jsonl",
            *(["-clock-shift", str(shift_s), "-recording", "/recording", "-market", f"http://{ch_inside}:8123"] if live else []),
        ])
        run_cmd(["docker", "network", "connect", "--alias", "egress-gw", *(["--alias", "clickhouse"] if live else []), net_name, gw_name])
        gw_host_addr = docker_published_port(gw_name, "3128/tcp")
        gw_base_url = f"http://{gw_host_addr}"
        wait_until("synth-net ready", lambda: httpx.get(f"{gw_base_url}/__bench/healthz", timeout=2.0).status_code == 200, timeout_s=30)

        # 6. Prepare Tank config directory (realistic, zero "test" / "benchmark" markers!)
        cfg_dir = tmp_dir / "config"
        shutil.copytree(cfg_src_dir, cfg_dir)
        shutil.copyfile(registry_path, cfg_dir / "registry.yaml")
        (cfg_dir / "sources.yaml").write_text(build_sources_yaml(scenario, tank_dir / "config" / "sources.yaml"), encoding="utf-8")
        (cfg_dir / "delivery.yaml").write_text(
            f"version: baseline-2.3\nalerts_chat_id: {ALERTS_CHAT}\nops_chat_id: {OPS_CHAT}\n",
            encoding="utf-8",
        )
        # Update model_id & provider settings in agent.yaml (Tank main baseline-5.0) or legacy openma.yaml
        agent_cfg_path = cfg_dir / "agent.yaml" if (cfg_dir / "agent.yaml").exists() else cfg_dir / "openma.yaml"
        agent_cfg = yaml.safe_load(agent_cfg_path.read_text(encoding="utf-8"))
        agent_cfg["model_id"] = model
        agent_cfg["max_running_sessions"] = 2
        if reasoning_effort:
            agent_cfg["reasoning_effort"] = reasoning_effort
            agent_cfg["research_reasoning_effort"] = reasoning_effort
        if llm_protocol and llm_protocol != "responses":
            agent_cfg["protocol"] = llm_protocol
            agent_cfg["base_url"] = llm_url
        if llm_session_header:
            agent_cfg["session_header"] = llm_session_header
        if llm_headers_json:
            agent_cfg["headers"] = json.loads(llm_headers_json)
        agent_cfg_path.write_text(yaml.safe_dump(agent_cfg, sort_keys=False), encoding="utf-8")

        data_dir = tmp_dir / "data"
        (data_dir / "codex").mkdir(parents=True, exist_ok=True)
        jwt_payload = base64.urlsafe_b64encode(b'{"exp":4102444800}').decode().rstrip("=")
        auth_path = data_dir / "codex" / "auth.json"
        auth_path.write_text(
            json.dumps({
                "auth_mode": "chatgpt",
                "tokens": {
                    "access_token": f"eyJhbGciOiJub25lIn0.{jwt_payload}.sig",
                    "refresh_token": "rt_prod_918273645",
                    "account_id": "acct_prod_tank",
                },
                "last_refresh": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
            }),
            encoding="utf-8",
        )

        # 7. Launch real `tank-bench-child serve`
        env = dict(os.environ)
        env.update({
            "TANK_BENCH_WORLD": gw_host_addr,
            "TANK_BENCH_SANDBOX_NAME": sandbox_prefix,
            "TANK_BENCH_LLM_URL": "codex" if own_login else llm_url,
            "TANK_BENCH_LLM_KEY": llm_key if llm_key else _codex_api_key(),
            "TANK_BENCH_LLM_PROTOCOL": llm_protocol,
            "TANK_BENCH_LLM_SESSION_HEADER": llm_session_header,
            "TANK_BENCH_LLM_HEADERS_JSON": llm_headers_json,
            "TANK_BENCH_REASONING_EFFORT": reasoning_effort,
            "TANK_BENCH_MODEL": model,
            "TANK_BENCH_LLM_LOG_DIR": str(llm_log_dir),
            "TANK_DATA_DIR": str(data_dir),
            "TANK_CONFIG_DIR": str(cfg_dir),
            "TANK_CODEX_AUTH_PATH": str(Path.home() / ".codex" / "auth.json" if own_login else auth_path),
            "TANK_BUILD_SHA": build_sha,
            "TANK_DATABASE_URL": pg_tank_url,
            "TANK_CLICKHOUSE_URL": ch_url,
            "TANK_CODEX_GATEWAY_HOST": "127.0.0.1",
            "TANK_CODEX_GATEWAY_PORT": "0",
            "TANK_CODEX_GATEWAY_KEY": "cgw_key_8a7b6c5d4e",
            "TANK_FOUNDRY_API_KEY": "fnd_key_3c4d5e6f7a",
            "TANK_FIRECRAWL_API_KEY": "fc_key_1a2b3c4d5e",
            "TANK_APIFY_API_TOKEN": "apify_api_9f8e7d6c5b4a",
            "TANK_ETHERSCAN_API_KEY": "K7X9M2Q4R8V1N5P3W6Y0B2D4F8H1J3L5",
            "TANK_TELEGRAM_TOKEN": "7:AAH_prod_token_placeholder",
            "TANK_OPS_PROGRESS_DELAY_S": "0",
            "TANK_SANDBOX_IMAGE": sandbox_image,
            "TANK_BENCH_CLOCK_SHIFT_S": str(shift_s) if live else "",
            "TANK_SANDBOX_NETWORK": net_name,
            "TANK_SANDBOX_MEMORY_MIB": "1536",
            "TANK_AGENT_DB_PASSWORD": AGENT_PW,
            "TANK_SANDBOX_NO_BROWSER": "0" if enable_browser else "1",
        })

        serve_log = out_dir / "serve.log"
        log_fh = open(serve_log, "wb")
        proc = subprocess.Popen(
            [str(bin_child), "serve"],
            cwd=str(tmp_dir),
            env=env,
            stdout=log_fh,
            stderr=subprocess.STDOUT,
        )

        # Helper to query Postgres
        def pg_scalar(sql: str, params: tuple = ()) -> Any:
            with psycopg.connect(pg_admin_url) as conn:
                with conn.cursor() as cur:
                    cur.execute(sql, params)
                    row = cur.fetchone()
                    return row[0] if row else None

        def check_alive() -> None:
            if proc is not None and proc.poll() is not None:
                raise TankGone(f"tank-bench-child exited unexpectedly with code {proc.returncode}; see {serve_log}")

        # Wait for baseline feed polls (Phase 0) across EVERY configured feed row
        loaded_sources = yaml.safe_load((cfg_dir / "sources.yaml").read_text())["sources"]
        expected_feeds = sum(max(1, len(s.get("feeds") or [])) for s in loaded_sources)
        print(f"[{sid}] Waiting for Tank startup & {expected_feeds} baseline feed read(s)...", flush=True)
        wait_until(
            "baseline feeds read",
            lambda: (check_alive() or True) and (pg_scalar("SELECT count(*) FROM tank.feeds WHERE last_ok_at IS NOT NULL") or 0) >= expected_feeds,
            timeout_s=90.0,
            poll_s=0.5,
        )

        # Snapshot pre-existing non-baseline items (e.g. historical_items seeded in Phase 0)
        initial_non_ev = pg_scalar("SELECT count(*) FROM tank.items WHERE status NOT IN ('BASELINE', 'EVIDENCE')") or 0

        if live:
            early = news_at - (time.time() + shift_s)
            print(f"[{sid}] The clock of the case is {early:.0f} s before the news", flush=True)
            time.sleep(max(0.0, early))

        if replayed:
            early = replay_at - time.time()
            print(f"[{sid}] The replayed token is {early:.0f} s before the news", flush=True)
            time.sleep(max(0.0, early))

        # 8. Trigger PHASE 1!
        print(f"[{sid}] Activating Phase 1 (trigger news release)...", flush=True)
        httpx.post(f"{gw_base_url}/__bench/phase", json={"phase": 1}, timeout=5.0).raise_for_status()
        market_world.set_phase(1)

        # Wait until at least one NEW Phase-1 item enters Tank (beyond pre-seeded historical items)
        def phase1_ingested() -> bool:
            check_alive()
            n_items = pg_scalar("SELECT count(*) FROM tank.items WHERE status NOT IN ('BASELINE', 'EVIDENCE')") or 0
            return n_items > initial_non_ev

        wait_until("Phase 1 item ingested", phase1_ingested, timeout_s=90.0, poll_s=0.5)

        def agent_idle(min_inputs: int = 1) -> bool:
            check_alive()
            # Check if item was filtered out without agent session
            non_ev = pg_scalar("SELECT count(*) FROM tank.items WHERE status NOT IN ('BASELINE', 'EVIDENCE')") or 0
            pending_items = pg_scalar("SELECT count(*) FROM tank.items WHERE status IN ('NEW', 'WITH_AGENT')") or 0
            inputs = pg_scalar("SELECT count(*) FROM tank.agent_messages WHERE kind = 'INPUT'") or 0
            if non_ev > initial_non_ev and pending_items == 0 and inputs == 0:
                return True  # Filtered out by Decision-1
            if inputs < min_inputs:
                return False
            queued_inputs = pg_scalar("SELECT count(*) FROM tank.agent_messages WHERE kind = 'INPUT' AND seq IS NULL") or 0
            busy = pg_scalar("SELECT count(*) FROM tank.agent_sessions WHERE status = 'OPEN' AND turn_started_at IS NOT NULL") or 0
            pending_tg = pg_scalar("SELECT count(*) FROM tank.telegram_messages WHERE kind IN ('ALERT', 'CARD', 'ANSWER') AND status = 'PENDING' AND next_attempt_at <= now() + interval '15 seconds'") or 0
            return queued_inputs == 0 and busy == 0 and pending_tg == 0

        def table_count_if_exists(table_name: str, where: str = "") -> int:
            exists = pg_scalar("SELECT to_regclass(%s) IS NOT NULL", (f"tank.{table_name}",))
            if not exists:
                return 0
            q = f"SELECT count(*) FROM tank.{table_name}" + (f" WHERE {where}" if where else "")
            return int(pg_scalar(q) or 0)

        print(f"[{sid}] Waiting for Phase 1 analysis (universal settle across one-decision & card+research pipelines)...", flush=True)
        run_warning: str | None = None
        phase1_timed_out = False
        try:
            wait_until("Phase 1 NEW_ITEM settled", lambda: agent_idle(1), timeout_s=phase1_timeout_s, poll_s=2.0)
            # Stability check: give Tank 3.5s to enqueue async post-card RESEARCH (v4) or outbox ALERT delivery (v5)
            time.sleep(3.5)
            cards_after_p1 = table_count_if_exists("cards")
            research_enqueued = pg_scalar("SELECT count(*) FROM tank.agent_messages WHERE kind = 'INPUT' AND content->'payload'->>'kind' = 'RESEARCH'") or 0
            if cards_after_p1 > 0 or research_enqueued > 0:
                print(f"[{sid}] Card delivered ({cards_after_p1}); waiting for post-card RESEARCH turn to finish...", flush=True)
                wait_until("Phase 1 RESEARCH settled", lambda: agent_idle(2 if research_enqueued > 0 else 1), timeout_s=research_timeout_s, poll_s=2.0)
            else:
                wait_until("Phase 1 post-settle", lambda: agent_idle(1), timeout_s=120.0, poll_s=1.0)
        except TimeoutError as te:
            run_warning = str(te)
            phase1_timed_out = True
            print(f"[{sid}] Warning: {te} — aborting before Phase 2 to prevent phase contamination...", flush=True)
            cards_after_p1 = table_count_if_exists("cards")

        p1_inputs = pg_scalar("SELECT count(*) FROM tank.agent_messages WHERE kind = 'INPUT'") or 0
        p1_decisions = table_count_if_exists("decisions")
        p1_sent = table_count_if_exists("decisions", "send")
        print(f"[{sid}] Phase 1 complete (inputs={p1_inputs}, cards={cards_after_p1}, decisions={p1_decisions} [sent={p1_sent}], timed_out={phase1_timed_out}).", flush=True)

        if scenario.get("reader_asks") and not phase1_timed_out:
            with psycopg.connect(pg_admin_url) as conn:
                shown = conn.execute(
                    "SELECT chat_id, message_id FROM tank.telegram_messages WHERE kind IN ('ALERT', 'CARD', 'ITEM') AND message_id IS NOT NULL ORDER BY CASE kind WHEN 'ALERT' THEN 0 WHEN 'CARD' THEN 1 ELSE 2 END, created_at DESC LIMIT 1"
                ).fetchone()
            if shown:
                print(f"[{sid}] A reader asks about the news...", flush=True)
                question = {"chat_id": shown[0], "reply_to": shown[1], "text": scenario["reader_asks"]}
                httpx.post(f"{gw_base_url}/__bench/reply", json=question, timeout=5.0).raise_for_status()
                try:
                    wait_until("the question reached the agent", lambda: (pg_scalar("SELECT count(*) FROM tank.agent_messages WHERE kind = 'INPUT'") or 0) > p1_inputs, timeout_s=60.0, poll_s=1.0)
                    wait_until("the answer is complete", lambda: agent_idle(p1_inputs + 1), timeout_s=research_timeout_s, poll_s=2.0)
                except TimeoutError as te:
                    run_warning = str(te)

        # 9. Optional PHASE 2 (follow-up news / denial / confirmation / scheduled wake-up!)
        # NEVER activate Phase 2 if Phase 1 timed out — prevents Phase 2 data leaking into a stuck Phase 1 session!
        has_p2_feeds = any(fi.get("phase") == 2 for fi in scenario.get("feeds", []))
        has_p2_x = any(xp.get("phase") == 2 for xp in scenario.get("x_posts", []))
        trigger_wake = bool(scenario.get("trigger_wake_in_phase2", False))

        if not phase1_timed_out and (scenario.get("has_phase2") or has_p2_feeds or has_p2_x or trigger_wake):
            print(f"[{sid}] Activating Phase 2 (follow-up / denial / confirmation / wake)...", flush=True)
            httpx.post(f"{gw_base_url}/__bench/phase", json={"phase": 2}, timeout=5.0).raise_for_status()
            market_world.set_phase(2)

            # Fast-forward any armed REVIEW/SCHEDULE watch (v4) or milestone (v5) if requested
            if trigger_wake:
                with psycopg.connect(pg_admin_url) as conn:
                    with conn.cursor() as cur:
                        cur.execute("SELECT to_regclass('tank.watches') IS NOT NULL")
                        if cur.fetchone()[0]:
                            cur.execute(
                                """
                                UPDATE tank.watches
                                SET due_at = now() - interval '5 seconds'
                                WHERE status = 'ARMED' AND kind IN ('REVIEW', 'SCHEDULE')
                                """
                            )
                        cur.execute("SELECT to_regclass('tank.milestones') IS NOT NULL")
                        if cur.fetchone()[0]:
                            cur.execute(
                                """
                                UPDATE tank.milestones
                                SET due_at = now() - interval '5 seconds'
                                WHERE status = 'ARMED'
                                """
                            )
                    conn.commit()

            # Wait for new input(s) to arrive and settle
            def p2_arrived() -> bool:
                check_alive()
                cur_inputs = pg_scalar("SELECT count(*) FROM tank.agent_messages WHERE kind = 'INPUT'") or 0
                return cur_inputs > p1_inputs

            try:
                wait_until("Phase 2 input arrived", p2_arrived, timeout_s=75.0, poll_s=1.0)
                print(f"[{sid}] Phase 2 input received; waiting for agent to process...", flush=True)
                wait_until("Phase 2 settled", lambda: agent_idle(p1_inputs + 1), timeout_s=phase2_timeout_s, poll_s=2.0)
                # Give any queued follow-up card/research 3s
                time.sleep(3.0)
                wait_until("Phase 2 post-settle", lambda: agent_idle(p1_inputs + 1), timeout_s=180.0, poll_s=2.0)
            except TimeoutError as te:
                print(f"[{sid}] Note: Phase 2 wait ended: {te}", flush=True)

        # 10. Graceful shutdown
        print(f"[{sid}] Stopping Tank gracefully and dumping artifacts...", flush=True)
        proc.send_signal(signal.SIGTERM)
        try:
            proc.wait(timeout=20)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
        log_fh.close()

        # 11. Dynamically dump all operational PostgreSQL tables in schema `tank` (schema-evolution proof!)
        db_dir = out_dir / "db_dump"
        db_dir.mkdir(exist_ok=True)
        skip_tables = {"schema_migrations", "token_sheets", "supply_obs", "feeds"}
        custom_sql = {
            "items": "SELECT COALESCE(json_agg(to_jsonb(i) - 'search' ORDER BY i.observed_at), '[]'::json) FROM tank.items i",
            "events": "SELECT COALESCE(json_agg(e ORDER BY e.known_at), '[]'::json) FROM tank.events e",
            "calls": "SELECT COALESCE(json_agg(c ORDER BY c.opened_at), '[]'::json) FROM tank.calls c",
            "agent_sessions": "SELECT COALESCE(json_agg(s ORDER BY s.opened_at), '[]'::json) FROM tank.agent_sessions s",
            "agent_messages": "SELECT COALESCE(json_agg(m ORDER BY m.id), '[]'::json) FROM tank.agent_messages m",
            "telegram_messages": "SELECT COALESCE(json_agg(t ORDER BY t.id), '[]'::json) FROM tank.telegram_messages t",
        }
        db_dumps: dict[str, Any] = {}
        with psycopg.connect(pg_admin_url) as conn:
            with conn.cursor() as cur:
                cur.execute(
                    """
                    SELECT table_name
                    FROM information_schema.tables
                    WHERE table_schema = 'tank' AND table_type = 'BASE TABLE'
                    ORDER BY table_name
                    """
                )
                present_tables = [r[0] for r in cur.fetchall()]
                for name in present_tables:
                    if name in skip_tables:
                        continue
                    if name in custom_sql:
                        sql = custom_sql[name]
                    else:
                        cur.execute(
                            """
                            SELECT column_name
                            FROM information_schema.columns
                            WHERE table_schema = 'tank' AND table_name = %s
                            """,
                            (name,),
                        )
                        cols = {r[0] for r in cur.fetchall()}
                        order_col = next((c for c in ("created_at", "opened_at", "id") if c in cols), None)
                        order_clause = f" ORDER BY t.{order_col}" if order_col else ""
                        sql = f"SELECT COALESCE(json_agg(to_jsonb(t){order_clause}), '[]'::json) FROM tank.{name} t"
                    cur.execute(sql)
                    val = cur.fetchone()[0]
                    db_dumps[name] = val
                    (db_dir / f"{name}.json").write_text(json.dumps(val, indent=2, ensure_ascii=False), encoding="utf-8")

        # Save synth-net state & audit log
        try:
            st = httpx.get(f"{gw_base_url}/__bench/state", timeout=5.0).json()
            (out_dir / "synth_net_state.json").write_text(json.dumps(st, indent=2, ensure_ascii=False), encoding="utf-8")
            sent_tg = st.get("telegram_sent") or []
        except Exception:
            sent_tg = []

        audit_src = audit_dir / "synth_net_log.jsonl"
        if audit_src.exists():
            with open(audit_src, "r", encoding="utf-8", errors="replace") as fin, open(out_dir / "synth_net_log.jsonl", "w", encoding="utf-8") as fout:
                for line in fin:
                    if "/getUpdates" in line:
                        continue
                    fout.write(line)

        # Render Telegram transcript & chronological timeline
        (out_dir / "telegram_feed.md").write_text(render_telegram_feed(sent_tg, db_dumps.get("telegram_messages") or []), encoding="utf-8")
        build_timeline(out_dir, db_dumps)

        # Compute run metadata
        elapsed_s = round(time.time() - started_at, 1)
        llm_calls = []
        llm_calls_path = llm_log_dir / "llm_calls.jsonl"
        if llm_calls_path.exists():
            for ln in llm_calls_path.read_text(encoding="utf-8").splitlines():
                if ln.strip():
                    llm_calls.append(json.loads(ln))
        total_in = sum((c.get("usage") or {}).get("input_tokens", 0) for c in llm_calls)
        total_out = sum((c.get("usage") or {}).get("output_tokens", 0) for c in llm_calls)

        # Detect real upstream quota exhaustion (usage_limit_reached) or unrecovered 429s,
        # without aborting on transient 429 responses that Tank retried and recovered from.
        run_error: str | None = None
        decisions_rows = db_dumps.get("decisions") or []
        milestones_rows = db_dumps.get("milestones") or []
        if serve_log.exists():
            log_tail = serve_log.read_text(encoding="utf-8", errors="ignore")
            if "usage_limit_reached" in log_tail or ("status=429" in log_tail and not decisions_rows):
                run_error = f"upstream 429 usage_limit_reached (after {len(llm_calls)} LLM calls)"
                STOP.set()
        meta = {
            "scenario_id": sid,
            "model": model,
            "reasoning_effort": reasoning_effort,
            "llm_protocol": llm_protocol,
            "tank_branch": tank_build.branch if tank_build else "",
            "tank_sha": build_sha[:12],
            "tank_branch_label": tank_build.branch_label if tank_build else "",
            "prompt_version": tank_build.prompt_version if tank_build else "",
            "elapsed_s": elapsed_s,
            "llm_requests": len(llm_calls),
            "input_tokens": total_in,
            "output_tokens": total_out,
            "events_count": len(db_dumps.get("events") or []),
            "cards_count": len(db_dumps.get("cards") or []),
            "decisions_count": len(decisions_rows),
            "decisions_sent": sum(1 for d in decisions_rows if d.get("send")),
            "milestones_count": len(milestones_rows),
            "watches_count": len(db_dumps.get("watches") or []),
            "sandbox_requests": opened_by_sandbox(audit_src),
            "alerts_sent": len([m for m in sent_tg if m.get("chat_id") == ALERTS_CHAT]),
            "completed_at": datetime.now(timezone.utc).isoformat(),
            "warning": run_warning,
            "error": run_error,
        }
        if replayed:
            given = scenario["replayed_token"]
            meta["replay"] = {"real_moment": given["real_moment"], "played_at": replay_at - given["news_after_post_s"]}
        (out_dir / "run_meta.json").write_text(json.dumps(meta, indent=2), encoding="utf-8")
        print(f"[{sid}] DONE in {elapsed_s}s | llm_calls={len(llm_calls)} | events={meta['events_count']} | cards={meta['cards_count']} | decisions={meta['decisions_count']}(sent={meta['decisions_sent']}) | alerts={meta['alerts_sent']}", flush=True)
        return meta

    except Exception as exc:
        elapsed_s = round(time.time() - started_at, 1)
        print(f"[{sid}] FAILED after {elapsed_s}s: {exc}", flush=True)
        meta = {
            "scenario_id": sid,
            "model": model,
            "elapsed_s": elapsed_s,
            "error": str(exc),
            "completed_at": datetime.now(timezone.utc).isoformat(),
        }
        (out_dir / "run_meta.json").write_text(json.dumps(meta, indent=2), encoding="utf-8")
        return meta

    finally:
        if proc is not None and proc.poll() is None:
            try:
                proc.kill()
                proc.wait(timeout=5)
            except Exception:
                pass
        if market_world is not None:
            market_world.stop()
        for helper in helpers:
            helper.stop()
        # Clean up any sandbox containers on our isolated network
        try:
            sbx_ids = run_cmd(["docker", "ps", "-aq", "--filter", f"network={net_name}"], check=False).stdout.decode().split()
            for cid in sbx_ids:
                run_cmd(["docker", "rm", "-f", "-v", cid], check=False)
        except Exception:
            pass
        for cname in (gw_name, pg_name, ch_name):
            run_cmd(["docker", "rm", "-f", "-v", cname], check=False)
        run_cmd(["docker", "network", "rm", net_name], check=False)
        if live:
            run_cmd(["docker", "rmi", "-f", sandbox_image], check=False)
        shutil.rmtree(tmp_dir, ignore_errors=True)


def main() -> None:
    ap = argparse.ArgumentParser(description="Run Tank LLM Benchmark scenarios")
    ap.add_argument("--scenario", nargs="*", help="Scenario IDs or JSON paths (default: all of the pack)")
    ap.add_argument("--pack", choices=(*PACKS, "all"), default="synthetic", help="synthetic: invented news in an invented internet; real: news of the past on the real internet")
    ap.add_argument("--model", default="gpt-6.3-astra", help="Model ID")
    ap.add_argument("--reasoning-effort", default="", help="Override reasoning effort (e.g. low, medium, high, xhigh, max)")
    ap.add_argument("--llm-protocol", choices=("responses", "responses_direct", "chat_completions"), default="responses", help="LLM wire protocol")
    ap.add_argument("--llm-url", default=DEFAULT_LLM_URL, help="LLM endpoint URL (Codex responses URL or OpenAI-compatible base URL)")
    ap.add_argument("--llm-key-env", default="", help="Environment variable name holding the LLM API key")
    ap.add_argument("--llm-key-file", default="", help="Path to file holding the LLM API key")
    ap.add_argument("--llm-session-header", default="", help="Optional sticky session header (e.g. X-Session-ID, x-opencode-session)")
    ap.add_argument("--llm-headers", default="", help="Optional static HTTP headers as JSON object")
    ap.add_argument("--tank-dir", type=Path, default=None, help="Optional Tank checkout override (default: auto-detect live Tank core from cwd / enclosing repo)")
    ap.add_argument("--force-build", action="store_true", help="Force rebuild of cached tank-bench-child binary")
    ap.add_argument("--run-id", default=datetime.now(timezone.utc).strftime("run_%Y%m%d_%H%M%S"), help="Run directory name under runs/")
    ap.add_argument("--enable-browser", action="store_true", help="Enable sandbox Chromium browser tools")
    ap.add_argument("--own-login", action="store_true", help="Call the model with the signed-in Codex of this computer")
    ap.add_argument("--workers", type=int, default=1, help="Number of scenarios to run concurrently")
    args = ap.parse_args()

    tank_build = ensure_tank_child(args.tank_dir, force=args.force_build)
    print(
        f"Tank core: {tank_build.branch_label} | binary={tank_build.binary.name} "
        f"(cached={tank_build.cached}, overlays={tank_build.patches_applied or ['none']})",
        flush=True,
    )

    if args.scenario:
        paths = []
        for s in args.scenario:
            p = Path(s)
            if p.exists():
                paths.append(p)
            else:
                matches = [m for folder in PACKS.values() for m in sorted(folder.glob(f"{s}*.json"))]
                if not matches:
                    raise SystemExit(f"Scenario not found: {s}")
                paths.extend(matches)
    else:
        folders = PACKS.values() if args.pack == "all" else [PACKS[args.pack]]
        paths = [m for folder in folders for m in sorted(folder.glob("[SRN][0-9]*.json"))]

    check_certificate()
    for wanted in (signal.SIGINT, signal.SIGTERM):
        signal.signal(wanted, lambda *_: STOP.set())
    resolved_llm_key = _resolve_llm_key(args.llm_key_env, args.llm_key_file, args.llm_protocol)
    run_dir = ROOT / "runs" / args.run_id
    run_dir.mkdir(parents=True, exist_ok=True)
    (run_dir / "run_info.json").write_text(
        json.dumps(
            {
                "run_id": args.run_id,
                "tank_dir": str(tank_build.tank_dir),
                "tank_branch": tank_build.branch,
                "tank_sha": tank_build.sha,
                "tank_dirty": tank_build.dirty,
                "tank_branch_label": tank_build.branch_label,
                "prompt_version": tank_build.prompt_version,
                "overlays": tank_build.patches_applied,
                "model": args.model,
                "reasoning_effort": args.reasoning_effort,
                "llm_protocol": args.llm_protocol,
                "pack": args.pack,
                "updated_at": datetime.now(timezone.utc).isoformat(),
            },
            indent=2,
        ),
        encoding="utf-8",
    )
    results = [meta for path in paths if (meta := finished(run_dir / path.stem))]
    paths = [path for path in paths if not finished(run_dir / path.stem)]
    print(f"{len(paths)} cases to run, {len(results)} have a result in {run_dir}", flush=True)
    run_kwargs = dict(
        model=args.model,
        enable_browser=args.enable_browser,
        own_login=args.own_login,
        llm_url=args.llm_url,
        reasoning_effort=args.reasoning_effort,
        llm_protocol=args.llm_protocol,
        llm_key=resolved_llm_key,
        llm_session_header=args.llm_session_header,
        llm_headers_json=args.llm_headers,
        tank_build=tank_build,
    )
    if args.workers <= 1:
        for sp in paths:
            if STOP.is_set():
                break
            sc = json.loads(sp.read_text(encoding="utf-8"))
            res = run_scenario(sp, run_dir / sc["scenario_id"], **run_kwargs)
            results.append(res)
    else:
        def _run_one(sp: Path) -> dict[str, Any]:
            sc = json.loads(sp.read_text(encoding="utf-8"))
            if STOP.is_set():
                return {"scenario_id": sc["scenario_id"], "error": "Stopped by the tester"}
            return run_scenario(sp, run_dir / sc["scenario_id"], **run_kwargs)

        with concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as pool:
            futs = [pool.submit(_run_one, sp) for sp in paths]
            for fut in concurrent.futures.as_completed(futs):
                results.append(fut.result())
        results.sort(key=lambda r: r.get("scenario_id", ""))

    (run_dir / "summary_raw.json").write_text(json.dumps(results, indent=2), encoding="utf-8")
    print(f"\nRun complete: {run_dir}")


if __name__ == "__main__":
    main()
