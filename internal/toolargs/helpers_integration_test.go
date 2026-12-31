//go:build integration

package toolargs_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const session = "SES-1"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func exec(t *testing.T, s *store.Store, sql string, args ...any) {
	t.Helper()
	_, err := s.Exec(testkit.Context(t), sql, args...)
	must(t, err)
}

func world(t *testing.T) *store.Store {
	t.Helper()
	raw, err := os.ReadFile("testdata/world.json")
	must(t, err)
	var all struct {
		Items []struct {
			ItemID     string    `json:"item_id"`
			SourceID   string    `json:"source_id"`
			URL        *string   `json:"url"`
			Title      *string   `json:"title"`
			Text       *string   `json:"text"`
			ObservedAt time.Time `json:"observed_at"`
		}
		Events []struct {
			EventID   string         `json:"event_id"`
			Statement string         `json:"statement"`
			Lifecycle rows.Lifecycle `json:"lifecycle"`
		}
	}
	must(t, json.Unmarshal(raw, &all))
	s := testkit.Postgres(t)
	for _, item := range all.Items {
		exec(t, s, `INSERT INTO tank.items (item_id, source_id, external_id, url, title, body, observed_at, status)
VALUES ($1::text, $2, $1::text, $3, $4, $5, $6, 'EVIDENCE')`,
			item.ItemID, item.SourceID, item.URL, item.Title, item.Text, item.ObservedAt)
	}
	must(t, s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		for _, e := range all.Events {
			event := rows.Event{
				EventID: e.EventID, Statement: e.Statement, Lifecycle: e.Lifecycle, KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
			}
			if e.Lifecycle == rows.LifecycleMerged {
				event.MergedInto = &all.Events[0].EventID
			}
			if err := eventsdb.Create(ctx, tx, event); err != nil {
				return err
			}
		}
		return nil
	}))
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ($1, $2, 'OPEN', now(), now(), '{}', 'm', 'p')`, session, all.Events[0].EventID)
	return s
}
