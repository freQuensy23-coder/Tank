package modelctx

import (
	"context"
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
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
	contract ContractPort
	brief    BriefPort
	sources  map[string]record.Record
	limits   Limits
}

func New(d Deps) (*Context, error) {
	configured, err := d.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	c := &Context{
		contract: d.ToolContract, brief: d.Brief, sources: map[string]record.Record{}, limits: ReadLimits(d.Gen),
	}
	for _, value := range record.List(configured, "sources") {
		source, _ := value.(record.Record)
		c.sources[record.Str(source, "source_id")] = source
	}
	return c, nil
}

func (c *Context) Message(
	ctx context.Context, q store.Querier, s rows.Session, kind contracts.InputKind, payload json.RawMessage,
) (string, error) {
	if s.TurnStartedAt == nil {
		return "", fault.Runtime("Agent session %s has no turn whose end a message could tell", s.SessionID)
	}
	var news rows.ContinuePayload
	if err := json.Unmarshal(payload, &news); err != nil {
		return "", err
	}
	message, err := record.DecodeRecord(payload)
	if err != nil {
		return "", err
	}
	for _, own := range []string{"milestone_id", "news_key", "spent_seconds", "used"} {
		delete(message, own)
	}
	last, err := instruction(kind, news.Why, record.Str(message, "text"), s.TurnStartedAt.Add(c.limits.Left(news)))
	if err != nil {
		return "", err
	}
	content, err := c.content(ctx, q, s.EventID, message, news)
	if err != nil {
		return "", err
	}
	if kind == contracts.NewItem && c.brief != nil {
		brief, err := c.brief.Brief(ctx, q, news.ItemID)
		if err != nil {
			return "", err
		}
		if brief != nil {
			content["brief"] = brief
		}
	}
	described, err := c.contract.Describe(ctx, q, content)
	if err != nil {
		return "", err
	}
	text, err := c.contract.Result("", described)
	return text + "\n\n" + last, err
}

func (c *Context) content(
	ctx context.Context, q store.Querier, eventID string, message record.Record, news rows.ContinuePayload,
) (record.Record, error) {
	story, err := eventsdb.Load(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	content := record.Record{"message": message, "current_event": eventdom.View(story)}
	if news.ItemID != "" {
		if content["item"], err = c.item(ctx, q, news.ItemID); err != nil {
			return nil, err
		}
	}
	if date := milestoneOf(story.Milestones, news.MilestoneID); date != nil && news.Kind == string(contracts.Continue) {
		content["milestone"] = record.Record{"text": date.Text, "due_at": timeprec.ISO(date.DueAt)}
	}
	return content, nil
}

func (c *Context) item(ctx context.Context, q store.Querier, itemID string) (any, error) {
	item, err := newsdb.Get(ctx, q, itemID)
	if err != nil || item == nil {
		return nil, err
	}
	return items.WithSource(items.View(*item), c.sources[item.SourceID]), nil
}
