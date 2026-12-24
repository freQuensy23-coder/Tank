//go:build integration

package sessionimport

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/agent/loop"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type item struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	ID        string          `json:"id"`
	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Content   json.RawMessage `json:"content"`
	Output    json.RawMessage `json:"output"`
}

type idle struct{ contracts.ToolDispatcher }

func (w *world) turn(session, answer string) []item {
	w.t.Helper()
	ctx := testkit.Context(w.t)
	var asked struct {
		Input []item `json:"input"`
	}
	transport := testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &asked); err != nil {
			return nil, err
		}
		body := `{"id":"r","object":"response","model":"m","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant",` +
			`"status":"completed","content":[{"type":"output_text","text":"` + answer + `","annotations":[]}]}],` +
			`"usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}`
		return &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: req,
		}, nil
	})
	gen, clock, log := testkit.Generation(w.t), testkit.Clock(), slog.New(slog.DiscardHandler)
	client, err := llm.New(context.Background(), llm.Deps{Gen: gen, Transport: transport, Clock: clock, Log: log})
	must(w.t, err)
	runner, err := loop.New(loop.Deps{Store: w.store, Gen: gen, Clock: clock, Log: log, Model: client})
	must(w.t, err)
	runner.SetDispatcher(idle{})
	text := "the next message"
	var taken *rows.Message
	must(w.t, w.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		key := "telegram:999999"
		if _, err := agentdb.AddInput(ctx, tx, rows.Message{
			SessionID: session, Kind: rows.MessageInput, DedupKey: &key, Content: json.RawMessage(`{"payload":{}}`), CreatedAt: testkit.Now(),
		}); err != nil {
			return err
		}
		waiting, err := agentdb.Waiting(ctx, tx, session)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(waiting, func(m rows.Message) bool { return *m.DedupKey == key })
		content, err := json.Marshal(rows.InputContent{Payload: json.RawMessage(`{}`), Text: &text})
		if err != nil {
			return err
		}
		taken, err = agentdb.Take(ctx, tx, waiting[at].ID, content)
		return err
	}))
	got, err := runner.Run(ctx, contracts.Turn{
		Session: rows.Session{SessionID: session}, Input: *taken, Kind: contracts.UserQuestion,
		Prompt: contracts.PromptBundle{System: "system prompt"},
	})
	must(w.t, err)
	same(w.t, "answer", got, answer)
	return asked.Input
}

func TestTheNextTurnSendsAValidHistory(t *testing.T) {
	w := converted(t)
	w.exportAll()
	w.convert()
	_, err := w.run(true)
	must(t, err)
	sent := w.turn(good, "go on")
	var shape []string
	open := map[string]bool{}
	for _, i := range sent {
		switch i.Type {
		case "function_call":
			if len(i.CallID) > mostCallID || open[i.CallID] || i.ID != "" || !json.Valid([]byte(i.Arguments)) {
				t.Errorf("call %+v", i)
			}
			open[i.CallID] = true
			shape = append(shape, "call:"+i.Name)
		case "function_call_output":
			if !open[i.CallID] {
				t.Errorf("a result without a call: %+v", i)
			}
			delete(open, i.CallID)
			shape = append(shape, "result")
		case "reasoning":
			t.Error("reasoning was imported")
		default:
			shape = append(shape, i.Role)
		}
	}
	if len(open) > 0 {
		t.Errorf("calls without a result: %v", open)
	}
	same(t, "history", strings.Join(shape, " "),
		"system user user assistant call:get_event call:bash call:mcp__news__find result result result assistant user assistant user")
	texts := make([]string, len(sent))
	for i := range sent {
		texts[i] = string(sent[i].Content) + string(sent[i].Output)
	}
	for at, part := range map[int]string{1: "was moved here", 2: "Question one", 10: "Answer one", 11: "Question two", 13: "the next message"} {
		if !strings.Contains(texts[at], part) {
			t.Errorf("message %d is %s, want %q", at, texts[at], part)
		}
	}
}

func TestASessionThatWasNotImportedStartsEmpty(t *testing.T) {
	w := converted(t)
	w.exportAll()
	w.convert()
	_, err := w.run(true)
	must(t, err)
	sent := w.turn(bad, "hello")
	if len(sent) != 2 || sent[0].Role != "system" || !strings.Contains(string(sent[1].Content), "the next message") {
		t.Errorf("%+v", sent)
	}
}
