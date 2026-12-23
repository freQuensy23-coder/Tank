package config

import (
	"net/url"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const DefaultUserAgent = "TankV0/1.0 (operator contact not configured)"

const agentSearchPath = "reg,ingest,evt,mkt,ana,out,ops,scout,qa,public"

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

func (s Settings) Secrets() []string {
	var out []string
	add := func(value string) {
		if value != "" {
			out = append(out, value)
		}
	}
	for _, secret := range []Secret{
		s.FoundryAPIKey, s.TelegramToken, s.EtherscanAPIKey, s.GatewayKey, s.ApifyAPIToken,
		s.FirecrawlAPIKey, s.OpenRouterAPIKey, s.TankDBPassword, s.AgentDBPassword, s.ReplayAgentDBPassword,
	} {
		add(secret.Reveal())
	}
	for _, address := range []string{s.DatabaseURL.Reveal(), s.ClickHouseURL, s.Sandbox.DatabaseURL.Reveal()} {
		password := redact.URLPassword(address)
		add(password)
		add(redact.Unquote(password))
	}
	return out
}

func roleURL(role, password, host, database string) Secret {
	return Secret("postgresql://" + role + ":" + redact.Quote(password) + "@" + host + ":5432/" + database)
}

func (s Settings) AgentDatabaseURL() Secret {
	role, password, host, database := "tank_agent", s.AgentDBPassword, "postgres", "tank"
	if s.Replay {
		role, password, database = "tank_replay_agent", s.ReplayAgentDBPassword, "tank_replay"
		if s.Sandbox.PostgresIP != "" {
			host = s.Sandbox.PostgresIP
		}
	}
	if password == "" {
		return ""
	}
	options := "?options=-c%20search_path%3D" + url.QueryEscape(agentSearchPath)
	return roleURL(role, password.Reveal(), host, database) + Secret(options)
}
