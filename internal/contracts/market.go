package contracts

import (
	"context"
	"iter"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/eventtime"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type SeriesRange struct {
	TimeField     string
	Start         *time.Time
	End           *time.Time
	Filter        store.Filter
	InstrumentIDs []string
	AssembledAt   *time.Time
	Fields        []string
	Desc          bool
	Limit         int
	Batch         int
}

type LatestSeries struct {
	GroupBy       []string
	TimeField     string
	Filter        store.Filter
	InstrumentIDs []string
	Start         *time.Time
	Cutoff        *time.Time
	AssembledAt   *time.Time
}

type SeriesDay struct {
	InstrumentID string
	Day          string
}

type MarketSeries interface {
	Get(ctx context.Context, c model.Collection, key string) (record.Record, bool, error)
	Put(ctx context.Context, c model.Collection, rows []record.Record, keys []string) ([]record.Record, error)
	Range(ctx context.Context, c model.Collection, r SeriesRange) iter.Seq2[record.Record, error]
	Projection(ctx context.Context, c model.Collection, r SeriesRange) iter.Seq2[record.Record, error]
	LatestBefore(ctx context.Context, c model.Collection, timeField string, cutoff time.Time, f store.Filter) (record.Record, bool, error)
	LatestRecords(ctx context.Context, c model.Collection, o LatestSeries) ([]record.Record, error)
	LateArrivals(ctx context.Context, c model.Collection, q store.LateQuery) iter.Seq2[record.Record, error]
	DependencyHead(ctx context.Context, c model.Collection, semanticField string, cutoff time.Time, r SeriesRange, orders []string) (map[string]record.Record, error)
	SeriesCounts(ctx context.Context, ids []string, start, cutoff time.Time, assembledAt *time.Time) (map[string]int64, error)
	SeriesDayCounts(ctx context.Context, ids []string, start, end time.Time, assembledAt *time.Time) (map[SeriesDay]int64, error)
	KlineDaysRecordedSince(ctx context.Context, since, end time.Time) (map[SeriesDay]struct{}, error)
	Client() *clickhouse.Client
}

type MarketAdmin interface {
	ApplySchema(ctx context.Context) error
	CreateReplayDatabase(ctx context.Context) (MarketSeries, error)
	PreservedDaysState(ctx context.Context) (fresh bool, refreshedAt string, err error)
	DropReplayDatabase(ctx context.Context, m MarketSeries) error
	LoadSnapshot(ctx context.Context, m MarketSeries, snapshot record.Record) error
	SnapshotRows(snapshot record.Record) (map[model.Collection][]record.Record, error)
}

type TokenRequest struct {
	TokenID  string
	Priority *int
}

type CaptureChange struct {
	Collection   model.Collection
	InstrumentID string
	TokenID      string
	Start        time.Time
	End          time.Time
	ArrivedAt    time.Time
	Row          record.Record
}

type Market interface {
	Escalate(ctx context.Context, eventID string, tokens []TokenRequest, anchor *time.Time) error
	RefreshHotExpiry(ctx context.Context, now time.Time) ([]record.Record, error)
	HotProtected(ctx context.Context, eventID, tokenID string, now time.Time) (bool, error)
	Demote(ctx context.Context, tokenID string, eventID *string) error
	WaitCapture(ctx context.Context, eventID, tokenID string, timeout time.Duration) (record.Record, error)
	CaptureReadiness(ctx context.Context, eventID, tokenID string, anchor *time.Time) (record.Record, error)
	RepairWindows(ctx context.Context, tokenID string, start, end time.Time, budget time.Duration) (record.Record, error)
	CaptureChanges(ctx context.Context, since, end *time.Time) iter.Seq2[CaptureChange, error]
	Snapshot(ctx context.Context, tokenID string, cutoff timeprec.Timestamp, anchor *eventtime.Anchor) (record.Record, error)
	ConditionSnapshot(ctx context.Context, tokenID string, cutoff timeprec.Timestamp, anchor *eventtime.Anchor, reqs []condexpr.Requirement) (record.Record, error)
	SpotInstruments(tokenID string) []string
	Coverage(ctx context.Context) ([]record.Record, error)
	Service
}

type Service interface {
	Run(ctx context.Context) error
	Close(ctx context.Context) error
}
