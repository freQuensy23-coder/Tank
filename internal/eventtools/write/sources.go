package write

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	webSource    = "WEB"
	socialSource = "S29"
	searchHit    = "SEARCH_RESULT"

	primaryClass   = "PRIMARY"
	secondaryClass = "SECONDARY"
	technicalClass = "TECHNICAL_EVIDENCE"
	socialClass    = "SOCIAL_LEAD"

	documentAt = `SELECT item_id FROM tank.items
WHERE (url = @url AND (source_id <> 'WEB' OR session_id = @session)
		OR session_id = @session AND source_id = 'WEB' AND meta->>'requested_url' = @url)
	AND coalesce(meta->>'evidence_kind', '') <> 'SEARCH_RESULT'
ORDER BY source_id = 'WEB' DESC, observed_at DESC, item_id COLLATE "C" LIMIT 1`
)

var handle = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)

type source struct {
	itemID, sourceID, class string
	address, cited, quote   string
	author                  string
	verified                bool
}

func evidenceClass(class string) string {
	switch class {
	case primaryClass:
		return "PRIMARY_FACT"
	case technicalClass:
		return "TECHNICAL"
	case socialClass:
		return "SOCIAL_LEAD"
	}
	return "SECONDARY_REPORT"
}

func (s *Set) documents(ctx context.Context, q store.Querier, g *reported) error {
	itemID := record.Str(g.args, "item_id")
	if itemID != "" {
		item, err := itemOf(ctx, q, itemID)
		if err != nil {
			return err
		}
		g.item, g.incoming = item, true
	}
	for i, given := range records(g.args, "sources") {
		found, item, err := s.document(ctx, q, *g, given, "$.sources["+record.PyStr(i)+"]")
		if err != nil {
			return err
		}
		if g.item.ItemID == "" && item != nil {
			g.item = *item
		}
		g.sources = append(g.sources, found)
	}
	switch {
	case len(g.sources) == 0:
		return fault.Value("EVENT requires at least one source with its quote")
	case g.item.ItemID == "":
		return fault.Value("This turn has no incoming source: name in sources the url of the page that establishes " +
			"the fact, as you read it with fetch_page")
	}
	return nil
}

func (s *Set) document(
	ctx context.Context, q store.Querier, g reported, given record.Record, path string,
) (found source, item *rows.Item, err error) {
	found = source{address: pytext.Strip(record.Str(given, "url")), quote: record.Str(given, "quote")}
	found.verified, _ = record.Bool(given, "verified")
	if pytext.Strip(found.quote) == "" {
		return found, nil, fault.Value("%s.quote: copy the words of the source that state the fact", path)
	}
	arrived := g.incoming && (found.address == "" || g.item.URL != nil && *g.item.URL == found.address)
	if found.address == "" && !g.incoming {
		return found, nil, fault.Value("%s.url: this turn has no incoming source; give the url of the page", path)
	}
	if arrived && says(g.item, found.quote) {
		found.of(s.registry, g.item)
		return found, &g.item, nil
	}
	address := found.address
	if address == "" && g.item.URL != nil {
		address = *g.item.URL
	}
	if address != "" {
		id, stored, err := store.One[string](ctx, q, documentAt, pgx.NamedArgs{
			"url": store.CleanText(address), "session": g.call.SessionID,
		})
		if err != nil {
			return found, nil, err
		}
		if stored && (!arrived || id != g.item.ItemID) {
			page, err := itemOf(ctx, q, id)
			if err != nil {
				return found, nil, err
			}
			if !arrived || page.SourceID == webSource || says(page, found.quote) {
				found.of(s.registry, page)
				return found, &page, nil
			}
		}
	}
	if arrived && (g.item.Body == nil || pytext.Strip(*g.item.Body) == "") {
		found.of(s.registry, g.item)
		return found, &g.item, nil
	}
	if arrived {
		return found, nil, fault.Value("%s.quote: the incoming source does not contain this text. Copy the quote word for "+
			"word from its title or text, or, for words from another page, give the url of that page as you read it with "+
			"fetch_page", path)
	}
	found.itemID, found.cited, found.class = g.item.ItemID, found.address, s.registry.classAt(found.address)
	return found, nil, nil
}

func (o *source) of(r registry, item rows.Item) {
	o.itemID, o.sourceID, o.author = item.ItemID, item.SourceID, authorOf(item)
	if item.URL != nil {
		o.address = *item.URL
	}
	o.class = r.classes[item.SourceID]
	if item.SourceID == webSource {
		o.class = r.classAt(o.address)
	}
	if o.class == "" {
		o.class = secondaryClass
	}
}

func authorOf(item rows.Item) string {
	name := strings.TrimPrefix(record.Str(item.Meta, "author"), "@")
	if item.SourceID != socialSource || !handle.MatchString(name) {
		return ""
	}
	return name
}

func says(item rows.Item, quote string) bool {
	texts := []string{}
	for _, text := range []*string{item.Title, item.Body} {
		if text != nil && pytext.Strip(*text) != "" {
			texts = append(texts, pytext.CollapseSpace(*text))
		}
	}
	texts = append(texts, strings.Join(texts, " "))
	for name, value := range item.Meta {
		if !items.Hidden(name) {
			texts = append(texts, written(value)...)
		}
	}
	wanted := pytext.CollapseSpace(quote)
	return slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, wanted) })
}

func written(value any) (texts []string) {
	switch x := value.(type) {
	case string:
		return []string{pytext.CollapseSpace(x)}
	case []any:
		for _, one := range x {
			texts = append(texts, written(one)...)
		}
	case record.Record:
		for _, one := range x {
			texts = append(texts, written(one)...)
		}
	}
	return texts
}

func itemOf(ctx context.Context, q store.Querier, itemID string) (rows.Item, error) {
	item, err := newsdb.Get(ctx, q, itemID)
	if err != nil {
		return rows.Item{}, err
	}
	if item == nil {
		return rows.Item{}, fault.Value("Missing ingest.source_items: %s", itemID)
	}
	return *item, nil
}
