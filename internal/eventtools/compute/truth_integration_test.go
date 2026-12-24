//go:build integration

package compute_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const second = "uniswap:UNI"

func two(t *testing.T) record.Record {
	start := scenario.Start(t)
	mapped := record.Map(start, "map")
	edge := record.CloneRecord(mapped["edges"].([]any)[0].(record.Record))
	edge["edge_id"], edge["token_id"], edge["role"] = "EDG-uniswap", second, "SECONDARY"
	mapped["edges"] = append(mapped["edges"].([]any), edge)
	mapped["analysis_set"] = []any{scenario.Token, second}
	return start
}

func asked(tokens ...any) record.Record { return record.Record{"token_ids": tokens} }

func paths(shown record.Record) []string {
	var found []string
	for _, entry := range record.List(shown, "market_truth") {
		found = append(found, record.Str(entry.(record.Record), "path"))
	}
	return found
}

func TestPort_test_least_repriced_ranks_all_credible_tokens_on_partial_refresh(t *testing.T) {
	w := scenario.New(t)
	start := two(t)
	start["truths"] = []any{}
	w.Build(start)
	early, heavy := w.Truths(), w.Truths()
	record.Map(early, "relative")["repricing_band"] = "UNPRICED"
	record.Map(heavy, "relative")["repricing_band"] = "HEAVY"
	w.AddTruth(second, testkit.Now().Add(-5*time.Minute), early)
	w.Truth.Fresh = map[string]record.Record{scenario.Token: heavy}
	shown := w.Accepted("get_market_truth", asked(scenario.Token))
	if least := record.Map(shown, "least_repriced_edge"); least["role"] != "SECONDARY" {
		t.Fatal(shown)
	}
	stored := w.Event().Beneficiaries.LeastRepriced
	if stored == nil || *stored.EdgeID != "EDG-uniswap" {
		t.Fatalf("%+v", stored)
	}
	if !slices.Equal(w.Market.Captured, []string{scenario.Token}) || !slices.Equal(w.Ops.Events, []string{scenario.Event}) {
		t.Fatal(w.Market.Captured, w.Ops.Events)
	}
}

func TestPort_test_market_truth_before_a_scheduled_t0_escalates_at_t1_then_again_at_t0(t *testing.T) {
	w := scenario.Begin(t)
	public, due := testkit.Now().Add(-time.Hour), testkit.Now().Add(30*time.Minute)
	w.ChangeEvent(record.Record{
		"event_time": due.Format(time.RFC3339), "public_at": public.Format(time.RFC3339), "public_precision": "EXACT",
	})
	for _, wait := range []float64{0, 0, 3600} {
		w.Wait(wait)
		args := asked(scenario.Token)
		args["cutoff"] = testkit.Now().Add(time.Duration(len(w.Market.Anchors)) * time.Hour).Format(time.RFC3339)
		w.Accepted("get_market_truth", args)
	}
	before, early, after := w.Market.Anchors[0], w.Market.Anchors[1], w.Market.Anchors[2]
	if early != before {
		t.Fatalf("the capture of a time that has not come was ordered at %+v", early)
	}
	if !before.At.Equal(public) || before.Kind != "T1" || !before.Exact || !after.At.Equal(due) || after.Kind != "T0" {
		t.Fatalf("%+v %+v", before, after)
	}
	w.ChangeEvent(record.Record{"event_time": nil, "public_at": public.Format(time.RFC3339), "public_precision": "HOUR"})
	w.Accepted("get_market_truth", asked(scenario.Token))
	if hour := w.Market.Anchors[3]; !hour.At.Equal(public) || hour.Exact {
		t.Fatalf("%+v", hour)
	}
	w.ChangeEvent(record.Record{"public_at": nil})
	w.Accepted("get_market_truth", asked(scenario.Token))
	if known := w.Market.Anchors[4]; known.Kind != "KNOWN_TO_US_AT" || known.Exact {
		t.Fatalf("%+v", known)
	}
}

func TestPort_test_replayed_market_truth_call_awaits_the_job_of_its_call_minute(t *testing.T) {
	w := scenario.Begin(t)
	called := w.Call("get_market_truth", asked(scenario.Token))
	called.CalledAt = testkit.Now().Add(-30*time.Minute + 20*time.Second)
	result, err := w.Tools.Dispatch(testkit.Context(t), called, scenario.Write(called))
	scenario.Must(t, err)
	if result.Status != rows.ToolOK || !w.Truth.Cutoffs[0].Equal(testkit.Now().Add(-30*time.Minute)) {
		t.Fatal(result.Text, w.Truth.Cutoffs)
	}
	again, err := w.Tools.Dispatch(testkit.Context(t), called, scenario.Write(called))
	scenario.Must(t, err)
	if again.Text != result.Text || len(w.Truth.Cutoffs) != 1 {
		t.Fatal(again.Text, w.Truth.Cutoffs)
	}
}

func TestPort_test_market_analysis_boundary_rejects_collection_clock_precision(t *testing.T) {
	w := scenario.Begin(t)
	args := asked(scenario.Token)
	args["cutoff"], args["cutoff_prec"] = "2026-12-23T23:00:00Z", "COLLECTION_ONLY"
	w.Refused("Chosen boundaries require a value and explicit EXACT or BUCKET(size) precision", "get_market_truth", args)
	if len(w.Market.Captured) != 0 || len(w.Truth.Cutoffs) != 0 {
		t.Fatal(w.Market.Captured, w.Truth.Cutoffs)
	}
}

