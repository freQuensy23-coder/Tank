import json
from datetime import UTC, datetime

from cases_ops_cards_world import LIMIT

FAR = datetime(2099, 1, 1, 9, 7, tzinfo=UTC)
SPOT = {"venue": "okx", "symbol": "XGS-USDT", "market_type": "SPOT", "status": "preopen"}
LISTED = json.dumps({"before": SPOT, "after": {**SPOT, "status": "live"}})
DELISTED = json.dumps({"before": SPOT, "after": None})
SCENARIOS = {}
FULL = {"grade": "MAJOR", "tokens": ["world:WLD"]}


def scenario(build):
    SCENARIOS[build.__name__] = build
    return build


def analysed(w, *, turn, completed, link="ORIGIN", outcome=None, reminders=0, old=None, item=None, **event):
    w.event(**event)
    w.session(event=True, turn=turn, reminders=reminders)
    w.given(1)
    old = {"extraction_status": "DONE", **(old or {})}
    w.item("DONE", session="S", outcome=outcome, old=old, **(item or {}))
    w.accepted()
    w.reading(link)
    w.note("EVENT_RECORDED" if link == "ORIGIN" else "OBSERVATION_ADDED", 1, "x", True)
    if event.get("grade"):
        w.note("ASSESSED", event.get("assessed", 2), "x", True, key="A")
    if completed:
        w.note("AGENT_COMPLETED", 8, "", True, key="done")


def published(w, *, completed=True, **options):
    analysed(w, turn=not completed, completed=completed, **{**FULL, **options})
    w.truth("world:WLD", 4, 5)


def rejected(w, outcome, reason, decision="NO_EVENT"):
    w.session()
    w.given(1)
    old = {"extraction_status": "SKIPPED", "extraction_reason": reason}
    if decision:
        old["extraction_decision"] = decision
    w.item("DONE", session="S", outcome=outcome, old=old)
    w.accepted()
    w.note("AGENT_REJECTED", 2, reason or "")


@scenario
def received_filtered(w):
    w.item("NEW", source="S30")


@scenario
def received_direct(w):
    w.item("NEW")
    w.note("JEV_BYPASSED", 0)


@scenario
def received_instrument(w):
    w.item("NEW", source="S14", body=LISTED, title="XGS")
    w.note("JEV_BYPASSED", 0)


@scenario
def delisted(w):
    w.item("NEW", source="S14", body=DELISTED, title="XGS")
    w.note("JEV_BYPASSED", 0)


@scenario
def filter_passed(w):
    w.item("NEW", source="S30", relevance=0.62)
    w.note("JEV_PASSED", 1)


@scenario
def filter_rejected(w):
    w.item("FILTERED_OUT", source="S30", relevance=0.015, old={"extraction_status": "SKIPPED"})
    w.note("JEV_REJECTED", 1)


@scenario
def filter_failed(w):
    w.item("FAILED", source="S30", outcome="TimeoutError")
    w.note("PROCESSING_FAILED", 1, "Этап FILTER_ITEM; TimeoutError", key="j")


@scenario
def filter_expired(w):
    w.item("EXPIRED", source="S30", outcome="GatewayError")
    w.note("PROCESSING_EXPIRED", 1, "Этап FILTER_ITEM; GatewayError", key="j")


@scenario
def route_expired(w):
    w.item("EXPIRED")
    w.note("JEV_BYPASSED", 0)
    w.note("PROCESSING_EXPIRED", 1, "Этап ROUTE_ITEM; EXPIRED", key="j")


@scenario
def route_failed_scored(w):
    w.item("FAILED", source="S30", relevance=0.9, outcome="ValueError")
    w.note("JEV_PASSED", 0.5)
    w.note("PROCESSING_FAILED", 1, "Этап ROUTE_ITEM; ValueError", key="j")


@scenario
def agent_never_took_it(w):
    w.session()
    w.item("EXPIRED", session="S")
    w.note("AGENT_QUEUED", 0.4)
    w.note("PROCESSING_EXPIRED", 9, "Этап AGENT_MESSAGE; EXPIRED", key="j")


@scenario
def unfiltered_item_compared_with_events(w):
    w.item("NEW", routed=True)
    w.note("JEV_BYPASSED", 0)


@scenario
def unfiltered_item_given_to_the_agent(w):
    w.session(turn=True)
    w.given(1)
    w.item("WITH_AGENT", session="S", routed=True)
    w.accepted()


@scenario
def queued_for_agent(w):
    w.session()
    w.given(None)
    w.item("WITH_AGENT", session="S")
    w.note("AGENT_QUEUED", 0.4)


@scenario
def agent_working(w):
    w.session(turn=True)
    w.given(1)
    w.item("WITH_AGENT", session="S")
    w.accepted()


