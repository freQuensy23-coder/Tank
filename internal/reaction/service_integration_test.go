//go:build integration

package reaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type fakeTruth struct {
	contracts.Truth
	calls  []string
	failed error
}

func (f *fakeTruth) note(kind, name string, from, to, known time.Time) {
	f.calls = append(f.calls, fmt.Sprintf("%s %s %s %s %s", kind, name, timeprec.ISO(from), timeprec.ISO(to), timeprec.ISO(known)))
}

func (f *fakeTruth) Window(_ context.Context, token string, from, cutoff, knownBy time.Time) (record.Record, error) {
	f.note("window", token, from, cutoff, knownBy)
	return record.Record{}, f.failed
}

func (f *fakeTruth) Benchmark(_ context.Context, instruments []string, start, end, knownBy time.Time) (record.Record, error) {
	f.note("benchmark", strings.Join(instruments, ","), start, end, knownBy)
	return record.Record{"r_raw": 0.5}, f.failed
}

func TestMeasureReadsEveryReachedMoment(t *testing.T) {
	s := testkit.Postgres(t)
	now := testkit.Clock().Now()
	public, class := now.Add(-2*time.Hour), rows.ClassMaterial
	scheduled := now.Add(time.Hour)
	event := rows.Event{
		EventID: "E1", Statement: "s", TokenIDs: []string{"named"}, Lifecycle: rows.LifecycleOpen, Stage: "LIVE", StageVerified: true,
		Certainty: "HIGH", EventTime: &scheduled, PublicAt: &public, KnownAt: public, LastNewsAt: public, Class: &class,
		Beneficiaries: &rows.Beneficiaries{AnalysisSet: []string{"ethereum:ETH", "aave:AAVE"}},
	}
	plain := event
	plain.EventID, plain.Beneficiaries = "E2", nil
	err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		return errors.Join(eventsdb.Insert(ctx, tx, event), eventsdb.Insert(ctx, tx, plain))
	})
	if err != nil {
		t.Fatal(err)
	}
	truth := &fakeTruth{}
	service, err := New(Deps{Store: s, Truth: truth, Gen: testkit.Generation(t), Clock: testkit.Clock()})
	if err != nil {
		t.Fatal(err)
	}
	found, err := service.Measure(testkit.Context(t), "E1", "")
	if err != nil {
		t.Fatal(err)
	}
	text, err := record.Dumps(found, record.Style{})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		`{"event_id": "E1", "class": "MATERIAL", "anchor": {"type": "T1", "ts": "2026-12-23T22:00:00Z"}, "computed_at": "2026-12-24T00:00:00Z", "build": `,
		`{"checkpoint": "POST_4H", "status": "NOT_REACHED", "window_end": "2026-12-24T02:00:00Z"}`,
		`{"checkpoint": "POST_1H", "status": "MEASURED", "window_start": "2026-12-23T22:00:00Z", "window_end": "2026-12-23T23:00:00Z", "values": {"r_raw": null`,
		`"reasons": {"r_raw": "INCOMPLETE", "r_btc_adj": "INCOMPLETE", "spot_cvd": "INCOMPLETE", "oi": "INCOMPLETE", "liquidations": "INCOMPLETE"}`,
	} {
		if !strings.Contains(string(text), part) {
			t.Errorf("no %s in %s", part, text)
		}
	}
	counts := map[string]int{}
	for _, call := range truth.calls {
		words := strings.Fields(call)
		counts[words[0]+" "+strings.SplitN(words[1], ",", 2)[0]]++
		if words[4] != "2026-12-24T00:00:00Z" {
			t.Errorf("known by %s", words[4])
		}
	}
	if fmt.Sprint(counts) != "map[benchmark binance:spot:BTCUSDT:5 window aave:AAVE:5 window ethereum:ETH:5]" {
		t.Errorf("calls %v", counts)
	}
	if truth.calls[0] != "window aave:AAVE 2026-12-22T22:00:00Z 2026-12-23T22:00:00Z 2026-12-24T00:00:00Z" {
		t.Errorf("first call %s", truth.calls[0])
	}

	truth.calls = nil
	if _, err := service.Measure(testkit.Context(t), "E2", "named"); err != nil || len(truth.calls) != 5 {
		t.Errorf("one token: %v, calls %v", err, truth.calls)
	}
	other, err := service.Measure(testkit.Context(t), "E2", "aave:AAVE")
	if tokens, _ := other.Get("tokens"); err != nil || len(tokens.([]any)) != 0 {
		t.Errorf("a token outside the event: %v %v", tokens, err)
	}
	if _, err := service.Measure(testkit.Context(t), "nobody", ""); fault.KindOf(err) != "ValueError" || err.Error() != "Unknown event nobody" {
		t.Errorf("unknown event: %v", err)
	}
	for _, token := range []string{"named", "bitcoin:BTC"} {
		truth.failed = errors.New("ClickHouse is away")
		if _, err := service.Measure(testkit.Context(t), "E2", token); !errors.Is(err, truth.failed) {
			t.Errorf("%s: a failed read gave %v", token, err)
		}
	}
	if _, err := New(Deps{}); fault.KindOf(err) != string(fault.ConfigurationError) {
		t.Errorf("no parts: %v", err)
	}
}
