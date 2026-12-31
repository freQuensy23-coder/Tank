package tank

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/agent/llm"
	"github.com/freQuensy23-coder/Tank/internal/agent/loop"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type Clock = clock.Clock

type ShiftedClock struct {
	clock.System
	Shift time.Duration
}

func (c ShiftedClock) Now() time.Time { return c.System.Now().Add(c.Shift) }

func NewShiftedClock(shift time.Duration) Clock {
	if shift == 0 {
		return clock.System{}
	}
	return ShiftedClock{Shift: shift}
}

type ToolCallRequest struct {
	ID        string
	Name      string
	Arguments string
}

type ToolCallResult struct {
	CallID string
	Name   string
	Output string
}

type Message struct {
	Role        string
	Text        string
	ToolCalls   []ToolCallRequest
	ToolResults []ToolCallResult
}

type TurnRequest struct {
	Step      int
	System    string
	Messages  []Message
	ToolsJSON json.RawMessage
	Effort    string
}

type TurnResponse struct {
	Text      string
	ToolCalls []ToolCallRequest
	TokensIn  int32
	TokensOut int32
}

type LLM interface {
	Generate(ctx context.Context, req TurnRequest) (TurnResponse, error)
}

type llmAdapter struct {
	inner LLM
	step  atomic.Int64
}

var _ loop.Model = (*llmAdapter)(nil)

func (a *llmAdapter) Generate(ctx context.Context, r llm.Request) (*llm.Answer, error) {
	step := int(a.step.Add(1))
	sysPrompt, msgs := convertLLMMessages(r.Messages)
	resp, err := a.inner.Generate(ctx, TurnRequest{
		Step:      step,
		System:    sysPrompt,
		Messages:  msgs,
		ToolsJSON: r.Tools,
		Effort:    r.Effort,
	})
	if err != nil {
		return nil, err
	}
	blocks := make([]*schema.ContentBlock, 0, 1+len(resp.ToolCalls))
	if resp.Text != "" {
		blocks = append(blocks, &schema.ContentBlock{
			Type:             schema.ContentBlockTypeAssistantGenText,
			AssistantGenText: &schema.AssistantGenText{Text: resp.Text},
		})
	}
	for i, tc := range resp.ToolCalls {
		callID := tc.ID
		if callID == "" {
			callID = fmt.Sprintf("call_%d_%d", step, i+1)
		}
		blocks = append(blocks, &schema.ContentBlock{
			Type: schema.ContentBlockTypeFunctionToolCall,
			FunctionToolCall: &schema.FunctionToolCall{
				CallID:    callID,
				Name:      tc.Name,
				Arguments: tc.Arguments,
			},
		})
	}
	inTok, outTok := resp.TokensIn, resp.TokensOut
	return &llm.Answer{
		Message: &schema.AgenticMessage{
			Role:          schema.AgenticRoleTypeAssistant,
			ContentBlocks: blocks,
		},
		TokensIn:  &inTok,
		TokensOut: &outTok,
	}, nil
}

func convertLLMMessages(raw []llm.Message) (string, []Message) {
	var sysParts []string
	out := make([]Message, 0, len(raw))
	for _, m := range raw {
		if m == nil {
			continue
		}
		var textParts []string
		var calls []ToolCallRequest
		var results []ToolCallResult
		for _, b := range m.ContentBlocks {
			if b == nil {
				continue
			}
			if b.UserInputText != nil && b.UserInputText.Text != "" {
				textParts = append(textParts, b.UserInputText.Text)
			}
			if b.AssistantGenText != nil && b.AssistantGenText.Text != "" {
				textParts = append(textParts, b.AssistantGenText.Text)
			}
			if b.FunctionToolCall != nil {
				calls = append(calls, ToolCallRequest{
					ID:        b.FunctionToolCall.CallID,
					Name:      b.FunctionToolCall.Name,
					Arguments: b.FunctionToolCall.Arguments,
				})
			}
			if b.FunctionToolResult != nil {
				var resText []string
				for _, cb := range b.FunctionToolResult.Content {
					if cb != nil && cb.Text != nil && cb.Text.Text != "" {
						resText = append(resText, cb.Text.Text)
					}
				}
				results = append(results, ToolCallResult{
					CallID: b.FunctionToolResult.CallID,
					Name:   b.FunctionToolResult.Name,
					Output: strings.Join(resText, "\n"),
				})
			}
		}
		role := string(m.Role)
		joined := strings.Join(textParts, "\n")
		if m.Role == schema.AgenticRoleTypeSystem {
			if joined != "" {
				sysParts = append(sysParts, joined)
			}
			continue
		}
		out = append(out, Message{
			Role:        role,
			Text:        joined,
			ToolCalls:   calls,
			ToolResults: results,
		})
	}
	return strings.Join(sysParts, "\n\n"), out
}

