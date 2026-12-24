package pg

import (
	"context"
	"slices"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Report struct {
	Refused  []Finding                 `json:"refused"`
	LeftOut  []Finding                 `json:"left_out"`
	Rows     map[string]map[string]int `json:"rows"`
	Inserted map[string]int            `json:"inserted,omitempty"`
}

func (p *plan) report() Report {
	return Report{Refused: findings(p.refused), LeftOut: findings(p.left), Rows: p.counts()}
}

func findings(found []Finding) []Finding {
	if found == nil {
		return []Finding{}
	}
	return found
}

func tally[T any](counts map[string]map[string]int, table string, all []T, state func(T) string) {
	states := map[string]int{}
	for _, one := range all {
		states[state(one)]++
	}
	counts[table] = states
}

func (p *plan) counts() map[string]map[string]int {
	counts := map[string]map[string]int{}
	tally(counts, "feeds", p.feeds, func(rows.Feed) string { return "" })
	tally(counts, "items", p.items, func(i plannedItem) string { return string(i.row.Status) })
	tally(counts, "events", p.events, func(e rows.Event) string { return string(e.Lifecycle) })
	tally(counts, "event_items", p.readings, func(r rows.Reading) string { return string(r.Link) })
	tally(counts, "token_analyses", p.analyses, func(a plannedAnalysis) string {
		return map[bool]string{true: "DECIDED", false: "UNDECIDED"}[a.decision != ""]
	})
	tally(counts, "cards", p.cards, func(c plannedCard) string { return string(c.row.Kind) })
	tally(counts, "calls", p.calls, func(c rows.Call) string {
		if c.ClosedBy == nil {
			return "OPEN"
		}
		return *c.ClosedBy
	})
	tally(counts, "watches", p.watches, func(w rows.Watch) string { return string(w.Kind) + " " + string(w.Status) })
	tally(counts, "agent_sessions", p.sessions, func(s rows.Session) string { return string(s.Status) })
	tally(counts, "agent_messages", p.inputs, func(plannedInput) string { return "WAITING" })
	tally(counts, "token_sheets", p.sheets, func(s plannedSheet) string { return string(s.row.Status) })
	tally(counts, "telegram_messages", p.messages, func(m plannedMessage) string {
		return string(m.row.Kind) + " " + string(m.row.Status)
	})
	for _, sheet := range p.sheets {
		if sheet.row.Status == rows.SheetProposed {
			counts["telegram_messages"][string(rows.TelegramSheetProposal)+" "+string(rows.TelegramPending)]++
		}
	}
	tally(counts, "capture_targets", p.targets, func(t rows.Target) string { return string(t.BackfillStatus) })
	tally(counts, "supply_obs", p.supply, func(s rows.SupplyObs) string { return string(s.Kind) })
	return counts
}

func (c *Converter) rehearse(ctx context.Context, q store.Querier, p *plan) error {
	for chunk := range slices.Chunk(p.items, chunkRows) {
		if _, err := c.fullItems(ctx, q, chunk); err != nil {
			return err
		}
	}
	for chunk := range slices.Chunk(p.analyses, heavyChunk) {
		_, refused, err := fullAnalyses(ctx, q, chunk)
		if err != nil {
			return err
		}
		p.refused = append(p.refused, refused...)
	}
	for chunk := range slices.Chunk(p.cards, heavyChunk) {
		if _, err := p.fullCards(ctx, q, chunk); err != nil {
			return err
		}
	}
	for _, input := range p.inputs {
		if _, err := inputContent(input.payload); err != nil {
			p.refuse("ops.jobs", *input.row.DedupKey, "its content cannot be written")
		}
	}
	return nil
}

func (c *Converter) prepare(ctx context.Context) (p *plan, err error) {
	err = c.snapshot(ctx, func(ctx context.Context, tx store.Tx) error {
		if p, err = c.plan(ctx, tx); err != nil {
			return err
		}
		p.noteDangling()
		return c.rehearse(ctx, tx, p)
	})
	return p, err
}

func (c *Converter) Check(ctx context.Context) (Report, error) {
	p, err := c.prepare(ctx)
	if err != nil {
		return Report{}, err
	}
	return p.report(), nil
}

func (c *Converter) Convert(ctx context.Context) (Report, error) {
	p, err := c.prepare(ctx)
	if err != nil {
		return Report{}, err
	}
	report := p.report()
	if len(p.refused) > 0 {
		return report, refusal(p.refused)
	}
	report.Inserted, err = c.write(ctx, p)
	return report, err
}

func (p *plan) noteDangling() {
	for _, reference := range p.dangling() {
		p.left = append(p.left, Finding{Table: reference.Table, ID: reference.ID, Reason: reference.Reason})
	}
}

func (p *plan) dangling() []Finding {
	var found []Finding
	facts := map[string]bool{}
	for _, reading := range p.readings {
		for _, fact := range reading.Facts {
			facts[fact.ID] = true
		}
	}
	for _, reading := range p.readings {
		for _, fact := range reading.Facts {
			for _, cited := range fact.Evidence {
				if p.item(cited.ItemID) == nil {
					found = append(found, danglingRow("event_items", reading.ReadingID, "item", cited.ItemID))
				}
			}
		}
		for _, contradiction := range reading.Contradictions {
			for _, id := range contradiction.FactIDs {
				if !facts[id] {
					found = append(found, danglingRow("event_items", reading.ReadingID, "fact", id))
				}
			}
		}
	}
	for _, item := range p.items {
		if route := item.row.Route; route != nil && route.EventID != "" && p.event(route.EventID) == nil {
			found = append(found, danglingRow("items", item.row.ItemID, "event", route.EventID))
		}
	}
	for i, sheet := range p.sheets {
		for _, id := range sheet.row.FactIDs {
			if !facts[id] {
				found = append(found, danglingRow("token_sheets", strconv.Itoa(i+1), "fact", id))
			}
		}
	}
	return unique(found)
}

func danglingRow(table, id, kind, to string) Finding {
	return Finding{Table: table, ID: id, Reason: kind + " " + to + " does not exist"}
}

func unique(found []Finding) []Finding {
	seen := map[Finding]bool{}
	return slices.DeleteFunc(found, func(one Finding) bool {
		known := seen[one]
		seen[one] = true
		return known
	})
}

func canonical(value any) string {
	written, err := record.Canonical(value)
	if err != nil {
		return err.Error()
	}
	return written
}
