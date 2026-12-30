package opscard

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	sessionItemsSQL = `SELECT item_id FROM tank.items WHERE session_id = @id`
	eventItemsSQL   = `SELECT item_id FROM tank.items WHERE event_id = @id`
)

type PolicyPort interface {
	IsFiltered(sourceID, subtype, role string) bool
}

type Deps struct {
	Gen     *config.Generation
	Clock   clock.Clock
	Policy  PolicyPort
	OpsChat int64
}

type Cards struct {
	clock   clock.Clock
	policy  PolicyPort
	chat    int64
	delay   time.Duration
	enabled bool
	names   map[string]string
	cutoff  *float64
}

var _ contracts.OpsCards = (*Cards)(nil)

func New(d Deps) (*Cards, error) {
	if d.Gen == nil || d.Clock == nil || d.Policy == nil {
		return nil, fault.Config("The Ops cards need the configuration, a clock and the source policy")
	}
	sources, err := d.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, value := range record.List(sources, "sources") {
		if source, ok := value.(record.Record); ok {
			names[record.Str(source, "source_id")] = record.Str(source, "name")
		}
	}
	settings := d.Gen.Settings()
	cards := &Cards{
		clock: d.Clock, policy: d.Policy, chat: d.OpsChat, delay: settings.OpsProgressDelay, names: names,
		enabled: settings.OpsProgressEnabled && !settings.Replay && d.OpsChat != 0,
	}
	if cutoff, ok := record.Float(d.Gen.Thresholds(), "filter_cutoff"); ok {
		cards.cutoff = &cutoff
	}
	return cards, nil
}

func (c *Cards) Items(ctx context.Context, tx store.Tx, ids ...string) error {
	if !c.enabled || len(ids) == 0 {
		return nil
	}
	return telegramdb.Touch(ctx, tx, ids, c.chat, c.delay, c.clock.Now())
}

func (c *Cards) Session(ctx context.Context, tx store.Tx, sessionID string) error {
	return c.found(ctx, tx, sessionItemsSQL, sessionID)
}

func (c *Cards) Event(ctx context.Context, tx store.Tx, eventID string) error {
	return c.found(ctx, tx, eventItemsSQL, eventID)
}

func (c *Cards) found(ctx context.Context, tx store.Tx, sql, id string) error {
	if !c.enabled {
		return nil
	}
	ids, err := store.Collect[string](ctx, tx, sql, pgx.NamedArgs{"id": id})
	if err != nil {
		return err
	}
	return c.Items(ctx, tx, ids...)
}

func (c *Cards) Render(ctx context.Context, q store.Querier, itemID string, _ time.Time) (string, error) {
	facts, err := load(ctx, q, c.policy, itemID)
	if err != nil {
		return "", err
	}
	if name := c.names[facts.SourceID]; name != "" {
		facts.SourceName = name
	}
	return render(facts, c.cutoff), nil
}
