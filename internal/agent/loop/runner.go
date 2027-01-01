package loop

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

const (
	firstOutageWait = 2 * time.Second
	mostOutageWait  = 30 * time.Second
)

type Model interface {
	Generate(ctx context.Context, r llm.Request) (*llm.Answer, error)
}

type Deps struct {
	Store    *store.Store
	Gen      *config.Generation
	Agent    *config.AgentSettings
	Clock    clock.Clock
	Log      *slog.Logger
	Secrets  *redact.Set
	Model    Model
	Builtins []contracts.BuiltinTool
}

type Runner struct {
	Deps
	limit      int
	builtins   map[string]contracts.BuiltinTool
	dispatcher contracts.ToolDispatcher
}

var _ contracts.TurnRunner = (*Runner)(nil)

func New(d Deps) (*Runner, error) {
	var settings config.AgentSettings
	if d.Agent != nil {
		settings = *d.Agent
	} else {
		var err error
		settings, err = d.Gen.Agent()
		if err != nil {
			return nil, err
		}
	}
	limit := settings.CompactionTokens
	if limit <= 0 {
		limit = config.DefaultCompactionTokens
	}
	builtins := make(map[string]contracts.BuiltinTool, len(d.Builtins))
	for _, tool := range d.Builtins {
		builtins[tool.Schema.Name] = tool
	}
	return &Runner{Deps: d, limit: limit, builtins: builtins}, nil
}

func (r *Runner) SetDispatcher(d contracts.ToolDispatcher) { r.dispatcher = d }

func (r *Runner) Run(ctx context.Context, given contracts.Turn) (string, error) {
	t, err := r.open(ctx, given)
	if err != nil {
		return "", err
	}
	inside, cancel := context.WithCancel(ctx)
	defer cancel()
	t.cancel = cancel
	done, err := t.resume(inside)
	if err == nil && !done {
		err = t.loop(inside)
	}
	if errors.Is(err, errDecided) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return t.answer(ctx)
}

type turn struct {
	*Runner
	given  contracts.Turn
	id     string
	active int32
	input  string
	tools  json.RawMessage
	cancel context.CancelFunc
	view   *view
	batch  *batch
	images map[string]*picture

	mu     sync.Mutex
	closed bool
	first  error
	work   sync.WaitGroup
}

func (r *Runner) open(ctx context.Context, given contracts.Turn) (*turn, error) {
	id := given.Session.SessionID
	if r.dispatcher == nil {
		return nil, fault.Runtime("The turn runner has no tool dispatcher")
	}
	if given.Input.Seq == nil {
		return nil, fault.Runtime("The input of agent session %s has not been taken", id)
	}
	text, err := inputText(given.Input)
	if err != nil {
		return nil, err
	}
	if text == nil {
		return nil, fault.Runtime("The input of agent session %s has no text", id)
	}
	tools, err := llm.Tools(given.Prompt.Tools)
	if err != nil {
		return nil, err
	}
	stored, err := agentdb.View(ctx, r.Store, id)
	if err != nil {
		return nil, err
	}
	v := &view{}
	for _, m := range stored {
		if err := v.add(m); err != nil {
			return nil, err
		}
	}
	return &turn{
		Runner: r, given: given, id: id, active: *given.Input.Seq, input: *text, tools: tools,
		view: v, images: map[string]*picture{},
	}, nil
}

func (t *turn) resume(ctx context.Context) (done bool, err error) {
	for i, g := range t.view.groups {
		missing := g.unanswered()
		if len(missing) == 0 {
			continue
		}
		current := g.seq > t.active && i == len(t.view.groups)-1
		b := t.newBatch(missing, g.at, true)
		for _, call := range missing {
			if _, builtin := t.builtins[call.Name]; builtin || !current {
				err = t.interrupted(ctx, call)
			} else {
				_, err = t.call(ctx, b, call.CallID)
			}
			if err != nil {
				return false, err
			}
		}
	}
	if t.view.decided(t.active) {
		return true, nil
	}
	last := t.view.last()
	return last != nil && last.message != nil && last.seq > t.active && len(last.calls) == 0, nil
}

func (t *turn) enter() (leave func(), err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, context.Canceled
	}
	t.work.Add(1)
	return t.work.Done, nil
}

func (t *turn) close() error {
	t.cancel()
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	t.work.Wait()
	return t.first
}

func (t *turn) fail(err error) error {
	if err == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.first == nil {
		t.first = err
	}
	t.cancel()
	return err
}

func (t *turn) steady(ctx context.Context, step func(ctx context.Context) error) error {
	for wait := firstOutageWait; ; wait = min(2*wait, mostOutageWait) {
		err := step(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		kind := fault.KindOf(err)
		if !store.Outage(err) && kind != string(fault.TimeoutError) {
			return err
		}
		t.Log.Warn("PostgreSQL is unreachable inside a turn", "session_id", t.id, "class", kind, "wait_seconds", wait.Seconds())
		if err := t.Clock.Sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func (t *turn) clean(text string) string {
	if t.Secrets == nil || !t.Secrets.Contains(text) {
		return text
	}
	return t.Secrets.Text(text)
}

func status(s rows.ToolStatus) *rows.ToolStatus { return &s }
