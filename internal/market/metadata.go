package market

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/supply"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	hot           = "HOT"
	base          = "BASE"
	sourceBucket  = 300.0
	socketHealth  = 20
	bybitOI       = "bybit.linear.open-interest"
	binanceOI     = "binance.usdm.openInterestHist"
	bucketBasis   = "SOURCE_BUCKET_300S"
	hyperliquid   = "hyperliquid.perp"
	tierBasis     = "CAPTURE_TARGETS"
	tradesStream  = "WS"
	klinesStream  = "KLINES_POLL"
	stateLive     = "CONNECTED"
	stateDown     = "DISCONNECTED"
	stateNotGiven = "NOT_SUPPORTED"
)

type tier struct {
	name      string
	effective *time.Time
	events    []string
}

func ordersBefore(ctx context.Context, q store.Querier, tokenID string, cutoff time.Time) ([]rows.Target, error) {
	return store.Collect[rows.Target](ctx, q, `SELECT event_id, token_id, active_from, expires_at, anchor,
	backfill_status, backfill_reason, backfill_finished_at
FROM tank.capture_targets
WHERE token_id = @token AND active_from <= @cutoff::timestamptz
ORDER BY active_from DESC, event_id`, pgx.NamedArgs{"token": tokenID, "cutoff": cutoff})
}

func tierAt(orders []rows.Target, cutoff time.Time) tier {
	found := tier{name: base, events: []string{}}
	since := cutoff
	for _, order := range orders {
		switch {
		case order.ExpiresAt == nil || order.ExpiresAt.After(cutoff):
			found.name = hot
			found.events = append(found.events, order.EventID)
			since = earlier(since, order.ActiveFrom)
		case found.effective == nil || order.ExpiresAt.After(*found.effective):
			found.effective = order.ExpiresAt
		}
	}
	slices.Sort(found.events)
	if found.name == base {
		return found
	}
	for grown := true; grown; {
		grown = false
		for _, order := range orders {
			if order.ActiveFrom.Before(since) && (order.ExpiresAt == nil || !order.ExpiresAt.Before(since)) {
				since, grown = order.ActiveFrom, true
			}
		}
	}
	found.effective = &since
	return found
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

type streams struct {
	connected, watermarks map[string]time.Time
	lastTrade             map[string]time.Time
	polls                 map[string][]string
}

func (r *registry) streams(found []captureapi.StreamState) streams {
	s := streams{map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}, map[string][]string{}}
	for _, row := range found {
		if _, known := r.byID[row.InstrumentID]; !known {
			continue
		}
		switch row.Stream {
		case tradesStream:
			if row.LastTradeTS != nil {
				s.lastTrade[row.InstrumentID] = *row.LastTradeTS
			}
			if row.State == stateLive && row.ConnectedSince != nil {
				s.connected[row.InstrumentID] = *row.ConnectedSince
				if row.WatermarkTS != nil {
					s.watermarks[row.InstrumentID] = *row.WatermarkTS
				}
			}
		case klinesStream:
			if len(row.RecentPolls) > 0 {
				s.polls[row.InstrumentID] = row.RecentPolls
			}
		}
	}
	return s
}

func (r *registry) polled(s streams, tokenID string, cutoff time.Time) record.Record {
	found := record.Record{}
	for id, polls := range s.polls {
		if r.byID[id].tokenID != tokenID {
			continue
		}
		var newest time.Time
		for _, text := range polls {
			if at, err := timeprec.ParseTime(text); err == nil && !at.After(cutoff) && at.After(newest) {
				newest, found[id] = at, text
			}
		}
	}
	return found
}

func (r *registry) liquidations(s streams, tokenID string, cutoff time.Time) record.Record {
	watermarks, coverage, states, push := record.Record{}, record.Record{}, record.Record{}, record.Record{}
	for _, i := range r.own(tokenID) {
		if i.spot() {
			continue
		}
		if i.key == hyperliquid {
			states[i.id] = stateNotGiven
			continue
		}
		states[i.id] = stateDown
		since, live := s.connected[i.id]
		if live {
			states[i.id] = stateLive
		}
		if observed, seen := s.watermarks[i.id]; live && seen && !since.After(cutoff) && !observed.Before(since) {
			watermarks[i.id], coverage[i.id] = timeprec.ISO(earlier(observed, cutoff)), timeprec.ISO(since)
		}
		switch i.key {
		case "binance.usdm":
			push[i.id] = 1
		case "bybit.linear":
			push[i.id] = 0.5
		default:
			push[i.id] = nil
		}
	}
	return record.Record{
		"cadence_s": socketHealth, "basis": "CONFIGURED_SHARED_SOCKET_HEALTH_INTERVAL", "feed_push_cadence_s_by_instrument": push,
		"observed_through": watermarks, "coverage_start": coverage, "coverage_status_by_instrument": states,
		"watermark_basis": "OBSERVED_SHARED_PUBLIC_SOCKET_EXCHANGE_TIME_BOUNDED_BY_CUTOFF",
	}
}

func (r *registry) captureMetadata(gen *config.Generation, tokenID string, cutoff time.Time, at tier, s streams) record.Record {
	openInterest, ticker := gen.ThresholdFloat("base_oi_funding_interval_s", 300), gen.ThresholdFloat("base_ticker_interval_s", 300)
	if at.name == hot {
		openInterest, ticker = gen.ThresholdFloat("hot_oi_funding_interval_s", 60), gen.ThresholdFloat("hot_ticker_interval_s", 20)
	}
	bucketed := max(openInterest, sourceBucket)
	supplied := record.Record{}
	for kind, period := range supply.Cadences(at.name == hot) {
		supplied[string(kind)] = int(period.Seconds())
	}
	var effective any
	if at.effective != nil {
		effective = timeprec.ISO(*at.effective)
	}
	return record.Record{
		"tier": at.name, "tier_basis": tierBasis, "tier_effective_at": effective, "hot_events": at.events,
		"collections": record.Record{
			"flow_bars": record.Record{"cadence_s": 60, "basis": "ONE_MINUTE_CLOSED_FLOW_BAR"},
			"klines": record.Record{
				"cadence_s": gen.ThresholdFloat("base_kline_interval_s", 60), "observed_through": r.polled(s, tokenID, cutoff),
				"watermark_basis": "LAST_SUCCESSFUL_POLL_BOUNDED_BY_CUTOFF",
			},
			"books": record.Record{"cadence_s": gen.ThresholdFloat("book_interval_s", 10)},
			"oi": record.Record{
				"cadence_s": openInterest, "reason": nil,
				"cadence_s_by_metric":     record.Record{bybitOI: bucketed, binanceOI: bucketed},
				"cadence_basis_by_metric": record.Record{bybitOI: bucketBasis, binanceOI: bucketBasis},
			},
			"funding":      record.Record{"cadence_s": openInterest, "reason": nil},
			"tickers":      record.Record{"cadence_s": ticker},
			"supply":       record.Record{"by_kind": supplied},
			"liquidations": r.liquidations(s, tokenID, cutoff),
		},
	}
}
