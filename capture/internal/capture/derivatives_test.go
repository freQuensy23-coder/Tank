package capture

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func newPerpRig(t *testing.T) *restRig {
	r := newRESTRig(t, "bybit")
	r.inst = &venue.Instrument{ID: "bybit:linear:TESTUSDT", TokenID: "test:TEST", Venue: "bybit", MarketType: "PERP_LINEAR", Symbol: "TESTUSDT", QuoteAsset: "USD", ContractMultiplier: "1", Active: true}
	r.v.inst = r.inst
	r.serve(r.inst)
	return r
}

func millisText(at time.Time) string { return strconv.FormatInt(at.UnixMilli(), 10) }

func settledAt(times ...time.Time) (found []any) {
	for _, at := range times {
		found = append(found, map[string]any{"fundingRate": "0.0001", "fundingRateTimestamp": millisText(at)})
	}
	return found
}

func interestAt(times ...time.Time) (found []any) {
	for _, at := range times {
		found = append(found, map[string]any{"singleOpenInterest": "100", "timestamp": millisText(at), "intervalTime": "5min"})
	}
	return found
}

func (r *restRig) readings(metric marketdata.Metric) []marketdata.Reading {
	r.t.Helper()
	if err := r.mem.Flush(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	r.mem.mu.Lock()
	defer r.mem.mu.Unlock()
	var found []marketdata.Reading
	for _, row := range r.mem.rows {
		if reading, ok := row.(marketdata.Reading); ok && reading.Metric == metric {
			found = append(found, reading)
		}
	}
	slices.SortFunc(found, func(a, b marketdata.Reading) int { return a.TS.Compare(b.TS) })
	return found
}

func (r *restRig) pollDerivatives() {
	r.t.Helper()
	if err := r.s.pollDerivatives(context.Background(), r.inst, r.v); err != nil {
		r.t.Fatal(err)
	}
}

func TestSettledFundingTakesItsIntervalFromTheSettlementBefore(t *testing.T) {
	r := newPerpRig(t)
	eight, four := r.base.Add(-10*time.Hour), r.base.Add(-2*time.Hour)
	r.v.derivatives = &Derivatives{Settled: settledAt(four, eight), Interval: "8"}
	r.pollDerivatives()
	found := r.readings(marketdata.FundingSettled)
	if len(found) != 1 || !found[0].TS.Equal(four) || found[0].IntervalH == nil || found[0].IntervalH.String() != "8.0" {
		t.Fatalf("%+v", found)
	}
	gaps := r.log.gaps("FUNDING_INTERVAL")
	if len(gaps) != 1 || gaps[0]["reason"] != "Oldest settled funding interval unobserved" {
		t.Fatalf("%v", gaps)
	}

	next := r.base.Add(2 * time.Hour)
	r.v.derivatives = &Derivatives{Settled: settledAt(next, four, eight), Interval: "8"}
	r.pollDerivatives()
	found = r.readings(marketdata.FundingSettled)
	if len(found) != 2 || !found[1].TS.Equal(next) || found[1].IntervalH.String() != "4.0" || len(r.log.gaps("FUNDING_INTERVAL")) != 1 {
		t.Fatalf("%+v", found)
	}
}

func TestOnlyNewOpenInterestIsSavedAgain(t *testing.T) {
	r := newPerpRig(t)
	first, second := r.base, r.base.Add(5*time.Minute)
	r.v.derivatives = &Derivatives{OI: interestAt(first), Mark: "10"}
	r.pollDerivatives()
	if err := r.mem.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.v.derivatives = &Derivatives{OI: interestAt(second, first), Mark: "10"}
	r.pollDerivatives()
	queued := 0
	for _, row := range r.mem.queued {
		if reading, ok := row.(marketdata.Reading); ok && reading.Metric == marketdata.OI {
			queued++
		}
	}
	if found := r.readings(marketdata.OI); queued != 1 || len(found) != 2 || !found[1].TS.Equal(second) {
		t.Fatalf("%d queued, %+v", queued, found)
	}
}

func TestTheOpenInterestHistoryIsReadUntilItsLastPage(t *testing.T) {
	r := newPerpRig(t)
	r.v.history = map[string]oiPage{
		"":  {interestAt(r.base.Add(-time.Hour), r.base.Add(-2*time.Hour)), "b"},
		"b": {interestAt(r.base.Add(-3 * time.Hour)), ""},
	}
	r.s.oiHistoryPass(context.Background(), 90)
	if found := r.readings(marketdata.OI); len(found) != 3 || !found[0].TS.Equal(r.base.Add(-3*time.Hour)) {
		t.Fatalf("%+v", found)
	}
	r.v.history = nil
	r.s.oiHistoryPass(context.Background(), 90)
	if gaps := r.log.gaps("HISTORICAL_OI"); len(gaps) != 1 {
		t.Fatalf("a page that fails is a gap: %v", gaps)
	}
}

func TestTheOpenInterestHistoryIsAskedOnlyBeforeTheFirstStoredReading(t *testing.T) {
	r := newPerpRig(t)
	first := r.base.Add(-3 * time.Hour)
	r.v.history = map[string]oiPage{"": {interestAt(r.base.Add(-time.Hour), first), ""}}
	r.s.oiHistoryPass(context.Background(), 90)
	r.s.oiHistoryPass(context.Background(), 90)
	if asked := r.v.historyAsked; len(asked) != 2 || !asked[1][0].Equal(asked[0][0]) || !asked[1][1].Equal(first.Add(-time.Second)) {
		t.Fatalf("asked %v, first stored %v", asked, first)
	}
}

func TestOnlyHotTokensAreOnTheFastGrid(t *testing.T) {
	r := newPerpRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	run := func() {
		defer func() { done <- struct{}{} }()
		r.s.hotGrid(ctx, r.inst, 20, 0, pollKinds{ticker: true})
	}
	cancel()
	go run()
	<-done
	if r.v.tickers != 0 {
		t.Fatal("polled after the end")
	}
	grid := gridWait(r.clock.Now().Add(7*time.Second), 20, 0)
	if grid != 13*time.Second || gridWait(r.clock.Now().Add(7*time.Second), 30, 15) != 8*time.Second {
		t.Fatalf("%s", grid)
	}
	for _, hot := range []bool{false, true} {
		ctx, cancel = context.WithCancel(context.Background())
		if hot {
			r.s.mu.Lock()
			r.s.hotSince = map[string]time.Time{r.inst.TokenID: r.base}
			r.s.mu.Unlock()
		}
		before := r.clock.sleeping(20 * time.Second)
		go run()
		testkit.Eventually(t, time.Minute, func() bool { return r.clock.sleeping(20*time.Second) > before })
		cancel()
		<-done
		if want := map[bool]int{false: 0, true: 1}[hot]; r.v.tickers != want {
			t.Fatalf("hot %v: %d tickers", hot, r.v.tickers)
		}
	}
}
