package decision1

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const testKey = "FAKE_FOUNDRY_KEY"

func ordered(row record.Record, names ...string) record.Object {
	var object record.Object
	for _, name := range names {
		value, ok := row[name]
		if !ok {
			continue
		}
		switch inner, _ := value.(record.Record); name {
		case "item":
			value = ordered(inner, "source", "author", "title", "text", "quoted")
		case "event":
			value = ordered(inner, "statement", "entities", "tokens", "stage")
		}
		object = append(object, record.Field{Key: name, Value: value})
	}
	return object
}

func client(t *testing.T, change func(s *config.Settings), transport http.RoundTripper) (*Client, error) {
	t.Helper()
	settings := config.Settings{
		FoundryEndpoint: "https://alexeym-4644-resource.services.ai.azure.com", FoundryDeployment: "decision-1",
		FoundryAPIKey: testKey,
	}
	change(&settings)
	gen, err := config.NewTestGeneration(settings, nil, "c", "v")
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{Gen: gen, Transport: transport})
}

func unchanged(*config.Settings) {}

func TestParity_classify(t *testing.T) {
	golden.Run(t, "testdata/golden/decision.jsonl.gz", map[string]func(golden.Case) (any, error){
		"ask": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			question := FilterQuestion()
			if args[0] == sameEvent {
				question = RouteQuestion()
			}
			key := testKey
			if len(args) > 4 {
				key, _ = args[4].(string)
			}
			status, _ := record.Int(record.Record{"status": args[2]}, "status")
			sent := record.Record{}
			asked, err := client(t, func(s *config.Settings) { s.FoundryAPIKey = config.Secret(key) },
				testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
					body, err := io.ReadAll(req.Body)
					sent["url"], sent["body"] = req.URL.String(), body
					sent["key"], sent["content_type"] = req.Header.Get("api-key"), req.Header.Get("Content-Type")
					answer := httptest.NewRecorder()
					answer.WriteHeader(int(status))
					_, _ = answer.Write(args[3].([]byte))
					resp := answer.Result()
					resp.Request = req
					return resp, err
				}))
			if err != nil {
				return nil, err
			}
			score, _, err := asked.Score(t.Context(), question, ordered(args[1].(record.Record), "item", "event"))
			sent["score"] = score
			return sent, err
		},
		"endpoint": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return decisionURL(args[0].(string))
		},
		"deployment": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return args[0], checkDeployment(args[0].(string))
		},
	}, golden.CompareOptions{})
}

func answering(status int, header http.Header, body string, calls *int) http.RoundTripper {
	return testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		*calls++
		answer := httptest.NewRecorder()
		for name, values := range header {
			answer.Header()[name] = values
		}
		answer.WriteHeader(status)
		_, _ = answer.WriteString(body)
		resp := answer.Result()
		resp.Request = req
		return resp, nil
	})
}

func TestUsageOfAFailedAnswerIsReported(t *testing.T) {
	for body, want := range map[string]contracts.Usage{
		`{"model":"microsoft-decision-1","answers":{},"usage":{"input_tokens":7,"output_tokens":2}}`:                {TokensIn: 7, TokensOut: 2},
		`{"model":"other","answers":{},"usage":{"input_tokens":7}}`:                                                 {TokensIn: 7},
		`{"model":"microsoft-decision-1","answers":{},"usage":{"input_tokens":99999999999,"output_tokens":"many"}}`: {TokensIn: 1<<31 - 1},
		`[]`: {},
	} {
		calls := 0
		c, err := client(t, unchanged, answering(200, nil, body, &calls))
		if err != nil {
			t.Fatal(err)
		}
		if _, usage, err := c.Score(t.Context(), FilterQuestion(), record.Object{}); err == nil || usage != want || calls != 1 {
			t.Errorf("%s: %v %v after %d calls", body, usage, err, calls)
		}
	}
}

func TestPort_redirect_cannot_forward_the_key_to_another_origin(t *testing.T) {
	calls := 0
	header := http.Header{"Location": {"https://other.example/systemone"}}
	c, err := client(t, unchanged, answering(307, header, "", &calls))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Score(t.Context(), FilterQuestion(), record.Object{}); err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestPort_replay_never_calls_foundry_without_exact_saved_score(t *testing.T) {
	calls := 0
	c, err := client(t, func(s *config.Settings) {
		s.Replay = true
	}, answering(200, nil, "{}", &calls))
	if err != nil {
		t.Fatal(err)
	}
	const want = "Replay requires stored Decision-1 score for the exact wire question and state; live classification is disabled"
	if _, _, err := c.Score(t.Context(), FilterQuestion(), record.Object{}); err == nil || err.Error() != want || calls != 0 {
		t.Fatal(err, calls)
	}
}

func TestWrongConfigurationIsRefusedAtTheStart(t *testing.T) {
	for _, change := range []func(*config.Settings){
		func(s *config.Settings) { s.FoundryEndpoint = "https://example.com" },
		func(s *config.Settings) { s.FoundryDeployment = " " },
	} {
		if _, err := client(t, change, nil); err == nil {
			t.Error("accepted")
		}
	}
}

func TestUnknownQuestionAndCancelledCall(t *testing.T) {
	calls := 0
	c, err := client(t, unchanged, answering(200, nil, "{}", &calls))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Score(t.Context(), contracts.Question{Name: "other"}, nil); err == nil || calls != 0 {
		t.Error(err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := c.Score(ctx, FilterQuestion(), record.Object{}); err == nil {
		t.Error("a cancelled call succeeded")
	}
	if c.PromptVersion() != "decision-1-v1" {
		t.Error(c.PromptVersion())
	}
}
