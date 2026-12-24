//go:build integration

package eventtools_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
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

const (
	absorbedText = "The current event was merged into another event and can no longer be changed"
	boundText    = `{"accepted":false,"error":"Use add_observation for the session event","reason":"EVENT_ALREADY_BOUND"`
)

func answers(value any) func(context.Context, store.Tx, contracts.ToolCall, record.Record, any) (any, error) {
	return func(context.Context, store.Tx, contracts.ToolCall, record.Record, any) (any, error) {
		return value, nil
	}
}

func class(t *testing.T, s *store.Store, id string) string {
	t.Helper()
	found, err := eventsdb.Get(testkit.Context(t), s, id)
	must(t, err)
	if found == nil || found.Class == nil {
		return ""
	}
	return string(*found.Class)
}

func TestRecordEventThenAssessmentInOneTurn(t *testing.T) {
	s := database(t)
	addSession(t, s, unbound, nil)
	d := with(t, s, recordEvent(created), setClass(nil))
	early := dispatch(t, d, call("set_assessment", "c0", assessed()))
	if early.Status != rows.ToolRefused ||
		early.Reason != "set_assessment works on the current event; record it with record_event first" {
		t.Fatalf("an assessment without an event: %+v", early)
	}
	if got := dispatch(t, d, call("record_event", "c1", recorded)); got.Status != rows.ToolOK {
		t.Fatalf("record_event: %+v", got)
	}
	got := dispatch(t, d, call("set_assessment", "c2", assessed()))
	if got.Status != rows.ToolOK || got.Text != `{"class":"MATERIAL"}` {
		t.Fatalf("set_assessment: %+v", got)
	}
	if class(t, s, created) != "MATERIAL" || results(t, s) != 3 {
		t.Error("the effects of the turn are not stored")
	}
	again := dispatch(t, d, call("record_event", "c3", recorded))
	if again.Status != rows.ToolOK || !strings.HasPrefix(again.Text, boundText) {
		t.Errorf("a second event: %+v", again)
	}
}

func TestPort_ConcurrentRecordEventBindsOneEvent(t *testing.T) {
	s := database(t)
	addSession(t, s, unbound, nil)
	var ready sync.WaitGroup
	ready.Add(2)
	together := func(id string) *eventtools.Dispatcher {
		tool := recordEvent(id)
		tool.Prepare = func(context.Context, contracts.ToolCall, record.Record) (any, error) {
			ready.Done()
			ready.Wait()
			return nil, nil
		}
		return with(t, s, tool)
	}
	texts := make([]string, 2)
	var group sync.WaitGroup
	for i, id := range []string{created, earlier} {
		d := together(id)
		group.Go(func() {
			c := call("record_event", "c"+id, recorded)
			got, err := d.Dispatch(testkit.Context(t), c, writer(c))
			if err != nil {
				t.Error(err)
			}
			texts[i] = got.Text
		})
	}
	group.Wait()
	slices.Sort(texts)
	if !strings.HasPrefix(texts[0], boundText) || !strings.HasPrefix(texts[1], `{"accepted":true`) {
		t.Errorf("answers: %q", texts)
	}
	if n := count(t, s, `SELECT count(*) FROM tank.events`); n != 1 {
		t.Errorf("%d events", n)
	}
}

func TestMergedEventRefusesEveryWriterButTheCard(t *testing.T) {
	s := bound(t)
	merged(t, s, created, earlier)
	prepared := 0
	count := func(context.Context, contracts.ToolCall, record.Record) (any, error) { prepared++; return nil, nil }
	assess := setClass(nil)
	assess.Prepare = count
	d := with(t, s, assess,
		contracts.Tool{Name: "add_observation", Lock: contracts.LockEvent, Handle: answers("changed")},
		contracts.Tool{Name: "merge_into", Lock: contracts.LockPair, Handle: answers("changed")},
		contracts.Tool{Name: "publish_card", Lock: contracts.LockEvent, Prepare: count, Handle: answers(
			record.Record{"published": false, "reason": "TERMINAL_EVENT"})},
		contracts.Tool{Name: "get_event", Prepare: count, Handle: answers("read")},
	)
	refusal := func(text string) string {
		return `{"accepted":false,"error":"` + text + `","reason":"EVENT_SCOPE"}`
	}
	for _, c := range []struct{ tool, raw, want string }{
		{"set_assessment", assessed(), refusal(absorbedText)},
		{"add_observation", observed, refusal(absorbedText)},
		{"merge_into", `{"event_id": "` + earlier + `"}`, refusal("Merge requires a bound source event")},
		{"publish_card", `{"kind": "FULL", "what": "World launched", "verdict": "Live", "why": []}`,
			`{"published":false,"reason":"TERMINAL_EVENT"}`},
		{"get_event", `{}`, `"read"`},
	} {
		if got := dispatch(t, d, call(c.tool, c.tool, c.raw)); got.Status != rows.ToolOK || got.Text != c.want {
			t.Errorf("%s: %+v", c.tool, got)
		}
	}
	if prepared != 2 || class(t, s, created) != "" {
		t.Errorf("prepared %d calls, class %q", prepared, class(t, s, created))
	}
}

