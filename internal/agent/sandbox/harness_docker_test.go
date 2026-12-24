//go:build docker

package sandbox_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	testName      = "tankgo-agent-sandbox-test"
	agentSecret   = "FAKE-agent-password"
	etherscanFake = "FAKE-etherscan-key"
)

type variables map[string]string

func (v variables) Lookup(name string) (string, bool) {
	value, ok := v[name]
	return value, ok
}

func testImage() string {
	if image := os.Getenv("TANK_TEST_SANDBOX_IMAGE"); image != "" {
		return image
	}
	return testName
}

func uniqueName(kind string) string {
	id := clock.SystemIDs{}.NewID("T")
	return testName + "-" + kind + "-" + strings.ToLower(id[len(id)-10:])
}

func docker(t testing.TB, args ...string) string {
	t.Helper()
	output, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", args[0], err, output)
	}
	return strings.TrimSpace(string(output))
}

func dockerLater(t testing.TB, args ...string) {
	t.Helper()
	t.Cleanup(func() {
		if output, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Errorf("docker %s: %v\n%s", args[0], err, output)
		}
	})
}

func network(t testing.TB, options ...string) string {
	t.Helper()
	name := uniqueName("net")
	for range 50 {
		subnet := fmt.Sprintf("10.%d.%d.%d/28", 201+rand.IntN(50), rand.IntN(256), 16*rand.IntN(16))
		output, err := exec.Command("docker", append(append([]string{"network", "create", "--subnet", subnet}, options...), name)...).CombinedOutput()
		if err == nil {
			dockerLater(t, "network", "rm", name)
			return name
		}
		if !strings.Contains(string(output), "overlap") {
			t.Fatalf("docker network create: %v\n%s", err, output)
		}
	}
	t.Fatal("no free subnet for a test network")
	return ""
}

type setup struct {
	data, network string
	extra         variables
}

func newSetup(t testing.TB, extra variables) setup {
	t.Helper()
	return setup{data: t.TempDir(), network: network(t), extra: extra}
}

func (s setup) with(extra variables) setup {
	merged := maps.Clone(s.extra)
	if merged == nil {
		merged = variables{}
	}
	maps.Copy(merged, extra)
	s.extra = merged
	return s
}

func (s setup) settings() variables {
	settings := variables{
		"TANK_DATA_DIR":             s.data,
		"TANK_CONFIG_DIR":           filepath.Join(testRoot(), "config"),
		"TANK_CODEX_AUTH_PATH":      filepath.Join(s.data, "codex", "auth.json"),
		"TANK_BUILD_SHA":            strings.Repeat("0", 40),
		"TANK_SANDBOX_IMAGE":        testImage(),
		"TANK_SANDBOX_NETWORK":      s.network,
		"TANK_SANDBOX_MEMORY_MIB":   "1024",
		"TANK_AGENT_DB_PASSWORD":    agentSecret,
		"TANK_ETHERSCAN_API_KEY":    etherscanFake,
		"TANK_OPS_PROGRESS_ENABLED": "false",
	}
	maps.Copy(settings, s.extra)
	return settings
}

func (s setup) start(t testing.TB) *sandbox.Sandbox {
	t.Helper()
	made, err := sandbox.New(sandbox.Deps{
		Gen: generation(t, s.settings()), Clock: clock.System{}, Log: slog.New(slog.DiscardHandler), Name: testName,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := made.Sweep(ctx, func(context.Context, string) (bool, error) { return false, nil })
		if err != nil {
			t.Errorf("remove the test sandboxes: %v", err)
		}
		_ = made.Close(ctx)
	})
	return made
}

func generation(t testing.TB, settings variables) *config.Generation {
	t.Helper()
	loaded, err := config.Load(settings, variables{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	made, err := config.Resolve(loaded)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func testRoot() string {
	root, err := filepath.Abs("../../..")
	if err != nil {
		panic(err)
	}
	return root
}

func open(t testing.TB, s *sandbox.Sandbox, session string, files contracts.SessionFiles) contracts.Box {
	t.Helper()
	box, err := s.Open(testkit.Context(t), session, files)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func run(t testing.TB, box contracts.Box, command string) contracts.ExecResult {
	t.Helper()
	made, err := box.Exec(testkit.Context(t), command, time.Minute)
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	return made
}

func prints(t testing.TB, box contracts.Box, command, want string) {
	t.Helper()
	if got := run(t, box, command); got.Output != want || got.ExitCode != 0 {
		t.Errorf("%s: got %q (exit %d), want %q", command, got.Output, got.ExitCode, want)
	}
}

func builtin(t testing.TB, s *sandbox.Sandbox, box contracts.Box, name string, args any) (string, []contracts.ImageRef) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range s.Builtins() {
		if tool.Schema.Name == name {
			text, images, err := tool.Run(testkit.Context(t), box, raw)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return text, images
		}
	}
	t.Fatalf("no tool %s", name)
	return "", nil
}

func says(t testing.TB, s *sandbox.Sandbox, box contracts.Box, name string, args map[string]any, want string) {
	t.Helper()
	if got, _ := builtin(t, s, box, name, args); got != want {
		t.Errorf("%s %v:\n got %q\nwant %q", name, args, got, want)
	}
}

func containerOf(t testing.TB, session string) string {
	t.Helper()
	found := docker(t, "ps", "-aq", "--no-trunc", "--filter", "label=org.tank.sandbox.session="+session)
	if found == "" || strings.Contains(found, "\n") {
		t.Fatalf("session %s has containers %q", session, found)
	}
	return found
}

func session(t testing.TB) string {
	t.Helper()
	return strings.TrimPrefix(uniqueName("s"), testName+"-")
}
