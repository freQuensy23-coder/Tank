package sandbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	agentRole       = "tank_agent"
	replayAgentRole = "tank_replay_agent"
	defaultPids     = 4096
	mebibyte        = 1 << 20
)

func itoa(n int) string { return strconv.Itoa(n) }

func atoiOr(text string, fallback int) int {
	n, err := strconv.Atoi(text)
	if err != nil {
		return fallback
	}
	return n
}

func indexNewline(p []byte) int { return bytes.IndexByte(p, '\n') }

func digest(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func readOnlyURL(settings config.Settings) (string, error) {
	raw := settings.AgentDatabaseURL().Reveal()
	if raw == "" {
		return "", fault.Config("Tank sandbox read-only database URL is not configured")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fault.Config("Tank sandbox read-only database URL is not valid")
	}
	role := agentRole
	if settings.Replay {
		role = replayAgentRole
	}
	if parsed.User.Username() != role {
		return "", fault.Config("The sandbox reads the database only as %s", role)
	}
	return raw, nil
}

func scriptEnv(settings config.Settings) ([]string, error) {
	database, err := readOnlyURL(settings)
	if err != nil {
		return nil, err
	}
	env := []string{"TANK_DB_URL=" + database}
	if settings.Replay {
		return env, nil
	}
	if key := settings.OpenRouterAPIKey.Reveal(); key != "" {
		env = append(env, "OPENROUTER_API_KEY="+key)
	}
	env = append(env, "TANK_JEV_PROVIDER=openrouter")
	if key := settings.EtherscanAPIKey.Reveal(); key != "" {
		env = append(env, "ETHERSCAN_API_KEY="+key)
	}
	return env, nil
}

type limits struct {
	Memory, SharedMemory, NanoCPUs, Pids int64
}

func resourceLimits(s config.SandboxSettings) (limits, error) {
	switch {
	case s.Image == "":
		return limits{}, fault.Config("TANK_SANDBOX_IMAGE is not set")
	case s.Network == "":
		return limits{}, fault.Config("TANK_SANDBOX_NETWORK is not set")
	case s.MemoryMiB <= 0:
		return limits{}, fault.Config("TANK_SANDBOX_MEMORY_MIB must be positive")
	case s.PidsLimit < 0:
		return limits{}, fault.Config("TANK_SANDBOX_PIDS_LIMIT must not be negative")
	case s.ShmSizeMiB < 0:
		return limits{}, fault.Config("TANK_SANDBOX_SHM_SIZE_MIB must not be negative")
	}
	l := limits{
		Memory:       int64(s.MemoryMiB) * mebibyte,
		SharedMemory: int64(s.ShmSizeMiB) * mebibyte,
		NanoCPUs:     int64(s.CPUs * 1e9),
		Pids:         int64(s.PidsLimit),
	}
	if l.SharedMemory == 0 {
		l.SharedMemory = l.Memory / 2
	}
	if l.Pids == 0 {
		l.Pids = defaultPids
	}
	return l, nil
}
