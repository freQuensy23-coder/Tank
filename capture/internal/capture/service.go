package capture

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/capture/internal/points"
	"github.com/freQuensy23-coder/Tank/capture/internal/stream"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

type Service struct {
	opt    Options
	series Series
	orders Orders
	writer Writer
	venues Venues
	dial   Dialer
	clock  clock.Clock
	log    *slog.Logger

	life    sync.Mutex
	stopped bool
	ctx     context.Context
	wg      sync.WaitGroup

	fx     *normalize.FX
	points *points.Points
	pipe   *pipeline.Pipeline
	seal   *Sealer
	marks  *stream.Watermarks

	connSeq    atomic.Int64
	wake       chan struct{}
	slots      chan struct{}
	repairGate chan struct{}

	mu           sync.Mutex
	hotSince     map[string]time.Time
	ordered      bool
	groups       map[string]*group
	members      map[string]*memberState
	depth        map[string]*memberState
	metadata     map[string]map[string]any
	klinesPolled map[string][]string
	obliged      map[orderKey]bool
	flowLocks    map[string]*sync.Mutex
	ctxLocks     map[string]*sync.Mutex
	late         map[flow.Key]bool
	repairs      map[string]*repairQueue
	fxCache      map[string]quoteRate
	history      map[[2]string]time.Time

	flushing  chan struct{}
	flushDue  chan struct{}
	lastFlush atomic.Int64
	flushErr  atomic.Pointer[string]
}

type memberState struct {
	member    *stream.Member
	conn      int64
	endpoint  string
	state     string
	connected time.Time
	message   time.Time
	beat      *atomic.Pointer[time.Time]
}

func New(opt Options, series Series, orders Orders, writer Writer, venues Venues, dial Dialer, clk clock.Clock) *Service {
	if opt.Log == nil {
		opt.Log = slog.Default()
	}
	s := &Service{
		opt: opt, series: series, orders: orders, writer: writer, venues: venues, dial: dial, clock: clk, log: opt.Log,
		fx: normalize.NewFX(), marks: stream.NewWatermarks(),
		flushing: make(chan struct{}, 1), flushDue: make(chan struct{}, 1),
		wake: make(chan struct{}, 1), slots: make(chan struct{}, RepairSlots), repairGate: make(chan struct{}, repairParallel),
		hotSince: map[string]time.Time{}, groups: map[string]*group{}, members: map[string]*memberState{},
		depth: map[string]*memberState{}, metadata: map[string]map[string]any{},
		klinesPolled: map[string][]string{}, obliged: map[orderKey]bool{}, flowLocks: map[string]*sync.Mutex{},
		ctxLocks: map[string]*sync.Mutex{}, late: map[flow.Key]bool{}, repairs: map[string]*repairQueue{},
		fxCache: map[string]quoteRate{}, history: map[[2]string]time.Time{},
	}
	s.points = points.New(clk, writer.Sink)
	s.seal = NewSealer(clk.Now, s.points.PutFlow, threshold(&s.opt, "head_check_delay_s", 45))
	s.seal.Repair = func(inst *venue.Instrument, start, end time.Time, reason string) {
		s.queueRepair(inst, span{start, end}, reason)
	}
	s.seal.Gap = func(inst *venue.Instrument, kind, reason string, start, end time.Time) {
		s.gap(inst, kind, reason, &start, &end)
	}
	s.seal.Late = s.lateMinute
	s.pipe = pipeline.New(s.points, s.fx, steady{clk}, func(inst *venue.Instrument, t *normalize.Trade) {
		s.raw(t)
		s.seal.Trade(inst, t, s.mainConn(inst.ID))
	}, s.confirm)
	s.pipe.BookSaveS = opt.Threshold("book_save_interval_s", pipeline.BookSaveS)
	s.pipe.Log = s.log
	s.pipe.Async = func(run func()) { s.spawn(func(context.Context) { run() }) }
	return s
}

func (s *Service) raw(t *normalize.Trade) {
	if s.opt.Raw != nil {
		s.opt.Raw.Add(t)
	}
}

