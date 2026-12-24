package opscard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const opsChat = -100123

func vectors(name string) string {
	return filepath.Join("testdata", "golden", name+".jsonl.gz")
}

type policy struct{}

func (policy) IsFiltered(sourceID, subtype, role string) bool {
	return sourceID >= "S30" && sourceID <= "S34" || sourceID == "S25" && subtype == "commits" ||
		sourceID == "S29" && role != "ORGANIZATION"
}

func newCards(t *testing.T, change func(*config.Settings)) *Cards {
	t.Helper()
	gen := testkit.Generation(t)
	if change != nil {
		settings := gen.Settings()
		change(&settings)
		files := map[string][]byte{}
		for _, name := range []string{"sources.yaml", "thresholds.yaml"} {
			content, err := gen.Bytes(name)
			if err != nil {
				t.Fatal(err)
			}
			files[name] = content
		}
		var err error
		if gen, err = config.NewTestGeneration(settings, files, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	cards, err := New(Deps{Gen: gen, Clock: testkit.Clock(), Policy: policy{}, OpsChat: opsChat})
	if err != nil {
		t.Fatal(err)
	}
	return cards
}

func storedFacts(t *testing.T) map[string]Facts {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "facts.json"))
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]Facts{}
	if err := json.Unmarshal(content, &facts); err != nil {
		t.Fatal(err)
	}
	return facts
}

func (c *Cards) view(f Facts) any {
	f.SourceName = c.names[f.SourceID]
	view := Render(f, c.limits, testkit.Now())
	return record.Record{"code": view.Code, "status": view.Status, "html": view.HTML}
}

func TestParity_render(t *testing.T) {
	cards, facts := newCards(t, nil), storedFacts(t)
	golden.Run(t, vectors("cards"), map[string]func(golden.Case) (any, error){
		"ops_card": func(c golden.Case) (any, error) { return cards.view(facts[c.Name]), nil },
	}, golden.CompareOptions{})
}

func TestParity_source_summary(t *testing.T) {
	text := func(v any) string {
		s, _ := v.(string)
		return s
	}
	link := func(url string) any {
		if url == "" {
			return nil
		}
		return url
	}
	number := func(v any) int64 {
		n, _ := record.Int(record.Record{"n": v}, "n")
		return n
	}
	run := func(fn func(args []any) any) func(golden.Case) (any, error) {
		return func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return fn(args), nil
		}
	}
	golden.Run(t, vectors("texts"), map[string]func(golden.Case) (any, error){
		"plain": run(func(args []any) any { return plain(text(args[0]), int(number(args[1]))) }),
		"percent": run(func(args []any) any {
			share, _ := record.Float(record.Record{"n": args[0]}, "n")
			return percent(share)
		}),
		"summary": run(func(args []any) any {
			title, summary := summary(Facts{Title: text(args[0]), Body: text(args[1]), Quoted: args[2]})
			return []any{title, summary}
		}),
		"safe_link": run(func(args []any) any { return link(safeLink(text(args[0]))) }),
		"telegram_link": run(func(args []any) any {
			chat, _ := json.Number(text(args[0])).Int64()
			return link(telegramLink(MessageRef{ChatID: chat, MessageID: number(args[1])}))
		}),
	}, golden.CompareOptions{})
}

func TestDisabledCardsTouchNothing(t *testing.T) {
	for name, change := range map[string]func(*config.Settings){
		"switched off": func(s *config.Settings) { s.OpsProgressEnabled = false },
		"replay":       func(s *config.Settings) { s.OpsProgressEnabled, s.Replay = true, true },
	} {
		t.Run(name, func(t *testing.T) {
			cards, ctx := newCards(t, change), context.Background()
			if err := cards.Items(ctx, nil, "I"); err != nil {
				t.Error(err)
			}
			if err := cards.Session(ctx, nil, "S"); err != nil {
				t.Error(err)
			}
			if err := cards.Event(ctx, nil, "E"); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestTheCardsNeedTheSourcePolicy(t *testing.T) {
	_, err := New(Deps{Gen: testkit.Generation(t), Clock: testkit.Clock(), OpsChat: opsChat})
	if err == nil || err.Error() != "The Ops cards need the configuration, a clock and the source policy" {
		t.Errorf("got %v", err)
	}
}
