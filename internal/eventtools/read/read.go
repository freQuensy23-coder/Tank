package read

import (
	"context"
	"math"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	mostDays = 90
	dayUnits = 24 * float64(time.Hour/time.Microsecond)
)

type IdentityPort interface {
	NameIdentities(name string) []string
}

type MarketPort interface {
	Rows(ctx context.Context, query string, params clickhouse.Params) ([]record.Record, error)
}

type Deps struct {
	Gen      *config.Generation
	Clock    clock.Clock
	Identity IdentityPort
	Market   MarketPort
}

type Set struct {
	clock    clock.Clock
	market   MarketPort
	registry registry
	sources  map[string]record.Record
	window   any
}

var (
	_ contracts.ToolSet = (*Set)(nil)
	_ MarketPort        = (*clickhouse.Client)(nil)
)

func New(d Deps) (*Set, error) {
	if d.Gen == nil || d.Clock == nil || d.Identity == nil || d.Market == nil {
		return nil, fault.Config("Read tools need a configuration, a clock, the registry names and the market database")
	}
	known, err := readRegistry(d.Gen, d.Identity)
	if err != nil {
		return nil, err
	}
	listed, err := d.Gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	sources := map[string]record.Record{}
	for _, row := range records(listed, "sources") {
		sources[record.Str(row, "source_id")] = row
	}
	window, err := d.Gen.Threshold("routing_window_days")
	if err != nil {
		return nil, err
	}
	return &Set{clock: d.Clock, market: d.Market, registry: known, sources: sources, window: window}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: "get_item", Fit: true, Handle: s.getItem},
		{Name: "search_tank_items", Fit: true, Handle: s.searchItems},
		{Name: "list_open_events", Fit: true, Handle: s.listOpenEvents},
		{Name: "get_event", Fit: true, Handle: getEvent},
		{Name: "get_registry", Fit: true, Handle: s.getRegistry},
		{Name: "get_token_facts", Fit: true, Prepare: s.readVolume, Handle: s.getTokenFacts},
	}
}

func since(now time.Time, args record.Record) (time.Time, error) {
	days, isNumber := record.Float(args, "days")
	if !isNumber || days <= 0 || days > mostDays {
		return time.Time{}, fault.Value("days must be >0 and <=%d", mostDays)
	}
	return now.Add(-time.Duration(math.RoundToEven(days*dayUnits)) * time.Microsecond), nil
}

func records(r record.Record, key string) []record.Record {
	var found []record.Record
	for _, value := range record.List(r, key) {
		if row, ok := value.(record.Record); ok {
			found = append(found, row)
		}
	}
	return found
}
