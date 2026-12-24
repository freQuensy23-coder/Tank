package pg

import (
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	mostCaption  = 240
	openProposal = "PENDING"
)

var emptySheet = record.SHA256Bytes(nil)

func (p *plan) planSheets() error {
	current := map[string]record.Record{}
	for _, old := range p.old.sheets {
		token, at := record.Str(old, "token_id"), firstMoment(old, "updated_at")
		if at == nil {
			p.refuse("reg.token_context", token, "updated_at is missing")
			continue
		}
		current[token] = old
		p.sheets = append(p.sheets, plannedSheet{row: rows.Sheet{
			TokenID: token, Revision: ptr(int32(firstRevision)), Status: rows.SheetApproved, Markdown: record.Str(old, "markdown"),
			Reason: text(old, "updated_by"), FactIDs: []string{}, CreatedAt: *at, DecidedAt: at,
		}})
	}
	for _, old := range p.old.proposals {
		if record.Str(old, "status") != openProposal {
			p.leaveMany("reg.token_context_proposals", "the proposal is decided")
			continue
		}
		id, token, at := record.Str(old, "proposal_id"), record.Str(old, "token_id"), moment(old, "created_at")
		if at == nil {
			p.refuse("reg.token_context_proposals", id, "created_at is missing")
			continue
		}
		row := rows.Sheet{
			TokenID: token, Status: rows.SheetProposed, Markdown: record.Str(old, "updated_markdown"), Reason: text(old, "reason"),
			EventID: p.eventRef(record.Str(old, "event_id")), FactIDs: list(record.Strings(old, "claim_ids")), CreatedAt: *at,
		}
		base := emptySheet
		if sheet := current[token]; sheet != nil {
			row.BaseRevision, base = firstRevision, record.Str(sheet, "revision")
		}
		planned := plannedSheet{row: row, proposalID: id, caption: cutRunes(record.Str(old, "reason"), mostCaption)}
		if record.Str(old, "base_revision") != base {
			planned.row.Status, planned.row.DecidedAt = rows.SheetStale, ptr(p.Now)
			p.leave("reg.token_context_proposals", id, "the sheet has changed since; the proposal becomes STALE")
		} else if p.opsChat == 0 {
			p.refuse("reg.token_context_proposals", id, "there is no Ops chat to ask in")
			continue
		}
		p.sheets = append(p.sheets, planned)
	}
	return nil
}
