package market

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	countedReach = 90 * 24 * time.Hour
	knownToUs    = "KNOWN_TO_US_AT"
)

var supplyMetrics = []string{"dc.class", "mt.move_class", "mt.divergence_state"}

const countsSQL = `SELECT instrument_id, count() AS n FROM mkt.klines_1m FINAL
WHERE instrument_id IN {ids:Array(String)}
  AND open_time >= {start:DateTime64(6, 'UTC')} AND open_time < {cutoff:DateTime64(6, 'UTC')}
  AND open_time + INTERVAL 60 SECOND <= {cutoff:DateTime64(6, 'UTC')}
  AND complete AND c > 0 AND recorded_at <= {assembled:DateTime64(6, 'UTC')}
GROUP BY instrument_id`

func (s *Service) Snapshot(ctx context.Context, eventID, tokenID string, m contracts.Moment, anchor *contracts.Anchor) (record.Record, error) {
	if m.Cutoff.IsZero() {
		return nil, fault.Value("Snapshot requires a cutoff value")
	}
	result, err := s.common(ctx, tokenID, &m, anchor)
	if err != nil {
		return nil, err
	}
	if result["supply"], err = s.latestSupply(ctx, tokenID, m); err != nil {
		return nil, err
	}
	target, err := capturedb.Target(ctx, s.store, eventID, tokenID)
	if err != nil {
		return nil, err
	}
	if target != nil && anchor != nil && !target.Anchor.Equal(anchor.At) {
		target = nil
	}
	runs, status := s.captureStatus(target)
	result["backfill_runs"], result["capture_status"] = runs, status
	result["capture_tier"] = record.Path(result, "capture_metadata", "tier")
	return result, nil
}

