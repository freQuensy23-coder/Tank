//go:build integration

package loop_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	killURL   = "TANK_TEST_KILLED_TURN_DATABASE"
	killPoint = "TANK_TEST_KILLED_TURN_POINT"
	reached   = "the turn is at the point"
)

func script(_ context.Context, r request) (string, error) {
	if r.compaction() {
		return complete(says("s", "the summary")), nil
	}
	if r.output("c1") == "" {
		return complete(calls("c1", "save", `{"name":"a"}`), calls("c2", "fetch", `{"name":"b"}`),
			calls("c3", "bash", `{"command":"x"}`)), nil
	}
	return complete(says("m1", "done")), nil
}

func halt(context.Context) {
	fmt.Println(reached)
	select {}
}

func arm(w *world, point string) {
	at := func(id string) func(context.Context, string) {
		return func(ctx context.Context, callID string) {
			if callID == id {
				halt(ctx)
			}
		}
	}
	stopBash := func(ctx context.Context, _ string) (string, []contracts.ImageRef, error) {
		<-ctx.Done()
		return "", nil, ctx.Err()
	}
	switch point {
	case "answered":
		w.model = func(ctx context.Context, _ *llm.Answer) { halt(ctx) }
	case "before the first tool":
		w.bash, w.before = stopBash, at("c1")
	case "inside a transaction":
		w.bash, w.inTx = stopBash, halt
	case "between two results":
		w.bash, w.before = stopBash, at("c2")
	case "after the network":
		w.bash, w.prepared = stopBash, halt
	case "inside bash":
		w.bash = func(ctx context.Context, _ string) (string, []contracts.ImageRef, error) {
			testkit.Eventually(w.t, patience, func() bool { return w.effects() == "a b" })
			halt(ctx)
			return "", nil, nil
		}
	}
}

func TestKillAtEveryRowOfTheRestartTable(t *testing.T) {
	if url := os.Getenv(killURL); url != "" {
		dieInATurn(t, url, os.Getenv(killPoint))
		return
	}
	for _, c := range []struct {
		point, left       string
		requests, network int
	}{
		{"answered", "INPUT", 2, 1},
		{"before the first tool", "INPUT ASSISTANT", 1, 1},
		{"inside a transaction", "INPUT ASSISTANT", 1, 1},
		{"between two results", "INPUT ASSISTANT c1=OK", 1, 1},
		{"after the network", "INPUT ASSISTANT c1=OK", 1, 1},
		{"inside bash", "INPUT ASSISTANT c1=OK c2=OK", 1, 0},
		{"after the last response", "INPUT ASSISTANT", 0, 0},
	} {
		t.Run(c.point, func(t *testing.T) {
			w := newWorld(t, script)
			input := w.input("q")
			kill(t, w.store, c.point)
			if left := w.shape(); !strings.HasPrefix(left, c.left) {
				t.Fatalf("the killed turn left %s", left)
			}
			got, err := w.run(testkit.Context(t), input)
			must(t, err)
			same(t, "answer", got, "done")
			same(t, "effects", w.effects(), "a b")
			same(t, "requests", len(w.wire.requests()), c.requests)
			rowsOf := w.shape()
			for _, id := range []string{"c1=", "c2=", "c3="} {
				same(t, "results of "+id, strings.Count(rowsOf, id), 1)
			}
			same(t, "responses", strings.Count(rowsOf, "ASSISTANT"), 2)
			network, bash := 0, 0
			for _, name := range w.started() {
				network += strings.Count(name, "network:")
				bash += strings.Count(name, "bash:")
			}
			same(t, "network part", network, c.network)
			switch c.point {
			case "answered":
				same(t, "bash", w.result("c3").Text, "ran x")
			case "after the last response":
			default:
				same(t, "bash", w.result("c3").Text, interrupted)
				same(t, "bash was started", bash, 0)
				same(t, "status", strings.Contains(rowsOf, "c3=ERROR"), true)
			}
		})
	}
}

func TestKillDuringCompaction(t *testing.T) {
	if url := os.Getenv(killURL); url != "" {
		dieInATurn(t, url, os.Getenv(killPoint))
		return
	}
	for _, c := range []struct {
		point, last string
		compactions int
	}{
		{"compaction", "INPUT", 1},
		{"after the summary", "SUMMARY", 0},
	} {
		t.Run(c.point, func(t *testing.T) {
			w := newWorld(t, script)
			w.crowd(full)
			input := w.input("q")
			kill(t, w.store, c.point)
			if left := w.shape(); !strings.HasSuffix(left, c.last) {
				t.Fatalf("the killed turn left %s", left)
			}
			got, err := w.run(testkit.Context(t), input)
			must(t, err)
			same(t, "answer", got, "done")
			same(t, "summaries", strings.Count(w.shape(), "SUMMARY"), 1)
			found := 0
			for _, r := range w.wire.requests() {
				if r.compaction() {
					found++
				}
			}
			same(t, "compactions", found, c.compactions)
		})
	}
}

func kill(t *testing.T, s *store.Store, point string) {
	t.Helper()
	name, _, _ := strings.Cut(t.Name(), "/")
	child := exec.CommandContext(testkit.Context(t), os.Args[0], "-test.run=^"+name+"$")
	child.Env = append(os.Environ(), killURL+"="+s.Pool().Config().ConnString(), killPoint+"="+point, "TMPDIR="+t.TempDir())
	out, err := child.StdoutPipe()
	must(t, err)
	must(t, child.Start())
	found := false
	var seen []string
	for lines := bufio.NewScanner(out); !found && lines.Scan(); {
		found = lines.Text() == reached
		seen = append(seen, lines.Text())
	}
	must(t, child.Process.Kill())
	if err := child.Wait(); err == nil || !found {
		t.Fatalf("the child ended by itself: %v\n%s", err, strings.Join(seen, "\n"))
	}
}

