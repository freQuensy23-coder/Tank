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
	finalAnswer     = "The fee switch is live"
	researchVerdict = "Important: the switch pays the holders"
	interrupted     = "was interrupted; its effect is unknown"
	watchDelay      = 75 * time.Second
	script          = `sleep 3; python3 - <<'PY'
import os, urllib.parse, httpx, psycopg
url = os.environ["TANK_DB_URL"]
with psycopg.connect(url) as c:
    print("news", c.execute("SELECT count(*) FROM items WHERE status <> 'EVIDENCE'").fetchone()[0])
    print("fact", c.execute("SELECT facts->0->>'fact_id' FROM event_items WHERE link = 'ORIGIN'").fetchone()[0])
password = urllib.parse.unquote(urllib.parse.urlsplit(url).password)
answer = httpx.post("http://clickhouse:8123", content="SELECT count() FROM mkt.klines_1m",
                    headers={"X-ClickHouse-User": "tank_agent", "X-ClickHouse-Key": password})
print("klines", answer.status_code, answer.text.strip())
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
	if json.Unmarshal([]byte(plain(r.Input[last].Content)), &content) == nil && content.Message.Kind != "" {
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
	"NEW_ITEM": {
		"web_search", "record_event", "bash", "set_assessment", "set_beneficiaries", "get_market_truth", "get_decision",
		"publish_card",
	},
	"RESEARCH":        {"set_watch_condition", "publish_research"},
	"ITEM_ADDED":      {"add_observation"},
	"CONDITION_FIRED": {"get_event"},
	"QUESTION":        {"bash"},
}

func (w *world) seen() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.outputs
}

func (w *world) next(r request, kind string, made []call) (tool, arguments string) {
	plan, known := plans[kind]
	if w.replaying {
		plan = []string{"bash", "record_event"}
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
			return tool, w.arguments(tool, r)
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

func (w *world) arguments(tool string, r request) string {
	made := object{}
	if w.replaying && tool == "record_event" {
		made = noEvent()
		tool = ""
	}
	if w.replaying && tool == "bash" {
		made = object{"command": replayScript}
		tool = ""
	}
	switch tool {
	case "web_search":
		made = object{"query": "Uniswap fee switch"}
	case "bash":
		made = object{"command": script}
	case "record_event":
		made = object{
			"is_event": true, "statement": "Uniswap launches a fee switch", "certainty": "HIGH",
			"certainty_reason": "The company says so", "entities": []any{}, "token_ids": []any{"uniswap:UNI"},
			"freshness": "FRESH", "next_milestone": nil, "event_time": object{"value": nil, "precision": "UNKNOWN", "quote": nil},
			"public_at":       object{"value": at(-time.Minute), "precision": "EXACT", "quote": nil, "basis": "Company post"},
			"checked_sources": []any{"https://tether.io/news/fee"},
			"claims": []any{object{
				"type": "FACT", "state_claim": nil, "quote": "Uniswap launches a fee switch", "subject": "Uniswap",
				"predicate": "launches", "object": "fee switch", "directionality": "BOTH", "evidence_class": "PRIMARY_FACT", "verified": true,
			}},
		}
	case "add_observation":
		made = object{
			"link": "CORROBORATION", "claims": []any{}, "freshness": "FRESH",
			"public_at": object{"value": at(-time.Minute), "precision": "EXACT", "quote": nil, "basis": "Post"},
		}
	case "set_assessment":
		dims := object{}
		for _, name := range []string{
			"economic_directness", "magnitude", "permanence", "distribution_expansion", "mechanical_flows", "surprise", "implementation",
		} {
			dims[name] = object{"value": nil, "reason": "NOT_SUPPORTED", "rationale": "Why", "evidence": []any{}}
		}
		made = object{"assessment": object{"class": "MAJOR", "dims": dims, "class_reasons": []any{"New flow"}, "impact_horizon": object{
			"impact_start": "WEEKS", "ramp_shape": "GRADUAL", "dependencies": []any{}, "time_to_materiality": "Unknown", "timing_confidence": "LOW",
		}}}
	case "set_beneficiaries":
		reasons := object{}
		for _, name := range []string{
			"ISSUER_PRODUCT", "VENUE_DEX", "SETTLEMENT_L1_L2", "LIQUIDITY_EXECUTION", "LENDING_COLLATERAL", "ORACLE_DATA",
			"INTEROPERABILITY", "CUSTODY_COMPLIANCE",
		} {
			reasons[name] = "None found"
		}
		made = object{"layer_reasons": reasons, "edges": []any{object{
			"entity_id": "uniswap", "token_id": "uniswap:UNI", "role": "PRIMARY", "layer": "VENUE_DEX", "direction": "POSITIVE",
			"causal_chain": "More fees", "directionality": "BOTH", "exposure_score": 4, "edge_certainty": "HIGH", "evidence": []any{r.fact()},
		}}}
	case "get_market_truth":
		made = object{"token_ids": []any{"uniswap:UNI"}}
	case "get_decision":
		made = object{"token_id": "uniswap:UNI"}
	case "set_watch_condition":
		made = object{"action": "ARM", "review_at": at(watchDelay), "review_question": "Is it confirmed?", "expires_in_hours": 24}
	case "publish_card":
		made = object{
			"kind": "FULL", "what": "Uniswap launches a fee switch.", "verdict": "The launch is announced",
			"why": []any{"Fees rise", "Holders can vote"},
		}
	case "publish_research":
		made = object{
			"what_happened": "Uniswap says the fee switch is live; no counterparty.", "size": "Fees of one day against the market cap: unknown.",
			"mechanism": "Fees buy UNI.", "market": "The price did not move before the post.", "unknown": "The first fee day.",
			"verdict": researchVerdict, "not_verified": "The size of the fees.", "watch_plan": "One review of the confirmation.", "more": nil,
		}
	}
	raw, _ := json.Marshal(made)
	return string(raw)
}

func (r request) fact() string {
	for _, c := range r.made(r.Input) {
		if c.tool == "bash" {
			if _, rest, found := strings.Cut(c.output, "fact "); found {
				id, _, _ := strings.Cut(rest, "\n")
				return id
			}
		}
	}
	return "unknown"
}
