package sources

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	proposalLost  = "PENDING_PROPOSAL_UNAVAILABLE"
	pendingWindow = 1000
	pageSize      = 20
	outdated      = 48 * time.Hour
)

var (
	firstWindow   = regexp.MustCompile(`\bfirst\s*:\s*(\d+)`)
	skipWindow    = regexp.MustCompile(`\bskip\s*:\s*\d+\s*,?`)
	proposalsCall = regexp.MustCompile(`proposals\s*\(`)
)

type walk struct {
	*poll
	boundary string
	result   reading
	rows     []record.Record
	page     int
	offset   int
	seen     []string
}

func (p *poll) history(ctx context.Context, head *document, next cursor) (reading, error) {
	w := &walk{poll: p, boundary: p.cursor.boundary(), result: reading{cursor: next}}
	id := p.feed.source.id
	if !walks(id) {
		parsed, err := p.SourceParser.JSONItems(head.payload, id)
		w.result.entries, w.result.errors = entriesOf(parsed.Rows, head), digested(parsed.Errors, head.sha)
		return w.result, err
	}
	found, exhausted, err := w.run(ctx, head)
	if err != nil {
		return reading{}, err
	}
	w.result.gap = w.boundary != "" && !found && exhausted
	if len(w.rows) > 0 {
		w.result.cursor = w.result.cursor.with("boundary", w.identity(w.rows[0]))
	}
	if id == proposalSource {
		if err := w.pending(ctx); err != nil {
			return reading{}, err
		}
	}
	return w.result, nil
}

func walks(sourceID string) bool {
	return sourceID == registerSource || sourceID == binanceSource || sourceID == proposalSource
}

func (w *walk) identity(row record.Record) string {
	name := "external_id"
	if w.feed.source.id == proposalSource {
		name = "proposal_id"
	}
	if row[name] == nil {
		return ""
	}
	return record.PyStr(row[name])
}

func (w *walk) run(ctx context.Context, page *document) (found, exhausted bool, err error) {
	id := w.feed.source.id
	pairs, err := queryOf(w.feed.url)
	if err != nil {
		return false, false, err
	}
	if w.page, err = number(pairs, "pageNo", 1); err != nil {
		return false, false, err
	}
	for index := 0; ; index++ {
		parsed, err := w.SourceParser.JSONItems(page.payload, id)
		if err != nil {
			return false, false, err
		}
		w.result.errors = append(w.result.errors, digested(parsed.Errors, page.sha)...)
		kept := parsed.Rows
		at := slices.IndexFunc(kept, func(row record.Record) bool { return w.boundary != "" && w.identity(row) == w.boundary })
		if found = at >= 0; found {
			kept = kept[:at+1]
		}
		if err := w.keep(ctx, kept, page, index); err != nil {
			return false, false, err
		}
		if w.boundary == "" || found {
			return found, false, nil
		}
		signature := w.signature(parsed.Rows)
		if slices.Contains(w.seen, signature) {
			return false, false, fault.Value("%s pagination repeated a page before discovery checkpoint", id)
		}
		w.seen = append(w.seen, signature)
		r, more, err := w.next(page.payload, parsed)
		if err != nil || !more {
			return false, !more, err
		}
		if page, err = w.fetch(ctx, r, id, nil); err != nil {
			return false, false, err
		}
		if page.unchanged {
			return false, false, fault.Value("%s history returned 304 without retained page replay", id)
		}
	}
}

func (w *walk) signature(found []record.Record) string {
	ids := make([]string, len(found))
	for i, row := range found {
		ids[i] = w.identity(row)
	}
	return strings.Join(ids, "\x00")
}

func (w *walk) keep(ctx context.Context, found []record.Record, page *document, index int) error {
	w.rows = append(w.rows, found...)
	entries := entriesOf(found, page)
	for i := range entries {
		entries[i].old = index > 0 && w.outdated(entries[i].row)
	}
	ready, refused := w.prepare(w.feed, entries, w.first())
	w.result.errors = append(w.result.errors, refused...)
	done, err := w.insertPage(ctx, w.feed, ready)
	w.stored.add(done)
	return err
}

func (w *walk) outdated(row record.Record) bool {
	if w.feed.source.id == proposalSource || w.state.LastOkAt == nil || !record.Truthy(row["published_at"]) {
		return false
	}
	at, err := timeprec.ParseTime(row["published_at"])
	return err == nil && at.Before(w.state.LastOkAt.Add(-outdated))
}

func (w *walk) next(payload []byte, parsed contracts.Parsed) (r request, more bool, err error) {
	body, err := record.DecodeRecord(payload)
	if err != nil {
		return request{}, false, err
	}
	switch w.feed.source.id {
	case registerSource:
		return w.nextDocuments(body)
	case binanceSource:
		return w.nextArticles(body, parsed.WireCount)
	}
	return w.nextProposals(parsed.WireCount)
}

