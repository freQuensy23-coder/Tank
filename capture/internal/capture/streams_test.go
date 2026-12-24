package capture

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type stepClock struct {
	*testClock
	mu    sync.Mutex
	wakes map[time.Duration][]chan struct{}
}

func newStepClock(at time.Time) *stepClock {
	return &stepClock{testClock: newTestClock(at), wakes: map[time.Duration][]chan struct{}{}}
}

func (c *stepClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	wake := make(chan struct{})
	c.mu.Lock()
	c.wakes[d] = append(c.wakes[d], wake)
	c.mu.Unlock()
	select {
	case <-wake:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *stepClock) wake(t *testing.T, d time.Duration) {
	t.Helper()
	testkit.Eventually(t, 5*time.Second, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		waiting := c.wakes[d]
		for _, wake := range waiting {
			close(wake)
		}
		delete(c.wakes, d)
		return len(waiting) > 0
	})
}

type lineConn struct {
	frames chan string
	closed chan struct{}
	once   sync.Once
	mu     sync.Mutex
	sent   []string
	pings  int
	pong   func(string) error
}

func newLineConn() *lineConn {
	return &lineConn{frames: make(chan string, 16), closed: make(chan struct{})}
}

func (c *lineConn) ReadMessage() (int, []byte, error) {
	select {
	case text := <-c.frames:
		return textMessage, []byte(text), nil
	case <-c.closed:
		return 0, nil, errors.New("use of a closed socket")
	}
}

func (c *lineConn) WriteMessage(_ int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, string(data))
	return nil
}

func (c *lineConn) WriteControl(int, []byte, time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pings++
	return nil
}

func (c *lineConn) SetPongHandler(h func(string) error) { c.pong = h }

func (c *lineConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *lineConn) isClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

func (c *lineConn) messages() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.sent, "\n")
}

type liveRig struct {
	t      *testing.T
	clock  *stepClock
	s      *Service
	log    *journal
	mem    *memStore
	orders *memOrders
	conns  chan *lineConn
	venue  *fakeVenue
	inst   *venue.Instrument
	ctx    context.Context
	cancel context.CancelFunc
}

func newLiveRig(t *testing.T, venueName, marketType string) *liveRig {
	inst := &venue.Instrument{ID: venueName + ":TEST", TokenID: "test:TEST", Venue: venueName, MarketType: marketType, Symbol: "TEST-USD", QuoteAsset: "USD", Active: true}
	clock := newStepClock(time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC))
	r := &liveRig{
		t: t, clock: clock, log: &journal{}, mem: newMemStore(), orders: &memOrders{clock: clock},
		conns: make(chan *lineConn, 8), venue: &fakeVenue{inst: inst}, inst: inst,
	}
	dial := func(context.Context, string) (Conn, error) {
		conn := newLineConn()
		r.conns <- conn
		return conn, nil
	}
	r.s = New(Options{
		Instruments: map[string]*venue.Instrument{inst.ID: inst}, Order: []string{inst.ID}, Writer: "writer-1", Log: slog.New(r.log),
	}, r.mem, r.orders, r.mem, fakeVenues{r.venue}, dial, clock)
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.s.begin(r.ctx)
	t.Cleanup(func() {
		r.cancel()
		r.s.stop()
	})
	return r
}

func (r *liveRig) hot() {
	r.s.syncHot(r.ctx, []rows.Target{{EventID: "EVT", TokenID: r.inst.TokenID, ActiveFrom: r.clock.Now()}})
}

func (r *liveRig) cold() { r.s.syncHot(r.ctx, nil) }

func (r *liveRig) conn() *lineConn {
	r.t.Helper()
	select {
	case conn := <-r.conns:
		return conn
	case <-time.After(5 * time.Second):
		r.t.Fatal("no connection was opened")
		return nil
	}
}

func (r *liveRig) state(state string) captureapi.StreamState {
	r.t.Helper()
	var found captureapi.StreamState
	testkit.Eventually(r.t, 5*time.Second, func() bool {
		for _, row := range r.s.Streams().Streams {
			if row.Stream == "WS" && row.State == state {
				found = row
				return true
			}
		}
		return false
	})
	return found
}

