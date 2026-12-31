//go:build integration

package compute_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/scenario"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const second = "uniswap:UNI"

func asked(tokens ...any) record.Record { return record.Record{"token_ids": tokens} }

func paths(shown record.Record) []string {
	var found []string
	for _, entry := range record.List(shown, "market_truth") {
		found = append(found, record.Str(entry.(record.Record), "path"))
	}
	return found
}

func TestMarketTruthIsAnchoredAtThePublicationOrAtTheFirstSight(t *testing.T) {
	w := scenario.New(t)
	w.Clock.Advance(time.Hour)
	w.Accepted("get_market_truth", asked(scenario.Token))
	public := testkit.Now().Add(-90 * time.Minute)
	args := asked(scenario.Token)
	args["public_at"] = public.Format(time.RFC3339)
	w.Accepted("get_market_truth", args)
	want := []contracts.Anchor{
		{At: testkit.Now(), Kind: "KNOWN_TO_US_AT", Exact: true}, {At: public, Kind: "PUBLIC_AT", Exact: true},
	}
	if !slices.EqualFunc(w.Market.Anchors, want, func(a, b contracts.Anchor) bool {
		return a.At.Equal(b.At) && a.Kind == b.Kind && a.Exact == b.Exact
	}) {
		t.Fatalf("%+v", w.Market.Anchors)
	}
	args["public_at"] = w.Clock.Now().Add(time.Second).Format(time.RFC3339)
	w.Refused("public_at cannot be later than now", "get_market_truth", args)
	if len(w.Market.Anchors) != 2 {
		t.Fatal(w.Market.Anchors)
	}
}

func TestPort_test_replayed_market_truth_call_awaits_the_job_of_its_call_minute(t *testing.T) {
	w := scenario.New(t)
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

func TestAStoryOfThisMinuteIsMeasuredUpToTheCall(t *testing.T) {
	w := scenario.New(t)
	w.Clock.Advance(20 * time.Second)
	shown := w.Accepted("get_market_truth", asked(scenario.Token))
	if !w.Truth.Cutoffs[0].Equal(w.Clock.Now()) || shown["requested_cutoff"] != "2026-12-24T00:00:20Z" {
		t.Fatal(w.Truth.Cutoffs, shown)
	}
	w.Clock.Advance(time.Minute)
	w.Accepted("get_market_truth", asked(scenario.Token))
	if !w.Truth.Cutoffs[1].Equal(testkit.Now().Add(time.Minute)) {
		t.Fatal(w.Truth.Cutoffs)
	}
}

func TestPort_test_market_analysis_boundary_rejects_collection_clock_precision(t *testing.T) {
	w := scenario.New(t)
	args := asked(scenario.Token)
	args["cutoff"], args["cutoff_prec"] = "2026-12-23T23:00:00Z", "COLLECTION_ONLY"
	w.Refused("Chosen boundaries require a value and explicit EXACT or BUCKET(size) precision", "get_market_truth", args)
	if len(w.Market.Captured) != 0 || len(w.Truth.Cutoffs) != 0 {
		t.Fatal(w.Market.Captured, w.Truth.Cutoffs)
	}
}

func TestTokenAskedTwiceIsCalculatedOnce(t *testing.T) {
	w := scenario.New(t)
	shown := w.Accepted("get_market_truth", asked(scenario.Token, second, scenario.Token))
	want := []string{
		"/workspace/market_truth/world_WLD_20261224T0000Z.json", "/workspace/market_truth/uniswap_UNI_20261224T0000Z.json",
	}
	if !slices.Equal(paths(shown), want) || !slices.Equal(w.Market.Captured, []string{scenario.Token, second}) {
		t.Fatal(paths(shown), w.Market.Captured)
	}
}

func TestMarketTruthFailuresLeaveNoAnswer(t *testing.T) {
	w := scenario.New(t)
	w.Truth.Err = errors.New("ClickHouse is away")
	if result := w.Dispatch("get_market_truth", asked(scenario.Token)); result.Status != rows.ToolError {
		t.Fatal(result)
	}
	if listed, err := os.ReadDir(filepath.Join(w.Folder, "workspace")); err != nil || len(listed) != 0 {
		t.Fatal(listed, err)
	}
}

func TestMarketTruthFileIsReplacedAndReadable(t *testing.T) {
	w := scenario.New(t)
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
	w := scenario.New(t)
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

func TestAtMostFiveTokensInOneCall(t *testing.T) {
	w := scenario.New(t)
	five := []any{scenario.Token, second, "bitcoin:BTC", "ethereum:ETH", "aave:AAVE"}
	w.Accepted("get_market_truth", asked(append(five, scenario.Token)...))
	w.Refused("Ask for at most 5 tokens in one call", "get_market_truth", asked(append(five, "cow:COW")...))
	if len(w.Truth.Cutoffs) != 5 {
		t.Fatal(w.Truth.Cutoffs)
	}
}
