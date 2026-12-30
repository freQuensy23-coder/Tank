package loop

import (
	"context"
	"errors"
	"math"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	agentName  = "tank"
	lengthStop = "length"
)

var errDecided = errors.New("the turn ended with a decision")

func (t *turn) loop(ctx context.Context) error {
	err := t.iterate(ctx)
	first := t.close()
	switch {
	case first != nil:
		return first
	case err != nil:
		return err
	}
	return nil
}

func (t *turn) iterate(ctx context.Context) error {
	tools := make([]tool.BaseTool, len(t.given.Prompt.Tools))
	for i, s := range t.given.Prompt.Tools {
		tools[i] = &callable{turn: t, info: &schema.ToolInfo{Name: s.Name, Desc: s.Description}}
	}
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[llm.Message]{
		Name: agentName, Description: agentName, Model: &responder{t}, MaxIterations: math.MaxInt,
		Handlers: []adk.TypedChatModelAgentMiddleware[llm.Message]{&rewriter{turn: t}},
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{
			Tools: tools,
			UnknownToolsHandler: func(ctx context.Context, _, _ string) (string, error) {
				return t.answerCall(ctx)
			},
		}},
	})
	if err != nil {
		return err
	}
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[llm.Message]{Agent: agent})
	events := runner.Run(ctx, []llm.Message{schema.UserAgenticMessage(t.input)})
	for {
		event, more := events.Next()
		if !more {
			return err
		}
		if event.Err != nil && err == nil {
			err = event.Err
		}
	}
}

func (t *turn) guarded(run func() error) (err error) {
	leave, err := t.enter()
	if err != nil {
		return err
	}
	defer leave()
	defer func() {
		if recover() != nil {
			t.Log.Error("Agent turn failed", "session_id", t.id, "error", string(fault.Panic), "site", fault.PanicSite())
			err = fault.Wrap(fault.Panic, nil, "%s", fault.Panic)
		}
		err = t.fail(err)
	}()
	return run()
}

type rewriter struct {
	adk.TypedBaseChatModelAgentMiddleware[llm.Message]
	turn *turn
}

func (r *rewriter) BeforeModelRewriteState(
	ctx context.Context, state *adk.TypedChatModelAgentState[llm.Message], _ *adk.TypedModelContext[llm.Message],
) (context.Context, *adk.TypedChatModelAgentState[llm.Message], error) {
	err := r.turn.guarded(func() (err error) {
		if r.turn.view.decided(r.turn.active) {
			return errDecided
		}
		if r.turn.crowded() {
			if _, err := r.turn.compact(ctx); err != nil {
				return err
			}
		}
		state.Messages, err = r.turn.request(ctx)
		return err
	})
	return ctx, state, err
}

type responder struct{ turn *turn }

func (r *responder) Generate(ctx context.Context, in []llm.Message, _ ...model.Option) (out llm.Message, err error) {
	err = r.turn.guarded(func() (err error) {
		out, err = r.turn.ask(ctx, in)
		return err
	})
	return out, err
}

func (r *responder) Stream(
	ctx context.Context, in []llm.Message, options ...model.Option,
) (*schema.StreamReader[llm.Message], error) {
	out, err := r.Generate(ctx, in, options...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]llm.Message{out}), nil
}

func (t *turn) ask(ctx context.Context, in []llm.Message) (llm.Message, error) {
	for repeated := false; ; repeated = true {
		answer, err := t.Model.Generate(ctx, llm.Request{Messages: in, Tools: t.tools, CacheKey: t.id, Effort: t.given.Effort})
		overflow := llm.Overflowed(err)
		if err != nil && (!overflow || repeated) {
			return nil, err
		}
		if err == nil && (!answer.Cut || !nothing(answer.Message)) {
			row, err := t.response(ctx, answer)
			if err != nil {
				return nil, err
			}
			t.batch = t.newBatch(callsOf(answer.Message), row.CreatedAt, false)
			return answer.Message, nil
		}
		if repeated {
			return nil, llm.Failed(lengthStop, lengthStop)
		}
		done, failed := t.compact(ctx)
		if failed != nil {
			return nil, failed
		}
		if overflow && !done {
			return nil, err
		}
		if in, err = t.request(ctx); err != nil {
			return nil, err
		}
	}
}

type callable struct {
	turn *turn
	info *schema.ToolInfo
}

func (c *callable) Info(context.Context) (*schema.ToolInfo, error) { return c.info, nil }

func (c *callable) InvokableRun(ctx context.Context, _ string, _ ...tool.Option) (string, error) {
	return c.turn.answerCall(ctx)
}

func (t *turn) answerCall(ctx context.Context) (text string, err error) {
	err = t.guarded(func() (err error) {
		text, err = t.call(ctx, t.batch, compose.GetToolCallID(ctx))
		return err
	})
	return text, err
}
