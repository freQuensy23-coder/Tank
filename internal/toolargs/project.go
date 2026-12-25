package toolargs

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const contextReminder = "Could you please read the markdown file for the token in this folder after work? " +
	"/workspace/token-context/ — each affected token has a read-only <token_id>.md file. " +
	"Read it after determining which tokens are affected, before final assessment."

type projector struct {
	registry registry
	known    references
}

func (c *Contract) Project(value any) any {
	projected, err := c.project(value)
	if err != nil {
		return nil
	}
	return projected
}

func (c *Contract) project(value any) (any, error) {
	p := projector{registry: c.registry}
	if d, ok := value.(described); ok {
		p.known, value = d.known, d.value
	}
	plain, err := unordered(value)
	if err != nil {
		return nil, err
	}
	return p.value(plain, false), nil
}

func (c *Contract) Result(tool string, value any) (string, error) {
	projected, err := c.project(value)
	if err != nil {
		return "", err
	}
	if fields, ok := projected.(record.Record); ok {
		projected = shown(tool, fields)
	}
	return record.Canonical(projected)
}

func shown(tool string, fields record.Record) record.Record {
	switch tool {
	case "publish_card":
		kept := record.Record{}
		for _, key := range []string{
			"published", "reason", "delivery_status", "delivery_not_before", "error", "actual", "max", "excess",
			"sections", "preview",
		} {
			if value, ok := fields[key]; ok {
				kept[key] = value
			}
		}
		return kept
	case "record_event", "add_observation", "set_assessment", "set_beneficiaries", "get_registry", "get_token_facts":
		if slices.ContainsFunc([]string{"token_ids", "tokens_mentioned", "registry", "token_id"}, func(key string) bool {
			_, named := fields[key]
			return named
		}) {
			fields["token_context_reminder"] = contextReminder
		}
	}
	return fields
}

func unordered(value any) (any, error) {
	plain, err := record.Jsonable(value)
	if err != nil {
		return nil, err
	}
	return flatten(plain), nil
}

func flatten(value any) any {
	switch x := value.(type) {
	case record.Object:
		out := make(record.Record, len(x))
		for _, field := range x {
			out[field.Key] = flatten(field.Value)
		}
		return out
	case record.Record:
		for key, item := range x {
			x[key] = flatten(item)
		}
	case []any:
		for i, item := range x {
			x[i] = flatten(item)
		}
	}
	return value
}

func (p projector) value(value any, diagnostic bool) any {
	switch x := value.(type) {
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = p.value(item, diagnostic)
		}
		return out
	case string:
		return p.text(x, diagnostic)
	case record.Record:
		return p.object(x, diagnostic)
	}
	return value
}

func (p projector) text(text string, diagnostic bool) any {
	for _, group := range []map[string]string{
		p.registry.tokens, p.registry.instruments, p.registry.entities, p.registry.sources,
	} {
		if label, ok := group[text]; ok {
			return label
		}
	}
	if described := p.known.get(recordKind(text), text); described != nil {
		return cleanValue(described)
	}
	if diagnostic {
		return p.registry.diagnostic(text)
	}
	return cleanText(text)
}

func (p projector) object(value record.Record, diagnostic bool) record.Record {
	out := record.Record{}
	for _, kind := range []struct{ kind, field, label string }{
		{kindItem, "item_id", "document"}, {kindClaim, "claim_id", "claim"}, {kindCondition, "cond_id", "condition"},
	} {
		if !record.Truthy(value[kind.field]) {
			continue
		}
		description := p.describe(kind.kind, value)
		if !hasContent(description) {
			description = p.known.get(kind.kind, record.Str(value, kind.field))
		}
		if len(description) > 0 {
			out[kind.label] = description
		}
	}
	for _, key := range sortedKeys(value) {
		p.member(out, key, value[key], diagnostic)
	}
	return cleanValue(out).(record.Record)
}

