package outbox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/telegram"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	alertsChat int64 = -1001
	opsChat    int64 = -1002
	botToken         = "1:fake"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func generation(t testing.TB) *config.Generation {
	t.Helper()
	gen, err := config.NewTestGeneration(config.Settings{TelegramToken: botToken},
		map[string][]byte{"thresholds.yaml": []byte("update_rate_limit_s: 900\n")}, "test", "test")
	must(t, err)
	return gen
}

func telegramOver(t testing.TB, transport http.RoundTripper) contracts.TelegramClient {
	t.Helper()
	client, err := telegram.New(telegram.Deps{Gen: generation(t), Transport: transport})
	must(t, err)
	return client
}

type answer struct {
	status int
	body   []byte
}

type fixedCard struct {
	contracts.OpsCards
	html string
}

func (c fixedCard) Render(context.Context, store.Querier, string, time.Time) (string, error) {
	return c.html, nil
}

type joinedPreview struct{ contracts.TokenSheets }

func (joinedPreview) DiffPNG(_ context.Context, token, before, after string) ([]byte, error) {
	return []byte("\x89PNG preview" + token + "|" + before + "|" + after), nil
}

func seenRequest(t testing.TB, req *http.Request) map[string]any {
	kind, options, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	must(t, err)
	data, err := io.ReadAll(req.Body)
	must(t, err)
	seen := map[string]any{"method": req.Method, "path": strings.ReplaceAll(req.URL.Path, botToken, "TOKEN"), "type": kind}
	if kind == "application/json" {
		seen["body"], err = golden.Decode(data)
		must(t, err)
		return seen
	}
	form, err := multipart.NewReader(bytes.NewReader(data), options["boundary"]).ReadForm(1 << 20)
	must(t, err)
	fields := map[string]any{}
	for name, values := range form.Value {
		fields[name] = values[0]
		if name == "reply_parameters" || name == "reply_markup" {
			fields[name], err = golden.Decode([]byte(values[0]))
			must(t, err)
		}
	}
	for name, files := range form.File {
		file, err := files[0].Open()
		must(t, err)
		content, err := io.ReadAll(file)
		must(t, err)
		fields[name] = map[string]any{
			"filename": files[0].Filename, "type": files[0].Header.Get("Content-Type"), "content": content,
		}
	}
	seen["body"] = fields
	return seen
}

type bench struct {
	t    *testing.T
	seen []any
	*lane
}

func newBench(t *testing.T, html string, answers []answer) *bench {
	b := &bench{t: t}
	client := telegramOver(t, testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		b.seen = append(b.seen, seenRequest(t, req))
		next := answer{200, []byte(`{"ok":true,"result":{"message_id":42}}`)}
		if len(answers) > 0 {
			next, answers = answers[0], answers[1:]
		}
		return &http.Response{
			StatusCode: next.status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(next.body)), Request: req,
		}, nil
	}))
	box, err := New(Deps{Clock: testkit.Clock()})
	must(t, err)
	sender, err := NewSender(SenderDeps{
		Gen: generation(t), Clock: testkit.Clock(), Outbox: box, Client: client, OpsCards: fixedCard{html: html},
		TokenSheets: joinedPreview{},
	})
	must(t, err)
	for _, l := range sender.lanes {
		if l.name == telegramdb.LaneOps {
			b.lane = l
		}
	}
	return b
}

func unpack(t *testing.T, raw json.RawMessage, into ...any) {
	t.Helper()
	var parts []json.RawMessage
	must(t, json.Unmarshal(raw, &parts))
	for i, target := range into {
		must(t, json.Unmarshal(parts[i], target))
	}
}

func answersOf(t *testing.T, c golden.Case, at int) (answers []answer) {
	t.Helper()
	args, err := golden.Args(c)
	must(t, err)
	listed, _ := args[at].([]any)
	var raw []json.RawMessage
	must(t, json.Unmarshal(c.Args, &raw))
	var pairs [][]json.RawMessage
	must(t, json.Unmarshal(raw[at], &pairs))
	for i, pair := range pairs {
		next := answer{body: pair[1]}
		must(t, json.Unmarshal(pair[0], &next.status))
		if whole, _ := listed[i].([]any); len(whole) == 2 {
			if binary, ok := whole[1].([]byte); ok {
				next.body = binary
			}
		}
		answers = append(answers, next)
	}
	return answers
}

