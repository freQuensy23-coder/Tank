package config_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/buildinfo"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/configtree"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func deployment(t *testing.T, files map[string]string) config.Settings {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		write(t, filepath.Join(root, "config", name), text)
	}
	return config.Settings{ConfigDir: root + "/config", DataDir: root + "/data", CodexAuthPath: root + "/auth.json"}
}

func resolve(t *testing.T, s config.Settings) *config.Generation {
	t.Helper()
	g, err := config.Resolve(s)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func generation(t *testing.T, files map[string]string) *config.Generation {
	t.Helper()
	content := map[string][]byte{}
	for name, text := range files {
		content[name] = []byte(text)
	}
	g, err := config.NewTestGeneration(config.Settings{}, content, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func expect(t *testing.T, err error, kind fault.Kind, text string) {
	t.Helper()
	if err == nil || err.Error() != text || fault.KindOf(err) != string(kind) {
		t.Errorf("got %v (%s), want %s (%s)", err, fault.KindOf(err), text, kind)
	}
}

func TestPort_test_runtime_generation_freezes_config(t *testing.T) {
	s := deployment(t, map[string]string{"thresholds.yaml": "filter_cutoff: 0.71\n", "schema.json": `{"enum":["OLD"]}`})
	old := resolve(t, s)
	write(t, s.ConfigDir+"/thresholds.yaml", "filter_cutoff: 0.81\n")
	write(t, s.ConfigDir+"/schema.json", `{"enum":["NEW"]}`)
	write(t, s.ConfigDir+"/new.json", "{}")
	next := resolve(t, s)
	if old.ThresholdFloat("filter_cutoff", 0) != 0.71 || next.ThresholdFloat("filter_cutoff", 0) != 0.81 {
		t.Error("a generation does not hold its own thresholds")
	}
	schema, err := old.JSON("schema.json")
	if err != nil || !reflect.DeepEqual(schema, record.Record{"enum": []any{"OLD"}}) {
		t.Errorf("got %v, %v", schema, err)
	}
	if old.Has("new.json") || !next.Has("new.json") {
		t.Error("the file lists are wrong")
	}
	if old.ConfigVersion() == next.ConfigVersion() || old.CodeVersion() != next.CodeVersion() {
		t.Error("the versions are wrong")
	}
	old.Thresholds()["filter_cutoff"] = 1.0
	if old.ThresholdFloat("filter_cutoff", 0) != 0.71 {
		t.Error("a caller changed the generation")
	}
	_, err = old.Bytes("../outside")
	expect(t, err, fault.ValueError, "Configuration path must be relative to config_dir")
}

func TestPort_test_invalid_candidate_cannot_replace_valid_snapshot(t *testing.T) {
	s := deployment(t, map[string]string{"thresholds.yaml": "filter_cutoff: 0.71\n"})
	old := resolve(t, s)
	write(t, s.ConfigDir+"/thresholds.yaml", "filter_cutoff: [\n")
	if _, err := config.Resolve(s); fault.KindOf(err) != string(fault.YAMLError) {
		t.Fatalf("got %v", err)
	}
	write(t, s.ConfigDir+"/thresholds.yaml", "filter_cutoff: 0.71\n")
	write(t, s.ConfigDir+"/broken.json", "{")
	if _, err := config.Resolve(s); err == nil {
		t.Fatal("broken JSON was accepted")
	}
	if old.ThresholdFloat("filter_cutoff", 0) != 0.71 {
		t.Error("the old generation changed")
	}
}

func TestPort_test_config_snapshots_refuse_auth_files_inside_config(t *testing.T) {
	const refusal = "Credentials and runtime data must be outside the versioned configuration directory"
	s := deployment(t, map[string]string{"thresholds.yaml": "filter_cutoff: 0.71\n"})
	outside := s.CodexAuthPath
	s.CodexAuthPath = s.ConfigDir + "/synthetic-auth.json"
	_, err := config.Resolve(s)
	expect(t, err, fault.ValueError, refusal)
	if _, err := os.Stat(s.DataDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the data directory was created: %v", err)
	}
	link := filepath.Dir(s.ConfigDir) + "/link"
	if err := os.Symlink("config/data", link); err != nil {
		t.Fatal(err)
	}
	s.CodexAuthPath, s.DataDir = outside, link
	_, err = config.Resolve(s)
	expect(t, err, fault.ValueError, refusal)
	s.DataDir = s.ConfigDir + "-data"
	resolve(t, s)
}

func TestConfigDirectoryMayBeASymlink(t *testing.T) {
	s := deployment(t, map[string]string{"a.yaml": "x: 1\n"})
	link := s.ConfigDir + "-link"
	if err := os.Symlink(s.ConfigDir, link); err != nil {
		t.Fatal(err)
	}
	want := resolve(t, s).ConfigVersion()
	s.ConfigDir = link
	if got := resolve(t, s).ConfigVersion(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveRefusesUnsafeTrees(t *testing.T) {
	s := deployment(t, map[string]string{"a.yaml": "x: 1\n"})
	link := s.ConfigDir + "/b.yaml"
	if err := os.Symlink("a.yaml", link); err != nil {
		t.Fatal(err)
	}
	_, err := config.Resolve(s)
	expect(t, err, fault.ValueError, "Versioned input must not be a symlink: "+link)
	s.ConfigDir += "-missing"
	_, err = config.Resolve(s)
	expect(t, err, fault.ValueError, "No versioned inputs in "+s.ConfigDir)
}

func TestResolveRefusesAnEditDuringCapture(t *testing.T) {
	s := deployment(t, map[string]string{"a.yaml": "x: 1\n"})
	calls := 0
	_, err := config.ResolveWith(s, func(string) (map[string][]byte, error) {
		calls++
		return map[string][]byte{"a.yaml": []byte(strings.Repeat("#", calls))}, nil
	})
	expect(t, err, fault.ValueError, "Configuration changed during capture; retry after completing the edit")
}

func TestResolveWritesNothing(t *testing.T) {
	s := deployment(t, map[string]string{"a.yaml": "x: 1\n"})
	s.BuildSHA = strings.Repeat("a", 40)
	resolve(t, s)
	write(t, s.ConfigDir+"/a.yaml", "x: 2\n")
	resolve(t, s)
	if _, err := os.Stat(s.DataDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the data directory was created: %v", err)
	}
}

func TestPort_test_deployment_values_come_from_frozen_config_with_explicit_override(t *testing.T) {
	s := deployment(t, map[string]string{
		"delivery.yaml": "alerts_chat_id: '-1000000000001'\nops_chat_id: '-1000000000002'\n",
		"sources.yaml":  "contact_email: test@example.invalid\n",
	})
	s.TelegramAlertsChat = "explicit-test-chat"
	frozen := resolve(t, s)
	write(t, s.ConfigDir+"/delivery.yaml", "alerts_chat_id: other\nops_chat_id: other\n")
	got := frozen.Settings()
	if got.TelegramAlertsChat != "explicit-test-chat" || got.TelegramOpsChat != "-1000000000002" || got.UserAgent != "TankV0/1.0 (test@example.invalid)" {
		t.Fatalf("got %+v", got)
	}
	s.UserAgent = "explicit"
	if got := resolve(t, s).Settings().UserAgent; got != "explicit" {
		t.Fatalf("got %q", got)
	}
}

func TestPort_test_frozen_config_is_parsed_once_and_callers_get_copies(t *testing.T) {
	g := generation(t, map[string]string{"registry.yaml": "tokens:\n- token_id: T\n", "a.md": "text"})
	want := record.Record{"tokens": []any{record.Record{"token_id": "T"}}}
	first, err := g.YAML("registry")
	if err != nil {
		t.Fatal(err)
	}
	first["tokens"].([]any)[0].(record.Record)["token_id"] = "MUTATED"
	ordered, err := g.YAMLOrdered("registry")
	if err != nil {
		t.Fatal(err)
	}
	ordered.(record.Object)[0].Value.([]any)[0].(record.Object)[0].Value = "MUTATED"
	if second, err := g.YAML("registry.yaml"); err != nil || !reflect.DeepEqual(second, want) {
		t.Errorf("got %v, %v", second, err)
	}
	content, err := g.Bytes("./a.md")
	if err != nil {
		t.Fatal(err)
	}
	content[0] = 'X'
	if again, err := g.Bytes("a.md"); err != nil || string(again) != "text" {
		t.Errorf("got %q, %v", again, err)
	}
}

func TestGenerationErrors(t *testing.T) {
	g := generation(t, map[string]string{"thresholds.yaml": "present: null\nratio: 0.5\ncount: 7\nwhole: 3.0\n"})
	_, err := g.YAML("registry")
	expect(t, err, fault.FileNotFoundError, "Configuration snapshot has no registry.yaml")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Error("a missing file is not fs.ErrNotExist")
	}
	_, err = g.Threshold("absent")
	expect(t, err, fault.ValueError, "Missing threshold: absent")
	if value, err := g.Threshold("present"); value != nil || err != nil {
		t.Errorf("got %v, %v", value, err)
	}
	if value, err := g.Threshold("count"); value != json.Number("7") || err != nil {
		t.Errorf("got %v, %v", value, err)
	}
	if g.ThresholdFloat("ratio", 9) != 0.5 || g.ThresholdFloat("count", 9) != 7 || g.ThresholdFloat("absent", 9) != 9 || g.ThresholdFloat("present", 9) != 9 {
		t.Error("ThresholdFloat is wrong")
	}
	if g.ThresholdInt("count", 9) != 7 || g.ThresholdInt("whole", 9) != 3 || g.ThresholdInt("absent", 9) != 9 {
		t.Error("ThresholdInt is wrong")
	}
	for _, name := range []string{"/etc/passwd", "a/../b", ".."} {
		if _, err := g.Bytes(name); err == nil || g.Has(name) {
			t.Errorf("%q was accepted", name)
		}
	}
}

func TestGenerationFilesAndVersions(t *testing.T) {
	g := generation(t, map[string]string{"skills/b/SKILL.md": "", "skills/a/SKILL.md": "", "x.md": ""})
	if got := g.Files("skills/"); !reflect.DeepEqual(got, []string{"skills/a/SKILL.md", "skills/b/SKILL.md"}) {
		t.Errorf("got %v", got)
	}
	want := record.Record{"config_version": g.ConfigVersion(), "code_version": buildinfo.CodeVersion()}
	if got := g.Provenance(); !reflect.DeepEqual(got, want) || !strings.HasPrefix(g.ConfigVersion(), "dev.") {
		t.Errorf("got %v", got)
	}
}

func TestAgentSettings(t *testing.T) {
	g := generation(t, map[string]string{"agent.yaml": "model_id: old\nmax_running_sessions: 1\nprompt_version: p\nreasoning_effort: high\n"})
	agent, err := g.Agent()
	if err != nil {
		t.Fatal(err)
	}
	if agent.ModelID != "old" || agent.MaxRunning != 1 || agent.PromptVersion != "p" || agent.ReasoningEffort != "high" || agent.ResearchEffort != "high" || agent.CompactionTokens != 219136 {
		t.Errorf("got %+v", agent)
	}
	g = generation(t, map[string]string{"agent.yaml": "model_id: new\nresearch_reasoning_effort: high\ncontext_window: 100000\nmax_output_tokens: 1000\n"})
	agent, err = g.Agent()
	if err != nil {
		t.Fatal(err)
	}
	if agent.ModelID != "new" || agent.MaxRunning != 2 || agent.ReasoningEffort != "medium" || agent.ResearchEffort != "high" || agent.CompactionTokens != 94904 {
		t.Errorf("got %+v", agent)
	}
	_, err = generation(t, map[string]string{"agent.yaml": "a: 1\n"}).Agent()
	expect(t, err, fault.KeyError, "'model_id'")
	for _, value := range []string{"0", "-1", "true", "1.0", "'2'", "null"} {
		_, err = generation(t, map[string]string{"agent.yaml": "model_id: m\nmax_running_sessions: " + value + "\n"}).Agent()
		expect(t, err, fault.ConfigurationError, "agent.yaml max_running_sessions must be a positive integer")
	}

	g = generation(t, map[string]string{"agent.yaml": "model_id: mistral-5-flash\nprotocol: chat_completions\nbase_url: http://127.0.0.1:19005/v1/\nsession_header: X-Session-ID\nreasoning_effort: max\nheaders:\n  User-Agent: tank-test\n"})
	agent, err = g.Agent()
	if err != nil {
		t.Fatal(err)
	}
	if agent.Protocol != config.ProtocolChatCompletions || agent.BaseURL != "http://127.0.0.1:19005/v1" || agent.SessionHeader != "X-Session-ID" || agent.ReasoningEffort != "max" || agent.ResearchEffort != "max" || agent.MaxOutputTokens != 0 || agent.Headers["User-Agent"] != "tank-test" || agent.UsesCodexGateway() {
		t.Errorf("got %+v", agent)
	}
	g = generation(t, map[string]string{"agent.yaml": "model_id: m\nmax_output_tokens: 65536\n"})
	agent, err = g.Agent()
	if err != nil || agent.MaxOutputTokens != 65536 {
		t.Errorf("got %+v, %v", agent, err)
	}
	_, err = generation(t, map[string]string{"agent.yaml": "model_id: m\nmax_output_tokens: 0\n"}).Agent()
	expect(t, err, fault.ConfigurationError, "agent.yaml max_output_tokens must be a positive integer")
	_, err = generation(t, map[string]string{"agent.yaml": "model_id: m\nprotocol: grpc\n"}).Agent()
	expect(t, err, fault.ConfigurationError, "agent.yaml protocol must be responses, chat_completions, or anthropic")
	_, err = generation(t, map[string]string{"agent.yaml": "model_id: m\nprotocol: chat_completions\n"}).Agent()
	expect(t, err, fault.ConfigurationError, "agent.yaml base_url is required when protocol is chat_completions")
	_, err = generation(t, map[string]string{"agent.yaml": "model_id: m\nprotocol: anthropic\n"}).Agent()
	expect(t, err, fault.ConfigurationError, "agent.yaml base_url is required when protocol is anthropic")
	g = generation(t, map[string]string{"agent.yaml": "model_id: claude-sonnet-5-6\nprotocol: anthropic\nbase_url: https://api.anthropic.com\ncache_control: ephemeral\n"})
	agent, err = g.Agent()
	if err != nil || agent.Protocol != config.ProtocolAnthropic || agent.CacheControl != "ephemeral" || agent.UsesCodexGateway() {
		t.Errorf("got %+v, %v", agent, err)
	}
}

func TestRepositoryConfigurationResolves(t *testing.T) {
	s := deployment(t, nil)
	s.ConfigDir = "../../config"
	g := resolve(t, s)
	want, err := configtree.ConfigVersion("../../config", "")
	if err != nil || g.ConfigVersion() != want {
		t.Errorf("got %q, want %q (%v)", g.ConfigVersion(), want, err)
	}
	agent, err := g.Agent()
	if err != nil || agent.ModelID != "gpt-6.1-sol" || agent.MaxRunning != 4 || agent.ReasoningEffort != "medium" || agent.ResearchEffort != "high" {
		t.Errorf("got %+v, %v", agent, err)
	}
	if got := g.Settings(); got.TelegramAlertsChat == "" || got.TelegramOpsChat == "" || got.UserAgent == config.DefaultUserAgent {
		t.Error("the configured values are missing")
	}
}
