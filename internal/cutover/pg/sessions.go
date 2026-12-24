package pg

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	agentMessageJob  = "AGENT_MESSAGE"
	itemReminder     = "COMPLETION_REMINDER"
	eventReminder    = "ASSESSMENT_REMINDER"
	firstRevision    = 1
	questionPriority = 0
	eventPriority    = 1
	reminderLimit    = 3
	noAssessment     = "ASSESSMENT"
	retentionReason  = "RETENTION"
	replacedReason   = "A newer session of the event continues"
)

var sourceKinds = []string{string(contracts.NewItem), string(contracts.ItemAdded), itemReminder}

func (p *plan) waiting(job record.Record) bool {
	if record.Str(job, "status") != "QUEUED" {
		return false
	}
	expires := moment(job, "expires_at")
	return expires == nil || expires.After(p.Now)
}

func (p *plan) agentJobs() []record.Record {
	if p.toAgent != nil {
		return p.toAgent
	}
	waiting := []record.Record{}
	for _, job := range p.old.jobs {
		if record.Str(job, "type") == agentMessageJob && p.waiting(job) {
			waiting = append(waiting, job)
		}
	}
	slices.SortStableFunc(waiting, func(a, b record.Record) int {
		return cmp.Compare(instant(a, "created_at"), instant(b, "created_at"))
	})
	p.toAgent = waiting
	return waiting
}

func instant(r record.Record, key string) int64 {
	if at := moment(r, key); at != nil {
		return at.UnixMicro()
	}
	return 0
}

func latestOf(r record.Record, keys ...string) *time.Time {
	var latest *time.Time
	for _, key := range keys {
		if at := moment(r, key); at != nil && (latest == nil || at.After(*latest)) {
			latest = at
		}
	}
	return latest
}

func isScout(session record.Record) bool {
	return record.Truthy(session["proposal_id"]) || record.Truthy(session["replay_run_id"])
}

type lastRead struct {
	session string
	at      int64
}

func (p *plan) readBy(sessions []record.Record) map[string]lastRead {
	last := map[string]lastRead{}
	note := func(item, session string, at int64) {
		if known, ok := last[item]; item != "" && (!ok || at >= known.at) {
			last[item] = lastRead{session: session, at: at}
		}
	}
	for _, session := range sessions {
		id := record.Str(session, "session_id")
		opened := instant(session, "opened_at")
		note(record.Str(session, "item_id"), id, opened)
		note(record.Str(session, "opened_by_item"), id, opened)
		for _, message := range records(session, "message_log") {
			payload := record.Map(message, "payload")
			switch record.Str(payload, "kind") {
			case string(contracts.NewItem), string(contracts.ItemAdded):
				note(record.Str(payload, "item_id"), id, max(instant(message, "requested_at"), instant(message, "sent_at"), opened))
			}
		}
	}
	return last
}

func (p *plan) planSessions() error {
	var usable []record.Record
	for _, old := range p.old.sessions {
		if isScout(old) {
			p.leaveMany("ops.agent_sessions", "a scout or replay session")
			continue
		}
		usable = append(usable, old)
	}
	p.readers = p.readBy(usable)
	named := map[string]bool{}
	carded := map[string]bool{}
	for i := range p.items {
		item := &p.items[i].row
		if read, ok := p.readers[item.ItemID]; ok && item.Status != rows.ItemNew {
			named[read.session], item.SessionID = true, &read.session
		}
	}
	for _, card := range p.cards {
		carded[card.row.EventID] = true
		if card.row.SessionID != nil {
			named[*card.row.SessionID] = true
		}
	}
	for _, question := range p.old.questions {
		named[record.Str(question, "session_id")] = true
	}
	for _, message := range p.old.incoming {
		named[record.Str(message, "session_id")] = true
	}
	for _, job := range p.agentJobs() {
		named[record.Str(record.Map(job, "payload"), "session_id")] = true
	}
	for _, old := range usable {
		id, eventID := record.Str(old, "session_id"), record.Str(old, "event_id")
		open := record.Str(old, "status") == string(rows.SessionOpen)
		if !named[id] && !carded[eventID] && (!open || p.event(eventID) == nil) {
			p.leaveMany("ops.agent_sessions", "no item, card or question names the session")
			continue
		}
		row, reason := sessionRow(old)
		if reason != "" {
			p.refuse("ops.agent_sessions", id, reason)
			continue
		}
		if row.EventID != nil {
			if known := p.event(*row.EventID); known == nil {
				p.leave("ops.agent_sessions", id, "its event "+*row.EventID+" does not exist; the session is kept without it")
				row.EventID = nil
			} else if row.Status == rows.SessionOpen {
				if survivor := p.survivor(*row.EventID); survivor != nil {
					row.EventID = ptr(survivor.EventID)
				}
			}
		}
		p.sessionAt[id] = len(p.sessions)
		p.sessions = append(p.sessions, row)
	}
	p.keepNewest()
	for i := range p.items {
		if id := p.items[i].row.SessionID; id != nil && p.session(*id) == nil {
			p.items[i].row.SessionID = nil
		}
	}
	return nil
}