func (s *Service) leading() bool {
	if s.opt.Leading == nil {
		return true
	}
	select {
	case <-s.opt.Leading:
		return true
	default:
		return false
	}
}

func (s *Service) waitLeading(ctx context.Context) bool {
	if s.opt.Leading == nil {
		return true
	}
	select {
	case <-s.opt.Leading:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Service) Run(ctx context.Context) error {
	s.begin(ctx)
	started := s.clock.Now()
	if err := s.restore(ctx); err != nil {
		return err
	}
	s.discoverAll(ctx)
	targets, err := s.orders.Active(ctx)
	if err != nil {
		return err
	}
	s.syncHot(ctx, targets)
	s.spawn(func(ctx context.Context) {
		if !s.waitLeading(ctx) {
			return
		}
		_ = s.flush(ctx)
		s.sweep(ctx)
		s.startupRepairs(ctx, targets, maxTime(started, s.clock.Now()))
	})
	s.loop(time.Second, s.tick)
	s.spawn(s.flushLoop)
	s.loop(rawFlushEvery, s.flushRaw)
	s.loop(sweepEvery, s.sweep)
	s.loop(targetsEvery, func(context.Context) { s.Wake() })
	s.spawn(s.targetsLoop)
	s.startPolls()
	<-ctx.Done()
	s.mu.Lock()
	for _, g := range s.groups {
		g.cancel()
	}
	s.mu.Unlock()
	s.stop()
	s.seal.Tick(s.clock.Now())
	final, cancel := lasting(ctx)
	defer cancel()
	err = s.flush(final)
	s.flushRaw(final)
	return err
}

func (s *Service) startPolls() {
	derivatives := s.opt.Threshold("hot_poll_interval_s", HotPollS)
	ticker := s.opt.Threshold("hot_ticker_interval_s", HotTickerS)
	for _, inst := range s.activeInstruments() {
		s.spawn(func(ctx context.Context) { s.instrumentLoop(ctx, inst) })
		if !inst.Spot() {
			s.spawn(func(ctx context.Context) {
				s.hotGrid(ctx, inst, derivatives, derivatives/2, pollKinds{derivatives: true})
			})
		}
		s.spawn(func(ctx context.Context) { s.hotGrid(ctx, inst, ticker, 0, pollKinds{ticker: true}) })
	}
	s.spawn(func(ctx context.Context) {
		if s.waitLeading(ctx) {
			s.oiHistoryLoop(ctx)
		}
	})
}

func (s *Service) tick(ctx context.Context) {
	for _, check := range s.seal.Tick(s.clock.Now()) {
		s.spawn(func(ctx context.Context) { s.headCheck(ctx, check) })
	}
	select {
	case s.flushDue <- struct{}{}:
	default:
	}
}

func lockOf(mu *sync.Mutex, locks map[string]*sync.Mutex, iid string) func() {
	mu.Lock()
	held := locks[iid]
	if held == nil {
		held = &sync.Mutex{}
		locks[iid] = held
	}
	mu.Unlock()
	held.Lock()
	return held.Unlock
}

func (s *Service) flowLock(iid string) func()    { return lockOf(&s.mu, s.flowLocks, iid) }
func (s *Service) contextLock(iid string) func() { return lockOf(&s.mu, s.ctxLocks, iid) }

func (s *Service) repairSlot(ctx context.Context) (func(), error) {
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ErrStopped
	}
}

func (s *Service) restore(ctx context.Context) error {
	active := s.activeInstruments()
	ids := make([]string, len(active))
	for i, inst := range active {
		ids[i] = inst.ID
	}
	now := s.clock.Now()
	for _, quote := range []string{"USDT", "USDC"} {
		var quoted []string
		for _, inst := range active {
			if inst.Quote() == quote && inst.Spot() {
				quoted = append(quoted, inst.ID)
			}
		}
		if len(quoted) == 0 {
			continue
		}
		slices.Sort(quoted)
		rates, err := s.series.QuoteRates(ctx, quoted[:min(2, len(quoted))], now)
		if err != nil {
			return err
		}
		s.fx.Remember(quote, rates)
	}
	latest, err := s.series.LatestPrints(ctx, ids, now.Add(-CursorLookback))
	if err != nil {
		return err
	}
	for iid, bar := range latest {
		last, err := flow.LastTrade(bar)
		if err != nil {
			s.warn("last trade unreadable", err, "instrument", iid)
			continue
		}
		if inst := s.opt.Instruments[iid]; inst != nil && last != nil {
			s.seal.Anchor(inst, *last)
		}
	}
	return nil
}

