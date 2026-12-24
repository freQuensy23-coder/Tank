package pg

import (
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	webSource       = "WEB"
	githubSource    = "S25"
	exchangeSource  = "S14"
	agentIncomplete = "AGENT_INCOMPLETE"
	sessionFailed   = "SESSION_FAILED"
	deferredItem    = 2
	ordinaryItem    = 1
	jobsKept        = 30 * 24 * time.Hour
)

var (
	errorName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*`)
	pageKinds   = []string{"html", "rendered", "rendered_html", "html_diff"}
	pageSources = []string{"S01", "S09"}
	publicMeta  = []string{
		"quoted", "author", "author_role", "original_author_role", "monitored_author", "monitored_accounts",
		"author_organization", "subtype", "categories", "document_type", "pdf_url", "agencies", "announcement_type",
		"business_published_at", "business_published_at_precision", "business_published_at_reason", "source_updated_at",
		"source_updated_at_precision", "source_updated_at_reason", "state", "end", "end_precision", "end_reason",
		"scores", "scores_total", "tags", "evidence_kind",
	}
)

func itemKey(sourceID, externalID string) string { return sourceID + "\x00" + externalID }

func itemJobs(jobs []record.Record) map[string]record.Record {
	newest := map[string]record.Record{}
	for _, job := range jobs {
		kind, payload := record.Str(job, "type"), record.Map(job, "payload")
		switch told := record.Str(payload, "kind"); {
		case kind == "FILTER_ITEM" || kind == "ROUTE_ITEM":
		case kind == agentMessageJob && (told == string(contracts.NewItem) || told == string(contracts.ItemAdded)):
		default:
			continue
		}
		key := kind + ":" + record.Str(payload, "item_id")
		if known := newest[key]; known == nil || record.Str(job, "created_at") >= record.Str(known, "created_at") {
			newest[key] = job
		}
	}
	return newest
}

func (p *plan) planItems() error {
	jobs := itemJobs(p.old.jobs)
	stored := map[string]string{}
	for _, old := range p.old.items {
		id, source := record.Str(old, "item_id"), record.Str(old, "source_id")
		row := rows.Item{ItemID: id, SourceID: source, ExternalID: externalID(old), Priority: ordinaryItem}
		observed := moment(old, "observed_at")
		if observed == nil {
			p.refuse("ingest.source_items", id, "observed_at is missing")
			continue
		}
		if row.ExternalID == "" {
			p.refuse("ingest.source_items", id, "external_id is missing")
			continue
		}
		key := itemKey(source, row.ExternalID)
		if other, ok := stored[key]; ok {
			p.refuse("ingest.source_items", id, "item "+other+" has the same source and external id")
			continue
		}
		stored[key] = id
		row.ObservedAt, row.NextAttemptAt = *observed, *observed
		if record.Truthy(old["deferrable"]) {
			row.Priority = deferredItem
		}
		if reason := p.settle(&row, old, jobs); reason != "" {
			p.refuse("ingest.source_items", id, reason)
			continue
		}
		if row.Status == rows.ItemNew {
			row.NextAttemptAt = p.Now
		}
		p.itemAt[id] = len(p.items)
		p.items = append(p.items, plannedItem{row: row, fetched: true})
	}
	return nil
}

func externalID(old record.Record) string {
	if record.Str(old, "source_id") == webSource {
		return record.Str(old, "item_id")
	}
	return items.ExternalID(scalar(old, "external_id"))
}

func (p *plan) settle(row *rows.Item, old record.Record, jobs map[string]record.Record) (reason string) {
	if row.SourceID == webSource || record.Truthy(old["evidence_kind"]) {
		row.Status = rows.ItemEvidence
		return ""
	}
	relevance := record.Map(old, "relevance")
	decision := record.Str(relevance, "decision")
	score, scored := record.Float(relevance, "p_relevant")
	if !scored {
		score, scored = record.Float(old, "filter_score")
	}
	finished := !slices.Contains([]string{"", "PENDING", "RUNNING"}, record.Str(old, "extraction_status"))
	switch decision {
	case "", "PENDING":
		if !finished {
			p.unfinished(row, jobs["FILTER_ITEM:"+row.ItemID])
			return ""
		}
	case "SKIP":
		row.Status, row.Outcome = rows.ItemFilteredOut, ptr(newsdb.OutcomeBelowCutoff)
		if scored {
			row.Relevance, row.ScoredAt = &score, ptr(row.ObservedAt)
		}
		return ""
	case "ALWAYS":
		row.Relevance = ptr(1.0)
	case "SEND":
		row.Relevance = ptr(1.0)
		if scored {
			row.Relevance, row.ScoredAt = &score, ptr(row.ObservedAt)
		}
	default:
		return "unknown relevance decision " + decision
	}
	row.Route = routeOf(old)
	if !finished && (row.Route == nil || row.Route.Decision == "") {
		p.unfinished(row, jobs["ROUTE_ITEM:"+row.ItemID])
		return ""
	}
	return extracted(row, old)
}

func (p *plan) unfinished(row *rows.Item, job record.Record) {
	row.Status = rows.ItemNew
	class := errorName.FindString(record.Str(job, "last_error"))
	switch status := record.Str(job, "status"); {
	case status == "FAILED":
		row.Status, row.Outcome = rows.ItemFailed, ptr(cmpOr(class, status))
	case status == "EXPIRED":
		row.Status = rows.ItemExpired
		if class != "" {
			row.Outcome = &class
		}
	case job == nil && row.ObservedAt.Before(p.Now.Add(-jobsKept)):
		row.Status = rows.ItemExpired
		p.leave("ingest.source_items", row.ItemID, "it was never finished and no job continues it; it becomes EXPIRED")
	}
}

func extracted(row *rows.Item, old record.Record) (refused string) {
	state, reason := record.Str(old, "extraction_status"), record.Str(old, "extraction_reason")
	switch {
	case state == "" || state == "PENDING" || state == "RUNNING":
		row.Status = rows.ItemWithAgent
	case state == "DONE":
		row.Status = rows.ItemDone
		if record.Truthy(old["assessment_incomplete"]) {
			row.Outcome = ptr(newsdb.OutcomeAssessmentIncomplete)
		}
	case state == "FAILED" && reason == "AGENT_REMINDED":
		row.Status, row.Outcome = rows.ItemFailed, ptr(sessionFailed)
	case state == "FAILED":
		row.Status, row.Outcome = rows.ItemFailed, ptr(cmpOr(reason, agentIncomplete))
	case state == "SKIPPED" && reason == "NATIVE_TURN_COMPLETED_WITHOUT_OBSERVATION":
		row.Status, row.Outcome = rows.ItemFailed, ptr(agentIncomplete)
	case state == "SKIPPED":
		row.Status, row.Outcome = rows.ItemDone, ptr(newsdb.OutcomeNoEventPrefix+reason)
	default:
		return "unknown extraction_status " + state
	}
	return ""
}

func cmpOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func routeOf(old record.Record) *rows.Route {
	stored := record.Map(old, "route")
	attempt := int(number(old, "reanalysis_attempt"))
	if len(stored) == 0 && attempt == 0 {
		return nil
	}
	row := &rows.Route{
		Decision: record.Str(stored, "decision"), Basis: record.Str(stored, "basis"), EventID: record.Str(stored, "event_id"),
		Reanalysis: attempt,
	}
	scores := record.Map(old, "routing_scores")
	for _, id := range sortedKeys(scores) {
		if score, ok := record.Float(scores, id); ok {
			if row.Scores == nil {
				row.Scores = map[string]float64{}
			}
			row.Scores[id] = score
			row.Candidates = append(row.Candidates, id)
		}
	}
	return row
}

func fillItem(row rows.Item, old record.Record) rows.Item {
	row.Feed, row.URL = text(old, "feed"), text(old, "url")
	row.Title, row.Body = record.StrPtr(old, "title"), record.StrPtr(old, "text")
	row.ContentHash = text(old, "content_hash")
	if row.ContentHash != nil && row.Body == nil {
		row.Body = ptr("")
	}
	row.PublishedAt = moment(old, "published_at")
	name := record.Str(old, "published_at_precision")
	if name == "" {
		name = record.Str(old, "published_prec")
	}
	if row.PublishedAt != nil {
		row.PublishedPrecision = precision(name)
	}
	row.Meta = metaOf(old)
	return row
}

func metaOf(old record.Record) record.Record {
	meta := record.Record{}
	for _, name := range publicMeta {
		if value := old[name]; value != nil {
			meta[name] = value
		}
	}
	reason := record.Str(old, "published_prec_reason")
	if reason != "" {
		meta[items.MetaPublishedReason] = reason
	}
	if media := record.List(old, "media"); len(media) > 0 {
		meta[items.MetaMedia] = media
	}
	if cms := old["publisher_cms_identity"]; cms != nil {
		meta[items.MetaCMS] = cms
	}
	if record.Str(old, "source_id") == githubSource {
		if repository := githubRepository(record.Str(old, "feed")); repository != "" {
			meta[items.MetaRepository] = repository
		}
	}
	if assets := instrumentAssets(old); len(assets) > 0 {
		meta[items.MetaAssets] = assets
	}
	return meta
}

func githubRepository(feed string) string {
	parsed, err := url.Parse(feed)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if parsed.Scheme != "https" || parsed.Host != "github.com" || len(parts) < 3 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return pytext.CaseFold(parts[0] + "/" + parts[1])
}

func instrumentAssets(old record.Record) []string {
	if record.Str(old, "source_id") != exchangeSource {
		return nil
	}
	body, err := record.DecodeRecord([]byte(record.Str(old, "text")))
	if err != nil {
		return nil
	}
	changes := []any{body}
	if listed, ok := body["changes"].([]any); ok {
		changes = listed
	}
	pairs := map[string]bool{}
	for _, entry := range changes {
		change, _ := entry.(record.Record)
		for _, name := range []string{"before", "after"} {
			side := record.Map(change, name)
			if !record.Truthy(side["venue"]) {
				continue
			}
			venue := pytext.CaseFold(scalar(side, "venue"))
			if record.Truthy(side["base"]) {
				pairs[venue+"|"+pytext.CaseFold(scalar(side, "base"))] = true
			} else if record.Truthy(side["symbol"]) {
				pairs[venue+"|symbol:"+pytext.CaseFold(scalar(side, "symbol"))] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(pairs))
}

func needsPage(sourceID, kind string) bool {
	return slices.Contains(pageKinds, kind) || slices.Contains(pageSources, sourceID)
}

func (p *plan) planPendingEntries() error {
	stored := map[string]bool{}
	for _, item := range p.items {
		stored[itemKey(item.row.SourceID, item.row.ExternalID)] = true
	}
	for _, checkpoint := range p.old.checkpoints {
		source, position, ok := feedPosition(record.Str(checkpoint, storedKey))
		if !ok {
			continue
		}
		for _, batch := range records(checkpoint, "pending_batches") {
			for _, entry := range records(batch, "rows") {
				id := record.Str(entry, "item_id")
				if id == "" {
					p.leaveMany("ops.source_checkpoints", "a waiting entry of the old format has no item_id: the old service drops it too")
					continue
				}
				entry = maps.Clone(entry)
				entry["source_id"] = source
				row := rows.Item{
					ItemID: id, SourceID: source, ExternalID: externalID(entry), Status: rows.ItemNew, Priority: ordinaryItem,
					NextAttemptAt: p.Now,
				}
				key := itemKey(source, row.ExternalID)
				if stored[key] || p.item(id) != nil {
					p.leaveMany("ops.source_checkpoints", "a waiting entry is already stored as an item")
					continue
				}
				observed := firstMoment(entry, "observed_at")
				if observed == nil {
					observed = moment(batch, "acquired_at")
				}
				if observed == nil || row.ExternalID == "" {
					p.refuse("ops.source_checkpoints", id, "a waiting entry of feed "+source+":"+position+" has no time or no external id")
					continue
				}
				row.ObservedAt = *observed
				if entry["feed"] == nil {
					if feed, ok := p.feedKey(source, position); ok {
						entry["feed"] = feed
					}
				}
				fetched := !needsPage(source, record.Str(batch, "kind"))
				filled := fillItem(row, entry)
				filled.Body, filled.ContentHash = nil, nil
				if fetched {
					hash, err := items.ContentHash(entry)
					if err != nil {
						p.refuse("ops.source_checkpoints", id, "the text of a waiting entry is not text")
						continue
					}
					filled.Body, filled.ContentHash = ptr(record.Str(entry, "text")), &hash
				}
				stored[key] = true
				p.itemAt[id] = len(p.items)
				p.items = append(p.items, plannedItem{row: filled, content: entry, fetched: fetched})
			}
		}
	}
	return nil
}
