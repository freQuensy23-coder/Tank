package sandbox

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	maxErrorUnits = 10000
	webFetch      = "web_fetch"
)

//go:embed builtins.json
var definitions []byte

type answer struct {
	text   string
	images []contracts.ImageRef
}

type definition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type action func(ctx context.Context, b *Box, args json.RawMessage) (answer, error)

func with[T any](run func(ctx context.Context, b *Box, args T) (answer, error)) action {
	return func(ctx context.Context, b *Box, raw json.RawMessage) (answer, error) {
		var args T
		if err := json.Unmarshal(raw, &args); err != nil {
			return answer{}, fault.Value("Invalid arguments: %s", err)
		}
		return run(ctx, b, args)
	}
}

func actions() map[string]action {
	made := map[string]action{
		"bash":   with(bash),
		"read":   with(readTool),
		"write":  with(writeTool),
		"edit":   with(editTool),
		"glob":   with(globTool),
		"grep":   with(grepTool),
		webFetch: with(fetchTool),
	}
	for name, tool := range browserTools {
		made[name] = tool.run
	}
	return made
}

func (s *Sandbox) Builtins() []contracts.BuiltinTool {
	var known []definition
	if err := json.Unmarshal(definitions, &known); err != nil {
		panic(err)
	}
	run := actions()
	tools := make([]contracts.BuiltinTool, 0, len(known))
	for _, d := range known {
		if s.replay && d.Name == webFetch {
			continue
		}
		if os.Getenv("TANK_SANDBOX_NO_BROWSER") == "1" && strings.HasPrefix(d.Name, "browser_") {
			continue
		}
		tools = append(tools, contracts.BuiltinTool{
			Schema: contracts.ToolSchema{Name: d.Name, Description: d.Description, Parameters: d.Parameters},
			Run:    safely(run[d.Name], required(d.Parameters)),
		})
	}
	return tools
}

func required(parameters json.RawMessage) []string {
	var schema struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(parameters, &schema); err != nil {
		panic(err)
	}
	return schema.Required
}

func checkArguments(raw json.RawMessage, needed []string) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage("{}")
	}
	var given map[string]json.RawMessage
	if err := json.Unmarshal(raw, &given); err != nil || given == nil {
		return nil, fault.Value("Invalid arguments: a JSON object is required")
	}
	for _, name := range needed {
		if value, ok := given[name]; !ok || string(value) == "null" {
			return nil, fault.Value("Invalid arguments: %s is required", name)
		}
	}
	return raw, nil
}

func safely(run action, needed []string) func(context.Context, contracts.Box, json.RawMessage) (string, []contracts.ImageRef, error) {
	return func(ctx context.Context, box contracts.Box, raw json.RawMessage) (string, []contracts.ImageRef, error) {
		b, ok := box.(*Box)
		if !ok {
			return "", nil, fault.Type("The built-in tools need a box of this sandbox")
		}
		args, err := checkArguments(raw, needed)
		var made answer
		if err == nil {
			made, err = run(ctx, b, args)
		}
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		if err != nil {
			return "Error: " + shorten(err.Error()), nil, nil
		}
		if len(made.images) == 0 && trimEnd(made.text) == "" {
			made.text = emptyResult
		}
		return made.text, made.images, nil
	}
}

func shorten(message string) string {
	total := pytext.UTF16Len(message)
	if total <= maxErrorUnits {
		return message
	}
	head := pytext.UTF16Prefix(message, maxErrorUnits/2)
	return head + "\n[" + itoa(total-maxErrorUnits) + " characters truncated]\n" + lastUnits(message, maxErrorUnits/2)
}

func lastUnits(message string, units int) string {
	skip := pytext.UTF16Len(message) - units
	head := pytext.UTF16Prefix(message, skip)
	if pytext.UTF16Len(head) < skip {
		head = pytext.UTF16Prefix(message, skip+1)
	}
	return strings.TrimPrefix(message, head)
}
