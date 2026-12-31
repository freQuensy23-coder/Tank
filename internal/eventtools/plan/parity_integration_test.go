//go:build integration

package plan_test

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventtools/scenario"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func TestParity_calls_of_the_agent(t *testing.T) {
	w := scenario.New(t)
	for _, c := range golden.Load(t, "testdata/golden/calls.jsonl.gz") {
		t.Run(c.Name, func(t *testing.T) {
			w.T = t
			w.Reset()
			calls, err := golden.Args(c)
			scenario.Must(t, err)
			shown, stored := []any{}, []any{}
			for _, args := range calls {
				answer, err := record.Decode([]byte(w.Dispatch(milestoneTool, args).Text))
				scenario.Must(t, err)
				shown = append(shown, answer)
			}
			for _, m := range w.Milestones(scenario.Event) {
				stored = append(stored, record.Record{
					"text": m.Text, "due_at": timeprec.ISO(m.DueAt), "source_id": *m.SourceID, "status": string(m.Status),
				})
			}
			got := record.Record{"shown": shown, "milestones": stored}
			if problem := golden.Diff(c.Out, got, golden.CompareOptions{}); problem != "" {
				t.Errorf("%s\n%s", c.Args, problem)
			}
		})
	}
}
