package web

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
	"github.com/freQuensy23-coder/Tank/internal/webpage"
	"github.com/freQuensy23-coder/Tank/internal/websearch"
)

const session = "SES-1"

type searches struct {
	results  []contracts.SearchResult
	attempts int
	err      error
}

func (s searches) Search(
	ctx context.Context, _ string, onAttempt func(context.Context, contracts.SearchAttempt),
) ([]contracts.SearchResult, error) {
	for number := range s.attempts {
		onAttempt(ctx, contracts.SearchAttempt{Number: number + 1})
	}
	if s.err == nil && len(s.results) == 0 {
		return nil, &contracts.SearchError{
			Code: websearch.CodeNoResults, Text: "Firecrawl returned no search results", Attempts: s.attempts,
		}
	}
	return s.results, s.err
}

type pages func(address string, limit time.Duration) (contracts.Page, error)

func (p pages) Fetch(_ context.Context, address string, limit time.Duration) (contracts.Page, error) {
	return p(address, limit)
}

func tools(t *testing.T, d Deps) *Set {
	t.Helper()
	d.Gen, d.Clock = testkit.Generation(t), testkit.Clock()
	if d.Searcher == nil {
		d.Searcher = searches{}
	}
	if d.PageFetcher == nil {
		d.PageFetcher = pages(nil)
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func contract(t *testing.T) *toolargs.Contract {
	t.Helper()
	gen := testkit.Generation(t)
	names, err := identity.New(identity.Deps{Gen: gen})
	if err != nil {
		t.Fatal(err)
	}
	c, err := toolargs.New(toolargs.Deps{Gen: gen, Identity: names})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func view(e evidence) (id string, shown record.Record, err error) {
	item, err := e.item(session)
	return item.ItemID, items.View(item), err
}

func TestParity_web_results(t *testing.T) {
	c := contract(t)
	golden.Run(t, "testdata/golden/results.jsonl.gz", map[string]func(golden.Case) (any, error){
		"fetched": func(g golden.Case) (any, error) {
			args, err := golden.Args(g)
			if err != nil {
				return nil, err
			}
			mediaType, _ := args[2].(string)
			if mediaType == "" {
				mediaType = "application/octet-stream"
			}
			body := args[1].([]byte)
			set := tools(t, Deps{PageFetcher: pages(func(address string, _ time.Duration) (contracts.Page, error) {
				return contracts.Page{
					URL: address, FinalURL: address, ContentType: mediaType, Body: body, Text: webpage.Text(body),
					Title: "Fetched page", FetchedAt: testkit.Now(),
				}, nil
			})})
			prepared, err := set.fetch(t.Context(), contracts.ToolCall{}, record.Record{"url": args[0]})
			if err != nil {
				return nil, err
			}
			id, value, err := view(prepared.(evidence))
			if err != nil {
				return nil, err
			}
			text, err := c.Result("fetch_page", value)
			return record.Record{"item_id": id, "text": text}, err
		},
		"searched": func(g golden.Case) (any, error) {
			args, err := golden.Args(g)
			if err != nil {
				return nil, err
			}
			var list []contracts.SearchResult
			for _, value := range args[0].([]any) {
				row := value.(record.Record)
				list = append(list, contracts.SearchResult{
					Title: record.Str(row, "title"), URL: record.Str(row, "href"), Description: record.Str(row, "body"),
				})
			}
			attempts, _ := record.Int(record.Record{"n": args[1]}, "n")
			set := tools(t, Deps{Searcher: searches{results: list, attempts: int(attempts)}})
			prepared, err := set.search(t.Context(), contracts.ToolCall{}, record.Record{"query": "q"})
			if err != nil {
				return nil, err
			}
			ids, views := []any{}, []any{}
			for _, e := range prepared.(found).evidence {
				id, value, err := view(e)
				if err != nil {
					return nil, err
				}
				ids, views = append(ids, id), append(views, value)
			}
			text, err := c.Result("web_search", prepared.(found).answer(views))
			return record.Record{"item_ids": ids, "text": text}, err
		},
	}, golden.CompareOptions{})
}
