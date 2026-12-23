package store

import (
	"maps"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

var columnAliases = [][2]string{
	{"body", "text"},
	{"raw_path", "raw_ref"},
	{"claim_type", "type"},
	{"public_at_prec", "public_at_precision"},
	{"published_prec", "published_at_precision"},
}

var nestedItemColumns = []struct{ object, key, column string }{
	{"relevance", "decision", "relevance_decision"},
	{"relevance", "p_relevant", "relevance_p"},
	{"route", "decision", "route_decision"},
	{"route", "event_id", "route_event_id"},
	{"route", "p_same", "route_p"},
}

var usageColumns = []string{
	"input_tokens", "cache_read_tokens", "cache_write_tokens", "output_tokens", "web_searches", "stop_reason",
}

func identifierField(c model.Collection, column string) string {
	switch {
	case c == model.Decisions && column == "conditions":
		return "cond_id"
	case c == model.Alerts && column == "decisions":
		return "dec_id"
	case c == model.StateChanges && column == "evidence":
		return "claim_id"
	}
	return ""
}

func (t *table) project(doc record.Record) (record.Record, error) {
	values := maps.Clone(doc)
	for _, alias := range columnAliases {
		if _, present := values[alias[0]]; present {
			continue
		}
		if value, ok := values[alias[1]]; ok {
			values[alias[0]] = value
		}
	}
	if err := t.projectNested(values, doc); err != nil {
		return nil, err
	}
	if err := t.projectTyped(values); err != nil {
		return nil, err
	}
	if err := t.projectPrecision(values, doc); err != nil {
		return nil, err
	}
	return values, nil
}

func (t *table) projectNested(values, doc record.Record) error {
	switch t.spec.Name {
	case model.SourceItems:
		for _, nested := range nestedItemColumns {
			if object, ok := doc[nested.object].(record.Record); ok {
				if value, present := object[nested.key]; present {
					values[nested.column] = value
				}
			}
		}
	case model.LLMUsage:
		return projectUsage(values, doc)
	case model.Calls:
		return projectOpenedBy(values, doc)
	case model.Claims:
		projectClaim(values, doc)
	case model.Decisions:
		if !record.Truthy(values["mta_id"]) {
			provenance, _ := doc["provenance"].(record.Record)
			values["mta_id"] = provenance["mta_id"]
		}
	}
	return nil
}

func projectUsage(values, doc record.Record) error {
	if values["at"] == nil {
		values["at"] = doc["created_at"]
		if doc["created_at"] != nil && (doc["created_at_prec"] != nil || doc["created_at_precision"] != nil) {
			stamp, err := timeprec.Propagate(doc, "created_at", timeprec.PropagateOptions{})
			if err != nil {
				return err
			}
			mergeExcept(values, stamp.Fields("at"), "at")
		}
	}
	if values["model"] == nil {
		values["model"] = doc["model_id"]
	}
	for _, name := range []string{"event_id", "item_id", "session_id", "proposal_id"} {
		if values["subject_id"] != nil {
			break
		}
		values["subject_id"] = doc[name]
	}
	usage, _ := doc["usage"].(record.Record)
	for _, column := range usageColumns {
		if values[column] == nil && usage[column] != nil {
			values[column] = usage[column]
		}
	}
	return nil
}

func projectOpenedBy(values, doc record.Record) error {
	switch opened := doc["opened_by"].(type) {
	case []any:
		if len(opened) < 2 {
			return fault.Value("not enough values to unpack (expected 2, got %d)", len(opened))
		}
		if len(opened) > 2 {
			return fault.Value("too many values to unpack (expected 2)")
		}
		values["opened_by_alert"], values["opened_by_version"] = opened[0], opened[1]
	case record.Record:
		values["opened_by_alert"], values["opened_by_version"] = opened["alert_id"], opened["version"]
	}
	return nil
}

func projectClaim(values, doc record.Record) {
	if measured, ok := doc["value"].(record.Record); ok {
		setDefault(values, "value_num", measured["number"])
		setDefault(values, "value_unit", measured["unit"])
	}
	if record.Truthy(values["quote"]) {
		return
	}
	if evidence, _ := doc["evidence"].([]any); len(evidence) > 0 {
		if first, ok := evidence[0].(record.Record); ok {
			values["quote"] = first["quote"]
		}
	}
}

func setDefault(values record.Record, key string, value any) {
	if _, present := values[key]; !present {
		values[key] = value
	}
}

func mergeExcept(values, fields record.Record, except string) {
	for key, value := range fields {
		if key != except {
			values[key] = value
		}
	}
}

func (t *table) projectTyped(values record.Record) error {
	for _, column := range t.spec.Columns {
		value := values[column.Name]
		switch column.Type {
		case model.TextArray:
			if value == nil {
				continue
			}
			texts, err := t.textArray(column.Name, value)
			if err != nil {
				return err
			}
			values[column.Name] = texts
		case model.Timestamptz:
			if nested, ok := value.(record.Record); ok {
				values[column.Name] = nestedInstant(nested)
			}
		}
	}
	return nil
}

func nestedInstant(nested record.Record) any {
	if value, present := nested["value"]; present {
		return value
	}
	return nested["ts"]
}

func (t *table) textArray(column string, value any) ([]string, error) {
	array, ok := value.([]any)
	if !ok {
		return nil, fault.Value("%s.%s must be an array", string(t.spec.Name), column)
	}
	field := identifierField(t.spec.Name, column)
	texts := make([]string, 0, len(array))
	for _, element := range array {
		if object, isObject := element.(record.Record); isObject && field != "" {
			element = object[field]
		}
		text, isText := element.(string)
		if !isText {
			suffix := ""
			if field != "" {
				suffix = " or objects carrying " + field
			}
			return nil, fault.Value("%s.%s requires text values%s", string(t.spec.Name), column, suffix)
		}
		texts = append(texts, text)
	}
	return texts, nil
}

func (t *table) projectPrecision(values, doc record.Record) error {
	for _, field := range slices.Sorted(maps.Keys(t.spec.Precision)) {
		column := t.spec.Precision[field]
		names := []string{column, field + "_prec", field + "_precision"}
		if declaresPrecision(doc, field, names) {
			stamp, err := timeprec.Propagate(doc, field, timeprec.PropagateOptions{})
			if err != nil {
				return err
			}
			mergeExcept(values, stamp.Fields(field), field)
			continue
		}
		for _, name := range names {
			if reason := doc[name+"_reason"]; reason != nil {
				values[column+"_reason"] = reason
			}
		}
	}
	return nil
}

func declaresPrecision(doc record.Record, field string, names []string) bool {
	if slices.ContainsFunc(names, func(name string) bool { return doc[name] != nil }) {
		return true
	}
	nested, _ := doc[field].(record.Record)
	return nested["precision"] != nil || nested["prec"] != nil
}
