//go:build integration || live

package loop_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/agent/loop"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	session     = "SES-1"
	story       = "EVT-1"
	patience    = time.Minute
	full        = 200000
	secret      = "very-secret-value-0123456789"
	interrupted = "Error: the process running this command was interrupted; its effect is unknown. " +
		"Check the state before running it again."
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type item struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Phase     string          `json:"phase"`
	CallID    string          `json:"call_id"`
	Arguments string          `json:"arguments"`
	Content   json.RawMessage `json:"content"`
	Output    json.RawMessage `json:"output"`
	Encrypted string          `json:"encrypted_content"`
}

type request struct {
	Input    []item          `json:"input"`
	Tools    json.RawMessage `json:"tools"`
	CacheKey string          `json:"prompt_cache_key"`

	Reasoning struct {
		Effort string `json:"effort"`
	} `json:"reasoning"`
}

func (r request) compaction() bool { return strings.HasSuffix(r.CacheKey, ":compaction") }

func (r request) kinds() string {
	var kinds []string
	for _, i := range r.Input {
		switch i.Type {
		case "function_call":
			kinds = append(kinds, "call:"+i.CallID)
		case "function_call_output":
			kinds = append(kinds, "result:"+i.CallID)
		case "reasoning":
			kinds = append(kinds, "reasoning")
		default:
			kinds = append(kinds, i.Role)
		}
	}
	return strings.Join(kinds, " ")
}

func (r request) output(callID string) string {
	for _, i := range r.Input {
		if i.Type == "function_call_output" && i.CallID == callID {
			return string(i.Output)
		}
	}
	return ""
}

type brain func(ctx context.Context, r request) (body string, err error)

type wire struct {
	mu    sync.Mutex
	think brain
	seen  []request
}

func (w *wire) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	var asked request
	if err := json.Unmarshal(raw, &asked); err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.seen = append(w.seen, asked)
	w.mu.Unlock()
	body, err := w.think(req.Context(), asked)
	if err != nil {
		return nil, err
	}
	status := http.StatusOK
	if strings.HasPrefix(body, `{"error"`) {
		status = http.StatusBadRequest
	}
	return &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: req,
	}, nil
}

func (w *wire) requests() []request {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.seen)
}

func inOrder(bodies ...string) brain {
	next := 0
	return func(context.Context, request) (string, error) {
		next++
		if next > len(bodies) {
			return "", fmt.Errorf("request %d was not expected", next)
		}
		return bodies[next-1], nil
	}
}