func (w *walk) nextDocuments(body record.Record) (request, bool, error) {
	r := w.feed.request
	next := body["next_page_url"]
	if !record.Truthy(next) {
		return r, false, nil
	}
	r.url = record.PyStr(next)
	if hostOf(r.url) != hostOf(w.feed.url) {
		return r, false, fault.Value("Federal Register next_page_url changed publisher")
	}
	return r, true, nil
}

func (w *walk) nextArticles(body record.Record, wire int) (request, bool, error) {
	r := w.feed.request
	pairs, err := queryOf(w.feed.url)
	if err != nil {
		return r, false, err
	}
	size, err := number(pairs, "pageSize", pageSize)
	if err != nil {
		return r, false, err
	}
	data := record.Map(body, "data")
	total := data["total"]
	if catalogs := record.List(data, "catalogs"); total == nil && len(catalogs) == 1 {
		catalog, _ := catalogs[0].(record.Record)
		total = catalog["total"]
	}
	if wire == 0 || wire < size {
		return r, false, nil
	}
	if total != nil {
		all, err := whole(total)
		if err != nil || w.page*size >= all {
			return r, false, err
		}
	}
	w.page++
	r.url, err = withQuery(w.feed.url, "pageNo", decimal(w.page))
	return r, err == nil, err
}

func (w *walk) nextProposals(wire int) (request, bool, error) {
	r := w.feed.request
	written, _ := r.body.Get("query")
	query, _ := written.(string)
	window := firstWindow.FindStringSubmatch(query)
	if window == nil {
		return r, false, fault.Value("Snapshot configured query needs explicit first window")
	}
	size, err := whole(window[1])
	if err != nil || wire < size {
		return r, false, err
	}
	w.offset += wire
	r.body = slices.Clone(r.body).Set("query", skipped(query, w.offset))
	return r, true, nil
}

func skipped(query string, offset int) string {
	query = skipWindow.ReplaceAllString(query, "")
	at := proposalsCall.FindStringIndex(query)
	if at == nil {
		return query
	}
	return query[:at[0]] + "proposals(skip: " + decimal(offset) + ", " + query[at[1]:]
}

func pendingQuery(ids []string) (string, error) {
	listed := make([]any, len(ids))
	for i, id := range ids {
		listed[i] = id
	}
	written, err := record.Dumps(listed, record.Style{ASCII: true})
	return "query { proposals(first: 1000, where: {id_in: " + string(written) +
		"}) { id title body state start end created scores scores_total space { id } } }", err
}

func (w *walk) pending(ctx context.Context) error {
	open := w.cursor.proposals()
	known := map[string]bool{}
	for _, row := range w.rows {
		known[record.PyStr(row["external_id"])] = true
	}
	digests := map[string]string{}
	for ids := range slices.Chunk(open, pendingWindow) {
		query, err := pendingQuery(ids)
		if err != nil {
			return err
		}
		r := w.feed.request
		r.body = record.Object{{Key: "query", Value: query}}
		page, err := w.fetch(ctx, r, w.feed.source.id, nil)
		if err != nil {
			return err
		}
		for _, id := range ids {
			digests[id] = page.sha
		}
		if page.unchanged || len(page.payload) == 0 {
			continue
		}
		parsed, err := w.SourceParser.JSONItems(page.payload, w.feed.source.id)
		if err != nil {
			return err
		}
		w.result.errors = append(w.result.errors, digested(parsed.Errors, page.sha)...)
		for i, row := range parsed.Rows {
			if known[record.PyStr(row["external_id"])] {
				w.rows = append(w.rows, record.Record{"proposal_id": row["proposal_id"], "state": row["state"]})
				continue
			}
			w.rows = append(w.rows, row)
			w.result.entries = append(w.result.entries, entriesOf(parsed.Rows[i:i+1], page)...)
		}
	}
	w.remember(open, digests)
	return nil
}

func (w *walk) remember(open []string, digests map[string]string) {
	returned, next := map[string]bool{}, map[string]bool{}
	for _, row := range w.rows {
		id := w.identity(row)
		returned[id] = true
		if record.Str(row, "state") != "closed" {
			next[id] = true
		}
	}
	for _, id := range slices.Compact(slices.Sorted(slices.Values(open))) {
		if !returned[id] {
			next[id] = true
			w.result.errors = append(w.result.errors, contracts.EntryError{
				Reason: proposalLost, ProposalID: id, Digest: digests[id],
			})
		}
	}
	listed := []any{}
	for _, id := range slices.Sorted(maps.Keys(next)) {
		listed = append(listed, id)
	}
	w.result.cursor = w.result.cursor.with("pending_proposals", listed)
}