func sessionRow(old record.Record) (row rows.Session, reason string) {
	opened := firstMoment(old, "opened_at", "created_at")
	if opened == nil {
		return row, "opened_at is missing"
	}
	row = rows.Session{
		SessionID: record.Str(old, "session_id"), EventID: text(old, "event_id"), OpenedAt: *opened, LastInputAt: *opened,
		RemindersSent: int16(number(old, "completion_reminders_sent")), SheetRevisions: map[string]int32{},
		Model: textOr(old, "model_id", unknown), PromptVersion: textOr(old, "prompt_version", unknown),
	}
	if at := latestOf(old, "last_message_at", "last_item_at"); at != nil && at.After(row.LastInputAt) {
		row.LastInputAt = *at
	}
	cause, _ := record.Path(old, "terminal_failure", "error", "type").(string)
	switch status := record.Str(old, "status"); status {
	case "OPEN":
		row.Status = rows.SessionOpen
		return row, ""
	case "ENDED":
		row.Status, row.StatusReason = rows.SessionClosed, ptr(cmp.Or(cause, retentionReason))
	case "FAILED":
		row.Status, row.StatusReason = rows.SessionFailed, ptr(cmp.Or(cause, sessionFailed))
	default:
		return row, "unknown status " + status
	}
	row.ClosedAt = firstMoment(old, "ended_at", "failed_at", "archived_at")
	if row.ClosedAt == nil {
		row.ClosedAt = &row.LastInputAt
	}
	return row, ""
}

func (p *plan) keepNewest() {
	for i := range p.sessions {
		session := &p.sessions[i]
		if session.Status != rows.SessionOpen || session.EventID == nil {
			continue
		}
		other := p.session(p.openFor[*session.EventID])
		if other == nil {
			p.openFor[*session.EventID] = session.SessionID
			continue
		}
		newer, older := session, other
		if cmp.Or(session.OpenedAt.Compare(other.OpenedAt), strings.Compare(session.SessionID, other.SessionID)) < 0 {
			newer, older = other, session
		}
		older.Status, older.StatusReason, older.ClosedAt = rows.SessionFailed, ptr(replacedReason), ptr(p.Now)
		p.replaced[older.SessionID] = newer.SessionID
		p.openFor[*session.EventID] = newer.SessionID
		p.leave("ops.agent_sessions", older.SessionID, "session "+newer.SessionID+" of the same event stays open; this one becomes FAILED")
	}
}

