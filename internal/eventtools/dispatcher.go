package eventtools

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

type Contract interface {
	contracts.ToolContract
	Describe(ctx context.Context, q store.Querier, value any) (any, error)
}

type Deps struct {
	Store    *store.Store
	Contract Contract
	Sets     []contracts.ToolSet
	Secrets  *redact.Set
	Log      *slog.Logger
}

type Dispatcher struct {
	store    *store.Store
	contract Contract
	tools    map[string]contracts.Tool
	secrets  *redact.Set
	log      *slog.Logger
}

var _ contracts.ToolDispatcher = (*Dispatcher)(nil)

func New(d Deps) (*Dispatcher, error) {
	tools := map[string]contracts.Tool{}
	for _, set := range d.Sets {
		for _, tool := range set.Tools() {
			if _, known := tools[tool.Name]; known {
				return nil, fault.Value("Tool %s is registered twice", tool.Name)
			}
			if tool.Prepare == nil && tool.Handle == nil {
				return nil, fault.Value("Tool %s has no implementation", tool.Name)
			}
			tools[tool.Name] = tool
		}
	}
	return &Dispatcher{store: d.Store, contract: d.Contract, tools: tools, secrets: d.Secrets, log: d.Log}, nil
}

func (d *Dispatcher) Has(tool string) bool {
	_, ok := d.tools[tool]
	return ok
}

func (d *Dispatcher) Dispatch(
	ctx context.Context, call contracts.ToolCall, write contracts.ResultWriter,
) (contracts.ToolResult, error) {
	if done, found, err := d.recorded(ctx, call); found || err != nil {
		return done, err
	}
	session, err := agentdb.Session(ctx, d.store, call.SessionID)
	if err != nil {
		return contracts.ToolResult{}, err
	}
	if session == nil {
		return contracts.ToolResult{}, fault.Runtime("Agent session %s does not exist", call.SessionID)
	}
	call.EventID = ""
	if session.EventID != nil {
		call.EventID = *session.EventID
	}
	answer, err := d.run(ctx, call, write)
	if err == nil || ctx.Err() != nil {
		return answer, err
	}
	return d.fail(ctx, call, err, write)
}

func (d *Dispatcher) run(
	ctx context.Context, call contracts.ToolCall, write contracts.ResultWriter,
) (contracts.ToolResult, error) {
	if err := d.refuseCredentials(call.Raw); err != nil {
		return contracts.ToolResult{}, err
	}
	args, err := d.contract.Arguments(ctx, d.store, call)
	if err != nil {
		return contracts.ToolResult{}, err
	}
	tool, ok := d.tools[call.Tool]
	if !ok {
		return contracts.ToolResult{}, fault.Value("Unknown Tank tool: %s", call.Tool)
	}
	refused := outOfScope(call, args)
	var prepared any
	if refused == nil && tool.Prepare != nil {
		if refused, err = d.mergedBefore(ctx, tool, call); err != nil {
			return contracts.ToolResult{}, err
		}
		if refused == nil {
			prepared, err = guard(func() (any, error) { return tool.Prepare(ctx, call, args) })
			if err != nil {
				return contracts.ToolResult{}, err
			}
		}
	}
	var answer contracts.ToolResult
	err = d.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		value, err := d.settle(ctx, tx, tool, call, args, prepared, refused)
		if err != nil {
			return err
		}
		if answer, err = d.show(ctx, tx, call.Tool, value); err != nil {
			return err
		}
		return write(ctx, tx, answer)
	})
	return answer, err
}

func (d *Dispatcher) settle(
	ctx context.Context, tx store.Tx, tool contracts.Tool, call contracts.ToolCall, args record.Record,
	prepared any, refused record.Record,
) (any, error) {
	if refused == nil {
		var err error
		if refused, err = lock(ctx, tx, tool, call, args); err != nil {
			return nil, err
		}
	}
	if refused != nil {
		return refused, nil
	}
	value := prepared
	if tool.Handle != nil {
		var err error
		value, err = guard(func() (any, error) { return tool.Handle(ctx, tx, call, record.CloneRecord(args), prepared) })
		if err != nil {
			return nil, err
		}
	}
	if tool.Fit {
		return fit(value, resultLimit)
	}
	return value, nil
}

func (d *Dispatcher) show(
	ctx context.Context, q store.Querier, tool string, value any,
) (contracts.ToolResult, error) {
	described, err := d.contract.Describe(ctx, q, value)
	if err != nil {
		return contracts.ToolResult{}, err
	}
	text, err := d.contract.Result(tool, described)
	return contracts.ToolResult{Status: rows.ToolOK, Text: text}, err
}

func (d *Dispatcher) recorded(
	ctx context.Context, call contracts.ToolCall,
) (answer contracts.ToolResult, found bool, err error) {
	stored, err := agentdb.Result(ctx, d.store, call.SessionID, call.CallID)
	if stored == nil || err != nil {
		return answer, false, err
	}
	var content rows.ToolResultContent
	if err := json.Unmarshal(stored.Content, &content); err != nil {
		return answer, false, err
	}
	answer = contracts.ToolResult{Text: content.Text, Reason: content.Reason, Images: content.Images}
	if stored.ToolStatus != nil {
		answer.Status = *stored.ToolStatus
	}
	return answer, true, nil
}

func (d *Dispatcher) fail(
	ctx context.Context, call contracts.ToolCall, cause error, write contracts.ResultWriter,
) (contracts.ToolResult, error) {
	if done, found, err := d.recorded(ctx, call); found || err != nil {
		return done, err
	}
	if store.Outage(cause) {
		return contracts.ToolResult{}, cause
	}
	f := d.failureOf(cause)
	if f.status == rows.ToolError {
		d.log.Error("Tool call failed", "tool", call.Tool, "error", f.kind, "site", siteOf(cause))
	}
	answer, err := d.showFailure(call.Tool, f)
	if err != nil {
		return contracts.ToolResult{}, err
	}
	err = d.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return write(ctx, tx, answer) })
	if err == nil {
		return answer, nil
	}
	if done, found, again := d.recorded(ctx, call); found && again == nil {
		return done, nil
	}
	return contracts.ToolResult{}, err
}

func (d *Dispatcher) showFailure(tool string, f failure) (contracts.ToolResult, error) {
	shown := f.object()
	text, err := d.contract.Result(tool, shown)
	if err != nil {
		return contracts.ToolResult{}, err
	}
	projected, _ := d.contract.Project(shown["error"]).(record.Record)
	return contracts.ToolResult{Status: f.status, Text: text, Reason: record.Str(projected, "reason")}, nil
}