func (p projector) member(out record.Record, key string, item any, diagnostic bool) {
	if label, show := p.registryMember(key, item); label != "" {
		if show != nil {
			out[label] = show
		}
		return
	}
	switch key {
	case "claim_ids":
		out["claims"] = p.claims(item)
		return
	case "supersedes_claim_ids":
		out["supersedes_claims"] = p.claims(item)
		return
	case "certainty_evidence_claims":
		out[key] = p.claims(item)
		return
	case "evidence":
		if list, ok := item.([]any); ok {
			out[key] = p.evidence(list)
			return
		}
	}
	if isPrivate(key) {
		return
	}
	name := key
	if label, ok := p.registry.tokens[key]; ok {
		name = label
	} else if label, ok := p.registry.instruments[key]; ok {
		name = label
	}
	if hasID(name) {
		return
	}
	text, isText := item.(string)
	if isText && isLiteral(key) && (!diagnostic || key != "text" && key != "title") {
		out[name] = text
		return
	}
	out[name] = p.value(item, diagnostic || isDiagnostic(key))
}

func (p projector) registryMember(key string, item any) (label string, show any) {
	if !record.Truthy(item) {
		return "", nil
	}
	many := func(name func(string) string) any {
		list, _ := item.([]any)
		names := make([]any, len(list))
		for i, value := range list {
			names[i] = name(record.PyStr(value))
		}
		return names
	}
	one := record.PyStr(item)
	switch key {
	case "token_id":
		return "token", p.registry.token(one)
	case "token_ids":
		return "tokens", many(p.registry.token)
	case "instrument_id":
		return "instrument", p.registry.instrument(one)
	case "instrument_ids":
		return "instruments", many(p.registry.instrument)
	case "entity_id":
		return "entity", p.registry.entity(one)
	case "entity_ids":
		return "entities", many(p.registry.entity)
	case "source_id":
		if name, ok := p.registry.sources[one]; ok {
			return "source", name
		}
		return "source", nil
	}
	return "", nil
}

func (p projector) claims(item any) []any {
	list, _ := item.([]any)
	claims := []any{}
	for _, value := range list {
		id, _ := value.(string)
		if described := p.known.get(kindClaim, id); described != nil {
			claims = append(claims, described)
		}
	}
	return claims
}

func (p projector) evidence(list []any) []any {
	shown := []any{}
	for _, entry := range list {
		id, ok := entry.(string)
		if !ok {
			shown = append(shown, p.value(entry, false))
		} else if described := p.known.get(recordKind(id), id); described != nil {
			shown = append(shown, described)
		} else if !hasID(id) {
			shown = append(shown, cleanText(id))
		}
	}
	return shown
}

func (p projector) describe(kind string, row record.Record) record.Record {
	switch kind {
	case kindItem:
		return describeItem(row)
	case kindClaim:
		return p.known.describeClaim(row)
	}
	return describeCondition(row, p.registry)
}

func cleanValue(value any) any {
	switch x := value.(type) {
	case record.Record:
		out := make(record.Record, len(x))
		for _, key := range sortedKeys(x) {
			if isPrivate(key) || hasID(key) {
				continue
			}
			if text, ok := x[key].(string); ok && isLiteral(key) {
				out[cleanText(key)] = text
				continue
			}
			out[cleanText(key)] = cleanValue(x[key])
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cleanValue(item)
		}
		return out
	case string:
		return cleanText(x)
	}
	return value
}

func hasContent(description record.Record) bool {
	for _, value := range description {
		if record.Truthy(value) {
			return true
		}
	}
	return false
}

func present(row record.Record, fields ...string) record.Record {
	kept := record.Record{}
	for _, field := range fields {
		if record.Truthy(row[field]) {
			kept[field] = row[field]
		}
	}
	return kept
}

func describeItem(row record.Record) record.Record {
	description := present(row, "url", "title", "observed_at")
	if !record.Truthy(row["url"]) && !record.Truthy(row["title"]) && record.Truthy(row["text"]) {
		description["excerpt"] = pytext.Slice(record.PyStr(row["text"]), 0, 200)
	}
	return description
}

func describeCondition(row record.Record, r registry) record.Record {
	description := present(row, "role", "created_at")
	description["text"], description["conditions"] = row["human_text"], row["expr"]
	if name, ok := row["milestone"]; ok {
		description = present(row, "due_at", "created_at")
		description["text"] = name
	}
	if question, ok := row["question"]; ok {
		description = present(row, "every_minutes", "next_wake_at", "created_at")
		description["text"] = question
	}
	if record.Truthy(row["token_id"]) {
		description["token"] = r.token(record.PyStr(row["token_id"]))
	}
	return description
}
