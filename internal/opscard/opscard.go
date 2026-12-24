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
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	defaultReminders = 20

	sessionItemsSQL = `SELECT item_id FROM tank.items WHERE session_id = ANY(@sessions)`
	eventItemsSQL   = `SELECT DISTINCT item_id COLLATE "C" FROM tank.event_items WHERE event_id = @event ORDER BY 1`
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
	limits  Limits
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
	limits := Limits{Reminders: d.Gen.ThresholdInt("agent_completion_reminders_per_session", defaultReminders)}
	if cutoff, ok := record.Float(d.Gen.Thresholds(), "filter_cutoff"); ok {
		limits.Cutoff = &cutoff
	}
	return &Cards{
		clock: d.Clock, policy: d.Policy, chat: d.OpsChat, delay: settings.OpsProgressDelay, names: names, limits: limits,
		enabled: settings.OpsProgressEnabled && !settings.Replay && d.OpsChat != 0,
	}, nil
}

func (c *Cards) Items(ctx context.Context, tx store.Tx, ids ...string) error {
	if !c.enabled || len(ids) == 0 {
		return nil
	}
	return telegramdb.Touch(ctx, tx, ids, c.chat, c.delay, c.clock.Now())
}

func (c *Cards) Session(ctx context.Context, tx store.Tx, sessionID string) error {
	if !c.enabled {
		return nil
	}
	ids, err := store.Collect[string](ctx, tx, sessionItemsSQL, pgx.NamedArgs{"sessions": []string{sessionID}})
	if err != nil {
		return err
	}
	return c.Items(ctx, tx, ids...)
}

func (c *Cards) Event(ctx context.Context, tx store.Tx, eventID string) error {
	if !c.enabled {
		return nil
	}
	ids, err := c.cleared(ctx, tx, eventID)
	if err != nil {
		return err
	}
	return c.Items(ctx, tx, ids...)
}

func (c *Cards) Merged(ctx context.Context, tx store.Tx, survivorID string, sessionIDs ...string) error {
	if !c.enabled {
		return nil
	}
	ids, err := c.cleared(ctx, tx, survivorID)
	if err != nil {
		return err
	}
	shown, err := store.Collect[string](ctx, tx, sessionItemsSQL, pgx.NamedArgs{"sessions": sessionIDs})
	if err != nil {
		return err
	}
	return c.Items(ctx, tx, append(ids, shown...)...)
}

func (c *Cards) cleared(ctx context.Context, tx store.Tx, eventID string) ([]string, error) {
	ids, err := store.Collect[string](ctx, tx, eventItemsSQL, pgx.NamedArgs{"event": eventID})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return ids, newsdb.ClearOutcome(ctx, tx, ids)
}

func (c *Cards) Render(ctx context.Context, q store.Querier, itemID string, now time.Time) (string, error) {
	facts, err := Load(ctx, q, c.policy, itemID)
	if err != nil {
		return "", err
	}
	if name := c.names[facts.SourceID]; name != "" {
		facts.SourceName = name
	}
	return Render(facts, c.limits, now).HTML, nil
}
