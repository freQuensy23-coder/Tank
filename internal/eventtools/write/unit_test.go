package write

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func same(t *testing.T, got, want any) {
	t.Helper()
	if g, w := fmt.Sprintf("%v", got), fmt.Sprintf("%v", want); g != w {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

func parsed(t *testing.T, text string) record.Record {
	t.Helper()
	value, err := record.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return value.(record.Record)
}

const extractionText = `{"item_id": "ITM-00000000000000000000000001", "is_event": true, "statement": "Protocol launches",
"certainty": "HIGH", "certainty_reason": "Official post", "entities": [], "token_ids": ["uniswap:UNI"],
"event_time": {"value": null, "precision": "UNKNOWN", "quote": null},
"public_at": {"value": "2026-12-23T10:00:00Z", "precision": "HOUR", "basis": "Company post", "quote": null},
"freshness": "FRESH", "claims": [], "next_milestone": null, "checked_sources": ["https://example.org/a", "SEC feed: no answer"]}`

func TestToolsNamesAndLocks(t *testing.T) {
	var shown []string
	for _, tool := range newSet(t).Tools() {
		shown = append(shown, fmt.Sprintf("%s %d %v %v", tool.Name, tool.Lock, tool.Fit, tool.Prepare == nil))
	}
	same(t, strings.Join(shown, ", "), "record_event 1 false true, add_observation 2 false true, "+
		"merge_into 3 false true, set_assessment 2 false true, set_beneficiaries 2 false true")
}

func TestEventTimeNeedsADateWithTime(t *testing.T) {
	for text, want := range map[string]string{
		`{"value": "2026-12-23", "precision": "EXACT"}`:                "",
		`{"value": "2026-W52-3", "precision": "EXACT"}`:                "",
		`{"value": "2026-12-23", "precision": "BUCKET_1D"}`:            "",
		`{"value": "2026-12-23T10:00:00Z", "precision": "BUCKET_1H"}`:  "",
		`{"value": "2026-12-23T10:00:00Z", "precision": "UNKNOWN"}`:    "",
		`{"value": null, "precision": "EXACT"}`:                        "",
		`{"value": "2026-12-23T00:00:00Z", "precision": "EXACT"}`:      "2026-12-23T00:00:00Z",
		`{"value": "2026-12-23T10:30:00+03:00", "precision": "EXACT"}`: "2026-12-23T07:30:00Z",
	} {
		at, err := readEventTime(parsed(t, `{"event_time": `+text+`}`))
		if err != nil {
			t.Fatal(text, err)
		}
		got := ""
		if at != nil {
			got = at.Format(time.RFC3339)
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
	}
}

func TestPublicBasisHoldsChecksAndConfidence(t *testing.T) {
	args := parsed(t, extractionText)
	args["claims"] = parsed(t, `{"list": [
{"type": "FACT", "quote": "It launches.", "verified": false, "verification_missing": "no official announcement"},
{"type": "FACT", "quote": "It is live.", "verified": true, "verification_missing": "ignored"},
{"type": "FACT", "quote": "It pays.", "verified": false}]}`)["list"]
	found, err := newSet(t).extracted(args, itemFrom(record.Record{}), testkit.Now())
	if err != nil {
		t.Fatal(err)
	}
	same(t, *found.reading.PublicBasis, "Company post\nchecked sources: https://example.org/a\n"+
		"checked sources: SEC feed: no answer\nfailed checks: no official announcement\ntiming confidence: MEDIUM")
	if basisText("", nil, nil, "") != nil {
		t.Fatal("an empty basis is NULL")
	}
}

func TestDependencyOfARejectionIsKept(t *testing.T) {
	claims := asRecords(parsed(t, `{"list": [{"type": "STATE", "state_claim": "REJECTED", "quote": "No", "verified": true,
"approval_dependency": {"scope": "TOKEN", "token_ids": ["uniswap:UNI"], "claim_ids": ["OBS-A.1"]}}]}`)["list"])
	found, err := acceptClaims(claims, testItem, testEvent, "OBS-B", nil)
	if err != nil {
		t.Fatal(err)
	}
	stored := found.facts[0].ApprovalDependency
	same(t, stored.Status+" "+*stored.Reason, "TOKEN tokens: uniswap:UNI; claims: OBS-A.1")
	same(t, found.approvals["OBS-B.1"], "{TOKEN [uniswap:UNI] [OBS-A.1]}")
	same(t, record.Path(found.shown[0].(record.Record), "approval_dependency", "scope"), "TOKEN")
}

func milestone(id, source string, due, created time.Time) rows.Watch {
	return rows.Watch{
		WatchID: id, Kind: rows.WatchMilestone, Status: rows.WatchArmed, Text: "Vote " + id, SourceID: &source,
		DueAt: &due, CreatedAt: created,
	}
}

func TestProofConfirmsTheNewestMilestoneOfItsSource(t *testing.T) {
	s, now := newSet(t), testkit.Now()
	live := []rows.Watch{
		milestone("other", "S01", now, now), milestone("later", "S15", now.Add(time.Hour), now),
		milestone("due", "S15", now, now), milestone("old", "S15", now, now.Add(-time.Hour)),
		{WatchID: "nameless", DueAt: &now},
	}
	p := proof{moved: true, stage: "LIVE", claims: []rows.Fact{{Verified: true}}}
	same(t, s.registry.reached(live, rows.Item{SourceID: "S15", ObservedAt: now}, p).watchID, "due")
	if found := s.registry.reached(live[4:], rows.Item{SourceID: "S15", ObservedAt: now}, p); found != nil {
		t.Fatal("a milestone without a source cannot be confirmed")
	}
}

func TestOutcomeIsNumberedAfterTheClaims(t *testing.T) {
	snapshot := snapshotOf(t, "RUMOR", nil, nil, nil)
	snapshot.Watches = []rows.Watch{milestone("a", "S01", testkit.Now(), testkit.Now())}
	args := parsed(t, `{"link": "STATE_UPDATE", "freshness": "FRESH", "timing_confidence": "LOW",
"public_at": {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "basis": "Post"},
"claims": [{"type": "STATE", "state_claim": "LIVE", "quote": "Live.", "verified": true}]}`)
	found, err := newSet(t).observed(snapshot, itemFrom(record.Record{}), args, testkit.Now())
	if err != nil {
		t.Fatal(err)
	}
	same(t, len(found.reading.Facts), 2)
	same(t, found.reading.Facts[1].ID, eventdom.FactID(found.reading.ReadingID, 2))
	same(t, len(found.claims), 1)
	same(t, *found.reading.PublicBasis, "Post\ntiming confidence: LOW")
}

func assessmentText(class, chains string) string {
	dimension := `{"value": null, "reason": "NOT_SUPPORTED", "rationale": "Why", "evidence": []}`
	var dims []string
	for _, name := range dimensions() {
		dims = append(dims, `"`+name+`": `+dimension)
	}
	return `{"class": "` + class + `", "class_reasons": ["Reason"], "dims": {` + strings.Join(dims, ", ") +
		`}, "impact_horizon": {"impact_start": "WEEKS", "ramp_shape": "GRADUAL", "dependencies": []},
"capture_chains": [` + chains + `]}`
}

func chainText(token string, score int) string {
	return fmt.Sprintf(`{"token_id": %q, "capture_score": %d, "token_mechanism": {"active": true, "evidence": []}}`, token, score)
}

func TestAssessmentKeepsChainsOfOtherTokens(t *testing.T) {
	s, snapshot := newSet(t), snapshotOf(t, "LIVE", nil, []any{"uniswap:UNI"}, nil)
	first := parsed(t, assessmentText("LOW", chainText("uniswap:UNI", 1)+","+chainText("aave:AAVE", 2)))
	found, err := s.assessed(snapshot, first, testkit.Now())
	if err != nil {
		t.Fatal(err)
	}
	same(t, found.event.TokenIDs, "[uniswap:UNI aave:AAVE]")
	same(t, eventdom.Mentioned(found.event), "[uniswap:UNI]")
	snapshot.Event = found.event
	second := parsed(t, assessmentText("LOW", chainText("uniswap:UNI", 0)+","+chainText("uniswap:UNI", 3)))
	found, err = s.assessed(snapshot, second, testkit.Now())
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, chain := range found.event.Assessment.CaptureChains {
		kept = append(kept, fmt.Sprint(chain["token_id"], chain["capture_score"]))
	}
	same(t, kept, "[aave:AAVE2 uniswap:UNI3]")
	same(t, found.event.TokenIDs, "[uniswap:UNI aave:AAVE]")
}

func TestAssessmentLifecycleAndFirstMajor(t *testing.T) {
	s, now := newSet(t), testkit.Now()
	earlier := now.Add(-48 * time.Hour)
	for _, c := range []struct {
		lifecycle, want rows.Lifecycle
		news            time.Time
	}{
		{rows.LifecycleOpen, rows.LifecycleOpen, earlier},
		{rows.LifecycleClosed, rows.LifecycleOpen, now},
		{rows.LifecycleInvalidated, rows.LifecycleInvalidated, earlier},
	} {
		snapshot := snapshotOf(t, "LIVE", nil, nil, nil)
		snapshot.Event.Lifecycle, snapshot.Event.LastNewsAt = c.lifecycle, earlier
		found, err := s.assessed(snapshot, parsed(t, assessmentText("MAJOR", "")), now)
		if err != nil {
			t.Fatal(err)
		}
		same(t, found.event.Lifecycle, c.want)
		same(t, found.event.LastNewsAt, c.news)
		same(t, found.event.MajorAt, &now)
		snapshot.Event.MajorAt = &earlier
		if found, err = s.assessed(snapshot, parsed(t, assessmentText("MAJOR", "")), now); err != nil {
			t.Fatal(err)
		}
		same(t, *found.event.MajorAt, earlier)
		if found, err = s.assessed(snapshot, parsed(t, assessmentText("LOW", "")), now); err != nil {
			t.Fatal(err)
		}
		same(t, *found.event.MajorAt, earlier)
		same(t, len(found.sources), 0)
	}
}

func TestSourcesOfCurrentEdgesAreFollowed(t *testing.T) {
	s, snapshot := newSet(t), snapshotOf(t, "LIVE", nil, nil, nil)
	edge := func(token string, current bool) record.Record {
		return record.Record{"token_id": token, "current": current}
	}
	snapshot.Event.Beneficiaries = &rows.Beneficiaries{Edges: []record.Record{
		edge("uniswap:UNI", true), edge("aave:AAVE", false), {"token_id": nil},
	}}
	found, err := s.assessed(snapshot, parsed(t, assessmentText("MAJOR", "")), testkit.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := s.registry.officialSources([]string{"uniswap"}, nil)
	if len(want) == 0 || !slices.Equal(found.sources, want) {
		t.Fatalf("got %v, want %v", found.sources, want)
	}
}

func TestPort_test_magnitude_agent_judgment_is_preserved_with_or_without_ratio_metadata(t *testing.T) {
	given := parsed(t, assessmentText("LOW", ""))
	claims := []rows.Fact{{ID: "OBS-A.1", Type: "NUMBER"}}
	record.Map(record.Map(given, "dims"), "magnitude")["value"] = json.Number("9")
	record.Map(record.Map(given, "dims"), "magnitude")["evidence"] = []any{"OBS-A.1"}
	for _, basis := range []any{nil, record.Record{"kind": "USAGE_REVENUE"}} {
		given["magnitude_basis"] = basis
		shown, _, err := assess("LIVE", claims, given, testkit.Now())
		if err != nil {
			t.Fatal(err)
		}
		same(t, record.Path(shown, "dims", "magnitude", "value"), "9")
		same(t, shown["magnitude_basis"], basis)
	}
}

func TestRefusalKindsAndFieldList(t *testing.T) {
	_, err := acceptClaims([]record.Record{{"type": "FACT", "verified": "yes"}}, "", "", "", nil)
	if fault.KindOf(err) != "TypeError" {
		t.Fatal(fault.KindOf(err), err)
	}
	err = checkExtraction(record.Record{})
	same(t, err, "Missing extraction fields: certainty,certainty_reason,checked_sources,claims,entities,event_time,"+
		"freshness,is_event,item_id,next_milestone,public_at,statement,token_ids")
}
