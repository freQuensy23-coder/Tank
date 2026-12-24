package pg

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	alertsChannel   = "telegram:alerts"
	opsChannel      = "telegram:ops"
	answerChannel   = "telegram:answer"
	legacyChatKey   = "telegram:legacy-alerts-chat"
	deliverJob      = "DELIVER"
	statusSent      = "SENT"
	statusFailed    = "FAILED"
	rateLimit       = 900
	mostAttempts    = 5
	stallTime       = "20060102T1504"
	entryErrorsKey  = "entry-errors:"
	entryErrorsTime = "20060102T150405"
	unconfirmed     = "UNCONFIRMED"
	exhausted       = "DELIVERY_EXHAUSTED"
	noJob           = "NOT_SENT_BEFORE_CUTOVER"
)

type answerPart struct {
	Text     string
	Entities json.RawMessage
	Part     int
	Parts    int
}

func (p *plan) planChats() {
	p.alertsChat = p.chat(p.Chats.Alerts)
	p.opsChat = p.chat(p.Chats.Ops)
}

func (p *plan) chat(name string) int64 {
	if name == "" {
		return 0
	}
	if id, err := strconv.ParseInt(name, 10, 64); err == nil {
		return id
	}
	if id, ok := p.Chats.Names[name]; ok {
		return id
	}
	if !p.askedChats[name] {
		p.askedChats[name] = true
		p.refuse("telegram_messages", name, "the chat has a name; pass its number with --chat "+name+"=ID")
	}
	return 0
}

func messageRef(r record.Record, key string) *int64 {
	id, err := strconv.ParseInt(scalar(r, key), 10, 64)
	if err != nil {
		return nil
	}
	return &id
}

func isLast(r record.Record) bool { return record.Truthy(r["terminal"]) }

func newestSent(ledger []record.Record) record.Record {
	var sent record.Record
	for _, entry := range ledger {
		if record.Str(entry, "status") == statusSent && messageRef(entry, "message_ref") != nil &&
			(sent == nil || instant(entry, "at") < instant(sent, "at")) {
			sent = entry
		}
	}
	return sent
}

func attemptsOf(ledger []record.Record) int16 {
	most := int64(0)
	for _, entry := range ledger {
		most = max(most, number(entry, "attempt"))
	}
	return int16(min(most, mostAttempts))
}

func lastError(ledger []record.Record, otherwise string) *string {
	var last record.Record
	for _, entry := range ledger {
		if record.Str(entry, "error") != "" && (last == nil || instant(entry, "at") >= instant(last, "at")) {
			last = entry
		}
	}
	return ptr(textOr(last, "error", otherwise))
}

func (p *plan) say(message plannedMessage) {
	row := &message.row
	if row.Direction == "" {
		row.Direction = rows.Out
	}
	if message.key == "" {
		message.key = row.DedupKey
	}
	if p.said[message.key] {
		return
	}
	if row.MessageID != nil {
		place := strconv.FormatInt(row.ChatID, 10) + ":" + strconv.FormatInt(*row.MessageID, 10)
		if other, taken := p.places[place]; taken {
			p.leave("telegram_messages", message.key, "message "+place+" already belongs to "+other)
			return
		}
		p.places[place] = message.key
	}
	if row.WantedRev == 0 {
		row.WantedRev = 1
	}
	if row.Status == rows.TelegramSent {
		row.SentRev = row.WantedRev
	}
	if row.Kind == rows.TelegramItem && row.MessageID != nil && p.redraws[*row.ItemID] {
		row.Status, row.WantedRev = rows.TelegramPending, row.SentRev+1
	}
	if row.NextAttemptAt.IsZero() {
		row.NextAttemptAt = p.Now
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = p.Now
	}
	p.said[message.key] = true
	p.messages = append(p.messages, message)
}

func (p *plan) planTelegram() error {
	jobs := map[string]record.Record{}
	for _, job := range p.old.jobs {
		if record.Str(job, "type") != deliverJob || !p.waiting(job) {
			continue
		}
		payload := record.Map(job, "payload")
		if alert := record.Str(payload, "alert_id"); alert != "" {
			jobs[cardKey(alert, number(payload, "version"))] = job
		} else {
			jobs[record.Str(payload, "notice_id")] = job
		}
	}
	ledger := map[string][]record.Record{}
	for _, entry := range p.old.ledger {
		if notice := record.Str(entry, "notice_id"); notice != "" {
			ledger[notice] = append(ledger[notice], entry)
		} else if alert := record.Str(entry, "alert_id"); alert != "" && record.Str(entry, "channel") == alertsChannel {
			key := cardKey(alert, number(entry, "version"))
			ledger[key] = append(ledger[key], entry)
		}
	}
	p.planCardMessages(jobs, ledger)
	p.planItemMessages()
	if err := p.planQuestions(); err != nil {
		return err
	}
	return p.planNotices(jobs, ledger)
}

func (p *plan) legacyChat() string {
	for _, checkpoint := range p.old.checkpoints {
		if record.Str(checkpoint, storedKey) == legacyChatKey {
			return textOr(checkpoint, "cursor", p.Chats.Alerts)
		}
	}
	return p.Chats.Alerts
}

