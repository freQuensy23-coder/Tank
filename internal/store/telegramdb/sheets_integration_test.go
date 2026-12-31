//go:build integration

package telegramdb_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func addSheet(t *testing.T, s *store.Store, sheet rows.Sheet) int64 {
	t.Helper()
	var id int64
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		id, err = telegramdb.AddSheet(ctx, tx, sheet)
		return err
	})
	return id
}

func propose(t *testing.T, s *store.Store, token string, base int32, markdown string) int64 {
	t.Helper()
	return addSheet(t, s, rows.Sheet{TokenID: token, BaseRevision: base, Status: rows.SheetProposed, Markdown: markdown, CreatedAt: now})
}

func decide(t *testing.T, s *store.Store, id int64, to rows.SheetStatus) (*rows.Sheet, error) {
	t.Helper()
	var sheet *rows.Sheet
	err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) (err error) {
		sheet, err = telegramdb.DecideSheet(ctx, tx, id, to, 42, now)
		return err
	})
	return sheet, err
}

func TestSheetsAreWrittenAndReadBack(t *testing.T) {
	s, ctx := prepared(t), testkit.Context(t)
	imported := rows.Sheet{
		TokenID: "aave", Revision: ptr(int32(7)), BaseRevision: 6, Status: rows.SheetApproved, Markdown: "# v\x007", Reason: ptr("im\x00port"),
		EventID: ptr("E1"), EvidenceURLs: []string{"https://a\x00/1"}, CreatedAt: now, DecidedAt: &now, DecidedBy: ptr(int64(42)),
	}
	imported.SheetID = addSheet(t, s, imported)
	imported.Markdown, imported.Reason, imported.EvidenceURLs = "# v7", ptr("import"), []string{"https://a/1"}
	current, err := telegramdb.CurrentSheet(ctx, s, "aave")
	must(t, err)
	if !reflect.DeepEqual(*current, imported) {
		t.Fatalf("got  %+v\nwant %+v", *current, imported)
	}
	next, err := decide(t, s, propose(t, s, "aave", 7, "# v8"), rows.SheetApproved)
	must(t, err)
	if *next.Revision != 8 || next.Status != rows.SheetApproved || *next.DecidedBy != 42 || !next.DecidedAt.Equal(now) || len(next.EvidenceURLs) != 0 {
		t.Fatalf("%+v", next)
	}
	propose(t, s, "aave", 8, "# waits")
	propose(t, s, "uniswap", 0, "# waits")
	current, err = telegramdb.CurrentSheet(ctx, s, "aave")
	must(t, err)
	equal(t, current.Markdown, "# v8")
	revisions, err := telegramdb.CurrentRevisions(ctx, s)
	must(t, err)
	if !reflect.DeepEqual(revisions, map[string]int32{"aave": 8}) {
		t.Fatalf("%v", revisions)
	}
	old, err := telegramdb.SheetAt(ctx, s, "aave", 7)
	must(t, err)
	equal(t, old.Markdown, "# v7")
	for _, find := range []func() (*rows.Sheet, error){
		func() (*rows.Sheet, error) { return telegramdb.SheetAt(ctx, s, "aave", 9) },
		func() (*rows.Sheet, error) { return telegramdb.CurrentSheet(ctx, s, "uniswap") },
	} {
		if sheet, err := find(); err != nil || sheet != nil {
			t.Fatalf("%v %v", sheet, err)
		}
	}
}

func TestAStaleProposalIsRefused(t *testing.T) {
	s := prepared(t)
	first, rival := propose(t, s, "aave", 0, "# v1"), propose(t, s, "aave", 0, "# rival")
	approved, err := decide(t, s, first, rows.SheetApproved)
	must(t, err)
	equal(t, *approved.Revision, 1)
	for _, to := range []rows.SheetStatus{rows.SheetApproved, rows.SheetStale} {
		if again, err := decide(t, s, first, to); err != nil || again != nil {
			t.Fatalf("decided twice: %v %v", again, err)
		}
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		sheet, err := telegramdb.DecideSheet(ctx, tx, rival, rows.SheetApproved, 42, now)
		if sheet != nil || !errors.Is(err, telegramdb.ErrStaleSheet) || err.Error() != "Stale token-context revision: apply failed; nothing was changed" {
			t.Fatalf("%v %v", sheet, err)
		}
		stale, err := telegramdb.DecideSheet(ctx, tx, rival, rows.SheetStale, 0, now)
		must(t, err)
		if stale.Status != rows.SheetStale || stale.Revision != nil || stale.DecidedBy != nil || !stale.DecidedAt.Equal(now) {
			t.Fatalf("%+v", stale)
		}
		return nil
	})
	if none, err := decide(t, s, rival+1, rows.SheetApproved); err != nil || none != nil {
		t.Fatalf("%v %v", none, err)
	}
	refused(t, s, "UniqueViolation", "token_sheets_revision_idx", func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE tank.token_sheets SET status = 'APPROVED', revision = base_revision + 1 WHERE sheet_id = $1", rival)
		return err
	})
	refused(t, s, "CheckViolation", "token_sheets_revision_check", func(ctx context.Context, tx store.Tx) error {
		_, err := telegramdb.AddSheet(ctx, tx, rows.Sheet{TokenID: "x", Revision: ptr(int32(5)), Status: rows.SheetApproved, CreatedAt: now})
		return err
	})
}

func approveTogether(t *testing.T, s *store.Store, first, second int64) (*rows.Sheet, error) {
	t.Helper()
	var sheet *rows.Sheet
	var refusal error
	done := make(chan error, 1)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		won, err := telegramdb.DecideSheet(ctx, tx, first, rows.SheetApproved, 1, now)
		must(t, err)
		equal(t, *won.Revision, 1)
		go func() {
			done <- s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				sheet, refusal = telegramdb.DecideSheet(ctx, tx, second, rows.SheetApproved, 2, now)
				if !errors.Is(refusal, telegramdb.ErrStaleSheet) {
					return refusal
				}
				_, err := telegramdb.DecideSheet(ctx, tx, second, rows.SheetStale, 2, now)
				return err
			})
		}()
		waitForLock(t, s)
		return nil
	})
	must(t, <-done)
	return sheet, refusal
}

func TestTwoClicksApproveOneSheetOnce(t *testing.T) {
	s := prepared(t)
	id := propose(t, s, "aave", 0, "# v1")
	if sheet, err := approveTogether(t, s, id, id); err != nil || sheet != nil {
		t.Fatalf("%v %v", sheet, err)
	}
}

func TestTheDatabaseRefusesASecondApprovalOfOneBase(t *testing.T) {
	s, ctx := prepared(t), testkit.Context(t)
	first, rival := propose(t, s, "aave", 0, "# v1"), propose(t, s, "aave", 0, "# rival")
	if sheet, err := approveTogether(t, s, first, rival); sheet != nil || !errors.Is(err, telegramdb.ErrStaleSheet) {
		t.Fatalf("%v %v", sheet, err)
	}
	current, err := telegramdb.CurrentSheet(ctx, s, "aave")
	must(t, err)
	equal(t, current.SheetID, first)
	status, _, err := store.One[string](ctx, s, "SELECT string_agg(status, ' ' ORDER BY sheet_id) FROM tank.token_sheets", nil)
	must(t, err)
	equal(t, status, "APPROVED STALE")
}
