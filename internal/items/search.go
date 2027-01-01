package items

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Query struct {
	Text      string
	SourceIDs []string
	Since     *time.Time
	Limit     int
}

type SamePublication func(a, b rows.Item) bool

const (
	defaultHits = 20
	clipMark    = " …"

	columns = `item_id, source_id, external_id, feed, url, title, body, content_hash, meta, published_at,
	published_precision, observed_at, status, outcome, duplicate_of, priority, attempts, next_attempt_at, relevance,
	route, scoring_calls, scoring_tokens_in, scoring_tokens_out, scored_at, session_id, event_id`
)

var termEscaper = strings.NewReplacer(`\`, `\\`, `'`, `''`)

func SearchQuery(text string) (tsquery string, ok bool) {
	words := pytext.Fields(store.CleanText(text))
	if len(words) == 0 {
		return "", true
	}
	var terms []string
	for _, word := range words {
		if !strings.ContainsFunc(word, searchable) {
			continue
		}
		term := "'" + termEscaper.Replace(strings.Map(unicode.ToLower, word)) + "':*"
		if !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	return strings.Join(terms, " & "), len(terms) > 0
}

func searchable(r rune) bool { return r != '_' && pytext.IsWord(r) }

func Search(ctx context.Context, q store.Querier, s Query) ([]rows.Item, error) {
	terms, ok := SearchQuery(s.Text)
	if !ok {
		return nil, nil
	}
	limit := s.Limit
	if limit <= 0 {
		limit = defaultHits
	}
	args := pgx.NamedArgs{"limit": limit}
	where := []string{"status NOT IN ('DUPLICATE', 'EVIDENCE')", "(content_hash IS NOT NULL OR status = 'BASELINE')"}
	if terms != "" {
		where = append(where, "search @@ to_tsquery('simple', @terms)")
		args["terms"] = terms
	}
	if s.Since != nil {
		where = append(where, "observed_at >= @since::timestamptz")
		args["since"] = *s.Since
	}
	if len(s.SourceIDs) > 0 {
		where = append(where, "source_id = ANY(@sources::text[])")
		args["sources"] = s.SourceIDs
	}
	return store.Collect[rows.Item](ctx, q, `SELECT `+columns+` FROM tank.items WHERE `+strings.Join(where, " AND ")+`
		ORDER BY observed_at DESC, item_id COLLATE "C" LIMIT @limit::bigint`, args)
}

func ClipHits(views []record.Record, limit int) []record.Record {
	if len(views) == 0 || encodedSize(views) <= limit {
		return views
	}
	share := limit / len(views)
	out := make([]record.Record, len(views))
	for i, view := range views {
		out[i] = clipView(view, share)
	}
	return out
}

func clipView(view record.Record, share int) record.Record {
	size := encodedSize(view)
	if size <= share {
		return view
	}
	out := record.Record{}
	for name, value := range view {
		out[name] = value
	}
	for _, name := range []string{"text", "quoted", "title"} {
		text, ok := out[name].(string)
		if !ok || size <= share {
			continue
		}
		whole := encodedSize(text)
		short := clipText(text, whole-(size-share))
		if cut := encodedSize(short); cut < whole {
			out[name] = short
			size -= whole - cut
		}
	}
	return out
}

func clipText(text string, room int) string {
	size, end := encodedSize(clipMark), 0
	for at, r := range text {
		size += encodedSize(string(r)) - 2
		if size > room {
			break
		}
		end = at + len(string(r))
	}
	return text[:end] + clipMark
}

func encodedSize(value any) int {
	raw, err := record.Dumps(value, record.CanonicalStyle)
	if err != nil {
		return 0
	}
	return len(raw)
}
