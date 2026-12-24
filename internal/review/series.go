package review

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const barsSQL = `SELECT instrument_id, minute_start, n_buy, n_sell, h, l, boundary_segments, reference_points, last_trade, complete
FROM mkt.flow_bars_1m FINAL
WHERE instrument_id = {instrument:String} AND minute_start >= {from:DateTime64(6, 'UTC')} AND minute_start < {to:DateTime64(6, 'UTC')}
  AND recorded_at <= {now:DateTime64(6, 'UTC')}
ORDER BY minute_start`

type SeriesReader interface {
	Bars(ctx context.Context, instrument string, from, to, now time.Time) ([]marketdata.FlowBar, error)
}

type flowBars struct{ client *clickhouse.Client }

func (f flowBars) Bars(ctx context.Context, instrument string, from, to, now time.Time) ([]marketdata.FlowBar, error) {
	params := clickhouse.Params{
		"instrument": instrument, "from": clickhouse.Time(from), "to": clickhouse.Time(to), "now": clickhouse.Time(now),
	}
	var bars []marketdata.FlowBar
	for line, err := range f.client.Stream(ctx, barsSQL, params) {
		if err != nil {
			return nil, err
		}
		row, err := marketdata.Decode(marketdata.FlowBarsTable, line)
		if err != nil {
			return nil, err
		}
		bars = append(bars, row.(marketdata.FlowBar))
	}
	return bars, nil
}

type piece struct {
	complete  bool
	empty     bool
	last      record.Record
	first     record.Record
	high, low *pydec.Dec
}

type lastPoint struct {
	at    time.Time
	trade string
	price pydec.Dec
}

type move struct {
	extremes        bool
	points          []lastPoint
	high, low       *pydec.Dec
	endpoint        *pydec.Dec
	exact           bool
	minutes, wanted int
	proofs          []any
}

func measure(bars []marketdata.FlowBar, start, end, now time.Time, extremes bool) (*move, error) {
	firstWhole, lastWhole := timeprec.MinuteFloor(start), timeprec.MinuteFloor(end)
	if !start.Equal(firstWhole) {
		firstWhole = firstWhole.Add(time.Minute)
	}
	m := &move{extremes: extremes, exact: true, wanted: int(lastWhole.Sub(firstWhole) / time.Minute), proofs: []any{}}
	var segments, references []record.Record
	for _, bar := range bars {
		found, err := documents(bar.BoundarySegments)
		if err != nil {
			return nil, err
		}
		segments = append(segments, found...)
		if found, err = documents(bar.ReferencePoints); err != nil {
			return nil, err
		}
		references = append(references, found...)
		if bar.MinuteStart.Before(firstWhole) || bar.MinuteStart.Add(time.Minute).After(lastWhole) {
			continue
		}
		whole := piece{complete: bar.Complete, empty: bar.NBuy == 0 && bar.NSell == 0, high: bar.H, low: bar.L}
		if bar.LastTrade != nil {
			if whole.last, err = document(*bar.LastTrade); err != nil {
				return nil, err
			}
		}
		proven, err := m.take(whole, bar.MinuteStart, bar.MinuteStart.Add(time.Minute))
		if err != nil {
			return nil, err
		}
		m.minutes++
		m.exact = m.exact && proven
	}
	m.exact = m.exact && m.minutes == m.wanted
	if start.Before(firstWhole) {
		if err := m.join(segments, start, firstWhole, now); err != nil {
			return nil, err
		}
	}
	if end.After(lastWhole) {
		if err := m.join(segments, lastWhole, end, now); err != nil {
			return nil, err
		}
	}
	if err := m.refer(references, end, now); err != nil {
		return nil, err
	}
	m.settle()
	return m, nil
}

func documents(text *string) ([]record.Record, error) {
	if text == nil {
		return nil, nil
	}
	decoded, err := record.Decode([]byte(*text))
	if err != nil {
		return nil, err
	}
	list, _ := decoded.([]any)
	var found []record.Record
	for _, value := range list {
		if row, ok := value.(record.Record); ok {
			found = append(found, row)
		}
	}
	return found, nil
}

func document(text string) (record.Record, error) {
	decoded, err := record.Decode([]byte(text))
	row, _ := decoded.(record.Record)
	return row, err
}

func (m *move) take(p piece, from, to time.Time) (bool, error) {
	if p.empty {
		return p.complete, nil
	}
	point, inside, err := pointOf(p.last, from, to)
	if err != nil {
		return false, err
	}
	valid := p.complete && inside
	if len(p.first) > 0 {
		_, inside, err := timeOf(p.first["ts"], from, to)
		if err != nil {
			return false, err
		}
		valid = valid && inside
	}
	if m.extremes {
		if p.high != nil && p.low != nil {
			if m.high == nil || p.high.Cmp(*m.high) > 0 {
				m.high = p.high
			}
			if m.low == nil || p.low.Cmp(*m.low) < 0 {
				m.low = p.low
			}
		} else {
			valid = false
		}
	}
	if inside {
		m.points = append(m.points, point)
	}
	return valid, nil
}

func timeOf(value any, from, to time.Time) (at time.Time, inside bool, err error) {
	if value == nil {
		return at, false, nil
	}
	at, err = timeprec.ParseTime(value)
	return at, err == nil && !at.Before(from) && at.Before(to), err
}

