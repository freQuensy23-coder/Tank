package calibration

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	concurrency  = 8
	callTimeout  = 30 * time.Second
	providerPath = "/providers/microsoft/v1/systemone"
	served       = "microsoft-decision-1"
)

type PipelinePort interface {
	FilterQuestion() contracts.Question
	RouteQuestion() contracts.Question
	FilterState(item record.Record) any
	RouteState(item, event record.Record) any
	Candidates(item record.Record, events []record.Record) []string
}

type Deps struct {
	Classifier contracts.Classifier
	Pipeline   PipelinePort
	Policy     contracts.SourcePolicy
	Gen        *config.Generation
}

type Service struct {
	classifier contracts.Classifier
	pipeline   PipelinePort
	policy     contracts.SourcePolicy
	gen        *config.Generation
	endpoint   string
	model      string
}

func New(d Deps) (*Service, error) {
	if d.Classifier == nil || d.Pipeline == nil || d.Policy == nil || d.Gen == nil {
		return nil, fault.Config("The calibration needs a classifier, the pipeline, the source policy and a configuration")
	}
	settings := d.Gen.Settings()
	return &Service{
		classifier: d.Classifier, pipeline: d.Pipeline, policy: d.Policy, gen: d.Gen, model: settings.FoundryDeployment,
		endpoint: strings.TrimRight(settings.FoundryEndpoint, "/") + providerPath,
	}, nil
}

func (s *Service) Run(ctx context.Context, packetPath, outputDir string) (record.Object, error) {
	raw, err := os.ReadFile(packetPath)
	if err != nil {
		return nil, err
	}
	p, err := loadPacket(raw, s.policy)
	if err != nil {
		return nil, err
	}
	days := math.Floor(p.window.Hours() / 24)
	if s.gen.ThresholdFloat("routing_window_days", defaultWindowDays) != days {
		return nil, refuse("Packet routing window differs from config routing_window_days")
	}
	generation, err := s.generation(raw, int(days))
	if err != nil {
		return nil, err
	}
	answers := cache{dir: filepath.Join(outputDir, "usage")}
	if err := os.MkdirAll(answers.dir, 0o755); err != nil {
		return nil, err
	}
	s.selectCandidates(p)
	if err := s.score(ctx, p, answers); err != nil {
		return nil, err
	}
	result, err := reportOf(p.datasetID, p.items, generation)
	if err != nil {
		return nil, err
	}
	return result, writeFiles(outputDir, p, result)
}

func (s *Service) generation(raw []byte, days int) (record.Object, error) {
	registry, err := s.gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	digest, err := record.SHA256(registry)
	if err != nil {
		return nil, err
	}
	return record.Object{
		{Key: "packet_sha256", Value: record.SHA256Bytes(raw)}, {Key: "code_version", Value: s.gen.CodeVersion()},
		{Key: "config_version", Value: s.gen.ConfigVersion()}, {Key: "prompt_version", Value: s.classifier.PromptVersion()},
		{Key: "registry_sha256", Value: digest}, {Key: "routing_window_days", Value: days},
		{Key: "classifier_endpoint", Value: s.endpoint}, {Key: "classifier_request_model", Value: s.model},
		{Key: "classifier_resolved_models", Value: []any{served}},
	}, nil
}

func (s *Service) selectCandidates(p *packet) {
	last := map[string]time.Time{}
	for _, row := range p.items {
		if row.routed {
			var open []record.Record
			for _, id := range sortedKeys(last) {
				if !last[id].Before(row.at.Add(-p.window)) {
					event := record.CloneRecord(p.events[id])
					event["lifecycle"] = "OPEN"
					open = append(open, event)
				}
			}
			for _, id := range s.pipeline.Candidates(row.source, open) {
				row.candidates = append(row.candidates, candidate{eventID: id})
			}
		}
		if row.eventID != "" {
			last[row.eventID] = row.at
		}
	}
}

func (s *Service) score(ctx context.Context, p *packet, answers cache) error {
	calls, ctx := errgroup.WithContext(ctx)
	calls.SetLimit(concurrency)
	ask := func(target *float64, itemID string, question contracts.Question, state func() any) {
		calls.Go(func() (err error) {
			defer func() {
				if caught := recover(); caught != nil {
					err = fault.Runtime("A calibration call panicked: %v", caught)
				}
			}()
			if err := ctx.Err(); err != nil {
				return err
			}
			*target, err = s.answer(ctx, answers, itemID, question, state())
			return err
		})
	}
	for _, row := range p.items {
		ask(&row.score, row.id, s.pipeline.FilterQuestion(), func() any { return s.pipeline.FilterState(row.source) })
		for i := range row.candidates {
			c := &row.candidates[i]
			ask(&c.score, row.id, s.pipeline.RouteQuestion(), func() any {
				return s.pipeline.RouteState(row.source, p.events[c.eventID])
			})
		}
	}
	return calls.Wait()
}

func (s *Service) answer(ctx context.Context, answers cache, itemID string, question contracts.Question, state any) (float64, error) {
	request := record.Object{
		{Key: "item_id", Value: itemID}, {Key: "model", Value: s.model}, {Key: "endpoint", Value: s.endpoint},
		{Key: "prompt_version", Value: s.classifier.PromptVersion()}, {Key: "question", Value: question.Name},
		{Key: "text", Value: question.Text}, {Key: "state", Value: state},
	}
	key, err := record.SHA256(request)
	if err != nil {
		return 0, err
	}
	score, found, err := answers.get(key)
	if err != nil || found {
		return score, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	score, usage, err := s.classifier.Score(ctx, question, state)
	if err != nil {
		return 0, err
	}
	if !(score >= 0 && score <= 1) {
		return 0, fault.Value("Decision-1 returned invalid score or unexpected resolved model")
	}
	return answers.put(key, record.Object{
		{Key: "usage_id", Value: key}, {Key: "item_id", Value: itemID}, {Key: "question", Value: question.Name},
		{Key: "requested_model_id", Value: s.model}, {Key: "endpoint", Value: s.endpoint},
		{Key: "prompt_version", Value: s.classifier.PromptVersion()}, {Key: "score", Value: score},
		{Key: "input_tokens", Value: int(usage.TokensIn)}, {Key: "output_tokens", Value: int(usage.TokensOut)},
	})
}

func Message(err error) string {
	var syntax *json.SyntaxError
	var path *fs.PathError
	var link *os.LinkError
	switch kind := fault.KindOf(err); kind {
	case string(PacketError), "ValueError", string(fault.ConfigurationError), "JSONDecodeError", "UnicodeDecodeError":
		return err.Error()
	default:
		if errors.As(err, &path) || errors.As(err, &link) || errors.As(err, &syntax) {
			return err.Error()
		}
		return "Calibration failed (" + kind + "); completed usage and failures are retained in the output directory"
	}
}
