package pg

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	backJobsSQL = `SELECT j.storage_key, j.type, j.document, n.kind, n.subject_id
FROM ops.jobs j LEFT JOIN out.ops_notices n ON n.notice_id = j.document #>> '{payload,notice_id}'
WHERE j.status IN ('QUEUED', 'RUNNING') AND (j.type IN ('DELIVER', 'TELEGRAM_ANSWER')
  OR j.type = 'AGENT_MESSAGE' AND j.document #>> '{payload,kind}' = 'USER_QUESTION')
ORDER BY j.storage_key COLLATE "C" FOR UPDATE OF j`

	backMessagesSQL = `SELECT id, direction, kind, dedup_key, chat_id, message_id, reply_to, event_id, card_version, item_id,
  session_id, sheet_id, content, status, wanted_rev, sent_rev, attempts, next_attempt_at, error, created_at, sent_at
FROM tank.telegram_messages ORDER BY id`

	jobDoneSQL = `UPDATE ops.jobs SET status = 'DONE', document = document || @patch::jsonb, finished_at = @now::timestamptz,
  finished_at_prec = @patch::jsonb ->> 'finished_at_prec', finished_at_prec_reason = NULL
WHERE storage_key = @key AND status IN ('QUEUED', 'RUNNING')`

	deliverySQL = `INSERT INTO out.deliveries (storage_key, document, immutable, alert_id, version, channel, attempt, at, at_prec,
  at_prec_reason, status, message_ref)
SELECT @key, @document::jsonb, true, r.alert_id, r.version, r.channel, r.attempt, r.at, r.at_prec, r.at_prec_reason, r.status,
  r.message_ref
FROM jsonb_populate_record(NULL::"out".deliveries, @document::jsonb) r
WHERE NOT EXISTS (SELECT 1 FROM out.deliveries d WHERE d.storage_key = @key)`

	opsCardSQL = `INSERT INTO out.ops_cards AS c (storage_key, document, item_id, chat_id, message_ref)
SELECT @key, @document::jsonb, r.item_id, r.chat_id, r.message_ref FROM jsonb_populate_record(NULL::"out".ops_cards, @document::jsonb) r
WHERE EXISTS (SELECT 1 FROM ingest.source_items i WHERE i.storage_key = r.item_id)
ON CONFLICT (chat_id, item_id) DO UPDATE SET document = c.document || excluded.document, message_ref = excluded.message_ref
WHERE c.message_ref IS NULL`

	incomingSQL = `UPDATE ops.telegram_messages SET status = @patch::jsonb ->> 'status', document = document || @patch::jsonb
WHERE storage_key = @key AND status = 'RECEIVED'`

	questionSQL = `UPDATE out.user_questions SET status = @patch::jsonb ->> 'status', document = document || @patch::jsonb WHERE storage_key = @key`

	ignoredStatus = "IGNORED"
	settledByGo   = "SETTLED_AFTER_CUTOVER"
	deliveredRow  = "DELIVERED"
)

type Returned struct {
	JobsDone      int       `json:"jobs_done"`
	Deliveries    int       `json:"deliveries"`
	OpsCards      int       `json:"ops_cards"`
	Incoming      int       `json:"incoming"`
	Questions     int       `json:"questions"`
	OpenCalls     []Finding `json:"open_calls"`
	ClosedCalls   []Finding `json:"closed_calls"`
	Cards         []Finding `json:"cards"`
	Events        []Finding `json:"events"`
	Unanswered    []Finding `json:"unanswered"`
	DecidedSheets []Finding `json:"decided_sheets"`
}

type returner struct {
	*Converter
	plan    *plan
	tx      store.Tx
	at      time.Time
	byKey   map[string]rows.TelegramMessage
	answers map[int64][]rows.TelegramMessage
	planned map[string]rows.TelegramMessage
	sheets  map[string]int64
	asked   map[string]string
	result  Returned
}

func (c *Converter) Back(ctx context.Context, at time.Time) (Returned, error) {
	var result Returned
	err := c.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		p, err := c.plan(ctx, tx)
		if err != nil {
			return err
		}
		r := &returner{
			Converter: c, plan: p, tx: tx, at: at, byKey: map[string]rows.TelegramMessage{},
			answers: map[int64][]rows.TelegramMessage{}, planned: map[string]rows.TelegramMessage{}, sheets: map[string]int64{},
			asked: map[string]string{},
			result: Returned{
				OpenCalls: []Finding{}, ClosedCalls: []Finding{}, Cards: []Finding{}, Events: []Finding{}, Unanswered: []Finding{},
				DecidedSheets: []Finding{},
			},
		}
		for _, step := range []func(context.Context) error{
			r.load, r.settleJobs, r.settleCards, r.settleOpsCards, r.settleIncoming, r.settleQuestions, r.listCalls, r.listCards, r.listEvents,
			r.listSheets, func(ctx context.Context) error { return c.stop("back") },
		} {
			if err := step(ctx); err != nil {
				return err
			}
		}
		result = r.result
		return nil
	})
	return result, err
}

