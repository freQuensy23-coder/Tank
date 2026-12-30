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
	itemExists  = `SELECT item_id FROM tank.items WHERE item_id = @id`
	eventExists = `SELECT event_id FROM tank.events WHERE event_id = @id`

	firstItemKey = `SELECT dedup_key FROM tank.agent_messages
WHERE session_id = @id AND kind = 'INPUT' AND dedup_key LIKE 'item:%' AND seq IS NOT NULL
ORDER BY seq LIMIT 1`
)

func named(name string, value any) pgx.NamedArgs { return pgx.NamedArgs{name: value} }

func (b binding) bind(ctx context.Context, arguments record.Record) error {
	switch b.call.Tool {
	case "get_event":
		if arguments["event_id"] == nil {
			arguments["event_id"] = b.call.EventID
		}
	case "get_item":
		return b.incomingItem(ctx, arguments)
	}
	return nil
}

func (b binding) incomingItem(ctx context.Context, arguments record.Record) error {
	if arguments["item_id"] != nil {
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
	if itemID == "" {
		return fault.Value("$.item_id: there is no incoming source; pass the item_id to read. %s", lookup(kindItem))
	}
	arguments["item_id"] = itemID
	return nil
}
