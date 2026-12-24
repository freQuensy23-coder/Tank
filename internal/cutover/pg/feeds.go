package pg

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	mostReads      = 50
	escalationTime = 2 * time.Hour
	majorTrigger   = "MAJOR"
)

var feedName = regexp.MustCompile(`^(S\d{2}):(\d+)$`)

func feedPosition(key string) (source, position string, ok bool) {
	found := feedName.FindStringSubmatch(key)
	if found == nil {
		return "", "", false
	}
	return found[1], found[2], true
}

func (p *plan) feedKey(source, position string) (string, bool) {
	index, err := strconv.Atoi(position)
	if err != nil {
		return "", false
	}
	for _, entry := range records(p.Sources, "sources") {
		if record.Str(entry, "source_id") != source {
			continue
		}
		feeds := records(entry, "feeds")
		if index >= len(feeds) {
			return "", false
		}
		key, err := newsdb.FeedKey(feeds[index])
		return key, err == nil
	}
	return "", false
}

func (p *plan) planFeeds() error {
	fast := map[string]time.Time{}
	for _, escalation := range p.old.escalations {
		expires := moment(escalation, "expires_at")
		if record.Str(escalation, "status") != "ACTIVE" || record.Str(escalation, "trigger") != majorTrigger ||
			expires == nil || !expires.After(p.Now) || moment(escalation, "cancelled_at") != nil {
			p.leaveMany("ops.source_escalations", "the escalation is over, or a milestone watch replaces it")
			continue
		}
		source, until := record.Str(escalation, "source_id"), *expires
		if latest := p.Now.Add(escalationTime); until.After(latest) {
			until = latest
		}
		if until.After(fast[source]) {
			fast[source] = until
		}
	}
	snapshots := map[string]record.Record{}
	for _, checkpoint := range p.old.checkpoints {
		if name, ok := strings.CutSuffix(record.Str(checkpoint, storedKey), ":instruments"); ok {
			snapshots[name] = checkpoint
		}
	}
	taken := map[string]string{}
	for _, checkpoint := range p.old.checkpoints {
		key := record.Str(checkpoint, storedKey)
		source, position, ok := feedPosition(key)
		if !ok {
			p.leaveMany("ops.source_checkpoints", "the row is not a feed position")
			continue
		}
		feed, ok := p.feedKey(source, position)
		if !ok {
			p.leave("ops.source_checkpoints", key, "sources.yaml has no feed at this position")
			continue
		}
		if other, ok := taken[itemKey(source, feed)]; ok {
			p.refuse("ops.source_checkpoints", key, "feed "+other+" has the same key in sources.yaml")
			continue
		}
		taken[itemKey(source, feed)] = key
		cursor, err := cursorOf(source, checkpoint, snapshots[key])
		if err != nil {
			return err
		}
		if skipped := len(record.List(checkpoint, "duplicate_ids")); skipped > 0 {
			p.leave("ops.source_checkpoints", key, strconv.Itoa(skipped)+
				" duplicate_ids: the next read stores each again as DUPLICATE of its original")
		}
		row := rows.Feed{
			SourceID: source, Feed: feed, Cursor: cursor, ReportedErrors: map[string]string{},
			LastPollAt: moment(checkpoint, "last_attempt_at"), LastOkAt: firstMoment(checkpoint, "last_success_at", "fetched_at"),
			LastError: errorText(checkpoint["error"]), RecentReads: recentReads(checkpoint),
		}
		if row.LastPollAt == nil {
			row.LastPollAt = row.LastOkAt
		}
		if until, ok := fast[source]; ok {
			row.FastUntil = &until
		}
		p.feeds = append(p.feeds, row)
	}
	return nil
}

func errorText(value any) *string {
	if !record.Truthy(value) {
		return nil
	}
	written, isText := value.(string)
	if !isText {
		if one, ok := value.(record.Record); ok {
			written = textOr(one, "type", textOr(one, "code", record.PyStr(value)))
		} else {
			written = record.PyStr(value)
		}
	}
	return &written
}

func recentReads(checkpoint record.Record) []bool {
	reads := []bool{}
	for _, entry := range record.List(checkpoint, "recent_reads") {
		if pair, ok := entry.([]any); ok && len(pair) == 2 {
			if good, ok := pair[1].(bool); ok {
				reads = append(reads, good)
			}
		}
	}
	return slices.Clone(reads[max(0, len(reads)-mostReads):])
}

func cursorOf(source string, checkpoint, snapshot record.Record) (json.RawMessage, error) {
	state := record.CloneRecord(checkpoint)
	if source == exchangeSource && len(snapshot) > 0 {
		for _, name := range []string{"instruments", "sha256", "payload_sha256"} {
			if value := snapshot[name]; value != nil {
				state[name] = value
			}
		}
	}
	for _, batch := range records(checkpoint, "pending_batches") {
		for name, value := range record.Map(batch, "coverage") {
			state[name] = value
		}
	}
	cursor := record.Record{}
	if boundary := state["discovery_checkpoint"]; boundary != nil {
		cursor["boundary"] = boundary
	}
	if proposals := record.List(state, "pending_proposals"); len(proposals) > 0 {
		cursor["pending_proposals"] = proposals
	}
	if accounts := record.Map(state, "account_cursors"); len(accounts) > 0 {
		cursor["accounts"] = accounts
	}
	if instruments := record.Map(state, "instruments"); source == exchangeSource && instruments != nil {
		hash := textOr(state, "sha256", record.Str(state, "payload_sha256"))
		cursor["sha256"], cursor["instruments"] = hash, instruments
	}
	return record.Dumps(cursor, record.CanonicalStyle)
}
