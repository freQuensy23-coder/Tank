package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	answered = `{"id":"r1","object":"response","status":"completed","model":"gpt-6.1-sol","output":[
		{"type":"reasoning","id":"rs1","summary":[{"type":"summary_text","text":"thought"}],"encrypted_content":"blob"},
		{"type":"message","id":"m1","role":"assistant","status":"completed","phase":"commentary",
		 "content":[{"type":"output_text","text":"working","annotations":[]}]},
		{"type":"function_call","id":"f1","call_id":"c1","name":"bash","arguments":"{\"command\":\"ls\"}","status":"completed"}],
		"usage":{"input_tokens":120,"output_tokens":7,"total_tokens":127,
		 "input_tokens_details":{"cached_tokens":100},"output_tokens_details":{"reasoning_tokens":3}}}`
	overflowing = `{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"secret prompt text"}}`
)

type reply struct {
	status int
	body   string
	header http.Header
	err    error
}

type script struct {
	replies []reply
	bodies  []map[string]any
	raw     []string
	urls    []string
	headers []http.Header
}

func (s *script) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	s.raw, s.bodies = append(s.raw, string(raw)), append(s.bodies, body)
	s.urls, s.headers = append(s.urls, req.URL.String()), append(s.headers, req.Header)
	next := s.replies[0]
	s.replies = s.replies[1:]
	if next.err != nil {
		return nil, next.err
	}
	header := http.Header{"Content-Type": {"application/json"}}
	for name, values := range next.header {
		header[name] = values
	}
	return &http.Response{
		StatusCode: next.status, Header: header, Body: io.NopCloser(strings.NewReader(next.body)), Request: req,
	}, nil
}

type patient struct {
	*clock.Fake
	waits []time.Duration
}

func (p *patient) Sleep(ctx context.Context, d time.Duration) error {
	p.waits = append(p.waits, d)
	return p.Fake.Sleep(ctx, d)
}