type ScriptedLLM struct {
	mu    sync.Mutex
	turns []TurnResponse
	idx   int
	calls []TurnRequest
}

func NewScriptedLLM(turns ...TurnResponse) *ScriptedLLM {
	return &ScriptedLLM{turns: slices.Clone(turns)}
}

func (s *ScriptedLLM) Generate(_ context.Context, req TurnRequest) (TurnResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, req)
	if len(s.turns) == 0 {
		return TurnResponse{Text: "Done."}, nil
	}
	i := s.idx
	if i >= len(s.turns) {
		i = len(s.turns) - 1
	} else {
		s.idx++
	}
	return s.turns[i], nil
}

func (s *ScriptedLLM) Calls() []TurnRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage
	Run         func(ctx context.Context, args json.RawMessage) (string, error)
}

type SearchHit struct {
	URL         string
	Title       string
	Description string
}

type Searcher interface {
	Search(ctx context.Context, query string) ([]SearchHit, error)
}

type WebPage struct {
	URL         string
	FinalURL    string
	Status      int
	ContentType string
	Title       string
	Text        string
	Body        []byte
}

type PageFetcher interface {
	Fetch(ctx context.Context, url string) (WebPage, error)
}

type searcherAdapter struct{ inner Searcher }

func (a *searcherAdapter) Search(ctx context.Context, query string, _ func(context.Context, contracts.SearchAttempt)) ([]contracts.SearchResult, error) {
	hits, err := a.inner.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	out := make([]contracts.SearchResult, 0, len(hits))
	for _, h := range hits {
		out = append(out, contracts.SearchResult{URL: h.URL, Title: h.Title, Description: h.Description})
	}
	return out, nil
}

type fetcherAdapter struct{ inner PageFetcher }

func (a *fetcherAdapter) Fetch(ctx context.Context, url string, _ time.Duration) (contracts.Page, error) {
	p, err := a.inner.Fetch(ctx, url)
	if err != nil {
		return contracts.Page{}, err
	}
	finalURL := p.FinalURL
	if finalURL == "" {
		finalURL = p.URL
	}
	if finalURL == "" {
		finalURL = url
	}
	status := p.Status
	if status == 0 {
		status = 200
	}
	ct := p.ContentType
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	body := p.Body
	if len(body) == 0 && p.Text != "" {
		body = []byte(p.Text)
	}
	return contracts.Page{
		URL:         url,
		FinalURL:    finalURL,
		Status:      status,
		ContentType: ct,
		Title:       p.Title,
		Text:        p.Text,
		Body:        body,
	}, nil
}

type MemoryWeb struct {
	mu       sync.RWMutex
	pages    map[string]WebPage
	searchFn func(ctx context.Context, query string) ([]SearchHit, error)
	queries  []string
	fetched  []string
}

func NewMemoryWeb(pages map[string]WebPage, searchFn func(ctx context.Context, query string) ([]SearchHit, error)) *MemoryWeb {
	cp := make(map[string]WebPage, len(pages))
	for u, p := range pages {
		if p.URL == "" {
			p.URL = u
		}
		cp[u] = p
	}
	return &MemoryWeb{pages: cp, searchFn: searchFn}
}

func (m *MemoryWeb) Search(ctx context.Context, query string) ([]SearchHit, error) {
	m.mu.Lock()
	m.queries = append(m.queries, query)
	fn := m.searchFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, query)
	}
	terms := strings.Fields(strings.ToLower(query))
	m.mu.RLock()
	defer m.mu.RUnlock()
	var hits []SearchHit
	for u, p := range m.pages {
		hay := strings.ToLower(p.Title + " " + p.Text + " " + u)
		matched := len(terms) == 0
		for _, t := range terms {
			if len(t) >= 2 && strings.Contains(hay, t) {
				matched = true
				break
			}
		}
		if matched {
			snip := p.Text
			if len(snip) > 280 {
				snip = snip[:280]
			}
			hits = append(hits, SearchHit{URL: u, Title: p.Title, Description: snip})
		}
	}
	return hits, nil
}

