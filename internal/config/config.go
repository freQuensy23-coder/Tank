package config

import (
	"log/slog"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Secret string

func (Secret) String() string
func (Secret) GoString() string
func (Secret) LogValue() slog.Value
func (Secret) MarshalJSON() ([]byte, error)
func (s Secret) Reveal() string

type Settings struct {
	DataDir               string
	ConfigDir             string
	DatabaseURL           Secret
	ClickHouseURL         string
	TankDBPassword        Secret
	AgentDBPassword       Secret
	ReplayAgentDBPassword Secret
	GatewayHost           string
	GatewayPort           int
	GatewayKey            Secret
	CodexAuthPath         string
	FoundryEndpoint       string
	FoundryDeployment     string
	FoundryAPIKey         Secret
	TelegramToken         Secret
	TelegramAlertsChat    string
	TelegramOpsChat       string
	TokenContextEnabled   bool
	OpsProgressEnabled    bool
	OpsProgressDelay      time.Duration
	EtherscanAPIKey       Secret
	OpenRouterAPIKey      Secret
	ApifyAPIToken         Secret
	FirecrawlAPIKey       Secret
	UserAgent             string
	BuildSHA              string
	Workers               int
	Replay                bool
	RetentionHourUTC      int
	ShutdownGrace         time.Duration
	ReplayPrivateMaskPath string
	Sandbox               SandboxSettings
}

type SandboxSettings struct {
	DockerHost  string
	Image       string
	Network     string
	Volume      string
	PostgresIP  string
	CPUs        float64
	MemoryMiB   int
	PidsLimit   int
	ShmSizeMiB  int
	DatabaseURL Secret
}

type Source interface {
	Lookup(name string) (value string, ok bool)
}

func Environ() Source
func DotEnv(path string) (Source, error)
func Load(env, dotenv Source, log *slog.Logger) (Settings, error)
func (s Settings) Secrets() []string

type AgentSettings struct {
	ModelID           string
	ReasoningEffort   string
	PromptVersion     string
	MaxRunning        int
	CompactionTokens  int
	ScoutPrompt       string
	SandboxImageLabel string
	Raw               record.Record
}

type Generation struct{ captured map[string][]byte }

func Resolve(s Settings) (*Generation, error)
func NewTestGeneration(s Settings, files map[string][]byte, configVersion, codeVersion string) (*Generation, error)
func (g *Generation) Settings() Settings
func (g *Generation) ConfigVersion() string
func (g *Generation) CodeVersion() string
func (g *Generation) Has(rel string) bool
func (g *Generation) Bytes(rel string) ([]byte, error)
func (g *Generation) Files(prefix string) []string
func (g *Generation) YAML(name string) (record.Record, error)
func (g *Generation) YAMLOrdered(name string) (any, error)
func (g *Generation) JSON(rel string) (any, error)
func (g *Generation) Thresholds() record.Record
func (g *Generation) Threshold(name string) (any, error)
func (g *Generation) ThresholdFloat(name string, fallback float64) float64
func (g *Generation) ThresholdInt(name string, fallback int) int
func (g *Generation) Agent() (AgentSettings, error)
func (g *Generation) Provenance() record.Record