func (p *plan) openSession(sessionID, eventID, itemID string, at time.Time) *rows.Session {
	for next, moved := p.replaced[sessionID]; moved; next, moved = p.replaced[sessionID] {
		sessionID = next
	}
	if session := p.session(sessionID); session != nil && session.Status == rows.SessionOpen {
		return session
	}
	event := p.survivor(eventID)
	subject := itemID
	if event != nil {
		if session := p.session(p.openFor[event.EventID]); session != nil {
			return session
		}
		subject = event.EventID
	}
	id := derivedID(rows.PrefixSession, subject)
	if session := p.session(id); session != nil {
		return session
	}
	row := rows.Session{
		SessionID: id, Status: rows.SessionOpen, OpenedAt: at, LastInputAt: at, SheetRevisions: map[string]int32{},
		Model: unknown, PromptVersion: unknown,
	}
	if event != nil {
		row.EventID = ptr(event.EventID)
		p.openFor[event.EventID] = id
	}
	p.sessionAt[id] = len(p.sessions)
	p.sessions = append(p.sessions, row)
	return p.session(id)
}

func (p *plan) post(session *rows.Session, key string, priority int16, at time.Time, payload any) *plannedInput {
	if at.After(session.LastInputAt) {
		session.LastInputAt = at
	}
	for i := range p.inputs {
		if in := &p.inputs[i]; in.row.SessionID == session.SessionID && *in.row.DedupKey == key {
			return nil
		}
	}
	p.inputs = append(p.inputs, plannedInput{
		row: rows.Message{
			SessionID: session.SessionID, Kind: rows.MessageInput, DedupKey: &key, Priority: priority, CreatedAt: at,
		},
		payload: payload,
	})
	return &p.inputs[len(p.inputs)-1]
}

func (p *plan) planInputs() error {
	merged := map[string]bool{}
	for _, job := range p.agentJobs() {
		payload := record.Map(job, "payload")
		idem := record.Str(job, "idem_key")
		at := moment(job, "created_at")
		if at == nil {
			at = &p.Now
		}
		kind := record.Str(payload, "kind")
		switch {
		case strings.HasPrefix(idem, "merge:"):
			if event := record.Str(payload, "event_id"); !merged[event] {
				merged[event] = true
				p.mergeInputs(event)
			}
		case kind == string(contracts.NewItem) || kind == string(contracts.ItemAdded):
			p.itemInput(job, payload, *at)
		case kind == string(contracts.UserQuestion):
			continue
		case kind == itemReminder || kind == eventReminder:
			p.reminderInput(job, payload, *at)
		default:
			p.eventInput(job, payload, *at)
		}
	}
	return nil
}

func (p *plan) itemInput(job, payload record.Record, at time.Time) {
	id := record.Str(payload, "item_id")
	item := p.item(id)
	if item == nil {
		p.refuse("ops.jobs", record.Str(job, "job_id"), "item "+id+" does not exist")
		return
	}
	if item.row.Status != rows.ItemWithAgent {
		p.leave("ops.jobs", record.Str(job, "job_id"), "item "+id+" does not wait for the agent: "+string(item.row.Status))
		return
	}
	eventID := record.Str(payload, "event_id")
	kind := string(contracts.NewItem)
	if survivor := p.survivor(eventID); survivor != nil {
		eventID, kind = survivor.EventID, string(contracts.ItemAdded)
	} else {
		eventID = ""
	}
	session := p.openSession(record.Str(payload, "session_id"), eventID, id, at)
	attempt := int(number(payload, "reanalysis_attempt"))
	p.post(session, contracts.KeyItem(id, attempt), item.row.Priority, at, rows.ItemPayload{
		Kind: kind, ItemID: id, EventID: eventID, ReanalysisAttempt: attempt,
	})
	item.row.SessionID = ptr(session.SessionID)
	p.told[id] = true
}