@scenario
def reminded_result(w):
    w.session(turn=True, reminders=3)
    w.given(1)
    w.reminder(3, 5, minute=2)
    old = {"extraction_reason": "AGENT_REMINDED", "extraction_reminders": 3}
    w.item("WITH_AGENT", session="S", old={**old, "extraction_reminder_limit": LIMIT})
    w.accepted()
    w.note("AGENT_REMINDED", 2, "x")
    w.accepted(3)


@scenario
def reminded_result_not_read_yet(w):
    w.session(reminders=2)
    w.given(1)
    w.reminder(1, 5, minute=2)
    w.reminder(2, None, minute=3)
    old = {"extraction_reason": "AGENT_REMINDED", "extraction_reminders": 2}
    w.item("WITH_AGENT", session="S", old={**old, "extraction_reminder_limit": LIMIT})
    w.accepted()
    w.note("AGENT_REMINDED", 2, "x", key="1")
    w.note("AGENT_REMINDED", 3, "x", key="2")


@scenario
def reminder_of_another_item(w):
    w.session(turn=True, reminders=1)
    w.given(1)
    w.reminder(1, 5, item="J", minute=2)
    w.item("WITH_AGENT", session="S")
    w.accepted()


@scenario
def second_analysis_ignores_old_reminders(w):
    w.session(reminders=3)
    w.given(1)
    w.reminder(3, 2, minute=1)
    w.given(None, analysis=2, minute=2)
    w.item("WITH_AGENT", session="S")
    w.note("AGENT_QUEUED", 2)


@scenario
def reminders_exhausted(w):
    w.session(reminders=20)
    w.given(1)
    old = {"extraction_status": "FAILED", "extraction_reason": "AGENT_INCOMPLETE", "extraction_reminders": 20}
    w.item("FAILED", session="S", outcome="AGENT_INCOMPLETE", old={**old, "extraction_reminder_limit": LIMIT})
    w.accepted()
    w.note("PROCESSING_FAILED", 4, "AGENT_INCOMPLETE")


@scenario
def session_failed(w):
    w.session("FAILED", reason="GatewayError")
    w.given(1)
    old = {"extraction_status": "FAILED", "extraction_reason": "SESSION_FAILED"}
    w.item(
        "FAILED", session="S", outcome="SESSION_FAILED", old={**old, "extraction_error_type": "GatewayError"}
    )
    w.accepted()
    w.note("PROCESSING_FAILED", 4, "AGENT_EXECUTION_FAILED")


@scenario
def session_failed_without_class(w):
    w.session("FAILED")
    w.given(1)
    old = {"extraction_status": "FAILED", "extraction_reason": "SESSION_FAILED"}
    w.item("FAILED", session="S", outcome="SESSION_FAILED", old=old)
    w.accepted()
    w.note("PROCESSING_FAILED", 4, "AGENT_EXECUTION_FAILED")


@scenario
def rejected_with_reason(w):
    rejected(w, "NO_EVENT: Нет нового события", "Нет нового события")


@scenario
def rejected_without_reason(w):
    rejected(w, "NO_EVENT: ", "")


@scenario
def rejected_with_markup(w):
    reason = "<b>Повтор</b> поста & *реклама* " + "слово " * 80
    rejected(w, "NO_EVENT: " + reason, reason)


@scenario
def no_decision(w):
    rejected(w, None, None, None)


@scenario
def old_reason_without_decision(w):
    rejected(w, "Просто причина", "Просто причина", None)


@scenario
def native_turn_without_observation(w):
    reason = "NATIVE_TURN_COMPLETED_WITHOUT_OBSERVATION"
    rejected(w, reason, reason, None)


@scenario
def turn_failed_after_rejection(w):
    reason = "Нет нового события"
    rejected(w, "SESSION_FAILED", reason)
    w.note("PROCESSING_FAILED", 8, "AGENT_EXECUTION_FAILED", key="x")


@scenario
def event_recorded(w):
    analysed(w, turn=True, completed=False)


@scenario
def no_assessment_after_turn(w):
    analysed(w, turn=False, completed=True)


@scenario
def reminded_assessment(w):
    old = {"assessment_reminders": 7, "assessment_reminder_limit": LIMIT}
    analysed(w, turn=True, completed=True, reminders=7, old=old)
    w.reminder(7, 5, missing="ASSESSMENT", minute=9)
    w.note("AGENT_REMINDED", 9, "x", True)
    w.accepted(10)


@scenario
def reminded_then_assessed(w):
    old = {"assessment_reminders": 7, "assessment_reminder_limit": LIMIT}
    analysed(w, turn=True, completed=False, reminders=7, old=old, grade="MAJOR", assessed=11)
    w.reminder(7, 5, missing="ASSESSMENT", minute=9)


