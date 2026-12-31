package tank_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/pkg/tank"
)

func repoConfigDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "config"))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestUSStockDomain_NVDA_PureImport(t *testing.T) {
	ctx := context.Background()
	fakeWeb := tank.NewMemoryWeb(map[string]tank.WebPage{
		"https://nvidianews.nvidia.com/releases/blackwell-ultra-guidance": {
			Title: "NVIDIA Raises Q4 Data Center Guidance by $4.2B",
			Text:  "SANTA CLARA — NVIDIA raises Q4 FY2027 revenue guidance to $42.5B on Blackwell Ultra shipments.",
		},
	}, nil)
	sink := tank.NewMemorySink()
	sb := tank.NewMemorySandbox(map[string][]byte{
		"/workspace/token-context/nasdaq:NVDA.md": []byte("# NVIDIA (NVDA)\nMarket cap: $3.4T. Primary exchange: NASDAQ."),
	})
	llm := tank.NewScriptedLLM(tank.TurnResponse{
		Text: "Verified NVIDIA guidance.",
		ToolCalls: []tank.ToolCallRequest{
			{ID: "c1", Name: "web_search", Arguments: `{"query":"NVIDIA Q4 guidance"}`},
		},
	})

	const stockPrompt = "You are a US equities event analyst monitoring NASDAQ/NYSE stocks for material earnings and guidance catalysts."

	eng, err := tank.New(tank.Spec{
		ConfigDir:              repoConfigDir(t),
		Model:                  "gpt-6.3-astra",
		PromptNote:             "Domain: US Equities",
		LLM:                    llm,
		WebSearch:              fakeWeb,
		WebFetch:               fakeWeb,
		Sandbox:                sb,
		DisableBrowser:         true,
		Delivery:               sink,
		Classifier:             tank.AcceptAllClassifier(),
		DisableSources:         true,
		DisableSupply:          true,
		DisableTelegramPolling: true,
		Domain: &tank.DomainSpec{
			Name:   "us-equities",
			Prompt: stockPrompt,
			Assets: []tank.Asset{
				{ID: "nasdaq:NVDA", Name: "NVIDIA Corporation", Symbol: "NVDA", Sector: "US_SEMICONDUCTORS", Aliases: []string{"Nvidia", "$NVDA"}, OfficialSites: []string{"nvidianews.nvidia.com"}},
				{ID: "nyse:SPY", Name: "SPDR S&P 500 ETF", Symbol: "SPY", Sector: "US_INDEX"},
			},
			Instruments: []tank.Instrument{
				{ID: "nasdaq:spot:NVDA-USD", AssetID: "nasdaq:NVDA", Venue: "nasdaq", VenueSymbol: "NVDA", MarketType: "SPOT"},
				{ID: "nyse:spot:SPY-USD", AssetID: "nyse:SPY", Venue: "nyse", VenueSymbol: "SPY", MarketType: "SPOT"},
			},
		},
	})
	if err != nil {
		t.Fatalf("tank.New(US stocks) failed: %v", err)
	}
	defer eng.Close()

	gotModel, err := eng.ModelID()
	if err != nil || gotModel != "gpt-6.3-astra" {
		t.Fatalf("ModelID() = %q, %v; want gpt-6.3-astra", gotModel, err)
	}

	preview, err := eng.PreviewPrompt(ctx)
	if err != nil {
		t.Fatalf("PreviewPrompt failed: %v", err)
	}
	if !strings.Contains(preview.System, stockPrompt) {
		t.Errorf("system prompt missing custom US equities prompt")
	}
	if !strings.Contains(preview.System, "Domain: US Equities") {
		t.Errorf("system prompt missing PromptNote")
	}
	for _, toolName := range preview.ToolNames {
		if strings.HasPrefix(toolName, "browser_") {
			t.Errorf("browser tool %q leaked despite custom memory sandbox / DisableBrowser", toolName)
		}
	}
	if !slices.Contains(preview.ToolNames, "decide") || !slices.Contains(preview.ToolNames, "web_search") {
		t.Errorf("expected core tools decide & web_search in %v", preview.ToolNames)
	}

	// Verify fake web search & fetch work cleanly through the capability interface.
	hits, err := fakeWeb.Search(ctx, "NVIDIA guidance")
	if err != nil || len(hits) != 1 {
		t.Fatalf("fakeWeb.Search = %v, %v; want 1 hit", hits, err)
	}

	// Verify truth/model.NewRegistry benchmarks NVDA cleanly against SPY (configured via BenchmarkSymbol).
	reg := model.NewRegistry(model.Snapshot{
		TokenID:         "nasdaq:NVDA",
		BenchmarkSymbol: "SPY",
		Tokens: []model.Token{
			{TokenID: "nasdaq:NVDA", Symbol: "NVDA"},
			{TokenID: "nyse:SPY", Symbol: "SPY"},
		},
		Instruments: []model.Instrument{
			{InstrumentID: "nasdaq:spot:NVDA-USD", TokenID: "nasdaq:NVDA", Venue: "nasdaq", Market: "SPOT"},
			{InstrumentID: "nyse:spot:SPY-USD", TokenID: "nyse:SPY", Venue: "nyse", Market: "SPOT"},
		},
	})
	if reg.BTC != "nyse:spot:SPY-USD" {
		t.Errorf("expected SPY benchmark instrument nyse:spot:SPY-USD, got %q", reg.BTC)
	}
	if !slices.Equal(reg.Candidates, []string{"nasdaq:spot:NVDA-USD"}) {
		t.Errorf("unexpected NVDA candidates: %v", reg.Candidates)
	}
}

