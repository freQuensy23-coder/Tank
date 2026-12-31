// Command tank-bench runs Tank's real production core directly by importing pkg/tank —
// with zero Go -overlay hacks, zero string-patching, and zero reflection.
package main

import (
	"context"
	"os"
	"strconv"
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
	modelID := os.Getenv("TANK_BENCH_MODEL")
	transport := tank.NewWorldTransport(tank.WorldTransportConfig{
		WorldAddr: addr,
		LLMURL:    os.Getenv("TANK_BENCH_LLM_URL"),
		LLMKey:    os.Getenv("TANK_BENCH_LLM_KEY"),
		LLMModel:  modelID,
		LLMLogDir: os.Getenv("TANK_BENCH_LLM_LOG_DIR"),
		Clock:     clk,
	})

	spec := tank.Spec{
		Clock:               clk,
		Transport:           transport,
		MarketDatabase:      os.Getenv("TANK_BENCH_MARKET"),
		SandboxName:         sandboxName,
		Model:               modelID,
		DisableBrowser:      os.Getenv("TANK_SANDBOX_NO_BROWSER") == "1",
		StubCaptureResolver: true,
	}
	os.Exit(tank.RunCLI(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, spec))
}