func dieInATurn(t *testing.T, url, point string) {
	s, err := store.Open(testkit.Context(t), store.Config{URL: url, Clock: clock.System{}, Log: slog.New(slog.DiscardHandler)})
	must(t, err)
	defer s.Close()
	w := worldOn(t, s, nil)
	asked := 0
	w.wire.think = func(ctx context.Context, r request) (string, error) {
		if point == "compaction" && r.compaction() || point == "after the summary" && !r.compaction() {
			halt(ctx)
		}
		asked++
		return script(ctx, r)
	}
	arm(w, point)
	journal := w.journal()
	input := journal[len(journal)-1]
	_, err = w.run(testkit.Context(t), input)
	must(t, err)
	halt(testkit.Context(t))
}

func TestTheFirstCommandTellsAboutAReplacedSandbox(t *testing.T) {
	w := newWorld(t, inOrder(
		complete(calls("c1", "save", `{"name":"a"}`), calls("c2", "bash", `{"command":"x"}`)),
		complete(calls("c3", "bash", `{"command":"x"}`)), complete(says("m", "done"))))
	given := w.turn(w.input("q"))
	given.Notice = "replaced"
	got, err := w.runner().Run(testkit.Context(t), given)
	must(t, err)
	same(t, "answer", got, "done")
	same(t, "first command", w.result("c2").Text, "replaced\n\nran x")
	same(t, "second command", w.result("c3").Text, "ran x")
	same(t, "shown to the model", strings.Contains(w.wire.requests()[1].output("c2"), `replaced\n\nran x`), true)
	same(t, "other tool", strings.Contains(w.result("c1").Text, "replaced"), false)
}

func TestUnansweredCallsOfAnOlderTurnAreClosed(t *testing.T) {
	w := newWorld(t, inOrder(complete(says("m2", "done"))))
	w.input("first")
	w.append(rows.Message{Kind: rows.MessageAssistant, Content: w.assistant(calls("c1", "save", `{"name":"a"}`), calls("c2", "bash", `{}`))})
	got, err := w.run(testkit.Context(t), w.input("second"))
	must(t, err)
	same(t, "answer", got, "done")
	same(t, "effects", w.effects(), "")
	same(t, "Tank tool", w.result("c1").Text, interrupted)
	same(t, "request", w.wire.requests()[0].kinds(), "system user call:c1 call:c2 result:c1 result:c2 user")
}

func TestMaskedArgumentsAreRefusedAfterARestart(t *testing.T) {
	w := newWorld(t, inOrder(complete(says("m2", "done"))))
	input := w.input("q")
	w.append(rows.Message{Kind: rows.MessageAssistant, Content: w.assistant(calls("c1", "save", `{"name":"[REDACTED]"}`))})
	_, err := w.run(testkit.Context(t), input)
	must(t, err)
	same(t, "effects", w.effects(), "")
	same(t, "refused", strings.Contains(w.result("c1").Text, "Tool arguments contain credentials"), true)
}

func TestAnInputWithoutTextIsNotShown(t *testing.T) {
	w := newWorld(t, inOrder(complete(says("m2", "done"))))
	key := "failed before the take"
	w.append(rows.Message{Kind: rows.MessageInput, DedupKey: &key, Content: json.RawMessage(`{"payload":{}}`)})
	_, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "request", w.wire.requests()[0].kinds(), "system user")
}

func TestASecondWriterIsRefused(t *testing.T) {
	w := newWorld(t, inOrder(complete(calls("c1", "save", `{"name":"a"}`)), complete(says("m", "done"))))
	ok := rows.ToolOK
	id, name := "c1", "save"
	w.inTx = func(context.Context) {
		w.append(rows.Message{
			Kind: rows.MessageToolResult, CallID: &id, Tool: &name, ToolStatus: &ok, Content: json.RawMessage(`{"text":"other"}`),
		})
	}
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "done")
	same(t, "effects", w.effects(), "")
	same(t, "sent", strings.Contains(w.wire.requests()[1].output("c1"), "other"), true)
	stored, err := agentdb.View(testkit.Context(t), w.store, session)
	must(t, err)
	same(t, "rows", len(stored), 4)
}

func TestARestartAfterTheDecisionAsksTheModelNothing(t *testing.T) {
	w := newWorld(t, inOrder())
	input := w.input("news")
	w.append(rows.Message{Kind: rows.MessageAssistant, Content: w.assistant(
		calls("c1", "decide", `{"name":"a"}`), calls("c2", "save", `{"name":"b"}`), calls("c3", "bash", `{"command":"x"}`))})
	ok, id, name := rows.ToolOK, "c1", "decide"
	w.append(rows.Message{
		Kind: rows.MessageToolResult, CallID: &id, Tool: &name, ToolStatus: &ok, Content: json.RawMessage(`{"text":"{}","ends_turn":true}`),
	})
	got, err := w.runNews(testkit.Context(t), input)
	must(t, err)
	same(t, "answer", got, "")
	same(t, "effects", w.effects(), "b")
	same(t, "requests", len(w.wire.requests()), 0)
	same(t, "bash", w.result("c3").Text, interrupted)
}
