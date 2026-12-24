package statements

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type sent struct {
	statement string
	params    map[string]string
}

type fakeMarket struct {
	t       *testing.T
	texts   map[string]string
	answer  func(call sent) []any
	mu      sync.Mutex
	calls   []sent
	refused string
}

func statementTexts(t *testing.T) map[string]string {
	t.Helper()
	entries, err := files.ReadDir("sql")
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".sql")
		text, err := load(name)
		if err != nil {
			t.Fatal(err)
		}
		texts[text+" FORMAT JSONEachRow"] = name
	}
	return texts
}

func (f *fakeMarket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
	}
	call := sent{f.texts[string(body)], parametersOf(r.URL.Query())}
	if call.statement == "" {
		f.t.Errorf("an unknown statement was sent: %s", body)
	}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	if call.statement == f.refused {
		http.Error(w, "refused", http.StatusInternalServerError)
		return
	}
	encoder := json.NewEncoder(w)
	for _, row := range f.answer(call) {
		if err := encoder.Encode(row); err != nil {
			f.t.Error(err)
		}
	}
}

func parametersOf(query url.Values) map[string]string {
	found := map[string]string{}
	for name := range query {
		if parameter, ok := strings.CutPrefix(name, "param_"); ok {
			found[parameter] = query.Get(name)
		}
	}
	return found
}

func reader(t *testing.T, market *fakeMarket) *Reader {
	t.Helper()
	market.t, market.texts = t, statementTexts(t)
	client, err := clickhouse.New(testkit.Server(t, market).URL, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{ClickHouse: client})
}

func answerRow(statement string, stored any) map[string]any {
	row := map[string]any{}
	for name, value := range stored.(map[string]any) {
		row[name] = sentValue(value)
	}
	if statement == "book_tiers" {
		return map[string]any{"venue": row["venue"], "observed_at": row["observed_at"], "ask_p1": row["ask_p1"], "ask_impact": nil}
	}
	return row
}

func sentValue(value any) any {
	switch x := value.(type) {
	case time.Time:
		return clickhouse.Time(x)
	case []any:
		items := make([]any, len(x))
		for i, item := range x {
			items[i] = sentValue(item)
		}
		return items
	}
	return value
}

type expectedCall struct {
	statement string
	values    map[string]any
	rows      []any
}

func (e expectedCall) wants(call sent) bool {
	if e.statement != call.statement {
		return false
	}
	ids, grouped := e.values["instrument_ids"]
	if !grouped {
		return true
	}
	text, err := clickhouse.Literal(parameterList(ids.([]any)), "Array(String)")
	return err == nil && text == call.params["instrument_ids"]
}

func TestParity_evidence_parameters(t *testing.T) {
	paths, err := filepath.Glob("testdata/golden/*.jsonl.gz")
	if err != nil || len(paths) == 0 {
		t.Fatal(paths, err)
	}
	checked := map[string]int{}
	for _, path := range paths {
		for _, c := range golden.Load(t, path) {
			replayEvidence(t, c, checked)
		}
	}
	for _, name := range []string{"relative", "volume", "oi", "funding", "flow", "liquidity", "series"} {
		if checked[name+"_evidence"] == 0 {
			t.Errorf("no recorded call of %s_evidence", name)
		}
	}
}

func replayEvidence(t *testing.T, c golden.Case, checked map[string]int) {
	args, err := golden.Args(c)
	if err != nil {
		t.Fatal(err)
	}
	out, err := golden.Decode(c.Out)
	if err != nil {
		t.Fatal(err)
	}
	var calls []expectedCall
	for _, item := range args[0].([]any) {
		step := item.(map[string]any)
		if statement, called := step["call"].(string); called {
			calls = append(calls, expectedCall{statement, step["values"].(map[string]any), out.([]any)[len(calls)].([]any)})
		}
		name, _ := step["evidence"].(string)
		if name == "" || name == "supply_evidence" {
			continue
		}
		checked[name]++
		t.Run(c.Name+"/"+name, func(t *testing.T) {
			var expected []expectedCall
			for _, at := range step["calls"].([]any) {
				expected = append(expected, calls[whole(t, at)])
			}
			compareEvidence(t, step, expected)
		})
	}
}

