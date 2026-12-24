package capture

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type heldDiscovery struct {
	*fakeVenue
	entered chan struct{}
}

func (h heldDiscovery) Discover(ctx context.Context) (map[string]any, error) {
	h.entered <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

type heldVenues struct {
	fakeVenues
	held heldDiscovery
}

func (h heldVenues) Venue(*venue.Instrument, int) Venue { return h.held }

func TestAnInterruptedPreparationDoesNotResetTheNextOne(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	held := heldDiscovery{r.venue, make(chan struct{})}
	r.s.venues = heldVenues{fakeVenues{r.venue}, held}
	g := &group{s: r.s, endpoint: "wss://ws-feed.exchange.coinbase.com", control: make(chan map[string]bool, 1)}
	ss := g.open(newLineConn(), map[string]bool{r.inst.ID: true})
	ctx, cancel := context.WithCancel(r.ctx)
	t.Cleanup(func() {
		cancel()
		ss.tasks.Wait()
	})
	if err := ss.membership(ctx, map[string]bool{r.inst.ID: true}); err != nil {
		t.Fatal(err)
	}
	const resets = 20
	for range resets {
		<-held.entered
		ss.reset(ctx, r.inst.ID, errors.New("initial book buffer exhausted"))
		r.clock.wake(t, time.Second)
	}
	<-held.entered
	for {
		select {
		case p := <-ss.ready:
			ss.prepared(ctx, p)
			continue
		default:
		}
		break
	}
	if gaps := r.log.gaps("STREAM"); len(gaps) != resets {
		t.Fatalf("%d gaps after %d resets", len(gaps), resets)
	}
	testkit.Eventually(t, time.Second, func() bool { return r.s.Streams().Streams[0].State == statePreparing })
}
