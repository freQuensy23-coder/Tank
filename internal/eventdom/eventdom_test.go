package eventdom_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
}

func edges(tokens ...string) []record.Record {
	var out []record.Record
	for _, token := range tokens {
		out = append(out, record.Record{"token_id": token, "edge_id": "EDG-" + token})
	}
	return out
}

func TestMentionedLeavesOutTokensAddedByDocuments(t *testing.T) {
	event := rows.Event{
		TokenIDs:      []string{"a", "b", "c", "d"},
		Assessment:    &rows.Assessment{AddedTokenIDs: []string{"b"}},
		Beneficiaries: &rows.Beneficiaries{AddedTokenIDs: []string{"b", "d"}},
	}
	same(t, eventdom.Mentioned(event), []string{"a", "c"})
	same(t, eventdom.Mentioned(rows.Event{}), []string{})
}

func TestWithTokensKeepsMentionedAndAddedApart(t *testing.T) {
	assessment := &rows.Assessment{CaptureChains: edges("b", "a", "b")}
	beneficiaries := &rows.Beneficiaries{Edges: append(edges("c", "b"), record.Record{"token_id": nil})}
	event := rows.Event{TokenIDs: []string{"old"}, Assessment: assessment, Beneficiaries: beneficiaries}
	got := eventdom.WithTokens(event, []string{"a", "a"})
	same(t, got.TokenIDs, []string{"a", "b", "c"})
	same(t, got.Assessment.AddedTokenIDs, []string{"b"})
	same(t, got.Beneficiaries.AddedTokenIDs, []string{"c", "b"})
	same(t, eventdom.Mentioned(got), []string{"a"})
	if assessment.AddedTokenIDs != nil || beneficiaries.AddedTokenIDs != nil {
		t.Error("the stored documents changed")
	}
	later := eventdom.WithTokens(got, append(eventdom.Mentioned(got), "b"))
	same(t, later.TokenIDs, []string{"a", "b", "c"})
	same(t, later.Assessment.AddedTokenIDs, []string{})
	same(t, eventdom.Mentioned(later), []string{"a", "b"})
}

func TestRetainKeepsReferencedEntriesAsNotCurrent(t *testing.T) {
	old := rows.Beneficiaries{Edges: edges("call", "watch", "card", "gone", "again")}
	next := rows.Beneficiaries{Edges: edges("again", "new"), LeastRepriced: &rows.LeastRepriced{Reason: "r"}}
	refs := eventdom.References{
		OpenCallTokens:  map[string]bool{"call": true, "again": true},
		LiveWatchTokens: map[string]bool{"watch": true},
		CardTokens:      map[string]bool{"card": true},
	}
	got := eventdom.Retain(old, next, refs)
	var shown []string
	for _, edge := range got.Edges {
		shown = append(shown, record.Str(edge, "token_id")+":"+record.PyStr(edge["current"]))
	}
	same(t, shown, []string{"again:True", "new:True", "call:False", "watch:False", "card:False"})
	same(t, got.LeastRepriced, next.LeastRepriced)
	if _, changed := next.Edges[0]["current"]; changed {
		t.Error("the given entries changed")
	}
	third := eventdom.Retain(got, rows.Beneficiaries{}, eventdom.References{CardTokens: refs.CardTokens})
	if len(third.Edges) != 1 || eventdom.IsCurrent(third.Edges[0]) {
		t.Errorf("an entry that is not current must stay while a card names it: %v", third.Edges)
	}
}

func TestLeastRepricedLeavesOutEntriesThatAreNotCurrent(t *testing.T) {
	truth := record.Record{
		"liquidity": record.Record{"liquidity_state": "NORMAL"},
		"relative": record.Record{
			"repricing_band": "NEGATIVE", "windows": record.Record{"EVENT": record.Record{"pctile": 1.0}},
		},
	}
	edge := record.Record{"token_id": "a", "edge_id": "EDG-1", "credible": true, "exposure_score": 1.0, "current": false}
	got := eventdom.LeastRepriced(
		rows.Beneficiaries{Edges: []record.Record{edge}}, map[string]rows.Analysis{"a": {Truth: truth}},
	)
	if got.EdgeID != nil {
		t.Errorf("chose %s", *got.EdgeID)
	}
}

