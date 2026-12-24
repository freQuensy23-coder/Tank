package toolargs

import (
	"context"
	"regexp"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/toolschema"
)

func (c *Contract) Arguments(ctx context.Context, q store.Querier, call contracts.ToolCall) (record.Record, error) {
	given, err := decodeArguments(call)
	if err != nil {
		return nil, err
	}
	if call.Tool == "send_telegram_file" {
		arguments, _ := flatten(given).(record.Record)
		return arguments, nil
	}
	schema, err := c.schema(call.Tool)
	if err != nil {
		return nil, err
	}
	given, _ = schema.AbsentOptionals(given).(record.Object)
	if err := checkShape(schema, given); err != nil {
		return nil, err
	}
	b := binding{contract: c, q: q, call: call}
	if err := b.refuseIDsInText(given, "$", ""); err != nil {
		return nil, err
	}
	if err := b.references(ctx, given, "$", ""); err != nil {
		return nil, err
	}
	if call.Tool == "set_assessment" {
		if err := checkScores(given); err != nil {
			return nil, err
		}
	}
	arguments, _ := flatten(given).(record.Record)
	return arguments, b.bind(ctx, arguments)
}

func decodeArguments(call contracts.ToolCall) (record.Object, error) {
	decoded, err := record.DecodeOrdered(call.Raw)
	given, ok := decoded.(record.Object)
	if err != nil || !ok {
		return nil, fault.Value("Tool arguments must be an object")
	}
	return given, nil
}

var referencePath = regexp.MustCompile(`(_id|_ids|evidence|duplicate_of)(\[\d+\])*$`)

func checkShape(schema *toolschema.Schema, given record.Object) error {
	if path, field, found := schema.OldReference(given, oldReferences()); found {
		return fault.Value("%s is no longer accepted: pass %s, the record's ID. Look IDs up with read-only SQL: %s.",
			path, field, lookupGuide)
	}
	found := schema.Violations(given)
	if len(found) == 0 {
		return nil
	}
	text := strings.Join(found, "\n")
	for _, problem := range found {
		path, _, _ := strings.Cut(problem, ":")
		if strings.Contains(problem, "unknown fields") || referencePath.MatchString(path) {
			text += ". Arguments name records only by their IDs (see the tool definition); " +
				"look IDs up with read-only SQL: " + lookupGuide + "."
			break
		}
	}
	return fault.Value("%s", text)
}

func checkScores(given record.Object) error {
	assessment, _ := given.Get("assessment")
	fields, _ := assessment.(record.Object)
	dims, _ := fields.Get("dims")
	scored, _ := dims.(record.Object)
	var uncited []string
	for _, name := range []string{
		"economic_directness", "magnitude", "permanence", "distribution_expansion", "mechanical_flows", "surprise",
	} {
		value, _ := scored.Get(name)
		dimension, ok := value.(record.Object)
		score, _ := dimension.Get("value")
		evidence, _ := dimension.Get("evidence")
		if ok && score != nil && !record.Truthy(evidence) {
			uncited = append(uncited, "$.assessment.dims."+name+".evidence")
		}
	}
	if len(uncited) == 0 {
		return nil
	}
	return fault.Value("%s: a numeric score cites the claim IDs of the current event that support it. Cite them, or set "+
		"value null with a reason where no recorded claim supports the score: without evidence a score is unknown, "+
		"never a number, 0 included. %s", strings.Join(uncited, ", "), lookup(kindClaim))
}

type binding struct {
	contract *Contract
	q        store.Querier
	call     contracts.ToolCall
}

func (b binding) refuseIDsInText(value any, path, field string) error {
	return each(value, path, field, func(path, field, text string) error {
		if fieldKind(b.call.Tool, field) == "" && !isLiteral(field) && cleanText(text) != text {
			return fault.Value("%s: write this text without internal record IDs; IDs go only in ID fields", path)
		}
		return nil
	})
}

