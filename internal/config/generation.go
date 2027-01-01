package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/buildinfo"
	"github.com/freQuensy23-coder/Tank/internal/configtree"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	ProtocolResponses       = "responses"
	ProtocolChatCompletions = "chat_completions"
	ProtocolAnthropic       = "anthropic"

	DefaultMaxRunning       = 2
	DefaultContextWindow    = 256000
	DefaultMaxOutputReserve = 32768
	DefaultCompactionBuffer = 4096
	DefaultCompactionTokens = DefaultContextWindow - DefaultMaxOutputReserve - DefaultCompactionBuffer
)

type Generation struct {
	settings      Settings
	configVersion string
	codeVersion   string
	captured      map[string][]byte
	parsed        map[string]configtree.Mapping
	agent         *AgentSettings
}

type AgentSettings struct {
	ModelID           string
	ReasoningEffort   string
	ResearchEffort    string
	PromptVersion     string
	MaxRunning        int
	CompactionTokens  int
	Protocol          string
	BaseURL           string
	APIKey            string
	APIKeyEnv         string
	SessionHeader     string
	Headers           map[string]string
	MaxOutputTokens   int
	PreserveReasoning bool
	CacheControl      string
}

func (a AgentSettings) UsesCodexGateway() bool {
	return a.Protocol != ProtocolChatCompletions && a.Protocol != ProtocolAnthropic && a.BaseURL == ""
}

func (a AgentSettings) ResolveAPIKey(env Source) (string, error) {
	if key := strings.TrimSpace(a.APIKey); key != "" {
		return key, nil
	}
	if name := strings.TrimSpace(a.APIKeyEnv); name != "" {
		if env == nil {
			env = Environ()
		}
		if value, ok := env.Lookup(name); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value), nil
		}
		return "", fault.Config("agent.yaml api_key_env %s is not set", name)
	}
	return "", nil
}

func NewGeneration(s Settings, files map[string][]byte, configVersion, codeVersion string) (*Generation, error) {
	captured := make(map[string][]byte, len(files))
	for name, content := range files {
		clean, err := configName(name)
		if err != nil {
			return nil, err
		}
		captured[clean] = slices.Clone(content)
	}
	return newGeneration(s, captured, configVersion, codeVersion)
}

func NewTestGeneration(s Settings, files map[string][]byte, configVersion, codeVersion string) (*Generation, error) {
	return NewGeneration(s, files, configVersion, codeVersion)
}

func (g *Generation) WithAgent(agent AgentSettings) *Generation {
	clone := *g
	if len(agent.Headers) > 0 {
		agent.Headers = maps.Clone(agent.Headers)
	}
	clone.agent = &agent
	return &clone
}

func (g *Generation) AgentOverride() (AgentSettings, bool) {
	if g.agent == nil {
		return AgentSettings{}, false
	}
	return *g.agent, true
}

func (g *Generation) WithOverrides(s Settings, overrides map[string][]byte) (*Generation, error) {
	files := make(map[string][]byte, len(g.captured)+len(overrides))
	for name, content := range g.captured {
		files[name] = slices.Clone(content)
	}
	for name, content := range overrides {
		clean, err := configName(name)
		if err != nil {
			return nil, err
		}
		if content == nil {
			delete(files, clean)
		} else {
			files[clean] = slices.Clone(content)
		}
	}
	next, err := newGeneration(s, files, "", g.codeVersion)
	if err != nil {
		return nil, err
	}
	if g.agent != nil {
		return next.WithAgent(*g.agent), nil
	}
	return next, nil
}

func newGeneration(s Settings, captured map[string][]byte, configVersion, codeVersion string) (*Generation, error) {
	g := &Generation{
		settings:      s,
		configVersion: configVersion,
		codeVersion:   codeVersion,
		captured:      captured,
		parsed:        map[string]configtree.Mapping{},
	}
	if g.configVersion == "" {
		g.configVersion = configtree.Version(captured, "")
	}
	if g.codeVersion == "" {
		g.codeVersion = buildinfo.CodeVersion()
	}
	for _, name := range slices.Sorted(maps.Keys(captured)) {
		if isYAML(name) {
			mapping, err := parseMapping(name, captured[name])
			if err != nil {
				return nil, err
			}
			g.parsed[name] = mapping
		} else if strings.HasSuffix(name, ".json") {
			if _, err := record.Decode(captured[name]); err != nil {
				return nil, err
			}
		}
	}
	if err := g.applyConfigured(); err != nil {
		return nil, err
	}
	return g, nil
}

func isYAML(name string) bool {
	return strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}