@scenario
def assessment_exhausted(w):
    old = {"assessment_incomplete": True, "assessment_reminders": 20, "assessment_reminder_limit": LIMIT}
    analysed(w, turn=False, completed=True, reminders=20, outcome="ASSESSMENT_INCOMPLETE", old=old)
    w.note("PROCESSING_FAILED", 11, "ASSESSMENT_INCOMPLETE", True)


@scenario
def progress_after_assessment_exhausted(w):
    old = {"assessment_incomplete": True, "assessment_reminders": 20, "assessment_reminder_limit": LIMIT}
    analysed(w, turn=False, completed=True, reminders=20, old=old)
    w.reminder(20, 5, missing="ASSESSMENT", minute=9)
    w.note("PROCESSING_FAILED", 11, "ASSESSMENT_INCOMPLETE", True)
    w.note("OBSERVATION_ADDED", 12, "x", True, key="later")


@scenario
def last_reminder_is_being_answered(w):
    old = {"assessment_reminders": 20, "assessment_reminder_limit": LIMIT}
    analysed(w, turn=True, completed=True, reminders=20, old=old)
    w.reminder(20, 5, missing="ASSESSMENT", minute=9)
    w.note("AGENT_REMINDED", 9, "x", True)
    w.accepted(10)


@scenario
def below_major(w):
    reasons = ["Small regional partner", "No new users", "Already public"]
    analysed(w, turn=False, completed=True, grade="LOW", reasons=reasons)


@scenario
def low_with_codes(w):
    reasons = ["LOW_CERTAINTY", "LOW_CERTAINTY", "STALE"]
    analysed(w, turn=False, completed=True, grade="MATERIAL", reasons=reasons)


@scenario
def needs_beneficiaries(w):
    analysed(w, turn=True, completed=False, grade="MAJOR")


@scenario
def beneficiaries_never_chosen(w):
    analysed(w, turn=False, completed=True, grade="MAJOR")


@scenario
def needs_market(w):
    analysed(w, turn=True, completed=False, grade="MAJOR", tokens=["world:WLD", "aave:AAVE"])
    w.truth("aave:AAVE")


@scenario
def market_never_read(w):
    analysed(w, turn=False, completed=True, grade="MAJOR", tokens=["world:WLD", "aave:AAVE", "BTC"])


@scenario
def needs_decision(w):
    analysed(w, turn=False, completed=True, **FULL)
    w.truth("world:WLD")


@scenario
def needs_decision_running(w):
    analysed(w, turn=True, completed=False, **FULL)
    w.truth("world:WLD")


@scenario
def needs_publication(w):
    analysed(w, turn=True, completed=False, grade="STRUCTURAL_SHOCK", tokens=["world:WLD"])
    w.truth("world:WLD", decided=5)


@scenario
def nothing_published(w):
    published(w)


@scenario
def no_tokens_to_analyse(w):
    analysed(w, turn=True, completed=False, grade="MAJOR", tokens=[])


@scenario
def blocked_incomplete(w):
    analysed(w, turn=False, completed=True, **FULL)
    w.refused(6, "ANALYSIS_INCOMPLETE", missing_market_truth=["world:WLD"], missing_decisions=["world:WLD"])


@scenario
def blocked_without_one_decision(w):
    analysed(w, turn=False, completed=True, grade="MAJOR", tokens=["world:WLD", "aave:AAVE"])
    w.truth("world:WLD", 4)
    w.truth("aave:AAVE", 4, 5)
    w.refused(6, "ANALYSIS_INCOMPLETE", missing_market_truth=[], missing_decisions=["world:WLD"])


@scenario
def blocked_no_map(w):
    analysed(w, turn=False, completed=True, grade="MAJOR")
    w.refused(6, "ANALYSIS_INCOMPLETE")


@scenario
def blocked_then_analysed(w):
    analysed(w, turn=True, completed=False, **FULL)
    w.refused(3, "ANALYSIS_INCOMPLETE", missing_market_truth=["world:WLD"])
    w.truth("world:WLD", 4, 5)
    w.note("ANALYSIS_UPDATED", 5, "get_decision", True, key="c")


@scenario
def blocked_then_reassessed(w):
    analysed(w, turn=True, completed=False, grade="MAJOR", assessed=7)
    w.refused(6, "BELOW_MAJOR")


@scenario
def blocked_low(w):
    analysed(w, turn=False, completed=True, grade="LOW")
    w.refused(6, "BELOW_MAJOR")


@scenario
def blocked_with_unknown_reason(w):
    published(w)
    w.refused(6, "SOME_NEW_REASON")


@scenario
def card_queued(w):
    published(w, completed=False)
    w.card(1, 6)


@scenario
def card_scheduled(w):
    published(w, completed=False)
    w.card(1, 1.5, "SENT", message=41)
    w.card(2, 6, due=FAR)


