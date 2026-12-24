package capture

import (
	"context"
	"maps"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

const (
	discoverParallel = 16
	discoverLimit    = 60 * time.Second
	rateKept         = 300 * time.Second
)

type quoteRate struct {
	rate string
	at   time.Time
}

func (s *Service) instrument(iid string) *venue.Instrument {
	inst := s.opt.Instruments[iid].Clone()
	s.mu.Lock()
	md := s.metadata[iid]
	s.mu.Unlock()
	applyMetadata(inst, md)
	return inst
}

func applyMetadata(inst *venue.Instrument, md map[string]any) {
	if md == nil {
		return
	}
	if v, ok := md["contract_multiplier"]; ok {
		inst.ContractMultiplier = v
	}
	if v, ok := md["tick_size"]; ok {
		inst.TickSize = v
	}
	if v, ok := md["funding_interval_h"]; ok && v != nil {
		inst.FundingIntervalH = v
	}
	if v, ok := md["active"].(bool); ok && !v {
		inst.Active = false
	}
}

func (s *Service) discover(ctx context.Context, inst *venue.Instrument) error {
	md, err := s.venues.Venue(inst, 0).Discover(ctx)
	if err != nil {
		return err
	}
	md["resolved_at"] = pytime.ISO(s.clock.Now())
	s.mu.Lock()
	s.metadata[inst.ID] = md
	s.mu.Unlock()
	return nil
}

func (s *Service) discovered(iid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.metadata[iid] != nil
}

func (s *Service) setMetadata(iid, field string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := maps.Clone(s.metadata[iid])
	if changed == nil {
		changed = map[string]any{}
	}
	changed[field] = value
	s.metadata[iid] = changed
}

func (s *Service) discoverAll(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, discoverLimit)
	defer cancel()
	slots := make(chan struct{}, discoverParallel)
	_ = together(s, s.activeInstruments(), func(inst *venue.Instrument) {
		slots <- struct{}{}
		defer func() { <-slots }()
		if err := s.discover(ctx, inst); err != nil && ctx.Err() == nil {
			s.failed(inst, "METADATA", err, nil, nil)
		}
	})
}

func (s *Service) activeInstruments() []*venue.Instrument {
	var found []*venue.Instrument
	for _, iid := range s.opt.Order {
		if inst := s.opt.Instruments[iid]; inst != nil && inst.Active {
			found = append(found, inst)
		}
	}
	return found
}

func (s *Service) fxRate(ctx context.Context, inst *venue.Instrument) error {
	quote := inst.Quote()
	if quote == "USD" {
		inst.QuoteUSDRate = "1"
		return nil
	}
	now := s.clock.Now()
	s.mu.Lock()
	kept, known := s.fxCache[quote]
	s.mu.Unlock()
	if known && now.Sub(kept.at) < rateKept {
		inst.QuoteUSDRate, inst.QuoteUSDRateAsOf = kept.rate, pytime.ISO(kept.at)
		return nil
	}
	if quote != "USDT" && quote != "USDC" {
		return nil
	}
	rate, err := s.venues.FXRate(ctx, quote)
	if err != nil {
		return err
	}
	at := s.clock.Now()
	s.mu.Lock()
	s.fxCache[quote] = quoteRate{rate, at}
	s.mu.Unlock()
	s.fx.Remember(quote, map[time.Time]string{at: rate})
	inst.QuoteUSDRate, inst.QuoteUSDRateAsOf = rate, pytime.ISO(at)
	return nil
}
