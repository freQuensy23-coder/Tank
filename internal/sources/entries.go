package sources

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	invalidEntry = "INVALID_PUBLISHER_ENTRY"
	unknownDate  = "INCOMPLETE"
	shownText    = 300
)

type entry struct {
	row    record.Record
	digest string
	at     time.Time
	old    bool
}

func keptFields() []string {
	return []string{
		"quoted", "monitored_author", "subtype", "categories", "document_type", "pdf_url", "agencies", "announcement_type",
		"business_published_at", "business_published_at_precision", "business_published_at_reason", "source_updated_at",
		"source_updated_at_precision", "source_updated_at_reason", "state", "end", "end_precision", "end_reason",
		"scores", "scores_total", "tags", "evidence_kind",
	}
}

func clean(value any) any {
	switch v := value.(type) {
	case string:
		return store.CleanText(v)
	case record.Record:
		kept := make(record.Record, len(v))
		for name, field := range v {
			kept[store.CleanText(name)] = clean(field)
		}
		return kept
	case record.Object:
		return clean(v.Record())
	case []any:
		kept := make([]any, len(v))
		for i, one := range v {
			kept[i] = clean(one)
		}
		return kept
	case []string:
		kept := make([]any, len(v))
		for i, one := range v {
			kept[i] = store.CleanText(one)
		}
		return kept
	}
	return value
}

func identityOf(row record.Record) (string, error) {
	identity := row["external_id"]
	if _, isFlag := identity.(bool); identity != nil && !isFlag {
		_, isText := identity.(string)
		_, isWhole := record.Int(row, "external_id")
		if text := record.PyStr(identity); (isText || isWhole) && pytext.Strip(text) != "" {
			return text, nil
		}
	}
	return "", fault.Value("Source entry has no valid external identity")
}

func (s *Service) item(f *feed, e entry) (rows.Item, error) {
	row, _ := clean(e.row).(record.Record)
	external, err := identityOf(row)
	if err != nil {
		return rows.Item{}, err
	}
	for _, name := range []string{"title", "text"} {
		if _, isText := row[name].(string); row[name] != nil && !isText {
			return rows.Item{}, fault.Type("The %s of a source entry is not text", name)
		}
	}
	sourceID := f.source.id
	row["source_id"] = sourceID
	if record.Str(row, "feed") == "" {
		row["feed"] = f.url
	}
	item := rows.Item{
		SourceID: sourceID, ExternalID: items.ExternalID(external), Feed: record.StrPtr(row, "feed"),
		URL: record.StrPtr(row, "url"), Title: record.StrPtr(row, "title"), ObservedAt: e.at,
	}
	item.ItemID = items.ID(sourceID, item.ExternalID)
	if err := s.describe(&item, row, f.source); err != nil {
		return rows.Item{}, err
	}
	if err := setPublished(&item, row); err != nil {
		return rows.Item{}, err
	}
	role := record.Str(item.Meta, "author_role")
	subtype := record.Str(item.Meta, "subtype")
	item.Priority = s.SourcePolicy.Priority(sourceID, subtype, role, nil)
	if f.page {
		if text := record.Str(row, "text"); text != "" && e.old {
			item.Body = &text
		}
		return item, nil
	}
	return item, setText(&item, row)
}

func (s *Service) describe(item *rows.Item, row record.Record, from *source) error {
	meta := record.Record{}
	for _, name := range keptFields() {
		if row[name] != nil {
			meta[name] = row[name]
		}
	}
	author := record.Str(row, "author")
	meta["author"] = author
	if author == "" {
		meta["author"] = from.name
	}
	add := func(name string, value any) {
		if value != nil {
			meta[name] = value
		}
	}
	add("author_role", s.accounts[monitored(row)]["role"])
	add("original_author_role", s.accounts[handle(author)]["role"])
	meta["monitored_accounts"] = []any{}
	if from.id == socialSource {
		meta["monitored_accounts"] = []any{writer(row)}
	}
	publisher, err := s.SourcePolicy.AuthorOrganization(from.config, row)
	if err != nil {
		return err
	}
	if publisher != "" {
		meta["author_organization"] = publisher
	}
	if media := record.List(row, "media"); len(media) > 0 {
		meta[items.MetaMedia] = media
	}
	add(items.MetaCMS, row["publisher_cms_identity"])
	if repository := repositoryOf(from.id, record.Str(row, "feed")); repository != "" {
		meta[items.MetaRepository] = repository
	}
	if assets := assetsOf(from.id, record.Str(row, "text")); len(assets) > 0 {
		meta[items.MetaAssets] = assets
	}
	if _, err := json.Marshal(meta); err != nil {
		return fault.Value("Source entry cannot be stored as JSON")
	}
	item.Meta = meta
	return nil
}

