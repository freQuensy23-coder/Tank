package capture

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/capture/internal/stream"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pyjson"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const (
	StreamPingInterval  = 20 * time.Second
	StreamPingTimeout   = 60 * time.Second
	StreamBacklogFrames = 20000

	pingWrite         = 10 * time.Second
	sessionTick       = 100 * time.Millisecond
	binanceSendEvery  = 250 * time.Millisecond
	preparedQueue     = 64
	pendingFrameLimit = 1024
	textMessage       = 1
	pingMessage       = 9
)

type frame struct {
	text string
	err  error
}

type preparation struct {
	cancel     context.CancelFunc
	subscribed time.Time
}

type prepared struct {
	by     *preparation
	iid    string
	member *stream.Member
	err    error
}

type session struct {
	g            *group
	s            *Service
	conn         Conn
	id           int64
	venueName    string
	opened       time.Time
	lastObserved time.Time
	active       map[string]bool
	preparing    map[string]*preparation
	pending      map[string][]any
	index        map[string]*venue.Instrument
	ready        chan prepared
	inbox        chan frame
	sent         bool
	sentAt       time.Duration
	globalLiqs   bool
	beat         atomic.Pointer[time.Time]
	tasks        sync.WaitGroup
}

func (g *group) open(conn Conn, desired map[string]bool) *session {
	s := g.s
	ss := &session{
		g: g, s: s, conn: conn, id: s.connSeq.Add(1), opened: s.clock.Now(),
		active: map[string]bool{}, preparing: map[string]*preparation{}, pending: map[string][]any{},
		index: map[string]*venue.Instrument{}, ready: make(chan prepared, preparedQueue),
		inbox: make(chan frame, StreamBacklogFrames+1),
	}
	ss.lastObserved = ss.opened
	for iid := range desired {
		ss.venueName = s.opt.Instruments[iid].VenueName()
		break
	}
	ss.alive()
	return ss
}

func (ss *session) alive() {
	now := ss.s.clock.Now()
	ss.beat.Store(&now)
}

func (g *group) session(outer context.Context, desired *map[string]bool) (connected bool, err error) {
	ctx, cancel := context.WithCancel(outer)
	defer cancel()
	conn, err := g.s.dial(ctx, g.endpoint)
	if err != nil {
		return false, err
	}
	ss := g.open(conn, *desired)
	defer func() {
		cancel()
		_ = conn.Close()
		ss.tasks.Wait()
		ss.ended(outer, err)
	}()
	ss.start(ctx)
	err = Guard(func() error {
		if err := ss.membership(ctx, *desired); err != nil {
			return err
		}
		connected = true
		return ss.serve(ctx, desired)
	})
	return connected, err
}

func (ss *session) task(run func() error, broken func(err error)) {
	ss.tasks.Add(1)
	go func() {
		defer ss.tasks.Done()
		if err := Guard(run); err != nil && broken != nil {
			broken(err)
		}
	}()
}

func (ss *session) start(ctx context.Context) {
	deliver := func(item frame) {
		select {
		case ss.inbox <- item:
		case <-ctx.Done():
		}
	}
	ss.pinger(ctx, func(err error) { deliver(frame{err: err}) })
	ss.task(func() error {
		for {
			_, data, err := ss.conn.ReadMessage()
			if err != nil {
				return err
			}
			select {
			case ss.inbox <- frame{text: string(data)}:
			default:
				return pyval.Semantic("STREAM_BACKLOG_EXCEEDED: over %d unprocessed frames", StreamBacklogFrames)
			}
		}
	}, func(err error) { deliver(frame{err: err}) })
}

func (ss *session) pinger(ctx context.Context, broken func(err error)) {
	clk := ss.s.clock
	var lastPong, lastPing atomic.Int64
	lastPong.Store(int64(clk.Mono()))
	ss.conn.SetPongHandler(func(string) error {
		lastPong.Store(int64(clk.Mono()))
		return nil
	})
	ss.task(func() error {
		for clk.Sleep(ctx, StreamPingInterval) == nil {
			now, ping := clk.Mono(), lastPing.Load()
			if ping > lastPong.Load() && now-time.Duration(ping) > StreamPingTimeout {
				return ss.conn.Close()
			}
			if ping <= lastPong.Load() {
				lastPing.Store(int64(now))
			}
			if err := ss.conn.WriteControl(pingMessage, nil, clk.Now().Add(pingWrite)); err != nil {
				return err
			}
		}
		return nil
	}, broken)
}

