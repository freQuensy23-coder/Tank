package eventtools_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const secret = "synthetic-credential-0123456789"

type set []contracts.Tool

func (s set) Tools() []contracts.Tool { return s }

func dispatcher(t *testing.T, d eventtools.Deps) *eventtools.Dispatcher {
	t.Helper()
	d.Secrets = redact.NewSet(secret)
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	made, err := eventtools.New(d)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func TestParity_FitResultAndToolFailure(t *testing.T) {
	golden.Run(t, "testdata/golden/dispatch.jsonl.gz", map[string]func(golden.Case) (any, error){
		"fitted": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			limit, _ := record.Int(record.Record{"limit": args[1]}, "limit")
			return eventtools.Fit(args[0], int(limit))
		},
		"failure": failureCase(dispatcher(t, eventtools.Deps{})),
	}, golden.CompareOptions{})
}

func failureCase(d *eventtools.Dispatcher) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		fields := record.Record{"kind": args[0], "text": args[1], "status": args[2]}
		after, _ := args[3].(string)
		status, _ := record.Int(fields, "status")
		return d.Failure(failed(record.Str(fields, "kind"), record.Str(fields, "text"), int(status), after)), nil
	}
}

func failed(kind, text string, status int, after string) error {
	switch kind {
	case "configuration":
		return fault.Config("%s", text)
	case "value":
		return fault.Value("%s", text)
	case "key":
		return fault.Key(text)
	case "type":
		return fault.Type("%s", text)
	case "deadline":
		return context.DeadlineExceeded
	case "blocked":
		return &contracts.SearchError{Code: "BLOCKED", Category: "SOURCE_ACCESS_DENIED", Text: text}
	case "limited":
		seconds, _ := strconv.Atoi(after)
		return &contracts.RateLimitedError{Text: text, After: time.Duration(seconds) * time.Second}
	case "status":
		header := http.Header{}
		if after != "" {
			header.Set("Retry-After", after)
		}
		return &httpx.StatusError{Status: status, Header: header, Text: text}
	}
	kinds := map[string]fault.Kind{
		"read-timeout": fault.ReadTimeout, "connect-timeout": fault.ConnectTimeout, "connect": fault.ConnectError,
		"redirects": fault.TooManyRedirects, "read": fault.ReadError, "protocol": fault.RemoteProtocolError,
		"decoding": fault.DecodingError, "runtime": fault.RuntimeError,
	}
	return fault.Wrap(kinds[kind], nil, "%s", text)
}

func TestFailuresOfGoErrors(t *testing.T) {
	d := dispatcher(t, eventtools.Deps{})
	unclassified := &url.Error{Op: "Get", URL: "https://example.com", Err: io.ErrUnexpectedEOF}
	_, missing := os.OpenRoot(filepath.Join(t.TempDir(), "workspace"))
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	for name, c := range map[string]struct {
		err                    error
		kind, category, status string
	}{
		"refusal":          {&contracts.Refusal{Reason: "No"}, "ValueError", "VALIDATION", "REFUSED"},
		"plain error":      {errors.New("broken"), "RuntimeError", "TOOL_EXECUTION", "ERROR"},
		"no such file":     {missing, "RuntimeError", "TOOL_EXECUTION", "ERROR"},
		"full disk":        {&fs.PathError{Op: "write", Path: "/x", Err: syscall.ENOSPC}, "RuntimeError", "TOOL_EXECUTION", "ERROR"},
		"no connection":    {refused, "ConnectError", "SOURCE_TRANSPORT", "ERROR"},
		"transport":        {unclassified, "RuntimeError", "SOURCE_TRANSPORT", "ERROR"},
		"part of a second": {&contracts.RateLimitedError{After: time.Second / 2}, "CaptureRateLimited", "SOURCE_RATE_LIMITED", "ERROR"},
	} {
		got := d.Failure(c.err)
		if got["type"] != c.kind || got["category"] != c.category || got["status"] != c.status {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := d.Failure(&contracts.Refusal{Reason: "holds " + secret}); got["reason"] !=
		"Tool input rejected; credential-bearing diagnostic withheld" {
		t.Errorf("a credential is shown: %v", got["type"])
	}
}

func TestFitRefusesWhatHasNoJSON(t *testing.T) {
	if _, err := eventtools.Fit(make(chan int), 10); err == nil {
		t.Error("a channel was accepted")
	}
}

func TestNewChecksTheTools(t *testing.T) {
	handle := func(context.Context, store.Tx, contracts.ToolCall, record.Record, any) (any, error) { return nil, nil }
	for name, sets := range map[string][]contracts.ToolSet{
		"Tool get_item is registered twice":    {set{{Name: "get_item", Handle: handle}}, set{{Name: "get_item", Handle: handle}}},
		"Tool get_event has no implementation": {set{{Name: "get_event"}}},
	} {
		if _, err := eventtools.New(eventtools.Deps{Sets: sets}); err == nil || err.Error() != name {
			t.Errorf("got %v, want %s", err, name)
		}
	}
	d := dispatcher(t, eventtools.Deps{Sets: []contracts.ToolSet{set{{Name: "get_item", Handle: handle}}}})
	if !d.Has("get_item") || d.Has("get_event") {
		t.Error("Has does not follow the registered tools")
	}
}
