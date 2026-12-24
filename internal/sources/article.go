package sources

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	emptyArticle   fault.Kind = "EMPTY_ARTICLE_BODY"
	missingArticle fault.Kind = "PUBLISHER_ARTICLE_NOT_FOUND"
	refusedArticle fault.Kind = "PUBLISHER_HTTP_FAILURE"

	binanceArticle = "https://www.binance.com/bapi/composite/v1/public/cms/article/detail/query?articleCode="
)

var publisherSlug = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

type articles struct{ *Service }

type articleRead struct {
	item   rows.Item
	source *source
	feed   *feed
}

func (a articles) Due(ctx context.Context, now time.Time, busy []string, n int) ([]rows.Item, error) {
	return newsdb.Due(ctx, a.Store, newsdb.StageFetch, now, busy, n)
}

func (articles) Key(item rows.Item) string { return item.ItemID }

func (a articles) Do(ctx context.Context, item rows.Item) workloop.Outcome {
	from, f := a.find(item.SourceID, item.Feed)
	if from == nil {
		from = &source{id: item.SourceID, name: item.SourceID, config: record.Record{"source_id": item.SourceID}}
	}
	read := articleRead{item: item, source: from, feed: f}
	row, err := a.article(ctx, &read)
	if err == nil {
		err = a.settle(ctx, read, row)
	}
	if err != nil {
		return workloop.Retry(classified(err))
	}
	return workloop.Done()
}

func classified(err error) error {
	var status *httpx.StatusError
	if !errors.As(err, &status) {
		return err
	}
	kind := refusedArticle
	if status.Status == http.StatusNotFound {
		kind = missingArticle
	}
	return fault.Wrap(kind, err, "Article HTTP%d", status.Status)
}

func (a articles) Later(ctx context.Context, item rows.Item, at time.Time) error {
	return newsdb.Later(ctx, a.Store, item.ItemID, at)
}

func (a articles) Fail(ctx context.Context, item rows.Item, class string, _ bool, pause time.Duration) error {
	_, f := a.find(item.SourceID, item.Feed)
	now := a.Clock.Now()
	var status rows.ItemStatus
	err := a.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		fast, err := a.escalated(ctx, tx, item.SourceID, f, now)
		if err != nil {
			return err
		}
		wait := pause
		if f != nil && !fast {
			wait = max(wait, f.interval)
		}
		if status, err = newsdb.Fail(ctx, tx, item.ItemID, class, newsdb.StageFetch, wait, now); err != nil || status == "" {
			return err
		}
		if status == rows.ItemNew && fast {
			if err := newsdb.Later(ctx, tx, item.ItemID, now.Add(max(pause, a.fast))); err != nil {
				return err
			}
		}
		if err := a.count(ctx, tx, item.SourceID, f, false); err != nil || status != rows.ItemFailed {
			return err
		}
		return a.OpsCards.Items(ctx, tx, item.ItemID)
	})
	if err == nil {
		a.Log.Warn("source article read", "source", item.SourceID, "item", item.ItemID, "ok", false, "class", class,
			"final", status == rows.ItemFailed)
	}
	return err
}

func (s *Service) escalated(ctx context.Context, q store.Querier, sourceID string, f *feed, now time.Time) (bool, error) {
	if f != nil {
		if open, err := s.fastNow(ctx, q, sourceID, f.key, now); open || err != nil {
			return open, err
		}
	}
	milestones, err := eventsdb.FastSources(ctx, q, now)
	return slices.Contains(milestones, sourceID), err
}

func (s *Service) count(ctx context.Context, tx store.Tx, sourceID string, f *feed, ok bool) error {
	if f == nil {
		return nil
	}
	return newsdb.AddRead(ctx, tx, sourceID, f.key, ok)
}

func (a articles) article(ctx context.Context, read *articleRead) (record.Record, error) {
	row := rowOf(read.item)
	if read.source.id == binanceSource {
		return row, a.binance(ctx, read, row)
	}
	page, err := a.page(ctx, read, row)
	if err != nil {
		return nil, err
	}
	if page.unchanged {
		return nil, fault.Value("Article returned 304 without a durable source item")
	}
	detail, err := a.SourceParser.Article(page.payload, read.source.id)
	if err != nil {
		return nil, err
	}
	if pytext.Strip(record.Str(detail, "text")) == "" {
		return nil, fault.Wrap(emptyArticle, nil, "Article parse failure (empty visible text)")
	}
	for name, value := range detail {
		dated := strings.HasPrefix(name, "published_") && !record.Truthy(detail["published_at"]) && record.Truthy(row["published_at"])
		if record.Truthy(value) && !dated {
			row[name] = value
		}
	}
	return row, nil
}

func rowOf(item rows.Item) record.Record {
	row := record.CloneRecord(item.Meta)
	if row == nil {
		row = record.Record{}
	}
	row["source_id"], row["external_id"] = item.SourceID, item.ExternalID
	row["published_prec_reason"] = row[items.MetaPublishedReason]
	row["title"], row["url"], row["published_at"] = "", "", nil
	if item.Title != nil {
		row["title"] = *item.Title
	}
	if item.URL != nil {
		row["url"] = *item.URL
	}
	if item.PublishedAt != nil {
		row["published_at"] = timeprec.ISO(*item.PublishedAt)
		if item.PublishedPrecision != nil && *item.PublishedPrecision != rows.PrecisionUnknown {
			row["published_at_precision"] = string(*item.PublishedPrecision)
		}
	}
	return row
}

