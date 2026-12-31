package replay

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/result"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const bundleID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !record.Equal(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

func refused(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || err.Error() != text {
		t.Fatalf("got  %v\nwant %s", err, text)
	}
	if fault.KindOf(err) != string(kindReplayError) || !fault.IsRefusal(err) {
		t.Fatalf("%s is not a shown refusal of a replay", fault.KindOf(err))
	}
}

func at(t *testing.T, text string) time.Time {
	t.Helper()
	parsed, err := timeprec.ParseTime(text)
	must(t, err)
	return parsed
}

func given() record.Record {
	return record.Record{
		"version": 1, "case_id": "C-1", "cutoff": "2020-03-01T12:30:00Z", "assembled_at": "2020-03-02T00:00:00Z",
		"registry": record.Record{"tokens": []any{}}, "config": record.Record{"thresholds": record.Record{}},
		"items": []any{news("i1", "2020-03-01T12:00:00Z")},
	}
}

func news(ref, known string) record.Record {
	return record.Record{
		"ref": ref, "known_at": known, "source_id": "S14", "external_id": "x-" + ref, "title": "Title " + ref,
		"body": "Body " + ref, "published_at": "2020-03-01T11:59:00Z", "published_precision": "EXACT",
	}
}

func bar(open, known string) record.Record {
	return record.Record{"series": "KLINE", "known_at": known, "row": record.Record{
		"instrument_id": "binance:spot:AAVEUSDT", "open_time": open, "o": "1", "h": "1", "l": "1", "c": "1",
		"volume_native": "1", "volume_usd": "1", "complete": true, "source": "REST",
	}}
}

func unlocks(known, ts string, payload record.Record) record.Record {
	return record.Record{"known_at": known, "row": record.Record{
		"token_id": "AAVE", "kind": "UNLOCKS", "chain": "", "ts": ts, "available": true, "payload": payload,
	}}
}

func with(changes record.Record) record.Record {
	out := given()
	for key, value := range changes {
		out[key] = value
	}
	return out
}

func read(t *testing.T, value record.Record, manifest ...Verified) (*Case, error) {
	t.Helper()
	raw, err := json.Marshal(value)
	must(t, err)
	return load(raw, manifest)
}

func ready(t *testing.T, value record.Record, manifest ...Verified) *Case {
	t.Helper()
	c, err := read(t, value, manifest...)
	must(t, err)
	return c
}

