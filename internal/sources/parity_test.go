package sources

import (
	"context"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type golds = map[string]func(golden.Case) (any, error)

func withArgs(run func(args []any) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return run(args)
	}
}

func text(value any) string {
	written, _ := value.(string)
	return written
}

func count(value any) int {
	n, _ := record.Int(record.Record{"n": value}, "n")
	return int(n)
}

func object(value any) record.Record {
	row, _ := value.(record.Record)
	return row
}

func offline(t *testing.T, gen *config.Generation, handler http.HandlerFunc) *Service {
	t.Helper()
	parser, err := sourceparse.New(sourceparse.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	clock := testkit.Clock()
	s, err := New(Deps{
		Store: &store.Store{}, Gen: gen, Clock: clock, Budgets: ratebudget.New(clock), SourceParser: parser,
		Transport: testkit.Transport(t, handler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func refuse(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }

func feedAt(s *Service, sourceID string, index int) *feed {
	found, _ := s.find(sourceID, nil)
	return found.feeds[index]
}

func TestParity_policy(t *testing.T) {
	policy, err := NewPolicy(testkit.Generation(t))
	if err != nil {
		t.Fatal(err)
	}
	golden.Run(t, "testdata/golden/policy.jsonl.gz", golds{
		"filtered": withArgs(func(args []any) (any, error) {
			return policy.IsFiltered(text(args[0]), text(args[1]), text(args[2])), nil
		}),
		"priority": withArgs(func(args []any) (any, error) {
			var class *rows.EventClass
			if args[3] != nil {
				named := rows.EventClass(text(args[3]))
				class = &named
			}
			return policy.Priority(text(args[0]), text(args[1]), text(args[2]), class), nil
		}),
		"organization": withArgs(func(args []any) (any, error) {
			return policy.AuthorOrganization(object(args[0]), object(args[1]))
		}),
	}, golden.CompareOptions{})
}

func TestParity_items(t *testing.T) {
	s := offline(t, testkit.Generation(t), refuse)
	golden.Run(t, "testdata/golden/items.jsonl.gz", golds{"item": withArgs(func(args []any) (any, error) {
		whole := *feedAt(s, text(args[0]), count(args[1]))
		whole.page = false
		item, err := s.item(&whole, entry{row: object(args[2]), at: testkit.Now()})
		if err != nil {
			return nil, err
		}
		var published any
		if item.PublishedAt != nil {
			published = timeprec.ISO(*item.PublishedAt)
		}
		return record.Record{
			"external_id": item.ExternalID, "feed": optional(item.Feed), "url": optional(item.URL),
			"title": optional(item.Title), "body": optional(item.Body), "content_hash": optional(item.ContentHash),
			"published_at": published, "priority": item.Priority, "filtered": s.relevance(item) == nil, "meta": item.Meta,
		}, nil
	})}, golden.CompareOptions{})
}

func optional(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func TestParity_requests(t *testing.T) {
	var got []any
	s := offline(t, testkit.Generation(t), func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		got = []any{r.Method, r.RequestURI, r.Header.Get("Content-Type"), body}
	})
	s.Capture = capture{s}
	golden.Run(t, "testdata/golden/requests.jsonl.gz", golds{
		"sent": withArgs(func(args []any) (any, error) {
			f := feedAt(s, text(args[0]), count(args[1]))
			if _, _, err := s.exchange(t.Context(), f.request, f.source.id); err != nil {
				return nil, err
			}
			return got, nil
		}),
		"path_on_the_wire": withArgs(func(args []any) (any, error) {
			_, err := s.send(t.Context(), request{method: http.MethodGet, url: text(args[0])}, "S30")
			return got[1], err
		}),
		"with_query": withArgs(func(args []any) (any, error) {
			return withQuery(text(args[0]), text(args[1]), text(args[2]))
		}),
		"next_proposals": withArgs(func(args []any) (any, error) { return skipped(text(args[0]), count(args[1])), nil }),
		"pending_query": withArgs(func(args []any) (any, error) {
			return pendingQuery(record.Strings(record.Record{"ids": args[0]}, "ids"))
		}),
	}, golden.CompareOptions{})
}

func TestParity_commands(t *testing.T) {
	gen := testkit.Generation(t)
	golden.Run(t, "testdata/golden/commands.jsonl.gz", golds{
		"report": withArgs(func(args []any) (any, error) {
			var reads []feedReads
			for _, value := range record.List(record.Record{"v": args[0]}, "v") {
				one, _ := value.([]any)
				label := text(one[0])
				read := feedReads{source: strings.Split(label, ":")[0], label: label, ok: count(one[1]), failed: count(one[2])}
				if one[3] != nil {
					failure := text(one[3])
					read.lastError = &failure
				}
				reads = append(reads, read)
			}
			return rates(reads, record.Strings(record.Record{"v": args[1]}, "v"), testkit.Now()), nil
		}),
		"probed": withArgs(func(args []any) (any, error) {
			body, _ := args[2].([]byte)
			s := offline(t, sourcesOnly(t, gen, args[0]), func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(count(args[1]))
				if _, err := w.Write(body); err != nil {
					t.Error(err)
				}
			})
			return s.Check(t.Context(), true, false)
		}),
	}, golden.CompareOptions{})
}

func sourcesOnly(t *testing.T, gen *config.Generation, sources any) *config.Generation {
	t.Helper()
	written, err := record.Dumps(record.Record{"sources": sources}, record.CanonicalStyle)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := gen.Bytes("registry.yaml")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := config.NewTestGeneration(gen.Settings(), map[string][]byte{
		"sources.yaml": written, "registry.yaml": registry, "thresholds.yaml": []byte("{}\n"),
	}, "c", "v")
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func TestTheLowestOfAllLimitsIsUsed(t *testing.T) {
	s := offline(t, testkit.Generation(t), refuse)
	if got := s.limits.hosts; !maps.Equal(got, map[string]float64{"www.sec.gov": 300}) {
		t.Error(got)
	}
	if got := feedAt(s, "S01", 0).request.limits; !slices.Equal(got, []float64{300}) {
		t.Error(got)
	}
}

var _ contracts.SourceParser = (*sourceparse.Parser)(nil)

func TestABrokenConfigurationIsRefused(t *testing.T) {
	gen := testkit.Generation(t)
	parser, _ := sourceparse.New(sourceparse.Deps{})
	for name, sources := range map[string][]any{
		"needs its own source_id": {record.Record{"source_id": "S01"}, record.Record{"source_id": "S01"}},
		"have the same url or key": {record.Record{"source_id": "S01", "feeds": []any{
			record.Record{"url": "https://e.org/a"}, record.Record{"url": "https://e.org/a"},
		}}},
		"has no url":           {record.Record{"source_id": "S01", "feeds": []any{record.Record{"key": "x"}}}},
		"needs a url or a key": {record.Record{"source_id": "S01", "feeds": []any{record.Record{"kind": "rss"}}}},
	} {
		clock := testkit.Clock()
		_, err := New(Deps{
			Store: &store.Store{}, Gen: sourcesOnly(t, gen, sources), Clock: clock, Budgets: ratebudget.New(clock),
			SourceParser: parser,
		})
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := New(Deps{}); fault.KindOf(err) != string(fault.ConfigurationError) {
		t.Error(err)
	}
	if err := offline(t, gen, refuse).Run(context.Background()); fault.KindOf(err) != string(fault.ConfigurationError) {
		t.Error(err)
	}
}
