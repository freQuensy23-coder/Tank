package sources

import (
	"context"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	failedReadLimit = 0.01
	rateDigits      = 6
)

type health struct {
	SourceID, Feed                  string
	LastPollAt, LastOkAt, NotBefore *time.Time
	LastError                       *string
	RecentReads                     []bool
}

type feedReads struct {
	source, label string
	ok, failed    int
	lastError     *string
}

func (s *Service) saved(ctx context.Context) (map[*feed]health, error) {
	found, err := store.Collect[health](ctx, s.Store, `SELECT source_id, feed, last_poll_at, last_ok_at, not_before,
		last_error, recent_reads FROM tank.feeds`, nil)
	if err != nil {
		return nil, err
	}
	known := map[*feed]health{}
	for _, row := range found {
		if _, f := s.find(row.SourceID, &row.Feed); f != nil && f.key == row.Feed {
			known[f] = row
		}
	}
	return known, nil
}

func (h health) failed() int {
	failed := 0
	for _, ok := range h.RecentReads {
		if !ok {
			failed++
		}
	}
	return failed
}

func (s *Service) Health(ctx context.Context) ([]contracts.FeedHealth, error) {
	known, err := s.saved(ctx)
	if err != nil {
		return nil, err
	}
	var found []contracts.FeedHealth
	for _, f := range s.feeds() {
		row := known[f]
		one := contracts.FeedHealth{
			SourceID: f.source.id, Index: f.index, Failed: row.failed(), Reads: len(row.RecentReads), LastOkAt: row.LastOkAt,
		}
		if row.LastError != nil {
			one.LastError = *row.LastError
		}
		found = append(found, one)
	}
	return found, nil
}

func (s *Service) feeds() []*feed {
	var found []*feed
	for _, one := range s.sources {
		found = append(found, one.feeds...)
	}
	return found
}

func (s *Service) Check(ctx context.Context, probe, accounts bool) ([]record.Record, error) {
	var found []record.Record
	if probe {
		found = s.probe(ctx)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	} else {
		known, err := s.saved(ctx)
		if err != nil {
			return nil, err
		}
		for _, f := range s.feeds() {
			row := known[f]
			one := record.Record{
				"source_id": f.source.id, "feed_index": f.index, "url": f.url, "last_poll_at": moment(row.LastPollAt),
				"last_ok_at": moment(row.LastOkAt), "last_error": nil, "not_before": moment(row.NotBefore),
				"ok_reads": len(row.RecentReads) - row.failed(), "failed_reads": row.failed(),
			}
			if row.LastError != nil {
				one["last_error"] = *row.LastError
			}
			found = append(found, one)
		}
	}
	if !accounts {
		return found, nil
	}
	if s.XPosts == nil {
		return nil, fault.Config("Checking X accounts needs the X sensor")
	}
	checked, err := s.XPosts.Check(ctx, true)
	return append(found, checked...), err
}

func moment(at *time.Time) any {
	if at == nil {
		return nil
	}
	return timeprec.ISO(*at)
}

func (s *Service) Recapture(ctx context.Context, sourceID string, externalIDs []string, apply bool) (record.Record, error) {
	from, _ := s.find(sourceID, nil)
	if from == nil {
		return nil, fault.Value("Unknown source %s", sourceID)
	}
	wanted := make([]string, len(externalIDs))
	for i, id := range externalIDs {
		wanted[i] = items.ExternalID(id)
	}
	type listed struct{ ItemID, ExternalID string }
	found, err := store.Collect[listed](ctx, s.Store, `SELECT item_id, external_id FROM tank.items
		WHERE source_id = @source AND external_id = ANY(@ids::text[]) AND status = 'DUPLICATE'
		ORDER BY external_id COLLATE "C"`, pgx.NamedArgs{"source": sourceID, "ids": wanted})
	if err != nil {
		return nil, err
	}
	rows := []any{}
	for _, one := range found {
		released := false
		if apply {
			if released, err = s.setFree(ctx, one.ItemID); err != nil {
				return nil, err
			}
		}
		rows = append(rows, record.Record{"external_id": one.ExternalID, "released": released})
	}
	return record.Record{"source_id": sourceID, "apply": apply, "items": rows}, nil
}

func (s *Service) setFree(ctx context.Context, itemID string) (released bool, err error) {
	err = s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if released, err = newsdb.Recapture(ctx, tx, itemID, s.Clock.Now()); err != nil || !released {
			return err
		}
		item, err := newsdb.Get(ctx, tx, itemID)
		if err != nil || item == nil {
			return err
		}
		if score := s.relevance(*item); score != nil {
			if _, err := store.Affected(ctx, tx, `UPDATE tank.items SET relevance = @score::float8
				WHERE item_id = @id AND relevance IS NULL`, pgx.NamedArgs{"id": itemID, "score": *score}); err != nil {
				return err
			}
		}
		if s.OpsCards == nil {
			return nil
		}
		return s.OpsCards.Items(ctx, tx, itemID)
	})
	return released, err
}

func (s *Service) ReadReport(ctx context.Context) (record.Record, error) {
	known, err := s.saved(ctx)
	if err != nil {
		return nil, err
	}
	var reads []feedReads
	for _, f := range s.feeds() {
		row := known[f]
		reads = append(reads, feedReads{
			source: f.source.id, label: f.label(), ok: len(row.RecentReads) - row.failed(), failed: row.failed(),
			lastError: row.LastError,
		})
	}
	ids := make([]string, len(s.sources))
	for i, one := range s.sources {
		ids[i] = one.id
	}
	return rates(reads, ids, s.Clock.Now()), nil
}

func rates(reads []feedReads, sourceIDs []string, now time.Time) record.Record {
	type totals struct {
		ok, failed, feeds int
		degraded          []any
	}
	sums := map[string]*totals{}
	for _, id := range sourceIDs {
		sums[id] = &totals{}
	}
	for _, one := range reads {
		sum := sums[one.source]
		if sum == nil {
			sum = &totals{}
			sums[one.source] = sum
		}
		sum.feeds, sum.ok, sum.failed = sum.feeds+1, sum.ok+one.ok, sum.failed+one.failed
		if one.lastError != nil {
			sum.degraded = append(sum.degraded, record.Record{"feed": one.label, "error": *one.lastError})
		}
	}
	perSource, passed := record.Object{}, true
	for _, id := range sortedKeys(sums) {
		sum := sums[id]
		total := sum.ok + sum.failed
		row := record.Object{{Key: "ok", Value: sum.ok}, {Key: "failed", Value: sum.failed}, {Key: "feeds", Value: sum.feeds}}
		if len(sum.degraded) > 0 {
			row = row.Set("degraded_feeds", sum.degraded)
		}
		var rate any
		good := false
		if total > 0 {
			exact := float64(sum.failed) / float64(total)
			rate, good = rounded(exact), exact < failedReadLimit
		}
		passed = passed && good
		perSource = perSource.Set(id, row.Set("reads", total).Set("failed_rate", rate).Set("pass", good))
	}
	return record.Record{
		"window": record.Record{"from": nil, "to": timeprec.ISO(now)}, "limit": failedReadLimit,
		"sources": perSource, "all_pass": passed,
	}
}

func rounded(value float64) float64 {
	short, err := strconv.ParseFloat(strconv.FormatFloat(value, 'f', rateDigits, 64), 64)
	if err != nil {
		return math.NaN()
	}
	return short
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