func TestPort_reject_contaminated_or_unpinned(t *testing.T) {
	late := "2020-03-01T12:30:01Z"
	for name, tc := range map[string]struct {
		change record.Record
		text   string
	}{
		"outcomes":        {record.Record{"outcomes": record.Record{}}, "sealed evaluator data must be stored outside the input packet"},
		"sealed outcomes": {record.Record{"sealed_outcomes": nil}, "sealed evaluator data must be stored outside the input packet"},
		"expected":        {record.Record{"expected_outputs": []any{}}, "sealed evaluator data must be stored outside the input packet"},
		"name map": {
			record.Record{"items": []any{record.Record{"meta": record.Record{"name_map": record.Record{}}}}},
			"private name masking maps must remain outside pipeline inputs",
		},
		"replacements": {
			record.Record{"made_from": record.Record{"replacements": []any{}, "source_sha256": "x"}},
			"private name masking maps must remain outside pipeline inputs",
		},
		"insufficient": {
			record.Record{"fixture_status": "INSUFFICIENT_FIXTURE", "fixture_id": "F-03", "missing": []any{"a", "b"}},
			"insufficient_fixture: F-03: a; b",
		},
		"no version":   {record.Record{"version": 2}, "Unknown replay case version: 2"},
		"no registry":  {record.Record{"registry": nil}, "missing replay input registry"},
		"late item":    {record.Record{"items": []any{news("i1", late)}}, "packet contains post-cutoff observation"},
		"late message": {record.Record{"messages": []any{record.Record{"at": late, "kind": "NEW_ITEM", "item": "i1"}}}, "packet contains post-cutoff observation"},
		"late call": {
			record.Record{"calls": []any{record.Record{"at": late, "tool": "get_event", "arguments": record.Record{}}}},
			"packet contains post-cutoff observation",
		},
		"late page": {
			record.Record{"web": []any{record.Record{
				"known_at": late, "tool": "fetch_page", "arguments": record.Record{}, "result": record.Record{},
			}}},
			"packet contains post-cutoff observation",
		},
		"late receipt": {
			record.Record{"receipts": []any{record.Record{"alert": 1, "message_id": 5, "at": late}}},
			"packet contains post-cutoff observation",
		},
		"late field in a result": {
			record.Record{"calls": []any{record.Record{
				"at": "2020-03-01T12:00:00Z", "tool": "get_event", "arguments": record.Record{},
				"result": record.Record{"event": []any{record.Record{"observed_at": late}}},
			}}},
			"post-cutoff observation field: observed_at",
		},
		"late bar": {
			record.Record{"market": []any{bar("2020-03-01T12:29:30Z", "2020-03-01T12:29:40Z")}},
			"post-cutoff market observation or bar bucket end",
		},
		"later than assembled": {
			record.Record{"market": []any{bar("2020-03-01T12:00:00Z", "2020-03-02T00:00:01Z")}},
			"late market capture requires explicit assembled_at covering receipt",
		},
		"no market time": {
			record.Record{"market": []any{record.Record{"series": "KLINE", "known_at": late, "row": record.Record{}}}},
			"market record lacks semantic observation time",
		},
		"late unlocks without a schedule": {
			record.Record{"supply": []any{unlocks("2020-03-01T13:00:00Z", "2020-04-01T00:00:00Z", record.Record{})}},
			"late unlock capture requires schedule_as_of",
		},
		"message with a session": {
			record.Record{"messages": []any{record.Record{
				"at": "2020-03-01T12:00:00Z", "kind": "NEW_ITEM", "item": "i1", "session_id": "SES-1",
			}}},
			"Replay messages must preserve original item messages without remote session IDs",
		},
		"unknown message": {
			record.Record{"messages": []any{record.Record{"at": "2020-03-01T12:00:00Z", "kind": "SOMETHING"}}},
			"Invalid subsequent replay message",
		},
		"late story": {record.Record{"story": record.Record{"known_at": late}}, "packet contains post-cutoff observation"},
		"not chronological": {
			record.Record{"messages": []any{
				record.Record{"at": "2020-03-01T12:02:00Z", "kind": "NEW_ITEM", "item": "i1"},
				record.Record{"at": "2020-03-01T12:01:00Z", "kind": "MILESTONE"},
			}},
			"Original replay messages are not chronological",
		},
		"fixture outside the manifest": {
			record.Record{"fixture": record.Record{"fixture_id": "F-07"}}, notVerified,
		},
		"fixture without a name": {
			record.Record{"fixture": record.Record{"fixture_id": "X"}}, "invalid fixture identifier",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := read(t, with(tc.change))
			refused(t, err, tc.text)
		})
	}
}

func TestTheShippedManifestAdmitsNoFixture(t *testing.T) {
	packets, err := Manifest()
	must(t, err)
	if len(packets) != 0 {
		t.Fatalf("the manifest has %d packets", len(packets))
	}
	raw, err := json.Marshal(with(record.Record{"fixture": record.Record{"fixture_id": "F-07"}}))
	must(t, err)
	_, err = Load(raw)
	refused(t, err, notVerified)
}

func verified7(t *testing.T, packet record.Record) Verified {
	t.Helper()
	raw, err := json.Marshal(packet)
	must(t, err)
	return Verified{BundleID: record.SHA256Bytes(raw), FixtureID: "F-07"}
}

func readyFixture(t *testing.T, changes record.Record) *Case {
	t.Helper()
	packet := fixtureCase(changes)
	return ready(t, packet, verified7(t, packet))
}

func fixtureCase(changes record.Record) record.Record {
	row := record.Record{
		"fixture_id": "F-07", "known_at": record.Record{"i1": "2020-03-01T12:10:00Z"},
	}
	for key, value := range changes {
		row[key] = value
	}
	return with(record.Record{"items": []any{news("i1", "2024-01-01T00:00:00Z")}, "fixture": row})
}

func TestAVerifiedFixtureRunsOnItsSealedClock(t *testing.T) {
	c := readyFixture(t, nil)
	same(t, c.EvidenceMode(), ModeFixture)
	if n := len(c.VisibleItems(at(t, "2020-03-01T12:09:59Z"))); n != 0 {
		t.Fatalf("%d items are visible early", n)
	}
	if n := len(c.VisibleItems(at(t, "2020-03-01T12:10:00Z"))); n != 1 {
		t.Fatalf("%d items are visible", n)
	}
	wrong := verified7(t, fixtureCase(nil))
	wrong.FixtureID = "F-08"
	_, err := read(t, fixtureCase(nil), wrong)
	refused(t, err, notVerified)
	changed := fixtureCase(nil)
	changed["case_id"] = "C-2"
	_, err = read(t, changed, verified7(t, fixtureCase(nil)))
	refused(t, err, notVerified)
	for text, known := range map[string]record.Record{
		"insufficient_fixture: the item i1 has no simulated availability": {},
		"packet contains post-cutoff observation":                         {"i1": "2020-03-01T12:30:01Z"},
	} {
		packet := fixtureCase(record.Record{"known_at": known})
		_, err = read(t, packet, verified7(t, packet))
		refused(t, err, text)
	}
}

