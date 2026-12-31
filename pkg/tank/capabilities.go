package tank

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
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

// Clock is Tank's injectable time source.
type Clock = clock.Clock

// ShiftedClock shifts wall time by a constant offset (for time-isolated historical replays).
type ShiftedClock struct {
	clock.System
	Shift time.Duration
}

// Now returns the current system time shifted by Shift.
func (c ShiftedClock) Now() time.Time { return c.System.Now().Add(c.Shift) }

// NewShiftedClock returns a Clock shifted by the given duration.
func NewShiftedClock(shift time.Duration) Clock {
	if shift == 0 {
		return clock.System{}
	}
	return ShiftedClock{Shift: shift}
}

// ---------------------------------------------------------------------------
// Pluggable LLM Capability
// ---------------------------------------------------------------------------

// ToolCallRequest represents a function call emitted by an LLM implementation.
type ToolCallRequest struct {
	ID        string
	Name      string
	Arguments string
}

// TurnRequest is passed to a custom LLM capability on each reasoning step.
type TurnRequest struct {
	Step      int
	ToolsJSON json.RawMessage
	Effort    string
}

// TurnResponse is returned by a custom LLM capability.
type TurnResponse struct {
	Text      string
	ToolCalls []ToolCallRequest
	TokensIn  int32
	TokensOut int32
}

// LLM is a clean public interface for plugging in ANY LLM provider or mock model.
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
	resp, err := a.inner.Generate(ctx, TurnRequest{
		Step:      step,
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

// ScriptedLLM replays a fixed sequence of TurnResponses for deterministic e2e tests.
type ScriptedLLM struct {
	mu    sync.Mutex
	turns []TurnResponse
	idx   int
	calls []TurnRequest
}

// NewScriptedLLM returns a deterministic mock LLM that emits turns in order.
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

// Calls returns all requests received by the scripted LLM.
func (s *ScriptedLLM) Calls() []TurnRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// ---------------------------------------------------------------------------
// Pluggable Web Search & Page Fetch Capabilities
// ---------------------------------------------------------------------------

// SearchHit is one search result returned by a Searcher capability.
type SearchHit struct {
	Title       string
	URL         string
	Description string
}

// Searcher provides web search (real Firecrawl or fake in-memory search).
type Searcher interface {
	Search(ctx context.Context, query string) ([]SearchHit, error)
}

// WebPage is a fetched web document returned by a PageFetcher capability.
type WebPage struct {
	URL         string
	Status      int
	ContentType string
	Title       string
	Text        string
	Body        []byte
}

// PageFetcher provides web page fetching (real HTTP/capture or fake in-memory pages).
type PageFetcher interface {
	Fetch(ctx context.Context, url string) (WebPage, error)
}

type searcherAdapter struct{ inner Searcher }

func (a *searcherAdapter) Search(ctx context.Context, query string, _ func(context.Context, contracts.SearchAttempt)) ([]contracts.SearchResult, error) {
	hits, err := a.inner.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	out := make([]contracts.SearchResult, len(hits))
	for i, h := range hits {
		out[i] = contracts.SearchResult{Title: h.Title, URL: h.URL, Description: h.Description}
	}
	return out, nil
}

type fetcherAdapter struct{ inner PageFetcher }

func (a *fetcherAdapter) Fetch(ctx context.Context, url string, _ time.Duration) (contracts.Page, error) {
	p, err := a.inner.Fetch(ctx, url)
	if err != nil {
		return contracts.Page{}, err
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
		FinalURL:    url,
		Status:      status,
		ContentType: ct,
		Title:       p.Title,
		Text:        p.Text,
		Body:        body,
	}, nil
}

// MemoryWeb is a lightweight fake internet implementing both Searcher and PageFetcher.
type MemoryWeb struct {
	mu       sync.RWMutex
	pages    map[string]WebPage
	searchFn func(ctx context.Context, query string) ([]SearchHit, error)
	queries  []string
	fetched  []string
}

// NewMemoryWeb creates an in-memory fake internet from static pages and an optional search function.
// If searchFn is nil, Search matches query words against stored page titles, URLs, and text.
func NewMemoryWeb(pages map[string]WebPage, searchFn func(ctx context.Context, query string) ([]SearchHit, error)) *MemoryWeb {
	cp := make(map[string]WebPage, len(pages))
	for k, v := range pages {
		if v.URL == "" {
			v.URL = k
		}
		cp[k] = v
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
	m.mu.RLock()
	defer m.mu.RUnlock()
	terms := strings.Fields(strings.ToLower(query))
	var hits []SearchHit
	for u, p := range m.pages {
		hay := strings.ToLower(p.Title + " " + u + " " + p.Text)
		matched := false
		for _, term := range terms {
			if len(term) >= 2 && strings.Contains(hay, term) {
				matched = true
				break
			}
		}
		if matched || len(terms) == 0 {
			desc := p.Text
			if len(desc) > 220 {
				desc = desc[:220]
			}
			hits = append(hits, SearchHit{Title: p.Title, URL: u, Description: desc})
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
		return WebPage{URL: url, Status: 404}, fault.Runtime("page not found: %s", url)
	}
	return p, nil
}

// Queries returns every search query executed against this fake internet.
func (m *MemoryWeb) Queries() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.queries)
}

// FetchedURLs returns every URL fetched from this fake internet.
func (m *MemoryWeb) FetchedURLs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.fetched)
}

