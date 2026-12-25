package modelctx

import (
	"context"
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type ContractPort interface {
	contracts.ToolContract
	Describe(ctx context.Context, q store.Querier, value any) (any, error)
}

type BriefPort interface {
	Brief(ctx context.Context, q store.Querier, itemID string) (record.Record, error)
}

type Deps struct {
	Gen          *config.Generation
	ToolContract ContractPort
	Brief        BriefPort
}

type Context struct {
	contract                                    ContractPort
	brief                                       BriefPort
	tools                                       []string
	sources                                     map[string]record.Record
	researchMinutes, reportMinutes, wakeMinutes float64
}

func New(d Deps) (*Context, error) {
	configured, err := d.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	c := &Context{
		contract: d.ToolContract, brief: d.Brief, sources: map[string]record.Record{},
		researchMinutes: d.Gen.ThresholdFloat("research_turn_limit_min", defaultResearchMinutes),
		reportMinutes:   d.Gen.ThresholdFloat("research_report_min", defaultReportMinutes),
		wakeMinutes:     d.Gen.ThresholdFloat("wake_turn_limit_min", defaultWakeMinutes),
	}
	for _, value := range record.List(configured, "sources") {
		source, _ := value.(record.Record)
		c.sources[record.Str(source, "source_id")] = source
	}
	schemas, err := d.ToolContract.Schemas()
	if err != nil {
		return nil, err
	}
	for _, schema := range schemas {
		c.tools = append(c.tools, schema.Name)
	}
	return c, nil
}

func (c *Context) Message(
	ctx context.Context, q store.Querier, s rows.Session, kind contracts.InputKind, payload json.RawMessage,
) (string, error) {
	message, err := record.DecodeRecord(payload)
	if err != nil {
		return "", err
	}
	var content record.Record
	switch kind {
	case contracts.CompletionReminder:
		content, err = c.reminder(ctx, q, s, message)
	case contracts.NewItem:
		if content, err = c.input(ctx, q, s, message); err == nil {
			err = c.briefed(ctx, q, content, record.Str(message, "item_id"))
		}
	case contracts.ItemAdded, contracts.ConditionFired, contracts.Milestone, contracts.CallExpired:
		content, err = c.input(ctx, q, s, message)
	case contracts.Research:
		content, err = c.research(ctx, q, s, message)
	case contracts.ScheduleWake:
		content, err = c.wake(ctx, q, s, message)
	default:
		return "", fault.Value("An input of kind %s has no text of this kind", kind)
	}
	if err != nil {
		return "", err
	}
	described, err := c.contract.Describe(ctx, q, content)
	if err != nil {
		return "", err
	}
	return c.contract.Result("", described)
}

func (c *Context) input(ctx context.Context, q store.Querier, s rows.Session, message record.Record) (record.Record, error) {
	content := record.Record{"message": message, "item": nil}
	ids := record.Strings(message, "item_ids")
	if id := record.Str(message, "item_id"); id != "" {
		ids = []string{id}
	} else if len(ids) == 1 {
		message["item_id"] = ids[0]
	}
	items := make([]any, 0, len(ids))
	for _, id := range ids {
		item, err := c.Item(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if item != nil {
			items = append(items, item)
		}
	}
	switch len(items) {
	case 0:
	case 1:
		content["item"] = items[0]
	default:
		delete(content, "item")
		content["items"] = items
	}
	if s.EventID == nil {
		return content, nil
	}
	event, err := c.Event(ctx, q, *s.EventID)
	if err != nil {
		return nil, err
	}
	if event != nil {
		content["current_event"] = event
	}
	return content, nil
}

func (c *Context) briefed(ctx context.Context, q store.Querier, content record.Record, itemID string) error {
	if c.brief == nil || itemID == "" {
		return nil
	}
	brief, err := c.brief.Brief(ctx, q, itemID)
	if err == nil && brief != nil {
		content["brief"] = brief
	}
	return err
}
