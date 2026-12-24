package loop

import (
	"context"
	"encoding/base64"
	"net/http"
	"path"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	noOutput     = "(completed with no output)"
	lostImage    = "[image is no longer available]"
	unknownImage = "[the file is not a PNG, JPEG, GIF, WEBP or PDF file]"
	strippedMark = "[image stripped for compaction]"
)

type picture struct{ data, kind string }

type showImage func(ctx context.Context, image rows.ImageRef) (*schema.FunctionToolResultContentBlock, error)

func (t *turn) request(ctx context.Context) ([]llm.Message, error) {
	var messages []llm.Message
	if t.given.Prompt.System != "" {
		messages = append(messages, schema.SystemAgenticMessage(t.given.Prompt.System))
	}
	talk, err := t.talk(ctx, t.view.groups, t.image)
	return append(messages, talk...), err
}

func (t *turn) talk(ctx context.Context, groups []*group, show showImage) (messages []llm.Message, err error) {
	if t.view.summarized {
		messages = append(messages,
			schema.UserAgenticMessage("<conversation-summary>\n"+t.view.summary+"\n</conversation-summary>"))
	}
	if !t.view.holds(t.active) {
		messages = append(messages, schema.UserAgenticMessage(t.input))
	}
	for _, g := range groups {
		if g.message == nil {
			messages = append(messages, schema.UserAgenticMessage(g.input))
			continue
		}
		if g.empty() {
			continue
		}
		messages = append(messages, g.message)
		answers := &schema.AgenticMessage{Role: schema.AgenticRoleTypeUser}
		for _, call := range g.calls {
			result, ok := g.results[call.CallID]
			if !ok {
				return nil, fault.Runtime("A tool call of agent session %s has no result", t.id)
			}
			content, err := resultContent(ctx, result, show)
			if err != nil {
				return nil, err
			}
			answers.ContentBlocks = append(answers.ContentBlocks, schema.NewContentBlock(&schema.FunctionToolResult{
				CallID: call.CallID, Name: call.Name, Content: content,
			}))
		}
		if len(g.calls) > 0 {
			messages = append(messages, answers)
		}
	}
	return messages, nil
}

func resultContent(
	ctx context.Context, r rows.ToolResultContent, show showImage,
) (blocks []*schema.FunctionToolResultContentBlock, err error) {
	if r.Text != "" {
		blocks = append(blocks, textBlock(r.Text))
	}
	for _, image := range r.Images {
		block, err := show(ctx, image)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, block)
	}
	if len(blocks) == 0 {
		blocks = append(blocks, textBlock(noOutput))
	}
	return blocks, nil
}

func textBlock(text string) *schema.FunctionToolResultContentBlock {
	return &schema.FunctionToolResultContentBlock{
		Type: schema.FunctionToolResultContentBlockTypeText, Text: &schema.UserInputText{Text: text},
	}
}

func stripped(context.Context, rows.ImageRef) (*schema.FunctionToolResultContentBlock, error) {
	return textBlock(strippedMark), nil
}

func (t *turn) image(ctx context.Context, ref rows.ImageRef) (*schema.FunctionToolResultContentBlock, error) {
	found, known := t.images[ref.Path]
	if !known {
		content, err := t.given.Box.ReadFile(ctx, ref.Path, 0)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			t.Log.Warn("An image of a tool result cannot be read", "session_id", t.id, "class", fault.KindOf(err))
		} else {
			found = &picture{data: base64.StdEncoding.EncodeToString(content), kind: http.DetectContentType(content)}
		}
		t.images[ref.Path] = found
	}
	if found == nil {
		return textBlock(lostImage), nil
	}
	switch found.kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return &schema.FunctionToolResultContentBlock{
			Type:  schema.FunctionToolResultContentBlockTypeImage,
			Image: &schema.UserInputImage{Base64Data: found.data, MIMEType: found.kind},
		}, nil
	case "application/pdf":
		return &schema.FunctionToolResultContentBlock{
			Type: schema.FunctionToolResultContentBlockTypeFile,
			File: &schema.UserInputFile{Name: path.Base(ref.Path), Base64Data: found.data, MIMEType: found.kind},
		}, nil
	}
	return textBlock(unknownImage), nil
}
