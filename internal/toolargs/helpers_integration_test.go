//go:build integration

package toolargs_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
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

type claim struct {
	rows.Fact
	ClaimID string `json:"claim_id"`
	EventID string `json:"event_id"`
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
			PublicAt  *time.Time     `json:"public_at"`
		}
		Claims     []claim
		Conditions []struct {
			CondID    string        `json:"cond_id"`
			EventID   string        `json:"event_id"`
			TokenID   string        `json:"token_id"`
			Role      string        `json:"role"`
			HumanText string        `json:"human_text"`
			Expr      record.Record `json:"expr"`
			CreatedAt time.Time     `json:"created_at"`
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
		for i, e := range all.Events {
			event := rows.Event{
				EventID: e.EventID, Statement: e.Statement, Lifecycle: e.Lifecycle, PublicAt: e.PublicAt, Stage: "LIVE",
				Certainty: "HIGH", KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
			}
			if e.Lifecycle == rows.LifecycleMerged {
				event.MergedInto = &all.Events[0].EventID
			}
			reading := rows.Reading{
				ReadingID: "OBS-0000000000000000000000000" + string(rune('1'+i)), EventID: e.EventID,
				ItemID: all.Items[0].ItemID, Link: rows.LinkOrigin, CreatedAt: testkit.Now(),
			}
			for _, c := range all.Claims {
				if c.EventID == e.EventID {
					c.ID = c.ClaimID
					reading.Facts = append(reading.Facts, c.Fact)
				}
			}
			if err := eventsdb.Insert(ctx, tx, event); err != nil {
				return err
			}
			if err := eventsdb.AddReading(ctx, tx, reading); err != nil {
				return err
			}
		}
		for _, c := range all.Conditions {
			if err := eventsdb.AddWatch(ctx, tx, rows.Watch{
				WatchID: c.CondID, EventID: c.EventID, TokenID: &c.TokenID, Kind: rows.WatchMetric, Origin: "DECISION",
				Role: &c.Role, Text: c.HumanText, Expr: c.Expr, Status: rows.WatchArmed, CreatedAt: c.CreatedAt,
				ExpiresAt: testkit.Now(),
			}); err != nil {
				return err
			}
		}
		return nil
	}))
	exec(t, s, `INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ($1, 'OPEN', now(), now(), '{}', 'm', 'p')`, session)
	return s
}
