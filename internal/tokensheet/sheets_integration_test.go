//go:build integration

package tokensheet_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	alreadyDecided = "This proposal has already been decided"
	wrongMessage   = "Approval must come from the proposal message in Tank Ops"
	staleRevision  = "Stale token-context revision: apply failed; nothing was changed"
	appliedText    = "Applied: " + token
)

func refusedWith(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Fatalf("%v, want %q", err, want)
	}
}

func TestPort_test_token_context_empty_snapshot_and_import(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	if got := w.current(token); got != nil {
		t.Fatalf("%+v", got)
	}
	files, err := w.Files(ctx, w.store, nil)
	must(t, err)
	if text, known := files[token]; len(files) != 22 || !known || text != "" {
		t.Fatal(files)
	}
	if got := w.imported(token, ""); got != nil {
		t.Fatalf("%+v", got)
	}
	first := w.imported(token, "## Fees\nOld facts.\n")
	if *first.Revision != 1 || first.Status != rows.SheetApproved || !first.CreatedAt.Equal(testkit.Now()) {
		t.Fatalf("%+v", first)
	}
	if got := w.current(token); got.Markdown != "## Fees\nOld facts.\n" || got.SheetID != first.SheetID || *got.Reason != "operator-import" {
		t.Fatalf("%+v", got)
	}
	w.clock.Advance(time.Minute)
	again := w.imported(token, "## Fees\nOld facts.\n")
	if again.SheetID != first.SheetID || !again.CreatedAt.Equal(testkit.Now()) || w.count("token_sheets") != 1 {
		t.Fatalf("%+v", again)
	}
}

func TestARunningConversationKeepsTheSheetsItStartedWith(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	w.imported(token, oldText)
	kept, err := w.Revisions(ctx, w.store)
	must(t, err)
	w.imported(token, newText)
	w.imported(aave, "Aave")
	w.execute(`INSERT INTO tank.token_sheets (token_id, revision, base_revision, status, markdown, created_at)
VALUES ('gone:GONE', 1, 0, 'APPROVED', 'x', $1)`, testkit.Now())
	now, err := w.Revisions(ctx, w.store)
	must(t, err)
	if !maps.Equal(kept, map[string]int32{token: 1}) || !maps.Equal(now, map[string]int32{token: 2, aave: 1}) {
		t.Fatal(kept, now)
	}
	before, err := w.Files(ctx, w.store, kept)
	must(t, err)
	after, err := w.Files(ctx, w.store, now)
	must(t, err)
	if before[token] != oldText || before[aave] != "" || after[token] != newText || after[aave] != "Aave" || len(after) != 22 {
		t.Fatal(before, after)
	}
	_, err = w.Files(ctx, w.store, map[string]int32{token: 9})
	refusedWith(t, err, "Token sheet uniswap:UNI has no revision 9")
}

func TestUnknownTokensAndBadTextsAreRefused(t *testing.T) {
	w := newWorld(t)
	ctx := testkit.Context(t)
	_, err := w.Current(ctx, w.store, "none:NONE")
	refusedWith(t, err, "Unknown registry token")
	_, err = w.Import(ctx, "none:NONE", "x", testkit.Now())
	refusedWith(t, err, "Unknown registry token")
	_, err = w.Import(ctx, token, "a\x00", testkit.Now())
	refusedWith(t, err, "Token context cannot contain NUL")
	if n := w.count("token_sheets"); n != 0 {
		t.Fatal(n)
	}
}

func TestTwoImportsAtOnceBothGetARevision(t *testing.T) {
	w := newWorld(t)
	texts := []string{"A", "B"}
	failures := make(chan error, len(texts))
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO tank.token_sheets
(token_id, revision, base_revision, status, markdown, created_at) VALUES ($1, 1, 0, 'APPROVED', 'First', $2)`,
			token, testkit.Now()); err != nil {
			return err
		}
		for _, text := range texts {
			go func() {
				_, err := w.Import(testkit.Context(t), token, text, testkit.Now())
				failures <- err
			}()
		}
		testkit.Eventually(t, 10*time.Second, w.waiting(2))
		return nil
	}))
	for range texts {
		must(t, <-failures)
	}
	if got := w.current(token); *got.Revision != 3 || w.count("token_sheets") != 3 {
		t.Fatalf("%+v", got)
	}
}

func TestPort_test_edit_replaces_stale_facts_only_after_approval(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	id := w.proposed(newText, 0)
	if text, applied := w.decided(id, opsChat, 100); applied || text != wrongMessage {
		t.Fatal(text)
	}
	other := w.proposed("## Fees\nOther.\n", 101)
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tank.telegram_messages SET message_id = 100, status = 'SENT' WHERE sheet_id = $1`, id)
		return err
	}))
	for _, wrong := range [][2]int64{{opsChat, 101}, {-100, 100}, {opsChat, 7}} {
		if text, applied := w.decided(id, wrong[0], wrong[1]); applied || text != wrongMessage {
			t.Fatal(text)
		}
	}
	if w.current(token).Markdown != oldText || w.sheet(id).Status != rows.SheetProposed {
		t.Fatal("changed without an approval")
	}
	w.clock.Advance(time.Hour)
	if text, applied := w.decided(id, opsChat, 100); !applied || text != appliedText {
		t.Fatal(text)
	}
	got := w.current(token)
	if got.SheetID != id || got.Markdown != newText || *got.Revision != 2 || *got.DecidedBy != admin ||
		!got.DecidedAt.Equal(testkit.Now().Add(time.Hour)) {
		t.Fatalf("%+v", got)
	}
	if text, applied := w.decided(id, opsChat, 100); applied || text != alreadyDecided {
		t.Fatal(text)
	}
	if text, applied := w.decided(other+1, opsChat, 100); applied || text != "Token-context proposal not found" {
		t.Fatal(text)
	}
}