func TestOilCommodityDomain_Brent_FuturesOnly(t *testing.T) {
	ctx := context.Background()
	const oilPrompt = "You are a global energy and crude oil analyst monitoring Brent and WTI futures for OPEC+ and supply disruptions."

	eng, err := tank.New(tank.Spec{
		ConfigDir:      repoConfigDir(t),
		Model:          "gpt-6.3-astra",
		Sandbox:        tank.NewMemorySandbox(nil),
		Delivery:       tank.NewMemorySink(),
		Classifier:     tank.AcceptAllClassifier(),
		DisableBrowser: true,
		Domain: &tank.DomainSpec{
			Name:   "crude-oil",
			Prompt: oilPrompt,
			Assets: []tank.Asset{
				{ID: "ice:BRENT", Name: "Brent Crude Oil", Symbol: "BRENT", Sector: "ENERGY_CRUDE", Aliases: []string{"Brent", "North Sea Brent"}},
				{ID: "nymex:WTI", Name: "WTI Crude Oil", Symbol: "WTI", Sector: "ENERGY_CRUDE"},
			},
			Instruments: []tank.Instrument{
				{ID: "ice:futures:BRENT-USD", AssetID: "ice:BRENT", Venue: "ice", VenueSymbol: "BRN1!", MarketType: "FUTURES"},
				{ID: "nymex:futures:WTI-USD", AssetID: "nymex:WTI", Venue: "nymex", VenueSymbol: "CL1!", MarketType: "FUTURES"},
			},
		},
	})
	if err != nil {
		t.Fatalf("tank.New(crude-oil) failed: %v", err)
	}
	defer eng.Close()

	preview, err := eng.PreviewPrompt(ctx)
	if err != nil {
		t.Fatalf("PreviewPrompt failed: %v", err)
	}
	if !strings.Contains(preview.System, oilPrompt) {
		t.Errorf("system prompt missing custom oil prompt")
	}

	// Verify truth/model.NewRegistry selects futures candidates for futures-only commodities (RAW benchmark mode).
	reg := model.NewRegistry(model.Snapshot{
		TokenID:         "ice:BRENT",
		BenchmarkSymbol: "RAW",
		Tokens: []model.Token{
			{TokenID: "ice:BRENT", Symbol: "BRENT"},
			{TokenID: "nymex:WTI", Symbol: "WTI"},
		},
		Instruments: []model.Instrument{
			{InstrumentID: "ice:futures:BRENT-USD", TokenID: "ice:BRENT", Venue: "ice", Market: "FUTURES"},
			{InstrumentID: "nymex:futures:WTI-USD", TokenID: "nymex:WTI", Venue: "nymex", Market: "FUTURES"},
		},
	})
	if !reg.Benchmark {
		t.Errorf("expected Benchmark=true raw-return mode for non-BTC oil domain")
	}
	if !slices.Equal(reg.Candidates, []string{"ice:futures:BRENT-USD"}) {
		t.Errorf("expected futures candidate for Brent crude, got %v", reg.Candidates)
	}

	// Verify generated domain config passes Tank's production ValidateRegistry check.
	overrides, err := tank.BuildDomainOverrides(tank.DomainSpec{
		Name: "crude-oil",
		Assets: []tank.Asset{
			{ID: "ice:BRENT", Name: "Brent Crude Oil", Symbol: "BRENT", Sector: "ENERGY_CRUDE"},
		},
		Instruments: []tank.Instrument{
			{ID: "ice:futures:BRENT-USD", AssetID: "ice:BRENT", Venue: "ice", VenueSymbol: "BRN1!", MarketType: "FUTURES"},
		},
	})
	if err != nil {
		t.Fatalf("BuildDomainOverrides failed: %v", err)
	}
	base, err := config.Resolve(config.Settings{ConfigDir: repoConfigDir(t)})
	if err != nil {
		t.Fatalf("config.Resolve failed: %v", err)
	}
	gen, err := base.WithOverrides(base.Settings(), overrides)
	if err != nil {
		t.Fatalf("WithOverrides failed: %v", err)
	}
	if err := config.ValidateRegistry(gen); err != nil {
		t.Fatalf("ValidateRegistry rejected oil domain config: %v", err)
	}
}