func (p *plan) mergeInputs(eventID string) {
	event := p.survivor(eventID)
	if event == nil {
		p.refuse("ops.jobs", "merge of "+eventID, "the event does not exist")
		return
	}
	var absorbed []string
	for _, other := range p.events {
		if other.MergedInto != nil && *other.MergedInto == eventID {
			absorbed = append(absorbed, other.EventID)
		}
	}
	slices.Sort(absorbed)
	payloads := map[string]*rows.MergePayload{}
	firsts := map[string]time.Time{}
	sessionID := ""
	for _, job := range p.agentJobs() {
		payload := record.Map(job, "payload")
		reading, isMerge := strings.CutPrefix(record.Str(job, "idem_key"), "merge:")
		if !isMerge || record.Str(payload, "event_id") != eventID {
			continue
		}
		from := eventID
		if len(absorbed) > 0 {
			from = absorbed[len(absorbed)-1]
		}
		if len(absorbed) > 1 {
			if known := p.absorbedBy(record.Str(payload, "item_id"), absorbed); known != "" {
				from = known
			} else {
				p.leave("ops.jobs", record.Str(job, "job_id"), "several events were merged; the reading is announced as one of "+from)
			}
		}
		if payloads[from] == nil {
			payloads[from] = &rows.MergePayload{
				Kind: string(contracts.ItemAdded), EventID: event.EventID, AbsorbedEventID: from, ItemIDs: []string{}, ReadingIDs: []string{},
			}
			firsts[from] = p.Now
			if at := moment(job, "created_at"); at != nil {
				firsts[from] = *at
			}
		}
		sessionID = record.Str(payload, "session_id")
		into := payloads[from]
		into.ReadingIDs = append(into.ReadingIDs, reading)
		if item := record.Str(payload, "item_id"); !slices.Contains(into.ItemIDs, item) {
			into.ItemIDs = append(into.ItemIDs, item)
		}
	}
	for _, from := range sortedKeys(payloads) {
		session := p.openSession(sessionID, event.EventID, "", firsts[from])
		p.post(session, contracts.KeyMerge(from), eventPriority, firsts[from], *payloads[from])
		for _, id := range payloads[from].ItemIDs {
			if item := p.item(id); item != nil && item.row.Status == rows.ItemWithAgent && !p.told[id] {
				item.row.SessionID = ptr(session.SessionID)
				p.told[id] = true
			}
		}
	}
}

func (p *plan) absorbedBy(itemID string, absorbed []string) string {
	item := p.item(itemID)
	if item == nil {
		return ""
	}
	if item.row.Route != nil && slices.Contains(absorbed, item.row.Route.EventID) {
		return item.row.Route.EventID
	}
	for _, old := range p.old.sessions {
		if id := record.Str(old, "event_id"); slices.Contains(absorbed, id) && p.readsItem(old, itemID) {
			return id
		}
	}
	return ""
}

func (p *plan) readsItem(session record.Record, itemID string) bool {
	return p.readBy([]record.Record{session})[itemID].session != ""
}

func (p *plan) eventInput(job, payload record.Record, at time.Time) {
	id, eventID := record.Str(job, "job_id"), record.Str(payload, "event_id")
	event := p.survivor(eventID)
	if event == nil {
		p.refuse("ops.jobs", id, "event "+eventID+" does not exist")
		return
	}
	content := without(payload)
	content["event_id"] = event.EventID
	var key string
	switch kind := record.Str(payload, "kind"); kind {
	case string(contracts.ConditionFired):
		condition := record.Map(payload, "condition")
		watch := textOr(condition, "cond_id", lastPart(record.Str(job, "idem_key")))
		content["watch_id"], content["condition"] = watch, without(condition)
		if content["token_id"] == nil {
			content["token_id"] = condition["token_id"]
		}
		key = contracts.KeyWatch(watch)
	case string(contracts.CallExpired):
		call := record.Map(payload, "call")
		content["call"] = without(call)
		key = contracts.KeyCallExpired(textOr(call, "call_id", lastPart(record.Str(job, "idem_key"))))
	case string(contracts.Milestone):
		watch, missed, reason := p.toldMilestone(event, job, payload, at)
		if reason != "" {
			p.refuse("ops.jobs", id, reason)
			return
		}
		key = contracts.KeyWatch(watch.WatchID)
		if missed {
			key = contracts.KeyWatchMissed(watch.WatchID)
		}
		content["watch_id"], content["milestone"] = watch.WatchID, watch.Text
		if _, given := content["outcome"]; !given {
			content["outcome"] = nil
		}
		for _, name := range []string{"quotes", "evidence"} {
			if content[name] == nil {
				content[name] = []any{}
			}
		}
	default:
		p.refuse("ops.jobs", id, "unknown message kind "+kind)
		return
	}
	session := p.openSession(record.Str(payload, "session_id"), event.EventID, "", at)
	p.post(session, key, eventPriority, at, content)
}

