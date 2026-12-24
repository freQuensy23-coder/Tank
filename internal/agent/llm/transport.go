package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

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

func phasesOf(messages []Message) map[string]string {
	phases := map[string]string{}
	for _, m := range messages {
		for _, block := range m.ContentBlocks {
			phase, _ := block.Extra[phaseKey].(string)
			if id := ItemID(block); phase != "" && id != "" {
				phases[id] = phase
			}
		}
	}
	return phases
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
	if len(x.phases) > 0 {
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
	var items []json.RawMessage
	if err := json.Unmarshal(request["input"], &items); err != nil {
		return nil, err
	}
	for i, raw := range items {
		var known struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		}
		if err := json.Unmarshal(raw, &known); err != nil {
			return nil, err
		}
		phase := x.phases[known.ID]
		if phase == "" || known.Role != "assistant" {
			continue
		}
		var item map[string]json.RawMessage
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		quoted, err := json.Marshal(phase)
		if err != nil {
			return nil, err
		}
		item["phase"] = quoted
		if items[i], err = json.Marshal(item); err != nil {
			return nil, err
		}
	}
	changed, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	request["input"] = changed
	return json.Marshal(request)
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