func (b binding) references(ctx context.Context, value any, path, field string) error {
	return each(value, path, field, func(path, field, id string) error {
		switch kind := fieldKind(b.call.Tool, field); kind {
		case "":
			return nil
		case kindItem, kindEvent, kindClaim, kindCondition:
			return b.record(ctx, path, kind, id)
		default:
			if _, registered := b.contract.registry.of(kind)[id]; !registered {
				return fault.Value("%s: not a %s. %s", path, kindName(kind), b.unregistered(kind, id))
			}
			return nil
		}
	})
}

func each(value any, path, field string, visit func(path, field, text string) error) error {
	switch x := value.(type) {
	case record.Object:
		for _, member := range x {
			if err := each(member.Value, path+"."+member.Key, member.Key, visit); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range x {
			if err := each(item, path+"["+record.PyStr(i)+"]", field, visit); err != nil {
				return err
			}
		}
	case string:
		return visit(path, field, x)
	}
	return nil
}

func (b binding) unregistered(kind, value string) string {
	if kind != "token" && kind != "entity" {
		return lookup(kind)
	}
	if key, found := b.contract.identity.RegistryKeyFor(kind, value); found {
		return "The registry key for " + pytext.Repr(value) + " is " + key + "; pass " + key + ". " + lookup(kind)
	}
	if b.call.Tool == "list_open_events" || b.call.Tool == "get_registry" {
		return pytext.Repr(value) + " is not in the registry. A project or token outside the registry has no key: " +
			"pass its name or ticker in name instead, e.g. name: «Ripple» or «XRP». " +
			"For a registry object: " + lookup(kind)
	}
	return lookup(kind)
}

type found struct {
	exists    bool
	eventID   string
	lifecycle rows.Lifecycle
}

func (b binding) find(ctx context.Context, kind, id string) (found, error) {
	id = store.CleanText(id)
	switch kind {
	case kindItem:
		_, exists, err := store.One[string](ctx, b.q, itemExists, named("id", id))
		return found{exists: exists}, err
	case kindEvent:
		lifecycle, exists, err := store.One[string](ctx, b.q, lifecycleOfEvent, named("id", id))
		return found{exists: exists, eventID: id, lifecycle: rows.Lifecycle(lifecycle)}, err
	case kindCondition:
		eventID, exists, err := store.One[string](ctx, b.q, eventOfWatch, named("id", id))
		return found{exists: exists, eventID: eventID}, err
	}
	if recordKind(id) != kindClaim {
		return found{}, nil
	}
	eventID, _, exists, err := eventsdb.Fact(ctx, b.q, id)
	return found{exists: exists, eventID: eventID}, err
}

func (b binding) record(ctx context.Context, path, kind, id string) error {
	row, err := b.find(ctx, kind, id)
	if err != nil {
		return err
	}
	if !row.exists {
		return b.missing(ctx, path, kind, id)
	}
	if kind == kindClaim && row.eventID != b.call.EventID {
		return fault.Value("%s: this is not a claim of the current event. %s", path, lookup(kindClaim))
	}
	if kind == kindCondition && row.eventID != b.call.EventID {
		return fault.Value("%s: this watch condition belongs to another event. %s", path, lookup(kindCondition))
	}
	if b.call.Tool == "merge_into" && path == "$.event_id" && row.lifecycle != rows.LifecycleOpen {
		return fault.Value("$.event_id: that event is %s; merge into an open event. %s", row.lifecycle, lookup(kindEvent))
	}
	return nil
}

func (b binding) missing(ctx context.Context, path, kind, id string) error {
	if other := recordKind(id); other != "" && other != kind {
		row, err := b.find(ctx, other, id)
		if err != nil {
			return err
		}
		if row.exists {
			return fault.Value("%s: this is the ID of %s, not of %s. %s",
				path, withArticle(kindName(other)), withArticle(kindName(kind)), lookup(kind))
		}
	}
	return fault.Value("%s: no %s has this ID. %s", path, kindName(kind), lookup(kind))
}
