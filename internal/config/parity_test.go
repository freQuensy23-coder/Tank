package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

var asPython = record.Style{}

func optional(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func loadedSettings(c golden.Case) (any, error) {
	var variables map[string]string
	var text *string
	if err := json.Unmarshal(c.Args, &[]any{&variables, &text}); err != nil {
		return nil, err
	}
	environment := map[string]string{"HOME": "/home/tester"}
	env := config.Variables{}
	for name, value := range variables {
		environment[name] = value
	}
	for name, value := range environment {
		env[strings.ToLower(name)] = value
	}
	dotenv := config.Variables{}
	if text != nil {
		dotenv = config.ParseDotEnv(*text, environment)
	}
	log, lines := recordingLogger()
	s, err := config.Load(env, dotenv, log)
	if err != nil {
		return record.Record{"invalid": true}, nil
	}
	warnings := []any{}
	for line := range strings.Lines(lines.String()) {
		_, message, _ := strings.Cut(strings.TrimSpace(line), " WARNING tank.settings ")
		warnings = append(warnings, message)
	}
	return record.Record{
		"data_dir":              s.DataDir,
		"config_dir":            s.ConfigDir,
		"database_url":          s.DatabaseURL.Reveal(),
		"clickhouse_url":        optional(s.ClickHouseURL),
		"tank_db_password":      optional(s.TankDBPassword.Reveal()),
		"codex_gateway_host":    s.GatewayHost,
		"codex_gateway_port":    s.GatewayPort,
		"codex_gateway_key":     optional(s.GatewayKey.Reveal()),
		"codex_auth_path":       s.CodexAuthPath,
		"foundry_endpoint":      s.FoundryEndpoint,
		"foundry_deployment":    s.FoundryDeployment,
		"foundry_api_key":       optional(s.FoundryAPIKey.Reveal()),
		"telegram_token":        optional(s.TelegramToken.Reveal()),
		"telegram_alerts_chat":  optional(s.TelegramAlertsChat),
		"telegram_ops_chat":     optional(s.TelegramOpsChat),
		"token_context_enabled": s.TokenContextEnabled,
		"ops_progress_enabled":  s.OpsProgressEnabled,
		"ops_progress_delay_s":  s.OpsProgressDelay.Seconds(),
		"etherscan_api_key":     optional(s.EtherscanAPIKey.Reveal()),
		"user_agent":            s.UserAgent,
		"apify_api_token":       optional(s.ApifyAPIToken.Reveal()),
		"build_sha":             optional(s.BuildSHA),
		"replay":                s.Replay,
		"retention_hour_utc":    s.RetentionHourUTC,
		"shutdown_grace_s":      int(s.ShutdownGrace.Seconds()),
		"warnings":              warnings,
	}, nil
}

func emptyAsNull(out json.RawMessage) json.RawMessage {
	text := string(out)
	for _, name := range []string{"clickhouse_url", "tank_db_password", "telegram_token", "build_sha"} {
		for _, separator := range []string{`": "`, `":"`} {
			text = strings.ReplaceAll(text, `"`+name+separator+`"`, `"`+name+`": null`)
		}
	}
	return json.RawMessage(text)
}

func TestParity_Settings(t *testing.T) {
	for _, c := range golden.Load(t, "testdata/golden/settings.jsonl.gz") {
		t.Run(c.Name, func(t *testing.T) {
			got, err := loadedSettings(c)
			if err != nil {
				t.Fatal(err)
			}
			if diff := golden.Diff(emptyAsNull(c.Out), got, golden.CompareOptions{}); diff != "" {
				t.Error(diff)
			}
		})
	}
}

func resolved(c golden.Case, directory string) (any, error) {
	var files map[string]string
	var commit string
	if err := json.Unmarshal(c.Args, &[]any{&files, &commit}); err != nil {
		return nil, err
	}
	for name, content := range files {
		path := filepath.Join(directory, "config", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return nil, err
		}
	}
	s := config.Settings{ConfigDir: directory + "/config", DataDir: directory + "/data", BuildSHA: commit, CodexAuthPath: directory + "/auth.json"}
	g, err := config.Resolve(s)
	if err != nil {
		return record.Record{"error": strings.ReplaceAll(err.Error(), directory, "")}, nil
	}
	configured := record.Record{}
	for name, value := range map[string]string{"telegram_alerts_chat": g.Settings().TelegramAlertsChat, "telegram_ops_chat": g.Settings().TelegramOpsChat} {
		if value != "" {
			configured[name] = value
		}
	}
	if agent := g.Settings().UserAgent; agent != config.DefaultUserAgent {
		configured["user_agent"] = agent
	}
	var wanted struct{ Parsed string }
	if err := json.Unmarshal(c.Out, &wanted); err != nil {
		return nil, err
	}
	names, err := record.DecodeOrdered([]byte(wanted.Parsed))
	if err != nil {
		return nil, err
	}
	parsed := record.Object{}
	for name := range names.(record.Object).Items() {
		value, err := g.YAMLOrdered(name)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, record.Field{Key: name, Value: value})
	}
	text, err := record.Dumps(parsed, asPython)
	if err != nil {
		return nil, err
	}
	return record.Record{
		"config_version": g.ConfigVersion(),
		"configured":     configured,
		"parsed":         string(text),
	}, nil
}

func TestParity_resolve_versions(t *testing.T) {
	golden.Run(t, "testdata/golden/resolve.jsonl.gz", map[string]func(golden.Case) (any, error){
		"resolve": func(c golden.Case) (any, error) { return resolved(c, t.TempDir()) },
		"ordered_digest": func(c golden.Case) (any, error) {
			var text string
			if err := json.Unmarshal(c.Args, &[]any{&text}); err != nil {
				return nil, err
			}
			g, err := config.NewTestGeneration(config.Settings{}, map[string][]byte{"x.yaml": []byte(text)}, "", "")
			if err != nil {
				return nil, err
			}
			value, err := g.YAMLOrdered("x")
			if err != nil {
				return nil, err
			}
			dumped, err := record.Dumps(value, asPython)
			return record.SHA256Bytes(dumped), err
		},
	}, golden.CompareOptions{})
}

func validated(g *config.Generation, err error) (any, error) {
	if err == nil {
		err = config.ValidateRegistry(g)
	}
	if err != nil {
		return nil, err
	}
	return "valid", nil
}

func TestParity_validate_registry(t *testing.T) {
	golden.Run(t, "testdata/golden/registry.jsonl.gz", map[string]func(golden.Case) (any, error){
		"registry": func(c golden.Case) (any, error) {
			var documents map[string]string
			if err := json.Unmarshal(c.Args, &[]any{&documents}); err != nil {
				return nil, err
			}
			return validated(registryGeneration(documents))
		},
		"live_registry": func(golden.Case) (any, error) {
			return validated(config.Resolve(config.Settings{
				ConfigDir: "../../config", DataDir: t.TempDir(), CodexAuthPath: t.TempDir() + "/auth.json",
			}))
		},
	}, golden.CompareOptions{})
}

func registryGeneration(documents map[string]string) (*config.Generation, error) {
	files := map[string][]byte{}
	for _, name := range []string{"sources", "registry", "dependency_map", "semantics", "exchange_addresses"} {
		files[name+".yaml"] = []byte("{}")
		if text, ok := documents[name]; ok {
			files[name+".yaml"] = []byte(text)
		}
	}
	return config.NewTestGeneration(config.Settings{}, files, "", "")
}

func TestMaskIsTheRedactionMarker(t *testing.T) {
	if got := config.Secret("x").String(); got != redact.Mask {
		t.Fatalf("got %q", got)
	}
}
