package read

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type market func(query string, params clickhouse.Params) ([]record.Record, error)

func (m market) Rows(_ context.Context, query string, params clickhouse.Params) ([]record.Record, error) {
	return m(query, params)
}

func TestTheSetNeedsItsParts(t *testing.T) {
	_, err := New(Deps{})
	if err == nil || !strings.HasPrefix(err.Error(), "Read tools need") {
		t.Fatal(err)
	}
}

func TestEveryReadToolIsShortened(t *testing.T) {
	var names []string
	for _, tool := range tools(t, noMarket{}).Tools() {
		if !tool.Fit || tool.Handle == nil || tool.Lock != contracts.NoLock {
			t.Errorf("%+v", tool)
		}
		names = append(names, tool.Name)
	}
	want := []string{"get_item", "search_tank_items", "list_open_events", "get_event", "get_registry", "get_token_facts"}
	if !slices.Equal(names, want) {
		t.Fatal(names)
	}
}

func handles(t *testing.T, rows ...string) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	for _, id := range rows {
		view := tools(t, noMarket{}).registry.view(record.Record{"entity_id": id})
		for _, account := range asRecords(view["x_accounts"]) {
			for _, authority := range asRecords(account["official_authorities"]) {
				handle := record.Str(account, "handle")
				found[handle] = append(found[handle], record.Str(authority, "entity_id"))
			}
		}
	}
	return found
}

func TestPort_registry_filter_returns_only_the_named_identity(t *testing.T) {
	view := tools(t, noMarket{}).registry.view(record.Record{"entity_id": "openai"})
	if entities := asRecords(view["entities"]); len(entities) != 1 || entities[0]["entity_id"] != "openai" {
		t.Fatal(entities)
	}
	for _, name := range []string{"x_accounts", "tokens", "instruments"} {
		if len(view[name].([]any)) != 0 {
			t.Errorf("%s: %v", name, view[name])
		}
	}
	authorities := handles(t, "world")["sama"]
	slices.Sort(authorities)
	if !slices.Equal(authorities, []string{"openai", "world"}) {
		t.Fatal(authorities)
	}
}

func TestDatabaseFailuresAreReported(t *testing.T) {
	down := errors.New("down")
	s := tools(t, market(func(string, clickhouse.Params) ([]record.Record, error) { return nil, down }))
	if _, err := s.readVolume(t.Context(), contracts.ToolCall{}, record.Record{"token_id": "bitcoin:BTC"}); !errors.Is(err, down) {
		t.Fatal(err)
	}
	for name, row := range map[string]record.Record{
		"time": {"at": "soon", "native": "1"}, "amount": {"at": "2026-12-24T00:00:00Z", "native": "x"},
		"dollars": {"at": "2026-12-24T00:00:00Z", "native": "1", "usd": "x"},
	} {
		s := tools(t, market(func(string, clickhouse.Params) ([]record.Record, error) { return []record.Record{row}, nil }))
		if _, err := s.readVolume(t.Context(), contracts.ToolCall{}, record.Record{"token_id": "bitcoin:BTC"}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestATokenWithoutASpotMarketAsksNoDatabase(t *testing.T) {
	s := tools(t, market(func(string, clickhouse.Params) ([]record.Record, error) { return nil, errors.New("asked") }))
	if _, err := s.readVolume(t.Context(), contracts.ToolCall{}, record.Record{"token_id": "nobody:NONE"}); err != nil {
		t.Fatal(err)
	}
}

func TestFactsNeedThePreparedVolume(t *testing.T) {
	_, err := tools(t, noMarket{}).getTokenFacts(t.Context(), nil, contracts.ToolCall{}, record.Record{}, nil)
	if fault.KindOf(err) != string(fault.RuntimeError) {
		t.Fatal(err)
	}
}

func TestABrokenUnlockIsAnError(t *testing.T) {
	for _, row := range []record.Record{
		{"date": "someday"}, {"date": "2026-12-25T00:00:00Z", "qty": "many"},
	} {
		if _, err := (schedule{row}).summary(tools(t, noMarket{}).clock.Now()); err == nil {
			t.Errorf("%v was accepted", row)
		}
	}
	if _, err := (schedule{{"date": "someday"}}).around(tools(t, noMarket{}).clock.Now()); err == nil {
		t.Error("the date was accepted")
	}
}

func TestSearchDaysAreChecked(t *testing.T) {
	now := tools(t, noMarket{}).clock.Now()
	for _, days := range []any{json.Number("0"), json.Number("91"), json.Number("-1"), true, "3", nil} {
		if _, err := since(now, record.Record{"days": days}); err == nil || err.Error() != "days must be >0 and <=90" {
			t.Errorf("%v: %v", days, err)
		}
	}
}