func TestAnExclusiveBoundaryHidesItsOwnMinute(t *testing.T) {
	c := readyFixture(t, record.Record{
		"cutoff_policy": exclusiveMinuteEnd, "known_at": record.Record{"i1": "2020-03-01T12:30:00Z"},
	})
	if n := len(c.VisibleItems(c.Cutoff())); n != 0 {
		t.Fatalf("%d items are visible at the boundary", n)
	}
}

func TestPort_trusted_reference_clock_binds_body_and_preserves_physical_observation(t *testing.T) {
	c := readyFixture(t, nil)
	item := c.items[0]
	known, err := c.fixture.clock.KnownAt(item)
	must(t, err)
	same(t, timeprec.ISO(known), timeprec.ISO(at(t, "2020-03-01T12:10:00Z")))
	same(t, timeprec.ISO(item.Row.ObservedAt), timeprec.ISO(at(t, "2024-01-01T00:00:00Z")))
	body := "another body"
	item.Row.Body = &body
	if _, err = c.fixture.clock.KnownAt(item); err == nil ||
		err.Error() != "Source item body/raw/clock identity differs from sealed fixture clock binding" {
		t.Fatal(err)
	}
	item.Ref = "i2"
	if _, err = c.fixture.clock.KnownAt(item); err == nil {
		t.Fatal("an unknown item has a time")
	}
}

func TestTheManifestIsCheckedStrictly(t *testing.T) {
	packet := func(bundle string) string {
		return `{"bundle_id":"` + bundle + `","fixture_id":"F-07","verified_at":"2026-01-01T00:00:00Z"}`
	}
	found, err := ParseManifest([]byte(`{"version":1,"packets":[` + packet(bundleID) + `]}`))
	must(t, err)
	same(t, found[0].BundleID, bundleID)
	for _, raw := range []string{
		`{"version":2,"packets":[]}`, `{"version":1}`, `{"version":1,"packets":[{}]}`,
		`{"version":1,"packets":[` + packet(bundleID) + `,` + packet(bundleID) + `]}`,
	} {
		if _, err := ParseManifest([]byte(raw)); err == nil {
			t.Fatalf("%s was accepted", raw)
		}
	}
}

func TestPort_late_market_capture_requires_assembly_and_preserves_real_receipt(t *testing.T) {
	c := ready(t, with(record.Record{"market": []any{
		bar("2020-03-01T12:00:00Z", "2020-03-01T12:01:05Z"), bar("2020-03-01T12:01:00Z", "2020-03-01T18:00:00Z"),
	}}))
	same(t, c.EvidenceMode(), ModeHistorical)
	if n := len(c.VisibleMarket(at(t, "2020-03-01T12:01:04Z"))); n != 0 {
		t.Fatalf("%d bars are visible before their receipt", n)
	}
	visible := c.VisibleMarket(at(t, "2020-03-01T12:02:00Z"))
	if len(visible) != 2 {
		t.Fatalf("%d bars are visible", len(visible))
	}
	same(t, timeprec.ISO(visible[0].RecordedAt(c)), timeprec.ISO(at(t, "2020-03-01T12:01:05Z")))
	same(t, timeprec.ISO(visible[1].RecordedAt(c)), timeprec.ISO(at(t, "2020-03-01T12:02:00Z")))
	unassembled := with(record.Record{"market": []any{bar("2020-03-01T12:01:00Z", "2020-03-01T18:00:00Z")}})
	delete(unassembled, "assembled_at")
	_, err := read(t, unassembled)
	refused(t, err, "late market capture requires explicit assembled_at covering receipt")
}