@scenario
def card_retrying(w):
    published(w, completed=False)
    w.card(1, 6, attempts=2, error="HTTP 503")


@scenario
def card_failed_http(w):
    published(w)
    w.card(1, 6, "FAILED", attempts=5, error="HTTP 400")


@scenario
def card_failed_transport(w):
    published(w)
    w.card(1, 6, "FAILED", attempts=5, error="ReadTimeout")


@scenario
def update_failed_after_sent_card(w):
    published(w)
    w.card(1, 1.5, "SENT", message=41)
    w.card(2, 6, "FAILED", attempts=5, error="HTTP 403")


@scenario
def card_sent(w):
    published(w)
    w.card(1, 6, "SENT", message=42)
    w.note("ALERT_SENT", 6.1, "x", True)


@scenario
def second_card_sent(w):
    published(w)
    w.card(1, 6, "SENT", message=42)
    w.card(2, 7, "SENT", message=43)


@scenario
def update_refused(w):
    published(w)
    w.card(1, 6, "SENT", message=42)
    w.refused(9, "NO_MATERIAL_CHANGE")


@scenario
def reassessed_after_card(w):
    published(w, assessed=7)
    w.card(1, 6, "SENT", message=42)


@scenario
def reassessed_while_the_card_waits(w):
    published(w, assessed=7)
    w.card(1, 6)


@scenario
def update_waits_after_sent_card(w):
    published(w)
    w.card(1, 1.5, "SENT", message=41)
    w.card(2, 6)


def later_item(w, *, seq, turn):
    w.event("MAJOR", assessed=-5, tokens=["world:WLD"], mapped=-4)
    w.session(event=True, turn=turn)
    w.given(seq)
    w.card(1, -3, "SENT", message=42)
    w.item("WITH_AGENT", session="S", old={"route_event_id": "E"}, route={"event_id": "E"})
    w.truth("world:WLD", -4, -3.5)


@scenario
def later_item_added(w):
    later_item(w, seq=1, turn=True)
    w.accepted()


@scenario
def later_item_waiting(w):
    later_item(w, seq=None, turn=False)
    w.note("AGENT_QUEUED", 0.4)


@scenario
def corroboration(w):
    analysed(
        w,
        turn=False,
        completed=True,
        grade="MAJOR",
        assessed=-5,
        tokens=["world:WLD"],
        mapped=-4,
        link="CORROBORATION",
    )
    w.truth("world:WLD", -4, -3.5)
    w.card(1, -3, "SENT", message=42)


@scenario
def turn_failed_after_event(w):
    analysed(w, turn=False, completed=False, grade="MAJOR", outcome="SESSION_FAILED")
    w.note("PROCESSING_FAILED", 8, "AGENT_EXECUTION_FAILED", True, key="x")


@scenario
def turn_failed_after_card(w):
    published(w, completed=False, outcome="SESSION_FAILED")
    w.rows["agent_sessions"][0]["turn_started_at"] = None
    w.card(1, 6, "SENT", message=42)
    w.note("PROCESSING_FAILED", 8, "AGENT_EXECUTION_FAILED", True, key="x")


@scenario
def without_url(w):
    w.item("NEW", url=None)


@scenario
def url_with_password(w):
    w.item("NEW", url="https://user:pw@example.com/a")


@scenario
def url_with_quotes(w):
    w.item("NEW", url="https://example.com/a?b=\"1\"&c='2'<3>")


@scenario
def quoted_post(w):
    w.item("NEW", source="S29", title="Vitalik", body=None, quoted="Vitalik quoted @a: *Big* news. More.")


@scenario
def article_with_summary(w):
    body = "Subscribe\n\n## Summary\n**Tether** froze [funds](https://a.b) <br> on Tron. More text."
    w.item("NEW", title="Tether & Tron <news>", body=body)


@scenario
def proposal_with_markdown(w):
    title = "[ARFC] Onboard mWIN to Aave Horizon"
    body = (
        f"**Title:** {title} **Author:** AaveLabs **Date:** 2026-10-22 ## Summary "
        "This proposal adds mWIN as collateral in Aave Horizon. " + "Motivation and source text. " * 100
    )
    w.item("NEW", title=title, body=body)


@scenario
def long_emoji_text(w):
    w.item("NEW", title="**A <b>title</b> & text**", body="\U0001f600" * 5000)


@scenario
def nothing_but_a_source(w):
    w.item("NEW", title=None, body=None, url="ftp://a.b/c")


@scenario
def instrument_event(w):
    item = {"source": "S14", "body": LISTED, "title": "XGS"}
    analysed(w, turn=True, completed=False, item=item)


@scenario
def long_statement(w):
    analysed(w, turn=True, completed=False, statement="**Tether** <b>&</b> \U0001f600 " + "слово " * 120)