func (r *returner) load(ctx context.Context) error {
	found, err := store.Collect[rows.TelegramMessage](ctx, r.tx, backMessagesSQL, nil)
	if err != nil {
		return err
	}
	for _, message := range found {
		r.byKey[message.DedupKey] = message
		if message.Kind != rows.TelegramAnswer {
			continue
		}
		content, err := record.DecodeRecord(message.Content)
		if err != nil {
			return err
		}
		id := number(content, "question")
		r.answers[id] = append(r.answers[id], message)
	}
	for _, message := range r.plan.messages {
		r.planned[message.key] = message.row
		if message.row.Direction != rows.In {
			continue
		}
		id, err := questionID(strconv.FormatInt(message.row.ChatID, 10), *message.row.MessageID)
		if _, known := r.asked[id]; err == nil && !known {
			r.asked[id] = message.key
		}
	}
	ids, err := store.Collect[int64](ctx, r.tx, `SELECT sheet_id FROM tank.token_sheets ORDER BY sheet_id LIMIT @n`,
		pgx.NamedArgs{"n": len(r.plan.sheets)})
	if err != nil {
		return err
	}
	for i, id := range ids {
		if proposal := r.plan.sheets[i].proposalID; proposal != "" {
			r.sheets[proposal] = id
		}
	}
	return nil
}

func isSettled(message rows.TelegramMessage) bool {
	return message.Status == rows.TelegramSent || message.Status == rows.TelegramSuperseded || message.Status == rows.TelegramFailed
}

func (r *returner) incoming(questionKey string) (rows.TelegramMessage, bool) {
	stored, ok := r.byKey[r.asked[questionKey]]
	return stored, ok
}

func (r *returner) answered(incoming rows.TelegramMessage) bool {
	for _, answer := range r.answers[incoming.ID] {
		part := strings.TrimPrefix(answer.DedupKey, "answer:"+strconv.FormatInt(incoming.ID, 10)+":")
		before, planned := r.planned["answer:"+incoming.DedupKey+":"+part]
		if isSettled(answer) && (!planned || !isSettled(before)) {
			return true
		}
	}
	return false
}

type backJob struct {
	StorageKey string
	Type       string
	Document   record.Record
	Kind       *string
	SubjectID  *string
}

func (r *returner) settledJob(job backJob) bool {
	payload := record.Map(job.Document, "payload")
	if id := record.Str(payload, "question_id"); id != "" {
		incoming, ok := r.incoming(id)
		return ok && r.answered(incoming)
	}
	if alert := record.Str(payload, "alert_id"); alert != "" {
		at, ok := r.plan.cardAt[cardKey(alert, number(payload, "version"))]
		if !ok {
			return false
		}
		card := r.plan.cards[at].row
		message, ok := r.byKey[rows.TelegramKeyCard(card.EventID, card.Version)]
		return ok && isSettled(message)
	}
	switch textValue(job.Kind) {
	case "ITEM_PROGRESS":
		message, ok := r.byKey[rows.TelegramKeyItem(textValue(job.SubjectID))]
		before := r.planned[rows.TelegramKeyItem(textValue(job.SubjectID))]
		return ok && isSettled(message) && (before.Status != rows.TelegramSent || message.SentRev > before.SentRev)
	case "TOKEN_CONTEXT_PROPOSAL":
		message, ok := r.byKey[rows.TelegramKeySheet(r.sheets[textValue(job.SubjectID)])]
		return ok && isSettled(message)
	}
	message, ok := r.notice(record.Str(payload, "notice_id"))
	return ok && isSettled(message)
}

func (r *returner) notice(id string) (rows.TelegramMessage, bool) {
	for _, notice := range r.plan.old.notices {
		if record.Str(notice, "notice_id") != id {
			continue
		}
		row, owner, reason := noticeRow(notice)
		if reason != "" {
			return row, false
		}
		if owner != "" {
			for _, card := range r.plan.cards {
				if strings.ReplaceAll(card.key, ":", "_") == owner {
					sent := r.byKey[rows.TelegramKeyCard(card.row.EventID, card.row.Version)]
					row.DedupKey = rows.TelegramKeyDeliveryFailed(sent.ID)
				}
			}
		}
		message, ok := r.byKey[row.DedupKey]
		return message, ok
	}
	return rows.TelegramMessage{}, false
}

