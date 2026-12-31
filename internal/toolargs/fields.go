package toolargs

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	kindItem  = "item"
	kindEvent = "event"
)

func isPrivate(key string) bool {
	name := snake(key)
	switch name {
	case "id", "ids", "hash", "hashes", "sha256", "version", "digest", "digests", "provenance",
		"prompt_binding", "prompt_label", "routing_scores", "routing_message", "route", "raw_path", "storage_key",
		"measurement_metadata", "measurement_metadata_access", "full_tool_result", "model_id_basis",
		"model_id_reason", "agent_version_basis", "agent_version_reason", "prompt_version_basis",
		"prompt_version_reason", "fixture_reference_provenance", "native_execution_states", "parameters",
		"collection", "relevance", "content_base64", "model_pin_evidence", "feed", "canonical_key", "metric_key",
		"snapshot_key", "defillama_protocol_slugs", "defillama_protocol_slug", "fee_protocol_slug", "unlock_slug",
		"created_by", "updated_by":
		return true
	}
	return strings.Contains(name+"_", "_prec_") || slices.ContainsFunc(
		[]string{"_id", "_ids", "_hash", "_hashes", "_sha256", "_version", "_ref", "_provenance", "_digest", "_digests"},
		func(ending string) bool { return strings.HasSuffix(name, ending) },
	)
}

func snake(key string) string {
	var out strings.Builder
	for i := range len(key) {
		if i > 0 && key[i] >= 'A' && key[i] <= 'Z' && key[i-1] >= 'a' && key[i-1] <= 'z' {
			out.WriteByte('_')
		}
		out.WriteByte(key[i])
	}
	return pytext.Lower(out.String())
}

func isLiteral(key string) bool {
	switch key {
	case "text", "quoted", "title", "quote", "url", "query", "event_key":
		return true
	}
	return false
}

func isDiagnostic(key string) bool {
	switch key {
	case "error", "errors", "reason", "diagnostic", "diagnostics":
		return true
	}
	return false
}

func fieldKind(field string) string {
	switch field {
	case "item_id":
		return kindItem
	case "event_id", "same_story_as":
		return kindEvent
	case "token_id", "token_ids":
		return "token"
	case "entity_id":
		return "entity"
	case "instrument_id":
		return "instrument"
	case "source_id", "source_ids":
		return "source"
	}
	return ""
}

func recordKind(id string) string {
	switch {
	case strings.HasPrefix(id, rows.PrefixItem), strings.HasPrefix(id, "web-"):
		return kindItem
	case strings.HasPrefix(id, rows.PrefixEvent):
		return kindEvent
	}
	return ""
}

func kindName(kind string) string {
	switch kind {
	case kindItem:
		return "source document"
	case "token", "entity", "instrument":
		return "registry " + kind + "_id"
	case "source":
		return "registered source_id"
	}
	return kind
}

func withArticle(name string) string {
	if strings.IndexByte("aeiou", name[0]) >= 0 {
		return "an " + name
	}
	return "a " + name
}

func lookup(kind string) string {
	query := "Registry keys"
	switch kind {
	case kindItem:
		query = "Source document by URL"
	case kindEvent:
		query = "Events by statement, time or token"
	default:
		return "Use the registry key shown after « · » next to the name in Tank's messages and results " +
			"(Name · key); a key not shown yet is in " + lookupGuide + ", «" + query + "»."
	}
	return "Look it up with read-only SQL: " + lookupGuide + ", «" + query + "»."
}
