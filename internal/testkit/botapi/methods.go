package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/png"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	mostText    = 4096
	mostCaption = 1024
	mostRich    = 32768
	mostBlocks  = 500
	mostSides   = 10000
	mostRatio   = 20
	mostData    = 64
	mostAlert   = 200
)

func number(body Object, name string) int64 {
	switch value := body[name].(type) {
	case json.Number:
		n, _ := value.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(value, 10, 64)
		return n
	}
	return 0
}

func object(body Object, name string) (Object, error) {
	switch value := body[name].(type) {
	case nil:
		return nil, nil
	case Object:
		return value, nil
	case string:
		var found Object
		decoder := json.NewDecoder(strings.NewReader(value))
		decoder.UseNumber()
		if decoder.Decode(&found) != nil {
			return nil, refuse(400, "can't parse %s JSON object", strings.ReplaceAll(name, "_", " "))
		}
		return found, nil
	}
	return nil, refuse(400, "field %q must be of type Object", name)
}

func text(body Object, name string) string {
	value, _ := body[name].(string)
	return value
}

func (s *Server) call(ctx context.Context, method string, body Object) (any, error) {
	if method == "getUpdates" {
		return s.updatesFor(ctx, body)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case "getMe":
		return Object{"id": s.BotID, "is_bot": true, "username": "tank_bot"}, nil
	case "getChat":
		return s.getChat(text(body, "chat_id"))
	case "answerCallbackQuery":
		return s.answerCallback(body)
	case "getFile":
		return s.getFile(text(body, "file_id"))
	}
	chat, err := s.chat(body)
	if err != nil {
		return nil, err
	}
	switch method {
	case "getChatMember":
		status := chat.Members[number(body, "user_id")]
		if status == "" {
			return nil, refuse(400, "user not found")
		}
		return Object{"status": status, "user": Object{"id": number(body, "user_id")}}, nil
	case "sendChatAction":
		return true, nil
	case "sendMessage", "sendRichMessage", "sendDocument", "sendPhoto":
		return s.send(chat, method, body)
	case "editMessageText", "editMessageReplyMarkup":
		return s.edit(chat, method, body)
	}
	return nil, &refusal{status: 404, reason: "Not Found: method not found"}
}

func (s *Server) getChat(name string) (any, error) {
	for _, chat := range s.chats {
		if name == "@"+chat.Name || name == strconv.FormatInt(chat.ID, 10) {
			return Object{"id": chat.ID, "type": "supergroup", "title": chat.Name}, nil
		}
	}
	return nil, refuse(400, "chat not found")
}

func (s *Server) chat(body Object) (*Chat, error) {
	chat := s.chats[number(body, "chat_id")]
	switch {
	case number(body, "chat_id") == 0:
		return nil, refuse(400, "chat_id is empty")
	case chat == nil:
		return nil, refuse(400, "chat not found")
	case chat.Refusal != "":
		return nil, refuse(403, "%s", chat.Refusal)
	}
	return chat, nil
}

func (s *Server) answerCallback(body Object) (any, error) {
	if !s.callbacks[text(body, "callback_query_id")] {
		return nil, refuse(400, "query is too old and response timeout expired or query ID is invalid")
	}
	if units(text(body, "text")) > mostAlert {
		return nil, refuse(400, "MESSAGE_TOO_LONG")
	}
	s.answered = append(s.answered, body)
	return true, nil
}

func (s *Server) getFile(id string) (any, error) {
	known, found := s.files[id]
	if !found {
		return nil, refuse(400, "wrong file_id or the file is temporarily unavailable")
	}
	size := max(known.size, int64(len(known.data)))
	if size > MostDownload {
		return nil, refuse(400, "file is too big")
	}
	return Object{"file_id": id, "file_unique_id": "u" + id, "file_size": size, "file_path": known.path}, nil
}

func (s *Server) allow(chat *Chat) error {
	now := s.clock.Mono()
	chat.recent = slices.DeleteFunc(chat.recent, func(at time.Duration) bool { return now-at >= time.Minute })
	if chat.PerMin > 0 && len(chat.recent) >= chat.PerMin {
		wait := int((time.Minute-(now-chat.recent[0]))/time.Second) + 1
		return &refusal{status: 429, retryAfter: wait}
	}
	chat.recent = append(chat.recent, now)
	return nil
}