func (a articles) binance(ctx context.Context, read *articleRead, row record.Record) error {
	page, err := a.fetch(ctx, request{
		method: http.MethodGet, url: binanceArticle + url.QueryEscape(read.item.ExternalID),
	}, read.source.id, nil)
	if err != nil {
		return err
	}
	if page.unchanged {
		return fault.Value("Binance article returned 304 without a durable source item")
	}
	body, err := record.DecodeRecord(page.payload)
	if err != nil {
		return err
	}
	detail, ok := body["data"].(record.Record)
	if !ok {
		return fault.Key("data")
	}
	if date := detail["publishDate"]; !record.Truthy(row["published_at"]) && record.Truthy(date) {
		for name, value := range a.SourceParser.TimestampFields(date, "published_at", false) {
			row[name] = value
		}
	}
	written, ok := detail["body"]
	if !ok {
		written = ""
	}
	text := a.SourceParser.BinanceBody(written)
	if pytext.Strip(text) == "" {
		return fault.Wrap(emptyArticle, nil, "Article parse failure (empty visible text)")
	}
	row["text"] = text
	return nil
}

func (a articles) page(ctx context.Context, read *articleRead, row record.Record) (*document, error) {
	r := request{method: http.MethodGet, url: record.Str(row, "url"), limits: read.source.limits()}
	page, err := a.fetch(ctx, r, read.source.id, nil)
	var status *httpx.StatusError
	if err == nil || !errors.As(err, &status) || status.Status != http.StatusNotFound {
		return page, err
	}
	binding := record.Map(row, items.MetaCMS)
	origin, fallback, ok := slugAddress(read, binding, r.url)
	if !ok {
		return nil, err
	}
	r.url = fallback
	if page, err = a.fetch(ctx, r, read.source.id, nil); err != nil {
		return nil, err
	}
	declared := []record.Record{}
	if !page.unchanged {
		if declared, err = a.SourceParser.PublisherCMSEntries(page.payload); err != nil {
			return nil, err
		}
	}
	if !slices.ContainsFunc(declared, func(one record.Record) bool { return record.Equal(one, binding) }) {
		return nil, fault.Value("Publisher CMS fallback identity/content mismatch")
	}
	if final, err := pyurl.Split(page.url); err != nil || final.Netloc != origin {
		return nil, fault.Value("Publisher CMS fallback left official host")
	}
	row["url"] = fallback
	return page, nil
}

func slugAddress(read *articleRead, binding record.Record, original string) (origin, fallback string, ok bool) {
	slug := record.Str(binding, "slug")
	if read.source.id != robinhoodSource || read.feed == nil || !publisherSlug.MatchString(slug) {
		return "", "", false
	}
	parts, err := pyurl.Split(read.feed.url)
	if err != nil {
		return "", "", false
	}
	origin = parts.Netloc
	parts.Path = strings.TrimRight(parts.Path, "/") + "/" + slug + "/"
	parts.Query, parts.Fragment = "", ""
	fallback = parts.String()
	return origin, fallback, fallback != original
}

func (a articles) settle(ctx context.Context, read articleRead, row record.Record) error {
	row, _ = clean(row).(record.Record)
	item := read.item
	item.Meta = record.CloneRecord(item.Meta)
	if item.Meta == nil {
		item.Meta = record.Record{}
	}
	item.Title, item.URL = record.StrPtr(row, "title"), record.StrPtr(row, "url")
	if err := setPublished(&item, row); err != nil {
		return err
	}
	if err := setText(&item, row); err != nil {
		return err
	}
	var done bool
	var original string
	err := a.settled(ctx, func(ctx context.Context) error {
		return a.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) (err error) {
			if err = items.LockContents(ctx, tx, []string{*item.ContentHash}); err != nil {
				return err
			}
			var repeated bool
			if original, repeated, err = items.FindOriginal(ctx, tx, item, a.SourceParser.SamePublication); err != nil {
				return err
			}
			if item.Relevance = nil; !repeated {
				item.Relevance = a.relevance(item)
			}
			if done, err = newsdb.SetText(ctx, tx, item, a.Clock.Now()); err != nil || !done {
				return err
			}
			if repeated {
				if _, err = newsdb.SetDuplicate(ctx, tx, item.ItemID, original); err != nil {
					return err
				}
			}
			if err = a.count(ctx, tx, item.SourceID, read.feed, true); err != nil || repeated {
				return err
			}
			return a.OpsCards.Items(ctx, tx, item.ItemID)
		})
	})
	if err != nil || !done {
		return err
	}
	a.Log.Info("source article read", "source", item.SourceID, "item", item.ItemID, "ok", true, "duplicate", original != "")
	if original != "" {
		a.Log.Warn("source entry merged as a duplicate", "source", item.SourceID, "entry", item.ExternalID, "item", original)
	}
	if a.Wake != nil {
		a.Wake()
	}
	return nil
}
