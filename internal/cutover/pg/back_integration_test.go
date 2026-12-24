//go:build integration

package pg

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	goCard   = "sendRichMessage"
	goAnswer = "Bold answer"
	goSheet  = "Fresh proposal."
)

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	if err := s.InTx(testkit.Context(t), fn); err != nil {
		t.Fatal(err)
	}
}

func messageBy(ctx context.Context, tx store.Tx, key string) (*rows.TelegramMessage, error) {
	message, err := telegramdb.ByKey(ctx, tx, key)
	if err == nil && message == nil {
		err = errors.New("no message " + key)
	}
	return message, err
}

func work(t *testing.T, s *store.Store) {
	t.Helper()
	now := olddb.Now().Add(10 * time.Minute)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		asked, err := messageBy(ctx, tx, "in:77:23")
		if err != nil {
			return err
		}
		proposal, _, err := store.One[string](ctx, tx, `SELECT dedup_key FROM tank.telegram_messages WHERE kind = 'SHEET_PROPOSAL'`, nil)
		if err != nil {
			return err
		}
		for i, key := range []string{
			"card:EVT-SEED-open:3", "answer:" + strconv.FormatInt(asked.ID, 10) + ":0", proposal, "stall:20261224T0115",
		} {
			message, err := messageBy(ctx, tx, key)
			if err != nil {
				return err
			}
			if _, _, err := telegramdb.SetSent(ctx, tx, message.ID, int64(5000+i), 1, now); err != nil {
				return err
			}
		}
		question, err := messageBy(ctx, tx, "in:77:20")
		if err != nil {
			return err
		}
		id, _, err := telegramdb.Enqueue(ctx, tx, rows.TelegramMessage{
			Direction: rows.Out, Kind: rows.TelegramAnswer, DedupKey: rows.TelegramKeyAnswer(question.ID, 0), ChatID: 77,
			ReplyTo: question.MessageID, NextAttemptAt: now, CreatedAt: now,
			Content: []byte(`{"text": "Answered by Go", "entities": [], "question": ` + strconv.FormatInt(question.ID, 10) + `, "part": 0, "parts": 1}`),
		})
		if err != nil {
			return err
		}
		if _, _, err := telegramdb.SetSent(ctx, tx, id, 5100, 1, now); err != nil {
			return err
		}
		fresh, err := messageBy(ctx, tx, "in:77:10")
		if err != nil {
			return err
		}
		if _, err := telegramdb.SetIncoming(ctx, tx, fresh.ID, rows.TelegramHandled, nil, nil, nil, ""); err != nil {
			return err
		}
		_, err = eventsdb.CloseCall(ctx, tx, "EVT-SEED-open", "ethereum:ETH", "EXIT", now)
		return err
	})
}

