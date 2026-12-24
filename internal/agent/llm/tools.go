package llm

import (
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
)

func Tools(schemas []contracts.ToolSchema) (json.RawMessage, error) {
	if len(schemas) == 0 {
		return nil, nil
	}
	type function struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
		Strict      bool            `json:"strict"`
	}
	tools := make([]function, len(schemas))
	for i, s := range schemas {
		tools[i] = function{Type: "function", Name: s.Name, Description: s.Description, Parameters: s.Parameters}
	}
	return json.Marshal(tools)
}