func TestAQuietConnectedStreamStaysFresh(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.hot()
	r.conn()
	first := r.state("CONNECTED")
	if first.ConnectedSince == nil || !first.ConnectedSince.Equal(r.clock.Now()) || first.LastMessageAt != nil {
		t.Fatalf("%+v", first)
	}
	later := r.clock.Now().Add(20 * time.Second)
	r.clock.set(later)
	if row := r.state("CONNECTED"); !row.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatalf("a session that does not turn looks fresh: %v", row.UpdatedAt)
	}
	r.clock.wake(t, sessionTick)
	testkit.Eventually(t, 5*time.Second, func() bool { return r.state("CONNECTED").UpdatedAt.Equal(later) })
	if row := r.state("CONNECTED"); row.LastMessageAt != nil || !row.ConnectedSince.Equal(*first.ConnectedSince) {
		t.Fatalf("a quiet stream got a message: %+v", row)
	}
}

func TestASilentSocketIsReplaced(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.hot()
	first := r.conn()
	r.state("CONNECTED")
	r.clock.set(r.clock.Now().Add(31 * time.Second))
	r.clock.wake(t, sessionTick)
	r.state("DISCONNECTED")
	if !first.isClosed() {
		t.Fatal("the silent socket stays open")
	}
	gaps := r.log.gaps("STREAM")
	if len(gaps) != 1 || gaps[0]["reason"] != "STREAM_DISCONNECTED" {
		t.Fatalf("%v", gaps)
	}
	r.clock.wake(t, reconnectFirst)
	second := r.conn()
	r.state("CONNECTED")
	if second == first || r.s.Status().StreamGroups != 1 {
		t.Fatal("the stream did not come back")
	}
}

func TestAnUnansweredPingClosesTheSocket(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.s.opt.Thresholds = map[string]any{"quiet_socket_s": json.Number("3600")}
	r.hot()
	conn := r.conn()
	r.state("CONNECTED")
	step := func(d time.Duration) {
		r.clock.set(r.clock.Now().Add(d))
		r.clock.wake(t, StreamPingInterval)
	}
	step(20 * time.Second)
	testkit.Eventually(t, 5*time.Second, func() bool { return pings(conn) == 1 })
	_ = conn.pong("")
	step(60 * time.Second)
	testkit.Eventually(t, 5*time.Second, func() bool { return pings(conn) == 2 })
	if conn.isClosed() {
		t.Fatal("an answered ping closed the socket")
	}
	step(61 * time.Second)
	testkit.Eventually(t, 5*time.Second, conn.isClosed)
	r.state("DISCONNECTED")
}

func pings(c *lineConn) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pings
}

func TestATokenThatLeavesTheTargetsIsUnsubscribed(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.hot()
	conn := r.conn()
	r.state("CONNECTED")
	r.cold()
	testkit.Eventually(t, 5*time.Second, conn.isClosed)
	testkit.Eventually(t, 5*time.Second, func() bool { return r.s.Status().Members == 0 })
	if found := r.s.Streams().Streams; len(found) != 0 {
		t.Fatalf("a cold token is still listed: %+v", found)
	}
	if gaps := r.log.gaps("STREAM"); len(gaps) != 0 {
		t.Fatalf("leaving on purpose is not a gap: %v", gaps)
	}
	r.hot()
	r.conn()
	r.state("CONNECTED")
}

func TestARejectedSubscriptionReconnects(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.hot()
	conn := r.conn()
	r.state("CONNECTED")
	if !strings.Contains(conn.messages(), "TEST-USD") {
		t.Fatalf("not subscribed: %s", conn.messages())
	}
	conn.frames <- `{"type":"error","message":"secret text of the venue"}`
	testkit.Eventually(t, 5*time.Second, conn.isClosed)
	r.state("DISCONNECTED")
	for _, line := range r.log.lines(nil) {
		for _, value := range line {
			if text, _ := value.(string); strings.Contains(text, "secret text") {
				t.Fatalf("the log repeats the venue: %v", line)
			}
		}
	}
}

