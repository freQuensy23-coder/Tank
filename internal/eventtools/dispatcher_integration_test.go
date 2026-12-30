//go:build integration

package eventtools_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const absorbedText = "The current event was merged into another event and can no longer be changed"

func answers(value any) func(context.Context, store.Tx, contracts.ToolCall, record.Record, any) (any, error) {
	return func(context.Context, store.Tx, contracts.ToolCall, record.Record, any) (any, error) {
		return value, nil
	}
}

func TestEveryToolWorksOnTheEventOfItsSession(t *testing.T) {
	s := database(t)
	c := call("schedule_milestone", "c1", date)
	c.EventID = earlier
	got := dispatch(t, with(t, s, rename(nil)), c)
	if got.Status != rows.ToolOK || got.Text != `{"statement":"Vote ends"}` || got.EndsTurn {
		t.Fatalf("%+v", got)
	}
	if statement(t, s, created) != after || statement(t, s, earlier) != before || results(t, s) != 1 {
		t.Error("the call changed another event")
	}
}

func TestATurnEndsOnceAndTheRepeatedCallEndsItToo(t *testing.T) {
	s := database(t)
	d := with(t, s, contracts.Tool{
		Name: "decide", Lock: contracts.LockPair, Handle: answers(contracts.Ended{Value: record.Record{"recorded": true}}),
	})
	c := call("decide", "c1", sameStory(earlier))
	for range 2 {
		if got := dispatch(t, d, c); !got.EndsTurn || got.Text != `{"recorded":true}` || got.Status != rows.ToolOK {
			t.Fatalf("%+v", got)
		}
	}
}

func TestMergedEventRefusesEveryWriter(t *testing.T) {
	s := database(t)
	merged(t, s, created, earlier)
	prepared := 0
	count := func(context.Context, contracts.ToolCall, record.Record) (any, error) { prepared++; return nil, nil }
	writes := rename(nil)
	writes.Prepare = count
	d := with(t, s, writes,
		contracts.Tool{Name: "decide", Lock: contracts.LockPair, Handle: answers("changed")},
		contracts.Tool{Name: "get_event", Prepare: count, Handle: answers("read")},
	)
	refusal := `{"accepted":false,"error":"` + absorbedText + `","reason":"EVENT_SCOPE"}`
	for _, c := range []struct{ tool, raw, want string }{
		{"schedule_milestone", date, refusal}, {"decide", sameStory(earlier), refusal}, {"get_event", `{}`, `"read"`},
	} {
		if got := dispatch(t, d, call(c.tool, c.tool, c.raw)); got.Status != rows.ToolOK || got.Text != c.want {
			t.Errorf("%s: %+v", c.tool, got)
		}
	}
	if prepared != 1 || statement(t, s, created) != before {
		t.Errorf("prepared %d calls, statement %q", prepared, statement(t, s, created))
	}
}

func TestMergeDuringPrepareIsSeenUnderTheLock(t *testing.T) {
	s := database(t)
	tool := rename(nil)
	tool.Prepare = func(context.Context, contracts.ToolCall, record.Record) (any, error) {
		merged(t, s, created, earlier)
		return nil, nil
	}
	got := dispatch(t, with(t, s, tool), call("schedule_milestone", "c1", date))
	if !strings.Contains(got.Text, absorbedText) || statement(t, s, created) != before {
		t.Errorf("got %+v", got)
	}
}

func TestARepeatedCallReturnsTheStoredResult(t *testing.T) {
	s := database(t)
	runs := 0
	d := with(t, s, rename(func(context.Context, store.Tx) error { runs++; return nil }),
		contracts.Tool{Name: "get_event", Handle: func(
			context.Context, store.Tx, contracts.ToolCall, record.Record, any) (any, error) {
			runs++
			return nil, fault.Value("No such event")
		}})
	for _, c := range []contracts.ToolCall{call("schedule_milestone", "c1", date), call("get_event", "c2", `{}`)} {
		first, second := dispatch(t, d, c), dispatch(t, d, c)
		if first.Text != second.Text || first.Status != second.Status || first.Reason != second.Reason {
			t.Errorf("%+v, then %+v", first, second)
		}
	}
	if runs != 2 || results(t, s) != 2 {
		t.Errorf("%d runs, %d rows", runs, results(t, s))
	}
}

