package loop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const pinnedRow = "testdata/assistant_eino_v0.9.24.json"

const pinnedAnswer = `{"id":"r1","object":"response","status":"completed","model":"gpt-6.1-sol","output":[
	{"type":"reasoning","id":"rs1","status":"completed","summary":[{"type":"summary_text","text":"thought"}],"encrypted_content":"blob"},
	{"type":"message","id":"m1","role":"assistant","status":"completed","phase":"commentary",
	 "content":[{"type":"output_text","text":"zero \u0000 <b>","annotations":[]}]},
	{"type":"function_call","id":"f1","call_id":"c1","name":"bash","arguments":"{\"command\":\"ls\"}","status":"completed"}],
	"usage":{"input_tokens":120,"output_tokens":7,"total_tokens":127,
	 "input_tokens_details":{"cached_tokens":100},"output_tokens_details":{"reasoning_tokens":3}}}`

func number(n int32) *int32 { return &n }

func said(parts ...string) llm.Message {
	m := &schema.AgenticMessage{Role: schema.AgenticRoleTypeAssistant}
	for i := 0; i < len(parts); i += 2 {
		block := schema.NewContentBlock(&schema.AssistantGenText{Text: parts[i+1]})
		block.Extra = map[string]any{"openai-item-id": parts[i]}
		m.ContentBlocks = append(m.ContentBlocks, block)
	}
	return m
}

func ask(seq int32, tokens int) *group {
	return &group{seq: seq, input: strings.Repeat("a", 4*tokens)}
}

func reply(seq int32, tokens int) *group {
	return &group{seq: seq, message: said("m", strings.Repeat("a", 4*tokens)), results: map[string]rows.ToolResultContent{}}
}

