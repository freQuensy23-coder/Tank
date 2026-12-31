package read

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	tickerMaxAge = time.Hour

	volumeWindow  = "trailing 24 h at the venue's latest 24 h ticker up to the analysis cutoff"
	noMarketCap   = "NOT_STORED: Tank stores no circulating supply or market cap for the token"
	noDollarRate  = "QUOTE_USD_RATE_UNAVAILABLE"
	noTicker      = "NO_STORED_24H_TICKER"
	staleTicker   = "TICKER_STALE"
	noSpotVolume  = "NO_COVERED_SPOT_VOLUME"
	instrumentKey = "instrument_id"
)

type spot struct {
	id    string
	venue any
}

type ticker struct {
	at     time.Time
	native pydec.Dec
	usd    *pydec.Dec
}

type volumeAt struct {
	cutoff time.Time
	view   record.Record
}

func (r registry) spots(token string) []spot {
	var found []spot
	for _, row := range r.lists["instruments"] {
		active, given := row["active"]
		if record.Str(row, "token_id") != token || record.Str(row, "market_type") != "SPOT" || given && !record.Truthy(active) {
			continue
		}
		found = append(found, spot{id: record.Str(row, instrumentKey), venue: row["venue"]})
	}
	return found
}

func (r registry) spotIDs(token string) []string {
	var ids []string
	for _, market := range r.spots(token) {
		ids = append(ids, market.id)
	}
	return ids
}

func (s *Set) tickers(ctx context.Context, spots []spot, cutoff time.Time) (map[string]ticker, error) {
	if len(spots) == 0 {
		return nil, nil
	}
	ids := make([]string, len(spots))
	for i, instrument := range spots {
		ids[i] = instrument.id
	}
	var q clickhouse.Query
	q.Where("instrument_id IN " + q.Param(ids, "String"))
	q.Where("metric = " + q.Param(string(marketdata.Volume24h), "String"))
	q.Where("ts <= " + q.Param(cutoff, "DateTime64(6, 'UTC')"))
	found, err := s.market.Rows(ctx, `SELECT instrument_id, last.1 AS at, toString(last.2) AS native, toString(last.3) AS usd
FROM (
	SELECT instrument_id, argMax((ts, value, value_usd), (ts, source, _version)) AS last
	FROM mkt.readings WHERE `+q.Predicate()+` GROUP BY instrument_id)`, q.Params())
	if err != nil {
		return nil, err
	}
	tickers := make(map[string]ticker, len(found))
	for _, row := range found {
		var t ticker
		if t.at, err = timeprec.ParseTime(row["at"]); err != nil {
			return nil, err
		}
		if t.native, err = pydec.Parse(record.Str(row, "native")); err != nil {
			return nil, err
		}
		if text := record.StrPtr(row, "usd"); text != nil {
			usd, err := pydec.Parse(*text)
			if err != nil {
				return nil, err
			}
			t.usd = &usd
		}
		tickers[record.Str(row, instrumentKey)] = t
	}
	return tickers, nil
}

func coveredVolume(token string, spots []spot, tickers map[string]ticker, cutoff time.Time) volumeAt {
	venues, excluded, unpriced := []any{}, []any{}, []any{}
	native, usd := pydec.FromInt(0), pydec.FromInt(0)
	for _, instrument := range spots {
		found, stored := tickers[instrument.id]
		age := cutoff.Sub(found.at)
		switch {
		case !stored:
			excluded = append(excluded, record.Record{instrumentKey: instrument.id, "reason": noTicker})
			continue
		case age > tickerMaxAge:
			excluded = append(excluded, record.Record{
				instrumentKey: instrument.id, "reason": staleTicker, "ticker_ts": timeprec.ISO(found.at),
			})
			continue
		}
		native = pydec.Add(native, found.native, pydec.DefaultPrec)
		venue := record.Record{
			instrumentKey: instrument.id, "venue": instrument.venue, "volume_native": found.native.String(),
			"volume_usd": nil, "usd_reason": nil, "ticker_ts": timeprec.ISO(found.at), "age_s": tenths(age),
		}
		if found.usd == nil {
			venue["usd_reason"] = noDollarRate
			unpriced = append(unpriced, record.Record{instrumentKey: instrument.id, "reason": noDollarRate})
		} else {
			venue["volume_usd"] = found.usd.String()
			usd = pydec.Add(usd, *found.usd, pydec.DefaultPrec)
		}
		venues = append(venues, venue)
	}
	view := record.Record{
		"window": volumeWindow, "analysis_cutoff": timeprec.ISO(cutoff), "total_native": nil, "total_usd": nil,
		"total_usd_excludes": unpriced, "unit_native": token[strings.LastIndex(token, ":")+1:], "venues": venues,
		"excluded": excluded, "reason": nil, "market_cap": nil, "market_cap_reason": noMarketCap,
	}
	if len(venues) == 0 {
		view["reason"] = noSpotVolume
	} else {
		view["total_native"] = native.String()
	}
	if len(unpriced) < len(venues) {
		view["total_usd"] = usd.String()
	}
	return volumeAt{cutoff: cutoff, view: view}
}

func tenths(age time.Duration) float64 {
	text := strconv.FormatFloat(age.Seconds(), 'f', 1, 64)
	rounded, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return math.NaN()
	}
	return rounded
}
