package web

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/webpage"
	"github.com/freQuensy23-coder/Tank/internal/websearch"
)

const (
	defaultFetchSeconds = 20.0
	billingBasis        = "FIRECRAWL_CREDITS"
)

type Deps struct {
	Gen         *config.Generation
	Clock       clock.Clock
	Searcher    contracts.Searcher
	PageFetcher contracts.PageFetcher
	Log         *slog.Logger
}

type Set struct {
	clock    clock.Clock
	searcher contracts.Searcher
	pages    contracts.PageFetcher
	checker  *webpage.Checker
	log      *slog.Logger
}

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	if d.Gen == nil || d.Clock == nil || d.Searcher == nil || d.PageFetcher == nil || d.Log == nil {
		return nil, fault.Config("Web tools need a configuration, a clock, a searcher, a page fetcher and a log")
	}
	return &Set{
		clock: d.Clock, searcher: d.Searcher, pages: d.PageFetcher, checker: webpage.NewChecker(d.Gen), log: d.Log,
	}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: "web_search", Fit: true, Prepare: s.search, Handle: s.storeResults},
		{Name: "fetch_page", Fit: true, Prepare: s.fetch, Handle: storePage},
	}
}

type found struct {
	evidence []evidence
	attempts int
	nothing  *contracts.SearchError
}

func (s *Set) search(ctx context.Context, call contracts.ToolCall, args record.Record) (any, error) {
	var out found
	results, err := s.searcher.Search(ctx, record.Str(args, "query"),
		func(ctx context.Context, a contracts.SearchAttempt) {
			out.attempts = a.Number
			s.report(ctx, call, a)
		})
	if errors.As(err, &out.nothing) && out.nothing.Code == websearch.CodeNoResults {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	observed := s.clock.Now()
	for _, result := range results {
		if err := s.checker.Address(result.URL); err != nil {
			return nil, err
		}
		original, err := record.Canonical(record.Record{
			"title": result.Title, "href": result.URL, "body": result.Description,
		})
		if err != nil {
			return nil, err
		}
		if err := s.checker.Content([]byte(original)); err != nil {
			return nil, err
		}
		out.evidence = append(out.evidence, evidence{
			kind: searchResult, feed: "web:search", url: result.URL, title: result.Title, text: result.Description,
			original: []byte(original), mediaType: "application/json", observedAt: observed,
		})
	}
	return out, nil
}

func (s *Set) report(ctx context.Context, call contracts.ToolCall, a contracts.SearchAttempt) {
	fields := []any{
		"provider", websearch.Provider, "session", call.SessionID, "attempt", a.Number, "status", a.Status,
		"took_ms", a.Took.Milliseconds(),
	}
	if a.Credits != nil {
		fields = append(fields, "credits", *a.Credits)
	}
	if a.Error != "" {
		fields = append(fields, "error", a.Error)
	}
	s.log.InfoContext(ctx, "Web search attempt", fields...)
}

func (s *Set) storeResults(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, _ record.Record, prepared any,
) (any, error) {
	out, ok := prepared.(found)
	if !ok {
		return nil, fault.Runtime("web_search was not prepared")
	}
	views := []any{}
	for _, e := range out.evidence {
		view, err := e.store(ctx, tx, call.SessionID)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return out.answer(views), nil
}

func (f found) answer(views []any) record.Record {
	if e := f.nothing; e != nil {
		return record.Record{"items": []any{}, "search": record.Record{
			"provider": websearch.Provider, "error": e.Code, "message": e.Text, "attempts": e.Attempts,
			"retryable": e.CanRetry, "verification": "UNCONFIRMED", "certainty": "MEDIUM",
		}}
	}
	return record.Record{
		"items": views, "provider": websearch.Provider, "attempts": f.attempts, "billing_basis": billingBasis,
	}
}

func (s *Set) fetch(ctx context.Context, _ contracts.ToolCall, args record.Record) (any, error) {
	seconds, given := record.Float(args, "timeout_s")
	if !given || seconds == 0 {
		seconds = defaultFetchSeconds
	}
	limit := time.Duration(math.Min(seconds, defaultFetchSeconds) * float64(time.Second))
	page, err := s.pages.Fetch(ctx, record.Str(args, "url"), limit)
	if err != nil {
		return nil, err
	}
	return evidence{
		kind: fetchedPage, feed: "web:page", url: page.FinalURL, requested: pytext.Strip(record.Str(args, "url")),
		title: page.Title, text: page.Text,
		original: page.Body, mediaType: page.ContentType, observedAt: page.FetchedAt,
	}, nil
}

func storePage(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, _ record.Record, prepared any,
) (any, error) {
	page, ok := prepared.(evidence)
	if !ok {
		return nil, fault.Runtime("fetch_page was not prepared")
	}
	return page.store(ctx, tx, call.SessionID)
}
