package config_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

func recordingLogger() (*slog.Logger, *bytes.Buffer) {
	var out bytes.Buffer
	return slog.New(redact.NewHandler(&out, redact.NewSet(), slog.LevelInfo)), &out
}

func load(t *testing.T, env map[string]string) config.Settings {
	t.Helper()
	variables := config.Variables{"home": "/home/tester"}
	for name, value := range env {
		variables[strings.ToLower(name)] = value
	}
	s, err := config.Load(variables, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPort_test_secrets_come_from_the_environment_names_of_the_env_file(t *testing.T) {
	env := map[string]string{
		"TELEGRAM_BOT_TOKEN":            "FAKE-telegram",
		"CODEX_GATEWAY_KEY":             "FAKE-internal-key",
		"ETHERSCAN_API_KEY":             "FAKE-etherscan",
		"APIFY_API_TOKEN":               "FAKE-apify-token",
		"FIRECRAWL_API_KEY":             "FAKE-firecrawl",
		"OPENROUTER_API_KEY":            "FAKE-openrouter",
		"TANK_FOUNDRY_API_KEY":          "FAKE-foundry",
		"TANK_DB_PASSWORD":              "FAKE tank/pass",
		"TANK_AGENT_DB_PASSWORD":        "FAKE agent",
		"TANK_REPLAY_AGENT_DB_PASSWORD": "FAKE replay",
	}
	s := load(t, env)
	for got, want := range map[config.Secret]string{
		s.TelegramToken:         "FAKE-telegram",
		s.GatewayKey:            "FAKE-internal-key",
		s.EtherscanAPIKey:       "FAKE-etherscan",
		s.ApifyAPIToken:         "FAKE-apify-token",
		s.FirecrawlAPIKey:       "FAKE-firecrawl",
		s.OpenRouterAPIKey:      "FAKE-openrouter",
		s.FoundryAPIKey:         "FAKE-foundry",
		s.AgentDBPassword:       "FAKE agent",
		s.ReplayAgentDBPassword: "FAKE replay",
		s.DatabaseURL:           "postgresql://tank:FAKE%20tank%2Fpass@postgres:5432/tank",
	} {
		if got.Reveal() != want {
			t.Errorf("got %q, want %q", got.Reveal(), want)
		}
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	log, lines := recordingLogger()
	log.Info("settings", "token", s.TelegramToken, "all", s)
	for _, text := range []string{fmt.Sprint(s), fmt.Sprintf("%+v %#v %q %x", s, s, s.TelegramToken, s.TelegramToken), string(encoded), lines.String()} {
		if strings.Contains(text, "FAKE") {
			t.Errorf("a secret is visible in %s", text)
		}
	}
}

func TestSecretsCoverEverySecretField(t *testing.T) {
	name := regexp.MustCompile(`(APIKey|Password|Secret|Token|Key)$`)
	settings := reflect.New(reflect.TypeFor[config.Settings]()).Elem()
	var want []string
	for i := range settings.NumField() {
		field := settings.Type().Field(i)
		if field.Type == reflect.TypeFor[config.Secret]() {
			if !name.MatchString(field.Name) {
				continue
			}
			want = append(want, "value-"+field.Name)
			settings.Field(i).SetString("value-" + field.Name)
		} else if name.MatchString(field.Name) {
			t.Errorf("%s must be a Secret", field.Name)
		}
	}
	s := settings.Interface().(config.Settings)
	s.DatabaseURL = "postgresql://tank:FAKE%20p%40ss@postgres:5432/tank"
	s.ClickHouseURL = "http://tank:click%2Fhouse@clickhouse:8123"
	s.Sandbox.DatabaseURL = "postgresql://tank_agent:agent@postgres:5432/tank"
	want = append(want, "FAKE%20p%40ss", "FAKE p@ss", "click%2Fhouse", "click/house", "agent")
	got := s.Secrets()
	for _, secret := range want {
		if !slices.Contains(got, secret) {
			t.Errorf("%q is missing", secret)
		}
	}
	if slices.Contains((config.Settings{}).Secrets(), "") {
		t.Error("an empty secret is listed")
	}
}

func TestPort_test_configuration_values_never_come_from_environment(t *testing.T) {
	for _, name := range []string{"TANK_USER_AGENT", "TANK_TELEGRAM_ALERTS_CHAT", "TANK_TELEGRAM_OPS_CHAT"} {
		log, lines := recordingLogger()
		s, err := config.Load(config.Variables{strings.ToLower(name): "FAKE-environment-value"}, nil, log)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(fmt.Sprintf("%+v", s), "FAKE-environment-value") {
			t.Errorf("%s reached the settings", name)
		}
		want := "WARNING tank.settings Ignoring " + name + " from the environment: set sources.yaml contact_email and delivery.yaml chat IDs instead\n"
		if !strings.HasSuffix(lines.String(), want) || strings.Contains(lines.String(), "FAKE-environment-value") {
			t.Errorf("got %q", lines.String())
		}
	}
}

func TestRemovedSettingsAreIgnoredWithOneWarning(t *testing.T) {
	log, lines := recordingLogger()
	env := config.Variables{
		"tank_workers": "FAKE-not-a-number", "oma_api_key": "FAKE-key", "tank_openma_url": "FAKE-url",
		"tank_logs_dir": "", "tank_unknown": "FAKE-unknown",
	}
	s, err := config.Load(env, config.Variables{"tank_capture_only": "FAKE-true"}, log)
	if err != nil {
		t.Fatal(err)
	}
	got := lines.String()
	for _, want := range []string{
		"WARNING tank.settings Ignoring OMA_API_KEY, TANK_OPENMA_URL, TANK_WORKERS from the environment: tank does not use them any more\n",
		"WARNING tank.settings Ignoring TANK_CAPTURE_ONLY from the environment: tank does not use them any more\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in %q", want, got)
		}
	}
	if strings.Count(got, "\n") != 2 || strings.Contains(got+fmt.Sprintf("%+v", s), "FAKE") {
		t.Errorf("got %q", got)
	}
}

func TestInvalidValuesAreNamedWithoutTheirText(t *testing.T) {
	_, err := config.Load(nil, config.Variables{
		"tank_codex_gateway_port":   "FAKE-a",
		"tank_replay":               "FAKE-b",
		"tank_ops_progress_delay_s": "61",
		"tank_sandbox_cpus":         "0",
	}, nil)
	const want = "Invalid settings: TANK_CODEX_GATEWAY_PORT must be an integer; TANK_REPLAY must be a boolean; " +
		"TANK_SANDBOX_CPUS must be a positive number; TANK_OPS_PROGRESS_DELAY_S must be a number from 0 to 60"
	if err == nil || err.Error() != want || fault.KindOf(err) != string(fault.ValueError) {
		t.Fatalf("got %v", err)
	}
}

func TestSandboxSettings(t *testing.T) {
	s := load(t, nil)
	if s.Sandbox.CPUs != 2 || s.Sandbox.MemoryMiB != 2048 || s.Sandbox.DatabaseURL != "" {
		t.Fatalf("got %+v", s.Sandbox)
	}
	const options = "?options=-c%20search_path%3Dtank%2Cpublic"
	env := map[string]string{
		"TANK_AGENT_DB_PASSWORD": "a b", "TANK_REPLAY_AGENT_DB_PASSWORD": "r/p", "TANK_DB_PASSWORD": "owner",
		"TANK_SANDBOX_CPUS": "1.5", "TANK_SANDBOX_MEMORY_MIB": "512", "TANK_SANDBOX_POSTGRES_IP": "172.30.61.2",
	}
	s = load(t, env)
	if got, want := s.Sandbox.DatabaseURL.Reveal(), "postgresql://tank_agent:a%20b@postgres:5432/tank"+options; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if s.Sandbox.CPUs != 1.5 || s.Sandbox.MemoryMiB != 512 {
		t.Errorf("got %+v", s.Sandbox)
	}
	s.Replay = true
	if got, want := s.AgentDatabaseURL().Reveal(), "postgresql://tank_replay_agent:r%2Fp@172.30.61.2:5432/tank_replay"+options; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestShutdownGraceDoesNotOverflow(t *testing.T) {
	if got := load(t, map[string]string{"TANK_SHUTDOWN_GRACE_S": "99999999999"}).ShutdownGrace; got < math.MaxInt64-2*time.Second {
		t.Fatalf("got %v", got)
	}
}

func TestEnvironmentAndDotEnvSources(t *testing.T) {
	t.Setenv("Tank_Config_Test", "from-environment")
	if value, ok := config.Environ().Lookup("TANK_CONFIG_TEST"); !ok || value != "from-environment" {
		t.Fatalf("got %q, %v", value, ok)
	}
	path := filepath.Join(t.TempDir(), ".env")
	missing, err := config.DotEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := missing.Lookup("A"); ok {
		t.Fatal("a missing file has a value")
	}
	if err := os.WriteFile(path, []byte("A=${Tank_Config_Test}-x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := config.DotEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := source.Lookup("a"); value != "from-environment-x" {
		t.Fatalf("got %q", value)
	}
	if err := os.WriteFile(path, []byte("A=\xff\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.DotEnv(path); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v", err)
	}
}