func (m *MemoryWeb) Fetch(_ context.Context, url string) (WebPage, error) {
	m.mu.Lock()
	m.fetched = append(m.fetched, url)
	p, ok := m.pages[url]
	m.mu.Unlock()
	if !ok {
		return WebPage{}, fault.Runtime("page not found in MemoryWeb: %s", url)
	}
	return p, nil
}

func (m *MemoryWeb) Queries() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.queries)
}

func (m *MemoryWeb) FetchedURLs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.fetched)
}

type Classifier interface {
	Score(ctx context.Context, questionName, questionText string, state any) (float64, error)
	PromptVersion() string
}

type classifierAdapter struct{ inner Classifier }

func (c *classifierAdapter) Score(ctx context.Context, q contracts.Question, state any) (float64, contracts.Usage, error) {
	score, err := c.inner.Score(ctx, q.Name, q.Text, state)
	return score, contracts.Usage{}, err
}

func (c *classifierAdapter) PromptVersion() string { return c.inner.PromptVersion() }

type acceptAllClassifier struct{}

func (acceptAllClassifier) Score(_ context.Context, name, _ string, _ any) (float64, error) {
	if strings.Contains(strings.ToLower(name), "same") {
		return 0.0, nil
	}
	return 0.99, nil
}

func (acceptAllClassifier) PromptVersion() string { return "accept-all-v1" }

func AcceptAllClassifier() Classifier { return acceptAllClassifier{} }

type Alert struct {
	ReceiptID string
	Text      string
	ParseMode string
	ReplyTo   string
}

type DeliverySink interface {
	Deliver(ctx context.Context, alert Alert) (receiptID string, err error)
}

type MemorySink struct {
	mu     sync.Mutex
	nextID int64
	alerts []Alert
	ops    []string
}

func NewMemorySink() *MemorySink {
	return &MemorySink{nextID: 100}
}

func (s *MemorySink) Deliver(_ context.Context, alert Alert) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := strconv.FormatInt(s.nextID, 10)
	alert.ReceiptID = id
	s.alerts = append(s.alerts, alert)
	return id, nil
}

func (s *MemorySink) Alerts() []Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.alerts)
}

func (s *MemorySink) OpsMessages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ops)
}

func (s *MemorySink) recordOps(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ops = append(s.ops, text)
}

type discardSink struct{}

func (discardSink) Deliver(context.Context, Alert) (string, error) { return "", nil }

type deliveryBridge struct {
	mu       sync.Mutex
	sink     DeliverySink
	opsSink  func(string)
	alertsID int64
	opsID    int64
	nextID   int64
}

func newDeliveryBridge(sink DeliverySink) *deliveryBridge {
	if sink == nil {
		sink = discardSink{}
	}
	var opsFn func(string)
	if ms, ok := sink.(*MemorySink); ok {
		opsFn = ms.recordOps
	}
	return &deliveryBridge{
		sink:     sink,
		opsSink:  opsFn,
		alertsID: -1001,
		opsID:    -1002,
		nextID:   100,
	}
}

func (b *deliveryBridge) Chat(_ context.Context, name string) (int64, error) {
	if strings.Contains(strings.ToLower(name), "ops") {
		return b.opsID, nil
	}
	return b.alertsID, nil
}