func TestReconcileComparesNumbersByValueAndAddsOneOfEqualConditions(t *testing.T) {
	expr := func(value any) record.Record { return record.Record{"metric": "m", "value": value} }
	watch := rows.Watch{
		WatchID: "CND-1", TokenID: ptr("a"), Kind: rows.WatchMetric, Origin: eventdom.OriginDecision,
		Role: ptr("UPGRADE"), Expr: expr(80.0), Status: rows.WatchArmed, ExpiresAt: now().Add(time.Hour),
	}
	other := watch
	other.WatchID, other.Kind = "CND-2", rows.WatchReview
	asked := func(token string, value any) eventdom.Condition {
		return eventdom.Condition{TokenID: token, Role: "UPGRADE", Expr: expr(value), ExpiresAt: now()}
	}
	plan := eventdom.Reconcile(
		[]eventdom.Condition{asked("a", 80), asked("b", 80), asked("b", 80.0)}, []rows.Watch{watch, other}, now(),
	)
	same(t, plan.Keep, []string{"CND-1"})
	if len(plan.Cancel) != 0 || len(plan.Add) != 1 || *plan.Add[0].TokenID != "b" || !plan.Add[0].CreatedAt.Equal(now()) {
		t.Errorf("unexpected plan %+v", plan)
	}
}

func timeline() eventsdb.Snapshot {
	hour := func(n int) time.Time { return now().Add(time.Duration(n) * time.Hour) }
	return eventsdb.Snapshot{
		Event: rows.Event{EventID: "EVT-1", Stage: "APPROVED", KnownAt: now(), Lifecycle: rows.LifecycleOpen},
		Readings: []rows.Reading{
			{
				ReadingID: "OBS-3", Link: rows.LinkOrigin, CreatedAt: hour(3), StageAfter: ptr("LIVE"),
				Facts:          []rows.Fact{{ID: "OBS-3.1", Verified: true}},
				Contradictions: []rows.Contradiction{{Severity: "FATAL", TokenID: ptr("a"), Text: "moved"}},
			},
			{
				ReadingID: "OBS-2", CreatedAt: hour(1), StageAfter: ptr("APPROVED"), Link: rows.LinkStateUpdate,
				Facts: []rows.Fact{
					{ID: "OBS-2.1", State: ptr("APPROVED"), Verified: true},
					{ID: "OBS-2.2", State: ptr("PROPOSED")},
				},
			},
			{
				ReadingID: "OBS-1", Link: rows.LinkOrigin, CreatedAt: hour(1), StageAfter: ptr("PROPOSED"),
				PublicBasis: ptr("basis"),
				Facts:       []rows.Fact{{ID: "OBS-1.1", State: ptr("PROPOSED"), Verified: true}, {ID: "OBS-1.2"}},
			},
		},
	}
}

func TestFactsAndContradictionsFollowTheReadingsInTime(t *testing.T) {
	snapshot := timeline()
	var ids []string
	for _, fact := range eventdom.Facts(snapshot) {
		ids = append(ids, fact.ID)
	}
	same(t, ids, []string{"OBS-1.1", "OBS-1.2", "OBS-2.1", "OBS-2.2", "OBS-3.1"})
	if found := eventdom.Contradictions(snapshot); len(found) != 1 || found[0].Text != "moved" {
		t.Errorf("contradictions of a moved reading are missing: %v", found)
	}
	if !eventdom.Fatal(snapshot, "a") || eventdom.Fatal(snapshot, "b") {
		t.Error("a contradiction of one token must stay with that token")
	}
	snapshot.Readings[0].Contradictions[0].TokenID = nil
	if !eventdom.Fatal(snapshot, "b") {
		t.Error("a contradiction without a token concerns every token")
	}
}

func TestStageHistoryNeverGoesBackOrAboveTheEvent(t *testing.T) {
	snapshot := timeline()
	history := eventdom.StageHistory(snapshot)
	if len(history) != 2 || history[0].Stage != "PROPOSED" || history[1].Stage != "APPROVED" {
		t.Fatalf("unexpected history %v", history)
	}
	views := eventdom.StageChangeViews(snapshot)
	same(t, record.Path(views[1].(record.Record), "from_state"), any("PROPOSED"))
	same(t, record.Path(views[1].(record.Record), "evidence"), any([]string{"OBS-2.1"}))
}

