package replay

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/websearch"
)

const (
	noExactArguments = "insufficient_fixture: no exact captured pre-cutoff external tool arguments"
	manyOutcomes     = "insufficient_fixture: one unambiguous original external tool result required"
	manyPages        = "insufficient_fixture: no unambiguous eligible fixture page capture"
	unavailableAt    = "captured tool result was unavailable at call time"

	plainText = "text/plain"
)

type chosenKey struct{}

type recorded struct {
	c     *Case
	mode  Mode
	clock *Clock
	abort *abort
	reach func(ctx context.Context, to time.Time) error

	mu      sync.Mutex
	current *call
	raw     any
	missing []any
}

type watchedTools struct {
	*recorded
	set contracts.ToolSet
}

func (w *recorded) wrap(set contracts.ToolSet) contracts.ToolSet {
	return watchedTools{recorded: w, set: set}
}

func (t watchedTools) Tools() []contracts.Tool {
	tools := slices.Clone(t.set.Tools())
	for i, tool := range tools {
		if tool.Prepare != nil {
			tools[i].Prepare = func(ctx context.Context, call contracts.ToolCall, args record.Record) (any, error) {
				if isWebTool(tool.Name) {
					chosen, err := t.choose(ctx, call, args)
					if err != nil {
						return nil, err
					}
					ctx = context.WithValue(ctx, chosenKey{}, chosen)
				}
				value, err := tool.Prepare(ctx, call, args)
				t.keep(value)
				return value, err
			}
		}
		if tool.Handle != nil {
			tools[i].Handle = func(
				ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, prepared any,
			) (any, error) {
				value, err := tool.Handle(ctx, tx, call, args, prepared)
				t.keep(value)
				return value, err
			}
		}
	}
	return tools
}

func (w *recorded) running(c *call) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.current, w.raw = c, nil
}

func (w *recorded) keep(value any) {
	if w.mode != CapturedTools {
		return
	}
	plain, err := record.Jsonable(value)
	if err != nil {
		plain = nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.raw = plain
}

func (w *recorded) answer() any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.raw
}

func (w *recorded) unavailable() []any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.missing)
}

func (w *recorded) choose(ctx context.Context, asked contracts.ToolCall, args record.Record) (*capture, error) {
	matching := w.matching(asked, args)
	if w.mode == CapturedTools {
		return w.replayed(matching)
	}
	chosen, err := w.fresh(asked, args, matching)
	if err != nil {
		return nil, err
	}
	if err := w.reach(ctx, chosen.knownAt); err != nil {
		return nil, w.abort.set(err)
	}
	return chosen, nil
}

func (w *recorded) fresh(asked contracts.ToolCall, args record.Record, matching []capture) (*capture, error) {
	if w.c.fixture != nil {
		return w.eligible(asked, args, matching)
	}
	chosen, err := single(matching, manyOutcomes)
	if err != nil {
		w.miss(asked, args)
		_ = w.abort.set(refuse(noToolCapture))
	}
	return chosen, err
}

func (w *recorded) matching(asked contracts.ToolCall, args record.Record) []capture {
	given := args
	if raw, err := record.DecodeRecord(asked.Raw); err == nil {
		given = raw
	}
	var found []capture
	for _, known := range w.c.web {
		if known.tool == asked.Tool && (record.Equal(known.arguments, given) || record.Equal(known.arguments, args)) {
			found = append(found, known)
		}
	}
	return found
}

func (w *recorded) replayed(matching []capture) (*capture, error) {
	w.mu.Lock()
	current := w.current
	w.mu.Unlock()
	if current != nil && current.result != nil {
		return &capture{
			tool: current.tool, arguments: current.arguments, status: current.status, result: current.result,
			knownAt: current.at,
		}, nil
	}
	chosen, err := single(matching, noExactArguments)
	if err != nil {
		return nil, w.abort.set(err)
	}
	if chosen.knownAt.After(w.clock.Now()) {
		return nil, w.abort.set(refuse(unavailableAt))
	}
	return chosen, nil
}

func (w *recorded) eligible(asked contracts.ToolCall, args record.Record, matching []capture) (*capture, error) {
	if now := w.clock.Now(); w.c.fixture.phased || w.c.exclusive(now) {
		matching = slices.DeleteFunc(matching, func(known capture) bool {
			return known.knownAt.After(now) || w.c.exclusive(now) && !known.knownAt.Before(now) ||
				known.validUntil != nil && !now.Before(*known.validUntil)
		})
	}
	if len(matching) == 0 {
		w.miss(asked, args)
		return nil, &fault.Error{Kind: kindUnavailable, Text: noEvidence}
	}
	chosen, err := single(matching, manyPages)
	if err != nil {
		return nil, w.abort.set(err)
	}
	return chosen, nil
}