func TestMergeDuringPrepareIsSeenUnderTheLock(t *testing.T) {
	s := bound(t)
	tool := setClass(nil)
	tool.Prepare = func(context.Context, contracts.ToolCall, record.Record) (any, error) {
		merged(t, s, created, earlier)
		return nil, nil
	}
	got := dispatch(t, with(t, s, tool), call("set_assessment", "c1", assessed()))
	if !strings.Contains(got.Text, absorbedText) || class(t, s, created) != "" {
		t.Errorf("got %+v", got)
	}
}

type looseArguments struct{ eventtools.Contract }

func (looseArguments) Arguments(context.Context, store.Querier, contracts.ToolCall) (record.Record, error) {
	return record.Record{"event_id": earlier}, nil
}

func TestScopeIsCheckedBehindTheArguments(t *testing.T) {
	const outside = "Analyst mutations must target the session bound event; record_event first for an unbound session"
	s := bound(t)
	addSession(t, s, "SES-free", nil)
	d := dispatcher(t, eventtools.Deps{Store: s, Contract: looseArguments{contract(t)}, Sets: []contracts.ToolSet{set{
		setClass(nil), {Name: "merge_into", Lock: contracts.LockPair, Handle: answers("changed")},
	}}})
	for _, c := range []struct{ session, tool, want string }{
		{unbound, "set_assessment", outside},
		{"SES-free", "set_assessment", outside},
		{"SES-free", "merge_into", "Merge requires a bound source event"},
	} {
		asked := call(c.tool, c.tool, `{}`)
		asked.SessionID, asked.EventID = c.session, earlier
		want := `{"accepted":false,"error":"` + c.want + `","reason":"EVENT_SCOPE"}`
		if got := dispatch(t, d, asked); got.Text != want {
			t.Errorf("%s %s: %+v", c.session, c.tool, got)
		}
	}
	if class(t, s, earlier) != "" {
		t.Error("another event was changed")
	}
}

func TestARepeatedCallReturnsTheStoredResult(t *testing.T) {
	s := bound(t)
	runs := 0
	d := with(t, s, setClass(func(context.Context, store.Tx) error { runs++; return nil }),
		contracts.Tool{Name: "get_event", Handle: func(
			context.Context, store.Tx, contracts.ToolCall, record.Record, any) (any, error) {
			runs++
			return nil, fault.Value("No such event")
		}})
	for _, c := range []contracts.ToolCall{call("set_assessment", "c1", assessed()), call("get_event", "c2", `{}`)} {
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
	s := bound(t)
	execute(t, s, `UPDATE tank.events SET statement = '' WHERE event_id = $1`, created)
	var ready sync.WaitGroup
	ready.Add(2)
	d := with(t, s, contracts.Tool{
		Name: "set_assessment", Lock: contracts.LockEvent,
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
	c := call("set_assessment", "c1", assessed())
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
			s := bound(t)
			var log bytes.Buffer
			d := dispatcher(t, eventtools.Deps{
				Store: s, Contract: contract(t), Sets: []contracts.ToolSet{set{setClass(c.after)}},
				Log: slog.New(slog.NewTextHandler(&log, nil)),
			})
			got := dispatch(t, d, call("set_assessment", "c1", assessed()))
			if got.Status != c.status || got.Reason != c.reason || !strings.Contains(got.Text, `"ok":false`) {
				t.Errorf("got %+v", got)
			}
			if class(t, s, created) != "" || results(t, s) != 1 {
				t.Errorf("class %q, %d rows", class(t, s, created), results(t, s))
			}
			if strings.Contains(log.String(), "private") || (c.status == rows.ToolError) != (log.Len() > 0) {
				t.Errorf("log: %s", log.String())
			}
		})
	}
}

