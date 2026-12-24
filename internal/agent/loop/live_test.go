//go:build live

package loop_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	liveHost = "127.0.0.1:18899"
	liveKey  = "LOCAL_CODEX_API_KEY"

	square = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89" +
		"\x00\x00\x00\rIDATx\xdac\xfc\xcf\xc0P\x0f\x00\x04\x85\x01\x80\x84\xa9\x8c!\x00\x00\x00\x00IEND\xaeB`\x82"
)

type proxy struct {
	*wire
	next http.RoundTripper
}

func (p proxy) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.URL.Host, out.Host = liveHost, liveHost
	out.Header.Set("Authorization", "Bearer "+os.Getenv(liveKey))
	return p.next.RoundTrip(out)
}

func liveWorld(t *testing.T) *world {
	t.Helper()
	if os.Getenv(liveKey) == "" {
		t.Fatal(liveKey + " is not set")
	}
	w := newWorld(t, nil)
	next := &http.Transport{}
	t.Cleanup(next.CloseIdleConnections)
	w.transport = proxy{w.wire, next}
	return w
}

func TestLiveTurnAndItsContinuation(t *testing.T) {
	w := liveWorld(t)
	w.bash = func(_ context.Context, command string) (string, []contracts.ImageRef, error) {
		return "the code word is heron, command " + command, []contracts.ImageRef{{Path: "/a.png"}}, nil
	}
	w.box.files["/a.png"] = square
	input := w.input("In one step issue two parallel calls: bash with {\"command\":\"ls\"} and save with {\"name\":\"a\"}. " +
		"Then answer with the code word that bash returned, in one word.")
	got, err := w.run(testkit.Context(t), input)
	must(t, err)
	if !strings.Contains(strings.ToLower(got), "heron") {
		t.Errorf("answer %q", got)
	}
	same(t, "effects", w.effects(), "a")
	for _, m := range w.journal() {
		if m.Kind == rows.MessageAssistant && (m.TokensIn == nil || *m.TokensIn == 0) {
			t.Error("no tokens")
		}
	}
	got, err = w.run(testkit.Context(t), w.input("Repeat the code word without calling a tool."))
	must(t, err)
	if !strings.Contains(strings.ToLower(got), "heron") {
		t.Errorf("answer %q", got)
	}
}

func TestLiveHistoryWithCutArguments(t *testing.T) {
	w := liveWorld(t)
	w.input("Run ls.")
	w.append(rows.Message{Kind: rows.MessageAssistant, Content: json.RawMessage(
		`{"role":"assistant","content_blocks":[{"type":"function_tool_call","function_tool_call":` +
			`{"call_id":"call_cut","name":"bash","arguments":"{\"comm"}}]}`)})
	got, err := w.run(testkit.Context(t), w.input("Reply with exactly: pong"))
	must(t, err)
	same(t, "answer", got, "pong")
}

func TestLiveCompaction(t *testing.T) {
	w := liveWorld(t)
	w.input("The project is called Heron.")
	w.append(rows.Message{Kind: rows.MessageAssistant, Content: json.RawMessage(
		`{"role":"assistant","content_blocks":[{"type":"function_tool_call","function_tool_call":` +
			`{"call_id":"call_1","name":"bash","arguments":"{\"command\":\"ls\"}"}}]}`)})
	w.crowd(full)
	got, err := w.run(testkit.Context(t), w.input("What is the project called? One word, no tools."))
	must(t, err)
	if !strings.Contains(strings.ToLower(got), "heron") {
		t.Errorf("answer %q", got)
	}
	same(t, "summaries", strings.Count(w.shape(), "SUMMARY"), 1)
}