func TestPort_late_unlock_known_schedule_is_visible_for_past_and_upcoming_tranches(t *testing.T) {
	payload := record.Record{"schedule_as_of": "2020-03-01T10:00:00Z", "schedule_as_of_prec": "EXACT"}
	c := ready(t, with(record.Record{"supply": []any{unlocks("2020-03-01T18:00:00Z", "2020-04-01T00:00:00Z", payload)}}))
	same(t, c.EvidenceMode(), ModeHistorical)
	if n := len(c.VisibleSupply(at(t, "2020-03-01T09:59:59Z"))); n != 0 {
		t.Fatalf("%d calendars are visible before the schedule was known", n)
	}
	if n := len(c.VisibleSupply(at(t, "2020-03-01T10:00:00Z"))); n != 1 {
		t.Fatalf("%d calendars are visible", n)
	}
}

func TestPort_calendar_captured_before_cutoff_keeps_actual_availability(t *testing.T) {
	c := ready(t, with(record.Record{"supply": []any{
		unlocks("2020-03-01T12:15:00Z", "2020-03-01T12:00:00Z", record.Record{"schedule_as_of": "2020-02-01T00:00:00Z"}),
	}}))
	same(t, c.EvidenceMode(), ModeCapture)
	if n := len(c.VisibleSupply(at(t, "2020-03-01T12:14:59Z"))); n != 0 {
		t.Fatalf("%d calendars are visible before their receipt", n)
	}
	if n := len(c.VisibleSupply(at(t, "2020-03-01T12:15:00Z"))); n != 1 {
		t.Fatalf("%d calendars are visible", n)
	}
}

func TestTradesAreSkippedAndReported(t *testing.T) {
	c := ready(t, with(record.Record{"market": []any{
		record.Record{"series": "TRADE", "known_at": "2020-03-01T12:00:00Z", "row": record.Record{}},
		record.Record{"series": "TRADE", "known_at": "2020-03-01T12:00:00Z", "row": record.Record{}},
	}}))
	same(t, c.gaps(nil), []any{record.Record{"kind": "MARKET_TRADES", "rows": 2}})
}

func TestPort_clock_and_query_bounds(t *testing.T) {
	start, cutoff := at(t, "2020-03-01T12:00:00Z"), at(t, "2020-03-01T12:30:00Z")
	_, err := NewClock(cutoff.Add(time.Microsecond), cutoff, clock.System{})
	refused(t, err, "clock starts after cutoff")
	c, err := NewClock(start, cutoff, clock.System{})
	must(t, err)
	must(t, c.Advance(start))
	must(t, c.Advance(cutoff))
	refused(t, c.Advance(cutoff.Add(time.Microsecond)), "clock must advance monotonically within cutoff")
	refused(t, c.Advance(start), "clock must advance monotonically within cutoff")
	same(t, timeprec.ISO(c.Now()), timeprec.ISO(cutoff))
	generated := &ids{clock: c}
	first, second := generated.NewID("event"), generated.NewID("event")
	if first >= second {
		t.Fatalf("%s is not before %s", first, second)
	}
	same(t, first, (&ids{clock: c}).NewID("event"))
}

func TestCapturedToolsMeasureOnlyTheirOwnWaiting(t *testing.T) {
	start := at(t, "2020-03-01T12:00:00Z")
	c, err := NewClock(start, start, clock.System{})
	must(t, err)
	c.CountSleepOnly()
	same(t, c.Mono().String(), "0s")
	must(t, c.Sleep(t.Context(), time.Millisecond))
	same(t, c.Mono().String(), "1ms")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if c.Sleep(cancelled, time.Hour) == nil {
		t.Fatal("a cancelled wait succeeded")
	}
	same(t, c.Mono().String(), "1ms")
}

func TestTheProductionDatabaseIsNeverAReplayTarget(t *testing.T) {
	production := "postgresql://tank:x@db.internal:5432/tank"
	for _, url := range []string{
		"", production, "postgres://other:y@db.internal/tank?sslmode=disable", "host=db.internal user=tank dbname=tank",
	} {
		refused(t, CheckDatabaseURL(url, production), sharedDatabase)
	}
	must(t, CheckDatabaseURL("postgresql://tank:x@db.internal:5432/tank_replay", production))
	for _, name := range []string{"mkt", "", "mkt_other"} {
		refused(t, dropMarket(t.Context(), nil, name), "The production database is not dropped")
	}
	if name := newMarketName(); len(name) != len(marketPrefix)+databaseDigits || name == newMarketName() {
		t.Fatal(name)
	}
}