func (b *deliveryBridge) GetUpdates(ctx context.Context, _ int64, _ time.Duration) ([]contracts.RawUpdate, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (b *deliveryBridge) GetMe(_ context.Context) (int64, error) { return 7, nil }
func (b *deliveryBridge) Member(_ context.Context, _, _ int64) (string, error) {
	return "administrator", nil
}

func (b *deliveryBridge) SendText(ctx context.Context, m contracts.TextMessage) (contracts.TelegramReceipt, error) {
	if m.ChatID == b.alertsID {
		var replyTo string
		if m.ReplyTo != nil {
			replyTo = strconv.FormatInt(*m.ReplyTo, 10)
		}
		receipt, err := b.sink.Deliver(ctx, Alert{
			Text:      m.Text,
			ParseMode: m.ParseMode,
			ReplyTo:   replyTo,
		})
		if err != nil {
			return contracts.TelegramReceipt{}, err
		}
		if id, pErr := strconv.ParseInt(receipt, 10, 64); pErr == nil && id > 0 {
			return contracts.TelegramReceipt{MessageID: id}, nil
		}
	} else if b.opsSink != nil {
		b.opsSink(m.Text)
	}
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.mu.Unlock()
	return contracts.TelegramReceipt{MessageID: id}, nil
}

func (b *deliveryBridge) EditText(_ context.Context, _, _ int64, _ string) error { return nil }
func (b *deliveryBridge) SendDocument(ctx context.Context, m contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return b.SendText(ctx, contracts.TextMessage{ChatID: m.ChatID, Text: m.Caption, ReplyTo: m.ReplyTo})
}
func (b *deliveryBridge) SendPhoto(ctx context.Context, m contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return b.SendText(ctx, contracts.TextMessage{ChatID: m.ChatID, Text: m.Caption, ReplyTo: m.ReplyTo})
}
func (b *deliveryBridge) AnswerCallback(_ context.Context, _, _ string, _ bool) error { return nil }
func (b *deliveryBridge) ClearButtons(_ context.Context, _, _ int64) error            { return nil }
func (b *deliveryBridge) Typing(_ context.Context, _ int64) error                     { return nil }
func (b *deliveryBridge) Download(_ context.Context, _ string, _ int64) ([]byte, error) {
	return nil, nil
}

type ExecResult struct {
	Output   string
	ExitCode int
}

type Workspace interface {
	Exec(ctx context.Context, command string, timeout time.Duration) (ExecResult, error)
	ReadFile(ctx context.Context, filePath string, limit int64) ([]byte, error)
	WriteFile(ctx context.Context, filePath string, content []byte, appendMode bool) error
	Exists(ctx context.Context, filePath string) (bool, error)
}

type Sandbox interface {
	Open(ctx context.Context, sessionID string, initialFiles map[string][]byte) (Workspace, error)
	Close(ctx context.Context) error
}

type MemorySandbox struct {
	mu    sync.RWMutex
	files map[string][]byte
}

func NewMemorySandbox(files map[string][]byte) *MemorySandbox {
	cp := make(map[string][]byte, len(files))
	for k, v := range files {
		cp[path.Clean(k)] = slices.Clone(v)
	}
	return &MemorySandbox{files: cp}
}

func (s *MemorySandbox) Open(_ context.Context, _ string, initialFiles map[string][]byte) (Workspace, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	boxFiles := make(map[string][]byte, len(s.files)+len(initialFiles))
	for k, v := range s.files {
		boxFiles[k] = slices.Clone(v)
	}
	for k, v := range initialFiles {
		boxFiles[path.Clean(k)] = slices.Clone(v)
	}
	return &memoryWorkspace{files: boxFiles}, nil
}

func (s *MemorySandbox) Close(context.Context) error { return nil }

type memoryWorkspace struct {
	mu    sync.RWMutex
	files map[string][]byte
}

func (b *memoryWorkspace) Exec(_ context.Context, _ string, _ time.Duration) (ExecResult, error) {
	return ExecResult{Output: "memory sandbox: bash disabled", ExitCode: 0}, nil
}

func (b *memoryWorkspace) WriteFile(_ context.Context, p string, content []byte, appendMode bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	clean := path.Clean(p)
	if appendMode {
		b.files[clean] = append(b.files[clean], content...)
		return nil
	}
	b.files[clean] = slices.Clone(content)
	return nil
}

func (b *memoryWorkspace) ReadFile(_ context.Context, p string, limit int64) ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	data, ok := b.files[path.Clean(p)]
	if !ok {
		return nil, fault.Runtime("file not found: %s", p)
	}
	if limit > 0 && int64(len(data)) > limit {
		return slices.Clone(data[:limit]), nil
	}
	return slices.Clone(data), nil
}

func (b *memoryWorkspace) Exists(_ context.Context, p string) (bool, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	_, ok := b.files[path.Clean(p)]
	return ok, nil
}

type sandboxBridge struct {
	inner Sandbox
}

func (b *sandboxBridge) Ready(context.Context) error { return nil }
func (b *sandboxBridge) Close(ctx context.Context) error {
	return b.inner.Close(ctx)
}
func (b *sandboxBridge) Remove(context.Context, string) error { return nil }
func (b *sandboxBridge) Sweep(context.Context, func(context.Context, string) (bool, error)) error {
	return nil
}