func (w *recorded) miss(asked contracts.ToolCall, args record.Record) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.missing = append(w.missing, record.Record{
		"kind": "TOOL", "tool": asked.Tool, "arguments": args, "at": timeprec.ISO(w.clock.Now()),
	})
}

func single(matching []capture, refusal string) (*capture, error) {
	if len(matching) == 0 {
		return nil, refuse("%s", refusal)
	}
	for _, other := range matching[1:] {
		if other.status != matching[0].status || !record.Equal(other.result, matching[0].result) {
			return nil, refuse("%s", refusal)
		}
	}
	first := slices.MinFunc(matching, func(a, b capture) int { return a.knownAt.Compare(b.knownAt) })
	return &first, nil
}

type recordedFailure struct {
	kind  string
	cause *contracts.SearchError
}

func (e *recordedFailure) Error() string     { return e.cause.Text }
func (e *recordedFailure) ErrorKind() string { return e.kind }
func (e *recordedFailure) Unwrap() error     { return e.cause }

func (c *capture) failure() error {
	result, _ := c.result.(record.Record)
	reason, _ := result["error"].(string)
	kind, category := "", ""
	if failed, ok := result["error"].(record.Record); ok {
		reason, kind, category = record.Str(failed, "reason"), record.Str(failed, "type"), record.Str(failed, "category")
	}
	switch c.status {
	case rows.ToolOK:
		return nil
	case rows.ToolError:
		return &recordedFailure{
			kind: cmp.Or(kind, string(fault.RuntimeError)), cause: &contracts.SearchError{Text: reason, Category: category},
		}
	}
	refused := &fault.Error{Kind: fault.Kind(kind), Text: reason}
	if fault.IsRefusal(refused) {
		return refused
	}
	return &contracts.Refusal{Reason: reason}
}

func chosenFrom(ctx context.Context) (*capture, record.Record, error) {
	chosen, ok := ctx.Value(chosenKey{}).(*capture)
	if !ok {
		return nil, nil, refuse("Network forbidden during replay: web tool without a capture")
	}
	if err := chosen.failure(); err != nil {
		return nil, nil, err
	}
	result, ok := chosen.result.(record.Record)
	if !ok {
		return nil, nil, refuse("A captured result of %s is not an object", chosen.tool)
	}
	return chosen, result, nil
}

type searcher struct{}

var _ contracts.Searcher = searcher{}

func (searcher) Search(
	ctx context.Context, _ string, onAttempt func(context.Context, contracts.SearchAttempt),
) ([]contracts.SearchResult, error) {
	_, result, err := chosenFrom(ctx)
	if err != nil {
		return nil, err
	}
	attempts, _ := record.Int(result, "attempts")
	if nothing := record.Map(result, "search"); len(nothing) > 0 {
		attempts, _ := record.Int(nothing, "attempts")
		again, _ := record.Bool(nothing, "retryable")
		return nil, &contracts.SearchError{
			Code: cmp.Or(record.Str(nothing, "error"), websearch.CodeNoResults), Text: record.Str(nothing, "message"),
			Attempts: int(attempts), CanRetry: again,
		}
	}
	for number := range attempts {
		onAttempt(ctx, contracts.SearchAttempt{Number: int(number) + 1})
	}
	var found []contracts.SearchResult
	for _, value := range record.List(result, "items") {
		row, _ := value.(record.Record)
		found = append(found, contracts.SearchResult{
			Title: record.Str(row, "title"), URL: record.Str(row, "url"), Description: record.Str(row, "text"),
		})
	}
	return found, nil
}

type pages struct{ clock *Clock }

var _ contracts.PageFetcher = pages{}

func (p pages) Fetch(ctx context.Context, address string, _ time.Duration) (contracts.Page, error) {
	_, result, err := chosenFrom(ctx)
	if err != nil {
		return contracts.Page{}, err
	}
	text := record.Str(result, "text")
	return contracts.Page{
		URL: address, FinalURL: cmp.Or(record.Str(result, "url"), address), Status: 200,
		ContentType: cmp.Or(record.Str(result, "raw_media_type"), plainText), Body: []byte(text), Text: text,
		Title: strings.TrimSpace(record.Str(result, "title")), FetchedAt: p.clock.Now(),
	}, nil
}
