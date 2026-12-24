package model

import (
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const barPrecision = "BUCKET(60s)"

func ReadingStamp(at *time.Time, exact *bool, bucketS *int64) timeprec.Timestamp {
	if at == nil {
		return timeprec.Missing("")
	}
	stamp := timeprec.Timestamp{Value: at, Precision: timeprec.CollectionOnly}
	switch {
	case exact == nil && bucketS == nil:
		return timeprec.Timestamp{Value: at, Reason: Incomplete}
	case bucketS != nil && *bucketS > 0:
		stamp.Precision = "BUCKET(" + strconv.FormatInt(*bucketS, 10) + "s)"
	case IsTrue(exact):
		stamp.Precision = timeprec.Exact
	}
	return stamp
}

func BarStamp(at *time.Time) timeprec.Timestamp {
	if at == nil {
		return timeprec.Missing("")
	}
	return timeprec.Timestamp{Value: at, Precision: barPrecision}
}

func (r ReferencePrice) LastCloseStamp() timeprec.Timestamp   { return BarStamp(r.LastCloseTime) }
func (r ReferencePrice) HourlyCloseStamp() timeprec.Timestamp { return BarStamp(r.HourlyCloseTime) }

func (r OIEndpoint) StartStamp() timeprec.Timestamp {
	return ReadingStamp(r.StartObservedAt, r.StartExact, r.StartBucketS)
}

func (r OIEndpoint) EndStamp() timeprec.Timestamp {
	return ReadingStamp(r.EndObservedAt, r.EndExact, r.EndBucketS)
}

func (r FundingVenue) SettledStamp() timeprec.Timestamp {
	return ReadingStamp(r.SettledAt, r.SettledExact, nil)
}

func (r FundingVenue) EstimateStamp() timeprec.Timestamp {
	return ReadingStamp(r.EstimateAt, r.EstimateExact, nil)
}

func (r FundingVenue) StartStamp() timeprec.Timestamp {
	return ReadingStamp(r.StartAt, r.StartExact, nil)
}

func (r BookLiquidity) LatestStamp() timeprec.Timestamp {
	return ReadingStamp(r.LatestAt, Ptr(true), nil)
}

func (r SeriesHealth) LastStamp() timeprec.Timestamp {
	if r.IsBar() {
		return BarStamp(r.LastAt)
	}
	stamp := ReadingStamp(r.LastAt, &r.LastExact, r.LastBucketS)
	if stamp.Value != nil && r.LastBucketS != nil && *r.LastBucketS > 0 {
		stamp.Anchor = timeprec.AnchorEnd
	}
	return stamp
}
