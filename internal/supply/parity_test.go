package supply

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func jsonInt(text string) json.Number { return json.Number(text) }

type still struct{ *clock.Fake }

func (still) Sleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

type answers struct {
	asked  []string
	replay map[string][]any
}

func (a *answers) RoundTrip(request *http.Request) (*http.Response, error) {
	params := request.URL.Query()
	params.Del("apikey")
	name := "https://" + request.URL.Host + request.URL.Path
	if len(params) > 0 {
		name += "?" + params.Encode()
	}
	a.asked = append(a.asked, name)
	answer, known := a.replay[name]
	if !known {
		answer = []any{json.Number("404"), "absent"}
	}
	status, _ := answer[0].(json.Number).Int64()
	if status == 0 {
		return nil, &dialError{}
	}
	response := &http.Response{StatusCode: int(status), Header: http.Header{}, Request: request,
		Body: io.NopCloser(strings.NewReader(answer[1].(string)))}
	if status == http.StatusTooManyRequests {
		response.Header.Set("Retry-After", "1")
	}
	return response, nil
}

type dialError struct{}

func (*dialError) Error() string     { return "down" }
func (*dialError) ErrorKind() string { return "ConnectError" }

type harness struct {
	*Reader
	clock *clock.Fake
	web   *answers
	saved []rows.SupplyObs
	logs  bytes.Buffer
}

func newHarness(t *testing.T, documents record.Record, key string, replay map[string][]any) *harness {
	t.Helper()
	files := map[string][]byte{}
	for name, document := range documents {
		text, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		files[name+".yaml"] = text
	}
	gen, err := config.NewTestGeneration(config.Settings{EtherscanAPIKey: config.Secret(key)}, files, "config", "code")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{clock: testkit.Clock(), web: &answers{replay: replay}}
	stands := still{h.clock}
	h.Reader, err = New(Deps{
		Store: &store.Store{}, Gen: gen, Clock: stands, Budgets: ratebudget.New(stands), Transport: h.web,
		Log: slog.New(redact.NewHandler(&h.logs, redact.NewSet(), slog.LevelInfo)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.resumed = true
	h.save = func(_ context.Context, obs rows.SupplyObs) error {
		h.saved = append(h.saved, obs)
		return nil
	}
	return h
}

func (h *harness) lines() []any {
	found := []any{}
	for line := range strings.Lines(h.logs.String()) {
		level, message, _ := strings.Cut(line, " "+loggerName+" ")
		fields := strings.Fields(level)
		found = append(found, fields[len(fields)-1]+" "+strings.TrimSpace(message))
	}
	h.logs.Reset()
	return found
}

func (h *harness) rows() []any {
	found := []any{}
	for _, obs := range h.saved {
		found = append(found, record.Record{
			"token_id": obs.TokenID, "kind": string(obs.Kind), "chain": obs.Chain, "reason": obs.Reason, "payload": obs.Payload,
		})
	}
	h.saved = nil
	return found
}

func (h *harness) state() []any {
	names := map[rows.SupplyKind]string{
		rows.SupplyUnlocks: "unlocks", rows.SupplyInventory: "inventory", rows.SupplyLending: "lending",
		rows.SupplyChainLiquidity: "chain_liquidity", rows.SupplyFundamentals: "fundamentals",
	}
	var found [][]string
	for at, when := range h.refreshed {
		found = append(found, []string{at.tokenID, names[at.kind], when.Format("2006-01-02T15:04:05+00:00")})
	}
	slices.SortFunc(found, slices.Compare)
	listed := []any{}
	for _, row := range found {
		listed = append(listed, row)
	}
	return listed
}

func TestParity(t *testing.T) {
	golden.Run(t, "testdata/golden/supply.jsonl.gz", map[string]func(golden.Case) (any, error){
		"supply_passes": func(c golden.Case) (any, error) {
			var args struct {
				Documents, Answers json.RawMessage
				Key                *string
				Passes             []struct {
					After int      `json:"after_s"`
					Hot   []string `json:"hot"`
				}
			}
			if err := json.Unmarshal(c.Args, &args); err != nil {
				return nil, err
			}
			documents, err := record.DecodeRecord(args.Documents)
			if err != nil {
				return nil, err
			}
			listed, err := record.DecodeRecord(args.Answers)
			if err != nil {
				return nil, err
			}
			replay := map[string][]any{}
			for name, answer := range listed {
				replay[name] = answer.([]any)
			}
			key := "FAKE-etherscan-key"
			if bytes.Contains(c.Args, []byte(`"key":null`)) {
				key = ""
			}
			h := newHarness(t, documents, key, replay)
			results := []any{}
			for _, pass := range args.Passes {
				h.clock.Advance(time.Duration(pass.After) * time.Second)
				hot := map[string]bool{}
				for _, token := range pass.Hot {
					hot[token] = true
				}
				if err := h.pass(t.Context(), hot); err != nil {
					return nil, err
				}
				asked := append([]string{}, h.web.asked...)
				h.web.asked = nil
				results = append(results, record.Record{"asked": asked, "rows": h.rows(), "log": h.lines(), "refreshed": h.state()})
			}
			return results, nil
		},
		"unlock_dates": func(c golden.Case) (any, error) {
			var args struct{ Payload string }
			if err := json.Unmarshal(c.Args, &args); err != nil {
				return nil, err
			}
			payload, err := decode([]byte(args.Payload))
			if err != nil {
				return nil, err
			}
			schedule, err := unlockSchedule(payload)
			if err != nil {
				return nil, err
			}
			return slices.DeleteFunc(schedule, func(row any) bool {
				at, err := instant(row.(record.Record), "date")
				return err != nil || at.Before(testkit.Now()) || at.After(testkit.Now().Add(14*24*time.Hour))
			}), nil
		},
		"refresh_due_table": func(c golden.Case) (any, error) {
			var args struct{ Rows [][3]int }
			if err := json.Unmarshal(c.Args, &args); err != nil {
				return nil, err
			}
			answers := []any{}
			for _, row := range args.Rows {
				answers = append(answers, refreshDue(time.Duration(row[0])*time.Second, time.Duration(row[1])*time.Second, time.Duration(row[2])*time.Second))
			}
			return answers, nil
		},
		"cadences": func(golden.Case) (any, error) {
			answers := []any{}
			for _, hot := range []bool{false, true} {
				row := record.Record{}
				for kind, period := range Cadences(hot) {
					row[string(kind)] = int(period.Seconds())
				}
				answers = append(answers, row)
			}
			return answers, nil
		},
	}, golden.CompareOptions{})
}
