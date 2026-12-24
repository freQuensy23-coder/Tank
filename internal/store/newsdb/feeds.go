package newsdb

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type PollResult struct {
	SourceID, Feed string
	Now            time.Time
	OK             bool
	Cursor         json.RawMessage
	ReportedErrors map[string]string
	LastError      *string
	NotBefore      *time.Time
}

const feedColumns = `source_id, feed, cursor, reported_errors, last_poll_at, not_before, fast_until, last_ok_at,
	last_error, recent_reads`

func FeedKey(entry record.Record) (string, error) {
	for _, name := range []string{"key", "url"} {
		if value := strings.TrimSpace(record.Str(entry, name)); value != "" {
			return value, nil
		}
	}
	return "", fault.Value("A feed in sources.yaml needs a url or a key")
}

func EnsureFeeds(ctx context.Context, q store.Querier, sourceID string, feeds []string) error {
	_, err := store.Affected(ctx, q, `INSERT INTO tank.feeds (source_id, feed, cursor)
		SELECT @source::text, f, '{}' FROM unnest(@feeds::text[]) AS t(f) ORDER BY f
		ON CONFLICT (source_id, feed) DO NOTHING`,
		pgx.NamedArgs{"source": sourceID, "feeds": list(feeds)})
	return err
}

func LockFeed(ctx context.Context, tx store.Tx, sourceID, feed string) (*rows.Feed, error) {
	if err := EnsureFeeds(ctx, tx, sourceID, []string{feed}); err != nil {
		return nil, err
	}
	row, found, err := store.One[rows.Feed](ctx, tx, `SELECT `+feedColumns+` FROM tank.feeds
		WHERE source_id = @source AND feed = @feed FOR NO KEY UPDATE`,
		pgx.NamedArgs{"source": sourceID, "feed": feed})
	if err != nil || !found {
		return nil, err
	}
	return &row, nil
}

func Feeds(ctx context.Context, q store.Querier) ([]rows.Feed, error) {
	return store.Collect[rows.Feed](ctx, q, `SELECT `+feedColumns+` FROM tank.feeds
		ORDER BY source_id COLLATE "C", feed COLLATE "C"`, nil)
}

func StartPoll(ctx context.Context, q store.Querier, sourceID, feed string, now time.Time) error {
	changed, err := store.Affected(ctx, q, `UPDATE tank.feeds SET last_poll_at = @now::timestamptz
		WHERE source_id = @source AND feed = @feed`,
		pgx.NamedArgs{"source": sourceID, "feed": feed, "now": now})
	return feedChanged(changed, err, sourceID)
}

func FinishPoll(ctx context.Context, tx store.Tx, r PollResult) error {
	var cursor, reported json.RawMessage
	if r.Cursor != nil {
		cursor = store.CleanJSON(r.Cursor)
	}
	if r.ReportedErrors != nil {
		raw, err := json.Marshal(r.ReportedErrors)
		if err != nil {
			return err
		}
		reported = store.CleanJSON(raw)
	}
	changed, err := store.Affected(ctx, tx, `UPDATE tank.feeds SET
			cursor = CASE WHEN @cursor::jsonb IS NULL THEN cursor ELSE @cursor::jsonb END,
			reported_errors = CASE WHEN @reported::jsonb IS NULL THEN reported_errors ELSE @reported::jsonb END,
			last_poll_at = coalesce(last_poll_at, @now::timestamptz),
			last_ok_at = CASE WHEN @ok::boolean THEN @now::timestamptz ELSE last_ok_at END,
			last_error = @error::text,
			not_before = @not_before::timestamptz,
			recent_reads = `+appendedRead+`
		WHERE source_id = @source AND feed = @feed`,
		pgx.NamedArgs{
			"source": r.SourceID, "feed": r.Feed, "now": r.Now, "ok": r.OK, "cursor": cursor,
			"reported": reported, "error": cleaned(r.LastError), "not_before": r.NotBefore,
		})
	return feedChanged(changed, err, r.SourceID)
}

const appendedRead = `(recent_reads || @ok::boolean)[greatest(cardinality(recent_reads) - 48, 1):]`

func AddRead(ctx context.Context, q store.Querier, sourceID, feed string, ok bool) error {
	_, err := store.Affected(ctx, q, `UPDATE tank.feeds SET recent_reads = `+appendedRead+`
		WHERE source_id = @source AND feed = @feed`,
		pgx.NamedArgs{"source": sourceID, "feed": feed, "ok": ok})
	return err
}

func RaiseFast(ctx context.Context, tx store.Tx, sourceIDs []string, until time.Time) error {
	_, err := store.Affected(ctx, tx, `WITH locked AS MATERIALIZED (
			SELECT source_id, feed FROM tank.feeds WHERE source_id = ANY(@sources::text[])
			ORDER BY source_id COLLATE "C", feed COLLATE "C" FOR NO KEY UPDATE)
		UPDATE tank.feeds f SET fast_until = greatest(f.fast_until, @until::timestamptz)
		FROM locked l WHERE f.source_id = l.source_id AND f.feed = l.feed`,
		pgx.NamedArgs{"sources": list(sourceIDs), "until": until})
	return err
}

func feedChanged(changed int64, err error, sourceID string) error {
	if err == nil && changed == 0 {
		return fault.Runtime("The feed of source %s has no row in tank.feeds", sourceID)
	}
	return err
}

func list(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func cleaned(text *string) *string {
	if text == nil {
		return nil
	}
	value := store.CleanText(*text)
	return &value
}