// ---------------------------------------------------------------------------
// Pluggable Classifier Capability (Decision-1)
// ---------------------------------------------------------------------------

// Classifier scores news relevance and story-routing similarity.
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
	// Pass all items through relevance filter; create new stories cleanly unless routing matches.
	if strings.Contains(strings.ToLower(name), "route") {
		return 0.0, nil
	}
	return 1.0, nil
}

func (acceptAllClassifier) PromptVersion() string { return "accept-all-v1" }

// AcceptAllClassifier returns a Classifier that admits every news item directly to the agent.
func AcceptAllClassifier() Classifier { return acceptAllClassifier{} }

// ---------------------------------------------------------------------------
// Pluggable Delivery Sink (Replaces Telegram in Tests & Benchmarks)
// ---------------------------------------------------------------------------

// DeliveredMessage represents one outbound alert or ops message captured by a DeliverySink.
type DeliveredMessage struct {
	MessageID int64
	ChatID    int64
	Text      string
	ParseMode string
	ReplyTo   *int64
}

// DeliverySink is a pluggable destination for Tank's alerts and ops updates.
type DeliverySink interface {
	asContract() contracts.TelegramClient
}

// MemorySink captures all outbound Telegram messages in memory without network calls.
type MemorySink struct {
	mu       sync.Mutex
	nextID   int64
	messages []DeliveredMessage
	alertsID int64
}

// NewMemorySink returns an in-memory delivery sink recording all alerts and ops messages.
func NewMemorySink() *MemorySink {
	return &MemorySink{nextID: 100, alertsID: -1001}
}

func (s *MemorySink) asContract() contracts.TelegramClient { return s }

// Alerts returns all messages delivered to the alerts chat.
func (s *MemorySink) Alerts() []DeliveredMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []DeliveredMessage
	for _, m := range s.messages {
		if m.ChatID == s.alertsID {
			out = append(out, m)
		}
	}
	return out
}

// Messages returns every outbound message (alerts + ops).
func (s *MemorySink) Messages() []DeliveredMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.messages)
}

func (s *MemorySink) Chat(_ context.Context, name string) (int64, error) {
	if strings.Contains(strings.ToLower(name), "ops") {
		return -1002, nil
	}
	return s.alertsID, nil
}
func (s *MemorySink) GetUpdates(ctx context.Context, _ int64, _ time.Duration) ([]contracts.RawUpdate, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (s *MemorySink) GetMe(_ context.Context) (int64, error) { return 7, nil }
func (s *MemorySink) Member(_ context.Context, _, _ int64) (string, error) {
	return "administrator", nil
}
func (s *MemorySink) SendText(_ context.Context, m contracts.TextMessage) (contracts.TelegramReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := s.nextID
	s.messages = append(s.messages, DeliveredMessage{
		MessageID: id, ChatID: m.ChatID, Text: m.Text, ParseMode: m.ParseMode, ReplyTo: m.ReplyTo,
	})
	return contracts.TelegramReceipt{MessageID: id}, nil
}
func (s *MemorySink) EditText(_ context.Context, chatID, messageID int64, html string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		if s.messages[i].ChatID == chatID && s.messages[i].MessageID == messageID {
			s.messages[i].Text = html
			return nil
		}
	}
	return nil
}
func (s *MemorySink) SendDocument(_ context.Context, m contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return s.SendText(context.Background(), contracts.TextMessage{ChatID: m.ChatID, Text: m.Caption, ReplyTo: m.ReplyTo})
}
func (s *MemorySink) SendPhoto(_ context.Context, m contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return s.SendText(context.Background(), contracts.TextMessage{ChatID: m.ChatID, Text: m.Caption, ReplyTo: m.ReplyTo})
}
func (s *MemorySink) AnswerCallback(_ context.Context, _, _ string, _ bool) error { return nil }
func (s *MemorySink) ClearButtons(_ context.Context, _, _ int64) error            { return nil }
func (s *MemorySink) Typing(_ context.Context, _ int64) error                     { return nil }
func (s *MemorySink) Download(_ context.Context, _ string, _ int64) ([]byte, error) {
	return nil, nil
}