func TestBackSettlesTheOldSideOnce(t *testing.T) {
	c, s, admin := converted(t)
	work(t, s)
	olddb.Exec(t, admin, `CREATE TEMP TABLE copied AS SELECT * FROM tank.events WHERE event_id = 'EVT-SEED-open'`)
	olddb.Exec(t, admin, `UPDATE copied SET event_id = 'EVT-NEW'`)
	olddb.Exec(t, admin, `INSERT INTO tank.events SELECT * FROM copied`)
	olddb.Exec(t, admin, `CREATE TEMP TABLE called AS SELECT * FROM tank.calls WHERE call_id = 'CAL-SEED-expired'`)
	olddb.Exec(t, admin, `UPDATE called SET call_id = 'CAL-NEW', closed_at = NULL, closed_by = NULL`)
	olddb.Exec(t, admin, `INSERT INTO tank.calls SELECT * FROM called`)
	olddb.Exec(t, admin, `CREATE TEMP TABLE carded AS SELECT * FROM tank.cards WHERE event_id = 'EVT-SEED-open' AND version = 3`)
	olddb.Exec(t, admin, `UPDATE carded SET version = 4`)
	olddb.Exec(t, admin, `INSERT INTO tank.cards SELECT * FROM carded`)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		sheet, _, err := store.One[int64](ctx, tx, `SELECT sheet_id FROM tank.token_sheets WHERE status = 'PROPOSED'`, nil)
		if err != nil {
			return err
		}
		_, err = telegramdb.DecideSheet(ctx, tx, sheet, rows.SheetApproved, 9, c.Now)
		return err
	})
	at := c.Now.Add(time.Hour)
	killed := errors.New("killed")
	c.after = func(step string) error {
		if step == "back" {
			return killed
		}
		return nil
	}
	before := contents(t, admin, "ops.jobs", "\"out\".deliveries", "\"out\".user_questions", "ops.telegram_messages")
	if _, err := c.Back(testkit.Context(t), at); !errors.Is(err, killed) {
		t.Fatal(err)
	}
	if after := contents(t, admin, "ops.jobs", "\"out\".deliveries", "\"out\".user_questions", "ops.telegram_messages"); after != before {
		t.Fatalf("a stopped way back left changes: %s", firstDifference(before, after))
	}
	c.after = nil
	result, err := c.Back(testkit.Context(t), at)
	if err != nil {
		t.Fatal(err)
	}
	if result.JobsDone != 8 || result.Deliveries != 1 || result.Incoming != 2 || result.Questions != 2 {
		t.Errorf("%+v", result)
	}
	if len(result.ClosedCalls) != 1 || result.ClosedCalls[0].ID != "CAL-SEED-open" || len(result.OpenCalls) != 1 || result.OpenCalls[0].ID != "CAL-NEW" {
		t.Errorf("calls: %+v %+v", result.OpenCalls, result.ClosedCalls)
	}
	if len(result.Events) != 1 || result.Events[0].ID != "EVT-NEW" || len(result.Unanswered) != 1 || result.Unanswered[0].ID != "in:77:10" {
		t.Errorf("%+v %+v", result.Events, result.Unanswered)
	}
	if len(result.Cards) != 1 || result.Cards[0].ID != "EVT-SEED-open:4" || len(result.DecidedSheets) != 1 {
		t.Errorf("%+v %+v", result.Cards, result.DecidedSheets)
	}
	for _, one := range []struct{ name, sql, want string }{
		{"jobs", `SELECT coalesce(document #>> '{payload,alert_id}', document #>> '{payload,notice_id}', document ->> 'type') FROM ops.jobs WHERE status = 'DONE' AND document ->> 'finished_at' = '2026-12-24T02:40:00.000000Z' AND finished_at = '2026-12-24T02:40:00Z' ORDER BY 1`,
			`ALR-01MAJSYW1CP5M2CYDPYNJ97CGV|ALR-01MAJSYW1CP5M2CYDPYNJ97CGV|ALR-SEED-open|ALR-SEED-open|TELEGRAM_ANSWER|agent_stall_20261224T0115|token-context-` + texts(t, admin, `SELECT document ->> 'proposal_id' FROM reg.token_context_proposals WHERE document ->> 'reason' = 'Fresh proposal.' AND document ->> 'status' = 'PENDING'`)[0] + `|AGENT_MESSAGE`},
		{"delivery", `SELECT alert_id || ' ' || version || ' ' || status || ' ' || message_ref || ' ' || channel || ' ' || to_char((document ->> 'sent_at')::timestamptz AT TIME ZONE 'UTC', 'HH24:MI') FROM "out".deliveries WHERE document ->> 'message_ref' LIKE '50%' AND alert_id = 'ALR-SEED-open' AND version = 3`,
			`ALR-SEED-open 3 SENT 5000 telegram:alerts 01:50`},
		{"questions", `SELECT status || ' ' || coalesce(document ->> 'answer_text', '-') FROM "out".user_questions WHERE document ->> 'delivered_at' LIKE '2026-12-24T02:40:00%' ORDER BY 1`,
			`DELIVERED **Bold** answer|DELIVERED Answered by Go`},
		{"incoming", `SELECT status || ' ' || (document ->> 'reason') FROM ops.telegram_messages WHERE storage_key = '77:10'`, `IGNORED SETTLED_AFTER_CUTOVER`},
	} {
		if got := texts(t, admin, one.sql); !sameSet(got, strings.Split(one.want, "|")) {
			t.Errorf("%s\n got %q\nwant %q", one.name, got, one.want)
		}
	}
	again, err := c.Back(testkit.Context(t), at)
	if err != nil || again.JobsDone != 0 || again.Deliveries != 0 || again.Incoming != 0 {
		t.Errorf("a second way back settled again: %v %+v", err, again)
	}
}

func sameSet(a, b []string) bool {
	count := map[string]int{}
	for _, one := range a {
		count[one]++
	}
	for _, one := range b {
		count[one]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

func TestWorkAfterTheConversionMakesNoDuplicates(t *testing.T) {
	_, s, admin := converted(t)
	now := olddb.Now().Add(time.Minute)
	total := func() string {
		return texts(t, admin, `SELECT (SELECT count(*) FROM tank.telegram_messages) || ' ' || (SELECT count(*) FROM tank.items) || ' ' || (SELECT count(*) FROM tank.agent_messages)`)[0]
	}
	before := total()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		incoming, err := store.Collect[rows.TelegramMessage](ctx, tx, backMessagesSQL, nil)
		if err != nil {
			return err
		}
		for _, message := range incoming {
			if message.Direction != rows.In {
				continue
			}
			message.CreatedAt, message.Status = now, rows.TelegramNew
			if _, inserted, err := telegramdb.Receive(ctx, tx, message); err != nil || inserted {
				t.Errorf("%s was received again: %v", message.DedupKey, err)
			}
		}
		stored, err := store.Collect[rows.Item](ctx, tx, `SELECT * FROM (SELECT item_id, source_id, external_id, feed, url, title, body, content_hash, meta,
  published_at, published_precision, observed_at, status, outcome, duplicate_of, priority, attempts, next_attempt_at, relevance,
  route, scoring_calls, scoring_tokens_in, scoring_tokens_out, scored_at, session_id FROM tank.items) i`, nil)
		if err != nil {
			return err
		}
		for _, item := range stored {
			item.ItemID, item.Status, item.ObservedAt = "ITM-AGAIN-"+item.ItemID, rows.ItemNew, now
			if inserted, err := newsdb.Insert(ctx, tx, item); err != nil || inserted {
				t.Errorf("%s was stored again: %v", item.ItemID, err)
			}
		}
		return telegramdb.Touch(ctx, tx, []string{"ITM-SEED-open", "ITM-SEED-queued"}, -1002, 0, now)
	})
	if after := total(); after != before {
		t.Errorf("%s became %s", before, after)
	}
	got := strings.Join(texts(t, admin, `SELECT dedup_key || ' ' || status || ' ' || coalesce(message_id::text, '-') || ' ' || sent_rev || '/' || wanted_rev FROM tank.telegram_messages WHERE dedup_key IN ('item:ITM-SEED-open', 'item:ITM-SEED-queued') ORDER BY 1`), "|")
	if got != "item:ITM-SEED-open PENDING 801 1/2|item:ITM-SEED-queued PENDING - 0/2" {
		t.Errorf("the ops card is not edited in place: %s", got)
	}
}
