package pipeline

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision1"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	textLimit  = 12000
	unresolved = "UNRESOLVED:"
)

type Views struct {
	registry registry
	sources  map[string]record.Record
}

func NewViews(gen *config.Generation) (*Views, error) {
	configured, err := gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	sources, err := gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	v := &Views{registry: newRegistry(configured), sources: map[string]record.Record{}}
	for _, source := range records(sources, "sources") {
		v.sources[record.Str(source, "source_id")] = source
	}
	return v, nil
}

func (v *Views) FilterQuestion() contracts.Question { return decision1.FilterQuestion() }

func (v *Views) RouteQuestion() contracts.Question { return decision1.RouteQuestion() }

func (v *Views) FilterState(item record.Record) any {
	return record.Object{{Key: "item", Value: itemView(item)}}
}

func (v *Views) RouteState(item, event record.Record) any {
	return record.Object{{Key: "item", Value: itemView(item)}, {Key: "event", Value: v.registry.eventView(event)}}
}

func (v *Views) Candidates(item record.Record, events []record.Record) []string {
	var ids []string
	for _, event := range v.related(item, events) {
		ids = append(ids, record.Str(event, "event_id"))
	}
	return ids
}

func (v *Views) related(item record.Record, events []record.Record) []record.Record {
	wanted := v.registry.identities(item)
	var found []record.Record
	for _, event := range events {
		if slices.ContainsFunc(eventIdentities(event), func(id string) bool { return wanted[id] }) {
			found = append(found, event)
		}
	}
	slices.SortFunc(found, func(a, b record.Record) int {
		return strings.Compare(record.Str(a, "event_id"), record.Str(b, "event_id"))
	})
	return found
}

func (v *Views) Item(item rows.Item) record.Record {
	view := items.WithSource(items.View(item), v.sources[item.SourceID])
	if item.Feed != nil {
		view["feed"] = *item.Feed
	}
	if repository := record.Str(item.Meta, items.MetaRepository); repository != "" {
		view[items.MetaRepository] = repository
	}
	return view
}

func Event(event rows.Event) record.Record {
	entities, tokens := []any{}, []any{}
	for _, entity := range event.Entities {
		entities = append(entities, record.Record{"entity_id": entity.EntityID})
	}
	for _, token := range eventdom.Mentioned(event) {
		tokens = append(tokens, token)
	}
	return record.Record{
		"event_id": event.EventID, "statement": event.Statement, "entities": entities, "tokens_mentioned": tokens,
		"event_state": event.Stage,
	}
}

func itemView(item record.Record) record.Object {
	source := clean(first(item, "source", "source_name"))
	author := clean(item["author"])
	title := clean(item["title"])
	body := clean(first(item, "text", "body"))
	if title != "" && source != "" {
		for _, separator := range []string{" - ", " | ", " — "} {
			if strings.HasSuffix(pytext.CaseFold(title), pytext.CaseFold(separator+source)) {
				title = pytext.RStrip(pytext.Slice(title, 0, max(pytext.Len(title)-pytext.Len(separator+source), 0)))
			}
		}
	}
	if strings.HasPrefix(pytext.CaseFold(body), pytext.CaseFold(title)) {
		body = strings.TrimLeft(pytext.Slice(body, pytext.Len(title), pytext.Len(body)), " -|:—")
	}
	if known := append(words(title), words(source)...); !slices.ContainsFunc(words(body), func(word string) bool {
		return !slices.Contains(known, word)
	}) {
		body = ""
	}
	view := record.Object{{Key: "source", Value: source}}
	if author != "" && pytext.CaseFold(author) != pytext.CaseFold(source) {
		view = append(view, record.Field{Key: "author", Value: author})
	}
	if title != "" {
		view = append(view, record.Field{Key: "title", Value: title})
	}
	if body != "" {
		view = append(view, record.Field{Key: "text", Value: truncate(body)})
	}
	if quoted := clean(item["quoted"]); quoted != "" {
		view = append(view, record.Field{Key: "quoted", Value: truncate(quoted)})
	}
	return view
}

func (r registry) eventView(event record.Record) record.Object {
	view := record.Object{{Key: "statement", Value: clean(event["statement"])}}
	if entities := labels(record.List(event, "entities"), r.names); len(entities) > 0 {
		view = append(view, record.Field{Key: "entities", Value: entities})
	}
	if tokens := labels(mentioned(event), r.symbols); len(tokens) > 0 {
		view = append(view, record.Field{Key: "tokens", Value: tokens})
	}
	stage, ok := event["event_state"]
	if !ok {
		stage = event["stage"]
	}
	if record.Truthy(stage) {
		view = append(view, record.Field{Key: "stage", Value: pytext.Lower(record.PyStr(stage))})
	}
	return view
}

func labels(values []any, table map[string]string) []any {
	var found []any
	for _, value := range values {
		key := strings.TrimPrefix(identity(value), unresolved)
		label := table[key]
		if label == "" {
			label = key[strings.LastIndexByte(key, ':')+1:]
		}
		if !slices.Contains(found, any(label)) {
			found = append(found, label)
		}
	}
	return found
}

func eventIdentities(event record.Record) []string {
	var ids []string
	for _, value := range append(slices.Clone(record.List(event, "entities")), mentioned(event)...) {
		ids = append(ids, identity(value))
	}
	return ids
}

func mentioned(row record.Record) []any {
	if _, ok := row["tokens_mentioned"]; ok {
		return record.List(row, "tokens_mentioned")
	}
	return record.List(row, "tokens")
}

func identity(value any) string {
	if entity, ok := value.(record.Record); ok {
		value = entity["entity_id"]
	}
	return plain(value)
}

func first(row record.Record, names ...string) any {
	for _, name := range names {
		if record.Truthy(row[name]) {
			return row[name]
		}
	}
	return nil
}

func plain(value any) string {
	if !record.Truthy(value) {
		return ""
	}
	return record.PyStr(value)
}

func clean(value any) string { return pytext.CollapseSpace(plain(value)) }

func words(text string) []string {
	return strings.FieldsFunc(pytext.CaseFold(text), func(r rune) bool { return !pytext.IsWord(r) })
}

func truncate(text string) string {
	if pytext.Len(text) <= textLimit {
		return text
	}
	cut := pytext.Slice(text, 0, textLimit)
	end := max(strings.LastIndex(cut, ". "), strings.LastIndex(cut, "? "), strings.LastIndex(cut, "! "))
	switch space := strings.LastIndexByte(cut, ' '); {
	case end >= 0 && pytext.Len(cut[:end]) > textLimit/2:
		cut = cut[:end+1]
	case space >= 0:
		cut = cut[:space]
	default:
		cut = pytext.Slice(cut, 0, textLimit-1)
	}
	return cut + " …"
}

func records(row record.Record, name string) []record.Record {
	var found []record.Record
	for _, value := range record.List(row, name) {
		if entry, ok := value.(record.Record); ok {
			found = append(found, entry)
		}
	}
	return found
}
