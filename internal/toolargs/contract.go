package toolargs

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/toolschema"
)

const (
	toolFile    = "skills/tank-event-analyst/tools.json"
	removedTool = "propose_pattern"
	lookupGuide = "tank-data data guide, «Finding record IDs for tool arguments»"

	retiredText = "%s no longer exists. report_event records the source, the class and the first card in one call; " +
		"scores, beneficiary maps, decisions and calls are gone, and the recommendation goes into publish_research"
)

func retiredTools() []string {
	return []string{
		"record_event", "add_observation", "set_assessment", "set_beneficiaries", "get_decision", "publish_card",
	}
}

type Deps struct {
	Gen      *config.Generation
	Identity contracts.Identity
}

type Contract struct {
	identity contracts.Identity
	schemas  []contracts.ToolSchema
	parsed   map[string]*toolschema.Schema
	registry registry
}

var _ contracts.ToolContract = (*Contract)(nil)

func New(d Deps) (*Contract, error) {
	c := &Contract{identity: d.Identity, parsed: map[string]*toolschema.Schema{}}
	if err := c.readTools(d.Gen); err != nil {
		return nil, err
	}
	var err error
	c.registry, err = readRegistry(d.Gen)
	return c, err
}

func (c *Contract) readTools(gen *config.Generation) error {
	raw, err := gen.Bytes(toolFile)
	if err != nil {
		return err
	}
	decoded, err := record.DecodeOrdered(raw)
	if err != nil {
		return err
	}
	declared, ok := decoded.([]any)
	if !ok {
		return fault.Config("%s must be a list", toolFile)
	}
	for _, value := range declared {
		tool, _ := value.(record.Object)
		row := tool.Record()
		name := record.Str(row, "name")
		if name == removedTool {
			continue
		}
		parameters, err := record.Dumps(row["input_schema"], record.Style{Compact: true})
		if err != nil {
			return err
		}
		schema, err := toolschema.Parse(parameters)
		if err != nil {
			return err
		}
		if name == "" || c.parsed[name] != nil {
			return fault.Config("%s must name each tool once", toolFile)
		}
		c.parsed[name] = schema
		c.schemas = append(c.schemas, contracts.ToolSchema{
			Name: name, Description: record.Str(row, "description"), Parameters: parameters,
		})
	}
	return nil
}

func (c *Contract) Schemas() ([]contracts.ToolSchema, error) {
	return append([]contracts.ToolSchema(nil), c.schemas...), nil
}

func (c *Contract) schema(tool string) (*toolschema.Schema, error) {
	schema := c.parsed[tool]
	if schema == nil && slices.Contains(retiredTools(), tool) {
		return nil, fault.Value(retiredText, tool)
	}
	if schema == nil {
		return nil, fault.Value("%s is not a tool of this agent", tool)
	}
	return schema, nil
}

func (c *Contract) Skeleton(tool string, fixed record.Record) (any, error) {
	schema, err := c.schema(tool)
	if err != nil {
		return nil, err
	}
	skeleton, ok := schema.Skeleton().(record.Object)
	if !ok {
		return schema.Skeleton(), nil
	}
	for _, key := range sortedKeys(fixed) {
		skeleton = skeleton.Set(key, fixed[key])
	}
	return skeleton, nil
}