func lastPart(key string) string { return key[strings.LastIndex(key, ":")+1:] }

func (p *plan) toldMilestone(event *rows.Event, job, payload record.Record, at time.Time) (watch rows.Watch, missed bool, reason string) {
	old, isRecord := payload["milestone"].(record.Record)
	if !isRecord {
		old = record.Record{"kind": scalar(payload, "milestone")}
		prefix := record.Str(payload, "event_id") + ":" + milestoneKind + ":" + scalar(payload, "milestone") + ":"
		if due, ok := strings.CutPrefix(record.Str(job, "idem_key"), prefix); ok {
			old["due_at"] = due
		}
	}
	due := moment(old, "due_at")
	if due == nil {
		return watch, false, "the milestone " + milestoneName(old) + " has no time"
	}
	id := milestoneID(event.EventID, milestoneName(old), *due)
	for _, known := range p.watches {
		if known.WatchID == id {
			return known, isRecord, ""
		}
	}
	watch = p.milestone(event, old, *due)
	watch.FiredAt = &at
	switch {
	case !isRecord && payload["outcome"] != nil:
		watch.Status, watch.ConsumedAt = rows.WatchConfirmed, &at
	default:
		watch.Status = rows.WatchExpired
	}
	p.watches = append(p.watches, watch)
	return watch, isRecord, ""
}

func (p *plan) unassessed(eventID string) *rows.Event {
	event := p.survivor(eventID)
	if event == nil || event.Class != nil || event.Lifecycle != rows.LifecycleOpen {
		return nil
	}
	return event
}

func (p *plan) remindOfAssessment(sessionID string, at time.Time, reminder rows.ReminderPayload) {
	session := p.openSession(sessionID, reminder.EventID, "", at)
	reminder.Kind, reminder.SessionID, reminder.Missing = string(contracts.CompletionReminder), session.SessionID, noAssessment
	session.RemindersSent = max(session.RemindersSent, int16(reminder.Reminder))
	p.post(session, contracts.KeyReminder(reminder.Reminder), eventPriority, at, reminder)
}

func (p *plan) assessCutTurns() {
	busy := map[string]bool{}
	for _, input := range p.inputs {
		busy[input.row.SessionID] = true
	}
	for _, item := range p.items {
		if item.row.Status == rows.ItemWithAgent && item.row.SessionID != nil {
			busy[cmp.Or(p.replaced[*item.row.SessionID], *item.row.SessionID)] = true
		}
	}
	for _, old := range p.old.sessions {
		session := p.session(record.Str(old, "session_id"))
		if session == nil || session.Status != rows.SessionOpen || session.EventID == nil || busy[session.SessionID] ||
			session.RemindersSent >= reminderLimit {
			continue
		}
		event := p.unassessed(*session.EventID)
		if event == nil {
			continue
		}
		var cut record.Record
		for _, message := range records(old, "message_log") {
			payload := record.Map(message, "payload")
			if slices.Contains(sourceKinds, record.Str(payload, "kind")) && record.Str(payload, "item_id") != "" &&
				!record.Truthy(message["completion_checked"]) {
				cut = payload
			}
		}
		if cut == nil {
			continue
		}
		p.remindOfAssessment(session.SessionID, p.Now, rows.ReminderPayload{
			ItemID: record.Str(cut, "item_id"), EventID: event.EventID,
			RemindedKind: textOr(cut, "reminded_kind", record.Str(cut, "kind")),
			Attempt:      1, Reminder: int(session.RemindersSent) + 1, ReminderLimit: reminderLimit,
		})
	}
}