func (s *Server) send(chat *Chat, method string, body Object) (any, error) {
	made := &Message{Chat: chat.ID, Method: method, Thread: number(body, "message_thread_id")}
	made.Silent, _ = body["disable_notification"].(bool)
	err := made.fill(body)
	if err != nil {
		return nil, err
	}
	reply, err := object(body, "reply_parameters")
	if err != nil {
		return nil, err
	}
	if reply != nil {
		replied := s.find(chat.ID, number(reply, "message_id"))
		missing, _ := reply["allow_sending_without_reply"].(bool)
		switch {
		case replied != nil && !replied.Deleted:
			made.ReplyTo, made.Thread = replied.ID, replied.Thread
		case !missing:
			return nil, refuse(400, "message to be replied not found")
		}
	}
	if err := s.allow(chat); err != nil {
		return nil, err
	}
	chat.next++
	made.ID = chat.next
	chat.messages = append(chat.messages, made)
	shown := s.shown(*made)
	if made.ReplyTo != 0 {
		shown["reply_to_message"] = s.shown(*s.find(chat.ID, made.ReplyTo))
	}
	return shown, nil
}

func (m *Message) fill(body Object) (err error) {
	if m.Markup, err = markup(body); err != nil {
		return err
	}
	switch m.Method {
	case "sendMessage":
		m.Text, m.Entities, err = formatted(body, "text", "entities")
		switch {
		case err != nil:
			return err
		case m.Text == "":
			return refuse(400, "message text is empty")
		case units(m.Text) > mostText:
			return refuse(400, "message is too long")
		}
	case "sendRichMessage":
		m.Rich = body["rich_message"]
		return rich(m.Rich)
	default:
		field := "document"
		if m.Method == "sendPhoto" {
			field = "photo"
		}
		sent, ok := body[field].(sentFile)
		if !ok {
			return refuse(400, "there is no %s in the request", field)
		}
		if m.Text, m.Entities, err = formatted(body, "caption", "caption_entities"); err != nil {
			return err
		}
		if units(m.Text) > mostCaption {
			return refuse(400, "message caption is too long")
		}
		m.Filename, m.File = sent.name, sent.data
		return fileFits(field, sent.data)
	}
	return nil
}

func fileFits(field string, data []byte) error {
	switch {
	case len(data) == 0:
		return refuse(400, "file must be non-empty")
	case len(data) > MostUpload:
		return &refusal{status: 413, reason: "Request Entity Too Large"}
	case field != "photo":
		return nil
	case len(data) > MostPhoto:
		return refuse(400, "file is too big")
	}
	shape, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return refuse(400, "IMAGE_PROCESS_FAILED")
	}
	if shape.Width+shape.Height > mostSides || max(shape.Width, shape.Height) > mostRatio*min(shape.Width, shape.Height) {
		return refuse(400, "PHOTO_INVALID_DIMENSIONS")
	}
	return nil
}

func markup(body Object) (any, error) {
	found, err := object(body, "reply_markup")
	if err != nil || found == nil {
		return nil, err
	}
	lines, _ := found["inline_keyboard"].([]any)
	var kept []any
	for _, line := range lines {
		buttons, _ := line.([]any)
		for _, button := range buttons {
			one, _ := button.(Object)
			if text(one, "text") == "" {
				return nil, refuse(400, "can't parse inline keyboard button: Text buttons are unallowed in the inline keyboard")
			}
			if data := text(one, "callback_data"); data == "" || len(data) > mostData {
				return nil, refuse(400, "BUTTON_DATA_INVALID")
			}
		}
		if len(buttons) > 0 {
			kept = append(kept, line)
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}
	return kept, nil
}

func (s *Server) edit(chat *Chat, method string, body Object) (any, error) {
	found := s.find(chat.ID, number(body, "message_id"))
	if found == nil || found.Deleted {
		return nil, refuse(400, "message to edit not found")
	}
	if found.Method == "" {
		return nil, refuse(400, "message can't be edited")
	}
	changed := *found
	var err error
	if changed.Markup, err = markup(body); err != nil {
		return nil, err
	}
	if method == "editMessageText" {
		if found.File != nil {
			return nil, refuse(400, "there is no text in the message to edit")
		}
		changed.Method = "sendMessage"
		if err := changed.fill(body); err != nil {
			return nil, err
		}
		changed.Method = found.Method
	}
	if changed.Text == found.Text && reflect.DeepEqual(changed.Entities, found.Entities) && reflect.DeepEqual(changed.Markup, found.Markup) {
		return nil, refuse(400, "message is not modified: specified new message content and reply markup are exactly the same as a current content and reply markup of the message")
	}
	if err := s.allow(chat); err != nil {
		return nil, err
	}
	changed.Edits++
	*found = changed
	return s.shown(changed), nil
}