func (ss *session) serve(ctx context.Context, desired *map[string]bool) error {
	clk := ss.s.clock
	ticks := make(chan struct{}, 1)
	ss.task(func() error {
		Every(ctx, clk, sessionTick, func(context.Context) {
			select {
			case ticks <- struct{}{}:
			default:
			}
		})
		return nil
	}, nil)
	quiet := threshold(&ss.s.opt, "quiet_socket_s", 30)
	lastMessage := clk.Mono()
	for len(ss.active) > 0 {
		ss.alive()
		if clk.Mono()-lastMessage > quiet {
			return errors.New("NO_MESSAGE_FOR_30_SECONDS")
		}
		select {
		case <-ctx.Done():
			return nil
		case p := <-ss.ready:
			ss.prepared(ctx, p)
		case *desired = <-ss.g.control:
			if err := ss.membership(ctx, *desired); err != nil {
				return err
			}
		case <-ticks:
		case item := <-ss.inbox:
			if item.err != nil {
				return item.err
			}
			lastMessage = clk.Mono()
			ss.lastObserved = clk.Now()
			err := ss.frame(ctx, item.text)
			ss.g.handled.Add(1)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (ss *session) send(ctx context.Context, message map[string]any) error {
	clk := ss.s.clock
	if ss.venueName == "binance" {
		if wait := ss.sentAt + binanceSendEvery - clk.Mono(); ss.sent && wait > 0 {
			if err := clk.Sleep(ctx, wait); err != nil {
				return err
			}
		}
		ss.sent, ss.sentAt = true, clk.Mono()
	}
	ss.alive()
	return ss.write(message)
}

func (ss *session) write(message map[string]any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	return ss.conn.WriteMessage(textMessage, data)
}

func (ss *session) frame(ctx context.Context, text string) error {
	if text == "pong" {
		return nil
	}
	raw, err := pyval.Decode([]byte(text))
	if err != nil {
		return err
	}
	if m := pyval.Map(raw); m != nil && (m["event"] == "error" || m["success"] == false || m["type"] == "error") {
		return pyval.Semantic("subscription rejected %s", pyjson.Canonical(raw))
	}
	for _, routed := range stream.RouteIndexed(ss.index, ss.venueName, raw) {
		iid := routed.Inst.ID
		if _, preparing := ss.preparing[iid]; preparing {
			ss.pending[iid] = append(ss.pending[iid], routed.Payload)
			if len(ss.pending[iid]) > pendingFrameLimit {
				ss.reset(ctx, iid, errors.New("initial book buffer exhausted"))
			}
			continue
		}
		if err := ss.process(iid, routed.Payload); err != nil {
			ss.reset(ctx, iid, err)
		}
	}
	return nil
}

func (ss *session) process(iid string, payload any) error {
	s := ss.s
	state := ss.state(iid)
	if state == nil || state.member == nil {
		return nil
	}
	err := s.pipe.Process(state.member, payload)
	if errors.Is(err, stream.ErrSkip) {
		return nil
	}
	if err != nil {
		return err
	}
	now := s.clock.Now()
	s.marks.Record(state.member.Inst, payload, pipeline.Seconds(s.clock.Mono()), now)
	if !ss.g.depth && state.member.Inst.VenueName() == "hyperliquid" {
		if w, ok := s.marks.Get(iid); ok {
			s.seal.Watermark(iid, ss.id, w.TS)
		}
	}
	s.mu.Lock()
	state.message = now
	s.mu.Unlock()
	return nil
}

func (ss *session) states() map[string]*memberState {
	if ss.g.depth {
		return ss.s.depth
	}
	return ss.s.members
}

func (ss *session) state(iid string) *memberState {
	ss.s.mu.Lock()
	defer ss.s.mu.Unlock()
	return ss.states()[iid]
}

func (ss *session) ended(outer context.Context, cause error) {
	s := ss.s
	now, dropped := s.clock.Now(), outer.Err() != nil && s.context().Err() == nil
	for iid := range ss.active {
		inst := s.opt.Instruments[iid]
		s.mu.Lock()
		m := ss.states()[iid]
		mine := m != nil && m.conn == ss.id
		if mine {
			m.state, m.connected = stateDisconnected, time.Time{}
		}
		if mine && dropped {
			delete(ss.states(), iid)
		}
		s.mu.Unlock()
		switch {
		case dropped && mine:
			ss.forget(inst)
		case outer.Err() == nil:
			ss.disconnected(inst, cause, now)
		}
	}
}

func (ss *session) forget(inst *venue.Instrument) {
	if !ss.g.depth {
		ss.s.seal.Disconnected(inst, ss.id, "MEMBER_REMOVED")
		ss.s.marks.Drop(inst.ID)
	}
}

func (ss *session) disconnected(inst *venue.Instrument, cause error, now time.Time) {
	last := ss.lastObserved
	if ss.g.depth {
		ss.s.lost(inst, "ORDER_BOOK_STREAM", "STREAM_DISCONNECTED", cause, &last, &now)
		return
	}
	ss.s.seal.Disconnected(inst, ss.id, "STREAM_DISCONNECTED: "+cause.Error())
	ss.s.lost(inst, "STREAM", "STREAM_DISCONNECTED", cause, &last, &now)
}

func okxLiquidations(endpoint string, instruments []*venue.Instrument) bool {
	if !strings.HasPrefix(endpoint, "wss://ws.okx.com/") {
		return false
	}
	for _, inst := range instruments {
		if inst.Key() == "okx.swap" {
			return true
		}
	}
	return false
}
