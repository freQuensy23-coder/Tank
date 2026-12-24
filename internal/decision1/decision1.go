package decision1

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	callTimeout   = 15 * time.Second
	resolvedModel = "microsoft-decision-1"
)

type Deps struct {
	Gen       *config.Generation
	Transport http.RoundTripper
}

type Client struct {
	client     *http.Client
	url        string
	deployment string
	key        config.Secret
	replay     bool
}

var _ contracts.Classifier = (*Client)(nil)

func New(d Deps) (*Client, error) {
	settings := d.Gen.Settings()
	address, err := decisionURL(settings.FoundryEndpoint)
	if err != nil {
		return nil, err
	}
	if err := checkDeployment(settings.FoundryDeployment); err != nil {
		return nil, err
	}
	return &Client{
		client: httpx.NewClient(httpx.Options{
			Connect: callTimeout, Read: callTimeout, HTTP1Only: true, UseProxyEnv: true, Transport: d.Transport,
		}),
		url: address, deployment: settings.FoundryDeployment, key: settings.FoundryAPIKey, replay: settings.Replay,
	}, nil
}

func (c *Client) PromptVersion() string { return PromptVersion }

func (c *Client) Score(ctx context.Context, question contracts.Question, state any) (float64, contracts.Usage, error) {
	if c.replay {
		return 0, contracts.Usage{}, fault.Value("Replay requires stored Decision-1 score for the exact wire question and state; live classification is disabled")
	}
	if pytext.Strip(c.key.Reveal()) == "" {
		return 0, contracts.Usage{}, fault.Value("Foundry Decision-1 requires TANK_FOUNDRY_API_KEY")
	}
	body, err := c.request(question, state)
	if err != nil {
		return 0, contracts.Usage{}, err
	}
	answer, err := c.post(ctx, body)
	if err != nil {
		return 0, contracts.Usage{}, err
	}
	return read(answer, question.Name)
}

func (c *Client) request(question contracts.Question, state any) ([]byte, error) {
	rules, err := criteria(question.Name)
	if err != nil {
		return nil, err
	}
	asked := record.Object{{Key: "type", Value: "noul"}, {Key: "instructions", Value: question.Text}, {Key: "criteria", Value: rules}}
	return record.Dumps(record.Object{
		{Key: "model", Value: c.deployment}, {Key: "state", Value: state},
		{Key: "questions", Value: record.Object{{Key: question.Name, Value: asked}}},
	}, record.Style{Compact: true})
}

func (c *Client) post(ctx context.Context, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("api-key", c.key.Reveal())
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, httpx.Classify(err)
	}
	answer, err := httpx.ReadLimited(resp, math.MaxInt64)
	if err != nil {
		return nil, httpx.Classify(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, httpx.NewStatusError(resp, answer)
	}
	return answer, nil
}

func read(answer []byte, name string) (float64, contracts.Usage, error) {
	var usage contracts.Usage
	decoded, err := record.Decode(answer)
	if err != nil {
		return 0, usage, err
	}
	data, _ := decoded.(record.Record)
	reported, counted := data["usage"].(record.Record)
	usage.TokensIn, usage.TokensOut = tokens(reported, "input_tokens"), tokens(reported, "output_tokens")
	if data["model"] != resolvedModel {
		return 0, usage, fault.Value("Decision-1 returned an unexpected resolved model for the configured deployment")
	}
	answers, answered := data["answers"].(record.Record)
	if !answered || !counted {
		return 0, usage, fault.Type("Decision-1 returned an invalid decision response")
	}
	given, _ := answers[name].(record.Record)
	score, ok := record.Float(given, "noul")
	if given["type"] != "noul" || !ok || !(score >= 0 && score <= 1) {
		return 0, usage, fault.Value("Decision-1 returned an invalid noul answer")
	}
	return score, usage, checkCost(reported["cost"])
}

func tokens(usage record.Record, name string) int32 {
	count, _ := record.Int(usage, name)
	return int32(min(max(count, 0), math.MaxInt32))
}

func checkCost(cost any) error {
	if cost == nil {
		return nil
	}
	amount, err := pydec.Parse(record.PyStr(cost))
	switch {
	case errors.Is(err, pydec.ErrNonFinite), err == nil && amount.Sign() < 0:
		return fault.Value("Invalid provider-reported Decision-1 cost")
	case err != nil:
		return fault.Wrap(fault.InvalidOperation, err, "[<class 'decimal.ConversionSyntax'>]")
	}
	return nil
}
