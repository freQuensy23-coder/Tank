package inbox

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/richmsg"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

var errNoQuestion = fault.Value("Follow-up question does not exist")

type question struct {
	row     rows.TelegramMessage
	content rows.QuestionContent
	message record.Record
}

func read(row rows.TelegramMessage) (question, error) {
	var content rows.QuestionContent
	if err := json.Unmarshal(row.Content, &content); err != nil {
		return question{}, err
	}
	message, err := record.DecodeRecord(content.Message)
	return question{row: row, content: content, message: message}, err
}

func (s *Service) question(ctx context.Context, id int64) (question, error) {
	row, err := telegramdb.Get(ctx, s.Store, id)
	if err != nil {
		return question{}, err
	}
	if row == nil || row.Direction != rows.In {
		return question{}, errNoQuestion
	}
	return read(*row)
}

func answerParts(text string, ok bool) []tgformat.Chunk {
	text = store.CleanText(text)
	if text == "" && !ok {
		text = failedText
	}
	split := tgformat.PlainChunks
	if ok {
		split = tgformat.MarkdownChunks
	}
	parts := slices.DeleteFunc(split(text, tgformat.MessageLimit), func(part tgformat.Chunk) bool {
		return !tgformat.Visible(part.Text)
	})
	if len(parts) == 0 {
		return split("", tgformat.MessageLimit)
	}
	return parts
}

func (s *Service) Record(ctx context.Context, tx store.Tx, question int64, text string, ok bool) error {
	row, err := telegramdb.Get(ctx, tx, question)
	if err != nil {
		return err
	}
	if row == nil || row.Direction != rows.In {
		s.Log.WarnContext(ctx, "An answer has no question", "row", question)
		return nil
	}
	return s.say(ctx, tx, *row, answerParts(text, ok))
}

func (s *Service) say(ctx context.Context, tx store.Tx, to rows.TelegramMessage, parts []tgformat.Chunk) error {
	return s.sayAs(ctx, tx, to, "", parts, func(part int) string { return rows.TelegramKeyAnswer(to.ID, part) })
}

func (s *Service) sayAs(
	ctx context.Context, tx store.Tx, to rows.TelegramMessage, class rows.EventClass, parts []tgformat.Chunk,
	key func(part int) string,
) error {
	message := contracts.OutMessage{
		Kind: rows.TelegramAnswer, ChatID: to.ChatID, ReplyTo: to.MessageID,
		EventID: value(to.EventID), ItemID: value(to.ItemID), SessionID: value(to.SessionID),
	}
	for i, part := range parts {
		content := rows.AnswerContent{Text: part.Text, Question: to.ID, Part: i, Parts: len(parts), Class: class}
		if len(part.Entities) > 0 {
			entities, err := json.Marshal(part.Entities)
			if err != nil {
				return err
			}
			content.Entities = entities
		}
		message.Key, message.Content = key(i), content
		_, added, err := s.Outbox.Enqueue(ctx, tx, message)
		if err != nil || !added {
			return err
		}
		message.ReplyTo = nil
	}
	return nil
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func (s *Service) Message(ctx context.Context, question int64) (string, error) {
	asked, err := s.question(ctx, question)
	if err != nil {
		return "", err
	}
	reference, itemID, err := s.reference(ctx, asked)
	if err != nil {
		return "", err
	}
	files := make([]attached, len(asked.content.Files))
	for i, file := range asked.content.Files {
		files[i] = attached{filename: file.Filename, size: file.Size}
		if size, found := fileSize(s.place(asked, i)); found {
			files[i].size, files[i].path = size, mountedPath(asked.row.ID, i, file.Filename)
		}
	}
	return questionText(reference, itemID, richmsg.MessageText(asked.message), files), nil
}

func aboutItem(replied rows.TelegramMessage) string {
	if replied.Kind == rows.TelegramItem || replied.Kind == rows.TelegramAnswer && replied.SessionID == nil {
		return value(replied.ItemID)
	}
	return ""
}

func (s *Service) reference(ctx context.Context, asked question) (text, itemID string, err error) {
	reply := record.Map(asked.message, "reply_to_message")
	shown := richmsg.MessageText(reply)
	if asked.row.ReplyTo == nil {
		return shown, "", nil
	}
	replied, err := telegramdb.ByMessage(ctx, s.Store, asked.row.ChatID, *asked.row.ReplyTo)
	if err != nil || replied == nil {
		return shown, "", err
	}
	itemID = aboutItem(*replied)
	switch replied.Kind {
	case rows.TelegramCard:
		card, err := eventsdb.Card(ctx, s.Store, *replied.EventID, *replied.CardVersion)
		if err != nil || card == nil {
			return shown, "", err
		}
		text, err = cardText(card.Body)
		return text, "", err
	case rows.TelegramItem:
		return pytext.ClipUTF16(pytext.CollapseSpace(shown), referenceLimit), itemID, nil
	case rows.TelegramAnswer:
		var content rows.AnswerContent
		err = json.Unmarshal(replied.Content, &content)
		return content.Text, itemID, err
	case rows.TelegramFile:
		var content rows.FileContent
		err = json.Unmarshal(replied.Content, &content)
		if content.Caption != "" {
			return content.Caption, "", err
		}
		return content.Filename, "", err
	case rows.TelegramQuestion:
		own, err := read(*replied)
		return messageLabel(own.message), "", err
	}
	return shown, "", nil
}