func TestApplyReadingWithoutScopeRefusesARejectionThatNamesADependency(t *testing.T) {
	reading := rows.Reading{ReadingID: "OBS-1", Facts: []rows.Fact{{
		State: ptr("REJECTED"), ApprovalDependency: &rows.ApprovalDependency{},
	}}}
	_, err := eventdom.ApplyReading(rows.Event{Stage: "RUMOR"}, &reading)
	if err == nil || err.Error() != "Approval rejection requires an explicit evidenced thesis dependency" {
		t.Errorf("got %v", err)
	}
	same(t, reading.Facts[0].ID, "OBS-1.1")
}

func TestApplyReadingRaisesNewsTimeOnlyWhenItReopens(t *testing.T) {
	for lifecycle, moved := range map[rows.Lifecycle]bool{rows.LifecycleClosed: true, rows.LifecycleOpen: false} {
		reading := rows.Reading{Link: rows.LinkStateUpdate, CreatedAt: now(), Facts: []rows.Fact{{}}}
		event := rows.Event{Stage: "RUMOR", Lifecycle: lifecycle, LastNewsAt: now().Add(-time.Hour)}
		got, err := eventdom.ApplyReading(event, &reading)
		if err != nil || got.Lifecycle != rows.LifecycleOpen || got.LastNewsAt.Equal(now()) != moved {
			t.Errorf("%s: %+v, %v", lifecycle, got, err)
		}
	}
}

func TestLinkContradictionsLeavesOutThoseOfStageMarkers(t *testing.T) {
	reading := rows.Reading{Link: rows.LinkDenial, Facts: []rows.Fact{{State: ptr("CANCELLED"), Verified: true}}}
	if _, err := eventdom.ApplyReading(rows.Event{Stage: "LIVE"}, &reading); err != nil {
		t.Fatal(err)
	}
	shown := eventdom.LinkContradictions(reading)
	if len(reading.Contradictions) != 2 || len(shown) != 1 || shown[0].Text != "Official denial" {
		t.Fatalf("unexpected contradictions %v", reading.Contradictions)
	}
	view := eventdom.ContradictionViews(reading, shown)[0].(record.Record)
	same(t, view["contradiction_id"], any(".c2"))
	reading.Link = rows.LinkStateUpdate
	same(t, len(eventdom.LinkContradictions(reading)), 0)
}

func milestone(id string, status rows.WatchStatus, created int) rows.Watch {
	return rows.Watch{
		WatchID: id, Kind: rows.WatchMilestone, Status: status, Text: "Vote ends", SourceID: ptr("S01"),
		DueAt: ptr(now()), CreatedAt: now().Add(time.Duration(created) * time.Hour),
	}
}

func TestLiveMilestonesAreNewestFirst(t *testing.T) {
	snapshot := eventsdb.Snapshot{Watches: []rows.Watch{
		milestone("CND-1", rows.WatchArmed, 1), milestone("CND-2", rows.WatchFired, 2),
		milestone("CND-3", rows.WatchConfirmed, 3), {WatchID: "CND-4", Kind: rows.WatchReview, Status: rows.WatchArmed},
	}}
	live := eventdom.LiveMilestones(snapshot)
	if len(live) != 2 || live[0].WatchID != "CND-2" {
		t.Errorf("unexpected milestones %v", live)
	}
}

func TestAMissedMilestoneStaysInTheViewUntilAnotherOneReplacesIt(t *testing.T) {
	missed := milestone("CND-1", rows.WatchExpired, 1)
	missed.ExpiresAt = now().Add(3 * time.Hour)
	next := func(watches ...rows.Watch) any {
		return eventdom.EventView(eventsdb.Snapshot{Watches: watches}, eventdom.Derived{})["next_milestone"]
	}
	shown := next(missed).(record.Record)
	same(t, shown["status"], "MISSED")
	same(t, shown["missed_at"], timeprec.ISO(missed.ExpiresAt))
	same(t, shown["kind"], missed.Text)
	same(t, next(missed, milestone("CND-2", rows.WatchArmed, 2)).(record.Record)["status"], nil)
	same(t, next(missed, milestone("CND-0", rows.WatchArmed, 0)).(record.Record)["status"], nil)
	same(t, next(missed, milestone("CND-2", rows.WatchConfirmed, 2)), nil)
	same(t, next(missed, milestone("CND-2", rows.WatchCancelled, 2)).(record.Record)["status"], "MISSED")
}

