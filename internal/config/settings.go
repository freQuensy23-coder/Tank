package config

import (
	"cmp"
	"net/url"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const DefaultUserAgent = "TankV0/1.0 (operator contact not configured)"

const agentSearchPath = "tank,public"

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
	CodexUpstreamURL      string
	CodexUpstreamKey      Secret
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
	XListID               string
	XListQueryID          string
	XAuthToken            Secret
	XCSRFToken            Secret
	FirecrawlAPIKey       Secret
	UserAgent             string
	BuildSHA              string
	Replay                bool
	RetentionHourUTC      int
	ShutdownGrace         time.Duration
	Sandbox               SandboxSettings
}

type SandboxSettings struct {
	DockerHost  string
	Image       string
	Network     string
	Volume      string
	PostgresIP  string
	Host        string
	Database    string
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
		s.FoundryAPIKey, s.TelegramToken, s.EtherscanAPIKey, s.GatewayKey, s.CodexUpstreamKey, s.ApifyAPIToken,
		s.XAuthToken, s.XCSRFToken, s.FirecrawlAPIKey, s.OpenRouterAPIKey, s.TankDBPassword, s.AgentDBPassword, s.ReplayAgentDBPassword,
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
		host = cmp.Or(s.Sandbox.PostgresIP, host)
	}
	host, database = cmp.Or(s.Sandbox.Host, host), cmp.Or(s.Sandbox.Database, database)
	if password == "" {
		return ""
	}
	options := "?options=-c%20search_path%3D" + url.QueryEscape(agentSearchPath)
	return roleURL(role, password.Reveal(), host, database) + Secret(options)
}
