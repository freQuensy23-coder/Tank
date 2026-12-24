package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/telegram"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	token = "1:fake"
	limit = 20 << 20
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func client(t *testing.T, botToken string, transport http.RoundTripper) (*telegram.Client, error) {
	t.Helper()
	gen, err := config.NewTestGeneration(config.Settings{TelegramToken: config.Secret(botToken)}, nil, "test", "test")
	must(t, err)
	return telegram.New(telegram.Deps{Gen: gen, Transport: transport})
}

func answering(t *testing.T, seen *[]map[string]any, answer func(path string) (int, []byte)) *telegram.Client {
	t.Helper()
	c, err := client(t, token, testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		path := strings.ReplaceAll(req.URL.Path, token, "TOKEN")
		row := map[string]any{"method": req.Method, "path": path}
		if req.Method == http.MethodPost {
			body, err := io.ReadAll(req.Body)
			must(t, err)
			decoded, err := golden.Decode(body)
			must(t, err)
			row["type"], row["body"] = req.Header.Get("Content-Type"), decoded
		}
		*seen = append(*seen, row)
		status, body := answer(path)
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
	}))
	must(t, err)
	return c
}

func arguments(t *testing.T, c golden.Case, into ...any) {
	t.Helper()
	var raw []json.RawMessage
	must(t, json.Unmarshal(c.Args, &raw))
	for i, target := range into {
		must(t, json.Unmarshal(raw[i], target))
	}
}

func TestParity_requests(t *testing.T) {
	golden.Run(t, "testdata/golden/client.jsonl.gz", map[string]func(c golden.Case) (any, error){
		"method":           func(c golden.Case) (any, error) { return method(t, c) },
		"download":         func(c golden.Case) (any, error) { return download(t, c) },
		"refused_download": func(c golden.Case) (any, error) { return refusedDownload(t, c) },
	}, golden.CompareOptions{})
}

func method(t *testing.T, c golden.Case) (any, error) {
	var (
		name   string
		body   map[string]any
		status int
		answer json.RawMessage
		seen   []map[string]any
		result any = true
		err    error
	)
	arguments(t, c, &name, &body, &status, &answer)
	api := answering(t, &seen, func(string) (int, []byte) { return status, answer })
	ctx := testkit.Context(t)
	switch name {
	case "getUpdates":
		var updates []contracts.RawUpdate
		updates, err = api.GetUpdates(ctx, 12, 20*time.Second)
		result = updates
	case "getMe":
		var id int64
		id, err = api.GetMe(ctx)
		result = map[string]any{"id": id}
	case "getChatMember":
		var member string
		member, err = api.Member(ctx, -1002, 5)
		result = map[string]any{"status": member, "future_field": map[string]any{"x": 1}}
	case "sendChatAction":
		err = api.Typing(ctx, -1002)
	case "answerCallbackQuery":
		text, _ := body["text"].(string)
		err = api.AnswerCallback(ctx, "77", text, body["show_alert"] == true)
	case "editMessageReplyMarkup":
		err = api.ClearButtons(ctx, -1002, 9)
	}
	if err != nil {
		var refused *contracts.TelegramAPIError
		if !errors.As(err, &refused) || refused.After != 3*time.Second || refused.Description != "secret" || refused.HTTPStatus != status {
			t.Errorf("%#v", err)
		}
		return nil, err
	}
	if name == "getChatMember" {
		for _, row := range seen {
			sent, _ := row["body"].(map[string]any)
			for _, id := range []string{"chat_id", "user_id"} {
				if number, ok := sent[id].(json.Number); ok {
					sent[id] = number.String()
				}
			}
		}
	}
	return map[string]any{"requests": seen, "result": result}, nil
}

