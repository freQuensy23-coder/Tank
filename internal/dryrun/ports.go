package dryrun

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	noteText = "This is a rehearsal. Now it is %s. Pages can show what was published later. " +
		"Do not use anything published after this moment, and do not take its age today for its age then."
	laterText = "Read later than the moment of this case. Ignore what is dated after %s."

	questionRelevant = "relevant"
)

func moment(at time.Time) string { return at.UTC().Format("2006-01-02 15:04 UTC") }

func later(c clock.Clock, text string) string {
	return fmt.Sprintf(laterText, moment(c.Now())) + "\n" + text
}

type searcher struct {
	contracts.Searcher
	clock clock.Clock
}

func (s searcher) Search(
	ctx context.Context, query string, onAttempt func(ctx context.Context, a contracts.SearchAttempt),
) ([]contracts.SearchResult, error) {
	found, err := s.Searcher.Search(ctx, query, onAttempt)
	marked := make([]contracts.SearchResult, len(found))
	for i, result := range found {
		result.Description = later(s.clock, result.Description)
		marked[i] = result
	}
	return marked, err
}

type pages struct {
	contracts.PageFetcher
	clock clock.Clock
}

func (p pages) Fetch(ctx context.Context, url string, limit time.Duration) (contracts.Page, error) {
	page, err := p.PageFetcher.Fetch(ctx, url, limit)
	if err != nil {
		return page, err
	}
	page.Text, page.FetchedAt = later(p.clock, page.Text), p.clock.Now()
	return page, nil
}

func (w *World) Searcher(real contracts.Searcher) contracts.Searcher {
	return searcher{Searcher: real, clock: w.Clock}
}

func (w *World) Pages(real contracts.PageFetcher) contracts.PageFetcher {
	return pages{PageFetcher: real, clock: w.Clock}
}

type Everything struct{}

func (Everything) Score(_ context.Context, question contracts.Question, _ any) (float64, contracts.Usage, error) {
	if question.Name == questionRelevant {
		return 1, contracts.Usage{}, nil
	}
	return 0, contracts.Usage{}, nil
}

func (Everything) PromptVersion() string { return "" }

type NoCapture struct{}

func (NoCapture) Fetch(context.Context, captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	return captureapi.FetchResponse{}, noService("tank-capture")
}

func (NoCapture) Repair(
	context.Context, string, time.Time, time.Time, time.Duration,
) (map[string]captureapi.Repaired, error) {
	return nil, noService("tank-capture")
}

func (NoCapture) Streams(context.Context) ([]captureapi.StreamState, bool) { return nil, false }

func noService(name string) error { return fault.Runtime("A rehearsal has no %s", name) }

type Recorder struct{ sent atomic.Int64 }

func (r *Recorder) receipt() (contracts.TelegramReceipt, error) {
	return contracts.TelegramReceipt{MessageID: r.sent.Add(1)}, nil
}

func (r *Recorder) SendText(context.Context, contracts.TextMessage) (contracts.TelegramReceipt, error) {
	return r.receipt()
}

func (r *Recorder) SendDocument(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return r.receipt()
}

func (r *Recorder) SendPhoto(context.Context, contracts.FileMessage) (contracts.TelegramReceipt, error) {
	return r.receipt()
}

func (r *Recorder) EditText(context.Context, int64, int64, string) error { return nil }

func (r *Recorder) AnswerCallback(context.Context, string, string, bool) error { return nil }

func (r *Recorder) ClearButtons(context.Context, int64, int64) error { return nil }

func (r *Recorder) Typing(context.Context, int64) error { return nil }

func (r *Recorder) Chat(context.Context, string) (int64, error) { return 0, noService("Telegram") }

func (r *Recorder) GetMe(context.Context) (int64, error) { return 0, noService("Telegram") }

func (r *Recorder) GetUpdates(context.Context, int64, time.Duration) ([]contracts.RawUpdate, error) {
	return nil, noService("Telegram")
}

func (r *Recorder) Member(context.Context, int64, int64) (string, error) {
	return "", noService("Telegram")
}

func (r *Recorder) Download(context.Context, string, int64) ([]byte, error) {
	return nil, noService("Telegram")
}
