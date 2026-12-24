package capture

import (
	"context"
	"errors"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

const (
	streamTrades = "WS"
	streamDepth  = "DEPTH"
	streamPolls  = "KLINES_POLL"

	stateConnected    = "CONNECTED"
	stateDisconnected = "DISCONNECTED"
	statePreparing    = "PREPARING"
	statePolling      = "POLLING"
)

func spanFields(inst *venue.Instrument, kind string, start, end *time.Time) []any {
	fields := []any{"instrument", inst.ID, "kind", kind}
	if start != nil {
		fields = append(fields, "start", pytime.ISO(*start))
	}
	if end != nil {
		fields = append(fields, "end", pytime.ISO(*end))
	}
	return fields
}

func (s *Service) gap(inst *venue.Instrument, kind, reason string, start, end *time.Time) {
	s.log.Warn("capture gap", append(spanFields(inst, kind, start, end), "reason", reason)...)
}

func (s *Service) failed(inst *venue.Instrument, kind string, err error, start, end *time.Time) {
	if whole := s.context(); whole != nil && whole.Err() != nil && errors.Is(err, context.Canceled) {
		return
	}
	s.log.Warn("capture gap", append(spanFields(inst, kind, start, end), "class", fault.KindOf(err), "at", Site(err))...)
}

func known(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

func stateOf(inst *venue.Instrument, stream, state string, now time.Time) captureapi.StreamState {
	return captureapi.StreamState{
		InstrumentID: inst.ID, TokenID: inst.TokenID, Venue: inst.Venue, MarketType: inst.MarketType,
		Stream: stream, State: state, UpdatedAt: now,
	}
}

func (m *memberState) describe(row *captureapi.StreamState) {
	row.State, row.LastMessageAt = m.state, known(m.message)
	if m.state == stateConnected {
		row.ConnectedSince = known(m.connected)
	}
	if m.beat != nil && m.state != stateDisconnected {
		if at := m.beat.Load(); at != nil {
			row.UpdatedAt = *at
		}
	}
}

func (s *Service) Streams() captureapi.StreamsResponse {
	now := s.clock.Now()
	found := captureapi.StreamsResponse{Now: now, Writer: s.opt.Writer, Streams: s.streamStates(now)}
	for i := range found.Streams {
		row := &found.Streams[i]
		if row.Stream != streamTrades {
			continue
		}
		chain, ok := s.seal.State(row.InstrumentID)
		if !ok {
			continue
		}
		row.SealedThrough = known(chain.Sealed)
		if chain.Last != nil {
			id := chain.Last.TradeID
			row.LastTradeID, row.LastTradeTS = &id, known(chain.Last.TS)
		}
	}
	return found
}

func (s *Service) streamStates(now time.Time) []captureapi.StreamState {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := []captureapi.StreamState{}
	for _, iid := range s.opt.Order {
		inst := s.opt.Instruments[iid]
		if inst == nil {
			continue
		}
		_, hot := s.hotSince[inst.TokenID]
		if m := s.members[iid]; m != nil || hot {
			row := stateOf(inst, streamTrades, stateDisconnected, now)
			if m != nil {
				m.describe(&row)
			}
			if w, ok := s.marks.Get(iid); ok {
				row.WatermarkTS = known(w.TS)
			}
			found = append(found, row)
		}
		if m := s.depth[iid]; m != nil {
			row := stateOf(inst, streamDepth, m.state, now)
			m.describe(&row)
			found = append(found, row)
		}
		if polls := s.klinesPolled[iid]; len(polls) > 0 {
			row := stateOf(inst, streamPolls, statePolling, now)
			row.RecentPolls = append([]string(nil), polls...)
			found = append(found, row)
		}
	}
	return found
}

func (s *Service) lost(inst *venue.Instrument, kind, reason string, err error, start, end *time.Time) {
	s.log.Warn("capture gap", append(spanFields(inst, kind, start, end), "reason", reason, "class", fault.KindOf(err), "at", Site(err))...)
}
