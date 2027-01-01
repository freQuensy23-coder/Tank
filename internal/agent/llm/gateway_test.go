package llm_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/codexgw"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestThroughTheCodexGateway(t *testing.T) {
	gen := testkit.Generation(t)
	path := gen.Settings().CodexAuthPath
	access := "FAKE." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":4102444800}`)) + ".FAKE"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"auth_mode":"chatgpt","tokens":{"access_token":"`+access+
		`","refresh_token":"FAKE-refresh","account_id":"FAKE-account"},"last_refresh":"2026-12-24T00:00:00+00:00"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var sent []map[string]any
	answers := []string{
		"data: {\"type\":\"response.completed\",\"response\":" + strings.Join(strings.Fields(answered), " ") + "}\n\n",
		`{"error":{"code":"context_length_exceeded","message":"x"}}`,
	}
	gateway, err := codexgw.New(codexgw.Deps{
		Gen: gen, Clock: testkit.Clock(), Log: slog.New(slog.DiscardHandler),
		Transport: testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				return nil, err
			}
			next := answers[len(sent)]
			sent = append(sent, body)
			status, kind := http.StatusOK, "text/event-stream"
			if len(sent) == 2 {
				status, kind = http.StatusBadRequest, "application/json"
			}
			return &http.Response{
				StatusCode: status, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(next)), Request: req,
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := llm.New(context.Background(), llm.Deps{
		Config:    llm.Config{Model: "gpt-6.1-sol", ReasoningEffort: "medium"},
		Transport: gateway.RoundTripper(),
		Clock:     testkit.Clock(),
		Log:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := llm.Tools([]contracts.ToolSchema{{Name: "bash", Parameters: json.RawMessage(`{"type":"object"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	r := llm.Request{
		Messages: []llm.Message{schema.SystemAgenticMessage("rules"), schema.UserAgenticMessage("q")}, Tools: tools, CacheKey: "SES-1",
	}
	got, err := c.Generate(testkit.Context(t), r)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Message.ContentBlocks) != 3 || *got.TokensIn != 120 {
		t.Errorf("answer %+v", got)
	}
	if offered, _ := sent[0]["tools"].([]any); sent[0]["instructions"] != "rules" || len(offered) != 1 || sent[0]["store"] != false {
		t.Errorf("sent %v", sent[0])
	}
	r.Messages = append(r.Messages, got.Message)
	_, err = c.Generate(testkit.Context(t), r)
	var failure *contracts.TurnFailure
	if !llm.Overflowed(err) || !errors.As(err, &failure) {
		t.Fatalf("got %v", err)
	}
	if items, _ := sent[1]["input"].([]any); len(items) != 4 || !strings.Contains(mustJSON(t, items[2]), `"phase":"commentary"`) {
		t.Errorf("second request %v", sent[1]["input"])
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
