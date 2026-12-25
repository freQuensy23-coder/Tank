//go:build integration

package plan_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	recordedDefaultHours = 72
	directedMetric       = "price.repricing_band"
)

type step struct {
	tool string
	args record.Record
}

func (s *step) UnmarshalJSON(raw []byte) error {
	var arguments json.RawMessage
	if err := json.Unmarshal(raw, &[]any{&s.tool, &arguments}); err != nil {
		return err
	}
	decoded, err := record.DecodeRecord(arguments)
	s.args = decoded
	return err
}

func lifecycleOf(python string) rows.Lifecycle {
	if python == "SCORED" {
		return rows.LifecycleOpen
	}
	return rows.Lifecycle(python)
}

func (w *world) play(steps []step) (record.Record, error) {
	shown := []any{}
	for _, s := range steps {
		if id, ok := s.args["cond_id"].(string); ok && strings.HasPrefix(id, "$") {
			number, err := strconv.Atoi(id[1:])
			if err != nil {
				return nil, err
			}
			s.args["cond_id"] = w.rules()[number-1].WatchID
		}
		if s.tool == conditionTool && s.args["action"] == "ARM" && s.args["expires_in_hours"] == nil {
			s.args["expires_in_hours"] = int64(recordedDefaultHours)
		}
		result := w.dispatch(s.tool, s.args)
		if result.Status == rows.ToolOK {
			shown = append(shown, record.Record{"text": result.Text})
			continue
		}
		shown = append(shown, record.Record{"refused": result.Text})
	}
	conditions := []any{}
	for _, watch := range w.rules() {
		view, kept := eventdom.WatchView(watch), record.Record{}
		for _, name := range []string{"token_id", "role", "human_text", "expr", "status", "created_at", "expires_at"} {
			kept[name] = view[name]
		}
		conditions = append(conditions, kept)
	}
	return record.Record{"shown": shown, "conditions": conditions, "milestone": w.next()}, nil
}

func TestParity_calls_of_the_agent(t *testing.T) {
	w := newWorld(t)
	uniswap := token
	w.add(rows.Watch{
		WatchID: foreign, EventID: other, TokenID: &uniswap, Kind: rows.WatchMetric, Origin: eventdom.OriginAnalyst,
		Expr: record.Record{"metric": "event.state", "op": "==", "value": "LIVE"}, Status: rows.WatchArmed,
		ExpiresAt: testkit.Now().AddDate(0, 0, 1), CreatedAt: testkit.Now(),
	})
	admin := testkit.Admin(t, w.store)
	for _, c := range golden.Load(t, "testdata/golden/calls.jsonl.gz") {
		if strings.HasPrefix(c.Name, directedMetric) {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			var lifecycle string
			var steps []step
			must(t, json.Unmarshal(c.Args, &[]any{&lifecycle, &steps}))
			_, err := admin.Exec(testkit.Context(t), `DELETE FROM tank.watches WHERE event_id = $1`, event)
			must(t, err)
			w.execute(`UPDATE tank.events SET lifecycle = $2 WHERE event_id = $1`, event, string(lifecycleOf(lifecycle)))
			got, err := w.play(steps)
			must(t, err)
			if problem := golden.Diff(expected(t, c.Out), got, golden.CompareOptions{}); problem != "" {
				t.Errorf("%s\n%s", c.Args, problem)
			}
		})
	}
}

func expected(t *testing.T, out json.RawMessage) json.RawMessage {
	t.Helper()
	want, err := record.DecodeRecord(out)
	must(t, err)
	for _, value := range record.List(want, "shown") {
		answer, _ := value.(record.Record)
		text, shown := answer["text"].(string)
		if !shown {
			refused, _ := answer["refused"].(string)
			answer["refused"] = strings.Replace(refused, directedMetric+", ", "", 1)
			continue
		}
		result, err := record.DecodeRecord([]byte(text))
		must(t, err)
		withoutPrecision(result)
		answer["text"], err = record.Canonical(result)
		must(t, err)
	}
	raw, err := record.Canonical(want)
	must(t, err)
	return json.RawMessage(raw)
}

func withoutPrecision(value any) {
	switch value := value.(type) {
	case record.Record:
		for name, child := range value {
			if strings.HasSuffix(name, "_prec") || strings.HasSuffix(name, "_prec_reason") {
				delete(value, name)
				continue
			}
			withoutPrecision(child)
		}
	case []any:
		for _, child := range value {
			withoutPrecision(child)
		}
	}
}
