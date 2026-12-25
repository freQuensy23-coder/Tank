package toolargs

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	itemExists       = `SELECT item_id FROM tank.items WHERE item_id = @id`
	lifecycleOfEvent = `SELECT lifecycle FROM tank.events WHERE event_id = @id`
	eventOfWatch     = `SELECT event_id FROM tank.watches WHERE watch_id = @id`

	firstItemKey = `SELECT dedup_key FROM tank.agent_messages
WHERE session_id = @id AND kind = 'INPUT' AND dedup_key LIKE 'item:%' AND seq IS NOT NULL
ORDER BY seq LIMIT 1`
)

func named(name string, value any) pgx.NamedArgs { return pgx.NamedArgs{name: value} }

func (b binding) bind(ctx context.Context, arguments record.Record) error {
	switch tool := b.call.Tool; tool {
	case "add_observation":
		if err := b.currentEvent(arguments); err != nil {
			return err
		}
		return b.observedItem(arguments)
	case "set_assessment", "set_beneficiaries", "get_market_truth", "get_decision", "publish_card",
		"schedule_milestone", "set_watch_condition", "set_wake_schedule", "post_finding", "publish_research":
		return b.currentEvent(arguments)
	case "get_event":
		if _, given := arguments["event_id"]; given {
			return nil
		}
		if b.call.EventID == "" {
			return fault.Value("$.event_id: there is no current event yet; pass the event_id to read. %s", lookup(kindEvent))
		}
		arguments["event_id"] = b.call.EventID
	case "merge_into":
		return b.mergeTarget(arguments)
	case "record_event", "get_item":
		return b.incomingItem(ctx, arguments)
	}
	return nil
}

func (b binding) currentEvent(arguments record.Record) error {
	if b.call.EventID == "" {
		return fault.Value("%s works on the current event; record it with record_event first", b.call.Tool)
	}
	arguments["event_id"] = b.call.EventID
	return nil
}

func (b binding) mergeTarget(arguments record.Record) error {
	switch {
	case b.call.EventID == "":
		return fault.Value("Record the current event before merging it")
	case record.Str(arguments, "event_id") == "":
		return fault.Value("$.event_id: name the earlier open event to merge into. %s", lookup(kindEvent))
	case arguments["event_id"] == b.call.EventID:
		return fault.Value("$.event_id: this is the current event; pass the event_id of the earlier open event "+
			"that covers the same development. %s", lookup(kindEvent))
	}
	return nil
}

func (b binding) observedItem(arguments record.Record) error {
	given, named := arguments["item_id"]
	if b.call.ItemID == "" {
		if named {
			return nil
		}
		return fault.Value("$.item_id: this callback has no incoming source; pass the item_id of the document "+
			"that establishes the update (a page read with fetch_page is stored as one). %s", lookup(kindItem))
	}
	if named && given != b.call.ItemID {
		return fault.Value("$.item_id: this observation is bound to the incoming source; " +
			"cite other documents in the claims' evidence")
	}
	arguments["item_id"] = b.call.ItemID
	return nil
}

func (b binding) incomingItem(ctx context.Context, arguments record.Record) error {
	if _, given := arguments["item_id"]; given && b.call.Tool == "get_item" {
		return nil
	}
	itemID := b.call.ItemID
	if itemID == "" {
		key, _, err := store.One[string](ctx, b.q, firstItemKey, named("id", b.call.SessionID))
		if err != nil {
			return err
		}
		itemID, _, _ = strings.Cut(strings.TrimPrefix(key, "item:"), ":")
	}
	if itemID == "" && b.call.Tool == "record_event" {
		return fault.Value("record_event records the incoming source; this session has none")
	}
	if itemID == "" {
		return fault.Value("$.item_id: there is no incoming source; pass the item_id to read. %s", lookup(kindItem))
	}
	arguments["item_id"] = itemID
	return nil
}
