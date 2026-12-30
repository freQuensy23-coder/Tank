//go:build integration || docker

package serve_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

const (
	finalAnswer = "The fee switch is live"
	interrupted = "was interrupted; its effect is unknown"
	dateDelay   = 75 * time.Second
	script      = `sleep 3; python3 - <<'PY'
import sys
sys.path.insert(0, "/home/user/.skills/tank-data")
from tank_data import ch, q
print("news", q("SELECT count(*) AS n FROM items WHERE status <> 'EVIDENCE'")[0]["n"])
print("story", q("SELECT e.statement AS s FROM events e JOIN items i USING (event_id)")[0]["s"])
print("klines", ch("SELECT count() AS n FROM mkt.klines_1m WHERE venue = {venue:String}", venue="none")[0]["n"])
PY`
)

type item struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Name      string          `json:"name"`
	CallID    string          `json:"call_id"`
	Arguments string          `json:"arguments"`
	Content   json.RawMessage `json:"content"`
	Output    json.RawMessage `json:"output"`
}

type request struct {
	Input []item `json:"input"`
}

type call struct{ tool, arguments, output string }

func plain(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &parts)
	var whole strings.Builder
	for _, part := range parts {
		whole.WriteString(part.Text)
	}
	return whole.String()
}

func (r request) turn() (kind, itemID string, made []call) {
	last := -1
	for i, one := range r.Input {
		if one.Role == "user" {
			last = i
		}
	}
	if last < 0 {
		return "", "", nil
	}
	var content struct {
		Message struct {
			Kind   string `json:"kind"`
			ItemID string `json:"item_id"`
		} `json:"message"`
	}
	kind = "QUESTION"
	if json.NewDecoder(strings.NewReader(plain(r.Input[last].Content))).Decode(&content) == nil && content.Message.Kind != "" {
		kind = content.Message.Kind
	}
	return kind, content.Message.ItemID, r.made(r.Input[last+1:])
}

func (r request) made(input []item) []call {
	var made []call
	for _, one := range input {
		if one.Type != "function_call" {
			continue
		}
		next := call{tool: one.Name, arguments: one.Arguments}
		for _, result := range input {
			if result.Type == "function_call_output" && result.CallID == one.CallID {
				next.output = plain(result.Output)
			}
		}
		made = append(made, next)
	}
	return made
}

func (w *world) model(out http.ResponseWriter, req *http.Request) {
	raw, _ := io.ReadAll(req.Body)
	var asked request
	if err := json.Unmarshal(raw, &asked); err != nil {
		w.problem("the model request is not readable: %v", err)
	}
	w.mu.Lock()
	w.asked++
	number := w.asked
	kind, _, made := asked.turn()
	w.requests.Write(raw)
	for _, one := range made {
		w.outputs += one.output + "\n"
	}
	w.mu.Unlock()
	tool, arguments := w.next(asked, kind, made)
	w.step(req.Context(), "model:"+kind+":"+tool)
	answer := object{
		"type": "message", "id": fmt.Sprintf("msg_%d", number), "role": "assistant", "status": "completed", "phase": "final_answer",
		"content": []any{object{"type": "output_text", "text": arguments, "annotations": []any{}}},
	}
	if tool != "final" {
		answer = object{
			"type": "function_call", "id": fmt.Sprintf("fc_%d", number), "call_id": fmt.Sprintf("call_%d", number),
			"name": tool, "status": "completed", "arguments": arguments,
		}
	}
	if tool == "bash" {
		w.later("sandbox:"+kind, 1500*time.Millisecond)
	}
	response, _ := json.Marshal(object{"type": "response.completed", "response": object{
		"id": fmt.Sprintf("resp_%d", number), "object": "response", "model": "gpt-6.1-sol", "status": "completed", "output": []any{answer},
		"usage": object{"input_tokens": 100, "output_tokens": 10, "total_tokens": 110},
	}})
	out.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(out, "event: response.completed\ndata: %s\n\n", response)
}

var plans = map[string][]string{
	"NEW_ITEM":   {"web_search", "bash", "get_market_truth", "schedule_milestone", "decide"},
	"ITEM_ADDED": {"decide"},
	"MILESTONE":  {"get_event", "decide"},
	"QUESTION":   {"bash"},
}

func (w *world) seen() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.outputs
}

func (w *world) requested() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.requests.String()
}

func (w *world) next(r request, kind string, made []call) (tool, arguments string) {
	plan, known := plans[kind]
	if w.replaying {
		plan = []string{"bash", "decide"}
	}
	if !known {
		w.problem("unexpected input %s", kind)
	}
	if len(made) > len(plan)+4 {
		w.problem("the model keeps calling in a %s turn: %+v", kind, made[len(made)-1])
		return "final", "I give up"
	}
	for _, tool := range plan {
		if !slices.ContainsFunc(made, func(c call) bool { return c.tool == tool && !strings.Contains(c.output, interrupted) }) {
			return tool, w.arguments(tool, kind)
		}
	}
	for _, c := range made {
		if strings.Contains(c.output, `"error":`) || strings.Contains(c.output, "Traceback") || strings.HasPrefix(c.output, "Error") && !strings.Contains(c.output, interrupted) {
			w.problem("%s %s: %s", kind, c.tool, c.output)
		}
	}
	if kind == "QUESTION" {
		return "final", finalAnswer
	}
	return "final", "Done with " + kind
}

func at(after time.Duration) string {
	return clock.System{}.Now().Add(after).UTC().Truncate(time.Second).Format(time.RFC3339)
}

func (w *world) arguments(tool, kind string) string {
	made := object{}
	switch tool {
	case "web_search":
		made = object{"query": "Uniswap fee switch"}
	case "bash":
		made = object{"command": script}
		if w.replaying {
			made = object{"command": replayScript}
		}
	case "decide":
		made = silentDecision()
		if kind == "NEW_ITEM" && !w.replaying {
			made = object{
				"decision": "SEND", "reason": "It is new, large and true.", "statement": "Uniswap switches the protocol fee on.",
				"text":       "Uniswap switched the protocol fee on for UNI. Read the rate in the fee contract.",
				"source_url": "https://tether.io/news/fee", "token_ids": []any{"uniswap:UNI"},
			}
		}
	case "get_market_truth":
		made = object{"token_ids": []any{"uniswap:UNI"}}
	case "schedule_milestone":
		made = object{"milestone": "First day of fees", "due_at": at(dateDelay)}
	}
	raw, _ := json.Marshal(made)
	return string(raw)
}