func (p *plan) planCardMessages(jobs map[string]record.Record, ledger map[string][]record.Record) {
	latest := map[string]int64{}
	lastSent := map[string]time.Time{}
	for _, old := range p.old.alerts {
		id := record.Str(old, "alert_id")
		latest[id] = max(latest[id], number(old, "version"))
	}
	for _, card := range p.cards {
		for _, entry := range ledger[card.key] {
			if at := moment(entry, "at"); record.Str(entry, "status") == statusSent && at != nil && at.After(lastSent[card.row.EventID]) {
				lastSent[card.row.EventID] = *at
			}
		}
	}
	alerts := map[string]record.Record{}
	for _, old := range p.old.alerts {
		alerts[cardKey(record.Str(old, "alert_id"), number(old, "version"))] = old
	}
	legacy := p.legacyChat()
	for _, card := range p.cards {
		old, entries := alerts[card.key], ledger[card.key]
		held := (card.row.Kind == rows.CardUpdate || card.row.Kind == rows.CardPreliminary) && !card.row.Immediate
		row := rows.TelegramMessage{
			Kind: rows.TelegramCard, DedupKey: rows.TelegramKeyCard(card.row.EventID, card.row.Version), ChatID: p.alertsChat,
			EventID: ptr(card.row.EventID), CardVersion: ptr(card.row.Version), CreatedAt: card.row.CreatedAt, Status: rows.TelegramPending,
		}
		sent, job := newestSent(entries), jobs[card.key]
		switch {
		case sent != nil:
			row.Status, row.MessageID, row.SentAt = rows.TelegramSent, messageRef(sent, "message_ref"), firstMoment(sent, "sent_at", "at")
			row.ReplyTo = messageRef(sent, "response_reply_to_message_ref")
			row.ChatID = p.chat(cmp.Or(scalar(sent, "chat_id"), legacy))
		case slices.ContainsFunc(entries, isLast) || attemptsOf(entries) >= mostAttempts:
			row.Status, row.Error, row.Attempts = rows.TelegramFailed, lastError(entries, exhausted), attemptsOf(entries)
		case (card.row.Kind == rows.CardUpdate || card.row.Kind == rows.CardPreliminary) && latest[card.alertID] > int64(card.row.Version):
			row.Status = rows.TelegramSuperseded
		case job == nil:
			row.Status, row.Error = rows.TelegramFailed, lastError(entries, noJob)
			p.leave("out.alerts", card.key, "the card was never sent and no job waits for it; it becomes FAILED")
		default:
			row.Attempts, row.Error = attemptsOf(entries), lastError(entries, "")
			if *row.Error == "" {
				row.Error = nil
			}
			row.NextAttemptAt = p.Now
			due := []*time.Time{moment(old, "delivery_not_before"), moment(job, "run_after")}
			if at := lastSent[card.row.EventID]; held && !at.IsZero() {
				pause := number(old, "update_rate_limit_s")
				if old["update_rate_limit_s"] == nil {
					pause = rateLimit
				}
				due = append(due, ptr(at.Add(time.Duration(pause)*time.Second)))
			}
			for _, at := range due {
				if at != nil && at.After(row.NextAttemptAt) {
					row.NextAttemptAt = *at
				}
			}
		}
		if row.ChatID == 0 {
			p.refuse("out.alerts", card.key, "the chat of the card is not known")
			continue
		}
		p.say(plannedMessage{row: row})
	}
}

func (p *plan) planItemMessages() {
	add := func(itemID string, row rows.TelegramMessage) {
		item := p.item(itemID)
		if item == nil {
			p.leave("out.ops_cards", itemID, "the item does not exist")
			return
		}
		if item.row.Status == rows.ItemEvidence {
			p.leave("out.ops_cards", itemID, "the item is evidence, not news")
			return
		}
		row.Kind, row.DedupKey, row.ItemID = rows.TelegramItem, rows.TelegramKeyItem(itemID), &itemID
		p.say(plannedMessage{row: row})
	}
	shown := func(old record.Record, at *time.Time) {
		item, ref := record.Str(old, "item_id"), messageRef(old, "message_ref")
		if ref == nil {
			return
		}
		chat := p.opsChat
		if name := scalar(old, "chat_id"); name != "" {
			chat = p.chat(name)
		}
		if chat != p.opsChat || chat == 0 {
			p.leave("out.ops_cards", item, "its card is in another chat")
			return
		}
		add(item, rows.TelegramMessage{
			ChatID: chat, MessageID: ref, Status: rows.TelegramSent, SentAt: at, CreatedAt: *cmp.Or(at, &p.Now),
		})
	}
	for _, old := range p.old.progressJobs {
		p.redraws[record.Str(old, "item_id")] = true
	}
	for _, old := range p.old.cards {
		shown(old, moment(old, "updated_at"))
	}
	for _, old := range p.old.progress {
		shown(old, moment(old, "at"))
	}
	for _, old := range p.old.progressJobs {
		if p.opsChat == 0 {
			p.leaveMany("ops.jobs", "an Ops card waits, but there is no Ops chat")
			continue
		}
		at := moment(old, "created_at")
		add(record.Str(old, "item_id"), rows.TelegramMessage{
			ChatID: p.opsChat, Status: rows.TelegramPending, CreatedAt: *cmp.Or(at, &p.Now),
		})
	}
}