func compareEvidence(t *testing.T, step map[string]any, expected []expectedCall) {
	market := &fakeMarket{answer: func(call sent) []any {
		var rows []any
		for _, e := range expected {
			if e.wants(call) {
				for _, row := range e.rows {
					rows = append(rows, answerRow(e.statement, row))
				}
				break
			}
		}
		return rows
	}}
	r, q := reader(t, market), requestOf(t, step)
	tiers := runEvidence(t, r, q, step)
	if len(market.calls) != len(expected) {
		t.Errorf("sent %v, want %d statements", market.calls, len(expected))
	}
	for _, call := range market.calls {
		at := slices.IndexFunc(expected, func(e expectedCall) bool { return e.wants(call) })
		if at < 0 {
			t.Errorf("%s was not expected with these instruments: %v", call.statement, call.params)
			continue
		}
		compareParameters(t, call, expected[at], q, tiers)
	}
}

func compareParameters(t *testing.T, call sent, e expectedCall, q Request, tiers []model.Tiers) {
	t.Helper()
	if e.statement == "book_tiers" {
		compareTiers(t, e.values["tiers"].([]any), tiers)
		delete(e.values, "tiers")
		delete(e.values, "names")
	}
	if e.statement == "book_fragmentation" {
		delete(e.values, "quotes")
		delete(call.params, "quotes")
	}
	wanted := parameters(e.values)
	if !slices.Equal(slices.Sorted(maps.Keys(wanted)), slices.Sorted(maps.Keys(call.params))) {
		t.Errorf("%s: parameters %v, want %v", e.statement, call.params, wanted)
	}
	for name, value := range wanted {
		if own := name == "recent_start" || name == "since" && e.statement == "funding_confirmations"; own {
			value = q.recentStart()
		}
		text, err := clickhouse.Literal(value, "")
		if err != nil {
			t.Fatal(err)
		}
		got := call.params[name]
		a, numeric := number(json.Number(text))
		b, also := number(json.Number(got))
		if text != got && (!numeric || !also || a != b) {
			t.Errorf("%s.%s: want %s, got %s", e.statement, name, text, got)
		}
	}
}

func compareTiers(t *testing.T, wanted []any, tiers []model.Tiers) {
	t.Helper()
	var c comparison
	for i, tier := range tiers {
		for n, usd := range tier.USD {
			var want any
			if text := wanted[3*i+n].(string); text != "" {
				want = json.Number(text)
			}
			c.value(tier.Window, want, usd)
		}
	}
	for _, problem := range c.problems {
		t.Error(problem)
	}
}

func rowsInto[T any](t *testing.T, name string, value any) []T {
	t.Helper()
	list, _ := value.([]any)
	rows, decode := make([]T, len(list)), newDecoder[T](name)
	for i, item := range list {
		row := answerRow(name, item)
		for column := range row {
			if _, known := decode.fields[column]; !known {
				delete(row, column)
			}
		}
		line, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		if rows[i], err = decode.row(line); err != nil {
			t.Fatal(err)
		}
	}
	return rows
}

func runEvidence(t *testing.T, r *Reader, q Request, step map[string]any) []model.Tiers {
	t.Helper()
	given, snapshot, ctx := step["given"].(map[string]any), step["snapshot"].(map[string]any), testkit.Context(t)
	windows, set := windowsOf(given["windows"]), func(name string) bool { return given[name] == true }
	var err error
	var liquidity model.LiquidityEvidence
	switch step["evidence"] {
	case "relative_evidence":
		_, err = r.Relative(ctx, q, RelativeOptions{Outcome: set("include_outcome"), Baselines: set("baselines")})
	case "volume_evidence":
		_, err = r.Volume(ctx, q, windows)
	case "oi_evidence":
		_, err = r.OI(ctx, q, OIOptions{Windows: windows, History: set("history")})
	case "funding_evidence":
		_, err = r.Funding(ctx, q, FundingOptions{Windows: windows, State: set("state")})
	case "flow_evidence":
		_, err = r.Flow(ctx, q, FlowOptions{Windows: windows, Flips: windowsOf(given["flips"])})
	case "liquidity_evidence":
		liquidity, err = r.Liquidity(ctx, q, LiquidityOptions{
			Windows: windows, State: set("state"),
			Volume: model.VolumeEvidence{Buckets: rowsInto[model.VolumeBucket](t, "volume_buckets", snapshot["buckets"])},
			Flow:   model.FlowEvidence{Spot: rowsInto[model.FlowWindow](t, "flow_windows", snapshot["spot"])},
		})
	case "series_evidence":
		_, err = r.Series(ctx, q, SeriesOptions{
			Tickers: set("tickers"), Health: set("health"), LeadLag: set("lead_lag"),
			Relative: model.RelativeEvidence{Horizons: rowsInto[model.RelativeHorizon](t, "relative_baselines", snapshot["horizons"])},
		})
	default:
		t.Fatalf("an unknown runner: %v", step["evidence"])
	}
	if err != nil {
		t.Fatal(err)
	}
	return liquidity.TierUSD
}
