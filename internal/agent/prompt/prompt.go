package prompt

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/agent/modelctx"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	skillsFolder  = "skills/"
	skillFile     = "SKILL.md"
	afterBuiltins = "web_search"
)

type BuiltinsPort interface {
	Builtins() []contracts.BuiltinTool
}

type Deps struct {
	Gen          *config.Generation
	Agent        *config.AgentSettings
	ToolContract modelctx.ContractPort
	Sandbox      BuiltinsPort
	Brief        modelctx.BriefPort
	Note         string
}

type Prompts struct {
	bundle   contracts.PromptBundle
	messages *modelctx.Context
}

var _ contracts.Prompts = (*Prompts)(nil)

func New(d Deps) (*Prompts, error) {
	messages, err := modelctx.New(modelctx.Deps{Gen: d.Gen, ToolContract: d.ToolContract, Brief: d.Brief})
	if err != nil {
		return nil, err
	}
	own, err := d.ToolContract.Schemas()
	if err != nil {
		return nil, err
	}
	bundle := contracts.PromptBundle{Tools: toolList(d.Sandbox.Builtins(), own)}
	if err := checkTools(bundle.Tools); err != nil {
		return nil, err
	}
	parts, err := systemParts(d.Gen)
	if err != nil {
		return nil, err
	}
	if d.Note != "" {
		parts = append(parts, d.Note)
	}
	bundle.System = strings.Join(parts, "\n\n")
	if bundle.Version, err = version(d.Gen, d.Agent, bundle); err != nil {
		return nil, err
	}
	return &Prompts{bundle: bundle, messages: messages}, nil
}

func (p *Prompts) Build(context.Context) (contracts.PromptBundle, error) {
	bundle := p.bundle
	bundle.Tools = slices.Clone(bundle.Tools)
	return bundle, nil
}

func (p *Prompts) Message(
	ctx context.Context, q store.Querier, s rows.Session, kind contracts.InputKind, payload json.RawMessage,
) (string, error) {
	return p.messages.Message(ctx, q, s, kind, payload)
}

func skills() []string { return []string{"tank-event-analyst", "tank-data"} }

func systemParts(gen *config.Generation) ([]string, error) {
	parts := []string{rules, singleCommands, stopRepeating, outputFiles}
	for _, name := range skills() {
		file := skillsFolder + name + "/" + skillFile
		content, err := gen.Bytes(file)
		if err != nil {
			return nil, err
		}
		body := strings.TrimSpace(strings.TrimPrefix(string(content), "\ufeff"))
		if body == "" {
			return nil, fault.Config("%s is empty", file)
		}
		parts = append(parts, `<skill name="`+name+"\">\n"+body+"\n</skill>")
	}
	return parts, nil
}

func toolList(builtins []contracts.BuiltinTool, own []contracts.ToolSchema) []contracts.ToolSchema {
	tools := make([]contracts.ToolSchema, 0, len(builtins)+len(own))
	for _, tool := range builtins {
		tools = append(tools, tool.Schema)
	}
	isFirst := func(tool contracts.ToolSchema) bool { return tool.Name == afterBuiltins }
	if at := slices.IndexFunc(own, isFirst); at >= 0 {
		tools = append(tools, own[at])
	}
	for _, tool := range own {
		if !isFirst(tool) {
			tools = append(tools, tool)
		}
	}
	return tools
}

func checkTools(tools []contracts.ToolSchema) error {
	seen := map[string]bool{}
	for _, tool := range tools {
		if seen[tool.Name] {
			return fault.Config("Tool %s is declared twice", tool.Name)
		}
		seen[tool.Name] = true
	}
	return nil
}

func version(gen *config.Generation, override *config.AgentSettings, bundle contracts.PromptBundle) (string, error) {
	var agent config.AgentSettings
	if override != nil {
		agent = *override
	} else {
		var err error
		agent, err = gen.Agent()
		if err != nil {
			return "", err
		}
	}
	known := record.Record{
		"system": bundle.System,
		"model": record.Record{
			"id": agent.ModelID, "effort": agent.ReasoningEffort, "research_effort": agent.ResearchEffort,
		},
	}
	var inlined, tools []any
	for _, name := range skills() {
		digest, err := skillDigest(gen, name)
		if err != nil {
			return "", err
		}
		inlined = append(inlined, record.Record{"name": name, "sha256": digest})
	}
	for _, tool := range bundle.Tools {
		tools = append(tools, record.Record{
			"name": tool.Name, "description": tool.Description, "parameters": string(tool.Parameters),
		})
	}
	known["skills"], known["tools"] = inlined, tools
	return record.SHA256(known)
}

func skillDigest(gen *config.Generation, name string) (string, error) {
	folder := skillsFolder + name + "/"
	var listed strings.Builder
	for _, file := range gen.Files(folder) {
		content, err := gen.Bytes(file)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(content)
		listed.WriteString(strings.TrimPrefix(file, folder) + "\x00")
		listed.Write(sum[:])
	}
	return record.SHA256Bytes([]byte(listed.String())), nil
}
