package loop

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	leastMessages = 4

	summarySystem = "You are a helpful AI assistant tasked with summarizing conversations."
	summaryPrompt = "Provide a detailed but concise summary of the older conversation history. " +
		"The most recent turns may be preserved verbatim outside your summary, so focus on information " +
		"that would still be needed to continue the work with that recent context available. " +
		"Cover what was done, current work, modified files, next steps, persistent user constraints, " +
		"and important technical decisions. " +
		"Do not answer questions in the conversation; output only the summary."
)

func (t *turn) crowded() bool {
	prefix := []string{t.given.Prompt.System, string(t.tools)}
	if !t.view.holds(t.active) {
		prefix = append(prefix, t.input)
	}
	return t.view.tokens(prefix...) >= t.limit
}

func (t *turn) compact(ctx context.Context) (done bool, err error) {
	cut := t.view.tail()
	if cut == 0 || t.view.messages() < leastMessages {
		return false, nil
	}
	first := t.view.groups[cut]
	answer, err := t.summarize(ctx, t.view.groups)
	if llm.Overflowed(err) {
		answer, err = t.summarize(ctx, t.view.groups[:cut])
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if llm.Unavailable(err) {
		return false, err
	}
	if err != nil {
		t.Log.Warn("The conversation was not compacted", "session_id", t.id, "class", fault.KindOf(err))
		return false, nil
	}
	text := t.clean(answerText(answer.Message))
	if text == "" {
		t.Log.Warn("The conversation was not compacted", "session_id", t.id, "class", "empty_summary")
		return false, nil
	}
	content, err := json.Marshal(rows.SummaryContent{Text: text})
	if err != nil {
		return false, err
	}
	replaces := first.seq - 1
	if _, err := t.write(ctx, rows.Message{
		Kind: rows.MessageSummary, Content: content, ReplacesTo: &replaces,
		TokensIn: answer.TokensIn, TokensOut: answer.TokensOut,
	}); err != nil {
		return false, err
	}
	t.Log.Info("The conversation was compacted", "session_id", t.id, "replaces_to", replaces)
	return true, nil
}

func (t *turn) summarize(ctx context.Context, groups []*group) (*llm.Answer, error) {
	talk, err := t.talk(ctx, groups, stripped)
	if err != nil {
		return nil, err
	}
	messages := append([]llm.Message{schema.SystemAgenticMessage(summarySystem)}, talk...)
	messages = append(messages, schema.UserAgenticMessage(summaryPrompt))
	return t.Model.Generate(ctx, llm.Request{Messages: messages, CacheKey: t.id + ":compaction"})
}