func TestALostConnectionIsNotAResult(t *testing.T) {
	s := bound(t)
	lost := false
	d := with(t, s, setClass(func(ctx context.Context, tx store.Tx) error {
		if lost {
			return nil
		}
		lost = true
		_, err := tx.Exec(ctx, `SELECT pg_terminate_backend(pg_backend_pid())`)
		return err
	}))
	c := call("set_assessment", "c1", assessed())
	if _, err := d.Dispatch(testkit.Context(t), c, writer(c)); !store.Outage(err) {
		t.Errorf("got %v", err)
	}
	if class(t, s, created) != "" || results(t, s) != 0 {
		t.Error("the lost call left something")
	}
	if got := dispatch(t, d, c); got.Status != rows.ToolOK || class(t, s, created) != "MATERIAL" || results(t, s) != 1 {
		t.Errorf("the repeated call: %+v", got)
	}
}

func TestACancelledTurnWritesNothing(t *testing.T) {
	s := bound(t)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	d := with(t, s, setClass(func(context.Context, store.Tx) error { cancel(); return ctx.Err() }))
	c := call("set_assessment", "c1", assessed())
	if _, err := d.Dispatch(ctx, c, writer(c)); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if class(t, s, created) != "" || results(t, s) != 0 {
		t.Error("a cancelled call left something")
	}
}

func TestResultsThatCannotBeWritten(t *testing.T) {
	s := bound(t)
	d := with(t, s, setClass(nil))
	c := call("set_assessment", "c1", assessed())
	lost := errors.New("no place for the result")
	_, err := d.Dispatch(testkit.Context(t), c, func(context.Context, store.Tx, contracts.ToolResult) error { return lost })
	if !errors.Is(err, lost) || class(t, s, created) != "" {
		t.Errorf("got %v", err)
	}
	c.SessionID = "SES-absent"
	if _, err := d.Dispatch(testkit.Context(t), c, writer(c)); err == nil ||
		err.Error() != "Agent session SES-absent does not exist" {
		t.Errorf("got %v", err)
	}
}

func TestRefusedInput(t *testing.T) {
	s := bound(t)
	d := with(t, s, setClass(nil))
	for _, c := range []struct{ tool, raw, want string }{
		{"propose_pattern", `{}`, "propose_pattern is not a tool of this agent"},
		{"get_item", `{}`, "Unknown Tank tool: get_item"},
		{"set_assessment", `{"assessment"`, "Tool arguments must be an object"},
		{"fetch_page", `{"url": "https://example.com/?q=` + secret + `"}`, "redacted"},
	} {
		got := dispatch(t, d, call(c.tool, c.tool, c.raw))
		if got.Status != rows.ToolRefused || strings.Contains(got.Text, secret) {
			t.Errorf("%s: %+v", c.tool, got)
		}
		if c.want != "redacted" && got.Reason != c.want || !strings.Contains(got.Text, `"category":"VALIDATION"`) ||
			(c.want == "redacted") != strings.Contains(got.Text, `"type":"CredentialRejected"`) {
			t.Errorf("%s: %+v", c.tool, got)
		}
	}
}

func TestPreparedResultsAndFitting(t *testing.T) {
	s := bound(t)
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

func TestCrossingMergesDoNotDeadlock(t *testing.T) {
	s := bound(t)
	addSession(t, s, "SES-other", pointer(earlier))
	var ready sync.WaitGroup
	ready.Add(2)
	runs := make(chan string, 2*4)
	d := with(t, s, contracts.Tool{
		Name: "merge_into", Lock: contracts.LockPair,
		Prepare: func(context.Context, contracts.ToolCall, record.Record) (any, error) {
			ready.Done()
			ready.Wait()
			return nil, nil
		},
		Handle: func(ctx context.Context, tx store.Tx, c contracts.ToolCall, args record.Record, _ any) (any, error) {
			runs <- c.SessionID
			_, err := tx.Exec(ctx, `SELECT pg_sleep(0.2)`)
			return record.Record{"accepted": true}, err
		},
	})
	var group sync.WaitGroup
	for session, target := range map[string]string{unbound: earlier, "SES-other": created} {
		c := call("merge_into", "c1", `{"event_id": "`+target+`"}`)
		c.SessionID = session
		group.Go(func() {
			got, err := d.Dispatch(testkit.Context(t), c, writer(c))
			if err != nil || got.Text != `{"accepted":true}` {
				t.Errorf("%+v, %v", got, err)
			}
		})
	}
	group.Wait()
	if len(runs) != 2 {
		t.Errorf("%d runs instead of 2: a transaction was repeated", len(runs))
	}
}
