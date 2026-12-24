//go:build integration

package pipeline

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type goldenItem struct {
	ID, Source, Title, Text, Feed, State string
	Event                                *string
	Age                                  float64
}

type goldenEvent struct {
	ID, Lifecycle, Session string
	Entities, Tokens       []string
	MergedInto             *string `json:"merged_into"`
	OpenedBy               *string `json:"opened_by"`
	Age                    float64
}

type goldenScenario struct {
	Item   goldenItem
	Others []goldenItem
	Events []goldenEvent
	Scores map[string]float64
	Cutoff float64
}

func (w *world) load(s goldenScenario) {
	w.t.Helper()
	ago := func(seconds float64) time.Time {
		return testkit.Now().Add(-time.Duration(seconds*1e6) * time.Microsecond)
	}
	sessions := map[string]string{}
	for _, e := range s.Events {
		lifecycle, session, at := e.Lifecycle, e.Session, ago(e.Age)
		if lifecycle == "TRACKED" {
			lifecycle = "OPEN"
		}
		if session == "FAILED" {
			lifecycle, e.MergedInto = "INVALIDATED", nil
		}
		var closed *time.Time
		if session != "OPEN" {
			closed = &at
		}
		if session == "ENDED" {
			session = "CLOSED"
		}
		entities := []rows.Entity{}
		for _, id := range e.Entities {
			entities = append(entities, rows.Entity{EntityID: id, Role: "SUBJECT"})
		}
		w.exec(`INSERT INTO tank.events (event_id, statement, token_ids, entities, lifecycle, merged_into, stage, stage_verified, certainty, known_at, last_news_at)
VALUES ($1, $1, $2, $3, 'OPEN', NULL, 'ANNOUNCED', false, 'LOW', $4, $4)`, e.ID, e.Tokens, entities, at)
		w.exec(`INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, closed_at, sheet_revisions, model, prompt_version)
VALUES ('s-' || $1::text, $1, $2, $3, $3, $4, '{}', 'm', 'p')`, e.ID, session, at, closed)
		if lifecycle != "OPEN" {
			defer w.lifecycle(e.ID, lifecycle, e.MergedInto)
		}
		if e.OpenedBy != nil {
			sessions[*e.OpenedBy] = "s-" + e.ID
		}
	}
	for _, other := range append(s.Others, s.Item) {
		w.item(other.ID, other.Source, other.Title, from(other.Feed), func(item *rows.Item) {
			item.Body, item.ObservedAt = &other.Text, ago(other.Age)
			if other.State == "" {
				return
			}
			item.Status = map[string]rows.ItemStatus{
				"PENDING": rows.ItemWithAgent, "RUNNING": rows.ItemWithAgent, "FAILED": rows.ItemFailed,
			}[other.State]
			if item.Status == "" {
				item.Status = rows.ItemDone
			}
			item.Route = &rows.Route{Decision: decisionNewSession}
			session := sessions[other.ID]
			if other.Event != nil {
				item.Route = &rows.Route{Decision: decisionAdded, EventID: *other.Event}
				session = "s-" + *other.Event
			}
			if session == "" {
				session = "s-" + other.ID
				w.exec(`INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ($1, 'OPEN', $2, $2, '{}', 'm', 'p')`, session, item.ObservedAt)
			}
			item.SessionID = &session
		})
	}
}

func TestParity_route_item(t *testing.T) {
	w := newWorld(t)
	admin := testkit.Admin(t, w.env.Store)
	for _, c := range golden.Load(t, "testdata/golden/routing.jsonl.gz") {
		var args []goldenScenario
		must(t, json.Unmarshal(c.Args, &args))
		s := args[0]
		_, err := admin.Exec(w.ctx(), `TRUNCATE tank.items, tank.events, tank.agent_sessions, tank.agent_messages CASCADE`)
		must(t, err)
		w.load(s)
		w.scores(s.Scores)
		w.thresholds(fmt.Sprintf("routing_cutoff: %v", s.Cutoff))
		w.settle()
		item := w.get("new")
		got := record.Record{}
		if item.Status == rows.ItemNew {
			got["wait"] = item.NextAttemptAt.Sub(testkit.Now()).Seconds()
			if item.Attempts != 0 {
				t.Errorf("%s: the wait cost an attempt: %v", c.Name, w.state("new"))
			}
		} else {
			scores := record.Record{}
			for id, score := range item.Route.Scores {
				scores[id] = score
			}
			got["decision"], got["event_id"], got["basis"] = item.Route.Decision, orNil(item.Route.EventID), orNil(item.Route.Basis)
			got["scores"] = scores
			got["message"], err = record.Decode(w.message("new"))
			must(t, err)
		}
		if problem := golden.Diff(c.Out, got, golden.CompareOptions{}); problem != "" {
			t.Errorf("%s: %s\n%s", c.Name, c.Args, problem)
		}
	}
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func TestParity_filter_item(t *testing.T) {
	w := newWorld(t)
	for _, c := range golden.Load(t, "testdata/golden/filter.jsonl.gz") {
		var args []json.RawMessage
		must(t, json.Unmarshal(c.Args, &args))
		var score float64
		must(t, json.Unmarshal(args[0], &score))
		cutoff := string(args[1])
		if cutoff == `{"$float":"nan"}` {
			cutoff = ".nan"
		}
		w.thresholds("filter_cutoff: " + cutoff)
		w.scores(map[string]float64{c.Name: score})
		w.item(c.Name, "S30", c.Name, unscored)
		filter{w.p}.Do(w.ctx(), w.get(c.Name))
		if c.Error != nil {
			_, err := w.p.cutoff("filter_cutoff")
			if fault.KindOf(err) != c.Error.Type || err.Error() != c.Error.Text {
				t.Errorf("%s: %v", c.Name, err)
			}
			same(t, w.model.take(), "")
			continue
		}
		same(t, w.model.take(), c.Name)
		var want string
		must(t, json.Unmarshal(c.Out, &want))
		if item := w.get(c.Name); string(item.Status) != want || *item.Relevance != score {
			t.Errorf("%s: %s %v, want %s", c.Name, item.Status, *item.Relevance, want)
		}
	}
}
