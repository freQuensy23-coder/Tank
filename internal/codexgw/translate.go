package codexgw

import (
	"os"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

const model = "gpt-6.1-sol"

var platformOnly = []string{"max_output_tokens", "temperature", "prompt_cache_retention", "prompt_cache_options"}

func translate(body record.Object) (record.Object, error) {
	allowed := model
	if envModel := strings.TrimSpace(os.Getenv("TANK_BENCH_MODEL")); envModel != "" {
		allowed = envModel
	}
	if name, _ := body.Get("model"); name != model && name != allowed {
		return nil, errModel
	}
	if stream, given := body.Get("stream"); given {
		if _, ok := stream.(bool); !ok {
			return nil, errStream
		}
	}
	input, _ := body.Get("input")
	if text, ok := input.(string); ok {
		input = []any{record.Object{{Key: "role", Value: "user"}, {Key: "content", Value: text}}}
	}
	items, ok := input.([]any)
	if !ok {
		return nil, errInput
	}
	instructions := ""
	if given, present := body.Get("instructions"); present {
		if instructions, ok = given.(string); !ok {
			return nil, errInstructions
		}
	}
	messages := make([]any, 0, len(items))
	for _, value := range items {
		item, ok := value.(record.Object)
		if !ok {
			return nil, errInput
		}
		if role, _ := item.Get("role"); role != "system" && role != "developer" {
			messages = append(messages, item)
			continue
		}
		content, _ := item.Get("content")
		text, ok := plainText(content)
		if !ok {
			return nil, errInstructions
		}
		instructions = joinNonEmpty(instructions, text)
	}
	result := slices.Clone(body).
		Set("input", messages).
		Set("instructions", instructions).
		Set("store", false).
		Set("stream", true)
	return slices.DeleteFunc(result, func(field record.Field) bool {
		return slices.Contains(platformOnly, field.Key)
	}), nil
}

func plainText(content any) (string, bool) {
	if text, ok := content.(string); ok {
		return text, true
	}
	parts, ok := content.([]any)
	if !ok {
		return "", false
	}
	texts := make([]string, 0, len(parts))
	for _, value := range parts {
		part, ok := value.(record.Object)
		if !ok {
			return "", false
		}
		if kind, _ := part.Get("type"); kind != "input_text" && kind != "text" {
			return "", false
		}
		given, _ := part.Get("text")
		text, ok := given.(string)
		if !ok {
			return "", false
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "\n"), true
}

func joinNonEmpty(first, second string) string {
	if first == "" || second == "" {
		return first + second
	}
	return first + "\n\n" + second
}
