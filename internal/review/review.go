package review

import (
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	UsageError fault.Kind = "UsageError"

	MostCards = 10000
)

type Deps struct {
	Store      *store.Store
	ClickHouse *clickhouse.Client
	Clock      clock.Clock
}

type Service struct {
	store  *store.Store
	series SeriesReader
	clock  clock.Clock
}

func New(d Deps) (*Service, error) {
	if d.Store == nil || d.ClickHouse == nil || d.Clock == nil {
		return nil, fault.Config("The review needs a store, ClickHouse and a clock")
	}
	return &Service{store: d.Store, series: flowBars{d.ClickHouse}, clock: d.Clock}, nil
}

func usage(format string, args ...any) error {
	return fault.Wrap(UsageError, nil, format, args...)
}