func parseMapping(name string, content []byte) (configtree.Mapping, error) {
	value, err := configtree.SafeLoadOrdered(content)
	if err != nil {
		return nil, fault.Wrap(fault.YAMLError, err, "%s: %s", name, err.Error())
	}
	mapping, ok := value.(configtree.Mapping)
	if !ok {
		return nil, fault.Value("Configuration must be a mapping: %s", name)
	}
	return mapping, nil
}

func (g *Generation) applyConfigured() error {
	if g.Has("delivery.yaml") {
		delivery, err := g.YAML("delivery")
		if err != nil {
			return err
		}
		for key, field := range map[string]*string{
			"alerts_chat_id": &g.settings.TelegramAlertsChat,
			"ops_chat_id":    &g.settings.TelegramOpsChat,
		} {
			if value := delivery[key]; value != nil && *field == "" {
				*field = record.PyStr(value)
			}
		}
	}
	if g.settings.UserAgent == "" {
		g.settings.UserAgent = DefaultUserAgent
	}
	if g.Has("sources.yaml") && g.settings.UserAgent == DefaultUserAgent {
		sources, err := g.YAML("sources")
		if err != nil {
			return err
		}
		if contact := sources["contact_email"]; record.Truthy(contact) {
			g.settings.UserAgent = "TankV0/1.0 (" + record.PyStr(contact) + ")"
		}
	}
	return nil
}

func configName(relative string) (string, error) {
	if strings.HasPrefix(relative, "/") || slices.Contains(strings.Split(relative, "/"), "..") {
		return "", fault.Value("Configuration path must be relative to config_dir")
	}
	return cleanPath(relative), nil
}

func (g *Generation) Settings() Settings { return g.settings }

func (g *Generation) ConfigVersion() string { return g.configVersion }

func (g *Generation) CodeVersion() string { return g.codeVersion }

func (g *Generation) Has(rel string) bool {
	name, err := configName(rel)
	if err != nil {
		return false
	}
	_, ok := g.captured[name]
	return ok
}

func missing(name string) error {
	return fault.Wrap(fault.FileNotFoundError, fs.ErrNotExist, "Configuration snapshot has no %s", name)
}

func (g *Generation) Bytes(rel string) ([]byte, error) {
	name, err := configName(rel)
	if err != nil {
		return nil, err
	}
	content, ok := g.captured[name]
	if !ok {
		return nil, missing(name)
	}
	return append([]byte{}, content...), nil
}