func client(t *testing.T, replies ...reply) (*llm.Client, *script, *patient) {
	t.Helper()
	s, waiting := &script{replies: replies}, &patient{Fake: testkit.Clock()}
	c, err := llm.New(context.Background(), llm.Deps{
		Config:    llm.Config{Model: "gpt-6.1-sol", ReasoningEffort: "medium"},
		Transport: s,
		Clock:     waiting,
		Log:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, s, waiting
}

func hello() llm.Request {
	return llm.Request{Messages: []llm.Message{schema.UserAgenticMessage("hello")}, CacheKey: "SES-1"}
}

func status(kind, rest string) string {
	return `{"id":"r","object":"response","status":"` + kind + `","output":[]` + rest + `}`
}

func TestToolsLeaveStrictnessToTheServer(t *testing.T) {
	tools, err := llm.Tools([]contracts.ToolSchema{{Name: "bash", Parameters: json.RawMessage(`{"type":"object"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"type":"function","name":"bash","description":"","parameters":{"type":"object"}}]`; string(tools) != want {
		t.Errorf("without a strict field the server holds the arguments to the schema: got %s", tools)
	}
}

func TestRequestShape(t *testing.T) {
	c, s, _ := client(t, reply{status: 200, body: answered})
	tools, err := llm.Tools([]contracts.ToolSchema{{
		Name: "bash", Description: "Run <it>", Parameters: json.RawMessage(`{"type":"object","z":1,"a":2}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	r := hello()
	r.Tools = tools
	if _, err := c.Generate(testkit.Context(t), r); err != nil {
		t.Fatal(err)
	}
	body := s.bodies[0]
	for name, want := range map[string]any{
		"model": "gpt-6.1-sol", "store": false, "parallel_tool_calls": true, "prompt_cache_key": "SES-1",
	} {
		if body[name] != want {
			t.Errorf("%s is %v", name, body[name])
		}
	}
	reasoning, _ := body["reasoning"].(map[string]any)
	if reasoning["effort"] != "medium" || reasoning["summary"] != "auto" {
		t.Errorf("reasoning %v", reasoning)
	}
	if include, _ := body["include"].([]any); len(include) != 1 || include[0] != "reasoning.encrypted_content" {
		t.Errorf("include %v", body["include"])
	}
	if _, given := body["stream"]; given {
		t.Error("a streaming request")
	}
	if !strings.Contains(s.raw[0], `{"type":"object","z":1,"a":2}`) || strings.Contains(s.raw[0], `"strict"`) {
		t.Error("the parameters of a tool were rewritten")
	}
	if s.urls[0] != "http://codex.internal/v1/responses" || s.headers[0].Get("Authorization") != "" {
		t.Errorf("url %s", s.urls[0])
	}
}

func TestARequestMayAskForAnotherEffort(t *testing.T) {
	c, s, _ := client(t, reply{status: 200, body: answered}, reply{status: 200, body: answered})
	r := hello()
	r.Effort = "high"
	for _, request := range []llm.Request{r, hello()} {
		if _, err := c.Generate(testkit.Context(t), request); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{"high", "medium"} {
		if reasoning, _ := s.bodies[i]["reasoning"].(map[string]any); reasoning["effort"] != want || reasoning["summary"] != "auto" {
			t.Errorf("request %d: reasoning %v, want the effort %s", i, reasoning, want)
		}
	}
}

func TestAnswerKeepsReasoningPhaseAndTokensThroughStorage(t *testing.T) {
	c, s, _ := client(t, reply{status: 200, body: answered}, reply{status: 200, body: answered})
	first, err := c.Generate(testkit.Context(t), hello())
	if err != nil {
		t.Fatal(err)
	}
	if *first.TokensIn != 120 || *first.TokensOut != 7 || first.Cut {
		t.Fatalf("got %d %d %v", *first.TokensIn, *first.TokensOut, first.Cut)
	}
	stored, err := json.Marshal(first.Message)
	if err != nil {
		t.Fatal(err)
	}
	loaded := &schema.AgenticMessage{}
	if err := json.Unmarshal(stored, loaded); err != nil {
		t.Fatal(err)
	}
	r := hello()
	r.Messages = append(r.Messages, loaded, &schema.AgenticMessage{
		Role: schema.AgenticRoleTypeUser,
		ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.FunctionToolResult{
			CallID: "c1", Name: "bash", Content: []*schema.FunctionToolResultContentBlock{{
				Type: schema.FunctionToolResultContentBlockTypeText, Text: &schema.UserInputText{Text: "file\x00"},
			}},
		})},
	})
	if _, err := c.Generate(testkit.Context(t), r); err != nil {
		t.Fatal(err)
	}
	items, _ := s.bodies[1]["input"].([]any)
	if len(items) != 5 {
		t.Fatalf("%d items", len(items))
	}
	at := func(i int) map[string]any { item, _ := items[i].(map[string]any); return item }
	if at(1)["encrypted_content"] != "blob" || at(1)["id"] != "rs1" {
		t.Errorf("reasoning %v", at(1))
	}
	if at(2)["phase"] != "commentary" || at(2)["id"] != "m1" {
		t.Errorf("message %v", at(2))
	}
	if at(3)["arguments"] != `{"command":"ls"}` || at(4)["call_id"] != "c1" {
		t.Errorf("call %v, result %v", at(3), at(4))
	}
	if !strings.Contains(s.raw[1], `file\u0000`) {
		t.Error("a zero character was lost")
	}
}

func TestMissingUsageIsUnknown(t *testing.T) {
	c, _, _ := client(t, reply{status: 200, body: status("completed", "")})
	got, err := c.Generate(testkit.Context(t), hello())
	if err != nil || got.TokensIn != nil || got.TokensOut != nil || got.Message.ResponseMeta.TokenUsage != nil {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestCutResponseIsAnAnswer(t *testing.T) {
	c, _, _ := client(t, reply{status: 200, body: status("incomplete", `,"incomplete_details":{"reason":"max_output_tokens"}`)})
	got, err := c.Generate(testkit.Context(t), hello())
	if err != nil || !got.Cut {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestFailures(t *testing.T) {
	refusal := `{"id":"r","object":"response","status":"completed","output":[{"type":"message","id":"m","role":"assistant",
		"status":"completed","content":[{"type":"refusal","refusal":"secret prompt text"}]}]}`
	for name, c := range map[string]struct {
		reply         reply
		class, finish string
		requests      int
		overflow      bool
	}{
		"filter": {reply{status: 200, body: status("incomplete", `,"incomplete_details":{"reason":"content_filter"}`)},
			"content_filter", "content-filter", 1, false},
		"other reason": {reply{status: 200, body: status("incomplete", `,"incomplete_details":{"reason":"else"}`)},
			"incomplete", "", 1, false},
		"cancelled": {reply{status: 200, body: status("cancelled", "")}, "cancelled", "", 1, false},
		"unknown":   {reply{status: 200, body: status("new_status", "")}, "new_status", "", 1, false},
		"refusal":   {reply{status: 200, body: refusal}, "refusal", "", 1, false},
		"server": {reply{status: 200, body: status("failed", `,"error":{"code":"server_error","message":"secret prompt text"}`)},
			"server_error", "", 3, false},
		"overloaded": {reply{status: 200, body: status("failed", `,"error":{"code":"server_is_overloaded","message":"x"}`)},
			"server_is_overloaded", "", 3, false},
		"failed without a code": {reply{status: 200, body: status("failed", "")}, "failed", "", 3, false},
		"prompt": {reply{status: 200, body: status("failed", `,"error":{"code":"invalid_prompt","message":"x"}`)},
			"invalid_prompt", "", 1, false},
		"overflow":        {reply{status: 400, body: overflowing}, "context_length_exceeded", "", 1, true},
		"overflow status": {reply{status: 200, body: status("failed", `,"error":{"code":"x","message":"exceeds the context window"}`)}, "context_length_exceeded", "", 1, true},
		"gateway":         {reply{status: 503, body: `{"error":{"type":"codex_gateway_error","code":"codex_upstream_unavailable","message":"x"}}`}, "codex_upstream_unavailable", "", 3, false},
		"bad request":     {reply{status: 400, body: `{"error":{"message":"secret prompt text"}}`}, "http_400", "", 1, false},
		"forbidden":       {reply{status: 403, body: `<html>`}, "http_403", "", 1, false},
		"network":         {reply{err: io.ErrUnexpectedEOF}, "", "", 3, false},
	} {
		t.Run(name, func(t *testing.T) {
			model, s, waiting := client(t, c.reply, c.reply, c.reply)
			_, err := model.Generate(testkit.Context(t), hello())
			var failure *contracts.TurnFailure
			if !errors.As(err, &failure) || fault.KindOf(err) != "TurnFailure" {
				t.Fatalf("got %v", err)
			}
			if c.class != "" && failure.Type != c.class || failure.FinishReason != c.finish || failure.EventType != "session.error" {
				t.Errorf("got %+v", failure)
			}
			if len(s.bodies) != c.requests || llm.Overflowed(err) != c.overflow {
				t.Errorf("%d requests, overflow %v", len(s.bodies), llm.Overflowed(err))
			}
			if c.requests == 3 && !slices.Equal(waiting.waits, []time.Duration{2 * time.Second, 4 * time.Second}) {
				t.Errorf("waited %v", waiting.waits)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(failure.Reason, "secret") {
				t.Error("a request text is in the error")
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	limited := func(seconds string) reply {
		return reply{status: 429, body: `{"error":{"code":"usage_limit_reached"}}`, header: http.Header{"Retry-After": {seconds}}}
	}
	c, s, waiting := client(t, limited("7"), reply{status: 200, body: answered})
	if _, err := c.Generate(testkit.Context(t), hello()); err != nil {
		t.Fatal(err)
	}
	if len(s.bodies) != 2 || !slices.Equal(waiting.waits, []time.Duration{7 * time.Second}) {
		t.Errorf("%d requests, waited %v", len(s.bodies), waiting.waits)
	}
	c, s, waiting = client(t, limited("3600"))
	_, err := c.Generate(testkit.Context(t), hello())
	var retry fault.Retryable
	if !errors.As(err, &retry) || retry.RetryAfter() != time.Hour || len(s.bodies) != 1 || len(waiting.waits) != 0 {
		t.Errorf("got %v after %d requests", err, len(s.bodies))
	}
}

func TestAnUnavailableModel(t *testing.T) {
	broken := func(code string) reply {
		return reply{status: 502, body: `{"error":{"type":"codex_gateway_error","code":"` + code + `","message":"x"}}`}
	}
	for name, c := range map[string]struct {
		reply reply
		want  bool
	}{
		"usage limit":     {reply{status: 429, body: `{"error":{"code":"upstream_error"}}`}, true},
		"server error":    {reply{status: 500, body: `{}`}, true},
		"proxy error":     {reply{status: 502, body: `<html>`}, true},
		"cloudflare":      {reply{status: 522, body: `<html>`}, true},
		"no connection":   {broken("codex_upstream_unavailable"), true},
		"cut stream":      {broken("codex_stream_incomplete"), true},
		"busy in stream":  {reply{status: 200, body: status("failed", `,"error":{"code":"server_is_overloaded","message":"x"}`)}, true},
		"broken gateway":  {broken("codex_gateway_failed"), false},
		"error event":     {broken("codex_stream_failed"), false},
		"conflict":        {reply{status: 409, body: `{}`}, false},
		"refused key":     {reply{status: 401, body: `{}`}, false},
		"bad request":     {reply{status: 400, body: `{}`}, false},
		"failed response": {reply{status: 200, body: status("failed", `,"error":{"code":"other","message":"x"}`)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			model, _, _ := client(t, c.reply, c.reply, c.reply)
			if _, err := model.Generate(testkit.Context(t), hello()); err == nil || llm.Unavailable(err) != c.want {
				t.Errorf("got %v, unavailable %v", err, llm.Unavailable(err))
			}
		})
	}
}

func TestASilentModelIsReportedAfterOneTry(t *testing.T) {
	waiting, requests := &patient{Fake: testkit.Clock()}, 0
	c, err := llm.New(context.Background(), llm.Deps{
		Config: llm.Config{Model: "gpt-6.1-sol"}, Clock: waiting, Log: slog.New(slog.DiscardHandler),
		Transport: testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			waiting.Advance(2 * time.Minute)
			return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Generate(testkit.Context(t), hello())
	var failure *contracts.TurnFailure
	if !errors.As(err, &failure) || !failure.Unavailable || failure.Lost != 2*time.Minute || requests != 1 {
		t.Fatalf("got %+v after %d requests", failure, requests)
	}
}

func TestCancelledRequestIsNotAFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(testkit.Context(t))
	c, err := llm.New(context.Background(), llm.Deps{
		Config: llm.Config{Model: "gpt-6.1-sol"}, Clock: testkit.Clock(), Log: slog.New(slog.DiscardHandler),
		Transport: testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			cancel()
			<-req.Context().Done()
			return nil, req.Context().Err()
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Generate(ctx, hello())
	var failure *contracts.TurnFailure
	if !errors.Is(err, context.Canceled) || errors.As(err, &failure) {
		t.Fatalf("got %v", err)
	}
}

func TestPartsOfOneMessageAreSentAsOneItem(t *testing.T) {
	c, s, _ := client(t, reply{status: 200, body: `{"id":"r1","object":"response","status":"completed","output":[
		{"type":"message","id":"m1","role":"assistant","status":"completed","phase":"final_answer","content":[
		 {"type":"output_text","text":"one","annotations":[]},{"type":"output_text","text":"two","annotations":[]}]},
		{"type":"message","id":"m2","role":"assistant","status":"completed","content":[
		 {"type":"output_text","text":"three","annotations":[]}]}]}`}, reply{status: 200, body: answered})
	first, err := c.Generate(testkit.Context(t), hello())
	if err != nil {
		t.Fatal(err)
	}
	r := hello()
	r.Messages = append(r.Messages, first.Message)
	if _, err := c.Generate(testkit.Context(t), r); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Input []struct {
			ID, Phase string
			Content   json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(s.raw[1]), &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Input) != 3 || sent.Input[1].ID != "m1" || sent.Input[1].Phase != "final_answer" || sent.Input[2].ID != "m2" {
		t.Fatalf("sent %s", s.raw[1])
	}
	var parts []struct{ Text string }
	if err := json.Unmarshal(sent.Input[1].Content, &parts); err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0].Text != "one" || parts[1].Text != "two" {
		t.Errorf("parts %+v", parts)
	}
}
