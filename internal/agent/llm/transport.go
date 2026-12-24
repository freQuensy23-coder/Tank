package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const (
	phaseKey  = "tank-phase"
	itemIDKey = "openai-item-id"
)

type option = model.Option

type exchangeKey struct{}

type usage struct {
	InputTokens  int32 `json:"input_tokens"`
	OutputTokens int32 `json:"output_tokens"`
}

type exchange struct {
	repair   bool
	phases   map[string]string
	returned map[string]string
	usage    *usage
}

func ItemID(block *schema.ContentBlock) string {
	if id, ok := block.Extra[itemIDKey]; ok && id != nil {
		return fmt.Sprint(id)
	}
	return ""
}

func newExchange(messages []Message) *exchange {
	x := &exchange{phases: map[string]string{}}
	for _, m := range messages {
		seen := map[string]bool{}
		for _, block := range m.ContentBlocks {
			id := ItemID(block)
			if phase, _ := block.Extra[phaseKey].(string); phase != "" && id != "" {
				x.phases[id], x.repair = phase, true
			}
			if block.AssistantGenText != nil && id != "" {
				x.repair = x.repair || seen[id]
				seen[id] = true
			}
			if result := block.FunctionToolResult; result != nil {
				x.repair = x.repair || slices.ContainsFunc(result.Content, func(c *schema.FunctionToolResultContentBlock) bool {
					return c.File != nil
				})
			}
		}
	}
	return x
}

func (x *exchange) remember(m Message) {
	for _, block := range m.ContentBlocks {
		if phase := x.returned[ItemID(block)]; phase != "" && block.AssistantGenText != nil {
			block.Extra[phaseKey] = phase
		}
	}
}

type transport struct{ next http.RoundTripper }

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	x, _ := req.Context().Value(exchangeKey{}).(*exchange)
	if x == nil {
		return t.next.RoundTrip(req)
	}
	body, err := readAll(req.Body)
	if err != nil {
		return nil, err
	}
	if x.repair {
		if body, err = x.restore(body); err != nil {
			return nil, err
		}
	}
	req = req.Clone(req.Context())
	req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	req.GetBody = nil
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	answered, err := readAll(resp.Body)
	if err != nil {
		return nil, err
	}
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(answered)), int64(len(answered))
	x.read(answered)
	return resp, nil
}

func readAll(body io.ReadCloser) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	content, err := io.ReadAll(body)
	if closed := body.Close(); err == nil {
		err = closed
	}
	return content, err
}

func (x *exchange) restore(body []byte) ([]byte, error) {
	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, err
	}
	var given []json.RawMessage
	if err := json.Unmarshal(request["input"], &given); err != nil {
		return nil, err
	}
	items, lastID := make([]json.RawMessage, 0, len(given)), ""
	for _, raw := range given {
		var known struct {
			ID   string `json:"id"`
			Role string `json:"role"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &known); err != nil {
			return nil, err
		}
		var err error
		switch {
		case known.Type == "function_call_output":
			raw, err = withFileData(raw)
		case known.Role != "assistant" || known.ID == "":
			known.ID = ""
		case known.ID == lastID:
			items[len(items)-1], err = joined(items[len(items)-1], raw)
			raw = nil
		case x.phases[known.ID] != "":
			raw, err = changed(raw, "phase", x.phases[known.ID])
		}
		if err != nil {
			return nil, err
		}
		if raw != nil {
			items = append(items, raw)
		}
		lastID = known.ID
	}
	input, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	request["input"] = input
	return json.Marshal(request)
}

func changed(raw json.RawMessage, name string, value any) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	object[name] = encoded
	return json.Marshal(object)
}

func joined(first, next json.RawMessage) (json.RawMessage, error) {
	type message struct {
		Content []json.RawMessage `json:"content"`
	}
	var a, b message
	if err := json.Unmarshal(first, &a); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(next, &b); err != nil {
		return nil, err
	}
	return changed(first, "content", append(a.Content, b.Content...))
}

func withFileData(raw json.RawMessage) (json.RawMessage, error) {
	var item struct {
		Output json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, err
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(item.Output, &parts) != nil {
		return raw, nil
	}
	found := false
	for _, part := range parts {
		if link := part["file_url"]; bytes.HasPrefix(link, []byte(`"data:`)) {
			part["file_data"], found = link, true
			delete(part, "file_url")
		}
	}
	if !found {
		return raw, nil
	}
	return changed(raw, "output", parts)
}

func (x *exchange) read(body []byte) {
	var response struct {
		Output []struct {
			ID    string `json:"id"`
			Phase string `json:"phase"`
		} `json:"output"`
		Usage *usage `json:"usage"`
	}
	if json.Unmarshal(body, &response) != nil {
		return
	}
	x.usage, x.returned = response.Usage, map[string]string{}
	for _, item := range response.Output {
		if item.Phase != "" {
			x.returned[item.ID] = item.Phase
		}
	}
}