func TestMilestoneFactBelongsToTheMilestoneItResolved(t *testing.T) {
	first, second := milestone("CND-1", rows.WatchConfirmed, 0), milestone("CND-2", rows.WatchConfirmed, 5)
	named := func(outcome string) rows.Fact {
		watch := rows.Watch{Text: " VOTE  ends"}
		return eventdom.NewMilestoneFact(watch, outcome, []rows.Citation{{ItemID: "ITM-1", Quote: "q " + outcome}})
	}
	plan := rows.Fact{ID: "OBS-0.1", Type: "MILESTONE", Subject: "Vote ends", Predicate: "is on", Object: "26 December"}
	snapshot := eventsdb.Snapshot{
		Watches: []rows.Watch{first, second},
		Readings: []rows.Reading{
			{ReadingID: "OBS-0", CreatedAt: now(), Facts: []rows.Fact{plan}},
			{ReadingID: "OBS-1", CreatedAt: now().Add(2 * time.Hour), Facts: []rows.Fact{{ID: "OBS-1.1", Verified: true}, named("passed")}},
			{ReadingID: "OBS-2", CreatedAt: now().Add(6 * time.Hour), Facts: []rows.Fact{named("failed")}},
		},
	}
	same(t, eventdom.MilestoneFact(snapshot, first).Object, "passed")
	same(t, eventdom.MilestoneFact(snapshot, second).Object, "failed")
	same(t, len(eventdom.Claims(snapshot)), 2)
	resolved := eventdom.EventView(snapshot, eventdom.Derived{})["milestone_resolutions"].([]any)
	same(t, resolved[0].(record.Record)["evidence"], any([]string{"OBS-1.1"}))
	same(t, resolved[0].(record.Record)["quotes"], any([]string{"q passed"}))
	same(t, resolved[1].(record.Record)["outcome"], any("failed"))
	snapshot.Readings = snapshot.Readings[:1]
	same(t, eventdom.MilestoneFact(snapshot, first).Object, "26 December")
	if eventdom.MilestoneFact(eventsdb.Snapshot{}, first) != nil || eventdom.MilestoneFact(snapshot, rows.Watch{}) != nil {
		t.Error("found a fact that does not exist")
	}
}

func TestEventViewShowsWhatTheReaderHasNotBeenTold(t *testing.T) {
	snapshot := timeline()
	snapshot.Event.Class = ptr(rows.ClassShock)
	snapshot.Event.MergedInto, snapshot.Event.NegativeMarker = ptr("EVT-0"), ptr("PAUSED")
	view := eventdom.EventView(snapshot, eventdom.Derived{
		UntoldCalls:      []rows.Call{{CallID: "CAL-2"}, {CallID: "CAL-1"}},
		UntoldMilestones: []rows.Watch{{}},
	})
	for key, want := range map[string]any{
		"call_expired": true, "call_expired_ids": []string{"CAL-1", "CAL-2"}, "milestone_resolved": true,
		"first_card_deadline": "2026-12-24T00:03:00Z", "merged_into": "EVT-0", "negative_marker": "PAUSED",
		"certainty_evidence_claims": []string{"OBS-1.1"}, "public_at_basis": "basis",
	} {
		same(t, view[key], want)
	}
	quiet := eventdom.EventView(timeline(), eventdom.Derived{})
	for _, key := range []string{"call_expired", "call_expired_ids", "milestone_resolved", "first_card_deadline"} {
		if _, shown := quiet[key]; shown {
			t.Errorf("%s is shown without a reason", key)
		}
	}
}

func TestOriginOfAMergedEventIsItsOwn(t *testing.T) {
	early, late := now(), now().Add(3*time.Hour)
	origin := func(id string, public *time.Time, freshness string, created time.Time) rows.Reading {
		return rows.Reading{ReadingID: id, Link: rows.LinkOrigin, PublicAt: public, Freshness: &freshness,
			PublicBasis: ptr("basis " + id), CreatedAt: created, Facts: []rows.Fact{{ID: id + ".1", Verified: true}}}
	}
	absorbed := origin("OBS-1", &early, "FIRST_PUBLIC", early)
	own := origin("OBS-2", ptr(late.UTC()), "FIRST_PUBLIC", late)
	snapshot := eventsdb.Snapshot{
		Event:    rows.Event{EventID: "EVT-2", PublicAt: &late, Freshness: ptr("FIRST_PUBLIC")},
		Readings: []rows.Reading{absorbed, own},
	}
	view := eventdom.EventView(snapshot, eventdom.Derived{})
	same(t, view["public_at_basis"], any("basis OBS-2"))
	same(t, view["certainty_evidence_claims"], any([]string{"OBS-2.1"}))
	snapshot.Event.PublicAt = nil
	same(t, eventdom.EventView(snapshot, eventdom.Derived{})["public_at_basis"], any("basis OBS-1"))
	snapshot.Readings[1].PublicAt = nil
	same(t, eventdom.EventView(snapshot, eventdom.Derived{})["public_at_basis"], any("basis OBS-2"))
}

