package botapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type Object = map[string]any

const (
	MostUpload   = 50 << 20
	MostPhoto    = 10 << 20
	MostDownload = 20 << 20
	mostUpdates  = 100
)

type Message struct {
	Chat, ID, Thread, ReplyTo int64
	Method, Text              string
	Entities                  []Entity
	Rich                      any
	Markup                    any
	Filename                  string
	File                      []byte
	Silent, Deleted           bool
	Edits                     int
}

type Chat struct {
	ID       int64
	Name     string
	Forum    bool
	Refusal  string
	PerMin   int
	Members  map[int64]string
	messages []*Message
	next     int64
	recent   []time.Duration
}

type Fault struct {
	Chat        int64
	Status      int
	Description string
	RetryAfter  int
	Raw         string
	Accept      bool
	Hang        bool
}

type Request struct {
	Method string
	Status int
	Reason string
	Body   Object
	At     time.Duration
}

type file struct {
	path string
	data []byte
	size int64
}

type Server struct {
	t     testing.TB
	Token string
	BotID int64
	clock clock.System

	mu        sync.Mutex
	chats     map[int64]*Chat
	updates   []Object
	nextID    int64
	poll      int
	files     map[string]file
	callbacks map[string]bool
	faults    map[string][]Fault
	requests  []Request
	answered  []Object
}

func New(t testing.TB, token string) *Server {
	number, _, _ := strings.Cut(token, ":")
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		t.Fatalf("token %q has no number", number)
	}
	return &Server{
		t: t, Token: token, BotID: id, chats: map[int64]*Chat{}, nextID: 700, files: map[string]file{},
		callbacks: map[string]bool{}, faults: map[string][]Fault{},
	}
}

func (s *Server) Transport() http.RoundTripper { return testkit.Transport(s.t, s) }

func (s *Server) AddChat(chat Chat) *Chat {
	s.mu.Lock()
	defer s.mu.Unlock()
	made := &chat
	if made.Members == nil {
		made.Members = map[int64]string{}
	}
	made.next = 1000 + int64(len(s.chats))*100000
	s.chats[made.ID] = made
	return made
}

func (s *Server) Fail(method string, faults ...Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[method] = append(s.faults[method], faults...)
}

func (s *Server) Refuse(chat int64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chats[chat].Refusal = reason
}

func (s *Server) Messages(chat int64) (found []Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.chats[chat].messages {
		if m.Method != "" {
			found = append(found, *m)
		}
	}
	return found
}

func (s *Server) Message(chat, id int64) *Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.find(chat, id); m != nil {
		found := *m
		return &found
	}
	return nil
}

func (s *Server) Requests(method string) (found []Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.requests {
		if method == "" || r.Method == method {
			found = append(found, r)
		}
	}
	return found
}

func (s *Server) Callbacks() []Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.answered)
}

func (s *Server) Delete(chat, id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.find(chat, id); m != nil {
		m.Deleted = true
	}
}

func (s *Server) AddFile(id, name string, data []byte, size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[id] = file{path: "documents/" + name, data: data, size: size}
}

func (s *Server) find(chat, id int64) *Message {
	known := s.chats[chat]
	if known == nil {
		return nil
	}
	for _, m := range known.messages {
		if m.ID == id {
			return m
		}
	}
	return nil
}

func (s *Server) Say(chat, user, replyTo int64, extra Object) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := s.chats[chat]
	known.next++
	message := Object{
		"message_id": known.next, "date": 1782259200 + known.next, "chat": Object{"id": chat, "type": "supergroup", "title": known.Name},
		"from": Object{"id": user, "is_bot": false, "first_name": "Reader"},
	}
	if replied := s.find(chat, replyTo); replied != nil {
		message["reply_to_message"] = s.shown(*replied)
	}
	for name, value := range extra {
		message[name] = value
	}
	known.messages = append(known.messages, &Message{Chat: chat, ID: known.next})
	s.push(Object{"message": message})
	return known.next
}

func (s *Server) shown(m Message) Object {
	made := Object{"message_id": m.ID, "date": 1, "chat": Object{"id": m.Chat, "type": "supergroup"}}
	if m.Method == "" {
		made["from"] = Object{"id": 9, "is_bot": false}
		return made
	}
	made["from"] = Object{"id": s.BotID, "is_bot": true, "username": "tank_bot"}
	switch {
	case m.Rich != nil:
		made["rich_message"] = m.Rich
	case m.File != nil:
		made["caption"] = m.Text
	default:
		made["text"] = m.Text
	}
	return made
}

func (s *Server) Click(chat, user, messageID int64, data string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strconv.FormatInt(4000000000000+s.nextID, 10)
	s.callbacks[id] = true
	s.push(Object{"callback_query": Object{
		"id": id, "from": Object{"id": user, "is_bot": false}, "chat_instance": "1", "data": data,
		"message": Object{"message_id": messageID, "date": 1, "chat": Object{"id": chat, "type": "supergroup"}},
	}})
	return id
}

func (s *Server) Expire(callback string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.callbacks, callback)
}

func (s *Server) Update(update Object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.push(update)
}

func (s *Server) push(update Object) {
	s.nextID++
	update["update_id"] = s.nextID
	s.updates = append(s.updates, update)
}

func (s *Server) Unconfirmed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.updates)
}

type refusal struct {
	status     int
	reason     string
	retryAfter int
}