func TestTheConfigurationOfTheCaseRunsWithoutSecrets(t *testing.T) {
	c := ready(t, with(record.Record{
		"registry": record.Record{"tokens": []any{record.Record{"token_id": "NEWT", "note": "yes"}}},
		"config": record.Record{"thresholds": record.Record{
			"filter_cutoff": json.Number("1e-05"), "routing_cutoff": 0.5, "large": json.Number("2E3"),
		}},
	}))
	running := testkit.Generation(t)
	settings := running.Settings()
	settings.TelegramToken, settings.FirecrawlAPIKey, settings.FoundryAPIKey = "secret-a", "secret-b", "secret-c"
	settings.ReplayAgentDBPassword = "replay-agent"
	files := map[string][]byte{}
	for _, name := range running.Files("") {
		content, err := running.Bytes(name)
		must(t, err)
		files[name] = content
	}
	running, err := config.NewTestGeneration(settings, files, "", "")
	must(t, err)
	gen, err := c.generation(running, "postgresql://tank:x@localhost/tank_replay")
	must(t, err)
	same(t, gen.ThresholdFloat("filter_cutoff", 9), 1e-05)
	same(t, gen.ThresholdFloat("large", 9), 2000)
	registry, err := gen.YAML("registry")
	must(t, err)
	same(t, registry, c.registry)
	got := gen.Settings()
	if !got.Replay || got.DatabaseURL == running.Settings().DatabaseURL {
		t.Fatal("the replay settings point to production")
	}
	if got.TelegramToken != "" || got.FirecrawlAPIKey != "" || got.FoundryAPIKey != "" || got.EtherscanAPIKey != "" ||
		got.OpenRouterAPIKey != "" || got.ApifyAPIToken != "" {
		t.Fatal("a replay keeps an external secret")
	}
	if !strings.Contains(string(got.Sandbox.DatabaseURL), "tank_replay_agent") {
		t.Fatal("the sandbox of a replay does not use its own role")
	}
}

func TestPort_sealed_outcomes_only_after_freeze_and_immutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bundles", "x", "outputs.json")
	must(t, Freeze(path, []byte("one\n")))
	must(t, Freeze(path, []byte("one\n")))
	refused(t, Freeze(path, []byte("two\n")), "immutable replay artifact differs: "+path)
}

func finishedReport(t *testing.T, c *Case, failure error) *Report {
	t.Helper()
	r := newReport(c, CapturedTools, testkit.Generation(t))
	r.Output = &result.Document{Items: []record.Record{{"ref": "ITM-1"}}}
	must(t, r.close(t.Context(), t.Context(), failure))
	return r
}

func TestAReportIsFrozenOncePerCase(t *testing.T) {
	folder := t.TempDir()
	c := ready(t, given())
	first := finishedReport(t, c, nil)
	path, err := first.Save(folder, c)
	must(t, err)
	same(t, path, filepath.Join(folder, "bundles", c.SHA256(), "outputs.json"))
	second := finishedReport(t, c, nil)
	path, err = second.Save(folder, c)
	must(t, err)
	same(t, path, filepath.Join(folder, "bundles", c.SHA256(), "reproductions", second.RunID+".json"))
	loaded, report, err := LoadBundle(folder, c.SHA256())
	must(t, err)
	same(t, loaded.ID(), c.ID())
	reproduced, err := Reproduced(report, second)
	must(t, err)
	if !reproduced {
		t.Fatal("the same output is not reproduced")
	}
	failed := finishedReport(t, c, errors.New("password=hunter2"))
	path, err = failed.Save(folder, c)
	must(t, err)
	same(t, path, filepath.Join(folder, "attempts", failed.RunID+".json"))
	stored, err := os.ReadFile(path)
	must(t, err)
	if strings.Contains(string(stored), "hunter2") {
		t.Fatal("a report shows the text of an unknown error")
	}
	_, _, err = LoadBundle(folder, "../x")
	refused(t, err, "invalid bundle digest")
	must(t, os.WriteFile(filepath.Join(folder, "bundles", c.SHA256(), "inputs.json"), []byte("{}"), 0o600))
	_, _, err = LoadBundle(folder, c.SHA256())
	refused(t, err, brokenInput)
}