func TestFactIDs(t *testing.T) {
	same(t, eventdom.FactID("OBS-1", 12), "OBS-1.12")
	reading, n, ok := eventdom.ParseFactID("OBS-1.12")
	if reading != "OBS-1" || n != 12 || !ok {
		t.Error("a fact ID was not read back")
	}
	for _, bad := range []string{"OBS-1", "OBS-1.0", "OBS-1.01", "OBS-1.c1", "OBS-1.+1", "CLM-1.1", "OBS-1.1.1"} {
		if _, _, ok := eventdom.ParseFactID(bad); ok {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestViewsOmitWhatIsNotKnown(t *testing.T) {
	bare := eventdom.FactView("EVT-1", "OBS-1", rows.Fact{ID: "OBS-1.1"})
	if state, shown := bare["state_claim"]; !shown || state != nil {
		t.Errorf("state_claim is %v", state)
	}
	for _, key := range []string{"verification_missing", "supersedes_claim_ids", "approval_dependency"} {
		if _, shown := bare[key]; shown {
			t.Errorf("%s is shown", key)
		}
	}
	full := eventdom.FactView("EVT-1", "OBS-1", rows.Fact{
		State: ptr("LIVE"), VerificationMissing: ptr("why"), Supersedes: []string{"OBS-0.1"},
		ApprovalDependency: &rows.ApprovalDependency{Scope: "TOKEN", TokenIDs: []string{"a"}, ClaimIDs: []string{"OBS-0.2"}},
		Evidence:           []rows.Citation{{ItemID: "ITM-1", Quote: "q"}},
	})
	same(t, full["evidence"], any([]any{record.Record{"item_id": "ITM-1", "quote": "q"}}))
	same(t, full["approval_dependency"], any(record.Record{
		"scope": "TOKEN", "token_ids": []string{"a"}, "claim_ids": []string{"OBS-0.2"},
	}))
	same(t, full["supersedes_claim_ids"], any([]string{"OBS-0.1"}))
	reading := eventdom.ReadingView(rows.Reading{ReadingID: "OBS-1", Link: rows.LinkDenial, PublicAt: ptr(now())})
	same(t, reading["link_type"], any("DENIAL"))
	same(t, reading["public_at"], any("2026-12-24T00:00:00Z"))
}

func TestWatchView(t *testing.T) {
	metric := eventdom.WatchView(rows.Watch{
		WatchID: "CND-1", Kind: rows.WatchMetric, Origin: eventdom.OriginDecision, Role: ptr("UPGRADE"),
		TokenID: ptr("a"), Expr: record.Record{"metric": "m"}, FiredAt: ptr(now()), ConsumedAt: ptr(now()),
	})
	same(t, metric["role"], any("UPGRADE"))
	same(t, metric["expr"], any(record.Record{"metric": "m"}))
	if _, marked := metric["agent_defined"]; marked || metric["fired_at"] == nil || metric["consumed_at"] == nil {
		t.Errorf("unexpected view %v", metric)
	}
	review := eventdom.WatchView(rows.Watch{
		Kind: rows.WatchReview, Origin: eventdom.OriginAnalyst, Text: "ok?", DueAt: ptr(now()),
	})
	same(t, review["role"], any("AGENT"))
	same(t, review["expr"], any(record.Record{"review_at": "2026-12-24T00:00:00Z", "review_question": "ok?"}))
	same(t, eventdom.WatchView(milestone("CND-3", rows.WatchArmed, 0))["milestone"], any("Vote ends"))
}

func TestProvenance(t *testing.T) {
	got := eventdom.Provenance("b", rows.Session{SessionID: "SES-1", Model: "m", PromptVersion: "p"})
	same(t, got, record.Record{"build": "b", "session_id": "SES-1", "model": "m", "prompt_version": "p"})
	if !slices.Contains(eventdom.Stages(), "LIVE") {
		t.Error("the ladder is incomplete")
	}
}
