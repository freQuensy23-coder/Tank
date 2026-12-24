package pg

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const incompleteSupply = "INCOMPLETE"

var (
	finishedBackfills = []string{"COMPLETE", "PARTIAL", "FAILED"}
	supplyFields      = []string{"balances", "coverage_errors", "unsupported_venues"}
)

func (p *plan) planCapture() error {
	runs := map[string]record.Record{}
	for _, run := range p.old.backfills {
		runs[itemKey(record.Str(run, "event_id"), record.Str(run, "token_id"))] = run
	}
	for _, old := range p.old.hot {
		eventID, token := record.Str(old, "event_id"), record.Str(old, "token_id")
		event := p.event(eventID)
		if event == nil {
			p.refuse("mkt.hot_tokens", eventID+":"+token, "event "+eventID+" does not exist")
			continue
		}
		run := runs[itemKey(eventID, token)]
		since, anchor := moment(old, "since"), moment(run, "anchor")
		if since == nil {
			since = &p.Now
		}
		if anchor == nil {
			anchor = event.PublicAt
		}
		if anchor == nil {
			anchor = &event.KnownAt
		}
		row := rows.Target{
			EventID: eventID, TokenID: token, Priority: int16(number(old, "priority")), ActiveFrom: *since,
			ExpiresAt: moment(old, "expires_at"), Anchor: *anchor, BackfillStatus: rows.BackfillPending,
		}
		if status := record.Str(run, "status"); slices.Contains(finishedBackfills, status) {
			row.BackfillStatus, row.BackfillReason = rows.BackfillStatus(status), text(run, "reason")
			if row.BackfillFinishedAt = firstMoment(run, "finished_at", "started_at"); row.BackfillFinishedAt == nil {
				row.BackfillFinishedAt = &p.Now
			}
		}
		p.targets = append(p.targets, row)
	}
	return nil
}

func (p *plan) planSupply() error {
	taken := map[string]bool{}
	for _, old := range p.old.supply {
		token, at := record.Str(old, "token_id"), moment(old, "ts")
		if token == "" || at == nil {
			p.refuse("mkt.supply_obs", record.Str(old, storedKey), "token_id or ts is missing")
			continue
		}
		key := itemKey(token, record.Str(old, "ts"))
		if taken[key] {
			p.leave("mkt.supply_obs", record.Str(old, storedKey), "another row has the same token and time")
			continue
		}
		taken[key] = true
		row := rows.SupplyObs{TokenID: token, Kind: rows.SupplyInventory, TS: *at, Payload: record.Record{}}
		for _, name := range supplyFields {
			if old[name] != nil {
				row.Payload[name] = old[name]
			}
		}
		if available, _ := record.Bool(old, "available"); !available {
			row.Reason = ptr(textOr(old, "reason", incompleteSupply))
		}
		p.supply = append(p.supply, row)
	}
	return nil
}