func encoded(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	must(t, err)
	return raw
}

func TestParity_requests(t *testing.T) {
	run := func(f func(t *testing.T, c golden.Case) (any, error)) func(golden.Case) (any, error) {
		return func(c golden.Case) (any, error) { return f(t, c) }
	}
	golden.Run(t, "testdata/golden/requests.jsonl.gz", map[string]func(golden.Case) (any, error){
		"card": run(cardCase), "notice": run(noticeCase), "proposal": run(proposalCase), "item": run(itemCase),
		"answer": run(answerCase), "file": run(fileCase),
	}, golden.CompareOptions{})
}

func cardCase(t *testing.T, c golden.Case) (any, error) {
	var body rows.CardBody
	var reply *int64
	unpack(t, c.Args, &body.Text, &body.RichMessage, &reply)
	b := newBench(t, "", nil)
	_, err := b.cardRequest(testkit.Context(t), alertsChat, body, reply)
	return b.seen, err
}

func noticeCase(t *testing.T, c golden.Case) (any, error) {
	var content rows.NoticeContent
	var name *string
	unpack(t, c.Args, &content.Text, &name, &content.Document)
	if name != nil {
		content.Filename = *name
	}
	b := newBench(t, "", nil)
	_, err := b.deliver(testkit.Context(t), rows.TelegramMessage{
		Kind: rows.TelegramNotice, ChatID: opsChat, Content: encoded(t, content),
	})
	return b.seen, err
}

func proposalCase(t *testing.T, c golden.Case) (any, error) {
	var id int64
	var sheet proposal
	unpack(t, c.Args, &id, &sheet.TokenID, &sheet.Before, &sheet.Markdown, &sheet.Reason)
	b := newBench(t, "", nil)
	_, err := b.proposalRequest(testkit.Context(t), opsChat, id, sheet)
	return b.seen, err
}

func itemCase(t *testing.T, c golden.Case) (any, error) {
	var expected struct {
		Requests []struct{ Body struct{ Text string } }
	}
	must(t, json.Unmarshal(c.Out, &expected))
	row := rows.TelegramMessage{Kind: rows.TelegramItem, ChatID: opsChat, ItemID: optional("i")}
	unpack(t, c.Args, &row.MessageID)
	b := newBench(t, expected.Requests[0].Body.Text, answersOf(t, c, 1))
	_, err := b.deliver(testkit.Context(t), row)
	for _, seen := range b.seen {
		body, _ := seen.(map[string]any)["body"].(map[string]any)
		body["chat_id"] = body["chat_id"].(json.Number).String()
	}
	got := map[string]any{"requests": b.seen, "error": nil, "failure": nil}
	if err != nil {
		class, final, after := b.verdict(row, err)
		got["error"] = class
		got["failure"] = map[string]any{"terminal": final, "retry_after": int(max(after, time.Second).Seconds())}
	}
	return got, nil
}

func answerCase(t *testing.T, c golden.Case) (any, error) {
	var content rows.AnswerContent
	row := rows.TelegramMessage{Kind: rows.TelegramAnswer, ChatID: opsChat}
	unpack(t, c.Args, &content.Text, &content.Entities, &row.ReplyTo)
	row.Content = encoded(t, content)
	b := newBench(t, "", answersOf(t, c, 3))
	_, err := b.deliver(testkit.Context(t), row)
	return b.seen, err
}

func fileCase(t *testing.T, c golden.Case) (any, error) {
	var content rows.FileContent
	var caption *string
	row := rows.TelegramMessage{Kind: rows.TelegramFile, ChatID: opsChat}
	unpack(t, c.Args, &content.Filename, new(any), &caption, &row.ReplyTo)
	if caption != nil {
		content.Caption = *caption
	}
	content.MIME = map[string]string{"report.csv": "text/csv", "a.txt": "text/plain"}[content.Filename]
	args, err := golden.Args(c)
	must(t, err)
	data, _ := args[1].([]byte)
	content.Path = filepath.Join(t.TempDir(), "call")
	must(t, os.WriteFile(content.Path, data, 0o600))
	row.Content = encoded(t, content)
	b := newBench(t, "", nil)
	_, err = b.deliver(testkit.Context(t), row)
	return b.seen, err
}