func download(t *testing.T, c golden.Case) (any, error) {
	var (
		info   json.RawMessage
		status int
		seen   []map[string]any
	)
	arguments(t, c, &info, &status)
	args, err := golden.Args(c)
	must(t, err)
	content, _ := args[2].([]byte)
	api := answering(t, &seen, func(path string) (int, []byte) {
		if strings.HasPrefix(path, "/file/") {
			return status, content
		}
		return http.StatusOK, append(append([]byte(`{"ok":true,"result":`), info...), '}')
	})
	data, err := api.Download(testkit.Context(t), "f/1", limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"requests": seen, "content": data}, nil
}

func refusedDownload(t *testing.T, c golden.Case) (any, error) {
	var (
		status int
		seen   []map[string]any
	)
	arguments(t, c, &status)
	api := answering(t, &seen, func(string) (int, []byte) { return status, []byte(`{"ok":false}`) })
	return api.Download(testkit.Context(t), "f/1", limit)
}

func TestTheTokenIsRequired(t *testing.T) {
	_, err := client(t, "", nil)
	if fault.KindOf(err) != "ValueError" || err.Error() != "Telegram token and destination must be configured" {
		t.Fatalf("%v", err)
	}
}

func TestChatNamesBecomeNumbers(t *testing.T) {
	var seen []map[string]any
	api := answering(t, &seen, func(string) (int, []byte) { return 200, []byte(`{"ok":true,"result":{"id":-1007,"new":[]}}`) })
	id, err := api.Chat(testkit.Context(t), "-1004408952606")
	if err != nil || id != -1004408952606 || len(seen) != 0 {
		t.Fatalf("%d %v %v", id, err, seen)
	}
	if _, err := api.Chat(testkit.Context(t), ""); fault.KindOf(err) != "ValueError" || len(seen) != 0 {
		t.Fatalf("%v %v", err, seen)
	}
	id, err = api.Chat(testkit.Context(t), "@tank_alerts")
	if err != nil || id != -1007 || seen[0]["path"] != "/botTOKEN/getChat" {
		t.Fatalf("%d %v %v", id, err, seen)
	}
}