func noticeRow(notice record.Record) (row rows.TelegramMessage, owner, reason string) {
	id, created := record.Str(notice, "notice_id"), moment(notice, "created_at")
	content := rows.NoticeContent{Text: pytext.EscapeHTML(record.Str(notice, "text")), ParseMode: "HTML"}
	if document := record.Map(notice, "document"); len(document) > 0 {
		content.Document, content.Filename = ptr(record.Str(document, "text")), record.Str(document, "filename")
	}
	if created == nil {
		return row, "", "created_at is missing"
	}
	row = rows.TelegramMessage{Kind: rows.TelegramNotice, CreatedAt: *created}
	switch kind := record.Str(notice, "kind"); kind {
	case "HEARTBEAT":
		day, err := time.Parse(time.DateOnly, strings.TrimPrefix(id, "heartbeat_"))
		if err != nil {
			day = *created
		}
		row.DedupKey = rows.TelegramKeyHeartbeat(day)
	case "AGENT_STALL":
		at, err := time.Parse(stallTime, strings.TrimPrefix(id, "agent_stall_"))
		if err != nil {
			at = *created
		}
		row.DedupKey, content.Reasons = rows.TelegramKeyStall(at), record.Strings(notice, "reasons")
	case "DELIVERY_FAILED":
		owner = strings.TrimPrefix(id, "delivery_failed_")
	case "ENTRY_ERRORS":
		row.DedupKey = entryErrorsKey + textOr(notice, "source_id", record.Str(notice, "subject_id")) + ":" +
			strings.TrimPrefix(id, "entry_errors_") + ":" + created.UTC().Format(entryErrorsTime)
	default:
		return row, "", "unknown kind " + kind
	}
	written, err := json.Marshal(content)
	if err != nil {
		return row, "", "its text cannot be written"
	}
	row.Content = written
	return row, owner, ""
}

func (p *plan) planNotices(jobs map[string]record.Record, ledger map[string][]record.Record) error {
	cards := map[string]string{}
	for _, card := range p.cards {
		cards[strings.ReplaceAll(card.key, ":", "_")] = rows.TelegramKeyCard(card.row.EventID, card.row.Version)
	}
	active := ""
	for _, checkpoint := range p.old.stall {
		active = record.Str(record.Map(checkpoint, "state"), "notice_id")
	}
	for _, notice := range p.old.notices {
		id, kind := record.Str(notice, "notice_id"), record.Str(notice, "kind")
		job, entries := jobs[id], ledger[id]
		if kind == "TOKEN_CONTEXT_PROPOSAL" {
			continue
		}
		if kind == "ENTRY_ERROR" {
			p.leaveMany("out.ops_notices", "a marker of one broken entry: each is reported once more")
			continue
		}
		row, owner, reason := noticeRow(notice)
		sent := newestSent(entries)
		if reason != "" {
			if job != nil {
				p.refuse("out.ops_notices", id, reason)
			} else {
				p.leave("out.ops_notices", id, reason)
			}
			continue
		}
		message := plannedMessage{row: row}
		if kind == "DELIVERY_FAILED" {
			card, ok := cards[owner]
			if !ok || !p.said[card] {
				p.leave("out.ops_notices", id, "its card does not exist")
				continue
			}
			message.owner, message.key = card, "delivery-failed:"+card
		}
		if kind == "AGENT_STALL" && id != active {
			var err error
			if message.row.Content, err = recovered(row.Content, p.Now); err != nil {
				return err
			}
		}
		message.row.ChatID, message.row.Status = p.opsChat, rows.TelegramPending
		switch {
		case sent != nil:
			message.row.Status, message.row.MessageID = rows.TelegramSent, messageRef(sent, "message_ref")
			message.row.SentAt = firstMoment(sent, "sent_at", "at")
			if name := scalar(sent, "chat_id"); name != "" {
				message.row.ChatID = p.chat(name)
			}
		case job == nil || slices.ContainsFunc(entries, isLast) || attemptsOf(entries) >= mostAttempts:
			message.row.Status, message.row.Error = rows.TelegramFailed, lastError(entries, noJob)
			message.row.Attempts = attemptsOf(entries)
		default:
			message.row.Attempts = attemptsOf(entries)
			if at := moment(job, "run_after"); at != nil && at.After(p.Now) {
				message.row.NextAttemptAt = *at
			}
		}
		if message.row.ChatID == 0 {
			p.leave("out.ops_notices", id, "there is no Ops chat")
			continue
		}
		p.say(message)
	}
	return nil
}

func recovered(content json.RawMessage, at time.Time) (json.RawMessage, error) {
	var notice rows.NoticeContent
	if err := json.Unmarshal(content, &notice); err != nil {
		return nil, err
	}
	notice.RecoveredAt = &at
	return json.Marshal(notice)
}