// ---------------------------------------------------------------------------
// Pluggable In-Memory Sandbox (Zero Docker for Fast E2E Tests!)
// ---------------------------------------------------------------------------

// Sandbox is a pluggable execution sandbox for Tank's agent.
type Sandbox interface {
	asContract() contracts.Sandbox
}

// MemorySandbox is a zero-Docker in-memory Sandbox supporting file read/write tools.
type MemorySandbox struct {
	mu    sync.RWMutex
	files map[string][]byte
}

// NewMemorySandbox creates an in-memory Sandbox pre-populated with optional files.
func NewMemorySandbox(files map[string][]byte) *MemorySandbox {
	cp := make(map[string][]byte, len(files))
	for k, v := range files {
		cp[path.Clean(k)] = slices.Clone(v)
	}
	return &MemorySandbox{files: cp}
}

func (s *MemorySandbox) asContract() contracts.Sandbox { return s }
func (s *MemorySandbox) Ready(context.Context) error   { return nil }
func (s *MemorySandbox) Close(context.Context) error   { return nil }
func (s *MemorySandbox) Remove(context.Context, string) error {
	return nil
}
func (s *MemorySandbox) Sweep(context.Context, func(context.Context, string) (bool, error)) error {
	return nil
}

func (s *MemorySandbox) Open(_ context.Context, _ string, files contracts.SessionFiles) (contracts.Box, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	boxFiles := make(map[string][]byte, len(s.files)+len(files.Sheets))
	for k, v := range s.files {
		boxFiles[k] = slices.Clone(v)
	}
	for tokenID, md := range files.Sheets {
		boxFiles["/workspace/token-context/"+tokenID+".md"] = []byte(md)
	}
	return &memoryBox{files: boxFiles}, nil
}

func (s *MemorySandbox) Builtins() []contracts.BuiltinTool {
	return []contracts.BuiltinTool{
		{
			Schema: contracts.ToolSchema{
				Name:        "read",
				Description: "Read a file from the workspace.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
			},
			Run: func(_ context.Context, box contracts.Box, raw json.RawMessage) (string, []contracts.ImageRef, error) {
				var args struct {
					Path string `json:"path"`
				}
				if err := json.Unmarshal(raw, &args); err != nil {
					return "", nil, err
				}
				data, err := box.ReadFile(context.Background(), args.Path, 1<<20)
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
			Run: func(_ context.Context, box contracts.Box, raw json.RawMessage) (string, []contracts.ImageRef, error) {
				var args struct {
					Path    string `json:"path"`
					Content string `json:"content"`
				}
				if err := json.Unmarshal(raw, &args); err != nil {
					return "", nil, err
				}
				if err := box.WriteFile(context.Background(), args.Path, []byte(args.Content), false); err != nil {
					return "", nil, err
				}
				return "ok", nil, nil
			},
		},
	}
}

type memoryBox struct {
	mu    sync.RWMutex
	files map[string][]byte
}

func (b *memoryBox) Exec(_ context.Context, _ string, _ time.Duration) (contracts.ExecResult, error) {
	return contracts.ExecResult{Output: "memory sandbox: bash disabled", ExitCode: 0}, nil
}
func (b *memoryBox) WriteFile(_ context.Context, p string, content []byte, _ bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[path.Clean(p)] = slices.Clone(content)
	return nil
}
func (b *memoryBox) ReadFile(_ context.Context, p string, limit int64) ([]byte, error) {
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
func (b *memoryBox) Exists(_ context.Context, p string) (bool, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	_, ok := b.files[path.Clean(p)]
	return ok, nil
}
func (b *memoryBox) Replaced() bool                  { return false }
func (b *memoryBox) Spec() string                    { return "memory-sandbox" }
func (b *memoryBox) CloseBrowser(context.Context) error { return nil }

// ---------------------------------------------------------------------------
// Stubs for Offline Capture & DNS Resolution
// ---------------------------------------------------------------------------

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