func (r *returner) settleJobs(ctx context.Context) error {
	jobs, err := store.Collect[backJob](ctx, r.tx, backJobsSQL, nil)
	if err != nil {
		return err
	}
	patch := timeprec.CollectionClock(r.at).Fields("finished_at")
	patch["status"] = "DONE"
	for _, job := range jobs {
		if !r.settledJob(job) {
			continue
		}
		changed, err := store.Affected(ctx, r.tx, jobDoneSQL, pgx.NamedArgs{"key": job.StorageKey, "patch": patch, "now": r.at})
		if err != nil {
			return err
		}
		r.result.JobsDone += int(changed)
	}
	return nil
}

func sentDelivery(alert record.Record, version int64, message rows.TelegramMessage) (record.Record, error) {
	sent := timeprec.CollectionClock(message.CreatedAt)
	if message.SentAt != nil {
		sent = timeprec.CollectionClock(*message.SentAt)
	}
	row := record.Record{
		"alert_id": record.Str(alert, "alert_id"), "version": version, "channel": alertsChannel,
		"attempt": int64(message.Attempts) + 1, "status": statusSent, "message_ref": strconv.FormatInt(*message.MessageID, 10),
		"chat_id": strconv.FormatInt(message.ChatID, 10), "telegram_date": nil, "request_reply_to_message_ref": nil,
		"response_reply_to_message_ref": nil,
	}
	if message.ReplyTo != nil {
		reply := strconv.FormatInt(*message.ReplyTo, 10)
		row["request_reply_to_message_ref"], row["response_reply_to_message_ref"] = reply, reply
	}
	for _, field := range []string{"generated_at", "delivery_not_before"} {
		if _, given := alert[field]; !given {
			continue
		}
		stamp, err := timeprec.Propagate(alert, field, timeprec.PropagateOptions{})
		if err != nil {
			return nil, err
		}
		stamp.Into(row, field)
	}
	for _, field := range []string{"at", "attempted_at", "sent_at"} {
		sent.Into(row, field)
	}
	return row, nil
}

func (r *returner) settleCards(ctx context.Context) error {
	alerts := map[string]record.Record{}
	for _, old := range r.plan.old.alerts {
		alerts[cardKey(record.Str(old, "alert_id"), number(old, "version"))] = old
	}
	for _, card := range r.plan.cards {
		key := rows.TelegramKeyCard(card.row.EventID, card.row.Version)
		message := r.byKey[key]
		if message.Status != rows.TelegramSent || r.planned[key].Status == rows.TelegramSent {
			continue
		}
		document, err := sentDelivery(alerts[card.key], int64(card.row.Version), message)
		if err != nil {
			return err
		}
		added, err := store.Affected(ctx, r.tx, deliverySQL, pgx.NamedArgs{"key": derivedID("DLV-", card.key), "document": document})
		if err != nil {
			return err
		}
		r.result.Deliveries += int(added)
	}
	return nil
}

func (r *returner) settleOpsCards(ctx context.Context) error {
	for _, key := range sortedKeys(r.byKey) {
		message := r.byKey[key]
		if message.Kind != rows.TelegramItem || message.MessageID == nil || r.planned[key].MessageID != nil {
			continue
		}
		place := record.Record{"item_id": *message.ItemID, "chat_id": strconv.FormatInt(message.ChatID, 10)}
		id, err := record.SHA256(place)
		if err != nil {
			return err
		}
		sent := message.CreatedAt
		if message.SentAt != nil {
			sent = *message.SentAt
		}
		place["message_ref"], place["delivery_status"] = strconv.FormatInt(*message.MessageID, 10), statusSent
		timeprec.CollectionClock(sent).Into(place, "updated_at")
		added, err := store.Affected(ctx, r.tx, opsCardSQL, pgx.NamedArgs{"key": id, "document": place})
		if err != nil {
			return err
		}
		r.result.OpsCards += int(added)
	}
	return nil
}

func (r *returner) settleIncoming(ctx context.Context) error {
	patch := timeprec.CollectionClock(r.at).Fields("handled_at")
	patch["status"], patch["reason"] = ignoredStatus, settledByGo
	for _, old := range r.plan.old.incoming {
		if record.Str(old, "status") != "RECEIVED" {
			continue
		}
		chat, id := r.plan.chat(record.Str(old, "chat_id")), number(old, "message_id")
		message, ok := r.byKey[incomingKey(chat, id)]
		if !ok || message.Status == rows.TelegramNew {
			continue
		}
		changed, err := store.Affected(ctx, r.tx, incomingSQL, pgx.NamedArgs{
			"key": record.Str(old, "chat_id") + ":" + strconv.FormatInt(id, 10), "patch": patch,
		})
		if err != nil {
			return err
		}
		r.result.Incoming += int(changed)
	}
	for _, key := range sortedKeys(r.byKey) {
		message := r.byKey[key]
		if message.Direction == rows.In && message.Status != rows.TelegramRefused && !isPromptOrOld(r, key) && len(r.answers[message.ID]) == 0 {
			r.result.Unanswered = append(r.result.Unanswered, Finding{
				Table: "telegram_messages", ID: key, Reason: "it was received after the cutover or taken by the new version, and has no answer",
			})
		}
	}
	return nil
}

