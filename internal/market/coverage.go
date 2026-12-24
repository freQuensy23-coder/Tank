package market

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const gapsSQL = `SELECT instrument_id, countIf(NOT complete) AS gaps, maxIf(minute_start, NOT complete) AS latest
FROM mkt.flow_bars_1m FINAL
WHERE minute_start >= {now:DateTime64(6, 'UTC')} - INTERVAL 24 HOUR AND minute_start < {now:DateTime64(6, 'UTC')}
GROUP BY instrument_id`

const liveVerified = "LIVE_VERIFIED"

var venuePaths = [][2]string{
	{"binance", "SPOT"}, {"binance", "PERP_LINEAR"}, {"okx", "SPOT"}, {"okx", "PERP_LINEAR"}, {"bybit", "SPOT"},
	{"bybit", "PERP_LINEAR"}, {"coinbase", "SPOT"}, {"kraken", "SPOT"}, {"hyperliquid", "PERP_LINEAR"},
}

func (s *Service) Coverage(ctx context.Context) (record.Record, error) {
	hotTokens, err := s.hotTokens(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	found, err := s.series.Rows(ctx, gapsSQL, clickhouse.Params{"now": clickhouse.Time(now)})
	if err != nil {
		return nil, err
	}
	gaps := make(map[string]record.Record, len(found))
	for _, row := range found {
		gaps[record.Str(row, "instrument_id")] = row
	}
	live, answered := s.streams(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	listed := []any{}
	for _, i := range s.registry.instruments {
		row, err := coverageRow(i, hotTokens[i.tokenID], live, answered, gaps[i.id])
		if err != nil {
			return nil, err
		}
		listed = append(listed, row)
	}
	return record.Record{"assembled_at": timeprec.ISO(now), "instruments": listed, "matrix": s.registry.matrix(listed)}, nil
}

func coverageRow(i instrument, isHot bool, live streams, answered bool, gap record.Record) (record.Record, error) {
	row := record.Record{
		"instrument_id": i.id, "token_id": i.tokenID, "venue": i.row["venue"], "market_type": i.row["market_type"], "tier": base,
		"stream_connected": nil, "last_trade_ts": nil, "metadata_status": "UNVERIFIED", "gap_count": 0, "latest_gap": nil,
	}
	if isHot {
		row["tier"] = hot
	}
	if status, given := i.row["metadata_status"]; given {
		row["metadata_status"] = status
	}
	if answered {
		_, row["stream_connected"] = live.connected[i.id]
	}
	if at, seen := live.lastTrade[i.id]; seen {
		row["last_trade_ts"] = timeprec.ISO(at)
	}
	if count, _ := record.Int(gap, "gaps"); count > 0 {
		at, err := timeprec.ParseTime(gap["latest"])
		if err != nil {
			return nil, err
		}
		row["gap_count"], row["latest_gap"] = count, timeprec.ISO(at)
	}
	return row, nil
}

func (r *registry) matrix(listed []any) []any {
	matrix := []any{}
	for _, token := range r.tokens {
		for _, path := range venuePaths {
			found, status := []any{}, "NO_REGISTRY_INSTRUMENT"
			for _, item := range listed {
				row := item.(record.Record)
				if row["token_id"] != token["token_id"] || row["venue"] != path[0] || row["market_type"] != path[1] {
					continue
				}
				if len(found) == 0 {
					status = liveVerified
				}
				if row["metadata_status"] != liveVerified {
					status = "CONFIGURED_UNTESTED"
				}
				found = append(found, row)
			}
			matrix = append(matrix, record.Record{
				"token_id": token["token_id"], "venue": path[0], "market_type": path[1], "status": status, "instruments": found,
			})
		}
	}
	return matrix
}