func (r *refusal) Error() string { return r.reason }

func refuse(status int, format string, args ...any) error {
	names := map[int]string{400: "Bad Request: ", 403: "Forbidden: ", 409: "Conflict: ", 429: "Too Many Requests: "}
	return &refusal{status: status, reason: names[status] + fmt.Sprintf(format, args...)}
}

func (s *Server) ServeHTTP(out http.ResponseWriter, req *http.Request) {
	if path, isFile := strings.CutPrefix(req.URL.Path, "/file/bot"+s.Token+"/"); isFile {
		s.download(out, path)
		return
	}
	method, known := strings.CutPrefix(req.URL.Path, "/bot"+s.Token+"/")
	if !known {
		reply(out, http.StatusNotFound, Object{"ok": false, "error_code": 404, "description": "Not Found"})
		return
	}
	body, err := read(req)
	made := Request{Method: method, Body: body, At: s.clock.Mono()}
	fault, failing := s.fault(method, number(body, "chat_id"))
	var result any
	if err == nil && (!failing || fault.Accept) {
		result, err = s.call(req.Context(), method, body)
	}
	if failing {
		s.broken(out, req, made, fault)
		return
	}
	status, answer := http.StatusOK, Object{"ok": true, "result": result}
	if err != nil {
		refused, isRefusal := err.(*refusal)
		if !isRefusal {
			refused = &refusal{status: http.StatusBadRequest, reason: "Bad Request: " + err.Error()}
		}
		status = refused.status
		answer = Object{"ok": false, "error_code": status, "description": refused.reason}
		if refused.retryAfter > 0 {
			answer["description"] = "Too Many Requests: retry after " + strconv.Itoa(refused.retryAfter)
			answer["parameters"] = Object{"retry_after": refused.retryAfter}
		}
		made.Reason, _ = answer["description"].(string)
	}
	made.Status = status
	s.note(made)
	reply(out, status, answer)
}

func (s *Server) note(made Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, made)
}

func (s *Server) fault(method string, chat int64) (Fault, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.IndexFunc(s.faults[method], func(f Fault) bool { return f.Chat == 0 || f.Chat == chat })
	if next < 0 {
		return Fault{}, false
	}
	found := s.faults[method][next]
	s.faults[method] = slices.Delete(s.faults[method], next, next+1)
	return found, true
}

func (s *Server) broken(out http.ResponseWriter, req *http.Request, made Request, fault Fault) {
	made.Status, made.Reason = fault.Status, fault.Description
	s.note(made)
	switch {
	case fault.Hang:
		<-req.Context().Done()
	case fault.Raw != "":
		out.WriteHeader(fault.Status)
		_, _ = io.WriteString(out, fault.Raw)
		return
	case fault.Status != 0:
		answer := Object{"ok": false, "error_code": fault.Status, "description": fault.Description}
		if fault.RetryAfter > 0 {
			answer["parameters"] = Object{"retry_after": fault.RetryAfter}
		}
		reply(out, fault.Status, answer)
		return
	}
	panic(http.ErrAbortHandler)
}

func reply(out http.ResponseWriter, status int, answer Object) {
	out.Header().Set("Content-Type", "application/json")
	out.WriteHeader(status)
	_ = json.NewEncoder(out).Encode(answer)
}

func (s *Server) download(out http.ResponseWriter, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, one := range s.files {
		if one.path == path {
			_, _ = out.Write(one.data)
			return
		}
	}
	out.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(out, `{"ok":false,"error_code":404,"description":"Not Found"}`)
}

type sentFile struct {
	name string
	data []byte
}

func read(req *http.Request) (Object, error) {
	body := Object{}
	kind, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		decoder := json.NewDecoder(req.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil && err != io.EOF {
			return nil, refuse(400, "can't parse JSON object")
		}
		return body, nil
	}
	if err := req.ParseMultipartForm(MostUpload * 2); err != nil {
		return nil, refuse(400, "can't parse multipart form: %v", err)
	}
	for name, values := range req.MultipartForm.Value {
		body[name] = values[0]
	}
	for name, files := range req.MultipartForm.File {
		opened, err := files[0].Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(opened)
		if err != nil {
			return nil, err
		}
		body[name] = sentFile{name: files[0].Filename, data: data}
	}
	return body, nil
}

func (s *Server) updatesFor(ctx context.Context, body Object) (any, error) {
	offset, timeout := number(body, "offset"), number(body, "timeout")
	limit := number(body, "limit")
	if limit <= 0 || limit > mostUpdates {
		limit = mostUpdates
	}
	s.mu.Lock()
	s.poll++
	mine := s.poll
	s.updates = slices.DeleteFunc(s.updates, func(u Object) bool { return u["update_id"].(int64) < offset })
	s.mu.Unlock()
	for until := s.clock.Mono() + time.Duration(timeout)*time.Second; ; {
		s.mu.Lock()
		current, waiting := s.poll, slices.Clone(s.updates[:min(int64(len(s.updates)), limit)])
		s.mu.Unlock()
		if current != mine {
			return nil, refuse(409, "terminated by other getUpdates request; make sure that only one bot instance is running")
		}
		if len(waiting) > 0 {
			return waiting, nil
		}
		if s.clock.Mono() >= until || s.clock.Sleep(ctx, 5*time.Millisecond) != nil {
			return []Object{}, nil
		}
	}
}
