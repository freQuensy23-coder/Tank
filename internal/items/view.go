package items

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	MetaRepository      = "repository"
	MetaAssets          = "assets"
	MetaCMS             = "cms"
	MetaMedia           = "media"
	MetaRecaptured      = "recaptured"
	MetaPublishedReason = "published_reason"
	MetaRequestedURL    = "requested_url"

	webClass       = "SECONDARY"
	collectionOnly = "COLLECTION_ONLY"
	bucket         = "BUCKET"
	incomplete     = "INCOMPLETE"

	noEvent         = "NO_EVENT"
	noEventPrefix   = noEvent + ": "
	agentIncomplete = "AGENT_INCOMPLETE"
	sessionFailed   = "SESSION_FAILED"

	daySeconds  = 86400
	hourSeconds = 3600

	firstSecondary = 30
)

func Hidden(name string) bool {
	switch name {
	case MetaRepository, MetaAssets, MetaCMS, MetaMedia, MetaRecaptured, MetaPublishedReason, MetaRequestedURL:
		return true
	}
	return false
}

func View(item rows.Item) record.Record {
	view := record.Record{}
	if item.SourceID == webSource {
		view["source_class"] = webClass
	} else {
		view["author_role"] = nil
		view["original_author_role"] = nil
		view["author_organization"] = nil
		view["monitored_accounts"] = []any{}
	}
	for name, value := range item.Meta {
		if !Hidden(name) {
			view[name] = record.Clone(value)
		}
	}
	view["item_id"] = item.ItemID
	view["source_id"] = item.SourceID
	view["title"] = ""
	if item.Title != nil {
		view["title"] = *item.Title
	}
	view["text"] = optional(item.Body)
	view["url"] = optional(item.URL)
	timeprec.CollectionClock(item.ObservedAt).Into(view, "observed_at")
	addPublished(view, item)
	if item.SourceID != webSource {
		view["observed_at_precision"] = collectionOnly
	}
	addResult(view, item)
	return view
}

func addPublished(view record.Record, item rows.Item) {
	view["published_at"] = nil
	view["published_prec"] = collectionOnly
	view["published_at_precision"] = collectionOnly
	if item.SourceID == webSource {
		return
	}
	view["published_at_bucket_size_s"] = nil
	reason := record.Str(item.Meta, MetaPublishedReason)
	if reason == "" {
		reason = incomplete
	}
	view["published_prec_reason"] = reason
	view["published_at_missing_reason"] = reason
	view["published_at_reason"] = reason
	if item.PublishedAt == nil {
		return
	}
	view["published_at"] = timeprec.ISO(*item.PublishedAt)
	view["published_at_missing_reason"] = nil
	view["published_at_reason"] = nil
	if item.PublishedPrecision == nil {
		return
	}
	switch *item.PublishedPrecision {
	case rows.PrecisionExact:
		view["published_prec"] = string(rows.PrecisionExact)
		view["published_at_precision"] = string(rows.PrecisionExact)
		view["published_prec_reason"] = nil
	case rows.PrecisionDay:
		view["published_prec"] = bucket
		view["published_at_precision"] = "BUCKET(1d)"
		view["published_at_bucket_size_s"] = number(daySeconds)
		view["published_prec_reason"] = nil
	case rows.PrecisionHour:
		view["published_prec"] = bucket
		view["published_at_precision"] = "BUCKET(1h)"
		view["published_at_bucket_size_s"] = number(hourSeconds)
	}
}

func addResult(view record.Record, item rows.Item) {
	if item.Route != nil && item.Route.Reanalysis > 0 {
		view["reanalysis_attempt"] = number(item.Route.Reanalysis)
	}
	if item.Outcome == nil {
		return
	}
	reason, rejected := strings.CutPrefix(*item.Outcome, noEventPrefix)
	switch {
	case item.Status == rows.ItemDone && rejected:
		view["extraction_decision"] = noEvent
		view["extraction_reason"] = reason
	case item.Status == rows.ItemFailed &&
		(*item.Outcome == agentIncomplete || *item.Outcome == sessionFailed):
		view["extraction_reason"] = *item.Outcome
	}
}

func WithSource(view, source record.Record) record.Record {
	out := record.CloneRecord(view)
	if len(source) == 0 {
		return out
	}
	id := record.Str(source, "source_id")
	name := id
	if configured, ok := source["name"].(string); ok {
		name = configured
	}
	out["source_name"] = name
	if record.Str(out, "author") == "" {
		out["author"] = name
	}
	out["source_class"] = SourceClass(source)
	return out
}

func SourceClass(source record.Record) string {
	for _, name := range []string{"source_class", "class"} {
		if class, ok := source[name].(string); ok {
			return class
		}
	}
	switch id := record.Str(source, "source_id"); id {
	case "S25":
		return "TECHNICAL_EVIDENCE"
	case "S29":
		return "SOCIAL_LEAD"
	default:
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "S")); err == nil && n >= firstSecondary {
			return "SECONDARY"
		}
		return "PRIMARY"
	}
}

func optional(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

func number(n int) json.Number { return json.Number(strconv.Itoa(n)) }
