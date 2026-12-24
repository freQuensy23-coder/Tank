package webpage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const contactAgent = "Tank contact"

func generation(t *testing.T, s config.Settings) *config.Generation {
	t.Helper()
	sources, err := os.ReadFile(filepath.Join(testkit.RepoRoot(t), "config", "sources.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s.UserAgent = contactAgent
	gen, err := config.NewTestGeneration(s, map[string][]byte{"sources.yaml": sources}, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	return gen
}

type captureFunc func(ctx context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error)

func (f captureFunc) Fetch(ctx context.Context, r captureapi.FetchRequest) (captureapi.FetchResponse, error) {
	return f(ctx, r)
}

func guarded(t *testing.T) *Fetcher {
	t.Helper()
	f, err := New(Deps{
		Gen: generation(t, config.Settings{
			EtherscanAPIKey: "FAKE-secret/+ \u20ac", FoundryAPIKey: "FAKE123", TelegramToken: "123:FAKE-telegram",
		}),
		Clock: testkit.Clock(), Capture: captureFunc(nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func argument[T any](run func(T) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return run(args[0].(T))
	}
}

func TestParity_evidence_checks(t *testing.T) {
	f := guarded(t)
	golden.Run(t, "testdata/golden/checks.jsonl.gz", map[string]func(golden.Case) (any, error){
		"evidence_url": argument(func(raw string) (any, error) { return true, f.checker.Address(raw) }),
		"fetch_url": argument(func(raw string) (any, error) {
			_, err := f.checker.fetchable(raw)
			return true, err
		}),
		"evidence_bytes": argument(func(data []byte) (any, error) { return true, f.checker.Content(data) }),
		"redirect_address": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			got, err := redirected(args[0].(string), args[1].(string))
			if err != nil {
				return "Invalid URL", nil
			}
			return got.next, nil
		},
		"evidence_headers": argument(func(raw string) (any, error) {
			target, err := f.checker.fetchable(raw)
			if err != nil {
				return nil, err
			}
			headers := record.Record{}
			for name, value := range f.headers(target) {
				headers[name] = value
			}
			return headers, nil
		}),
	}, golden.CompareOptions{})
}

func TestParity_page_text(t *testing.T) {
	golden.Run(t, "testdata/golden/texts.jsonl.gz", map[string]func(golden.Case) (any, error){
		"page_text": argument(func(body []byte) (any, error) { return Text(body), nil }),
	}, golden.CompareOptions{})
}