func quoted(text string) string {
	raw, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func says(id, text string) string {
	return `{"type":"message","id":"` + id + `","role":"assistant","status":"completed","phase":"final_answer",` +
		`"content":[{"type":"output_text","text":` + quoted(text) + `,"annotations":[]}]}`
}

func calls(id, tool, arguments string) string {
	return `{"type":"function_call","id":"fc_` + id + `","call_id":"` + id + `","name":"` + tool +
		`","status":"completed","arguments":` + quoted(arguments) + `}`
}

func thinks(blob string) string {
	return `{"type":"reasoning","id":"rs_` + blob + `","summary":[],"encrypted_content":"` + blob + `"}`
}

func respond(status string, in, out int, items ...string) string {
	return fmt.Sprintf(`{"id":"r","object":"response","model":"gpt-6.1-sol",%s,"output":[%s],`+
		`"usage":{"input_tokens":%d,"output_tokens":%d,"total_tokens":%d}}`, status, strings.Join(items, ","), in, out, in+out)
}

func complete(items ...string) string { return respond(`"status":"completed"`, 100, 10, items...) }

func cut(items ...string) string {
	return respond(`"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}`, 100, 10, items...)
}

type contract struct{}

func (contract) Schemas() ([]contracts.ToolSchema, error) { return nil, nil }

func (contract) Arguments(_ context.Context, _ store.Querier, c contracts.ToolCall) (record.Record, error) {
	args, err := record.DecodeRecord(c.Raw)
	if err != nil {
		return nil, fault.Value("Tool arguments must be an object")
	}
	return args, nil
}

func (contract) Result(_ string, value any) (string, error) {
	text, err := record.Dumps(value, record.Style{SortKeys: true})
	return string(text), err
}

func (contract) Project(value any) any { return value }

func (contract) Describe(_ context.Context, _ store.Querier, value any) (any, error) {
	return value, nil
}

type box struct {
	contracts.Box
	files map[string]string
}

func (b *box) ReadFile(_ context.Context, path string, _ int64) ([]byte, error) {
	content, ok := b.files[path]
	if !ok {
		return nil, fault.Wrap(fault.FileNotFoundError, nil, "no file")
	}
	return []byte(content), nil
}

type tools []contracts.Tool

func (s tools) Tools() []contracts.Tool { return s }

type quickClock struct {
	*clock.Fake
	mu    sync.Mutex
	waits []time.Duration
	hook  func()
}

func (c *quickClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.waits = append(c.waits, d)
	hook := c.hook
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	return c.Fake.Sleep(ctx, d)
}

type world struct {
	t         *testing.T
	store     *store.Store
	gen       *config.Generation
	clock     *quickClock
	wire      *wire
	transport http.RoundTripper
	box       *box
	silent    int
	log       *bytes.Buffer
	secrets   *redact.Set

	mu   sync.Mutex
	ran  []string
	bash func(ctx context.Context, command string) (string, []contracts.ImageRef, error)

	inTx     func(ctx context.Context)
	prepared func(ctx context.Context)
	before   func(ctx context.Context, callID string)
	model    func(ctx context.Context, answer *llm.Answer)
}

func newWorld(t *testing.T, think brain) *world {
	t.Helper()
	w := worldOn(t, testkit.Postgres(t), think)
	admin := testkit.Admin(t, w.store)
	_, err := admin.Exec(testkit.Context(t),
		`CREATE TABLE public.effects (name text NOT NULL); GRANT ALL ON public.effects TO PUBLIC; GRANT USAGE ON SCHEMA public TO PUBLIC`)
	must(t, err)
	must(t, w.store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		now := testkit.Now()
		if err := eventsdb.Create(ctx, tx, rows.Event{
			EventID: story, Statement: "x", Lifecycle: rows.LifecycleOpen, KnownAt: now, LastNewsAt: now,
		}); err != nil {
			return err
		}
		return agentdb.AddSession(ctx, tx, rows.Session{
			SessionID: session, EventID: story, Status: rows.SessionOpen, OpenedAt: now, LastInputAt: now, Model: "model", PromptVersion: "p",
		})
	}))
	return w
}

func worldOn(t *testing.T, s *store.Store, think brain) *world {
	return &world{
		t: t, store: s, gen: testkit.Generation(t), clock: &quickClock{Fake: testkit.Clock()}, wire: &wire{think: think},
		box: &box{files: map[string]string{}}, log: &bytes.Buffer{}, secrets: redact.NewSet(secret),
	}
}

func (w *world) note(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ran = append(w.ran, name)
}

func (w *world) started() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.ran)
}

func (w *world) input(text string) rows.Message {
	w.t.Helper()
	key := "input:" + text
	var taken *rows.Message
	must(w.t, w.store.InTx(testkit.Context(w.t), func(ctx context.Context, tx store.Tx) error {
		if _, err := agentdb.AddInput(ctx, tx, rows.Message{
			SessionID: session, Kind: rows.MessageInput, DedupKey: &key, Content: json.RawMessage(`{"payload":{}}`),
			CreatedAt: testkit.Now(),
		}); err != nil {
			return err
		}
		waiting, err := agentdb.Waiting(ctx, tx, session)
		if err != nil {
			return err
		}
		content, err := json.Marshal(rows.InputContent{Payload: json.RawMessage(`{}`), Text: &text})
		if err != nil {
			return err
		}
		taken, err = agentdb.Take(ctx, tx, waiting[0].ID, content)
		return err
	}))
	return *taken
}

func (w *world) append(m rows.Message) int32 {
	w.t.Helper()
	m.SessionID, m.CreatedAt = session, testkit.Now()
	var seq int32
	must(w.t, w.store.InTx(testkit.Context(w.t), func(ctx context.Context, tx store.Tx) (err error) {
		seq, err = agentdb.Append(ctx, tx, m)
		return err
	}))
	return seq
}