func TestTheBotIsAskedForItsIDOnce(t *testing.T) {
	var seen []map[string]any
	status := 500
	api := answering(t, &seen, func(string) (int, []byte) { return status, []byte(`{"ok":true,"result":{"id":7}}`) })
	if _, err := api.GetMe(testkit.Context(t)); err == nil {
		t.Fatal("no error")
	}
	status = 200
	for range 2 {
		if id, err := api.GetMe(testkit.Context(t)); err != nil || id != 7 {
			t.Fatalf("%d %v", id, err)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("%v", seen)
	}
}

func TestUpdatesStayRaw(t *testing.T) {
	var seen []map[string]any
	api := answering(t, &seen, func(string) (int, []byte) {
		return 200, []byte(`{"ok":true,"result":[{"update_id":5,"message":{"message_id":1,"unknown":{"a":[1.50]}}},
{"update_id":6,"callback_query":{"id":"9"},"message":null},{"update_id":7,"poll":{}}]}`)
	})
	updates, err := api.GetUpdates(testkit.Context(t), 0, time.Second)
	must(t, err)
	if len(updates) != 3 || updates[0].ID != 5 || string(updates[0].Message) != `{"message_id":1,"unknown":{"a":[1.50]}}` ||
		updates[1].Message != nil || string(updates[1].Callback) != `{"id":"9"}` || updates[2].Message != nil || updates[2].Callback != nil {
		t.Fatalf("%+v", updates)
	}
}

func TestReceipts(t *testing.T) {
	for body, want := range map[string]string{
		`{"ok":true,"result":{"message_id":4,"date":9,"reply_to_message":{"message_id":3}}}`: "",
		`{"ok":true,"result":{}}`:                 "KeyError",
		`{"ok":true}`:                             "TypeError",
		`{"ok":true,"result":{"message_id":"x"}}`: "TypeError",
		`[]`:     "AttributeError",
		`<html>`: "JSONDecodeError",
		``:       "JSONDecodeError",
		`{"ok":true,"result":{"message_id":4}} {}`: "JSONDecodeError",
	} {
		var seen []map[string]any
		api := answering(t, &seen, func(string) (int, []byte) { return 200, []byte(body) })
		receipt, err := api.SendRich(testkit.Context(t), 1, json.RawMessage(`{"a":1}`), nil)
		if fault.KindOf(err) != want {
			t.Errorf("%s: %v", body, err)
		}
		if want == "" && (receipt.MessageID != 4 || *receipt.Date != 9 || *receipt.ReplyToMessageID != 3) {
			t.Errorf("%+v", receipt)
		}
	}
}

func TestDownloadsAreLimitedByWhatArrives(t *testing.T) {
	var seen []map[string]any
	status := 200
	api := answering(t, &seen, func(path string) (int, []byte) {
		if strings.HasPrefix(path, "/file/") {
			return status, []byte("abcd")
		}
		return 200, []byte(`{"ok":true,"result":{"file_path":"a"}}`)
	})
	if _, err := api.Download(testkit.Context(t), "f", 3); !errors.Is(err, telegram.ErrFileTooLarge) {
		t.Fatalf("%v", err)
	}
	if data, err := api.Download(testkit.Context(t), "f", 4); err != nil || string(data) != "abcd" {
		t.Fatalf("%q %v", data, err)
	}
	status = 404
	_, err := api.Download(testkit.Context(t), "f", 4)
	if fault.KindOf(err) != "HTTPStatusError" || strings.Contains(err.Error(), "fake") {
		t.Fatalf("%v", err)
	}
}

type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (brokenBody) Close() error             { return nil }

func TestTransportFailuresTellWhetherTheRequestLeftAndHideTheToken(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	cases := map[string]struct {
		send    func(req *http.Request) (*http.Response, error)
		kind    string
		notSent bool
	}{
		"dial": {func(*http.Request) (*http.Response, error) { return nil, refused }, "ConnectError", true},
		"reset": {func(*http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "read", Net: "tcp", Err: errors.New("reset")}
		}, "ReadError", false},
		"closed": {func(*http.Request) (*http.Response, error) { return nil, io.EOF }, "RemoteProtocolError", false},
		"body": {func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: brokenBody{}, Request: req}, nil
		}, "RemoteProtocolError", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			api, err := client(t, token, testkit.RoundTripFunc(c.send))
			must(t, err)
			for _, err := range everySend(testkit.Context(t), api) {
				var lost *contracts.TelegramTransportError
				if !errors.As(err, &lost) || lost.Kind != c.kind || lost.NotSent != c.notSent || strings.Contains(err.Error(), "fake") {
					t.Errorf("%#v", err)
				}
			}
		})
	}
}

func everySend(ctx context.Context, api *telegram.Client) []error {
	message := int64(3)
	_, text := api.SendText(ctx, contracts.TextMessage{ChatID: 1, Text: "x"})
	_, rich := api.SendRich(ctx, 1, json.RawMessage(`{}`), &message)
	edit := api.EditText(ctx, 1, 2, "x")
	_, document := api.SendDocument(ctx, contracts.FileMessage{ChatID: 1, Filename: "a", Content: []byte("x")})
	_, photo := api.SendPhoto(ctx, contracts.FileMessage{ChatID: 1, Filename: "a", Content: []byte("x")})
	return []error{text, rich, edit, document, photo}
}

func TestATimeoutAfterTheRequestWasWrittenIsNotCalledUnsent(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	transport := testkit.Transport(t, http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		close(arrived)
		<-release
	}))
	t.Cleanup(func() { close(release) })
	api, err := client(t, token, transport)
	must(t, err)
	ctx, cancel := context.WithTimeout(testkit.Context(t), 300*time.Millisecond)
	defer cancel()
	_, err = api.SendText(ctx, contracts.TextMessage{ChatID: 1, Text: "x"})
	<-arrived
	var lost *contracts.TelegramTransportError
	if !errors.As(err, &lost) || lost.Kind != "TimeoutError" || lost.NotSent {
		t.Fatalf("%#v", err)
	}
}
