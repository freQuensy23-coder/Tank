package sourceparse_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type call struct {
	t      testing.TB
	parser *sourceparse.Parser
	args   []any
}

func newParser(t testing.TB) *sourceparse.Parser {
	t.Helper()
	parser, err := sourceparse.New(sourceparse.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	return parser
}

func savedBody(t testing.TB, name string) []byte {
	t.Helper()
	stored, err := os.ReadFile(filepath.Join("testdata", "bodies", name+".gz"))
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := gzip.NewReader(bytes.NewReader(stored))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(unzipped)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (c call) text(i int) string {
	text, _ := c.args[i].(string)
	return text
}

func (c call) record(i int) record.Record {
	fields, _ := c.args[i].(record.Record)
	return fields
}

func (c call) body() []byte {
	source, ok := c.args[0].(record.Record)
	if !ok {
		return []byte(c.text(0))
	}
	data := savedBody(c.t, record.Str(source, "body"))
	for _, pair := range record.List(source, "replace") {
		change := pair.([]any)
		data = bytes.ReplaceAll(data, []byte(change[0].(string)), []byte(change[1].(string)))
	}
	if cut, ok := record.Int(source, "cut"); ok {
		data = data[:cut]
	}
	return data
}

func parsedRecord(parsed contracts.Parsed, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	failures := make([]any, len(parsed.Errors))
	for i, e := range parsed.Errors {
		failure := record.Record{"reason": e.Reason}
		if e.EntryIndex != nil {
			failure["entry_index"] = *e.EntryIndex
			failure["entry_sha256"] = e.EntrySHA256
			failure["entry"] = e.Entry
		}
		if e.Reason != "ENTRY_WITHOUT_ID_OR_URL" {
			failure["error"] = e.Error
		}
		failures[i] = failure
	}
	return record.Record{"rows": parsed.Rows, "errors": failures, "wire_count": parsed.WireCount}, nil
}

func (c call) instrumentChanges() (any, error) {
	var previous record.Record
	if c.args[1] != nil {
		previous = c.record(1)
	}
	foundOn := map[string]int{}
	for symbol := range c.record(4) {
		page, _ := record.Int(c.record(4), symbol)
		foundOn[symbol] = int(page)
	}
	changed, digest, err := c.parser.InstrumentChanges(c.record(0), previous, c.record(2), nil, foundOn, "completed")
	for _, row := range changed {
		if row["observed_at"] != "completed" {
			c.t.Errorf("observed_at = %v", row["observed_at"])
		}
		delete(row, "observed_at")
		row["page"] = row[sourceparse.PageKey]
		delete(row, sourceparse.PageKey)
	}
	return record.Record{"rows": changed, "digest": digest}, err
}

func publication(t testing.TB, fields record.Record) rows.Item {
	t.Helper()
	item := rows.Item{URL: record.StrPtr(fields, "url")}
	if published := record.Str(fields, "published_at"); published != "" {
		at, err := timeprec.ParseTime(published)
		if err != nil {
			t.Fatal(err)
		}
		item.PublishedAt = &at
	}
	return item
}

func optionalText(text string, ok bool) any {
	if !ok {
		return nil
	}
	return text
}

func splitURL(raw string) (any, error) {
	parts, err := pyurl.Split(raw)
	if err != nil {
		return nil, err
	}
	host := parts.Hostname()
	return []any{
		parts.Scheme, parts.Netloc, parts.Path, parts.Query, parts.Fragment,
		optionalText(host, host != ""), parts.String(),
	}, nil
}

var functions = map[string]func(c call) (any, error){
	"text": func(c call) (any, error) { return c.parser.Text(c.body()), nil },
	"published": func(c call) (any, error) {
		return optionalText(c.parser.Published(c.args[0])), nil
	},
	"timestamp_fields": func(c call) (any, error) {
		return c.parser.TimestampFields(c.args[0], c.text(1), c.args[2] == true), nil
	},
	"feeds": func(c call) (any, error) {
		return parsedRecord(c.parser.Feeds(c.body(), c.text(1), c.record(2)))
	},
	"article_links": func(c call) (any, error) { return c.parser.ArticleLinks(c.body(), c.record(1)) },
	"publisher_cms_entries": func(c call) (any, error) {
		return c.parser.PublisherCMSEntries(c.body())
	},
	"article":    func(c call) (any, error) { return c.parser.Article(c.body(), c.text(1)) },
	"json_items": func(c call) (any, error) { return parsedRecord(c.parser.JSONItems(c.body(), c.text(1))) },
	"instruments": func(c call) (any, error) {
		return c.parser.Instruments(c.body(), c.record(1))
	},
	"instrument_changes": call.instrumentChanges,
	"binance_body":       func(c call) (any, error) { return c.parser.BinanceBody(c.args[0]), nil },
	"content_hash":       func(c call) (any, error) { return c.parser.ContentHash(c.record(0)), nil },
	"same_publication": func(c call) (any, error) {
		return c.parser.SamePublication(publication(c.t, c.record(0)), publication(c.t, c.record(1))), nil
	},
	"filing_matches": func(c call) (any, error) {
		return sourceparse.NewFilingMatcher(c.record(1)).Matches(c.record(0)), nil
	},
	"join_url":  func(c call) (any, error) { return pyurl.Join(c.text(0), c.text(1)) },
	"split_url": func(c call) (any, error) { return splitURL(c.text(0)) },
}

func parity(t *testing.T, path string) {
	t.Helper()
	parser := newParser(t)
	fns := map[string]func(golden.Case) (any, error){}
	for name, fn := range functions {
		fns[name] = func(c golden.Case) (any, error) {
			args, err := record.DecodeOrdered(c.Args)
			if name != "binance_body" {
				args, err = record.Decode(c.Args)
			}
			if err != nil {
				return nil, err
			}
			return fn(call{t, parser, args.([]any)})
		}
	}
	golden.Run(t, path, fns, golden.CompareOptions{})
}

func vectors(name string) string {
	return filepath.Join("testdata", "golden", name+".jsonl.gz")
}

func TestParity_values(t *testing.T) { parity(t, vectors("values")) }

func TestParity_feeds(t *testing.T) { parity(t, vectors("feeds")) }

func TestParity_article(t *testing.T) { parity(t, vectors("pages")) }

func TestParity_json_items(t *testing.T) { parity(t, vectors("json")) }

func TestParity_instruments(t *testing.T) { parity(t, vectors("instruments")) }

func TestParity_inputs_of_the_python_tests(t *testing.T) { parity(t, vectors("ported")) }