func TestStoredRowOfThePinnedEino(t *testing.T) {
	var bodies [][]byte
	client, err := llm.New(context.Background(), llm.Deps{
		Config: llm.Config{Model: "gpt-6.1-sol"}, Clock: testkit.Clock(), Log: slog.New(slog.DiscardHandler),
		Transport: testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			bodies = append(bodies, body)
			return &http.Response{
				StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(pinnedAnswer)), Request: req,
			}, err
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(messages ...llm.Message) *llm.Answer {
		answer, err := client.Generate(testkit.Context(t), llm.Request{Messages: messages})
		if err != nil {
			t.Fatal(err)
		}
		return answer
	}
	fresh := ask(schema.UserAgenticMessage("q")).Message
	encoded, err := json.Marshal(fresh)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(pinnedRow)
	if err != nil {
		t.Fatal(err)
	}
	stored = bytes.TrimSpace(stored)
	if !bytes.Equal(encoded, stored) {
		t.Errorf("a new row differs from the stored one:\n%s\n%s", encoded, stored)
	}
	v := &view{}
	if err := v.add(rows.Message{Kind: rows.MessageAssistant, Seq: number(2), Content: stored}); err != nil {
		t.Fatal(err)
	}
	if g := v.groups[0]; len(g.calls) != 1 || g.calls[0].CallID != "c1" || answerText(g.message) != "zero \x00 <b>" {
		t.Errorf("read back %+v", g)
	}
	ask(v.groups[0].message)
	ask(fresh)
	if !bytes.Equal(bodies[1], bodies[2]) {
		t.Error("the stored row is sent differently from the fresh answer")
	}
	for _, part := range []string{`"encrypted_content":"blob"`, `"phase":"commentary"`, `"call_id":"c1"`, `zero \u0000`} {
		if !strings.Contains(string(bodies[1]), part) {
			t.Errorf("the request lacks %s", part)
		}
	}
}

func TestAnswerText(t *testing.T) {
	for _, c := range []struct {
		message llm.Message
		want    string
	}{
		{said(), ""},
		{said("a", " one "), "one"},
		{said("a", "one", "b", "two"), "two"},
		{said("a", "one", "b", " \n"), "one"},
		{said("a", "one ", "a", "two"), "one two"},
		{said("", "one", "", "two"), "two"},
	} {
		if got := answerText(c.message); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestTailOfTheView(t *testing.T) {
	for name, c := range map[string]struct {
		groups []*group
		want   int
	}{
		"small conversation": {[]*group{ask(1, 10), reply(2, 10)}, 0},
		"enough at an input": {[]*group{
			ask(1, 1), reply(2, 60000), ask(3, 5000), reply(4, 5000), ask(5, 1), reply(6, 1), ask(7, 1)}, 2},
		"five messages": {[]*group{
			ask(1, 1), reply(2, 100), ask(3, 1), reply(4, 1), ask(5, 1), reply(6, 20000), ask(7, 1)}, 2},
		"never over the limit": {[]*group{
			ask(1, 1), reply(2, 39990), ask(3, 5), reply(4, 9000), ask(5, 5)}, 2},
		"the last group stays": {[]*group{ask(1, 1), reply(2, 1), reply(3, 50000)}, 2},
		"inside a long turn": {[]*group{
			ask(1, 1), reply(2, 30000), reply(3, 9000), reply(4, 9000), reply(5, 9000), reply(6, 100), reply(7, 100), reply(8, 100)}, 3},
		"long responses":         {[]*group{ask(1, 1), reply(2, 30000), reply(3, 15000), reply(4, 15000)}, 2},
		"the active input alone": {[]*group{ask(1, 1), reply(2, 50000), ask(3, 1)}, 2},
	} {
		if got := (&view{groups: c.groups}).tail(); got != c.want {
			t.Errorf("%s: got %d, want %d", name, got, c.want)
		}
	}
}

func TestADecisionIsFoundOnlyAfterTheInput(t *testing.T) {
	decided := reply(4, 1)
	decided.results["c"] = rows.ToolResultContent{Text: "{}", EndsTurn: true}
	other := reply(6, 1)
	other.results["d"] = rows.ToolResultContent{Text: "{}"}
	v := &view{groups: []*group{ask(3, 1), decided, ask(5, 1), other}}
	if !v.decided(3) || v.decided(5) {
		t.Errorf("after 3: %v, after 5: %v", v.decided(3), v.decided(5))
	}
}

func TestTokenEstimate(t *testing.T) {
	call := &schema.FunctionToolCall{CallID: "c", Name: "read"}
	used := reply(2, 100)
	used.tokens = 5000
	used.calls = []*schema.FunctionToolCall{call}
	used.results["c"] = rows.ToolResultContent{Text: "12345", Images: []rows.ImageRef{{Path: "a"}, {Path: "b"}}}
	v := &view{groups: []*group{ask(1, 100), used, ask(3, 7)}}
	if got := v.tokens("prefix"); got != 5000+2+4000+7 {
		t.Errorf("got %d", got)
	}
	v.summarized, v.summary, v.summarySeq = true, "1234", 4
	if got := v.tokens("12345678"); got != 100+100+2+4000+7+1+2 {
		t.Errorf("after a summary: got %d", got)
	}
	if got := tokensOf("😀😀", "x"); got != 2 {
		t.Errorf("UTF-16 units: got %d", got)
	}
}

func TestSummaryPromptIsFrozen(t *testing.T) {
	sum := sha256.Sum256([]byte(summaryPrompt))
	if got := hex.EncodeToString(sum[:]); got != "697dd35dbb0a76f8f3669480b006e52709af562c9db98fb4b668ad792d3537ad" {
		t.Error(got)
	}
}

func TestRunNeedsADispatcherAndATakenInput(t *testing.T) {
	r, err := New(Deps{Gen: testkit.Generation(t), Secrets: redact.NewSet()})
	if err != nil {
		t.Fatal(err)
	}
	if r.limit != 219136 {
		t.Errorf("compaction at %d", r.limit)
	}
	if _, err := r.Run(testkit.Context(t), contracts.Turn{}); err == nil {
		t.Error("a turn ran without a dispatcher")
	}
	r.SetDispatcher(struct{ contracts.ToolDispatcher }{})
	if _, err := r.Run(testkit.Context(t), contracts.Turn{}); err == nil {
		t.Error("an input that waits was run")
	}
	if _, err := r.Run(testkit.Context(t), contracts.Turn{Input: rows.Message{
		Seq: number(1), Content: json.RawMessage(`{"payload":{}}`),
	}}); err == nil {
		t.Error("an input without a text was run")
	}
}
