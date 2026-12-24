package redact

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func TestParity_redact_text(t *testing.T) {
	golden.Run(t, "testdata/golden/text.jsonl.gz", map[string]func(golden.Case) (any, error){
		"redact": func(c golden.Case) (any, error) {
			var text string
			var secrets []string
			if err := json.Unmarshal(c.Args, &[]any{&text, &secrets}); err != nil {
				return nil, err
			}
			return NewSet(secrets...).Text(text), nil
		},
	}, golden.CompareOptions{})
}

func TestParity_redact_tool_arguments(t *testing.T) {
	golden.Run(t, "testdata/golden/arguments.jsonl.gz", map[string]func(golden.Case) (any, error){
		"redact_arguments": func(c golden.Case) (any, error) {
			var raw json.RawMessage
			var secrets []string
			if err := json.Unmarshal(c.Args, &[]any{&raw, &secrets}); err != nil {
				return nil, err
			}
			arguments, err := record.Decode(raw)
			if err != nil {
				return nil, err
			}
			clean, reason := NewSet(secrets...).Arguments(arguments)
			return record.Record{"clean": clean, "reason": reason}, nil
		},
	}, golden.CompareOptions{})
}

func TestValueRedactsNestedTextInACopy(t *testing.T) {
	set := NewSet("s3cr")
	object := record.Object{{Key: "z", Value: "s3cr"}, {Key: "a", Value: json.Number("1")}}
	original := record.Record{"list": []any{"a s3cr", true, nil}, "object": object, "names": []string{"s3cr"}, "rows": []record.Record{{"x": "s3cr"}}}
	want := record.Record{
		"list":   []any{"a " + Mask, true, nil},
		"object": record.Object{{Key: "z", Value: Mask}, {Key: "a", Value: json.Number("1")}},
		"names":  []string{Mask},
		"rows":   []record.Record{{"x": Mask}},
	}
	if got := set.Value(original); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if original["list"].([]any)[0] != "a s3cr" || object[0].Value != "s3cr" {
		t.Fatal("the original value changed")
	}
}

func TestArgumentsDoNotChangeTheOriginal(t *testing.T) {
	original := record.Record{"nested": []any{record.Record{"password": "p"}}}
	clean, reason := NewSet().Arguments(original)
	if reason != argumentsReason || reflect.DeepEqual(clean, original) {
		t.Fatalf("got %v, %q", clean, reason)
	}
	if original["nested"].([]any)[0].(record.Record)["password"] != "p" {
		t.Fatal("the original value changed")
	}
}

func TestContainsFindsKnownSecretsOnly(t *testing.T) {
	set := NewSet("", "s3cr")
	if set.Contains("nothing") || !set.Contains("has s3cr inside") || NewSet("").Contains("x") {
		t.Fatal("unexpected result")
	}
}

func TestURLPassword(t *testing.T) {
	for address, want := range map[string]string{
		"postgresql://tank:FAKE%20p%40ss@postgres:5432/tank": "FAKE%20p%40ss",
		"postgresql:///tank":     "",
		"postgresql://tank@host": "",
		"x://a:b:c@d@host/e":     "b:c@d",
		"":                       "",
	} {
		if got := URLPassword(address); got != want {
			t.Errorf("URLPassword(%q) = %q, want %q", address, got, want)
		}
	}
	if got := Unquote("FAKE%20p%40ss"); got != "FAKE p@ss" {
		t.Errorf("Unquote = %q", got)
	}
}

func logger(set *Set) (*slog.Logger, *bytes.Buffer) {
	var out bytes.Buffer
	return slog.New(NewHandler(&out, set, slog.LevelInfo)), &out
}

func TestHandlerPrintsThePythonLine(t *testing.T) {
	var out bytes.Buffer
	handler := NewHandler(&out, NewSet(), slog.LevelInfo).WithAttrs([]slog.Attr{slog.String(LoggerKey, "tank.runtime")})
	at := time.Date(2026, 12, 24, 0, 33, 42, 866_999_000, time.Local)
	for _, level := range []slog.Level{slog.LevelInfo, slog.LevelWarn, slog.LevelError, slog.LevelError + 4} {
		if err := handler.Handle(t.Context(), slog.NewRecord(at, level, "hello", 0)); err != nil {
			t.Fatal(err)
		}
	}
	want := ""
	for _, level := range []string{"INFO", "WARNING", "ERROR", "CRITICAL"} {
		want += "2026-12-24 00:33:42,866 " + level + " tank.runtime hello\n"
	}
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

func TestHandlerRedactsMessageAndAttributes(t *testing.T) {
	log, out := logger(NewSet(`se"cret`))
	log.With("a", `x se"cret`).WithGroup("g").Error("Request failed api_key="+`se"cret`,
		"error", errors.New("postgresql://reader:db-password@host/tank; Bearer other"),
		slog.Group("h", "n", 1), "empty", "")
	text := out.String()
	for _, hidden := range []string{"cret", "db-password", "other"} {
		if strings.Contains(text, hidden) {
			t.Errorf("%q is visible in %q", hidden, text)
		}
	}
	for _, shown := range []string{" ERROR tank Request failed", ` a="x [REDACTED]"`, " g.error=", " g.h.n=1", ` g.empty=""`} {
		if !strings.Contains(text, shown) {
			t.Errorf("%q is missing in %q", shown, text)
		}
	}
}

func TestHandlerLevels(t *testing.T) {
	log, out := logger(NewSet())
	log.Debug("hidden")
	log.Info("hidden", LoggerKey, "httpx")
	log.With(LoggerKey, "httpcore.connection").Info("hidden")
	log.Warn("shown", LoggerKey, "httpx")
	log.Info("shown", LoggerKey, "httpxy")
	if strings.Contains(out.String(), "hidden") || strings.Count(out.String(), "shown") != 2 {
		t.Fatalf("got %q", out.String())
	}
}

func TestPort_test_reload_preserves_old_and_new_credential_redaction(t *testing.T) {
	set := NewSet("old-generation-secret")
	log, out := logger(set)
	set.Add("new-generation-secret")
	log.Warn("Old old-generation-secret and new new-generation-secret")
	if strings.Contains(out.String(), "generation-secret") || strings.Count(out.String(), Mask) != 2 {
		t.Fatalf("got %q", out.String())
	}
}

func TestPort_test_credential_urls_are_redacted_even_when_httpx_info_enabled(t *testing.T) {
	log, out := logger(NewSet("fake-query-secret", "fake-bot-secret"))
	log.Info("GET https://api.etherscan.io/v2/api?apikey=fake-query-secret&chainid=1")
	log.Info("POST https://api.telegram.org/botfake-bot-secret/sendMessage")
	text := out.String()
	if strings.Contains(text, "fake-") || !strings.Contains(text, Mask) || !strings.Contains(text, "api.etherscan.io") {
		t.Fatalf("got %q", text)
	}
}

func TestSetIsSafeForConcurrentUse(t *testing.T) {
	set := NewSet("a-secret")
	log, out := logger(set)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 50 {
				set.Add("b-secret")
				log.Info("a-secret b-secret")
			}
		})
	}
	group.Wait()
	if strings.Contains(out.String(), "a-secret") || strings.Count(out.String(), "\n") != 400 {
		t.Fatal("lines were lost or not redacted")
	}
}
