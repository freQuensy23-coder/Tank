package read

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	pageRows  = 50
	pageBytes = 39_000

	lastActivity = `GREATEST(e.known_at, coalesce(n.given, e.last_news_at))`
)

var openEvents = `SELECT e.event_id, e.statement, e.token_ids, e.entities, e.lifecycle, e.merged_into, e.known_at, e.last_news_at,
	` + lastActivity + ` AS activity, d.send AS last_send
FROM tank.events e
LEFT JOIN LATERAL (
	SELECT max(m.created_at) AS given FROM tank.agent_messages m JOIN tank.agent_sessions x USING (session_id)
	WHERE x.event_id = e.event_id AND m.kind = 'INPUT' AND starts_with(m.dedup_key, 'item:')) n ON true
LEFT JOIN LATERAL (
	` + store.StoryOf("e.event_id") + `SELECT d.send FROM tank.decisions d JOIN story USING (event_id)
	ORDER BY d.created_at DESC, d.decision_id DESC LIMIT 1) d ON true
WHERE e.lifecycle = 'OPEN' AND ` + lastActivity + ` >= @since::timestamptz`

type openEvent struct {
	rows.Event
	Activity  time.Time
	LastSend  *bool
	relevance int
}

func (s *Set) listOpenEvents(
	ctx context.Context, tx store.Tx, _ contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	if args["days"] == nil {
		args["days"] = s.window
	}
	from, err := since(s.clock.Now(), args)
	if err != nil {
		return nil, err
	}
	offset, err := offsetOf(args)
	if err != nil {
		return nil, err
	}
	active, err := store.Collect[openEvent](ctx, tx, openEvents, pgx.NamedArgs{"since": from})
	if err != nil {
		return nil, err
	}
	return s.registry.page(active, args, offset)
}

func offsetOf(args record.Record) (int, error) {
	if !record.Truthy(args["offset"]) {
		return 0, nil
	}
	number, whole := args["offset"].(json.Number)
	offset, err := number.Int64()
	if !whole || err != nil || offset < 0 {
		return 0, fault.Value("offset must be a nonnegative integer")
	}
	return int(offset), nil
}

func (r registry) page(active []openEvent, args record.Record, offset int) (record.Record, error) {
	terms := queryTerms(record.Str(args, "query"))
	ranked := rank(active, r.sides(args), terms)
	first := min(offset, len(ranked))
	shown := []any{}
	for _, e := range ranked[first:min(first+pageRows, len(ranked))] {
		shown = append(shown, e.view(len(terms) > 0))
	}
	result := r.resolution(args, record.Record{
		"total": len(ranked), "offset": offset, "days": args["days"], "events": shown, "next_offset": nil,
	})
	for {
		text, err := record.Canonical(result)
		if err != nil {
			return nil, err
		}
		if len(shown) <= 1 || len(text) <= pageBytes {
			break
		}
		shown = shown[:len(shown)-1]
		result["events"] = shown
	}
	if next := offset + len(shown); next < len(ranked) {
		result["next_offset"] = next
	}
	return result, nil
}

func rank(active []openEvent, sides [][]string, terms []string) []openEvent {
	wanted := make([][]string, len(sides))
	for i, side := range sides {
		for _, id := range side {
			wanted[i] = append(wanted[i], pytext.CaseFold(id))
		}
	}
	var ranked []openEvent
	for _, e := range active {
		e.relevance = relevance(terms, e.Statement)
		if e.concerns(wanted) && (len(terms) == 0 || e.relevance > 0) {
			ranked = append(ranked, e)
		}
	}
	slices.SortFunc(ranked, func(a, b openEvent) int {
		return cmp.Or(
			cmp.Compare(b.relevance, a.relevance), b.Activity.Compare(a.Activity), cmp.Compare(a.EventID, b.EventID))
	})
	return ranked
}

func (e openEvent) concerns(sides [][]string) bool {
	identities := map[string]bool{}
	for _, token := range e.TokenIDs {
		identities[pytext.CaseFold(token)] = true
	}
	for _, entity := range e.Entities {
		identities[pytext.CaseFold(entity.EntityID)] = true
	}
	for _, side := range sides {
		if !slices.ContainsFunc(side, func(id string) bool { return identities[id] }) {
			return false
		}
	}
	return true
}

func (e openEvent) view(ranked bool) record.Record {
	view := eventdom.ShortView(e.Event, e.Activity, e.LastSend)
	if ranked {
		view["relevance"] = e.relevance
	}
	return view
}

func queryTerms(query string) []string {
	var terms []string
	for _, word := range words(query) {
		if !slices.Contains(terms, word) {
			terms = append(terms, word)
		}
	}
	return terms
}

func relevance(terms []string, statement string) int {
	stated, found := words(statement), 0
	for _, term := range terms {
		if slices.ContainsFunc(stated, func(word string) bool { return strings.HasPrefix(word, term) }) {
			found++
		}
	}
	return found
}

func words(text string) []string {
	return strings.FieldsFunc(pytext.CaseFold(text), func(r rune) bool { return !pytext.IsWord(r) })
}