func (p *plan) reminderInput(job, payload record.Record, at time.Time) {
	if record.Str(payload, "missing") == noAssessment {
		event := p.unassessed(record.Str(payload, "event_id"))
		if event == nil {
			p.leave("ops.jobs", record.Str(job, "job_id"), "the event of the reminder needs no assessment")
			return
		}
		p.remindOfAssessment(record.Str(payload, "session_id"), at, rows.ReminderPayload{
			ItemID: record.Str(payload, "item_id"), EventID: event.EventID,
			RemindedKind: textOr(payload, "reminded_kind", string(contracts.NewItem)),
			Attempt:      int(max(number(payload, "attempt"), 1)), Reminder: int(max(number(payload, "reminder"), 1)),
			ReminderLimit: int(max(number(payload, "reminder_limit"), 1)),
		})
		return
	}
	session := p.session(record.Str(payload, "session_id"))
	if session == nil || !p.Imported[session.SessionID] || session.Status != rows.SessionOpen {
		p.leaveMany("ops.jobs", "a reminder of a conversation that is not imported: its item starts again")
		return
	}
	reminder := rows.ReminderPayload{
		Kind: string(contracts.CompletionReminder), SessionID: session.SessionID, ItemID: record.Str(payload, "item_id"),
		EventID: record.Str(payload, "event_id"), RemindedKind: textOr(payload, "reminded_kind", string(contracts.NewItem)),
		Attempt: int(max(number(payload, "attempt"), 1)), Reminder: int(max(number(payload, "reminder"), 1)),
		ReminderLimit: int(max(number(payload, "reminder_limit"), 1)), Missing: record.Str(payload, "missing"),
	}
	session.RemindersSent = max(session.RemindersSent, int16(reminder.Reminder))
	p.post(session, contracts.KeyReminder(reminder.Reminder), eventPriority, at, reminder)
	if item := p.item(reminder.ItemID); item != nil && item.row.Status == rows.ItemWithAgent {
		item.row.SessionID = ptr(session.SessionID)
		p.told[reminder.ItemID] = true
	}
}

func (p *plan) settleItems() error {
	p.assessCutTurns()
	ended := itemJobs(p.old.jobs)
	for i := range p.items {
		item := &p.items[i].row
		if item.Status != rows.ItemWithAgent || p.told[item.ItemID] {
			continue
		}
		read, wasRead := p.readers[item.ItemID]
		if job := ended[agentMessageJob+":"+item.ItemID]; !wasRead || job != nil && instant(job, "created_at") > read.at {
			if p.unfinished(item, job); item.Status != rows.ItemNew {
				item.SessionID = nil
				continue
			}
		}
		if item.SessionID != nil {
			id := *item.SessionID
			if next, ok := p.replaced[id]; ok {
				id = next
			}
			if session := p.session(id); session != nil && session.Status == rows.SessionOpen && p.Imported[id] {
				session.RemindersSent++
				n := int(session.RemindersSent)
				p.post(session, contracts.KeyReminder(n), eventPriority, p.Now, rows.ReminderPayload{
					Kind: string(contracts.CompletionReminder), SessionID: id, ItemID: item.ItemID,
					RemindedKind: string(contracts.NewItem), Attempt: 1, Reminder: n, ReminderLimit: max(reminderLimit, n),
				})
				item.SessionID = &id
				continue
			}
		}
		item.Status, item.SessionID, item.Outcome, item.NextAttemptAt = rows.ItemNew, nil, nil, p.Now
		if item.Route != nil && item.Route.Reanalysis > 0 {
			item.Route = &rows.Route{Reanalysis: item.Route.Reanalysis}
		} else {
			item.Route = nil
		}
	}
	for i := range p.items {
		if item := &p.items[i].row; item.Status == rows.ItemNew {
			item.SessionID = nil
		}
	}
	for i := range p.sessions {
		if session := &p.sessions[i]; session.Status == rows.SessionOpen {
			for _, sheet := range p.old.sheets {
				session.SheetRevisions[record.Str(sheet, "token_id")] = firstRevision
			}
		}
	}
	return nil
}
