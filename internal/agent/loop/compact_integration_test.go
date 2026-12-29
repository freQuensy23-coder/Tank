//go:build integration

package loop_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	overflowing = `{"error":{"code":"context_length_exceeded","message":"too long"}}`
)

func (w *world) summary() (row rows.Message, text string) {
	w.t.Helper()
	for _, m := range w.journal() {
		if m.Kind == rows.MessageSummary {
			var content rows.SummaryContent
			must(w.t, json.Unmarshal(m.Content, &content))
			row, text = m, content.Text
		}
	}
	return row, text
}

func text(i item) string {
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(i.Content, &parts) == nil && len(parts) > 0 {
		return parts[0].Text
	}
	var plain string
	if json.Unmarshal(i.Content, &plain) != nil {
		return ""
	}
	return plain
}

func TestCompactionOfAnOldConversation(t *testing.T) {
	w := newWorld(t, script)
	w.crowd(full)
	before := w.shape()
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "done")
	seen := w.wire.requests()
	if !seen[0].compaction() || len(seen) != 3 {
		t.Fatalf("%d requests", len(seen))
	}
	if len(seen[0].Tools) != 0 {
		t.Error("the compaction request offers tools")
	}
	same(t, "compaction request", seen[0].kinds(),
		"system"+strings.Repeat(" user assistant", 5)+" user user")
	same(t, "prompt", strings.HasPrefix(text(seen[0].Input[12]), "Provide a detailed but concise summary"), true)
	same(t, "next request", seen[1].kinds(), "system user user assistant user assistant user")
	same(t, "summary", text(seen[1].Input[1]), "<conversation-summary>\nthe summary\n</conversation-summary>")
	same(t, "tail", text(seen[1].Input[2]), "old question 3")
	row, stored := w.summary()
	same(t, "stored", stored, "the summary")
	same(t, "replaced", *row.ReplacesTo, 6)
	same(t, "tokens", fmt.Sprint(*row.TokensIn, *row.TokensOut), "100 10")
	same(t, "old rows", strings.HasPrefix(w.shape(), before), true)
}

func TestCompactionInsideALongTurn(t *testing.T) {
	filler := strings.Repeat("line ", 8000)
	step, since := 0, 0
	w := newWorld(t, func(_ context.Context, r request) (string, error) {
		if r.compaction() {
			since = 1
			return respond(`"status":"completed"`, 500, 50, says("s", "summary of the turn")), nil
		}
		step++
		if step > 12 {
			return complete(thinks("end")), nil
		}
		id := fmt.Sprintf("c%d", step)
		since++
		return respond(`"status":"completed"`, 30000*since, 100, says("m"+id, "note "+id), calls(id, "bash", `{"command":"x"}`)), nil
	})
	w.bash = func(context.Context, string) (string, []contracts.ImageRef, error) { return filler, nil, nil }
	got, err := w.run(testkit.Context(t), w.input("the active question"))
	must(t, err)
	same(t, "answer", got, "note c12")
	row, _ := w.summary()
	if row.ReplacesTo == nil {
		t.Fatal("no summary")
	}
	compactions := 0
	for i, r := range w.wire.requests() {
		called := map[string]bool{}
		for _, it := range r.Input {
			called[it.CallID] = called[it.CallID] || it.Type == "function_call"
			if it.Type == "function_call_output" && !called[it.CallID] {
				t.Errorf("request %d holds a result without its call %s", i, it.CallID)
			}
		}
		if r.compaction() {
			compactions++
		} else if compactions > 0 {
			same(t, "repeated input", text(r.Input[2]), "the active question")
		}
	}
	same(t, "compactions", compactions, 1)
}

func TestAnswerFromTheReplacedPart(t *testing.T) {
	w := newWorld(t, inOrder(complete(thinks("end"))))
	input := w.input("q")
	w.append(rows.Message{Kind: rows.MessageAssistant, Content: w.assistant(says("m1", "the early text"), calls("c1", "bash", `{}`))})
	ok, id, name := rows.ToolOK, "c1", "bash"
	last := w.append(rows.Message{Kind: rows.MessageToolResult, CallID: &id, Tool: &name, ToolStatus: &ok, Content: json.RawMessage(`{"text":"x"}`)})
	w.append(rows.Message{Kind: rows.MessageSummary, Content: json.RawMessage(`{"text":"s"}`), ReplacesTo: &last})
	got, err := w.run(testkit.Context(t), input)
	must(t, err)
	same(t, "answer", got, "the early text")
	same(t, "request", w.wire.requests()[0].kinds(), "system user user")
}

func TestContextOverflow(t *testing.T) {
	w := newWorld(t, inOrder(overflowing, overflowing, complete(says("s", "short")), complete(says("m", "done"))))
	w.crowd(1000)
	got, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "answer", got, "done")
	seen := w.wire.requests()
	same(t, "whole view", seen[1].kinds(), "system"+strings.Repeat(" user assistant", 5)+" user user")
	same(t, "replaced part only", seen[2].kinds(), "system"+strings.Repeat(" user assistant", 3)+" user")

	w = newWorld(t, inOrder(overflowing, complete(says("s", "short")), overflowing))
	w.crowd(1000)
	_, err = w.run(testkit.Context(t), w.input("q"))
	var failure *contracts.TurnFailure
	if !errors.As(err, &failure) || failure.Type != "context_length_exceeded" {
		t.Fatalf("got %v", err)
	}
}

func TestFailedCompactionDoesNotStopTheTurn(t *testing.T) {
	for name, answer := range map[string]string{
		"empty":  complete(says("s", " \n")),
		"failed": `{"error":{"code":"bad","message":"x"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, inOrder(answer, complete(says("m", "done"))))
			w.crowd(full)
			got, err := w.run(testkit.Context(t), w.input("q"))
			must(t, err)
			same(t, "answer", got, "done")
			same(t, "summaries", strings.Count(w.shape(), "SUMMARY"), 0)
		})
	}
}

func TestACompactionWithoutTheModelEndsTheTurn(t *testing.T) {
	w := newWorld(t, inOrder())
	w.transport = testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"3600"}}, Body: http.NoBody, Request: req,
		}, nil
	})
	w.crowd(full)
	if _, err := w.run(testkit.Context(t), w.input("q")); !llm.Unavailable(err) || strings.Contains(w.log.String(), "not compacted") {
		t.Fatalf("got %v, log %s", err, w.log)
	}
}

func TestImagesAreStrippedForCompaction(t *testing.T) {
	w := newWorld(t, script)
	w.input("first")
	w.append(rows.Message{Kind: rows.MessageAssistant, Content: w.assistant(calls("old", "read", `{}`))})
	ok, id, name := rows.ToolOK, "old", "read"
	w.append(rows.Message{Kind: rows.MessageToolResult, CallID: &id, Tool: &name, ToolStatus: &ok,
		Content: json.RawMessage(`{"text":"","images":[{"path":"/a.png"}]}`)})
	w.crowd(full)
	_, err := w.run(testkit.Context(t), w.input("q"))
	must(t, err)
	same(t, "image", w.wire.requests()[0].output("old"), `[{"text":"[image stripped for compaction]","type":"input_text"}]`)
}
