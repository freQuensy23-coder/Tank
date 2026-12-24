package capture

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/parity"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/testutil"
)

type replayConn struct {
	s        *Service
	endpoint string
	frames   []parity.Frame
	clock    *testClock
	i        int
	sent     int64
	done     chan struct{}
	closed   chan struct{}
	once     sync.Once
	stop     sync.Once
}

func (c *replayConn) processed() int64 {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if g := c.s.groups[c.endpoint]; g != nil {
		return g.handled.Load()
	}
	return 0
}

func (c *replayConn) preparing() bool {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	for _, states := range []map[string]*memberState{c.s.members, c.s.depth} {
		for _, m := range states {
			if m.endpoint == c.endpoint && m.state == statePreparing {
				return true
			}
		}
	}
	return false
}

func (c *replayConn) ReadMessage() (int, []byte, error) {
	for c.i < len(c.frames) {
		f := c.frames[c.i]
		c.i++
		if f.REST != "" || f.Text == "" || (f.Endpoint != "" && f.Endpoint != c.endpoint) {
			continue
		}

		for c.processed() < c.sent || (c.sent >= 50 && c.preparing()) {
			select {
			case <-c.closed:
				return 0, nil, errors.New("closed")
			default:
				runtime.Gosched()
			}
		}
		c.clock.forward(pytime.MustParse(f.T))
		c.sent++
		return textMessage, []byte(f.Text), nil
	}
	c.once.Do(func() { close(c.done) })
	<-c.closed
	return 0, nil, errors.New("closed")
}

func (c *replayConn) WriteMessage(int, []byte) error            { return nil }
func (c *replayConn) WriteControl(int, []byte, time.Time) error { return nil }
func (c *replayConn) SetPongHandler(func(string) error)         {}
func (c *replayConn) Close() error                              { c.stop.Do(func() { close(c.closed) }); return nil }

type replayVenue struct {
	fakeVenue
	snapshot map[string]any
	md       map[string]any
}

func (v *replayVenue) Discover(context.Context) (map[string]any, error) { return v.md, nil }
func (v *replayVenue) DepthSnapshot(context.Context) (map[string]any, error) {
	if v.snapshot == nil {
		return nil, errors.New("no recorded snapshot")
	}
	return v.snapshot, nil
}

type replayVenues map[string]*replayVenue

func (r replayVenues) Venue(inst *venue.Instrument, _ int) Venue { return r[inst.ID] }
func (r replayVenues) FXRate(context.Context, string) (string, error) {
	return parity.USDTRate, nil
}

func TestReplayRecordedVenueStreams(t *testing.T) {
	for _, name := range []string{"coinbase-spot", "kraken-spot", "okx-spot", "okx-swap", "bybit-spot", "bybit-linear", "hyperliquid-perp", "binance-spot"} {
		t.Run(name, func(t *testing.T) { replayFixture(t, name) })
	}
}

func replayFixture(t *testing.T, name string) {
	fx, err := parity.Load(testutil.Path("frames", name+".jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	start := pytime.MustParse(fx.Frames[0].T)
	end := pytime.MustParse(fx.Frames[len(fx.Frames)-1].T)
	clock := newTestClock(start)
	orders := &memOrders{clock: clock}
	log := &journal{}
	instruments := map[string]*venue.Instrument{}
	var order []string
	venues := replayVenues{}
	mem := newMemStore()
	for _, raw := range pyval.List(fx.Meta["instruments"]) {
		m := pyval.Map(raw)
		inst := venue.FromRegistry(m)
		if inst.Quote() == "USDT" {
			inst.QuoteUSDRate = parity.USDTRate
		}
		instruments[inst.ID], order = inst, append(order, inst.ID)
		md := map[string]any{}
		for _, k := range []string{"contract_multiplier", "tick_size", "funding_interval_h"} {
			if m[k] != nil {
				md[k] = m[k]
			}
		}
		if inst.MarketType != "SPOT" && md["funding_interval_h"] == nil {
			md["funding_interval_h"] = "8"
		}
		venues[inst.ID] = &replayVenue{fakeVenue: fakeVenue{inst: inst}, md: md}
		orders.targets = append(orders.targets, rows.Target{TokenID: inst.TokenID, EventID: "EVT-REPLAY", ActiveFrom: end.Add(time.Hour)})
	}
	for _, f := range fx.Frames {
		if f.REST == "depth_snapshot" {
			snap, err := pyval.Decode([]byte(f.Text))
			if err != nil {
				t.Fatal(err)
			}
			venues[f.InstrumentID].snapshot = pyval.Map(snap)
		}
	}
	var mu sync.Mutex
	var conns []*replayConn
	var s *Service
	dial := func(_ context.Context, url string) (Conn, error) {
		c := &replayConn{s: s, endpoint: url, frames: fx.Frames, clock: clock, done: make(chan struct{}), closed: make(chan struct{})}
		mu.Lock()
		conns = append(conns, c)
		mu.Unlock()
		return c, nil
	}
	s = New(Options{Instruments: instruments, Order: order, Writer: "test", Log: slog.New(log)}, mem, orders, mem, venues, dial, clock)
	s.fx.Remember("USDT", map[time.Time]string{start.Add(-time.Hour): parity.USDTRate})
	ctx, cancel := context.WithCancel(context.Background())
	s.begin(ctx)
	s.syncHot(ctx, orders.targets)
	testkit.Eventually(t, time.Minute, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			select {
			case <-c.done:
				if c.processed() < c.sent {
					return false
				}
			default:
				return false
			}
		}
		return len(conns) > 0
	})

	now := clock.Now()
	for _, check := range s.seal.Tick(now) {
		s.seal.HeadResult(check, nil, now, false)
	}
	s.seal.Tick(now)
	if err := s.flush(ctx); err != nil {
		t.Fatal(err)
	}
	if status := s.Status(); status.Frames == 0 || !s.Ready() || status.MembersConnected != len(order) {
		t.Errorf("status %+v", status)
	}
	cancel()
	s.stop()

	for _, kind := range []string{"STREAM", "ORDER_BOOK_STREAM"} {
		if gaps := log.gaps(kind); len(gaps) != 0 {
			t.Errorf("unexpected %s gaps: %v", kind, gaps)
		}
	}
	summaries := map[string]int{}
	for _, row := range mem.rows {
		if book, ok := row.(marketdata.Book); ok {
			if !book.IntegrityOK {
				t.Errorf("book summary without integrity: %+v", book)
			}
			summaries[book.InstrumentID]++
		}
	}
	first := pytime.MinuteFloor(start).Add(time.Minute)
	if !first.Add(time.Minute + 45*time.Second).Before(end) {
		t.Fatalf("fixture too short: %v..%v", start, end)
	}
	for _, iid := range order {
		if row := mem.barsOf(iid)[first]; !row.Complete {
			t.Errorf("%s %s sealed complete: %+v", iid, pytime.ISO(first), row)
		}
		if summaries[iid] == 0 {
			t.Errorf("%s has no book summary", iid)
		}
	}
}