func TestTheSameCallTwiceAtOnceHasOneEffect(t *testing.T) {
	s := database(t)
	execute(t, s, `UPDATE tank.events SET statement = '' WHERE event_id = $1`, created)
	var ready sync.WaitGroup
	ready.Add(2)
	d := with(t, s, contracts.Tool{
		Name: "schedule_milestone", Lock: contracts.LockEvent,
		Prepare: func(context.Context, contracts.ToolCall, record.Record) (any, error) {
			ready.Done()
			ready.Wait()
			return nil, nil
		},
		Handle: func(ctx context.Context, tx store.Tx, _ contracts.ToolCall, _ record.Record, _ any) (any, error) {
			_, err := tx.Exec(ctx, `UPDATE tank.events SET statement = statement || 'x' WHERE event_id = $1`, created)
			return record.Record{"done": true}, err
		},
	})
	c := call("schedule_milestone", "c1", date)
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			got, err := d.Dispatch(testkit.Context(t), c, writer(c))
			if err != nil || got.Status != rows.ToolOK || got.Text != `{"done":true}` {
				t.Errorf("%+v, %v", got, err)
			}
		})
	}
	group.Wait()
	found, err := eventsdb.Get(testkit.Context(t), s, created)
	must(t, err)
	if found.Statement != "x" || results(t, s) != 1 {
		t.Errorf("statement %q, %d rows", found.Statement, results(t, s))
	}
}

func TestAFailureLeavesOnlyItsResult(t *testing.T) {
	for name, c := range map[string]struct {
		after  func(context.Context, store.Tx) error
		status rows.ToolStatus
		reason string
	}{
		"refusal": {
			func(context.Context, store.Tx) error { return &contracts.Refusal{Reason: "Rule of the tool"} },
			rows.ToolRefused, "Rule of the tool",
		},
		"error": {
			func(context.Context, store.Tx) error { return errors.New("private detail") }, rows.ToolError,
			"Tool execution failed; inspect the audited call and implementation",
		},
		"panic": {
			func(context.Context, store.Tx) error { panic("private detail") }, rows.ToolError,
			"Tool execution failed; inspect the audited call and implementation",
		},
		"broken statement": {
			func(ctx context.Context, tx store.Tx) error { _, err := tx.Exec(ctx, `SELECT nothing`); return err },
			rows.ToolError, "Tool execution failed; inspect the audited call and implementation",
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := database(t)
			var log bytes.Buffer
			d := dispatcher(t, eventtools.Deps{
				Store: s, Contract: contract(t), Sets: []contracts.ToolSet{set{rename(c.after)}},
				Log: slog.New(slog.NewTextHandler(&log, nil)),
			})
			got := dispatch(t, d, call("schedule_milestone", "c1", date))
			if got.Status != c.status || got.Reason != c.reason || !strings.Contains(got.Text, `"ok":false`) {
				t.Errorf("got %+v", got)
			}
			if statement(t, s, created) != before || results(t, s) != 1 {
				t.Errorf("statement %q, %d rows", statement(t, s, created), results(t, s))
			}
			if strings.Contains(log.String(), "private") || (c.status == rows.ToolError) != (log.Len() > 0) {
				t.Errorf("log: %s", log.String())
			}
		})
	}
}

func TestALostConnectionIsNotAResult(t *testing.T) {
	s := database(t)
	lost := false
	d := with(t, s, rename(func(ctx context.Context, tx store.Tx) error {
		if lost {
			return nil
		}
		lost = true
		_, err := tx.Exec(ctx, `SELECT pg_terminate_backend(pg_backend_pid())`)
		return err
	}))
	c := call("schedule_milestone", "c1", date)
	if _, err := d.Dispatch(testkit.Context(t), c, writer(c)); !store.Outage(err) {
		t.Errorf("got %v", err)
	}
	if statement(t, s, created) != before || results(t, s) != 0 {
		t.Error("the lost call left something")
	}
	if got := dispatch(t, d, c); got.Status != rows.ToolOK || statement(t, s, created) != after || results(t, s) != 1 {
		t.Errorf("the repeated call: %+v", got)
	}
}

func TestACancelledTurnWritesNothing(t *testing.T) {
	s := database(t)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	d := with(t, s, rename(func(context.Context, store.Tx) error { cancel(); return ctx.Err() }))
	c := call("schedule_milestone", "c1", date)
	if _, err := d.Dispatch(ctx, c, writer(c)); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if statement(t, s, created) != before || results(t, s) != 0 {
		t.Error("a cancelled call left something")
	}
}

