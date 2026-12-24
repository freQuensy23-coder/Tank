package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/richmsg"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	alertsChat int64 = -1001
	opsChat    int64 = -1002
)

func arguments(c golden.Case, into ...any) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(c.Args, &raw); err != nil {
		return err
	}
	if len(raw) != len(into) {
		return fmt.Errorf("%d arguments, want %d", len(raw), len(into))
	}
	for i := range into {
		if err := json.Unmarshal(raw[i], into[i]); err != nil {
			return err
		}
	}
	return nil
}

func document(c golden.Case) (record.Record, error) {
	var raw json.RawMessage
	if err := arguments(c, &raw); err != nil {
		return nil, err
	}
	return record.DecodeRecord(raw)
}

func TestParity_inbox(t *testing.T) {
	golden.Run(t, "testdata/golden/inbox.jsonl.gz", map[string]func(golden.Case) (any, error){
		"media":            mediaCase,
		"question_message": questionCase,
		"card_text":        cardCase,
		"own_text":         ownCase,
		"not_received":     notReceivedCase,
		"answer_parts":     answerCase,
		"callback":         func(c golden.Case) (any, error) { return callbackCase(t, c) },
		"content_type": func(c golden.Case) (any, error) {
			var name string
			err := arguments(c, &name)
			return contentType(name), err
		},
		"delays": func(golden.Case) (any, error) { return delays(), nil },
	}, golden.CompareOptions{})
}

func mediaCase(c golden.Case) (any, error) {
	message, err := document(c)
	file := media(message)
	if err != nil || file == nil {
		return nil, err
	}
	raw, err := json.Marshal(file)
	if err != nil {
		return nil, err
	}
	return golden.Decode(raw)
}

func ownCase(c golden.Case) (any, error) {
	message, err := document(c)
	return messageLabel(message), err
}

func questionCase(c golden.Case) (any, error) {
	question, err := document(c)
	if err != nil {
		return nil, err
	}
	var files []attached
	for _, value := range record.List(question, "attachments") {
		file, _ := value.(record.Record)
		files = append(files, attached{record.Str(file, "filename"), record.Str(file, "path"), number(file, "size")})
	}
	reference := record.Map(question, "reference")
	return questionText(record.Str(reference, "text"), record.Str(reference, "item_id"), richmsg.MessageText(question), files), nil
}

func cardCase(c golden.Case) (any, error) {
	var body rows.CardBody
	if err := arguments(c, &body.Text, &body.RichMessage); err != nil {
		return nil, err
	}
	return cardText(body)
}

func notReceivedCase(c golden.Case) (any, error) {
	var status string
	var relevance, stages json.RawMessage
	if err := arguments(c, &status, &relevance, &stages); err != nil {
		return nil, err
	}
	text, reason := withoutSession(rows.ItemStatus(status))
	return map[string]string{"reason": reason, "text": text}, nil
}

func answerCase(c golden.Case) (any, error) {
	var text string
	var ok bool
	if err := arguments(c, &text, &ok); err != nil {
		return nil, err
	}
	parts := []any{}
	for _, part := range answerParts(text, ok) {
		raw, err := json.Marshal(part.Entities)
		if err != nil {
			return nil, err
		}
		entities, err := record.Decode(raw)
		if err != nil {
			return nil, err
		}
		if entities == nil {
			entities = []any{}
		}
		parts = append(parts, map[string]any{"text": part.Text, "entities": entities})
	}
	return parts, nil
}

func delays() []any {
	var seen []any
	for attempt := range mostTries - 1 {
		seen = append(seen, []any{"RECEIVED", int(workloop.Delay(attempt+1, firstDelay, mostDelay) / time.Second)})
	}
	last := seen[len(seen)-1].([]any)
	return append(seen, []any{"FAILED", last[1]})
}

type pressed struct {
	contracts.TelegramClient
	contracts.TokenSheets
	status, kind, text string
	refuses            bool
	calls, decided     [][]string
}

func text(n int64) string { return strconv.FormatInt(n, 10) }

func (p *pressed) Member(_ context.Context, chat, user int64) (string, error) {
	p.calls = append(p.calls, []string{"getChatMember", text(chat), text(user)})
	return p.status, nil
}

func (p *pressed) AnswerCallback(_ context.Context, id, message string, alert bool) error {
	shown := ""
	if alert {
		shown = "True"
	}
	p.calls = append(p.calls, []string{"answerCallbackQuery", id, message, shown})
	if p.refuses {
		return &contracts.TelegramAPIError{Method: "answerCallbackQuery", HTTPStatus: 400}
	}
	return nil
}

func (p *pressed) ClearButtons(_ context.Context, chat, message int64) error {
	p.calls = append(p.calls, []string{"editMessageReplyMarkup", text(chat), text(message)})
	return nil
}

func (p *pressed) Decide(_ context.Context, sheet, chat, message, user int64) (string, bool, error) {
	p.decided = append(p.decided, []string{text(sheet), text(chat), text(message), text(user)})
	if p.kind == "refused" {
		return p.text, false, nil
	}
	return "Applied: " + p.text, true, nil
}

func callbackCase(t *testing.T, c golden.Case) (any, error) {
	var query json.RawMessage
	var outcome []string
	p := &pressed{calls: [][]string{}, decided: [][]string{}}
	if err := arguments(c, &query, &p.status, &outcome, &p.refuses); err != nil {
		return nil, err
	}
	p.kind, p.text = outcome[0], outcome[1]
	s, err := New(Deps{Gen: testkit.Generation(t), Clock: testkit.Clock(), Client: p, AlertsChat: alertsChat, OpsChat: opsChat})
	if err != nil {
		return nil, err
	}
	r, err := NewReceiver(ReceiverDeps{Inbox: s, TokenSheets: p})
	if err != nil {
		return nil, err
	}
	err = r.callback(testkit.Context(t), query)
	return map[string]any{"calls": p.calls, "decided": p.decided}, err
}
