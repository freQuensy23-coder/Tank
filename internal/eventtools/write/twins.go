package write

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	newEventLock = "tank:new-event"
	possibleTwin = "POSSIBLY_THE_SAME_EVENT"
	twinText     = "Nothing was recorded yet. Other sessions recorded the events in open_events, on the same token or " +
		"entity, after this session had started. When one of them is the same real-world development, call report_event " +
		"again with its event_key in same_as. When none is, repeat this call unchanged: Tank then records a new event."

	unseenSQL = `SELECT e.* FROM tank.events e
WHERE e.lifecycle = 'OPEN' AND EXISTS (SELECT 1 FROM tank.event_items r JOIN tank.agent_sessions s ON s.session_id = @session
    WHERE r.event_id = e.event_id AND r.link = 'ORIGIN' AND s.status = 'OPEN' AND r.created_at >= s.opened_at)
  AND NOT EXISTS (SELECT 1 FROM tank.agent_messages m WHERE m.session_id = @session AND m.kind IN ('INPUT','TOOL_RESULT')
    AND strpos(m.content::text, e.event_id) > 0)
ORDER BY e.known_at, e.event_id COLLATE "C"`
)

func unseenTwins(ctx context.Context, tx store.Tx, g reported) ([]rows.Event, error) {
	if err := store.AdvisoryLock(ctx, tx, newEventLock); err != nil {
		return nil, err
	}
	unseen, err := store.Collect[rows.Event](ctx, tx, unseenSQL, pgx.NamedArgs{"session": g.call.SessionID})
	if err != nil {
		return nil, err
	}
	about := subjects(g.tokens, g.entities)
	return slices.DeleteFunc(unseen, func(event rows.Event) bool {
		other := subjects(eventdom.Mentioned(event), event.Entities)
		return !slices.ContainsFunc(about, func(id string) bool { return slices.Contains(other, id) })
	}), nil
}

func subjects(tokens []string, entities []rows.Entity) []string {
	ids := make([]string, 0, len(tokens)+len(entities))
	for _, token := range tokens {
		ids = append(ids, pytext.CaseFold(token))
	}
	for _, entity := range entities {
		ids = append(ids, pytext.CaseFold(entity.EntityID))
	}
	return ids
}

func possiblyTheSame(twins []rows.Event) record.Record {
	shown := make([]any, len(twins))
	for i, event := range twins {
		shown[i] = record.Record{"event_key": event.EventID, "statement": event.Statement, "class": levelName(event.Class)}
	}
	return record.Record{"accepted": false, "reason": possibleTwin, "error": twinText, "open_events": shown}
}
