package config

import (
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

var integer = regexp.MustCompile(`^([+-]?[0-9](?:_?[0-9])*)(?:\.0+)?$`)

type reader struct {
	sources  []Source
	problems []string
}

func (r *reader) lookup(names ...string) (name, value string, ok bool) {
	for _, source := range r.sources {
		for _, name := range names {
			if value, ok := source.Lookup(name); ok {
				return name, value, true
			}
		}
	}
	return "", "", false
}

func (r *reader) text(fallback string, names ...string) string {
	if _, value, ok := r.lookup(names...); ok {
		return value
	}
	return fallback
}

func (r *reader) secret(names ...string) Secret { return Secret(r.text("", names...)) }

func (r *reader) path(fallback, name string) string {
	if _, value, ok := r.lookup(name); ok {
		return cleanPath(value)
	}
	return fallback
}

func (r *reader) reject(name, rule string) {
	r.problems = append(r.problems, name+" must be "+rule)
}

func (r *reader) boolean(fallback bool, name string) bool {
	_, value, ok := r.lookup(name)
	if !ok {
		return fallback
	}
	switch strings.ToLower(value) {
	case "1", "true", "t", "yes", "y", "on":
		return true
	case "0", "false", "f", "no", "n", "off":
		return false
	}
	r.reject(name, "a boolean")
	return fallback
}

func (r *reader) integer(fallback int, name string) int {
	_, value, ok := r.lookup(name)
	if !ok {
		return fallback
	}
	if match := integer.FindStringSubmatch(strings.TrimFunc(value, unicode.IsSpace)); match != nil {
		if n, err := strconv.Atoi(strings.ReplaceAll(match[1], "_", "")); err == nil {
			return n
		}
	}
	r.reject(name, "an integer")
	return fallback
}

func (r *reader) number(fallback, low, high float64, rule, name string) float64 {
	_, value, ok := r.lookup(name)
	if !ok {
		return fallback
	}
	if n, ok := parseFloat(value); ok && low <= n && n <= high {
		return n
	}
	r.reject(name, rule)
	return fallback
}

func parseFloat(value string) (float64, bool) {
	value = strings.TrimFunc(value, unicode.IsSpace)
	if strings.HasPrefix(value, "_") || strings.HasSuffix(value, "_") || strings.Contains(value, "__") {
		return 0, false
	}
	value = strings.ReplaceAll(value, "_", "")
	if strings.Trim(value, "0123456789+-.eE") != "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(value, 64)
	return n, err == nil
}

func seconds(n int) time.Duration {
	const limit = math.MaxInt64 / int(time.Second)
	return time.Duration(min(max(n, -limit), limit)) * time.Second
}

var configOwned = []string{"TANK_TELEGRAM_ALERTS_CHAT", "TANK_TELEGRAM_OPS_CHAT", "TANK_USER_AGENT"}

func warnIgnored(source Source, names []string, advice string, log *slog.Logger) {
	var present []string
	for _, name := range names {
		if value, ok := source.Lookup(name); ok && value != "" {
			present = append(present, name)
		}
	}
	if len(present) == 0 || log == nil {
		return
	}
	log.Warn("Ignoring "+strings.Join(present, ", ")+" from the environment: "+advice, redact.LoggerKey, "tank.settings")
}

func Load(env, dotenv Source, log *slog.Logger) (Settings, error) {
	r := &reader{}
	for _, source := range []Source{env, dotenv} {
		if source != nil {
			r.sources = append(r.sources, source)
			warnIgnored(source, configOwned, "set sources.yaml contact_email and delivery.yaml chat IDs instead", log)
		}
	}
	s := Settings{
		DataDir:               r.path("data", "TANK_DATA_DIR"),
		ConfigDir:             r.path("config", "TANK_CONFIG_DIR"),
		DatabaseURL:           "postgresql:///tank",
		ClickHouseURL:         r.text("", "TANK_CLICKHOUSE_URL"),
		TankDBPassword:        r.secret("TANK_DB_PASSWORD"),
		AgentDBPassword:       r.secret("TANK_AGENT_DB_PASSWORD"),
		ReplayAgentDBPassword: r.secret("TANK_REPLAY_AGENT_DB_PASSWORD"),
		GatewayHost:           r.text("0.0.0.0", "TANK_CODEX_GATEWAY_HOST"),
		GatewayPort:           r.integer(8790, "TANK_CODEX_GATEWAY_PORT"),
		GatewayKey:            r.secret("TANK_CODEX_GATEWAY_KEY", "CODEX_GATEWAY_KEY", "codex_gateway_key"),
		CodexUpstreamURL:      r.text("", "TANK_CODEX_UPSTREAM_URL"),
		CodexUpstreamKey:      r.secret("TANK_CODEX_UPSTREAM_KEY"),
		FoundryEndpoint:       r.text("https://alexeym-4644-resource.services.ai.azure.com", "TANK_FOUNDRY_ENDPOINT"),
		FoundryDeployment:     r.text("decision-1", "TANK_FOUNDRY_DEPLOYMENT"),
		FoundryAPIKey:         r.secret("TANK_FOUNDRY_API_KEY", "FOUNDRY_API_KEY", "foundry_api_key"),
		TelegramToken:         r.secret("TANK_TELEGRAM_TOKEN", "TELEGRAM_BOT_TOKEN", "telegram_token"),
		TokenContextEnabled:   r.boolean(true, "TANK_TOKEN_CONTEXT_ENABLED"),
		OpsProgressEnabled:    r.boolean(true, "TANK_OPS_PROGRESS_ENABLED"),
		EtherscanAPIKey:       r.secret("TANK_ETHERSCAN_API_KEY", "ETHERSCAN_API_KEY", "etherscan_api_key"),
		OpenRouterAPIKey:      r.secret("OPENROUTER_API_KEY"),
		ApifyAPIToken:         r.secret("TANK_APIFY_API_TOKEN", "APIFY_API_TOKEN", "apify_api_token"),
		XListID:               strings.TrimSpace(r.text("", "TANK_X_LIST_ID", "X_LIST_ID", "x_list_id")),
		XListQueryID:          strings.TrimSpace(r.text("", "TANK_X_LIST_QUERY_ID", "X_LIST_QUERY_ID", "x_list_query_id")),
		XAuthToken:            r.secret("TANK_X_AUTH_TOKEN", "X_AUTH_TOKEN", "x_auth_token"),
		XCSRFToken:            r.secret("TANK_X_CT0", "X_CT0", "x_ct0"),
		FirecrawlAPIKey:       r.secret("TANK_FIRECRAWL_API_KEY", "FIRECRAWL_API_KEY", "firecrawl_api_key"),
		UserAgent:             DefaultUserAgent,
		BuildSHA:              r.text("", "TANK_BUILD_SHA"),
		Replay:                r.boolean(false, "TANK_REPLAY"),
		RetentionHourUTC:      r.integer(2, "TANK_RETENTION_HOUR_UTC"),
		ShutdownGrace:         seconds(r.integer(10, "TANK_SHUTDOWN_GRACE_S")),
		Sandbox: SandboxSettings{
			DockerHost: r.text("unix:///var/run/docker.sock", "TANK_SANDBOX_DOCKER_HOST"),
			Image:      r.text("", "TANK_SANDBOX_IMAGE"),
			Network:    r.text("", "TANK_SANDBOX_NETWORK"),
			Volume:     r.text("", "TANK_SANDBOX_VOLUME"),
			PostgresIP: r.text("", "TANK_SANDBOX_POSTGRES_IP"),
			CPUs:       r.number(2, math.SmallestNonzeroFloat64, math.MaxFloat64, "a positive number", "TANK_SANDBOX_CPUS"),
			MemoryMiB:  r.integer(2048, "TANK_SANDBOX_MEMORY_MIB"),
			PidsLimit:  r.integer(0, "TANK_SANDBOX_PIDS_LIMIT"),
			ShmSizeMiB: r.integer(0, "TANK_SANDBOX_SHM_SIZE_MIB"),
		},
	}
	delay := r.number(15, 0, 60, "a number from 0 to 60", "TANK_OPS_PROGRESS_DELAY_S")
	s.OpsProgressDelay = time.Duration(math.Round(delay * float64(time.Second)))
	if _, value, ok := r.lookup("TANK_DATABASE_URL"); ok {
		s.DatabaseURL = Secret(value)
	} else if s.TankDBPassword != "" {
		s.DatabaseURL = roleURL("tank", s.TankDBPassword.Reveal(), "postgres", "tank")
	}
	s.Sandbox.DatabaseURL = s.AgentDatabaseURL()
	if len(r.problems) > 0 {
		return Settings{}, fault.Value("Invalid settings: %s", strings.Join(r.problems, "; "))
	}
	var err error
	if _, value, ok := r.lookup("TANK_CODEX_AUTH_PATH"); ok {
		s.CodexAuthPath = cleanPath(value)
	} else if s.CodexAuthPath, err = defaultCodexAuthPath(env); err != nil {
		return Settings{}, err
	}
	return s, nil
}