func (g *Generation) Files(prefix string) []string {
	var out []string
	for name := range g.captured {
		if strings.HasPrefix(name, prefix) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func (g *Generation) mapping(name string) (configtree.Mapping, error) {
	if !isYAML(name) {
		name += ".yaml"
	}
	name, err := configName(name)
	if err != nil {
		return nil, err
	}
	mapping, ok := g.parsed[name]
	if !ok {
		return nil, missing(name)
	}
	return mapping, nil
}

func (g *Generation) YAML(name string) (record.Record, error) {
	mapping, err := g.mapping(name)
	if err != nil {
		return nil, err
	}
	return plain(mapping).(record.Record), nil
}

func (g *Generation) YAMLOrdered(name string) (any, error) {
	mapping, err := g.mapping(name)
	if err != nil {
		return nil, err
	}
	return ordered(mapping), nil
}

func (g *Generation) JSON(rel string) (any, error) {
	content, err := g.Bytes(rel)
	if err != nil {
		return nil, err
	}
	return record.Decode(content)
}

func (g *Generation) Thresholds() record.Record {
	thresholds, err := g.YAML("thresholds")
	if err != nil {
		return record.Record{}
	}
	return thresholds
}

func (g *Generation) Threshold(name string) (any, error) {
	thresholds, err := g.YAML("thresholds")
	if err != nil {
		return nil, err
	}
	value, ok := thresholds[name]
	if !ok {
		return nil, fault.Value("Missing threshold: %s", name)
	}
	return value, nil
}

func (g *Generation) ThresholdFloat(name string, fallback float64) float64 {
	if value, ok := record.Float(g.Thresholds(), name); ok {
		return value
	}
	return fallback
}

func (g *Generation) ThresholdInt(name string, fallback int) int {
	return integerOr(g.Thresholds(), name, fallback)
}

func integerOr(values record.Record, name string, fallback int) int {
	if value, ok := record.Int(values, name); ok {
		return int(value)
	}
	if value, ok := record.Float(values, name); ok && math.Abs(value) < math.MaxInt64 {
		return int(value)
	}
	return fallback
}

func (g *Generation) Agent() (AgentSettings, error) {
	if g.agent != nil {
		return *g.agent, nil
	}
	raw, err := g.YAML("agent")
	if err != nil {
		return AgentSettings{}, err
	}
	compactionMaxOut := integerOr(raw, "max_output_tokens", DefaultMaxOutputReserve)
	var explicitMaxOut int
	if rawMaxOut, ok := raw["max_output_tokens"]; ok && rawMaxOut != nil {
		explicitMaxOut = integerOr(raw, "max_output_tokens", -1)
		if explicitMaxOut < 1 {
			return AgentSettings{}, fault.Config("agent.yaml max_output_tokens must be a positive integer")
		}
	}
	var preserveReasoning bool
	if rawPreserve, ok := raw["preserve_reasoning"]; ok && rawPreserve != nil {
		val, ok := record.Bool(raw, "preserve_reasoning")
		if !ok {
			return AgentSettings{}, fault.Config("agent.yaml preserve_reasoning must be a boolean")
		}
		preserveReasoning = val
	}
	agent := AgentSettings{
		ModelID:           record.Str(raw, "model_id"),
		ReasoningEffort:   "medium",
		PromptVersion:     record.Str(raw, "prompt_version"),
		MaxRunning:        integerOr(raw, "max_running_sessions", DefaultMaxRunning),
		CompactionTokens:  integerOr(raw, "context_window", DefaultContextWindow) - compactionMaxOut - DefaultCompactionBuffer,
		Protocol:          ProtocolResponses,
		BaseURL:           strings.TrimRight(strings.TrimSpace(record.Str(raw, "base_url")), "/"),
		APIKeyEnv:         strings.TrimSpace(record.Str(raw, "api_key_env")),
		SessionHeader:     strings.TrimSpace(record.Str(raw, "session_header")),
		MaxOutputTokens:   explicitMaxOut,
		PreserveReasoning: preserveReasoning,
		CacheControl:      strings.ToLower(strings.TrimSpace(record.Str(raw, "cache_control"))),
	}
	switch agent.CacheControl {
	case "", "auto", "ephemeral", "off", "none":
	default:
		return AgentSettings{}, fault.Config("agent.yaml cache_control must be auto, ephemeral, or off")
	}
	if protocol := strings.TrimSpace(record.Str(raw, "protocol")); protocol != "" {
		switch protocol {
		case ProtocolResponses, ProtocolChatCompletions, ProtocolAnthropic:
			agent.Protocol = protocol
		default:
			return AgentSettings{}, fault.Config("agent.yaml protocol must be %s, %s, or %s", ProtocolResponses, ProtocolChatCompletions, ProtocolAnthropic)
		}
	}
	if (agent.Protocol == ProtocolChatCompletions || agent.Protocol == ProtocolAnthropic) && agent.BaseURL == "" {
		return AgentSettings{}, fault.Config("agent.yaml base_url is required when protocol is %s", agent.Protocol)
	}
	if rawHeaders, ok := raw["headers"]; ok && rawHeaders != nil {
		hdrMap, ok := rawHeaders.(record.Record)
		if !ok {
			return AgentSettings{}, fault.Config("agent.yaml headers must be a mapping")
		}
		agent.Headers = make(map[string]string, len(hdrMap))
		for k, v := range hdrMap {
			if strings.TrimSpace(k) != "" && v != nil {
				agent.Headers[strings.TrimSpace(k)] = record.PyStr(v)
			}
		}
	}
	if effort, ok := raw["reasoning_effort"]; ok {
		if effort == nil {
			agent.ReasoningEffort = ""
		} else {
			agent.ReasoningEffort = strings.TrimSpace(record.PyStr(effort))
		}
	}
	agent.ResearchEffort = agent.ReasoningEffort
	if effort, ok := raw["research_reasoning_effort"]; ok {
		if effort == nil {
			agent.ResearchEffort = ""
		} else {
			agent.ResearchEffort = strings.TrimSpace(record.PyStr(effort))
		}
	}
	if agent.ModelID == "" {
		return AgentSettings{}, fault.Key("model_id")
	}
	if limit, ok := raw["max_running_sessions"]; ok {
		if whole, _ := limit.(json.Number); whole == "" || agent.MaxRunning < 1 {
			return AgentSettings{}, fault.Config("agent.yaml max_running_sessions must be a positive integer")
		}
	}
	return agent, nil
}

func (g *Generation) Provenance() record.Record {
	return record.Record{"config_version": g.configVersion, "code_version": g.codeVersion}
}

func captureTree(root string) (map[string][]byte, error) {
	captured, err := configtree.CaptureTree(root)
	var pathError *fs.PathError
	switch {
	case err == nil:
		return captured, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, fault.Value("No versioned inputs in %s", root)
	case errors.As(err, &pathError):
		return nil, fault.Wrap(fault.OSError, err, "%s", err.Error())
	}
	return nil, fault.Wrap(fault.ValueError, err, "%s", err.Error())
}

func equalTrees(a, b map[string][]byte) bool {
	return maps.EqualFunc(a, b, func(x, y []byte) bool { return string(x) == string(y) })
}
