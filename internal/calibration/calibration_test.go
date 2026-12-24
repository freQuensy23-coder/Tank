package calibration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type fakePolicy struct{ contracts.SourcePolicy }

func (fakePolicy) IsFiltered(sourceID, _, _ string) bool { return sourceID >= "S30" }

type fakePipeline struct{}

func (fakePipeline) FilterQuestion() contracts.Question {
	return contracts.Question{Name: "relevant", Text: "f"}
}
func (fakePipeline) RouteQuestion() contracts.Question {
	return contracts.Question{Name: "same_event", Text: "r"}
}
func (fakePipeline) FilterState(item record.Record) any { return record.Str(item, "item_id") }
func (fakePipeline) RouteState(item, event record.Record) any {
	return record.Str(item, "item_id") + "|" + record.Str(event, "event_id")
}

func (fakePipeline) Candidates(item record.Record, events []record.Record) []string {
	var found []string
	for _, event := range events {
		if event["topic"] == item["topic"] && event["lifecycle"] == "OPEN" && event["known_to_us_at"] != nil {
			found = append(found, record.Str(event, "event_id"))
		}
	}
	return found
}

type fakeClassifier struct {
	version string
	scores  record.Record
	calls   atomic.Int32
	running atomic.Int32
	most    atomic.Int32
	ask     func(ctx context.Context, key string) (float64, error)
}

func (f *fakeClassifier) PromptVersion() string { return f.version }

func (f *fakeClassifier) Score(ctx context.Context, question contracts.Question, state any) (float64, contracts.Usage, error) {
	f.calls.Add(1)
	now := f.running.Add(1)
	defer f.running.Add(-1)
	for most := f.most.Load(); now > most && !f.most.CompareAndSwap(most, now); most = f.most.Load() {
	}
	key := question.Name + "|" + state.(string)
	if f.ask != nil {
		score, err := f.ask(ctx, key)
		return score, contracts.Usage{}, err
	}
	score, _ := record.Float(f.scores, key)
	return score, contracts.Usage{TokensIn: 9}, nil
}

func service(t *testing.T, classifier *fakeClassifier, registry string) *Service {
	t.Helper()
	gen, err := config.NewTestGeneration(config.Settings{
		FoundryEndpoint: "https://unit.services.ai.azure.com/", FoundryDeployment: "decision-1",
	}, map[string][]byte{"registry.yaml": []byte(registry), "thresholds.yaml": []byte("routing_window_days: 3\n")}, "cfg", "code")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Deps{Classifier: classifier, Pipeline: fakePipeline{}, Policy: fakePolicy{}, Gen: gen})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func packetFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "packet.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParity(t *testing.T) {
	golden.Run(t, "testdata/golden/calibration.jsonl.gz", map[string]func(golden.Case) (any, error){
		"calibrate": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			classifier := &fakeClassifier{version: args[3].(string), scores: args[2].(record.Record)}
			s, output := service(t, classifier, args[1].(string)), t.TempDir()
			if _, err := s.Run(t.Context(), packetFile(t, args[0].(string)), output); err != nil {
				return nil, err
			}
			files := record.Record{}
			for _, name := range []string{"scored-items.json", "calibration-report.json", "thresholds.proposed.yaml"} {
				text, err := os.ReadFile(filepath.Join(output, name))
				if err != nil {
					return nil, err
				}
				files[name] = string(text)
			}
			return files, nil
		},
	}, golden.CompareOptions{})
}

func manyItems(t *testing.T) string {
	t.Helper()
	for _, c := range golden.Load(t, "testdata/golden/calibration.jsonl.gz") {
		if c.Name == "passing" {
			args, err := golden.Args(c)
			if err != nil {
				t.Fatal(err)
			}
			return args[0].(string)
		}
	}
	t.Fatal("no passing packet")
	return ""
}

func TestAnswersArePaidForOnce(t *testing.T) {
	path, output := packetFile(t, manyItems(t)), t.TempDir()
	classifier := &fakeClassifier{version: "p1", scores: record.Record{}}
	s := service(t, classifier, "entities: []\n")
	first, err := s.Run(t.Context(), path, output)
	if err != nil {
		t.Fatal(err)
	}
	paid := classifier.calls.Load()
	if again, err := s.Run(t.Context(), path, output); err != nil || classifier.calls.Load() != paid || !record.Equal(first, again) {
		t.Fatalf("%v, %d calls after %d", err, classifier.calls.Load(), paid)
	}
	if most := classifier.most.Load(); most > concurrency {
		t.Fatalf("%d calls at once", most)
	}
	files, err := os.ReadDir(filepath.Join(output, "usage"))
	if err != nil || len(files) != int(paid) {
		t.Fatalf("%v, %d files for %d calls", err, len(files), paid)
	}
	classifier.version = "p2"
	if _, err := s.Run(t.Context(), path, output); err != nil || classifier.calls.Load() != 2*paid {
		t.Fatalf("%v, a new prompt made %d calls", err, classifier.calls.Load()-paid)
	}
	keys := make([]string, 0, 6)
	for _, field := range Summary(first) {
		keys = append(keys, field.Key)
	}
	if strings.Join(keys, " ") != "status counts selected routing_target_90_90_met rejection_reasons best_measured_routing" {
		t.Fatalf("summary of %v", keys)
	}
}

func TestTheFirstFailureStopsTheRestAndKeepsTheAnswers(t *testing.T) {
	for name, fail := range map[string]func() (float64, error){
		"error": func() (float64, error) { return 0, errors.New("the provider is away") },
		"panic": func() (float64, error) { panic("broken") },
		"score": func() (float64, error) { return 1.5, nil },
	} {
		t.Run(name, func(t *testing.T) {
			output := t.TempDir()
			classifier := &fakeClassifier{version: "p"}
			var asked atomic.Int32
			classifier.ask = func(ctx context.Context, _ string) (float64, error) {
				switch n := asked.Add(1); {
				case n <= 5:
					return 0.5, nil
				case n == 6:
					return fail()
				}
				<-ctx.Done()
				return 0, ctx.Err()
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, err := service(t, classifier, "entities: []\n").Run(ctx, packetFile(t, manyItems(t)), output)
			if err == nil || errors.Is(err, context.Canceled) || ctx.Err() != nil {
				t.Fatalf("got %v", err)
			}
			if classifier.running.Load() != 0 || asked.Load() > 6+concurrency {
				t.Fatalf("%d calls run on, %d asked", classifier.running.Load(), asked.Load())
			}
			files, err := os.ReadDir(filepath.Join(output, "usage"))
			if err != nil || len(files) != 5 {
				t.Fatalf("%v, %d stored answers, want 5", err, len(files))
			}
			if _, err := os.Stat(filepath.Join(output, "calibration-report.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a failed run wrote a report: %v", err)
			}
		})
	}
}

func TestMessage(t *testing.T) {
	_, missing := os.ReadFile(filepath.Join(t.TempDir(), "absent"))
	for want, err := range map[string]error{
		"No items labeled relevant": refuse("No items labeled relevant"),
		"plain":                     fault.Value("plain"),
		missing.Error():             missing,
		"too long":                  fault.Wrap("ValidationError", nil, "too long"),
		"Calibration failed (KeyError); completed usage and failures are retained in the output directory":     fault.Key("source_id"),
		"Calibration failed (RuntimeError); completed usage and failures are retained in the output directory": fault.Runtime("secret"),
	} {
		if got := Message(err); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestNewNeedsItsParts(t *testing.T) {
	if _, err := New(Deps{}); fault.KindOf(err) != string(fault.ConfigurationError) {
		t.Fatalf("got %v", err)
	}
}
