package quality

import (
	"maps"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	observedStatus    = "OBSERVED"
	staleStatus       = "STALE"
	unavailableStatus = "UNAVAILABLE"
	completeStatus    = "COMPLETE"
	partialStatus     = "PARTIAL"
)

func received(row record.Record, end time.Time) bool {
	if _, flag := row["ts"].(bool); flag {
		return false
	}
	receipt := row["received_ts"]
	if receipt == nil {
		return true
	}
	if _, flag := receipt.(bool); flag {
		return false
	}
	at, err := timeprec.ParseTime(receipt)
	return err == nil && !at.After(end)
}

func (i *interpretation) revenue() error {
	i.out.HoldersRevenue = HoldersRevenue{
		Status: unavailableStatus, Protocols: []ProtocolRevenue{}, Reason: "NO_CAPTURED_FUNDAMENTALS",
	}
	for n := len(i.rows) - 1; n >= 0; n-- {
		if i.rows[n].kind == kindFundamentals && received(i.rows[n].Record, i.End) {
			found, err := i.observedRevenue(i.rows[n])
			i.out.HoldersRevenue = found
			return err
		}
	}
	if i.future {
		i.out.HoldersRevenue.Reason = "ONLY_FUTURE_FUNDAMENTALS"
	}
	return nil
}

func (i *interpretation) observedRevenue(row supplyRow) (HoldersRevenue, error) {
	cadence := CaptureCadence(i.Snapshot, seriesSupply, Series{
		record.Str(row.Record, "instrument_id"), record.Str(row.Record, "metric_key"), kindFundamentals,
	})
	hash, err := sourceHash(row.Record)
	if err != nil {
		return HoldersRevenue{}, err
	}
	out := HoldersRevenue{
		Status: observedStatus, Protocols: []ProtocolRevenue{}, Reason: plain(row.Record["reason"]),
		RevenueObservation: &RevenueObservation{
			AsOf: row.at, ReceivedAt: plain(row.Record["received_ts"]), CaptureAvailability: "KNOWN", AgeS: model.Seconds(i.End.Sub(row.at)),
			CadenceS: cadence.Seconds, CadenceBasis: cadence.Source, IdentityEvidence: plain(record.Clone(row.Record["identity_evidence"])),
			SourceSHA256: hash,
			InferenceLimits: []string{
				"PROVIDER_REVENUE_IS_NOT_PROOF_OF_TOKEN_CAPTURE", "PER_PROTOCOL_VALUES_NOT_SUMMED_PARENT_CHILD_SCOPE_MAY_OVERLAP",
			},
		},
	}
	if out.ReceivedAt == nil {
		out.CaptureAvailability = "UNKNOWN"
	}
	if out.CadenceS != nil && out.AgeS > *out.CadenceS {
		out.Status = staleStatus
	}
	protocols := record.Map(row.Record, "protocols")
	for _, slug := range slices.Sorted(maps.Keys(protocols)) {
		metric := record.Map(record.Map(protocols, slug), "dailyHoldersRevenue")
		out.Protocols = append(out.Protocols, protocolRevenue(slug, metric, row.available(), i.End))
	}
	if len(out.Protocols) == 0 {
		out.Status = unavailableStatus
	}
	out.Coverage = RevenueCoverage{periodCoverage(out.Protocols, 0), periodCoverage(out.Protocols, 1)}
	switch {
	case out.Coverage.Day.Complete && out.Coverage.Month.Complete:
		out.Availability = completeStatus
	case out.Coverage.Day.Observed+out.Coverage.Month.Observed > 0 ||
		slices.ContainsFunc(out.Protocols, func(p ProtocolRevenue) bool { return p.LatestPoint != nil }):
		out.Availability = partialStatus
	default:
		out.Availability = unavailableStatus
	}
	return out, nil
}

func sourceHash(row record.Record) (string, error) {
	plain, err := record.Jsonable(row)
	if err != nil {
		return "", err
	}
	text, err := record.Dumps(plain, record.SortedStyle)
	if err != nil {
		return "", err
	}
	return record.SHA256Bytes(text), nil
}

func periodCoverage(protocols []ProtocolRevenue, period int) PeriodCoverage {
	out := PeriodCoverage{Expected: len(protocols)}
	for _, p := range protocols {
		if p.Periods[period].Value != nil {
			out.Observed++
		}
	}
	out.Complete = out.Expected > 0 && out.Observed == out.Expected
	return out
}

func protocolRevenue(slug string, metric record.Record, available bool, end time.Time) ProtocolRevenue {
	out := ProtocolRevenue{
		Protocol: slug, Provider: "DefiLlama", Unit: "USD", SourceURL: plain(metric["source_url"]),
		ChartAvailable: record.Truthy(metric["totalDataChart"]), Reason: plain(metric["reason"]),
	}
	available = available && metric["available"] != false
	for _, period := range [...][2]string{{"total24h", "24h"}, {"total30d", "30d"}} {
		figure := RevenuePeriod{Period: period[1], Status: unavailableStatus}
		if value, err := decimalOf(metric[period[0]]); available && err == nil && value != nil {
			figure.Value, figure.Status = model.Ptr(value.String()), observedStatus
		}
		out.Periods = append(out.Periods, figure)
	}
	if available {
		out.LatestPoint = latestPoint(record.List(metric, "totalDataChart"), end)
	}
	return out
}

func latestPoint(chart []any, end time.Time) *ChartPoint {
	var latest *ChartPoint
	var newest time.Time
	for _, item := range chart {
		point, _ := item.([]any)
		if len(point) != 2 {
			continue
		}
		_, flaggedTime := point[0].(bool)
		_, flaggedValue := point[1].(bool)
		if flaggedTime || flaggedValue {
			continue
		}
		value, err := decimalOf(point[1])
		if err != nil || value == nil {
			continue
		}
		at, err := timeprec.ParseTime(point[0])
		if err != nil || at.After(end) || latest != nil && !at.After(newest) {
			continue
		}
		newest = at
		latest = &ChartPoint{Timestamp: record.PyStr(point[0]), Value: value.String(), Period: "UNSPECIFIED"}
	}
	return latest
}
