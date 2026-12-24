package loop

import (
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	unitsPerToken = 4
	imageTokens   = 2000

	leastTail         = 10000
	mostTail          = 40000
	leastTailMessages = 5
)

func tokensOf(texts ...string) int {
	units := 0
	for _, text := range texts {
		units += pytext.UTF16Len(text)
	}
	return (units + unitsPerToken - 1) / unitsPerToken
}

func (g *group) answered() int {
	total := 0
	for _, call := range g.calls {
		if result, ok := g.results[call.CallID]; ok {
			total += resultTokens(result)
		}
	}
	return total
}

func resultTokens(r rows.ToolResultContent) int {
	return tokensOf(r.Text) + imageTokens*len(r.Images)
}

func (g *group) size() int {
	if g.message == nil {
		return tokensOf(g.input)
	}
	var texts []string
	for _, block := range g.message.ContentBlocks {
		switch {
		case block.AssistantGenText != nil:
			texts = append(texts, block.AssistantGenText.Text)
		case block.Reasoning != nil:
			texts = append(texts, block.Reasoning.Text)
		case block.FunctionToolCall != nil:
			texts = append(texts, block.FunctionToolCall.Name, block.FunctionToolCall.Arguments)
		}
	}
	return tokensOf(texts...) + g.answered()
}

func (v *view) tokens(prefix ...string) int {
	total := 0
	for i := len(v.groups) - 1; i >= 0; i-- {
		g := v.groups[i]
		if g.tokens > 0 && g.seq > v.summarySeq {
			return total + g.tokens + g.answered()
		}
		total += g.size()
	}
	return total + tokensOf(v.summary) + tokensOf(prefix...)
}

func (v *view) tail() int {
	total, messages, input, inside := 0, 0, -1, -1
	i := len(v.groups) - 1
	for ; i >= 0; i-- {
		g := v.groups[i]
		size := g.size()
		if messages > 0 && total+size > mostTail {
			break
		}
		total, messages = total+size, messages+1
		enough := total >= leastTail && messages >= leastTailMessages
		if g.message == nil {
			input = i
			if enough {
				return i
			}
		}
		if enough && inside < 0 {
			inside = i
		}
	}
	switch {
	case input >= 0:
		return input
	case inside >= 0:
		return inside
	}
	return i + 1
}

func (v *view) messages() int {
	total := 0
	if v.summarized {
		total++
	}
	for _, g := range v.groups {
		total++
		if len(g.results) > 0 {
			total++
		}
	}
	return total
}