func (b *sandboxBridge) Open(ctx context.Context, sessionID string, files contracts.SessionFiles) (contracts.Box, error) {
	initFiles := make(map[string][]byte, len(files.Sheets))
	for tokenID, md := range files.Sheets {
		initFiles["/workspace/token-context/"+tokenID+".md"] = []byte(md)
	}
	ws, err := b.inner.Open(ctx, sessionID, initFiles)
	if err != nil {
		return nil, err
	}
	return &workspaceBox{inner: ws}, nil
}

func (b *sandboxBridge) Builtins() []contracts.BuiltinTool {
	return []contracts.BuiltinTool{
		{
			Schema: contracts.ToolSchema{
				Name:        "read",
				Description: "Read a file from the workspace.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
			},
			Run: func(ctx context.Context, box contracts.Box, raw json.RawMessage) (string, []contracts.ImageRef, error) {
				var args struct {
					Path string `json:"path"`
				}
				if err := json.Unmarshal(raw, &args); err != nil {
					return "", nil, err
				}
				data, err := box.ReadFile(ctx, args.Path, 1<<20)
				if err != nil {
					return "", nil, err
				}
				return string(data), nil, nil
			},
		},
		{
			Schema: contracts.ToolSchema{
				Name:        "write",
				Description: "Write a file in the workspace.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`),
			},
			Run: func(ctx context.Context, box contracts.Box, raw json.RawMessage) (string, []contracts.ImageRef, error) {
				var args struct {
					Path    string `json:"path"`
					Content string `json:"content"`
				}
				if err := json.Unmarshal(raw, &args); err != nil {
					return "", nil, err
				}
				if err := box.WriteFile(ctx, args.Path, []byte(args.Content), false); err != nil {
					return "", nil, err
				}
				return "ok", nil, nil
			},
		},
	}
}

type workspaceBox struct {
	inner Workspace
}

func (w *workspaceBox) Exec(ctx context.Context, command string, timeout time.Duration) (contracts.ExecResult, error) {
	res, err := w.inner.Exec(ctx, command, timeout)
	if err != nil {
		return contracts.ExecResult{}, err
	}
	return contracts.ExecResult{Output: res.Output, ExitCode: res.ExitCode}, nil
}

func (w *workspaceBox) WriteFile(ctx context.Context, p string, content []byte, appendMode bool) error {
	return w.inner.WriteFile(ctx, p, content, appendMode)
}

func (w *workspaceBox) ReadFile(ctx context.Context, p string, limit int64) ([]byte, error) {
	return w.inner.ReadFile(ctx, p, limit)
}

func (w *workspaceBox) Exists(ctx context.Context, p string) (bool, error) {
	return w.inner.Exists(ctx, p)
}

func (w *workspaceBox) Replaced() bool                     { return false }
func (w *workspaceBox) Spec() string                       { return "custom-sandbox" }
func (w *workspaceBox) CloseBrowser(context.Context) error { return nil }

type extraToolsSandbox struct {
	contracts.Sandbox
	extra []contracts.BuiltinTool
}

func (s *extraToolsSandbox) Builtins() []contracts.BuiltinTool {
	base := s.Sandbox.Builtins()
	out := make([]contracts.BuiltinTool, 0, len(base)+len(s.extra))
	out = append(out, base...)
	out = append(out, s.extra...)
	return out
}

func convertTools(tools []Tool) []contracts.BuiltinTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]contracts.BuiltinTool, 0, len(tools))
	for _, t := range tools {
		tool := t
		params := tool.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, contracts.BuiltinTool{
			Schema: contracts.ToolSchema{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  params,
			},
			Run: func(ctx context.Context, _ contracts.Box, raw json.RawMessage) (string, []contracts.ImageRef, error) {
				res, err := tool.Run(ctx, raw)
				return res, nil, err
			},
		})
	}
	return out
}

type noCapture struct{}

func (noCapture) Fetch(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	return captureapi.FetchResponse{}, fault.Runtime("capture disabled")
}
func (noCapture) Repair(context.Context, string, time.Time, time.Time, time.Duration) (map[string]captureapi.Repaired, error) {
	return nil, fault.Runtime("capture disabled")
}
func (noCapture) Streams(context.Context) ([]captureapi.StreamState, bool) { return nil, false }

type stubResolver struct{}

func (stubResolver) LookupHost(context.Context, string) ([]string, error) {
	return []string{"198.51.100.1"}, nil
}