func (s *Service) ConditionSnapshot(
	ctx context.Context, _, tokenID string, m contracts.Moment, anchor *contracts.Anchor, reqs []condexpr.Requirement,
) (record.Record, error) {
	if m.Cutoff.IsZero() {
		return nil, fault.Value("Condition snapshot requires a cutoff value")
	}
	result, err := s.common(ctx, tokenID, &m, anchor)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(reqs, func(r condexpr.Requirement) bool { return slices.Contains(supplyMetrics, r.Metric) }) {
		if result["supply"], err = s.latestSupply(ctx, tokenID, m); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *Service) common(ctx context.Context, tokenID string, m *contracts.Moment, anchor *contracts.Anchor) (record.Record, error) {
	if m.Assembled.IsZero() {
		m.Assembled = s.clock.Now()
	}
	result, spot := s.registry.inputs(tokenID)
	result["token_id"], result["anchor"] = tokenID, nil
	result["config_version"], result["code_version"] = s.gen.ConfigVersion(), s.gen.CodeVersion()
	boundary := timeprec.ExactAt(m.Cutoff)
	boundary.Into(result, "cutoff")
	boundary.Into(result, "requested_cutoff")
	timeprec.CollectionClock(m.Assembled).Into(result, "assembled_at")
	if anchor != nil {
		view, err := anchorView(*anchor)
		if err != nil {
			return nil, err
		}
		result["anchor"] = view
	}
	counts, err := s.seriesCounts(ctx, spot, *m)
	if err != nil {
		return nil, err
	}
	result["series_coverage_counts"] = counts
	orders, err := ordersBefore(ctx, s.store, tokenID, m.Cutoff)
	if err != nil {
		return nil, err
	}
	live, _ := s.streams(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result["capture_metadata"] = s.registry.captureMetadata(s.gen, tokenID, m.Cutoff, tierAt(orders, m.Cutoff), live)
	return result, nil
}

func (s *Service) streams(ctx context.Context) (found streams, answered bool) {
	if s.replay {
		return s.registry.streams(nil), false
	}
	rows, answered := s.capture.Streams(ctx)
	if !answered {
		rows = nil
	}
	return s.registry.streams(rows), answered
}

func anchorView(anchor contracts.Anchor) (record.Record, error) {
	stamp := timeprec.ExactAt(anchor.At)
	if !anchor.Exact {
		precision, reason := "", incomplete
		if anchor.Kind == knownToUs {
			precision, reason = timeprec.CollectionOnly, ""
		}
		var err error
		if stamp, err = timeprec.New(&anchor.At, precision, reason, timeprec.AnchorNone); err != nil {
			return nil, err
		}
	}
	view := stamp.Fields("ts")
	view["type"] = anchor.Kind
	return view, nil
}

func (s *Service) seriesCounts(ctx context.Context, ids []string, m contracts.Moment) (record.Record, error) {
	counts := record.Record{}
	if len(ids) == 0 {
		return counts, nil
	}
	for _, id := range ids {
		counts[id] = 0
	}
	listed, err := clickhouse.Literal(ids, "Array(String)")
	if err != nil {
		return nil, err
	}
	found, err := s.series.Rows(ctx, countsSQL, clickhouse.Params{
		"ids": listed, "start": clickhouse.Time(m.Cutoff.Add(-countedReach)), "cutoff": clickhouse.Time(m.Cutoff),
		"assembled": clickhouse.Time(m.Assembled),
	})
	if err != nil {
		return nil, err
	}
	for _, row := range found {
		counts[record.Str(row, "instrument_id")] = row["n"]
	}
	return counts, nil
}

func (s *Service) latestSupply(ctx context.Context, tokenID string, m contracts.Moment) ([]any, error) {
	known := earlier(m.Cutoff, m.Assembled)
	newest, err := capturedb.NewestSupply(ctx, s.store, tokenID, known)
	if err != nil {
		return nil, err
	}
	available, err := capturedb.NewestAvailableSupply(ctx, s.store, tokenID, known)
	if err != nil {
		return nil, err
	}
	views := []any{}
	for _, row := range newest {
		views = append(views, supplyView(row))
	}
	for _, row := range available {
		if !slices.ContainsFunc(newest, func(seen rows.SupplyObs) bool {
			return seen.Kind == row.Kind && seen.Chain == row.Chain && seen.TS.Equal(row.TS)
		}) {
			views = append(views, supplyView(row))
		}
	}
	return views, nil
}

func supplyView(row rows.SupplyObs) record.Record {
	view := record.CloneRecord(row.Payload)
	if view == nil {
		view = record.Record{}
	}
	stamp := timeprec.CollectionClock(row.TS)
	stamp.Into(view, "ts")
	stamp.Into(view, "received_ts")
	view["token_id"], view["kind"], view["available"] = row.TokenID, string(row.Kind), row.Reason == nil
	if row.Reason != nil {
		view["reason"] = *row.Reason
	}
	if row.Chain != "" {
		view["chain"] = row.Chain
	}
	return view
}

func (s *Service) captureStatus(target *rows.Target) (runs []any, status record.Record) {
	status = record.Record{
		"status": notRequested, "reason": "NO_DURABLE_CAPTURE_REQUEST", "observed_at": timeprec.ISO(s.clock.Now()),
		"bounded_wait_s": 0, "incomplete_windows_excluded": true,
	}
	if target == nil {
		return []any{}, status
	}
	run := record.Record{
		"event_id": target.EventID, "token_id": target.TokenID, "anchor": timeprec.ISO(target.Anchor),
		"status": string(target.BackfillStatus), "reason": optional(target.BackfillReason), "finished_at": nil,
	}
	if target.BackfillFinishedAt != nil {
		run["finished_at"] = timeprec.ISO(*target.BackfillFinishedAt)
	}
	open := !finished(target.BackfillStatus)
	if open && target.BackfillReason == nil {
		run["reason"] = backfillOpened
	}
	status["status"], status["reason"] = run["status"], run["reason"]
	if wait := s.recalled(waitKey{target.EventID, target.TokenID, target.Anchor.UnixMicro()}); wait != nil {
		status["bounded_wait_s"] = wait["bounded_wait_s"]
		if open {
			for name, value := range wait {
				status[name] = value
			}
		}
	}
	return []any{run}, status
}
