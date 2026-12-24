package replay

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	barLength = time.Minute

	ModeCapture        = "AS_OF_CAPTURE"
	ModeHistorical     = "HISTORICAL_RECONSTRUCTION"
	ModeFixture        = "FIXTURE_REFERENCE_RECONSTRUCTION"
	exclusiveMinuteEnd = "UTC_MINUTE_END_EXCLUSIVE"
)

func (c *Case) admissible(known, end time.Time) error {
	if end.After(c.cutoff) {
		return refuse("post-cutoff market observation or bar bucket end")
	}
	if known.After(c.cutoff) && !c.reconstructed(known) {
		return refuse("late market capture requires explicit assembled_at covering receipt")
	}
	return nil
}

func scheduleKnown(payload record.Record) (time.Time, error) {
	if payload[scheduleKey] == nil {
		return time.Time{}, refuse("late unlock capture requires schedule_as_of")
	}
	stamp, err := timeprec.Propagate(payload, scheduleKey, timeprec.PropagateOptions{})
	if err != nil {
		return time.Time{}, err
	}
	_, end, ok := stamp.Bounds()
	if !ok {
		return time.Time{}, refuse("late unlock schedule_as_of requires EXACT or BUCKET(size) precision")
	}
	return end, nil
}

func (c *Case) reconstructed(known time.Time) bool {
	return known.After(c.cutoff) && c.assembled != nil && !known.After(*c.assembled)
}

func (c *Case) exclusive(at time.Time) bool {
	return c.fixture != nil && c.fixture.cutoffPolicy == exclusiveMinuteEnd && at.Equal(c.cutoff)
}

func (c *Case) marketVisible(row MarketRow, at time.Time) bool {
	if row.End.After(at) || c.exclusive(at) && !row.bar && !row.End.Before(at) {
		return false
	}
	return c.reconstructed(row.KnownAt) || !row.KnownAt.After(at)
}

func (c *Case) supplyVisible(row SupplyRow, at time.Time) bool {
	if row.End.After(at) || c.exclusive(at) && !row.End.Before(at) {
		return false
	}
	return c.reconstructed(row.KnownAt) || !row.KnownAt.After(at)
}

func (c *Case) VisibleItems(at time.Time) []Item {
	return slices.DeleteFunc(slices.Clone(c.items), func(item Item) bool {
		known := c.available(item)
		return known.After(at) || c.exclusive(at) && !known.Before(at)
	})
}

func (c *Case) VisibleMarket(at time.Time) []MarketRow {
	return slices.DeleteFunc(slices.Clone(c.market), func(row MarketRow) bool { return !c.marketVisible(row, at) })
}

func (c *Case) VisibleSupply(at time.Time) []SupplyRow {
	return slices.DeleteFunc(slices.Clone(c.supply), func(row SupplyRow) bool { return !c.supplyVisible(row, at) })
}

func (r MarketRow) RecordedAt(c *Case) time.Time {
	if c.reconstructed(r.KnownAt) {
		return r.End
	}
	return r.KnownAt
}

func (c *Case) EvidenceMode() string {
	if c.fixture != nil {
		return ModeFixture
	}
	for _, row := range c.market {
		if row.KnownAt.After(c.cutoff) {
			return ModeHistorical
		}
	}
	for _, row := range c.supply {
		if row.KnownAt.After(c.cutoff) {
			return ModeHistorical
		}
	}
	return ModeCapture
}
