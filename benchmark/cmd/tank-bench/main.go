package main

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/pkg/tank"
)

func main() {
	addr := os.Getenv("TANK_BENCH_WORLD")
	if addr == "" {
		_, _ = os.Stderr.WriteString("TANK_BENCH_WORLD must be set\n")
		os.Exit(2)
	}
	var shift time.Duration
	if given := os.Getenv("TANK_BENCH_CLOCK_SHIFT_S"); given != "" {
		secs, err := strconv.ParseInt(given, 10, 64)
		if err != nil {
			_, _ = os.Stderr.WriteString("TANK_BENCH_CLOCK_SHIFT_S must be a number of seconds\n")
			os.Exit(2)
		}
		shift = time.Duration(secs) * time.Second
	}
	clk := tank.NewShiftedClock(shift)
	sandboxName := os.Getenv("TANK_BENCH_SANDBOX_NAME")
	if sandboxName == "" {
		sandboxName = "tank-sandbox"
	}
	modelID := strings.TrimSpace(os.Getenv("TANK_BENCH_MODEL"))
	effort := strings.TrimSpace(os.Getenv("TANK_BENCH_REASONING_EFFORT"))
	protocol := strings.TrimSpace(os.Getenv("TANK_BENCH_LLM_PROTOCOL"))
	llmURL := strings.TrimSpace(os.Getenv("TANK_BENCH_LLM_URL"))
	llmKey := strings.TrimSpace(os.Getenv("TANK_BENCH_LLM_KEY"))
	sessionHeader := strings.TrimSpace(os.Getenv("TANK_BENCH_LLM_SESSION_HEADER"))
	var headers map[string]string
	if rawHdr := strings.TrimSpace(os.Getenv("TANK_BENCH_LLM_HEADERS_JSON")); rawHdr != "" {
		if err := json.Unmarshal([]byte(rawHdr), &headers); err != nil {
			_, _ = os.Stderr.WriteString("TANK_BENCH_LLM_HEADERS_JSON must be valid JSON object\n")
			os.Exit(2)
		}
	}

	var modelCfg *tank.ModelConfig
	directLLMURL := ""
	switch protocol {
	case "chat_completions":
		directLLMURL = llmURL
		modelCfg = &tank.ModelConfig{
			Model:           modelID,
			Protocol:        tank.ProtocolChatCompletions,
			BaseURL:         llmURL,
			APIKey:          llmKey,
			ReasoningEffort: effort,
			SessionHeader:   sessionHeader,
			Headers:         headers,
		}
	case "anthropic":
		directLLMURL = llmURL
		modelCfg = &tank.ModelConfig{
			Model:           modelID,
			Protocol:        tank.ProtocolAnthropic,
			BaseURL:         llmURL,
			APIKey:          llmKey,
			ReasoningEffort: effort,
			SessionHeader:   sessionHeader,
			Headers:         headers,
		}
	case "responses_direct":
		directLLMURL = llmURL
		modelCfg = &tank.ModelConfig{
			Model:           modelID,
			Protocol:        tank.ProtocolResponses,
			BaseURL:         llmURL,
			APIKey:          llmKey,
			ReasoningEffort: effort,
			SessionHeader:   sessionHeader,
			Headers:         headers,
		}
	default:
		if modelID != "" {
			modelCfg = &tank.ModelConfig{
				Model:           modelID,
				ReasoningEffort: effort,
			}
		}
	}

	transport := newWorldTransport(worldTransportConfig{
		WorldAddr:    addr,
		LLMURL:       llmURL,
		LLMKey:       llmKey,
		LLMModel:     modelID,
		DirectLLMURL: directLLMURL,
		LLMLogDir:    os.Getenv("TANK_BENCH_LLM_LOG_DIR"),
		Clock:        clk,
	})

	svc := tank.ServiceSpec{
		Spec: tank.Spec{
			Clock:          clk,
			Transport:      transport,
			MarketDatabase: os.Getenv("TANK_BENCH_MARKET"),
			SandboxName:    sandboxName,
			ModelConfig:    modelCfg,
			DisableBrowser: os.Getenv("TANK_SANDBOX_NO_BROWSER") == "1",
		},
		StubCaptureResolver: true,
	}
	os.Exit(tank.RunCLI(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, svc))
}
