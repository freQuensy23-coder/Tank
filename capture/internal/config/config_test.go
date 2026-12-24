package config

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/pyjson"
	"github.com/freQuensy23-coder/Tank/internal/testutil"
)

func repoConfig() string { return filepath.Join(testutil.Root(), "config") }

type vectors struct {
	Files  map[string]string `json:"files"`
	Loaded map[string]string `json:"loaded"`
	YAML11 struct {
		Text   string `json:"text"`
		Loaded string `json:"loaded"`
	} `json:"yaml11"`
	Registry string `json:"registry"`
	Tree     struct {
		Files    map[string]string `json:"files"`
		Captured []string          `json:"captured"`
		Version  string            `json:"version"`
	} `json:"tree"`
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "vectors.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = f.Close()
	}()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.NewDecoder(gz).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSafeLoadMatchesPyYAML(t *testing.T) {
	v := loadVectors(t)
	if len(v.Files) == 0 || len(v.Files) != len(v.Loaded) {
		t.Fatalf("%d files, %d results", len(v.Files), len(v.Loaded))
	}
	for name, text := range v.Files {
		value, err := SafeLoad([]byte(text))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if pyjson.Canonical(value) != v.Loaded[name] {
			t.Errorf("%s differs from yaml.safe_load", name)
		}
	}
}

func TestRepositoryConfigurationParses(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(repoConfig(), "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no configuration files: %v", err)
	}
	for _, file := range files {
		if _, err := ReadYAML(repoConfig(), filepath.Base(file)); err != nil {
			t.Error(err)
		}
	}
}

func TestYAML11Resolution(t *testing.T) {
	vector := loadVectors(t).YAML11
	value, err := SafeLoad([]byte(vector.Text))
	if err != nil {
		t.Fatal(err)
	}
	if got := pyjson.Canonical(withoutInf(value)); got != strings.ReplaceAll(vector.Loaded, "-Infinity", `"-inf"`) {
		t.Errorf("got  %s\nwant %s", got, vector.Loaded)
	}
}

func withoutInf(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, item := range x {
			out[k] = withoutInf(item)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = withoutInf(item)
		}
		return out
	case float64:
		if x < -1e308 {
			return "-inf"
		}
	}
	return v
}

func TestLoadMatchesMarketService(t *testing.T) {
	v := loadVectors(t)
	dir := t.TempDir()
	for name, text := range v.Files {
		write(t, dir, name, text)
	}
	c, err := Load(Settings{ConfigDir: dir, UserAgent: DefaultUserAgent})
	if err != nil {
		t.Fatal(err)
	}
	got := pyjson.Canonical(map[string]any{
		"ids": toAny(c.Order), "tokens": toAny(c.TokenOrder), "metrics": len(c.Semantics),
		"baskets": len(c.SectorBaskets), "contact": strings.TrimSuffix(strings.TrimPrefix(c.UserAgent, "TankV0/1.0 ("), ")"),
	})
	if got != v.Registry {
		t.Errorf("Load differs from MarketService:\n got %s\nwant %s", got, v.Registry)
	}
}

func TestLoadRepositoryConfiguration(t *testing.T) {
	c, err := Load(Settings{ConfigDir: repoConfig(), UserAgent: DefaultUserAgent})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Instruments) != len(c.Order) || len(c.Registry) != len(c.Order) {
		t.Fatal("instrument maps and order disagree")
	}
	btc := c.Instruments["binance:spot:BTCUSDT"]
	if btc == nil || btc.Key() != "binance.spot" || btc.Symbol != "BTCUSDT" || btc.Quote() != "USDT" {
		t.Fatalf("binance spot BTC: %+v", btc)
	}
	if c.Threshold("base_kline_interval_s", -1) <= 0 || c.Threshold("no_such_threshold", 7) != 7 {
		t.Error("thresholds")
	}
	if len(c.APILimits) == 0 {
		t.Error("api limits")
	}
	if c.LockKey() != "tank:capture:writer" {
		t.Error("the service writes mkt under the single-writer lock")
	}
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func TestThresholdForms(t *testing.T) {
	c := &Config{Thresholds: map[string]any{"i": 60, "f": 0.5, "s": "12.5", "n": nil, "b": true}}
	for name, want := range map[string]float64{"i": 60, "f": 0.5, "s": 12.5, "n": 3, "b": 1, "missing": 3} {
		if got := c.Threshold(name, 3); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestInactiveInstrumentsAreSkipped(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "registry.yaml", `tokens: [{token_id: "a:A"}]
instruments:
- {instrument_id: one, token_id: "a:A", venue: binance, market_type: SPOT, venue_symbol: AUSDT}
- {instrument_id: two, token_id: "a:A", venue: okx, market_type: SPOT, venue_symbol: A-USDT, active: false}
- {instrument_id: three, token_id: "a:A", venue: okx, market_type: SPOT, venue_symbol: A-USDC, active: null}
- {instrument_id: four, token_id: "a:A", venue: okx, market_type: PERP_LINEAR, venue_symbol: A-USDT-SWAP, funding_interval_h: 8}
`)
	write(t, dir, "semantics.yaml", "metrics: []\n")
	c, err := Load(Settings{ConfigDir: dir, UserAgent: DefaultUserAgent})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Order, []string{"one", "four"}) {
		t.Fatalf("active instruments %v", c.Order)
	}
	if c.Instruments["four"].FundingIntervalH != 8 || c.UserAgent != DefaultUserAgent || len(c.Thresholds) != 0 {
		t.Fatalf("instrument values, user agent or thresholds: %+v %q", c.Instruments["four"], c.UserAgent)
	}
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsFromEnvironmentAndSecret(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "registry.yaml", "tokens: []\n")
	t.Setenv("TANK_CONFIG_DIR", dir)
	t.Setenv("TANK_DATABASE_URL", "")
	t.Setenv("TANK_CAPTURE_MODE", "")
	t.Setenv("TANK_CAPTURE_HEALTH_ADDR", "")
	t.Setenv("TANK_DB_PASSWORD", "")
	if _, err := LoadSettings(); err == nil {
		t.Fatal("no URL and no password must fail")
	}
	t.Setenv("TANK_DB_PASSWORD", "  \n")
	if _, err := LoadSettings(); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("an empty password must fail: %v", err)
	}
	t.Setenv("TANK_DB_PASSWORD", "p@ss:w/rd +%é~_.-\n")
	s, err := LoadSettings()
	if err != nil {
		t.Fatal(err)
	}

	if s.DatabaseURL != "postgresql://tank:p%40ss%3Aw%2Frd%20%2B%25%C3%A9~_.-@postgres:5432/tank" {
		t.Fatalf("secret URL %q", s.DatabaseURL)
	}
	if s.HealthAddr != ":8791" || s.ConfigDir != dir || !strings.HasPrefix(s.CodeVersion, "tank-capture/") {
		t.Fatalf("defaults %+v", s)
	}
	if !strings.HasPrefix(s.ConfigVersion, "dev.") {
		t.Fatalf("a build without its commit names the config by content: %q", s.ConfigVersion)
	}
	t.Setenv("TANK_DATABASE_URL", "postgresql://u@h/db")
	if s, err = LoadSettings(); err != nil || s.DatabaseURL != "postgresql://u@h/db" {
		t.Fatalf("environment wins: %+v %v", s, err)
	}
}
