package sources

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/entryerrors"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/xsensor"
)

const (
	boundaryLost = "KNOWN_BOUNDARY_NOT_IN_AVAILABLE_HISTORY"
	socialGap    = "X_HISTORY_GAP"
)

type feedState struct {
	Cursor         json.RawMessage
	ReportedErrors map[string]string
	LastOkAt       *time.Time
}

type poll struct {
	*Service
	feed   *feed
	state  feedState
	cursor cursor
	stored stored
}

type reading struct {
	entries   []entry
	errors    []contracts.EntryError
	failures  []contracts.EntryError
	cursor    cursor
	unchanged bool
	failed    bool
	gap       bool
	gaps      []string
}

func (p *poll) first() bool { return p.state.LastOkAt == nil }

func (p *poll) started(ctx context.Context) error {
	return newsdb.StartPoll(ctx, p.Store, p.feed.source.id, p.feed.key, p.Clock.Now())
}

func (p *poll) head(ctx context.Context) (*document, error) {
	r := p.feed.request
	headers := map[string]string{}
	for name, value := range r.headers {
		headers[name] = value
	}
	if etag := p.cursor.etag(); etag != "" {
		headers["If-None-Match"] = etag
	}
	if modified := p.cursor.modified(); modified != "" {
		headers["If-Modified-Since"] = modified
	}
	r.headers = headers
	return p.fetch(ctx, r, p.feed.source.id, p.started)
}

func (p *poll) read(ctx context.Context) (reading, error) {
	if p.feed.source.id == socialSource {
		return p.posts(ctx)
	}
	found, err := p.head(ctx)
	if err != nil {
		return reading{}, err
	}
	if found.unchanged {
		return reading{cursor: p.cursor, unchanged: true}, nil
	}
	next := p.cursor.validated(found)
	switch kind := p.feed.kind; {
	case p.feed.source.id == instrumentSource:
		return p.instruments(ctx, found)
	case kind == "rss" || kind == "atom" || kind == "feed":
		parsed, err := p.SourceParser.Feeds(found.payload, p.feed.source.id, p.feed.config)
		return reading{entries: entriesOf(parsed.Rows, found), errors: digested(parsed.Errors, found.sha), cursor: next}, err
	case pageKind(kind):
		links, err := p.SourceParser.ArticleLinks(found.payload, p.feed.config)
		return reading{entries: entriesOf(links, found), cursor: next}, err
	}
	return p.history(ctx, found, next)
}

func entriesOf(found []record.Record, from *document) []entry {
	entries := make([]entry, len(found))
	for i, row := range found {
		entries[i] = entry{row: row, digest: from.sha, at: from.at}
	}
	return entries
}

func digested(errs []contracts.EntryError, digest string) []contracts.EntryError {
	errs = slices.Clone(errs)
	for i := range errs {
		errs[i].Digest = digest
	}
	return errs
}

func (p *poll) posts(ctx context.Context) (reading, error) {
	if err := p.started(ctx); err != nil {
		return reading{}, err
	}
	scan, err := p.XPosts.Posts(ctx, p.feed.url, p.handles, p.cursor.accounts())
	if err != nil {
		return reading{}, err
	}
	at := p.Clock.Now()
	result := reading{cursor: p.cursor, failed: scan.Failed, gaps: scan.Gaps}
	for _, report := range scan.Reports {
		result.errors = append(result.errors, entryerrors.FromReport(report))
	}
	for _, failure := range scan.Failures {
		result.failures = append(result.failures, entryerrors.FromReport(failure))
	}
	if len(scan.Gaps) > 0 {
		p.Log.Warn("X history has a gap", "feed", p.feed.label(), "accounts", strings.Join(scan.Gaps, " "))
	}
	if scan.Failed {
		return result, nil
	}
	accounts := record.Record{}
	for name, id := range scan.Cursors {
		accounts[name] = id
	}
	result.cursor = p.cursor.with("accounts", accounts)
	for _, row := range scan.Rows {
		row = record.CloneRecord(row)
		delete(row, xsensor.PayloadKey)
		result.entries = append(result.entries, entry{row: row, at: at})
	}
	return result, nil
}

func reportsOf(err error) []contracts.EntryError {
	var run *xsensor.RunFailedError
	if errors.As(err, &run) {
		return []contracts.EntryError{entryerrors.FromReport(run.Failure)}
	}
	return nil
}

func (p *poll) instruments(ctx context.Context, found *document) (reading, error) {
	config := p.feed.config
	snapshot, err := p.SourceParser.Instruments(found.payload, config)
	if err != nil {
		return reading{}, err
	}
	pages := []*document{found}
	foundOn := map[string]int{}
	for symbol := range snapshot {
		foundOn[symbol] = 0
	}
	next := ""
	if strings.EqualFold(record.Str(config, "venue"), "bybit") {
		if next, err = nextPage(found.payload); err != nil {
			return reading{}, err
		}
	}
	var seen []string
	for next != "" {
		if slices.Contains(seen, next) {
			return reading{}, fault.Value("Repeated Bybit instrument cursor")
		}
		seen = append(seen, next)
		r := p.feed.request
		if r.url, err = withQuery(p.feed.url, "cursor", next); err != nil {
			return reading{}, err
		}
		page, err := p.fetch(ctx, r, p.feed.source.id, nil)
		if err != nil {
			return reading{}, err
		}
		if page.unchanged {
			return reading{}, fault.Value("Unexpected conditional paginated response")
		}
		more, err := p.SourceParser.Instruments(page.payload, config)
		if err != nil {
			return reading{}, err
		}
		for symbol, value := range more {
			snapshot[symbol], foundOn[symbol] = value, len(pages)
		}
		pages = append(pages, page)
		if next, err = nextPage(page.payload); err != nil {
			return reading{}, err
		}
	}
	return p.changes(snapshot, pages, foundOn)
}

func (p *poll) changes(snapshot record.Record, pages []*document, foundOn map[string]int) (reading, error) {
	var previous record.Record
	if p.cursor.fields["instruments"] != nil {
		previous = p.cursor.instruments()
	}
	sent := make([]contracts.InstrumentPage, len(pages))
	for i, page := range pages {
		sent[i] = contracts.InstrumentPage{URL: page.url, Payload: page.payload}
	}
	completed := p.Clock.Now()
	rows, digest, err := p.SourceParser.InstrumentChanges(snapshot, previous, p.feed.config, sent, foundOn, timeprec.ISO(completed))
	if err != nil {
		return reading{}, err
	}
	result := reading{cursor: p.cursor}
	if previous == nil || p.cursor.text("sha256") != digest {
		result.cursor = p.cursor.with("sha256", digest).with("instruments", snapshot)
	}
	for _, row := range rows {
		one := entry{row: record.CloneRecord(row), digest: pages[len(pages)-1].sha, at: completed}
		if page, ok := row[sourceparse.PageKey].(int); ok {
			one.digest, one.at = pages[page].sha, pages[page].at
		}
		delete(one.row, sourceparse.PageKey)
		result.entries = append(result.entries, one)
	}
	return result, nil
}

func nextPage(payload []byte) (string, error) {
	body, err := record.DecodeRecord(payload)
	if err != nil {
		return "", err
	}
	if next := record.Path(body, "result", "nextPageCursor"); record.Truthy(next) {
		return record.PyStr(next), nil
	}
	return "", nil
}