func pointOf(trade record.Record, from, to time.Time) (point lastPoint, inside bool, err error) {
	if trade["price"] == nil {
		return point, false, nil
	}
	point.at, inside, err = timeOf(trade["ts"], from, to)
	if err != nil || !inside {
		return point, false, err
	}
	point.trade = record.PyStr(trade["trade_id"])
	point.price, err = num.FromAny(trade["price"])
	return point, err == nil, err
}

func observed(row record.Record, now time.Time) (string, bool, error) {
	if row["complete"] != true || row["observed_at"] == nil {
		return "", false, nil
	}
	at, err := timeprec.ParseTime(row["observed_at"])
	return record.PyStr(row["observed_at"]), err == nil && !at.After(now), err
}

func (m *move) join(segments []record.Record, from, to, now time.Time) error {
	at, pieces, proven := from, 0, true
	for at.Before(to) {
		var best record.Record
		var bestEnd time.Time
		var bestSeen string
		for _, segment := range segments {
			if !record.Truthy(segment["start"]) || !record.Truthy(segment["end"]) {
				continue
			}
			start, err := timeprec.ParseTime(segment["start"])
			if err != nil {
				return err
			}
			end, err := timeprec.ParseTime(segment["end"])
			if err != nil {
				return err
			}
			if !start.Equal(at) || !end.After(at) || end.After(to) {
				continue
			}
			seen, ok, err := observed(segment, now)
			if err != nil {
				return err
			}
			if ok && (best == nil || end.After(bestEnd) || end.Equal(bestEnd) && seen > bestSeen) {
				best, bestEnd, bestSeen = segment, end, seen
			}
		}
		if best == nil {
			break
		}
		part, err := segmentPiece(best)
		if err != nil {
			return err
		}
		valid, err := m.take(part, at, bestEnd)
		if err != nil {
			return err
		}
		proven = proven && valid
		pieces++
		at = bestEnd
	}
	proven = proven && at.Equal(to)
	m.exact = m.exact && proven
	proof := record.Object{
		{Key: "start", Value: timeprec.ISO(from)}, {Key: "end", Value: timeprec.ISO(to)}, {Key: "complete", Value: proven},
		{Key: "pieces", Value: pieces}, {Key: "source", Value: "TYPED_FLOW_BOUNDARY_SEGMENTS"}, {Key: "reason", Value: nil},
	}
	if !proven {
		proof = proof.Set("reason", "EXACT_BOUNDARY_SEGMENTS_UNAVAILABLE")
	}
	m.proofs = append(m.proofs, proof)
	return nil
}

func segmentPiece(segment record.Record) (piece, error) {
	buys, buysKnown := record.Int(segment, "n_buy")
	sells, sellsKnown := record.Int(segment, "n_sell")
	p := piece{
		complete: true, empty: buysKnown && sellsKnown && buys+sells == 0,
		last: record.Map(segment, "last_trade"), first: record.Map(segment, "first_trade"),
	}
	var err error
	if p.high, err = price(segment, "h", "high"); err != nil {
		return p, err
	}
	p.low, err = price(segment, "l", "low")
	return p, err
}

func price(segment record.Record, names ...string) (*pydec.Dec, error) {
	for _, name := range names {
		value, named := segment[name]
		if !named {
			continue
		}
		if value == nil {
			return nil, nil
		}
		found, err := num.FromAny(value)
		return &found, err
	}
	return nil, nil
}

func (m *move) refer(references []record.Record, end, now time.Time) error {
	for _, reference := range references {
		if !record.Truthy(reference["boundary"]) {
			continue
		}
		boundary, err := timeprec.ParseTime(reference["boundary"])
		if err != nil {
			return err
		}
		if !boundary.Equal(end) {
			continue
		}
		_, seen, err := observed(reference, now)
		if err != nil {
			return err
		}
		last := record.Map(reference, "last_trade")
		if !seen || !record.Truthy(last["ts"]) {
			continue
		}
		point, inside, err := pointOf(last, time.Time{}, end)
		if err != nil {
			return err
		}
		if inside {
			m.points = append(m.points, point)
		}
	}
	return nil
}

func (m *move) settle() {
	var latest *lastPoint
	for i, point := range m.points {
		if latest == nil || point.at.After(latest.at) || point.at.Equal(latest.at) && point.trade > latest.trade {
			latest = &m.points[i]
		}
	}
	if latest != nil {
		m.endpoint = &latest.price
	}
	m.exact = m.exact && latest != nil
}

func (m *move) coverage() record.Object {
	document := record.Object{
		{Key: "expected_minutes", Value: m.wanted}, {Key: "complete_minutes", Value: m.minutes}, {Key: "exact", Value: m.exact},
		{Key: "partial_boundary", Value: len(m.proofs) > 0}, {Key: "boundary_segments", Value: m.proofs},
		{Key: "endpoint_source", Value: nil}, {Key: "reason", Value: nil},
	}
	if m.endpoint != nil {
		document = document.Set("endpoint_source", "TYPED_LAST_TRADE")
	}
	if !m.exact {
		document = document.Set("reason", "TYPED_FLOW_OR_REFERENCE_INCOMPLETE")
	}
	return document
}
