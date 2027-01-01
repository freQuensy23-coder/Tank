package tank_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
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

type customSink struct {
	received []tank.Alert
}

func (c *customSink) Deliver(_ context.Context, alert tank.Alert) (string, error) {
	c.received = append(c.received, alert)
	return "42", nil
}

func TestUSStockDomain_NVDA_PureImport(t *testing.T) {
	ctx := context.Background()
	fakeWeb := tank.NewMemoryWeb(map[string]tank.WebPage{
		"https://nvidianews.nvidia.com/releases/blackwell-ultra-guidance": {
			Title: "NVIDIA Raises Q4 Data Center Guidance by $4.2B",
			Text:  "SANTA CLARA — NVIDIA raises Q4 FY2027 revenue guidance to $42.5B on Blackwell Ultra shipments.",
		},
	}, nil)
	sink := &customSink{}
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
		ConfigDir:      repoConfigDir(t),
		Model:          "gpt-6.3-astra",
		PromptNote:     "Domain: US Equities",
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
				Run: func(_ context.Context, args json.RawMessage) (string, error) {
					return `{"form":"8-K","status":"filed"}`, nil
				},
			},
		},
		Domain: &tank.DomainSpec{
			Name:            "us-equities",
			BenchmarkSymbol: "SPY",
			Prompt:          stockPrompt,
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
			t.Errorf("browser tool %q leaked despite DisableBrowser", toolName)
		}
	}
	for _, wantTool := range []string{"decide", "web_search", "lookup_sec_filing"} {
		if !slices.Contains(preview.ToolNames, wantTool) {
			t.Errorf("expected tool %q in %v", wantTool, preview.ToolNames)
		}
	}

	hits, err := fakeWeb.Search(ctx, "NVIDIA guidance")
	if err != nil || len(hits) != 1 {
		t.Fatalf("fakeWeb.Search = %v, %v; want 1 hit", hits, err)
	}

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
			Name:            "crude-oil",
			BenchmarkSymbol: "RAW",
			Prompt:          oilPrompt,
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

	overrides, err := tank.BuildDomainOverrides(tank.DomainSpec{
		Name:            "crude-oil",
		BenchmarkSymbol: "RAW",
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
	if !strings.Contains(string(overrides["registry.yaml"]), "benchmark_symbol: RAW") {
		t.Errorf("expected benchmark_symbol: RAW in generated registry.yaml:\n%s", string(overrides["registry.yaml"]))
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLLMConstructorsAndNoProdConfigLeakage(t *testing.T) {
	var seenBody map[string]any
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &seenBody); err != nil {
			return nil, err
		}
		body := `{"id":"c1","model":"mistral-5-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"done"}}],"usage":{"prompt_tokens":12,"completion_tokens":4,"total_tokens":16}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	chatModel, err := tank.NewChatLLM(tank.ChatLLMConfig{
		Model:         "mistral-5-flash",
		BaseURL:       "http://127.0.0.1:19005/v1",
		APIKey:        "tok_123",
		SessionHeader: "X-Session-ID",
		Headers:       map[string]string{"User-Agent": "tank-test"},
		Transport:     rt,
	})
	if err != nil {
		t.Fatalf("NewChatLLM failed: %v", err)
	}
	resp, err := chatModel.Generate(context.Background(), tank.TurnRequest{
		System:   "Be concise.",
		Messages: []tank.Message{{Role: "user", Text: "ping"}},
	})
	if err != nil || resp.Text != "done" {
		t.Fatalf("chatModel.Generate = %+v, %v", resp, err)
	}
	if _, hasMax := seenBody["max_tokens"]; hasMax {
		t.Fatalf("max_tokens leaked when unset: %v", seenBody["max_tokens"])
	}
	if _, hasEffort := seenBody["reasoning_effort"]; hasEffort {
		t.Fatalf("reasoning_effort leaked when unset: %v", seenBody["reasoning_effort"])
	}

	eng, err := tank.New(tank.Spec{
		ConfigDir: repoConfigDir(t),
		LLM:       chatModel,
	})
	if err != nil {
		t.Fatalf("tank.New(NewChatLLM) failed: %v", err)
	}
	defer eng.Close()

	gotModel, err := eng.ModelID()
	if err != nil || gotModel != "mistral-5-flash" {
		t.Fatalf("ModelID() = %q, %v; want mistral-5-flash", gotModel, err)
	}
	p1, err := eng.PreviewPrompt(context.Background())
	if err != nil {
		t.Fatalf("PreviewPrompt failed: %v", err)
	}

	chatWithEffort, err := tank.NewChatLLM(tank.ChatLLMConfig{
		Model:           "mistral-5-flash",
		BaseURL:         "http://127.0.0.1:19005/v1",
		ReasoningEffort: "max",
	})
	if err != nil {
		t.Fatalf("NewChatLLM(max) failed: %v", err)
	}
	engMax, err := tank.New(tank.Spec{ConfigDir: repoConfigDir(t), LLM: chatWithEffort})
	if err != nil {
		t.Fatalf("tank.New(NewChatLLM max) failed: %v", err)
	}
	defer engMax.Close()
	p2, err := engMax.PreviewPrompt(context.Background())
	if err != nil {
		t.Fatalf("PreviewPrompt(max) failed: %v", err)
	}
	if p1.Version == p2.Version {
		t.Fatalf("prompt version should reflect explicit ReasoningEffort difference")
	}

	codexModel, err := tank.NewCodexLLM(tank.CodexLLMConfig{
		Model:           "gpt-6.3-astra",
		ReasoningEffort: "xhigh",
	})
	if err != nil {
		t.Fatalf("NewCodexLLM failed: %v", err)
	}
	engCodex, err := tank.New(tank.Spec{ConfigDir: repoConfigDir(t), LLM: codexModel})
	if err != nil {
		t.Fatalf("tank.New(NewCodexLLM) failed: %v", err)
	}
	defer engCodex.Close()
	if id, err := engCodex.ModelID(); err != nil || id != "gpt-6.3-astra" {
		t.Fatalf("ModelID() = %q, %v; want gpt-6.3-astra", id, err)
	}

	respModel, err := tank.NewResponsesLLM(tank.ResponsesLLMConfig{
		Model:           "gpt-6.3-astra",
		BaseURL:         "https://api.openai.com/v1",
		APIKey:          "sk-test",
		ReasoningEffort: "low",
	})
	if err != nil {
		t.Fatalf("NewResponsesLLM failed: %v", err)
	}
	engResp, err := tank.New(tank.Spec{ConfigDir: repoConfigDir(t), LLM: respModel})
	if err != nil {
		t.Fatalf("tank.New(NewResponsesLLM) failed: %v", err)
	}
	defer engResp.Close()
	if id, err := engResp.ModelID(); err != nil || id != "gpt-6.3-astra" {
		t.Fatalf("ModelID() = %q, %v; want gpt-6.3-astra", id, err)
	}
}
