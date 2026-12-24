package pg

import (
	"cmp"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

const (
	failedText     = "Агент не ответил: ход сессии завершился ошибкой. Сессия сохранена, вопрос можно задать ещё раз."
	goneText       = "Продолжить нельзя: сессии агента для этого сообщения больше нет."
	terminatedText = "Продолжить нельзя: сессия агента по этому сообщению прервана в OpenMA."
	archivedText   = "Продолжить нельзя: сессия агента по этому сообщению закрыта и архивирована в OpenMA."
	keptText       = "Продолжить нельзя: сессия агента по этому сообщению закрыта после "
	earlyText      = "Продолжить нельзя: сессия агента по этому сообщению закрыта сразу после разбора, " +
		"по прежнему правилу закрытия сессий."
	answered       = "ANSWERED"
	questionLength = 32
	mostFilename   = 120
)

var (
	mediaKinds = []string{"document", "photo", "video", "audio", "voice", "animation"}
	unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	extensions = map[string]string{"photo": ".jpg", "voice": ".ogg", "video": ".mp4", "animation": ".mp4"}
)

func questionID(chat string, message int64) (string, error) {
	sum, err := record.SHA256(record.Record{"chat_id": chat, "message_id": message})
	if err != nil {
		return "", err
	}
	return "q_" + sum[:questionLength], nil
}

func mediaFile(message record.Record) *rows.QuestionFile {
	for _, kind := range mediaKinds {
		if !record.Truthy(message[kind]) {
			continue
		}
		item := record.Map(message, kind)
		if kind == "photo" {
			sizes := records(message, kind)
			if len(sizes) == 0 {
				continue
			}
			item = sizes[0]
			for _, size := range sizes[1:] {
				if cmp.Or(cmp.Compare(number(size, "file_size"), number(item, "file_size")),
					cmp.Compare(number(size, "width")*number(size, "height"), number(item, "width")*number(item, "height"))) > 0 {
					item = size
				}
			}
		}
		id := scalar(message, "message_id")
		name := textOr(item, "file_name", kind+"-"+id+extensions[kind])
		safe := pytext.StripChars(unsafeName.ReplaceAllString(name, "_"), "._")
		if safe == "" {
			safe = "file-" + id
		}
		mime := "application/octet-stream"
		if kind == "photo" {
			mime = "image/jpeg"
		}
		return &rows.QuestionFile{
			FileID: record.Str(item, "file_id"), FileUniqueID: textOr(item, "file_unique_id", record.Str(item, "file_id")),
			Filename: cutRunes(safe, mostFilename), MIME: textOr(item, "mime_type", mime), Size: number(item, "file_size"),
		}
	}
	return nil
}

func closedReason(session record.Record) (status, reason string) {
	remote := record.Map(session, "remote_state")
	ended := record.Str(session, "status") == "ENDED"
	kept := session["archive_keep_days"]
	switch {
	case session == nil || record.Truthy(session["replay_run_id"]):
		return "NO_SESSION", goneText
	case record.Truthy(session["termination_receipt"]) || record.Str(remote, "status") == "terminated":
		return "TERMINATED", terminatedText
	case !ended && !record.Truthy(session["archived_at"]) && !record.Truthy(remote["archived_at"]):
		return "", ""
	case record.Str(session, "archive_reason") == retentionReason && record.Truthy(kept):
		days := number(session, "archive_keep_days")
		word := " дней"
		if days%10 == 1 && days%100 != 11 {
			word = " дня"
		}
		return "ARCHIVED", keptText + strconv.FormatInt(days, 10) + word + " без сообщений."
	case ended && !record.Truthy(session["archive_reason"]):
		return "ARCHIVED", earlyText
	}
	return "ARCHIVED", archivedText
}

func answerText(question record.Record) string {
	status := record.Str(question, "answer_status")
	if status == answered {
		return textOr(question, "answer_text", tgformat.EmptyText)
	}
	fallback := failedText
	switch status {
	case "NO_SESSION":
		fallback = goneText
	case "TERMINATED":
		fallback = terminatedText
	case "ARCHIVED":
		fallback = archivedText
	}
	return textOr(question, "reason_text", fallback)
}

func answerParts(question record.Record, begun bool) ([]answerPart, error) {
	var parts []answerPart
	if stored, ok := question["answer_delivery_plan"].([]any); ok {
		for _, entry := range stored {
			part, _ := entry.(record.Record)
			entities, err := record.Dumps(record.List(part, "entities"), record.CanonicalStyle)
			if err != nil {
				return nil, err
			}
			parts = append(parts, answerPart{Text: record.Str(part, "text"), Entities: entities})
		}
	} else {
		cut := tgformat.PlainChunks
		if record.Str(question, "answer_status") == answered && !begun {
			cut = tgformat.MarkdownChunks
		}
		for _, chunk := range cut(answerText(question), tgformat.MessageLimit) {
			entities, err := json.Marshal(append([]tgformat.Entity{}, chunk.Entities...))
			if err != nil {
				return nil, err
			}
			parts = append(parts, answerPart{Text: chunk.Text, Entities: entities})
		}
	}
	for i := range parts {
		parts[i].Part, parts[i].Parts = i, len(parts)
	}
	return parts, nil
}

func (p *plan) sessionRef(id string) *string {
	if p.session(id) == nil {
		return nil
	}
	return &id
}

func (p *plan) eventRef(id string) *string {
	if p.event(id) == nil {
		return nil
	}
	return &id
}

func (p *plan) itemRef(id string) *string {
	if p.item(id) == nil {
		return nil
	}
	return &id
}

func incomingKey(chat, message int64) string { return rows.TelegramKeyIncoming(chat, message) }

func (p *plan) planQuestions() error {
	ledger := map[string][]record.Record{}
	for _, entry := range p.old.ledger {
		if question := record.Str(entry, "question_id"); question != "" {
			ledger[question] = append(ledger[question], entry)
		}
	}
	answers := map[string]bool{}
	for _, job := range p.old.jobs {
		if record.Str(job, "type") == "TELEGRAM_ANSWER" && p.waiting(job) {
			answers[record.Str(record.Map(job, "payload"), "question_id")] = true
		}
	}
	questions := byKey(p.old.questions, "question_id")
	companions := map[string]record.Record{}
	for _, id := range sortedKeys(questions) {
		if forwarded := number(questions[id], "forwarded_message_id"); forwarded != 0 {
			companions[messageOf(questions[id], forwarded)] = questions[id]
		}
	}
	incoming := map[string]rows.TelegramMessage{}
	for _, old := range p.old.incoming {
		id, err := questionID(record.Str(old, "chat_id"), number(old, "message_id"))
		if err != nil {
			return err
		}
		row, err := p.incomingRow(old, questions[id], companions[messageOf(old, number(old, "message_id"))], ledger[id])
		if err != nil {
			return err
		}
		incoming[id] = row
	}
	for _, id := range sortedKeys(questions) {
		if _, ok := incoming[id]; ok {
			continue
		}
		row, ok, err := p.lostMessage(questions[id])
		if err != nil {
			return err
		}
		if !ok {
			p.leave("out.user_questions", id, "its Telegram message is no longer stored and its number is not known")
			continue
		}
		incoming[id] = row
	}
	sessions := byKey(p.old.sessions, "session_id")
	ids := sortedKeys(incoming)
	slices.SortStableFunc(ids, func(a, b string) int { return incoming[a].CreatedAt.Compare(incoming[b].CreatedAt) })
	for _, id := range ids {
		row, question := incoming[id], questions[id]
		key := row.DedupKey
		unanswered := question != nil && record.Str(question, "answer_status") == "" && record.Str(question, "status") != "PROMPTED"
		refusal := ""
		if unanswered {
			refusal = p.ask(&row, question, sessions[record.Str(question, "session_id")])
		}
		row.Direction = rows.In
		p.say(plannedMessage{row: row})
		if !p.said[key] {
			continue
		}
		p.saySent(row, ledger[id])
		if refusal != "" {
			p.sayRefusal(row, refusal)
		}
		if question != nil && !unanswered && record.Str(question, "answer_status") != "" {
			if err := p.sayAnswer(row, question, ledger[id], answers[id]); err != nil {
				return err
			}
		}
		delete(ledger, id)
	}
	for range ledger {
		p.leaveMany("out.deliveries", "neither the question of the message nor its Telegram message is stored")
	}
	return nil
}

func messageOf(row record.Record, message int64) string {
	return record.Str(row, "chat_id") + ":" + strconv.FormatInt(message, 10)
}

func (p *plan) incomingRow(old, question, companion record.Record, ledger []record.Record) (row rows.TelegramMessage, err error) {
	message := record.Map(old, "message")
	chat, id := p.chat(record.Str(old, "chat_id")), number(old, "message_id")
	files := p.questionFiles(message, question)
	content, err := questionContent(message, files)
	if err != nil {
		return row, err
	}
	row = rows.TelegramMessage{
		Kind: rows.TelegramQuestion, DedupKey: incomingKey(chat, id), ChatID: chat, MessageID: &id,
		ReplyTo: messageRef(record.Map(message, "reply_to_message"), "message_id"), Content: content,
		SessionID: p.sessionRef(textOr(old, "session_id", record.Str(question, "session_id"))),
		EventID:   p.eventRef(textOr(old, "event_id", record.Str(question, "event_id"))),
		ItemID:    p.itemRef(record.Str(old, "item_id")), CreatedAt: *cmp.Or(moment(old, "received_at"), &p.Now),
		Attempts: int16(number(old, "attempts")), Error: text(old, "last_error"), Status: rows.TelegramHandled,
	}
	switch status := record.Str(old, "status"); {
	case status == "RECEIVED" && question != nil && (record.Str(question, "status") != "PROMPTED" || settled(ledger, "PROMPT")):
		row.Error = nil
	case status == "RECEIVED" && companion != nil && record.Truthy(record.Map(message, "forward_origin")):
		row.Error = nil
		row.SessionID = p.sessionRef(record.Str(companion, "session_id"))
		row.EventID = p.eventRef(record.Str(companion, "event_id"))
	case status == "RECEIVED" && settled(ledger, "NOTICE"):
		row.Status = rows.TelegramRefused
	case status == "RECEIVED":
		row.Status = rows.TelegramNew
		if seconds, ok := record.Float(old, "retry_at"); ok {
			if at := time.Unix(int64(math.Ceil(seconds)), 0).UTC(); at.After(p.Now) {
				row.NextAttemptAt = at
			}
		}
	case status == statusFailed:
		row.Status = rows.TelegramRefused
	default:
		row.Error = nil
	}
	return row, nil
}

func settled(ledger []record.Record, purpose string) bool {
	var entries []record.Record
	for _, entry := range ledger {
		if record.Str(entry, "purpose") == purpose {
			entries = append(entries, entry)
		}
	}
	return newestSent(entries) != nil || unresolved(entries)
}

func (p *plan) questionFiles(message, question record.Record) []rows.QuestionFile {
	var files []rows.QuestionFile
	if file := mediaFile(message); file != nil {
		files = append(files, *file)
	}
	if forwarded := number(question, "forwarded_message_id"); forwarded != 0 {
		for _, other := range p.old.incoming {
			if number(other, "message_id") == forwarded && record.Str(other, "chat_id") == record.Str(question, "chat_id") {
				if file := mediaFile(record.Map(other, "message")); file != nil {
					files = append(files, *file)
				}
			}
		}
	}
	return files
}

func questionContent(message record.Record, files []rows.QuestionFile) (json.RawMessage, error) {
	raw, err := record.Dumps(message, record.CanonicalStyle)
	if err != nil {
		return nil, err
	}
	return json.Marshal(rows.QuestionContent{Message: raw, Files: files})
}

func (p *plan) lostMessage(question record.Record) (row rows.TelegramMessage, ok bool, err error) {
	id := messageRef(question, "reply_to_message_id")
	if id == nil {
		return row, false, nil
	}
	name := scalar(question, "chat_id")
	chat := p.chat(name)
	if chat == 0 {
		return row, false, nil
	}
	asked := firstMoment(question, "asked_at", "answered_at", "delivered_at")
	message := record.Record{
		"message_id": *id, "chat": record.Record{"id": chat}, "text": record.Str(question, "text"),
		"from": record.Record{"id": number(question, "user_id")}, "date": number(question, "telegram_date"),
	}
	content, err := questionContent(message, nil)
	if err != nil {
		return row, false, err
	}
	return rows.TelegramMessage{
		Kind: rows.TelegramQuestion, DedupKey: incomingKey(chat, *id), ChatID: chat, MessageID: id, Content: content,
		SessionID: p.sessionRef(record.Str(question, "session_id")), EventID: p.eventRef(record.Str(question, "event_id")),
		Status: rows.TelegramHandled, CreatedAt: *cmp.Or(asked, &p.Now),
	}, true, nil
}

func (p *plan) ask(row *rows.TelegramMessage, question, session record.Record) (refusal string) {
	at := *cmp.Or(moment(question, "asked_at"), &p.Now)
	if status, reason := closedReason(session); status != "" {
		row.Status, row.Error = rows.TelegramRefused, &status
		return reason
	}
	target := p.answering(record.Str(question, "session_id"), record.Str(question, "event_id"), at)
	input := p.post(target, "telegram:"+row.DedupKey, questionPriority, at, rows.QuestionPayload{
		Kind: string(contracts.UserQuestion), SessionID: target.SessionID,
	})
	if input != nil {
		input.question = row.DedupKey
	}
	row.Status, row.SessionID, row.Error = rows.TelegramHandled, ptr(target.SessionID), nil
	return ""
}

func (p *plan) answering(sessionID, eventID string, at time.Time) *rows.Session {
	session := p.session(sessionID)
	event := p.survivor(eventID)
	if session == nil || session.Status == rows.SessionOpen || event != nil && p.openFor[event.EventID] != "" {
		return p.openSession(sessionID, eventID, sessionID, at)
	}
	session.Status, session.StatusReason, session.ClosedAt = rows.SessionOpen, nil, nil
	session.EventID = nil
	if event != nil {
		session.EventID = ptr(event.EventID)
		p.openFor[event.EventID] = sessionID
	}
	return session
}

func (p *plan) saySent(incoming rows.TelegramMessage, ledger []record.Record) {
	calls := map[string][]record.Record{}
	for _, entry := range ledger {
		if record.Str(entry, "purpose") == "ATTACHMENT" {
			call := record.Str(entry, "session_id") + "\x00" + record.Str(entry, "call_id")
			calls[call] = append(calls[call], entry)
			continue
		}
		if purpose := record.Str(entry, "purpose"); (purpose != "PROMPT" && purpose != "NOTICE") || record.Str(entry, "status") != statusSent {
			continue
		}
		p.say(p.sentAnswer(incoming, entry, answerPart{Text: record.Str(entry, "text"), Entities: json.RawMessage("[]"), Parts: 1}))
	}
	for _, call := range sortedKeys(calls) {
		sent := newestSent(calls[call])
		session, id, _ := strings.Cut(call, "\x00")
		if sent == nil {
			p.leave("out.deliveries", session+":"+id, "a file was not confirmed as sent; the old service does not keep its content")
			continue
		}
		content, err := json.Marshal(rows.FileContent{
			Filename: record.Str(sent, "filename"), MIME: "application/octet-stream", Bytes: number(sent, "bytes"),
			Caption: captionOf(sent),
		})
		if err != nil {
			p.refuse("out.deliveries", session+":"+id, "its description cannot be written")
			continue
		}
		p.say(plannedMessage{row: rows.TelegramMessage{
			Kind: rows.TelegramFile, DedupKey: rows.TelegramKeyFile(session, id), ChatID: incoming.ChatID,
			MessageID: messageRef(sent, "message_ref"), ReplyTo: incoming.MessageID, SessionID: p.sessionRef(session),
			Content: content, Status: rows.TelegramSent, CreatedAt: *cmp.Or(moment(sent, "at"), &p.Now), SentAt: moment(sent, "at"),
		}})
	}
}

func captionOf(sent record.Record) string {
	if caption := record.Str(sent, "text"); caption != record.Str(sent, "filename") {
		return caption
	}
	return ""
}

func (p *plan) sentAnswer(incoming rows.TelegramMessage, entry record.Record, part answerPart) plannedMessage {
	row := p.answerRow(incoming, part.Part, entry)
	row.Status, row.MessageID, row.SentAt = rows.TelegramSent, messageRef(entry, "message_ref"), moment(entry, "at")
	row.ItemID = p.itemRef(record.Str(entry, "item_id"))
	return plannedMessage{row: row, key: answerKey(incoming.DedupKey, part.Part), owner: incoming.DedupKey, part: &part}
}

func (p *plan) sayRefusal(incoming rows.TelegramMessage, reason string) {
	row := p.answerRow(incoming, 0, nil)
	row.CreatedAt, row.Status = p.Now, rows.TelegramPending
	part := answerPart{Text: reason, Entities: json.RawMessage("[]"), Parts: 1}
	p.say(plannedMessage{row: row, key: answerKey(incoming.DedupKey, 0), owner: incoming.DedupKey, part: &part})
}

func answerKey(incoming string, part int) string {
	return "answer:" + incoming + ":" + strconv.Itoa(part)
}

func (p *plan) answerRow(incoming rows.TelegramMessage, part int, entry record.Record) rows.TelegramMessage {
	session := incoming.SessionID
	if session == nil {
		session = p.sessionRef(record.Str(entry, "session_id"))
	}
	row := rows.TelegramMessage{
		Kind: rows.TelegramAnswer, ChatID: incoming.ChatID, SessionID: session, EventID: incoming.EventID,
		CreatedAt: *cmp.Or(moment(entry, "at"), &p.Now),
	}
	if part == 0 {
		row.ReplyTo = incoming.MessageID
	}
	return row
}

func (p *plan) sayAnswer(incoming rows.TelegramMessage, question record.Record, ledger []record.Record, waits bool) error {
	chunks := map[int64][]record.Record{}
	for _, entry := range ledger {
		if record.Str(entry, "purpose") == "ANSWER" && entry["chunk"] != nil {
			chunks[number(entry, "chunk")] = append(chunks[number(entry, "chunk")], entry)
		}
	}
	state := record.Str(question, "status")
	if state == "DELIVERED" && len(chunks) == 0 {
		return nil
	}
	parts, err := answerParts(question, len(chunks) > 0)
	if err != nil {
		return err
	}
	previous := incoming.MessageID
	at := *cmp.Or(firstMoment(question, "answered_at", "asked_at"), &p.Now)
	for _, part := range parts {
		entries := chunks[int64(part.Part)]
		if sent := newestSent(entries); sent != nil {
			message := p.sentAnswer(incoming, sent, part)
			message.row.ReplyTo = previous
			p.say(message)
			previous = message.row.MessageID
			continue
		}
		row := p.answerRow(incoming, part.Part, question)
		row.CreatedAt, row.ReplyTo, row.Status = at, previous, rows.TelegramPending
		switch {
		case unresolved(entries):
			row.Status, row.Error = rows.TelegramFailed, ptr(unconfirmed)
			p.leave("out.user_questions", record.Str(question, "question_id"), "part "+strconv.Itoa(part.Part)+
				" of its answer was being sent when the old service stopped; it is not sent again")
		case state == "DELIVERY_FAILED":
			row.Status, row.Error = rows.TelegramFailed, ptr(textOr(question, "delivery_failure", exhausted))
		case !waits:
			row.Status, row.Error = rows.TelegramFailed, ptr(noJob)
			p.leave("out.user_questions", record.Str(question, "question_id"), "part "+strconv.Itoa(part.Part)+
				" of its answer was never sent and no job waits for it; it becomes FAILED")
		}
		p.say(plannedMessage{row: row, key: answerKey(incoming.DedupKey, part.Part), owner: incoming.DedupKey, part: &part})
	}
	return nil
}

func unresolved(entries []record.Record) bool {
	begun, ended := 0, 0
	for _, entry := range entries {
		switch record.Str(entry, "status") {
		case "GENERATED":
			begun++
		case statusFailed:
			ended++
		}
	}
	return begun > ended
}