func setPublished(item *rows.Item, row record.Record) error {
	delete(item.Meta, items.MetaPublishedReason)
	item.PublishedAt, item.PublishedPrecision = nil, nil
	name := record.Str(row, "published_at_precision")
	if value := row["published_at"]; record.Truthy(value) {
		at, err := timeprec.ParseTime(value)
		if err != nil {
			return err
		}
		precision := precisionOf(name)
		item.PublishedAt, item.PublishedPrecision = &at, &precision
		if precision == rows.PrecisionExact || name == "DAY" || name == "BUCKET(1d)" {
			return nil
		}
	}
	reason := record.Str(row, "published_prec_reason")
	if reason == "" {
		reason = unknownDate
	}
	item.Meta[items.MetaPublishedReason] = reason
	return nil
}

func precisionOf(name string) rows.Precision {
	switch name {
	case "EXACT", "SECOND":
		return rows.PrecisionExact
	case "DAY":
		return rows.PrecisionDay
	case "HOUR":
		return rows.PrecisionHour
	}
	if width, err := timeprec.BucketDuration(name); err == nil && width > 0 {
		if width <= time.Hour {
			return rows.PrecisionHour
		}
		return rows.PrecisionDay
	}
	return rows.PrecisionUnknown
}

func setText(item *rows.Item, row record.Record) error {
	hash, err := items.ContentHash(row)
	if err != nil {
		return err
	}
	text := record.Str(row, "text")
	whole := record.Str(row, "title") + " " + text + " " + record.Str(row, "quoted")
	if pytext.CollapseSpace(whole) == "" && item.SourceID != socialSource {
		return fault.Value("Source entry has no normalized content")
	}
	item.Body, item.ContentHash = &text, &hash
	return nil
}

func refusedEntry(e entry, index int, cause error) contracts.EntryError {
	shown := record.Record{}
	for label, name := range map[string]string{"id": "external_id", "title": "title", "link": "url", "excerpt": "text"} {
		if value, isText := e.row[name].(string); isText && pytext.Strip(value) != "" {
			shown[label] = pytext.Slice(pytext.CollapseSpace(value), 0, shownText)
		}
	}
	digest, err := record.SHA256(clean(e.row))
	if err != nil {
		digest = e.digest
	}
	return contracts.EntryError{
		EntryIndex: &index, Reason: invalidEntry, Error: cause.Error(), EntrySHA256: digest, Digest: e.digest, Entry: shown,
	}
}

func repositoryOf(sourceID, feed string) string {
	if sourceID != repositorySource {
		return ""
	}
	parts, err := address(record.Record{"url": feed})
	if err != nil {
		return ""
	}
	path := strings.Split(strings.Trim(parts.Path, "/"), "/")
	const shortest = 3
	if parts.Scheme != "https" || parts.Netloc != "github.com" || len(path) < shortest || path[0] == "" || path[1] == "" {
		return ""
	}
	return pytext.CaseFold(path[0] + "/" + path[1])
}

func assetsOf(sourceID, text string) []string {
	if sourceID != instrumentSource {
		return nil
	}
	body, err := record.DecodeRecord([]byte(text))
	if err != nil {
		return nil
	}
	changes := []any{body}
	if grouped, ok := body["changes"].([]any); ok {
		changes = grouped
	}
	var assets []string
	for _, value := range changes {
		change, _ := value.(record.Record)
		for _, name := range []string{"before", "after"} {
			side, _ := change[name].(record.Record)
			if !record.Truthy(side["venue"]) {
				continue
			}
			venue := pytext.CaseFold(record.PyStr(side["venue"])) + "|"
			switch {
			case record.Truthy(side["base"]):
				assets = append(assets, venue+pytext.CaseFold(record.PyStr(side["base"])))
			case record.Truthy(side["symbol"]):
				assets = append(assets, venue+"symbol:"+pytext.CaseFold(record.PyStr(side["symbol"])))
			}
		}
	}
	slices.Sort(assets)
	return slices.Compact(assets)
}