func isPromptOrOld(r *returner, key string) bool {
	before, known := r.planned[key]
	if !known {
		return false
	}
	if before.Status == rows.TelegramNew {
		return r.byKey[key].Status == rows.TelegramNew
	}
	return true
}

func (r *returner) settleQuestions(ctx context.Context) error {
	for _, old := range r.plan.old.questions {
		id := record.Str(old, "question_id")
		incoming, ok := r.incoming(id)
		if !ok || !r.answered(incoming) {
			continue
		}
		patch := timeprec.CollectionClock(r.at).Fields("delivered_at")
		patch["status"] = deliveredRow
		if record.Str(old, "answer_status") == "" {
			var whole []string
			for _, answer := range r.answers[incoming.ID] {
				content, err := record.DecodeRecord(answer.Content)
				if err != nil {
					return err
				}
				whole = append(whole, record.Str(content, "text"))
			}
			timeprec.CollectionClock(r.at).Into(patch, "answered_at")
			patch["answer_status"], patch["answer_text"] = answered, strings.Join(whole, "\n")
		}
		changed, err := store.Affected(ctx, r.tx, questionSQL, pgx.NamedArgs{"key": id, "patch": patch})
		if err != nil {
			return err
		}
		r.result.Questions += int(changed)
	}
	return nil
}

func (r *returner) listCalls(ctx context.Context) error {
	known := map[string]rows.Call{}
	for _, call := range r.plan.calls {
		known[call.CallID] = call
	}
	calls, err := store.Collect[rows.Call](ctx, r.tx, `SELECT * FROM tank.calls ORDER BY opened_at, call_id`, nil)
	if err != nil {
		return err
	}
	for _, call := range calls {
		old, ok := known[call.CallID]
		about := call.EventID + " " + call.TokenID
		switch {
		case !ok && call.ClosedAt == nil:
			r.result.OpenCalls = append(r.result.OpenCalls, Finding{"calls", call.CallID,
				"open only in the new version, its EXIT will not come: " + about})
		case ok && old.ClosedAt == nil && call.ClosedAt != nil:
			r.result.ClosedCalls = append(r.result.ClosedCalls, Finding{"calls", call.CallID,
				"closed by the new version (" + textValue(call.ClosedBy) + "), still open in the old one: " + about})
		}
	}
	return nil
}

func (r *returner) listCards(ctx context.Context) error {
	known := map[string]bool{}
	for _, card := range r.plan.cards {
		known[cardKey(card.row.EventID, int64(card.row.Version))] = true
	}
	found, err := store.Collect[string](ctx, r.tx, `SELECT event_id || ':' || version FROM tank.cards ORDER BY created_at, event_id, version`, nil)
	if err != nil {
		return err
	}
	for _, id := range found {
		if !known[id] {
			r.result.Cards = append(r.result.Cards, Finding{"cards", id, "exists only in the new version"})
		}
	}
	return nil
}

func (r *returner) listEvents(ctx context.Context) error {
	found, err := store.Collect[string](ctx, r.tx, `SELECT event_id FROM tank.events ORDER BY known_at, event_id`, nil)
	if err != nil {
		return err
	}
	for _, id := range found {
		if r.plan.event(id) == nil {
			r.result.Events = append(r.result.Events, Finding{"events", id, "exists only in the new version"})
		}
	}
	return nil
}

func (r *returner) listSheets(ctx context.Context) error {
	found, err := store.Collect[rows.Sheet](ctx, r.tx, `SELECT * FROM tank.token_sheets ORDER BY sheet_id`, nil)
	if err != nil {
		return err
	}
	for i, sheet := range found {
		if i < len(r.plan.sheets) && sheet.Status == r.plan.sheets[i].row.Status {
			continue
		}
		if sheet.Status == rows.SheetApproved || i < len(r.plan.sheets) {
			r.result.DecidedSheets = append(r.result.DecidedSheets, Finding{"token_sheets", strconv.FormatInt(sheet.SheetID, 10),
				"decided in the new version as " + string(sheet.Status) + ": " + sheet.TokenID})
		}
	}
	return nil
}