func TestTheKeysAndTheStatusOfAReport(t *testing.T) {
	c := ready(t, given())
	row := finishedReport(t, c, diverge(notFired)).Record()
	same(t, row["status"], "DIVERGED")
	same(t, row["divergence"], record.Record{"reason": notFired})
	same(t, row["failure"], nil)
	row = finishedReport(t, c, refuse(noCalls)).Record()
	same(t, row["status"], "FAILED")
	same(t, row["failure"], record.Record{"error_type": "ReplayError", "reason": noCalls})
	same(t, row["output"], nil)
	same(t, row["output_sha256"], "74234e98afe7498fb5daf1f36ac2d78acc339464f950703b8c019892f982b90b")
	same(t, row["performance_evidence"], false)
	if len(row) != 15 {
		t.Fatalf("%d keys", len(row))
	}
	_, err := Accepted(row)
	refused(t, err, notAccepted)
	broken := finishedReport(t, c, nil).Record()
	broken["output_sha256"] = bundleID
	_, err = Accepted(broken)
	refused(t, err, brokenOutput)

	cancelledContext, cancel := context.WithCancel(t.Context())
	cancel()
	same(t, reasonOf(cancelledContext, cancelledContext, context.Canceled), "Replay caller cancelled execution")
	expired, stop := context.WithTimeout(t.Context(), 0)
	defer stop()
	same(t, reasonOf(t.Context(), expired, context.DeadlineExceeded), "Replay completion deadline expired")
	same(t, reasonOf(t.Context(), t.Context(), errors.New("x")), "Execution failed; inspect the audited session/tool records")
}

func TestPort_fresh_ids_replace_captured_ones(t *testing.T) {
	known := newIdentities(map[string]string{"i1": "ITM-NEW"})
	must(t, known.learn(
		record.Record{"event_id": "EVT-OLD", "token_id": "AAVE", "milestones": []any{record.Record{"milestone_id": "MST-1"}}},
		record.Record{"event_id": "EVT-NEW", "token_id": "BTC", "milestones": []any{record.Record{"milestone_id": "MST-2"}}},
	))
	same(t, known.apply(record.Record{
		"event_id": "EVT-OLD", "item": "i1", "token": "AAVE", "dates": []any{"MST-1"}, "EVT-OLD": 1,
	}), record.Record{
		"event_id": "EVT-NEW", "item": "ITM-NEW", "token": "AAVE", "dates": []any{"MST-2"}, "EVT-NEW": 1,
	})
	refused(t, known.learn(record.Record{"event_id": "EVT-OLD"}, record.Record{"event_id": "EVT-3"}),
		"captured identity maps to conflicting replay identities")
}

type tools struct {
	contracts.ToolDispatcher
	names []string
}

func (d tools) Has(tool string) bool { return slices.Contains(d.names, tool) }

func TestOnlyACaseThatCanRunIsRepeated(t *testing.T) {
	truth := func(arguments, result record.Record) record.Record {
		return record.Record{"at": "2020-03-01T12:00:00Z", "tool": marketTruthTool, "arguments": arguments, "result": result}
	}
	public := "2020-03-01T11:00:00Z"
	shown := record.Record{"market_truth": []any{record.Record{"event_public_at": public}}}
	for name, tc := range map[string]struct {
		call, story   record.Record
		refusal, uses string
	}{
		"unknown tool": {
			call:    record.Record{"at": "2020-03-01T12:00:00Z", "tool": "lost_tool", "arguments": record.Record{}},
			refusal: "This case uses the tool lost_tool, which does not exist",
		},
		"no anchor":              {call: truth(record.Record{}, nil), refusal: noAnchor},
		"anchor of the call":     {call: truth(record.Record{"public_at": public}, nil), uses: public},
		"anchor of the result":   {call: truth(record.Record{}, shown), uses: public},
		"the story became known": {call: truth(record.Record{}, nil), story: record.Record{"known_at": public}},
	} {
		t.Run(name, func(t *testing.T) {
			c := ready(t, with(record.Record{"calls": []any{tc.call}, "story": tc.story}))
			r := &run{c: c, services: &Services{Dispatcher: tools{names: []string{marketTruthTool}}}}
			err := r.runnable()
			if tc.refusal != "" {
				refused(t, err, tc.refusal)
				return
			}
			must(t, err)
			same(t, record.Str(c.calls[0].arguments, "public_at"), tc.uses)
		})
	}
}

func forward(current *Clock) func(context.Context, time.Time) error {
	return func(_ context.Context, to time.Time) error {
		if !to.After(current.Now()) {
			return nil
		}
		return current.Advance(to)
	}
}