func TestResultsThatCannotBeWritten(t *testing.T) {
	s := database(t)
	d := with(t, s, rename(nil))
	c := call("schedule_milestone", "c1", date)
	lost := errors.New("no place for the result")
	_, err := d.Dispatch(testkit.Context(t), c, func(context.Context, store.Tx, contracts.ToolResult) error { return lost })
	if !errors.Is(err, lost) || statement(t, s, created) != before {
		t.Errorf("got %v", err)
	}
	c.SessionID = "SES-absent"
	if _, err := d.Dispatch(testkit.Context(t), c, writer(c)); err == nil ||
		err.Error() != "Agent session SES-absent does not exist" {
		t.Errorf("got %v", err)
	}
}

func TestRefusedInput(t *testing.T) {
	s := database(t)
	d := with(t, s, rename(nil))
	for _, c := range []struct{ tool, raw, want string }{
		{"propose_pattern", `{}`, "propose_pattern is not a tool of this agent"},
		{"get_item", `{}`, "Unknown Tank tool: get_item"},
		{"schedule_milestone", `{"milestone"`, "Tool arguments must be an object"},
		{"fetch_page", `{"url": "https://example.com/?q=` + secret + `"}`, "redacted"},
	} {
		got := dispatch(t, d, call(c.tool, c.tool, c.raw))
		if got.Status != rows.ToolRefused || strings.Contains(got.Text, secret) {
			t.Errorf("%s: %+v", c.tool, got)
		}
		if c.want != "redacted" && !strings.HasPrefix(got.Reason, c.want) || !strings.Contains(got.Text, `"category":"VALIDATION"`) ||
			(c.want == "redacted") != strings.Contains(got.Text, `"type":"CredentialRejected"`) {
			t.Errorf("%s: %+v", c.tool, got)
		}
	}
}

func TestPreparedResultsAndFitting(t *testing.T) {
	s := database(t)
	d := with(t, s,
		contracts.Tool{Name: "web_search", Fit: true, Prepare: func(
			context.Context, contracts.ToolCall, record.Record) (any, error) {
			return record.Record{"text": strings.Repeat("long ", 20_000), "item_id": item}, nil
		}},
		contracts.Tool{Name: "get_event", Prepare: func(
			context.Context, contracts.ToolCall, record.Record) (any, error) {
			return nil, &contracts.RateLimitedError{Text: "private"}
		}},
	)
	got := dispatch(t, d, call("web_search", "c1", `{"query": "World"}`))
	if got.Status != rows.ToolOK || len(got.Text) > 5000 || !strings.Contains(got.Text, "more characters stored]") ||
		!strings.Contains(got.Text, `"document":`) {
		t.Errorf("got %.300s", got.Text)
	}
	if got := dispatch(t, d, call("get_event", "c2", `{}`)); got.Reason != "Source rate-limited the request (HTTP 429)" {
		t.Errorf("got %+v", got)
	}
}

func TestCrossingStoriesDoNotDeadlock(t *testing.T) {
	s := database(t)
	addSession(t, s, "SES-other", earlier)
	var ready sync.WaitGroup
	ready.Add(2)
	runs := make(chan string, 2*4)
	d := with(t, s, contracts.Tool{
		Name: "decide", Lock: contracts.LockPair,
		Prepare: func(context.Context, contracts.ToolCall, record.Record) (any, error) {
			ready.Done()
			ready.Wait()
			return nil, nil
		},
		Handle: func(ctx context.Context, tx store.Tx, c contracts.ToolCall, args record.Record, _ any) (any, error) {
			runs <- c.SessionID
			_, err := tx.Exec(ctx, `SELECT pg_sleep(0.2)`)
			return record.Record{"recorded": true}, err
		},
	})
	var group sync.WaitGroup
	for from, target := range map[string]string{session: earlier, "SES-other": created} {
		c := call("decide", "c1", sameStory(target))
		c.SessionID = from
		group.Go(func() {
			got, err := d.Dispatch(testkit.Context(t), c, writer(c))
			if err != nil || got.Text != `{"recorded":true}` {
				t.Errorf("%+v, %v", got, err)
			}
		})
	}
	group.Wait()
	if len(runs) != 2 {
		t.Errorf("%d runs instead of 2: a transaction was repeated", len(runs))
	}
}
