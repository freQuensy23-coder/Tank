//go:build integration

package pg

import (
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestImportedConversationsKeepTheirItems(t *testing.T) {
	c, _, admin := converted(t)
	ctx := testkit.Context(t)
	if items, err := c.Resume(ctx); err != nil || len(items) != 0 {
		t.Fatalf("without an import: %v %v", items, err)
	}
	olddb.Exec(t, admin, `INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, priority, content, created_at) VALUES ('sesn_seed_newer', 1, 'INPUT', 'item:seen', 2, '{"payload": {}}', now())`)
	if len(faults(t, c)) == 0 {
		t.Error("an imported conversation whose item starts again is not reported")
	}
	items, err := c.Resume(ctx)
	if err != nil || !slices.Equal(items, []string{"ITM-SEED-unfinished"}) {
		t.Fatalf("%v %v", items, err)
	}
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
	got := texts(t, admin, `SELECT i.status || ' ' || i.session_id || ' ' || s.reminders_sent || ' ' || (m.content #>> '{payload,item_id}')
FROM tank.items i JOIN tank.agent_sessions s USING (session_id) JOIN tank.agent_messages m ON m.session_id = s.session_id AND m.dedup_key LIKE 'reminder:%'
WHERE i.item_id = 'ITM-SEED-unfinished'`)
	if !slices.Equal(got, []string{"WITH_AGENT sesn_seed_newer 1 ITM-SEED-unfinished"}) {
		t.Errorf("%q", got)
	}
	if again, err := c.Resume(ctx); err != nil || len(again) != 0 {
		t.Errorf("a second run changed %v, %v", again, err)
	}
}