func (w *world) handlers() tools {
	save := func(ctx context.Context, tx store.Tx, c contracts.ToolCall, args record.Record, _ any) (any, error) {
		w.note(c.Tool + ":" + c.CallID)
		name := record.Str(args, "name")
		if name == "" {
			return nil, fault.Value("A name is required")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO public.effects (name) VALUES ($1)`, name); err != nil {
			return nil, err
		}
		if w.inTx != nil {
			w.inTx(ctx)
		}
		return record.Record{"saved": name}, ctx.Err()
	}
	return tools{
		{Name: "save", Handle: save},
		{Name: "fetch", Handle: save, Prepare: func(ctx context.Context, c contracts.ToolCall, _ record.Record) (any, error) {
			w.note("network:" + c.CallID)
			if w.prepared != nil {
				w.prepared(ctx)
			}
			return nil, ctx.Err()
		}},
		{Name: "decide", Handle: func(
			ctx context.Context, tx store.Tx, c contracts.ToolCall, args record.Record, prepared any,
		) (any, error) {
			value, err := save(ctx, tx, c, args, prepared)
			if err != nil || c.Trigger == contracts.UserQuestion {
				return value, err
			}
			return contracts.Ended{Value: value}, nil
		}},
	}
}

type watched struct {
	contracts.ToolDispatcher
	w *world
}

func (d watched) Dispatch(
	ctx context.Context, c contracts.ToolCall, write contracts.ResultWriter,
) (contracts.ToolResult, error) {
	if d.w.before != nil {
		d.w.before(ctx, c.CallID)
	}
	return d.ToolDispatcher.Dispatch(ctx, c, write)
}

type hanging struct {
	contracts.ToolDispatcher
	left int
}

func (d *hanging) Dispatch(
	ctx context.Context, c contracts.ToolCall, write contracts.ResultWriter,
) (contracts.ToolResult, error) {
	if d.left > 0 {
		d.left--
		late, cancel := context.WithTimeout(ctx, 0)
		defer cancel()
		return contracts.ToolResult{}, store.Classify(late, late.Err())
	}
	return d.ToolDispatcher.Dispatch(ctx, c, write)
}

type modelHook struct {
	loop.Model
	w *world
}

func (m modelHook) Generate(ctx context.Context, r llm.Request) (*llm.Answer, error) {
	answer, err := m.Model.Generate(ctx, r)
	if err == nil && m.w.model != nil {
		m.w.model(ctx, answer)
	}
	return answer, err
}

func (w *world) runner() *loop.Runner {
	w.t.Helper()
	log := slog.New(slog.NewTextHandler(w.log, nil))
	var transport http.RoundTripper = w.wire
	if w.transport != nil {
		transport = w.transport
	}
	agent, err := w.gen.Agent()
	must(w.t, err)
	client, err := llm.New(context.Background(), llm.Deps{
		Config:    llm.Config{Model: agent.ModelID, ReasoningEffort: agent.ReasoningEffort, Replay: w.gen.Settings().Replay},
		Transport: transport,
		Clock:     w.clock,
		Log:       log,
	})
	must(w.t, err)
	builtin := func(name string) contracts.BuiltinTool {
		return contracts.BuiltinTool{
			Schema: schemaOf(name),
			Run: func(ctx context.Context, _ contracts.Box, raw json.RawMessage) (string, []contracts.ImageRef, error) {
				var args struct{ Command string }
				if err := json.Unmarshal(raw, &args); err != nil {
					return "Error: Invalid arguments: a JSON object is required", nil, nil
				}
				w.note("bash:" + args.Command)
				if w.bash != nil {
					return w.bash(ctx, args.Command)
				}
				return "ran " + args.Command, nil, nil
			},
		}
	}
	r, err := loop.New(loop.Deps{
		Store: w.store, Gen: w.gen, Clock: w.clock, Log: log, Secrets: w.secrets, Model: modelHook{client, w},
		Builtins: []contracts.BuiltinTool{builtin("bash"), builtin("read")},
	})
	must(w.t, err)
	d, err := eventtools.New(eventtools.Deps{
		Store: w.store, Contract: contract{}, Sets: []contracts.ToolSet{w.handlers()}, Secrets: w.secrets, Log: log,
	})
	must(w.t, err)
	r.SetDispatcher(watched{&hanging{d, w.silent}, w})
	return r
}

func schemaOf(name string) contracts.ToolSchema {
	return contracts.ToolSchema{Name: name, Description: name, Parameters: json.RawMessage(`{"type":"object"}`)}
}

func (w *world) turn(input rows.Message) contracts.Turn {
	return contracts.Turn{
		Session: rows.Session{SessionID: session, EventID: story}, Input: input, Kind: contracts.UserQuestion, ItemID: "ITM-1", Box: w.box,
		Prompt: contracts.PromptBundle{System: "system prompt", Tools: []contracts.ToolSchema{
			schemaOf("bash"), schemaOf("read"), schemaOf("save"), schemaOf("fetch"), schemaOf("decide"),
		}},
	}
}

func (w *world) run(ctx context.Context, input rows.Message) (string, error) {
	w.t.Helper()
	return w.runner().Run(ctx, w.turn(input))
}

func (w *world) runNews(ctx context.Context, input rows.Message) (string, error) {
	w.t.Helper()
	given := w.turn(input)
	given.Kind = contracts.NewItem
	return w.runner().Run(ctx, given)
}

func (w *world) journal() []rows.Message {
	w.t.Helper()
	found, err := store.Collect[rows.Message](testkit.Context(w.t), w.store,
		`SELECT id, session_id, seq, kind, dedup_key, priority, call_id, tool, tool_status, content, replaces_to,
tokens_in, tokens_out, created_at FROM tank.agent_messages WHERE seq IS NOT NULL ORDER BY seq`, nil)
	must(w.t, err)
	return found
}

func (w *world) shape() string {
	w.t.Helper()
	var parts []string
	for _, m := range w.journal() {
		part := string(m.Kind)
		if m.CallID != nil {
			part = *m.CallID + "=" + string(*m.ToolStatus)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func (w *world) result(callID string) rows.ToolResultContent {
	w.t.Helper()
	stored, err := agentdb.Result(testkit.Context(w.t), w.store, session, callID)
	must(w.t, err)
	if stored == nil {
		w.t.Fatalf("no result of %s", callID)
	}
	var content rows.ToolResultContent
	must(w.t, json.Unmarshal(stored.Content, &content))
	return content
}

func (w *world) effects() string {
	w.t.Helper()
	names, err := store.Collect[string](testkit.Context(w.t), w.store, `SELECT name FROM public.effects ORDER BY name`, nil)
	must(w.t, err)
	return strings.Join(names, " ")
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Errorf("%s:\n got %s\nwant %s", what, g, w)
	}
}

func (w *world) assistant(items ...string) json.RawMessage {
	w.t.Helper()
	agent, err := w.gen.Agent()
	must(w.t, err)
	client, err := llm.New(context.Background(), llm.Deps{
		Config: llm.Config{Model: agent.ModelID, ReasoningEffort: agent.ReasoningEffort}, Transport: &wire{think: inOrder(complete(items...))}, Clock: w.clock, Log: slog.New(slog.DiscardHandler),
	})
	must(w.t, err)
	answer, err := client.Generate(testkit.Context(w.t), llm.Request{Messages: []llm.Message{schema.UserAgenticMessage("x")}})
	must(w.t, err)
	raw, err := json.Marshal(answer.Message)
	must(w.t, err)
	return raw
}

func number(n int32) *int32 { return &n }

func (w *world) crowd(tokens int32) {
	w.t.Helper()
	filler := strings.Repeat("word ", 8000)
	for i := range 5 {
		w.input(fmt.Sprintf("old question %d", i))
		w.append(rows.Message{
			Kind: rows.MessageAssistant, Content: w.assistant(says(fmt.Sprintf("old%d", i), filler)),
			TokensIn: number(tokens), TokensOut: number(20000),
		})
	}
}
