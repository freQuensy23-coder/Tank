package sourceparse

import (
	"cmp"
	"slices"
	"strings"

	"golang.org/x/text/encoding/unicode"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/feedparser"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/htmldoc"
)

type Deps struct{}

type Parser struct{}

var _ contracts.SourceParser = (*Parser)(nil)

func New(Deps) (*Parser, error) {
	return &Parser{}, nil
}

func (*Parser) Text(html []byte) string {
	decoded, err := unicode.UTF8.NewDecoder().Bytes(html)
	if err != nil {
		decoded = html
	}
	return parseText(string(decoded))
}

func parseText(html string) string {
	return htmldoc.Text(html)
}

const (
	malformedDocument = "MALFORMED_FEED_DOCUMENT"
	missingIdentity   = "ENTRY_WITHOUT_ID_OR_URL"
	invalidEntry      = "INVALID_PUBLISHER_ENTRY"

	shownIdentity = 300
)

var identityFields = []struct {
	label string
	names []string
}{
	{"id", []string{"id", "guid", "document_number", "proposal_id"}},
	{"title", []string{"title", "name", "headline"}},
	{"link", []string{"link", "url", "html_url"}},
	{"excerpt", []string{"summary", "abstract", "description", "body", "content"}},
}

func isInteger(v any) bool {
	return typeName(v) == "int"
}

func entryIdentity(entry any) (digest string, identity record.Record, err error) {
	identity = record.Record{}
	object, ok := asObject(entry)
	if !ok {
		digest, err = record.SHA256(entry)
		return digest, identity, err
	}
	fields := make(record.Record, len(object))
	for key, value := range object.Items() {
		if !strings.HasSuffix(key, "_parsed") {
			fields[key] = value
		}
	}
	for _, field := range identityFields {
		for _, name := range field.names {
			value := fields[name]
			if _, isText := value.(string); !isText && !isInteger(value) {
				continue
			}
			if text := record.PyStr(value); !blank(text) {
				identity[field.label] = pytext.Slice(pytext.CollapseSpace(text), 0, shownIdentity)
				break
			}
		}
	}
	digest, err = record.SHA256(fields)
	return digest, identity, err
}

func entryError(index int, reason, text string, entry any) (contracts.EntryError, error) {
	digest, identity, err := entryIdentity(entry)
	return contracts.EntryError{
		EntryIndex: &index, Reason: reason, Error: text, EntrySHA256: digest, Entry: identity,
	}, err
}

func (*Parser) Feeds(payload []byte, sourceID string, feed record.Record) (contracts.Parsed, error) {
	document, err := feedparser.Parse(payload)
	if err != nil {
		return contracts.Parsed{}, err
	}
	if document.Version == "" {
		return contracts.Parsed{}, fault.Value("Invalid feed: no RSS or Atom document")
	}
	if document.Problem != "" && len(document.Entries) == 0 {
		return contracts.Parsed{}, fault.Value("Invalid feed: %s", document.Problem)
	}
	parsed := contracts.Parsed{WireCount: len(document.Entries)}
	if document.Problem != "" {
		parsed.Errors = append(parsed.Errors,
			contracts.EntryError{Reason: malformedDocument, Error: document.Problem})
	}
	subtype := feedSubtype(feed)
	for index, entry := range document.Entries {
		link := entryText(entry, "link")
		key := link
		if sourceID != "S23" {
			if id := entryText(entry, "id"); id != "" {
				key = id
			}
		}
		if key == "" {
			broken, err := entryError(index, missingIdentity, "", entry)
			if err != nil {
				return contracts.Parsed{}, err
			}
			parsed.Errors = append(parsed.Errors, broken)
			continue
		}
		row := record.Record{
			"external_id": key,
			"title":       textOf(entry["title"]),
			"text":        parseText(entryBody(entry)),
			"url":         link,
			"categories":  entryTerms(entry),
			"subtype":     subtype,
		}
		if value, ok := entry["link"]; ok && value == nil {
			row["url"] = nil
		}
		merge(row, timestampFields(entry["published"], publishedField, false))
		if updated := entry["updated"]; record.Truthy(updated) {
			merge(row, timestampFields(updated, "source_updated_at", false))
		}
		parsed.Rows = append(parsed.Rows, row)
	}
	return parsed, nil
}

func feedSubtype(feed record.Record) any {
	if subtype := feed["subtype"]; record.Truthy(subtype) {
		return subtype
	}
	if strings.Contains(record.Str(feed, "url"), "/commits/") {
		return "commits"
	}
	return "releases"
}

func entryText(entry map[string]any, key string) string {
	text, _ := entry[key].(string)
	return text
}

func entryBody(entry map[string]any) string {
	contents, _ := entry["content"].([]any)
	parts := make([]string, len(contents))
	for i, content := range contents {
		if part, ok := content.(map[string]any); ok {
			parts[i] = entryText(part, "value")
		}
	}
	return cmp.Or(strings.Join(parts, "\n"), entryText(entry, "summary"))
}

func entryTerms(entry map[string]any) []any {
	tags, _ := entry["tags"].([]any)
	terms := make([]any, 0, len(tags))
	for _, tag := range tags {
		if fields, ok := tag.(map[string]any); ok {
			terms = append(terms, fields["term"])
		}
	}
	return terms
}

func (*Parser) BinanceBody(value any) string {
	return binanceBody(value)
}

func binanceBody(value any) string {
	if text, ok := value.(string); ok {
		decoded, err := record.DecodeOrdered([]byte(text))
		if err != nil {
			return textOf(text)
		}
		value = decoded
	}
	if list, ok := value.([]any); ok {
		return joinBodies(list)
	}
	object, ok := asObject(value)
	if !ok {
		return ""
	}
	text, _ := object.Get("text")
	own, _ := text.(string)
	children, ok := object.Get("child")
	if !ok {
		children, _ = object.Get("children")
	}
	return joinFilled(textOf(own), binanceBody(children))
}

func joinBodies(values []any) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = binanceBody(value)
	}
	return joinFilled(parts...)
}

func joinFilled(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " ")
}
