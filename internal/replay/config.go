package replay

import (
	"encoding/json"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	alertsChat = "-1"
	opsChat    = "-2"
)

func (c *Case) generation(running *config.Generation, databaseURL string) (*config.Generation, error) {
	files := map[string][]byte{}
	for _, name := range running.Files("") {
		content, err := running.Bytes(name)
		if err != nil {
			return nil, err
		}
		files[name] = content
	}
	documents := map[string]record.Record{"registry": c.registry}
	for name, document := range c.config {
		documents[name] = document
	}
	for name, document := range documents {
		text, err := yamlText(document)
		if err != nil {
			return nil, err
		}
		files[name+".yaml"] = text
	}
	return config.NewTestGeneration(replaySettings(running.Settings(), databaseURL), files, "", running.CodeVersion())
}

func replaySettings(s config.Settings, databaseURL string) config.Settings {
	s.Replay = true
	s.DatabaseURL = config.Secret(databaseURL)
	s.TankDBPassword, s.AgentDBPassword = "", ""
	s.FoundryAPIKey, s.TelegramToken, s.ApifyAPIToken, s.FirecrawlAPIKey = "", "", "", ""
	s.XListID, s.XListQueryID, s.XAuthToken, s.XCSRFToken = "", "", "", ""
	s.EtherscanAPIKey, s.OpenRouterAPIKey, s.GatewayKey = "", "", ""
	s.TelegramAlertsChat, s.TelegramOpsChat = alertsChat, opsChat
	s.Sandbox.DatabaseURL = s.AgentDatabaseURL()
	return s
}

func yamlText(document record.Record) ([]byte, error) {
	return json.Marshal(yamlNumbers(document))
}

func yamlNumbers(value any) any {
	switch x := value.(type) {
	case record.Record:
		out := make(record.Record, len(x))
		for key, entry := range x {
			out[key] = yamlNumbers(entry)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, entry := range x {
			out[i] = yamlNumbers(entry)
		}
		return out
	case json.Number:
		return yamlNumber(string(x))
	case float64:
		return yamlNumber(record.FloatRepr(x))
	}
	return value
}

func yamlNumber(text string) json.Number {
	mantissa, exponent, scientific := strings.Cut(strings.ToLower(text), "e")
	if !scientific {
		return json.Number(text)
	}
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	if exponent[0] != '-' && exponent[0] != '+' {
		exponent = "+" + exponent
	}
	return json.Number(mantissa + "e" + exponent)
}