func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) targetsLoop(ctx context.Context) {
	for {
		_ = s.guarded("capture step panicked", func() error {
			s.readTargets(ctx)
			return nil
		})
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
	}
}

func (s *Service) readTargets(ctx context.Context) {
	targets, err := s.orders.Active(ctx)
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		s.warn("capture targets unreadable", err)
	default:
		s.syncHot(ctx, targets)
	}
	if s.leading() {
		s.obligations(ctx)
	}
}

func (s *Service) syncHot(ctx context.Context, targets []rows.Target) {
	since := map[string]time.Time{}
	for _, target := range targets {
		if at, seen := since[target.TokenID]; !seen || target.ActiveFrom.Before(at) {
			since[target.TokenID] = target.ActiveFrom
		}
	}
	desired := map[string]map[string]bool{}
	for _, inst := range s.activeInstruments() {
		if _, hot := since[inst.TokenID]; !hot {
			continue
		}
		for _, endpoint := range stream.EndpointKeys(inst) {
			if desired[endpoint] == nil {
				desired[endpoint] = map[string]bool{}
			}
			desired[endpoint][inst.ID] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hotSince, s.ordered = since, true
	for endpoint, g := range s.groups {
		if desired[endpoint] == nil {
			g.cancel()
			delete(s.groups, endpoint)
		}
	}
	for endpoint, members := range desired {
		if g := s.groups[endpoint]; g != nil && !g.finished() {
			g.update(members)
			continue
		}
		s.groups[endpoint] = s.startGroup(ctx, endpoint, members)
	}
}

func (s *Service) hot(token string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, hot := s.hotSince[token]
	return at, hot
}

func (s *Service) mainConn(iid string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.members[iid]; m != nil && m.state == stateConnected {
		return m.conn
	}
	return 0
}

const confirmLimit = 30 * time.Second

func (s *Service) confirm(inst *venue.Instrument, row marketdata.Book) (books.SecondPath, error) {
	ctx, cancel := context.WithTimeout(s.context(), confirmLimit)
	defer cancel()
	return s.venues.Venue(inst, 2).IndependentBook(ctx, row)
}

const lateDelay = 5 * time.Second

func (s *Service) lateMinute(inst *venue.Instrument, t *normalize.Trade) {
	key := flow.KeyOf(inst.ID, t.TS)
	s.mu.Lock()
	known := s.late[key]
	s.late[key] = true
	s.mu.Unlock()
	if known {
		return
	}
	minute := key.MinuteTime()
	s.after(lateDelay, func(ctx context.Context) {
		defer func() {
			s.mu.Lock()
			delete(s.late, key)
			s.mu.Unlock()
		}()
		if _, none := NoTradeHistory[inst.Venue]; none {
			s.reportLate(ctx, inst, minute, t)
			return
		}
		s.queueRepair(inst, span{minute, minute.Add(time.Minute)}, "LATE_PRINT")
	})
}

func (s *Service) reportLate(ctx context.Context, inst *venue.Instrument, minute time.Time, t *normalize.Trade) {
	stored, found, err := s.series.FlowBar(ctx, inst.ID, minute)
	if err != nil || !found || !stored.Complete {
		return
	}
	last, err := flow.LastTrade(stored)
	if err != nil || (last != nil && !t.TS.After(last.TS)) {
		return
	}
	s.log.Warn("print after seal", "instrument", inst.ID, "minute", pytime.ISO(minute), "at", pytime.ISO(t.TS))
}
