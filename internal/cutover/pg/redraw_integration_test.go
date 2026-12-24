//go:build integration

package pg

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const waitingProgress = `INSERT INTO out.ops_notices SELECT (jsonb_populate_record(n, jsonb_build_object('storage_key', 'progress_open',
  'notice_id', 'progress_open', 'subject_id', 'ITM-SEED-open',
  'document', n.document || '{"notice_id": "progress_open", "subject_id": "ITM-SEED-open"}'))).*
FROM out.ops_notices n WHERE n.notice_id = 'progress_seed_queued'`

const itemCards = `SELECT dedup_key || ' ' || status || ' ' || coalesce(message_id::text, '-') || ' ' || sent_rev || '/' || wanted_rev
FROM tank.telegram_messages WHERE dedup_key IN ('item:ITM-SEED-open', 'item:ITM-SEED-noevent', 'item:ITM-SEED-queued') ORDER BY 1`

func TestAnOpsCardThatWaitsForItsRedrawIsRedrawn(t *testing.T) {
	c, _, admin := opened(t)
	patch(t, admin, waitingProgress)
	patch(t, admin, `INSERT INTO ops.jobs SELECT (jsonb_populate_record(j, jsonb_build_object('storage_key', 'JOB-open', 'job_id', 'JOB-open',
  'idem_key', 'progress_open', 'document', jsonb_set(j.document, '{payload,notice_id}', '"progress_open"') || '{"job_id": "JOB-open", "idem_key": "progress_open"}'))).*
FROM ops.jobs j WHERE j.document #>> '{payload,notice_id}' = 'progress_seed_queued'`)
	convert(t, c)
	same(t, admin, itemCards, "item:ITM-SEED-noevent SENT 802 1/1|item:ITM-SEED-open PENDING 801 1/2|item:ITM-SEED-queued PENDING - 0/1")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}

func TestTheWayBackKnowsTheOpsCardsOfTheNewVersion(t *testing.T) {
	c, s, admin := converted(t)
	at := c.Now.Add(time.Minute)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		card, err := messageBy(ctx, tx, "item:ITM-SEED-queued")
		if err != nil {
			return err
		}
		_, _, err = telegramdb.SetSent(ctx, tx, card.ID, 5200, 1, at)
		return err
	})
	const stored = `SELECT storage_key || ' ' || message_ref || ' ' || (document ->> 'message_ref') || ' ' || (document ->> 'updated_at')
FROM out.ops_cards WHERE item_id LIKE 'ITM-SEED-%' AND chat_id = '-1002' ORDER BY item_id`
	before := texts(t, admin, stored)
	for _, want := range []int{1, 0} {
		result, err := c.Back(testkit.Context(t), at.Add(time.Hour))
		if err != nil || result.OpsCards != want {
			t.Errorf("%d cards, want %d, %v", result.OpsCards, want, err)
		}
	}
	after := texts(t, admin, stored)
	if len(before) != 2 || len(after) != 3 || after[0] != before[0] || after[1] != before[1] ||
		after[2] != "a5ee6585aeee10fd4f773cccdd909e80f4d174d22bb90875d7efb13b4d5a8cb7 5200 5200 2026-12-24T01:41:00Z" {
		t.Errorf("%q became %q", before, after)
	}
}

func TestASecondCutoverAfterTheWayBackRepeatsNothing(t *testing.T) {
	c, s, admin := converted(t)
	work(t, s)
	at := c.Now.Add(time.Minute)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		card, err := messageBy(ctx, tx, "item:ITM-SEED-queued")
		if err != nil {
			return err
		}
		_, _, err = telegramdb.SetSent(ctx, tx, card.ID, 5200, 1, at)
		return err
	})
	const waiting = `SELECT dedup_key FROM tank.telegram_messages WHERE direction = 'OUT' AND status = 'PENDING' AND kind IN ('CARD', 'ITEM', 'NOTICE') ORDER BY 1`
	left := texts(t, admin, waiting)
	if _, err := c.Back(testkit.Context(t), at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	empty(t, admin)
	c.Now = c.Now.Add(2 * time.Hour)
	convert(t, c)
	if again := texts(t, admin, waiting); !slices.Equal(again, left) {
		t.Errorf("waiting after the second cutover %q, before the way back %q", again, left)
	}
	same(t, admin, `SELECT dedup_key || ' ' || status || ' ' || message_id FROM tank.telegram_messages
WHERE dedup_key IN ('card:EVT-SEED-open:3', 'item:ITM-SEED-queued') ORDER BY 1`, "card:EVT-SEED-open:3 SENT 5000|item:ITM-SEED-queued SENT 5200")
	same(t, admin, `SELECT q.dedup_key || ' ' || q.status || ' ' || count(a.id) FROM tank.telegram_messages q
LEFT JOIN tank.telegram_messages a ON a.kind = 'ANSWER' AND a.status = 'PENDING' AND a.content ->> 'question' = q.id::text
WHERE q.dedup_key IN ('in:77:10', 'in:77:20', 'in:77:23') GROUP BY q.id ORDER BY q.dedup_key`,
		"in:77:10 HANDLED 0|in:77:20 HANDLED 0|in:77:23 HANDLED 0")
	if found := faults(t, c); len(found) > 0 {
		t.Errorf("%+v", found)
	}
}
