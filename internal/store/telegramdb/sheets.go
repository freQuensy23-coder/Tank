package telegramdb

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

var ErrStaleSheet = fault.Value("Stale token-context revision: apply failed; nothing was changed")

const (
	sheetColumns = `sheet_id, token_id, revision, base_revision, status, markdown, reason, event_id, evidence_urls,
  created_at, decided_at, decided_by`

	currentSheetSQL = `SELECT ` + sheetColumns + ` FROM tank.token_sheets
WHERE token_id = @token AND status = 'APPROVED' ORDER BY revision DESC LIMIT 1`

	currentRevisionsSQL = `SELECT token_id, max(revision) AS revision FROM tank.token_sheets
WHERE status = 'APPROVED' GROUP BY token_id`

	sheetAtSQL = `SELECT ` + sheetColumns + ` FROM tank.token_sheets
WHERE token_id = @token AND revision = @revision AND status = 'APPROVED'`

	addSheetSQL = `INSERT INTO tank.token_sheets (token_id, revision, base_revision, status, markdown, reason, event_id,
  evidence_urls, created_at, decided_at, decided_by)
VALUES (@token, @revision, @base, @status, @markdown, @reason, @event, @evidence, @created, @decided_at, @decided_by)
RETURNING sheet_id`

	approveSheetSQL = `UPDATE tank.token_sheets s SET status = 'APPROVED', revision = s.base_revision + 1,
  decided_at = @now::timestamptz, decided_by = nullif(@by::bigint, 0)
WHERE s.sheet_id = @sheet AND s.status = 'PROPOSED' AND s.base_revision = coalesce((
  SELECT max(c.revision) FROM tank.token_sheets c WHERE c.token_id = s.token_id AND c.status = 'APPROVED'), 0)
RETURNING ` + sheetColumns

	closeSheetSQL = `UPDATE tank.token_sheets SET status = @status, decided_at = @now::timestamptz, decided_by = nullif(@by::bigint, 0)
WHERE sheet_id = @sheet AND status = 'PROPOSED' RETURNING ` + sheetColumns

	stillProposedSQL = `SELECT EXISTS (SELECT 1 FROM tank.token_sheets WHERE sheet_id = @sheet AND status = 'PROPOSED')`
)

func CurrentSheet(ctx context.Context, q store.Querier, tokenID string) (*rows.Sheet, error) {
	return single[rows.Sheet](ctx, q, currentSheetSQL, pgx.NamedArgs{"token": tokenID})
}

func CurrentRevisions(ctx context.Context, q store.Querier) (map[string]int32, error) {
	type current struct {
		TokenID  string
		Revision int32
	}
	found, err := store.Collect[current](ctx, q, currentRevisionsSQL, nil)
	if err != nil {
		return nil, err
	}
	revisions := make(map[string]int32, len(found))
	for _, sheet := range found {
		revisions[sheet.TokenID] = sheet.Revision
	}
	return revisions, nil
}

func SheetAt(ctx context.Context, q store.Querier, tokenID string, revision int32) (*rows.Sheet, error) {
	return single[rows.Sheet](ctx, q, sheetAtSQL, pgx.NamedArgs{"token": tokenID, "revision": revision})
}

func AddSheet(ctx context.Context, tx store.Tx, s rows.Sheet) (sheetID int64, err error) {
	evidence := make([]string, len(s.EvidenceURLs))
	for i, url := range s.EvidenceURLs {
		evidence[i] = store.CleanText(url)
	}
	reason := s.Reason
	if reason != nil {
		clean := store.CleanText(*reason)
		reason = &clean
	}
	sheetID, _, err = store.One[int64](ctx, tx, addSheetSQL, pgx.NamedArgs{
		"token": s.TokenID, "revision": s.Revision, "base": s.BaseRevision, "status": string(s.Status),
		"markdown": store.CleanText(s.Markdown), "reason": reason, "event": s.EventID, "evidence": evidence,
		"created": s.CreatedAt, "decided_at": s.DecidedAt, "decided_by": s.DecidedBy,
	})
	return sheetID, err
}

func DecideSheet(ctx context.Context, tx store.Tx, sheetID int64, to rows.SheetStatus, by int64, now time.Time) (*rows.Sheet, error) {
	args := pgx.NamedArgs{"sheet": sheetID, "status": string(to), "by": by, "now": now}
	if to != rows.SheetApproved {
		return single[rows.Sheet](ctx, tx, closeSheetSQL, args)
	}
	var approved *rows.Sheet
	err := tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		sheet, err := single[rows.Sheet](ctx, tx, approveSheetSQL, args)
		approved = sheet
		return err
	})
	var kinded fault.Kinded
	if errors.As(err, &kinded) && kinded.ErrorKind() == "UniqueViolation" {
		return nil, ErrStaleSheet
	}
	if err != nil || approved != nil {
		return approved, err
	}
	proposed, _, err := store.One[bool](ctx, tx, stillProposedSQL, args)
	if err == nil && proposed {
		return nil, ErrStaleSheet
	}
	return nil, err
}
