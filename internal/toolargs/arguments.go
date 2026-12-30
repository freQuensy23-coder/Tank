package toolargs

import (
	"context"
	"regexp"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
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
	arguments, _ := flatten(given).(record.Record)
	return arguments, b.bind(ctx, arguments)
}

func decodeArguments(call contracts.ToolCall) (record.Object, error) {
	decoded, err := Read(call.Raw)
	given, ok := decoded.(record.Object)
	if err != nil || !ok {
		return nil, fault.Value("Tool arguments must be an object")
	}
	return given, nil
}

var referencePath = regexp.MustCompile(`(_id|_ids|same_story_as)(\[\d+\])*$`)

func checkShape(schema *toolschema.Schema, given record.Object) error {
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

type binding struct {
	contract *Contract
	q        store.Querier
	call     contracts.ToolCall
}

func (b binding) refuseIDsInText(value any, path, field string) error {
	return each(value, path, field, func(path, field, text string) error {
		if fieldKind(field) == "" && !isLiteral(field) && cleanText(text) != text {
			return fault.Value("%s: write this text without internal record IDs; IDs go only in ID fields", path)
		}
		return nil
	})
}

func (b binding) references(ctx context.Context, value any, path, field string) error {
	return each(value, path, field, func(path, field, id string) error {
		switch kind := fieldKind(field); kind {
		case "":
			return nil
		case kindItem, kindEvent:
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

func (b binding) exists(ctx context.Context, kind, id string) (bool, error) {
	sql := itemExists
	if kind == kindEvent {
		sql = eventExists
	}
	_, exists, err := store.One[string](ctx, b.q, sql, named("id", store.CleanText(id)))
	return exists, err
}

func (b binding) record(ctx context.Context, path, kind, id string) error {
	exists, err := b.exists(ctx, kind, id)
	if err != nil || exists {
		return err
	}
	return b.missing(ctx, path, kind, id)
}

func (b binding) missing(ctx context.Context, path, kind, id string) error {
	if other := recordKind(id); other != "" && other != kind {
		exists, err := b.exists(ctx, other, id)
		if err != nil {
			return err
		}
		if exists {
			return fault.Value("%s: this is the ID of %s, not of %s. %s",
				path, withArticle(kindName(other)), withArticle(kindName(kind)), lookup(kind))
		}
	}
	return fault.Value("%s: no %s has this ID. %s", path, kindName(kind), lookup(kind))
}