func TestPort_test_stale_proposal_is_rejected_without_partial_write(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	first, second := w.proposed("## Fees\nNew A.\n", 1), w.proposed("## Fees\nNew B.\n", 2)
	w.decided(first, opsChat, 1)
	if text, applied := w.decided(second, opsChat, 2); applied || text != staleRevision {
		t.Fatal(text)
	}
	if w.current(token).Markdown != "## Fees\nNew A.\n" || w.sheet(second).Status != rows.SheetStale {
		t.Fatalf("%+v", w.sheet(second))
	}
	if text, applied := w.decided(second, opsChat, 2); applied || text != alreadyDecided {
		t.Fatal(text)
	}
}

func TestAProposalForATokenThatLeftTheRegistryIsNotApplied(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	id := w.proposed(newText, 1)
	w.execute(`UPDATE tank.token_sheets SET revision = 2, status = 'APPROVED' WHERE sheet_id = $1`, id)
	w.execute(`WITH gone AS (INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, created_at)
VALUES ('gone:GONE', 0, 'PROPOSED', 'x', $1) RETURNING sheet_id)
UPDATE tank.telegram_messages SET sheet_id = gone.sheet_id FROM gone`, testkit.Now())
	if text, applied := w.decided(id+1, opsChat, 1); applied || text != "Unknown registry token" {
		t.Fatal(text)
	}
	if got := w.sheet(id + 1); got.Status != rows.SheetProposed {
		t.Fatalf("%+v", got)
	}
}

func TestAnImportMakesAProposalStale(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	id := w.proposed(newText, 1)
	w.imported(token, "## Fees\nImported.\n")
	if text, applied := w.decided(id, opsChat, 1); applied || text != staleRevision {
		t.Fatal(text)
	}
	if got := w.current(token).Markdown; got != "## Fees\nImported.\n" {
		t.Fatal(got)
	}
}

type answer struct {
	text    string
	applied bool
	err     error
}

func (w *world) click(clicks chan<- answer, id, messageID int64) {
	text, applied, err := w.Decide(testkit.Context(w.t), id, opsChat, messageID, admin)
	clicks <- answer{text, applied, err}
}

func (w *world) bothAnswers(clicks <-chan answer, loser string) {
	w.t.Helper()
	applied, refused := 0, 0
	for range 2 {
		got := <-clicks
		must(w.t, got.err)
		switch {
		case got.applied && got.text == appliedText:
			applied++
		case !got.applied && got.text == loser:
			refused++
		default:
			w.t.Fatalf("%+v", got)
		}
	}
	if applied != 1 || refused != 1 {
		w.t.Fatal(applied, refused)
	}
}

func TestTwoClicksOnOneProposalApplyItOnce(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	id := w.proposed(newText, 1)
	clicks := make(chan answer, 2)
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, `SELECT 1 FROM tank.token_sheets WHERE sheet_id = $1 FOR UPDATE`, id)
		go w.click(clicks, id, 1)
		go w.click(clicks, id, 1)
		testkit.Eventually(t, 10*time.Second, w.waiting(2))
		return err
	}))
	w.bothAnswers(clicks, alreadyDecided)
	if got := *w.current(token).Revision; got != 2 {
		t.Fatal(got)
	}
}

func TestTwoApprovalsAgainstOneBaseLeaveOneWinner(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	first, second := w.proposed("## Fees\nNew A.\n", 1), w.proposed("## Fees\nNew B.\n", 2)
	clicks := make(chan answer, 2)
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, `SELECT 1 FROM tank.token_sheets WHERE sheet_id = ANY($1) FOR UPDATE`, []int64{first, second})
		go w.click(clicks, first, 1)
		go w.click(clicks, second, 2)
		testkit.Eventually(t, 10*time.Second, w.waiting(2))
		return err
	}))
	w.bothAnswers(clicks, staleRevision)
	states := map[rows.SheetStatus]int{w.sheet(first).Status: 1}
	states[w.sheet(second).Status]++
	if states[rows.SheetApproved] != 1 || states[rows.SheetStale] != 1 {
		t.Fatal(states)
	}
}

func TestAnApprovalThatWaitedForAnotherOneIsStale(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	first, second := w.proposed("## Fees\nNew A.\n", 1), w.proposed("## Fees\nNew B.\n", 2)
	clicks := make(chan answer, 1)
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tank.token_sheets SET status = 'APPROVED', revision = 2, decided_at = $2
WHERE sheet_id = $1`, first, testkit.Now())
		go w.click(clicks, second, 2)
		testkit.Eventually(t, 10*time.Second, w.waiting(1))
		return err
	}))
	if got := <-clicks; got.err != nil || got.applied || got.text != staleRevision {
		t.Fatalf("%+v", got)
	}
	if got := w.sheet(second); got.Status != rows.SheetStale || *got.DecidedBy != admin {
		t.Fatalf("%+v", got)
	}
}
