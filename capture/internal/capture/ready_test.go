package capture

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
)

func TestReadyWaitsForEveryVenueOfAHotToken(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	other := &venue.Instrument{ID: "kraken:TEST", TokenID: r.inst.TokenID, Venue: "kraken", MarketType: "SPOT", Symbol: "TEST/USD", QuoteAsset: "USD", Active: true}
	r.s.opt.Instruments[other.ID] = other
	r.s.opt.Order = append(r.s.opt.Order, other.ID)
	r.s.mu.Lock()
	r.s.ordered = true
	r.s.hotSince = map[string]time.Time{r.inst.TokenID: r.clock.Now()}
	r.s.members[r.inst.ID] = &memberState{state: stateConnected}
	r.s.mu.Unlock()
	if r.s.Ready() {
		t.Fatal("ready without a connection to Kraken")
	}
	r.s.mu.Lock()
	r.s.members[other.ID] = &memberState{state: stateConnected}
	r.s.mu.Unlock()
	if !r.s.Ready() {
		t.Fatal("not ready with every venue connected")
	}
}

func TestReadyWithoutHotTokensOnceTheOrdersAreRead(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	if r.s.Ready() {
		t.Fatal("ready before the orders are read")
	}
	r.s.syncHot(t.Context(), nil)
	if !r.s.Ready() {
		t.Fatal("not ready although nothing is ordered")
	}
}
