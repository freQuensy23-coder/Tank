package session

import (
	"context"
	"encoding/json"
	"errors"
	"syscall"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func parse(raw json.RawMessage, into ...any) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return err
	}
	if len(parts) != len(into) {
		return errors.New("unexpected number of arguments")
	}
	for i, part := range parts {
		if err := json.Unmarshal(part, into[i]); err != nil {
			return err
		}
	}
	return nil
}

func TestParity_closed_text(t *testing.T) {
	golden.Run(t, "testdata/golden/closed_text.jsonl.gz", map[string]func(golden.Case) (any, error){
		"closed_text": func(c golden.Case) (any, error) {
			var days int
			err := parse(c.Args, &days)
			return ClosedText(days), err
		},
	}, golden.CompareOptions{})
}

type outputBox struct {
	contracts.Box
	read func(path string, limit int64) ([]byte, error)
}

func (b outputBox) ReadFile(_ context.Context, path string, limit int64) ([]byte, error) {
	return b.read(path, limit)
}

type sentFiles func(filename string, content []byte, caption string) (contracts.FileResult, error)

func (f sentFiles) Send(
	_ context.Context, _, _, filename string, content []byte, caption string,
) (contracts.FileResult, error) {
	return f(filename, content, caption)
}

func answering(read func(path string, limit int64) ([]byte, error), files contracts.Files) *Service {
	return &Service{Deps: Deps{Files: files}, boxes: map[string]contracts.Box{"SES-1": outputBox{read: read}}}
}

func askFile(s *Service, trigger contracts.InputKind, args record.Record) (any, error) {
	tools := s.Tools()
	if len(tools) != 1 || tools[0].Name != "send_telegram_file" || tools[0].Handle != nil || tools[0].Lock != contracts.NoLock {
		return nil, errors.New("unexpected tools")
	}
	return tools[0].Prepare(context.Background(), contracts.ToolCall{SessionID: "SES-1", CallID: "call", Trigger: trigger}, args)
}

type tooLarge struct{}

func (tooLarge) Error() string     { return "large" }
func (tooLarge) ErrorKind() string { return tooLargeKind }

func TestParity_send_file(t *testing.T) {
	golden.Run(t, "testdata/golden/send_file.jsonl.gz", map[string]func(golden.Case) (any, error){
		"send_file": func(c golden.Case) (any, error) {
			var kind contracts.InputKind
			var args record.Record
			var size *int64
			if err := parse(c.Args, &kind, &args, &size); err != nil {
				return nil, err
			}
			var sent record.Record
			s := answering(func(path string, limit int64) ([]byte, error) {
				switch {
				case path != "/mnt/session/outputs/"+record.Str(args, "filename"):
					return nil, errors.New("wrong path " + path)
				case size == nil:
					return nil, fault.Wrap(fault.FileNotFoundError, nil, "missing")
				case *size > limit:
					return nil, tooLarge{}
				}
				return make([]byte, *size), nil
			}, sentFiles(func(filename string, content []byte, caption string) (contracts.FileResult, error) {
				sent = record.Record{"filename": filename, "bytes": len(content), "caption": caption}
				return contracts.FileResult{State: "SENT"}, nil
			}))
			_, err := askFile(s, kind, args)
			return sent, err
		},
	}, golden.CompareOptions{})
}

func TestAnswersOfSendTelegramFile(t *testing.T) {
	for _, c := range []struct {
		sent contracts.FileResult
		want string
	}{
		{contracts.FileResult{State: "SENT", MessageID: 41, Filename: "a.csv", Bytes: 3}, `{"bytes":3,"filename":"a.csv","message_id":"41","sent":true}`},
		{contracts.FileResult{State: "SENT", MessageID: 41, Filename: "a.csv", Bytes: 3, Duplicate: true}, `{"duplicate":true,"message_id":"41","sent":true}`},
		{contracts.FileResult{State: "QUEUED", Filename: "a.csv", Bytes: 3}, `{"bytes":3,"filename":"a.csv","sent":"QUEUED"}`},
	} {
		s := answering(func(string, int64) ([]byte, error) { return []byte("abc"), nil },
			sentFiles(func(string, []byte, string) (contracts.FileResult, error) { return c.sent, nil }))
		got, err := askFile(s, contracts.UserQuestion, record.Record{"filename": "a.csv"})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(got)
		if err != nil || string(raw) != c.want {
			t.Errorf("got %s, %v, want %s", raw, err, c.want)
		}
	}
}

func TestSendTelegramFileFailures(t *testing.T) {
	down := fault.Wrap("ConnectError", nil, "down")
	for name, c := range map[string]struct {
		read    error
		send    error
		state   string
		refusal bool
	}{
		"a folder is not a file": {read: &wrapped{syscall.EISDIR}, refusal: true},
		"unreadable":             {read: down},
		"telegram is down":       {send: down},
		"telegram refuses":       {state: "FAILED"},
	} {
		s := answering(func(string, int64) ([]byte, error) { return nil, c.read },
			sentFiles(func(string, []byte, string) (contracts.FileResult, error) {
				return contracts.FileResult{State: c.state}, c.send
			}))
		_, err := askFile(s, contracts.UserQuestion, record.Record{"filename": "a"})
		if err == nil || fault.IsRefusal(err) != c.refusal {
			t.Errorf("%s: %v", name, err)
		}
	}
	idle := &Service{}
	if _, err := askFile(idle, contracts.UserQuestion, record.Record{"filename": "a"}); fault.KindOf(err) != "RuntimeError" {
		t.Error(err)
	}
}

type wrapped struct{ error }

func (w *wrapped) Unwrap() error { return w.error }