func TestAShorterListStillTeachesItsIdentities(t *testing.T) {
	known := newIdentities(nil)
	row := func(id string) any { return record.Record{"decision_id": id} }
	must(t, known.learn([]any{row("DEC-A"), row("DEC-B")}, []any{row("DEC-1")}))
	must(t, known.learn([]any{row("DEC-C")}, []any{row("DEC-3"), row("DEC-4")}))
	same(t, known.apply([]any{"DEC-A", "DEC-B", "DEC-C"}), []any{"DEC-1", "DEC-B", "DEC-3"})
}

func TestRowsInAnotherOrderArePairedByTheIdentitiesTheyShare(t *testing.T) {
	known := newIdentities(map[string]string{"EVT-A": "EVT-1", "EVT-B": "EVT-2"})
	row := func(event, chain string) any { return record.Record{"event_id": event, "milestone_id": chain} }
	must(t, known.learn([]any{row("EVT-A", "MST-A"), row("EVT-B", "MST-B")}, []any{row("EVT-2", "MST-2"), row("EVT-1", "MST-1")}))
	same(t, known.apply([]any{"MST-A", "MST-B"}), []any{"MST-1", "MST-2"})
	must(t, known.learn([]any{row("EVT-C", "MST-C"), row("EVT-B", "MST-B")}, []any{row("EVT-2", "MST-2"), row("EVT-3", "MST-3")}))
	same(t, known.apply([]any{"EVT-C", "MST-C"}), []any{"EVT-3", "MST-3"})
	refused(t, known.learn([]any{row("EVT-A", "MST-A")}, []any{row("EVT-9", "MST-1")}), conflictingIdentities)
}

func TestTheOrderOfAnIdentityListNeverConflictsWithANamedIdentity(t *testing.T) {
	known := newIdentities(nil)
	must(t, known.learn(record.Record{"item_ids": []any{"ITM-B", "ITM-A"}}, record.Record{"item_ids": []any{"ITM-1", "ITM-2"}}))
	same(t, known.apply("ITM-A"), "ITM-2")
	must(t, known.learn(record.Record{"item_id": "ITM-A"}, record.Record{"item_id": "ITM-1"}))
	must(t, known.learn(record.Record{"item_ids": []any{"ITM-A"}}, record.Record{"item_ids": []any{"ITM-7"}}))
	same(t, known.apply("ITM-A"), "ITM-1")
}

func TestAnotherModeIsNotAReproduction(t *testing.T) {
	c := ready(t, given())
	diagnostic, full := finishedReport(t, c, nil), finishedReport(t, c, nil)
	full.Mode = FreshSession
	_, err := Reproduced(full.Record(), diagnostic)
	refused(t, err, "Diagnostic reproduction requires a diagnostic bundle")
	_, err = Reproduced(diagnostic.Record(), full)
	refused(t, err, "Full reproduction requires a fresh-session bundle; use explicit diagnostic mode for captured tools")
	reproduced, err := Reproduced(full.Record(), full)
	must(t, err)
	if !reproduced {
		t.Fatal("a run does not reproduce itself")
	}
}

func page(known, title string, valid any) record.Record {
	return record.Record{
		"tool": "fetch_page", "arguments": record.Record{"url": "https://x.io"}, "known_at": known, "valid_until": valid,
		"result": record.Record{"url": "https://x.io/final", "title": title, "text": "text"},
	}
}

func asker(t *testing.T, c *Case, mode Mode, now string) *recorded {
	t.Helper()
	current, err := NewClock(at(t, now), c.cutoff, clock.System{})
	must(t, err)
	return &recorded{
		c: c, mode: mode, clock: current, abort: &abort{stop: func() {}},
		reach: forward(current),
	}
}

func fetchCall() (contracts.ToolCall, record.Record) {
	return contracts.ToolCall{Tool: "fetch_page", Raw: json.RawMessage(`{"url":"https://x.io"}`)},
		record.Record{"url": "https://x.io", "timeout_s": 20}
}

func TestAWebReadMovesTheClockToItsCapture(t *testing.T) {
	c := ready(t, with(record.Record{"web": []any{page("2020-03-01T12:20:00Z", "a", nil), page("2020-03-01T12:10:00Z", "a", nil)}}))
	w := asker(t, c, FreshSession, "2020-03-01T12:00:00Z")
	asked, args := fetchCall()
	chosen, err := w.choose(t.Context(), asked, args)
	must(t, err)
	same(t, timeprec.ISO(w.clock.Now()), timeprec.ISO(at(t, "2020-03-01T12:10:00Z")))
	found, err := pages{clock: w.clock}.Fetch(context.WithValue(t.Context(), chosenKey{}, chosen), "https://x.io", 0)
	must(t, err)
	same(t, []any{found.FinalURL, found.Title, found.Text}, []any{"https://x.io/final", "a", "text"})
}

