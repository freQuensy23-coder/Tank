package store

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	latestPrintsSQL = `SELECT * FROM mkt.flow_bars_1m FINAL
WHERE instrument_id IN {ids:Array(String)} AND minute_start >= {start:DateTime64(6, 'UTC')} AND last_trade_id IS NOT NULL AND last_trade IS NOT NULL
ORDER BY instrument_id, minute_start DESC LIMIT 1 BY instrument_id`

	quoteRatesSQL = `SELECT * FROM mkt.klines_1m FINAL
WHERE instrument_id IN {ids:Array(String)} AND open_time >= {start:DateTime64(6, 'UTC')} AND open_time < {end:DateTime64(6, 'UTC')} AND quote_usd_rate IS NOT NULL
ORDER BY open_time, instrument_id`

	flowBarsSQL = `SELECT * FROM mkt.flow_bars_1m FINAL
WHERE instrument_id = {id:String} AND minute_start >= {start:DateTime64(6, 'UTC')} AND minute_start < {end:DateTime64(6, 'UTC')}
ORDER BY minute_start`

	klinesSQL = `SELECT * FROM mkt.klines_1m FINAL
WHERE instrument_id = {id:String} AND open_time >= {start:DateTime64(6, 'UTC')} AND open_time < {end:DateTime64(6, 'UTC')}
ORDER BY open_time`

	earliestReadingSQL = `SELECT min(ts) AS first FROM mkt.readings
WHERE instrument_id = {id:String} AND metric = {metric:String} AND source = {source:String}
  AND ts >= {start:DateTime64(6, 'UTC')} AND ts < {end:DateTime64(6, 'UTC')}
HAVING count() > 0`
)

func collect[T marketdata.Row](ctx context.Context, s *Store, table, sql string, params clickhouse.Params) ([]T, error) {
	var found []T
	for line, err := range s.ch.Stream(ctx, sql, params) {
		if err != nil {
			return nil, err
		}
		row, err := marketdata.Decode(table, line)
		if err != nil {
			return nil, err
		}
		found = append(found, row.(T))
	}
	return found, nil
}

func literal(value any, kind string) string {
	text, err := clickhouse.Literal(value, kind)
	if err != nil {
		panic(err)
	}
	return text
}

func window(instrumentID string, start, end time.Time) clickhouse.Params {
	return clickhouse.Params{"id": literal(instrumentID, "String"), "start": clickhouse.Time(start), "end": clickhouse.Time(end)}
}

func (s *Store) LatestPrints(ctx context.Context, instrumentIDs []string, start time.Time) (map[string]marketdata.FlowBar, error) {
	found := map[string]marketdata.FlowBar{}
	if len(instrumentIDs) == 0 {
		return found, nil
	}
	bars, err := collect[marketdata.FlowBar](ctx, s, marketdata.FlowBarsTable, latestPrintsSQL,
		clickhouse.Params{"ids": literal(instrumentIDs, "Array(String)"), "start": clickhouse.Time(start)})
	for _, bar := range bars {
		found[bar.InstrumentID] = bar
	}
	return found, err
}

func (s *Store) QuoteRates(ctx context.Context, instrumentIDs []string, now time.Time) (map[time.Time]string, error) {
	samples := map[time.Time]string{}
	if len(instrumentIDs) == 0 {
		return samples, nil
	}
	candles, err := collect[marketdata.Kline](ctx, s, marketdata.KlinesTable, quoteRatesSQL, clickhouse.Params{
		"ids": literal(instrumentIDs, "Array(String)"), "start": clickhouse.Time(now.Add(-normalize.QuoteUSDReach)), "end": clickhouse.Time(now),
	})
	for _, candle := range candles {
		samples[candle.OpenTime.Add(time.Minute)] = candle.QuoteUSDRate.String()
	}
	return samples, err
}

func (s *Store) FlowBars(ctx context.Context, instrumentID string, start, end time.Time) ([]marketdata.FlowBar, error) {
	return collect[marketdata.FlowBar](ctx, s, marketdata.FlowBarsTable, flowBarsSQL, window(instrumentID, start, end))
}

func (s *Store) FlowBar(ctx context.Context, instrumentID string, minute time.Time) (bar marketdata.FlowBar, stored bool, err error) {
	bars, err := s.FlowBars(ctx, instrumentID, minute, minute.Add(time.Minute))
	if err != nil || len(bars) == 0 {
		return marketdata.FlowBar{}, false, err
	}
	return bars[0], true, nil
}

func (s *Store) Klines(ctx context.Context, instrumentID string, start, end time.Time) ([]marketdata.Kline, error) {
	return collect[marketdata.Kline](ctx, s, marketdata.KlinesTable, klinesSQL, window(instrumentID, start, end))
}

func (s *Store) EarliestReading(ctx context.Context, instrumentID string, metric marketdata.Metric, source marketdata.SourcePath, start, end time.Time) (at time.Time, stored bool, err error) {
	params := window(instrumentID, start, end)
	params["metric"], params["source"] = literal(string(metric), "String"), literal(string(source), "String")
	rows, err := s.ch.Rows(ctx, earliestReadingSQL, params)
	if err != nil || len(rows) == 0 {
		return time.Time{}, false, err
	}
	text, _ := rows[0]["first"].(string)
	at, err = timeprec.ParseTime(text)
	return at, err == nil, err
}
