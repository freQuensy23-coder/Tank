//go:build integration

package tank_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/pkg/tank"
)

func TestUSStockDomain_NVDA_EndToEnd_Run(t *testing.T) {
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()

	pgURL := testkit.PostgresURL(t)
	chClient := testkit.ClickHouse(t)
	chURL := os.Getenv("CLICKHOUSE_TEST_URL")

	fakeWeb := tank.NewMemoryWeb(map[string]tank.WebPage{
		"https://nvidianews.nvidia.com/releases/q4-guidance": {
			Title: "NVIDIA Raises Q4 Revenue Guidance by $4.2B",
			Text:  "NVIDIA officially raised Q4 FY2027 revenue guidance to $42.5B driven by Blackwell Ultra demand.",
		},
	}, nil)
	sink := tank.NewMemorySink()
	sb := tank.NewMemorySandbox(nil)
	var customToolCalled atomic.Int32

	const stockPrompt = "You are a US equities event analyst monitoring NASDAQ stocks for material earnings catalysts."

	llm := tank.NewScriptedLLM(
		tank.TurnResponse{
			ToolCalls: []tank.ToolCallRequest{
				{ID: "call_1", Name: "web_search", Arguments: `{"query":"NVIDIA Q4 guidance"}`},
				{ID: "call_2", Name: "lookup_sec_filing", Arguments: `{"ticker":"NVDA"}`},
			},
		},
		tank.TurnResponse{
			ToolCalls: []tank.ToolCallRequest{
				{
					ID:   "call_3",
					Name: "decide",
					Arguments: `{
						"decision": "SEND",
						"reason": "Confirmed material $4.2B Q4 revenue guidance raise.",
						"statement": "NVIDIA raises Q4 revenue guidance to $42.5B.",
						"text": "NVIDIA officially raised Q4 revenue guidance by $4.2B to $42.5B on Blackwell Ultra demand.",
						"source_url": "https://nvidianews.nvidia.com/releases/q4-guidance",
						"token_ids": ["nasdaq:NVDA"]
					}`,
				},
			},
		},
	)

	eng, err := tank.New(tank.Spec{
		ConfigDir:      repoConfigDir(t),
		DataDir:        t.TempDir(),
		DatabaseURL:    pgURL,
		ClickHouseURL:  chURL,
		MarketDatabase: chClient.Database(),
		Model:          "gpt-6.3-astra",
		LLM:            llm,
		WebSearch:      fakeWeb,
		WebFetch:       fakeWeb,
		Sandbox:        sb,
		DisableBrowser: true,
		Delivery:       sink,
		Classifier:     tank.AcceptAllClassifier(),
		Tools: []tank.Tool{
			{
				Name:        "lookup_sec_filing",
				Description: "Look up recent SEC 8-K filings for a ticker.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"ticker":{"type":"string"}},"required":["ticker"]}`),
				Run: func(_ context.Context, _ json.RawMessage) (string, error) {
					customToolCalled.Add(1)
					return `{"form":"8-K","item":"2.02","confirmed":true}`, nil
				},
			},
		},
		Domain: &tank.DomainSpec{
			Name:            "us-equities",
			BenchmarkSymbol: "SPY",
			Prompt:          stockPrompt,
			Assets: []tank.Asset{
				{ID: "nasdaq:NVDA", Name: "NVIDIA Corporation", Symbol: "NVDA", Sector: "US_SEMICONDUCTORS", Aliases: []string{"Nvidia"}, OfficialSites: []string{"nvidianews.nvidia.com"}},
				{ID: "nyse:SPY", Name: "SPDR S&P 500 ETF", Symbol: "SPY", Sector: "US_INDEX"},
			},
			Instruments: []tank.Instrument{
				{ID: "nasdaq:spot:NVDA-USD", AssetID: "nasdaq:NVDA", Venue: "nasdaq", VenueSymbol: "NVDA", MarketType: "SPOT"},
				{ID: "nyse:spot:SPY-USD", AssetID: "nyse:SPY", Venue: "nyse", VenueSymbol: "SPY", MarketType: "SPOT"},
			},
		},
	})
	if err != nil {
		t.Fatalf("tank.New failed: %v", err)
	}
	defer eng.Close()

	runErr := make(chan error, 1)
	go func() {
		runErr <- eng.Run(ctx)
	}()

	_, err = eng.SubmitNews(ctx, tank.NewsItem{
		Title:        "NVIDIA Raises Q4 Revenue Guidance by $4.2B",
		Body:         "NVIDIA raised Q4 revenue guidance to $42.5B on Blackwell Ultra shipments.",
		URL:          "https://nvidianews.nvidia.com/releases/q4-guidance",
		BypassFilter: true,
	})
	if err != nil {
		t.Fatalf("SubmitNews failed: %v", err)
	}

	testkit.Eventually(t, 30*time.Second, func() bool {
		return len(sink.Alerts()) == 1
	})

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Engine.Run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("Engine.Run did not shut down cleanly")
	}

	calls := llm.Calls()
	if len(calls) < 2 {
		t.Fatalf("expected at least 2 LLM turns, got %d", len(calls))
	}
	if !strings.Contains(calls[0].System, stockPrompt) {
		t.Errorf("LLM TurnRequest.System did not receive custom domain prompt")
	}
	var sawNews, sawToolResults bool
	for _, msg := range calls[0].Messages {
		if strings.Contains(msg.Text, "Blackwell Ultra") {
			sawNews = true
		}
	}
	for _, msg := range calls[1].Messages {
		for _, res := range msg.ToolResults {
			if res.Name == "lookup_sec_filing" && strings.Contains(res.Output, "8-K") {
				sawToolResults = true
			}
		}
	}
	if !sawNews {
		t.Errorf("first LLM turn did not receive the submitted news item in Messages")
	}
	if !sawToolResults {
		t.Errorf("second LLM turn did not receive custom tool result in Messages")
	}
	if customToolCalled.Load() != 1 {
		t.Errorf("expected custom tool lookup_sec_filing to be called once, got %d", customToolCalled.Load())
	}
	if len(fakeWeb.Queries()) == 0 {
		t.Errorf("expected MemoryWeb to receive web_search query")
	}

	decisions, err := eng.Decisions(testkit.Context(t))
	if err != nil {
		t.Fatalf("Decisions failed: %v", err)
	}
	if len(decisions) != 1 || !decisions[0].Send {
		t.Fatalf("expected 1 SEND decision, got %+v", decisions)
	}
	alerts := sink.Alerts()
	if len(alerts) != 1 || !strings.Contains(alerts[0].Text, "NVIDIA") {
		t.Fatalf("unexpected delivered alerts: %+v", alerts)
	}
}