func TestPort_transcript_web_reads_use_only_captured_results(t *testing.T) {
	c := ready(t, with(record.Record{"web": []any{page("2020-03-01T12:20:00Z", "a", nil), page("2020-03-01T12:10:00Z", "b", nil)}}))
	asked, args := fetchCall()
	w := asker(t, c, FreshSession, "2020-03-01T12:00:00Z")
	_, err := w.choose(t.Context(), asked, args)
	refused(t, err, manyOutcomes)
	refused(t, w.abort.cause(), noToolCapture)
	if len(w.unavailable()) != 1 {
		t.Fatal("the missing capture is not reported")
	}
	w = asker(t, c, CapturedTools, "2020-03-01T12:00:00Z")
	asked.Raw = json.RawMessage(`{"url":"https://other.io"}`)
	_, err = w.choose(t.Context(), asked, record.Record{"url": "https://other.io"})
	refused(t, err, noExactArguments)
	w = asker(t, ready(t, with(record.Record{"web": []any{page("2020-03-01T12:20:00Z", "a", nil)}})), CapturedTools, "2020-03-01T12:00:00Z")
	asked, args = fetchCall()
	_, err = w.choose(t.Context(), asked, args)
	refused(t, err, unavailableAt)
	_, err = pages{}.Fetch(t.Context(), "https://x.io", 0)
	refused(t, err, "Network forbidden during replay: web tool without a capture")
}

func TestPort_ambiguous_reference_capture_still_aborts(t *testing.T) {
	value := fixtureCase(record.Record{"phases": []any{record.Record{"phase_id": "initial"}}})
	value["web"] = []any{page("2020-03-01T12:10:00Z", "a", "2020-03-01T12:20:00Z"), page("2020-03-01T12:15:00Z", "b", nil)}
	c := ready(t, value, verified7(t, value))
	asked, args := fetchCall()
	for now, want := range map[string]string{
		"2020-03-01T12:09:00Z": noEvidence, "2020-03-01T12:12:00Z": "a", "2020-03-01T12:16:00Z": manyPages, "2020-03-01T12:20:00Z": "b",
	} {
		w := asker(t, c, FreshSession, now)
		chosen, err := w.choose(t.Context(), asked, args)
		if err == nil {
			same(t, record.Str(chosen.result.(record.Record), "title"), want)
			continue
		}
		same(t, err.Error(), want)
		if aborted := w.abort.cause() != nil; aborted != (want == manyPages) {
			t.Fatalf("%s aborts the run: %v", want, aborted)
		}
		if want == noEvidence && (!fault.IsRefusal(err) || len(w.unavailable()) != 1) {
			t.Fatal("missing evidence is not shown to the agent and reported")
		}
	}
}

func TestARecordedFailureIsRepeated(t *testing.T) {
	failed := func(status rows.ToolStatus, kind string) error {
		return (&capture{status: status, result: record.Record{"ok": false, "error": record.Record{
			"type": kind, "reason": "Source refused access to the page (HTTP 403)", "category": "SOURCE_HTTP",
		}}}).failure()
	}
	err := failed(rows.ToolError, "HTTPStatusError")
	var cause *contracts.SearchError
	if !errors.As(err, &cause) || cause.Category != "SOURCE_HTTP" || fault.KindOf(err) != "HTTPStatusError" {
		t.Fatal(err)
	}
	same(t, fault.KindOf(failed(rows.ToolRefused, "ValueError")), "ValueError")
	same(t, fault.KindOf(failed(rows.ToolRefused, "")), "Refusal")
}

func TestTheTransportAcceptsOnlyARecordedReceipt(t *testing.T) {
	stopped := &abort{stop: func() {}}
	client := &telegram{chat: alertsChatID, abort: stopped}
	_, err := client.SendText(t.Context(), contracts.TextMessage{ChatID: -2})
	refused(t, err, noTransport)
	if stopped.cause() != nil {
		t.Fatal("a message to the ops chat stops the run")
	}
	client.arm(&receipt{messageID: 7})
	sent, err := client.SendText(t.Context(), contracts.TextMessage{ChatID: alertsChatID})
	must(t, err)
	same(t, sent.MessageID, 7)
	_, err = client.SendText(t.Context(), contracts.TextMessage{ChatID: alertsChatID})
	refused(t, err, noTransport)
	refused(t, stopped.cause(), noTransport)
}