func TestAnUnchangedItemCardMakesNoRequest(t *testing.T) {
	b := newBench(t, "same", []answer{{503, []byte(`{"ok":false}`)}})
	ctx := testkit.Context(t)
	row := rows.TelegramMessage{ID: 1, Kind: rows.TelegramItem, ChatID: opsChat, ItemID: optional("i"), MessageID: optional(int64(5))}
	send := func(want int) error {
		t.Helper()
		_, err := b.deliver(ctx, row)
		if len(b.seen) != want {
			t.Fatalf("%d requests, want %d", len(b.seen), want)
		}
		return err
	}
	if send(1) == nil {
		t.Fatal("no error")
	}
	must(t, send(2))
	must(t, send(2))
	b.OpsCards = fixedCard{html: "other"}
	must(t, send(3))
	b.OpsCards = fixedCard{html: "same"}
	must(t, send(4))
}

func TestTheLastHtmlIsForgottenAfterAFailedEditAndBeyondTheLimit(t *testing.T) {
	var d digests
	for id := range int64(digestsKept + 1) {
		d.keep(id, digest{1})
	}
	if d.is(0, digest{1}) || !d.is(1, digest{1}) || d.is(1, digest{2}) || len(d.known) != digestsKept || d.order.Len() != digestsKept {
		t.Fatal("wrong rows are kept")
	}
	d.forget(1)
	if d.is(1, digest{1}) {
		t.Fatal("still kept")
	}
}

func TestAgeLimits(t *testing.T) {
	now := testkit.Now()
	for _, c := range []struct {
		kind  rows.TelegramKind
		key   string
		limit time.Duration
	}{
		{rows.TelegramCard, "card:E:1", day},
		{rows.TelegramAnswer, "answer:1:0", day},
		{rows.TelegramFile, "file:S:c", day},
		{rows.TelegramNotice, "heartbeat:2026-12-24", day},
		{rows.TelegramNotice, "stall:20261224T0000", day},
		{rows.TelegramNotice, "delivery-failed:1", day},
		{rows.TelegramNotice, "entry-errors:S01:x", 7 * day},
		{rows.TelegramSheetProposal, "sheet:1", 7 * day},
	} {
		row := rows.TelegramMessage{Kind: c.kind, DedupKey: c.key, CreatedAt: now}
		if tooOld(row, now.Add(c.limit-time.Microsecond)) || !tooOld(row, now.Add(c.limit)) {
			t.Errorf("%s has another limit", c.key)
		}
	}
	if tooOld(rows.TelegramMessage{Kind: rows.TelegramItem, CreatedAt: now}, now.Add(1000*day)) {
		t.Error("an item card must not expire")
	}
}

func TestRowsThatNameNothingFail(t *testing.T) {
	b := newBench(t, "", nil)
	for _, c := range []struct {
		row        rows.TelegramMessage
		class, why string
	}{
		{rows.TelegramMessage{Kind: rows.TelegramNotice}, "ValueError", "Telegram token and destination must be configured"},
		{rows.TelegramMessage{Kind: rows.TelegramCard, ChatID: 1}, "ValueError", "Delivery subject does not exist"},
		{rows.TelegramMessage{Kind: rows.TelegramItem, ChatID: 1}, "ValueError", "Delivery subject does not exist"},
		{rows.TelegramMessage{Kind: rows.TelegramQuestion, ChatID: 1}, "ValueError", "Delivery subject does not exist"},
		{rows.TelegramMessage{Kind: rows.TelegramSheetProposal, ChatID: 1}, "ValueError", "Missing token context proposal"},
		{rows.TelegramMessage{Kind: rows.TelegramFile, ChatID: 1, Content: encoded(t, rows.FileContent{Path: "/nonexistent/x"})}, "FileNotFoundError", "The file to send does not exist"},
		{rows.TelegramMessage{Kind: rows.TelegramFile, ChatID: 1, Content: encoded(t, rows.FileContent{Path: t.TempDir()})}, "OSError", "The file to send cannot be read"},
	} {
		_, err := b.deliver(testkit.Context(t), c.row)
		if class, final, _ := b.verdict(c.row, err); err == nil || class != c.class || final || err.Error() != c.why {
			t.Errorf("%s: %v", c.row.Kind, err)
		}
	}
	if len(b.seen) != 0 {
		t.Fatalf("%v", b.seen)
	}
}