func TestAMemberThatCannotBePreparedIsTriedAgain(t *testing.T) {
	r := newLiveRig(t, "binance", "SPOT")
	r.hot()
	r.conn()
	r.state("PREPARING")
	testkit.Eventually(t, 5*time.Second, func() bool { return len(r.log.gaps("STREAM")) == 1 })
	if gap := r.log.gaps("STREAM")[0]; gap["reason"] != "STREAM_MEMBER_GAP" {
		t.Fatalf("%v", gap)
	}
	r.clock.wake(t, binanceSendEvery)
	r.clock.wake(t, binanceSendEvery)
	r.clock.wake(t, time.Second)
	testkit.Eventually(t, 5*time.Second, func() bool { return len(r.log.gaps("STREAM")) == 2 })
}

func TestStreamsNamesItsWriterAndTheLastPrint(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.hot()
	conn := r.conn()
	r.state("CONNECTED")
	conn.frames <- `{"type":"match","trade_id":77,"product_id":"TEST-USD","time":"2026-10-21T10:00:00.000000Z","price":"10.5","size":"2","side":"sell"}`
	testkit.Eventually(t, 5*time.Second, func() bool { return r.state("CONNECTED").LastTradeID != nil })
	found, row := r.s.Streams(), r.state("CONNECTED")
	if found.Writer != "writer-1" || !found.Now.Equal(r.clock.Now()) || *row.LastTradeID != "77" || row.LastMessageAt == nil || row.LastTradeTS == nil {
		t.Fatalf("%+v %+v", found, row)
	}
}

func TestALostNotificationIsCoveredByThePoll(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	done := make(chan error, 1)
	go func() { done <- r.s.Run(r.ctx) }()
	testkit.Eventually(t, 5*time.Second, func() bool { return r.orders.count() >= 2 })
	r.orders.mu.Lock()
	r.orders.targets = []rows.Target{{EventID: "EVT", TokenID: r.inst.TokenID, ActiveFrom: r.clock.Now(), Anchor: r.clock.Now(), BackfillStatus: rows.BackfillComplete}}
	r.orders.mu.Unlock()
	if r.s.Status().StreamGroups != 0 {
		t.Fatal("the target was read before the poll")
	}
	r.clock.wake(t, targetsEvery)
	r.conn()
	r.state("CONNECTED")
	r.cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if r.mem.flushes == 0 || r.s.Ready() {
		t.Fatalf("%d flushes at the end", r.mem.flushes)
	}
}

func (o *memOrders) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.reads
}

func TestTheLastRowsAreStoredWhenTheServiceStops(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.orders.targets = []rows.Target{{EventID: "EVT", TokenID: r.inst.TokenID, ActiveFrom: r.clock.Now(), Anchor: r.clock.Now(), BackfillStatus: rows.BackfillComplete}}
	done := make(chan error, 1)
	go func() { done <- r.s.Run(r.ctx) }()
	conn := r.conn()
	r.state("CONNECTED")
	conn.frames <- `{"type":"match","trade_id":77,"product_id":"TEST-USD","time":"2026-10-21T10:00:00.000000Z","price":"10.5","size":"2","side":"sell"}`
	testkit.Eventually(t, 5*time.Second, func() bool { return r.state("CONNECTED").LastTradeID != nil })
	r.cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	bar := r.mem.barsOf(r.inst.ID)[r.clock.Now()]
	if bar.NBuy+bar.NSell != 1 || bar.Complete {
		t.Fatalf("the open minute: %+v", bar)
	}
}

func TestAnUnreadableTargetsTableIsReadAgain(t *testing.T) {
	r := newLiveRig(t, "coinbase", "SPOT")
	r.orders.targets = []rows.Target{{EventID: "EVT", TokenID: r.inst.TokenID, ActiveFrom: r.clock.Now(), BackfillStatus: rows.BackfillComplete}}
	r.hot()
	r.conn()
	r.state("CONNECTED")
	r.orders.failure, r.orders.failures = errors.New("connection refused"), 1
	r.s.readTargets(r.ctx)
	if _, hot := r.s.hot(r.inst.TokenID); !hot || r.s.Status().StreamGroups != 1 {
		t.Fatal("a failed read dropped the streams")
	}
	if lines := r.log.lines(map[string]any{"msg": "capture targets unreadable"}); len(lines) != 1 {
		t.Fatalf("%v", r.log.records)
	}
}