func TestTokenAskedTwiceIsCalculatedOnce(t *testing.T) {
	w := scenario.New(t)
	w.Build(two(t))
	shown := w.Accepted("get_market_truth", asked(scenario.Token, second, scenario.Token))
	want := []string{
		"/workspace/market_truth/world_WLD_20261224T0000Z.json", "/workspace/market_truth/uniswap_UNI_20261224T0000Z.json",
		"/workspace/market_truth/world_WLD_20261224T0000Z.json",
	}
	if !slices.Equal(paths(shown), want) || !slices.Equal(w.Market.Captured, []string{scenario.Token, second}) {
		t.Fatal(paths(shown), w.Market.Captured)
	}
}

func TestMarketTruthFailuresLeaveNoAnswer(t *testing.T) {
	w := scenario.Begin(t)
	w.Truth.Err = errors.New("ClickHouse is away")
	if result := w.Dispatch("get_market_truth", asked(scenario.Token)); result.Status != rows.ToolError {
		t.Fatal(result)
	}
	w.Truth.Err, w.Ops.Err = nil, errors.New("lost")
	if result := w.Dispatch("get_market_truth", asked(scenario.Token)); result.Status != rows.ToolError {
		t.Fatal(result)
	}
	if w.Event().Beneficiaries.LeastRepriced != nil {
		t.Fatal("the ranking of a failed call was kept")
	}
}

func TestEventClosedMeanwhileKeepsItsMap(t *testing.T) {
	w := scenario.Begin(t)
	w.Truth.Before = func() { w.ChangeEvent(record.Record{"lifecycle": "CLOSED"}) }
	shown := w.Accepted("get_market_truth", asked(scenario.Token))
	if _, ranked := shown["least_repriced_edge"]; ranked || len(paths(shown)) != 1 {
		t.Fatal(shown)
	}
	if w.Event().Beneficiaries.LeastRepriced != nil {
		t.Fatal("a closed event was changed")
	}
}

func TestMarketTruthFileIsReplacedAndReadable(t *testing.T) {
	w := scenario.Begin(t)
	file := filepath.Join(w.Folder, "workspace", "market_truth", "world_WLD_20261224T0000Z.json")
	w.Truth.Fresh = map[string]record.Record{scenario.Token: {"move_class": "FIRST"}}
	w.Accepted("get_market_truth", asked(scenario.Token))
	w.Truth.Fresh = map[string]record.Record{scenario.Token: {"move_class": "SECOND"}}
	w.Accepted("get_market_truth", asked(scenario.Token))
	content, err := os.ReadFile(file)
	scenario.Must(t, err)
	decoded, err := record.DecodeRecord(content)
	scenario.Must(t, err)
	if decoded["move_class"] != "SECOND" || decoded["token"] != "World (WLD) · world:WLD" || decoded["mta_id"] != nil {
		t.Fatal(decoded)
	}
	info, err := os.Stat(file)
	scenario.Must(t, err)
	entries, err := os.ReadDir(filepath.Dir(file))
	scenario.Must(t, err)
	if info.Mode().Perm() != 0o644 || len(entries) != 1 {
		t.Fatal(info.Mode(), entries)
	}
}

func TestMarketTruthNeverLeavesTheWorkspace(t *testing.T) {
	w := scenario.Begin(t)
	outside := t.TempDir()
	scenario.Must(t, os.Symlink(outside, filepath.Join(w.Folder, "workspace", "market_truth")))
	if result := w.Dispatch("get_market_truth", asked(scenario.Token)); result.Status != rows.ToolError {
		t.Fatal(result)
	}
	entries, err := os.ReadDir(outside)
	scenario.Must(t, err)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
	scenario.Must(t, os.RemoveAll(filepath.Join(w.Folder, "workspace")))
	if result := w.Dispatch("get_market_truth", asked(scenario.Token)); result.Status != rows.ToolError {
		t.Fatal(result)
	}
}

func TestPort_test_late_replay_ranks_beneficiaries_on_the_newest_stored_truth(t *testing.T) {
	w := scenario.New(t)
	start := two(t)
	start["truths"] = []any{}
	w.Build(start)
	called := testkit.Now().Add(-30 * time.Minute)
	band := func(name string) record.Record {
		truth := w.Truths()
		record.Map(truth, "relative")["repricing_band"] = name
		return truth
	}
	w.AddTruth(scenario.Token, called.Add(10*time.Minute), band("UNPRICED"))
	w.AddTruth(second, called.Add(time.Minute), band("HEAVY"))
	w.Truth.Fresh = map[string]record.Record{second: band("NEGATIVE")}
	late := w.Call("get_market_truth", asked(second))
	late.CalledAt = called.Add(5 * time.Second)
	result, err := w.Tools.Dispatch(testkit.Context(t), late, scenario.Write(late))
	scenario.Must(t, err)
	if result.Status != rows.ToolOK || !w.Truth.Cutoffs[0].Equal(called) {
		t.Fatal(result.Text, w.Truth.Cutoffs)
	}
	if least := w.Event().Beneficiaries.LeastRepriced; least == nil || *least.EdgeID == "EDG-uniswap" {
		t.Fatalf("%+v", least)
	}
}
