package sessionimport

import (
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const foreignKey = "openma:"

type keys struct {
	sessionID string
	questions map[string]int64
	reminders map[int]bool
	reminded  int
	waiting   map[string]bool
	used      map[string]bool
}

func (k *keys) free(key string) bool { return !k.waiting[key] && !k.used[key] }

func (k *keys) row(in *input, clean cleaner, answered bool) (row rows.Message, kept bool, err error) {
	payload, key, again := any(record.Record{}), "", false
	if in.sent != nil {
		payload, key, again = k.known(in.sent.payload)
	}
	switch {
	case (again || k.waiting[key]) && !answered:
		return row, false, nil
	case key == "" || again || !k.free(key):
		key = k.other(in, payload)
	}
	k.used[key] = true
	content, err := inputContent(payload, in.text, clean)
	return rows.Message{SessionID: k.sessionID, Kind: rows.MessageInput, DedupKey: &key, Priority: 1, Content: content}, true, err
}

func (k *keys) known(old record.Record) (payload any, key string, again bool) {
	kind := record.Str(old, "kind")
	item, event := record.Str(old, "item_id"), record.Str(old, "event_id")
	switch contracts.InputKind(kind) {
	case contracts.NewItem, contracts.ItemAdded:
		if item == "" {
			break
		}
		attempt, _ := record.Int(old, "reanalysis_attempt")
		return rows.ItemPayload{Kind: kind, ItemID: item, EventID: event, ReanalysisAttempt: int(attempt)},
			contracts.KeyItem(item, int(attempt)), false
	case contracts.CompletionReminder:
		attempt, _ := record.Int(old, "attempt")
		number, _ := record.Int(old, "reminder")
		limit, _ := record.Int(old, "reminder_limit")
		reminder := rows.ReminderPayload{
			Kind: kind, SessionID: k.sessionID, ItemID: item, EventID: event, RemindedKind: record.Str(old, "reminded_kind"),
			Missing: record.Str(old, "missing"), Attempt: int(attempt), Reminder: int(number), ReminderLimit: int(limit),
		}
		if reminder.Reminder < 1 || reminder.Reminder > k.reminded {
			return reminder, "", false
		}
		return reminder, contracts.KeyReminder(reminder.Reminder), k.reminders[reminder.Reminder]
	case contracts.UserQuestion:
		id, ok := k.questions[record.Str(old, "question_id")]
		if !ok {
			return rows.QuestionPayload{Kind: kind, SessionID: k.sessionID}, "", false
		}
		return rows.QuestionPayload{Kind: kind, SessionID: k.sessionID, QuestionID: id}, contracts.KeyQuestion(id), false
	case contracts.ConditionFired:
		if watch := record.Str(record.Map(old, "condition"), "cond_id"); watch != "" {
			payload := record.CloneRecord(old)
			payload["watch_id"] = watch
			return payload, contracts.KeyWatch(watch), false
		}
	case contracts.CallExpired:
		if id := record.Str(record.Map(old, "call"), "call_id"); id != "" {
			return old, contracts.KeyCallExpired(id), false
		}
	}
	return old, "", false
}

func (k *keys) other(in *input, payload any) string {
	if item, ok := payload.(rows.ItemPayload); ok {
		for n := item.ReanalysisAttempt + 1; ; n++ {
			if key := contracts.KeyItem(item.ItemID, n); k.free(key) {
				return key
			}
		}
	}
	return foreignKey + in.eventID
}

func inputContent(payload any, text string, clean cleaner) (json.RawMessage, error) {
	var raw []byte
	var err error
	if old, ok := payload.(record.Record); ok {
		raw, err = record.Dumps(clean.secrets.Value(old), record.Style{SortKeys: true})
	} else {
		raw, err = json.Marshal(payload)
	}
	if err != nil {
		return nil, err
	}
	content, err := json.Marshal(rows.InputContent{Payload: raw, Text: &text})
	return store.CleanJSON(content), err
}
