//go:build integration

package replay

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func TestACapturedSearchGivesItsResultsAgain(t *testing.T) {
	s := newStage(t)
	hit := func(title, url, text string) record.Record {
		return record.Record{"title": title, "url": url, "text": text, "evidence_kind": "SEARCH_RESULT"}
	}
	asked := func(n int, at, query, status string, result record.Record) record.Record {
		return record.Record{
			"n": n, "at": at, "tool": "web_search", "arguments": record.Record{"query": query}, "status": status, "result": result,
		}
	}
	report := s.finished(s.given(record.Record{"calls": []any{
		asked(1, "2020-03-01T12:01:00Z", "fee switch", "OK", record.Record{
			"items":    []any{hit("One", "https://x.io/1", "First text"), hit("Two", "https://x.io/2", "Second text")},
			"provider": "firecrawl", "attempts": 2, "billing_basis": "FIRECRAWL_CREDITS",
		}),
		asked(2, "2020-03-01T12:01:10Z", "nothing", "OK", record.Record{
			"items": []any{}, "search": record.Record{
				"provider": "firecrawl", "error": "NO_RESULTS", "message": "No results", "attempts": 1, "retryable": true,
				"verification": "UNCONFIRMED", "certainty": "MEDIUM",
			},
		}),
		asked(3, "2020-03-01T12:01:20Z", "broken", "ERROR", record.Record{"ok": false, "error": record.Record{
			"type": "SearchError", "reason": "The search provider is unavailable", "category": "SEARCH",
		}}),
	}}), CapturedTools)
	var answers []any
	for _, row := range report.Output.ToolResults {
		result := record.Map(row, "result")
		for _, found := range record.List(result, "items") {
			item, _ := found.(record.Record)
			answers = append(answers, record.Str(item, "title")+" "+record.Str(item, "url")+" "+record.Str(item, "text"))
		}
		delete(result, "items")
		text, err := record.Dumps(result, record.Style{SortKeys: true})
		must(t, err)
		answers = append(answers, record.Str(row, "status")+" "+string(text))
	}
	same(t, answers, []any{
		"One https://x.io/1 First text", "Two https://x.io/2 Second text",
		`OK {"attempts": 2, "billing_basis": "FIRECRAWL_CREDITS", "provider": "firecrawl"}`,
		`OK {"search": {"attempts": 1, "certainty": "MEDIUM", "error": "NO_RESULTS", "message": "No results", ` +
			`"provider": "firecrawl", "retryable": true, "verification": "UNCONFIRMED"}}`,
		`ERROR {"error": {"category": "SEARCH", "reason": "The search provider is unavailable", "type": "SearchError"}, "ok": false}`,
	})
}
