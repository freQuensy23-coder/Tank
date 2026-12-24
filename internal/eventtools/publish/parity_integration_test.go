//go:build integration

package publish_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type played struct{ *scenario.World }

func answer(result record.Record, status rows.ToolStatus, text string) {
	name := "refused"
	if status == rows.ToolOK {
		name = "text"
	}
	result[name] = text
}

func fresh(given any) map[string]record.Record {
	truths := map[string]record.Record{}
	all, _ := given.(record.Record)
	for token := range all {
		truths[token] = record.Map(all, token)
	}
	return truths
}

func argument(step []any, n int) string {
	if n >= len(step) || step[n] == nil {
		return ""
	}
	return record.PyStr(step[n])
}

func (p played) decide(step []any) record.Record {
	token := argument(step, 1)
	p.Market.Captured, p.Truth.Fresh = []string{}, map[string]record.Record{}
	if truth, given := step[2].(record.Record); given {
		p.Truth.Fresh[token] = truth
	}
	shown := p.Dispatch("get_decision", record.Record{"token_id": token})
	result := record.Record{"conditions": p.conditions(), "captured": p.Market.Captured}
	answer(result, shown.Status, shown.Text)
	return result
}

func (p played) conditions() []string {
	snapshot, err := eventsdb.Load(testkit.Context(p.T), p.Store, scenario.Event)
	scenario.Must(p.T, err)
	conditions := []string{}
	for _, watch := range snapshot.Watches {
		if watch.Kind != rows.WatchMetric {
			continue
		}
		view, kept := eventdom.WatchView(watch), record.Record{}
		for _, name := range []string{
			"token_id", "role", "human_text", "expr", "status", "created_at", "expires_at", "fired_at",
		} {
			kept[name] = view[name]
		}
		text, err := record.Canonical(kept)
		scenario.Must(p.T, err)
		conditions = append(conditions, text)
	}
	slices.Sort(conditions)
	return conditions
}

func (p played) market(step []any) record.Record {
	p.Market.Captured, p.Truth.Fresh = []string{}, fresh(step[2])
	shown := p.Dispatch("get_market_truth", step[1])
	result := record.Record{"captured": p.Market.Captured}
	answer(result, shown.Status, shown.Text)
	if shown.Status != rows.ToolOK {
		return result
	}
	folder := filepath.Join(p.Folder, "workspace", "market_truth")
	files := record.Record{}
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		p.T.Fatal(err)
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		scenario.Must(p.T, err)
		files[entry.Name()] = string(content)
	}
	scenario.Must(p.T, os.RemoveAll(folder))
	result["files"] = files
	return result
}

func (p played) publish(step []any) record.Record {
	before := len(p.Cards())
	shown := p.Dispatch("publish_card", step[1], argument(step, 2), argument(step, 3))
	result := record.Record{}
	answer(result, shown.Status, shown.Text)
	cards, messages := p.Cards(), p.Messages()
	if len(cards) == before {
		return result
	}
	card, message := cards[len(cards)-1], messages[len(messages)-1]
	rich, err := record.Decode(card.Body.RichMessage)
	scenario.Must(p.T, err)
	result["card"] = record.Record{
		"version": card.Version, "kind": string(card.Kind), "text": card.Body.Text, "rich": rich, "shown": card.TokenIDs,
		"immediate": card.Immediate, "terminal": card.Evidence["terminal_correction"],
		"due": timeprec.ISO(message.NextAttemptAt),
	}
	return result
}

func (p played) step(step []any) any {
	switch step[0] {
	case "decide":
		return p.decide(step)
	case "market":
		return p.market(step)
	case "publish":
		return p.publish(step)
	case "fire":
		p.Fire(argument(step, 1), argument(step, 2))
	case "expire":
		p.Expire(argument(step, 1))
	case "wait":
		seconds, _ := record.Float(record.Record{"s": step[1]}, "s")
		p.Wait(seconds)
	case "event":
		p.ChangeEvent(step[1].(record.Record))
	case "map":
		p.SetMap(step[1].(record.Record))
	case "reading":
		p.AddReading(step[1].(record.Record))
	case "truth":
		p.AddStored(step[1].(record.Record))
	case "sent":
		p.Send()
	case "failed":
		p.Fail()
	case "confirm":
		p.ConfirmMilestone()
	default:
		p.T.Fatalf("unknown step %v", step[0])
	}
	return nil
}

func parsed(value any) (any, error) {
	switch value := value.(type) {
	case record.Record:
		for name, child := range value {
			text, isText := child.(string)
			var err error
			if isText && (name == "text" || name == "refused" || strings.HasSuffix(name, ".json")) &&
				strings.HasPrefix(text, "{") {
				if value[name], err = record.Decode([]byte(text)); err != nil {
					return nil, err
				}
				withoutPrecision(value[name])
				continue
			}
			if value[name], err = parsed(child); err != nil {
				return nil, err
			}
		}
	case []any:
		for i, child := range value {
			var err error
			if value[i], err = parsed(child); err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}

func withoutPrecision(value any) {
	switch value := value.(type) {
	case record.Record:
		for name, child := range value {
			if strings.Contains(name+"_", "_prec_") {
				delete(value, name)
				continue
			}
			withoutPrecision(child)
		}
	case []any:
		for _, child := range value {
			withoutPrecision(child)
		}
	}
}

func normal(t *testing.T, value any) json.RawMessage {
	t.Helper()
	text, err := record.Canonical(value)
	scenario.Must(t, err)
	decoded, err := record.Decode([]byte(text))
	scenario.Must(t, err)
	shown, err := parsed(decoded)
	scenario.Must(t, err)
	text, err = record.Canonical(shown)
	scenario.Must(t, err)
	return json.RawMessage(text)
}

func replay(t *testing.T, file string) {
	t.Helper()
	p := played{scenario.New(t)}
	for _, c := range golden.Load(t, "testdata/golden/"+file+".jsonl.gz") {
		t.Run(c.Name, func(t *testing.T) {
			p.T = t
			if c.Error != nil {
				t.Fatalf("recorded %s", c.Error.Text)
			}
			args, err := record.Decode(c.Args)
			scenario.Must(t, err)
			out, err := record.Decode(c.Out)
			scenario.Must(t, err)
			given := args.([]any)
			p.Reset()
			p.Build(given[0].(record.Record))
			for n, step := range given[1].([]any) {
				got := p.step(step.([]any))
				if got == nil {
					continue
				}
				if problem := golden.Diff(normal(t, out.([]any)[n]), normal(t, got), golden.CompareOptions{}); problem != "" {
					t.Fatal(fmt.Sprintf("step %d %v\n%s", n, step.([]any)[0], problem))
				}
			}
		})
	}
}

func TestParity_get_decision(t *testing.T) { replay(t, "decisions") }

func TestParity_publish_card(t *testing.T) { replay(t, "publications") }

func TestParity_preliminary_cards(t *testing.T) { replay(t, "leads") }

func TestParity_shown_tokens(t *testing.T) { replay(t, "selections") }

func TestParity_get_market_truth(t *testing.T) { replay(t, "markets") }

func TestParity_random_events(t *testing.T) { replay(t, "random") }
