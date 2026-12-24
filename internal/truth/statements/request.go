package statements

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

type Deps struct {
	ClickHouse *clickhouse.Client
	Postgres   store.Querier
}

type Reader struct {
	ch *clickhouse.Client
	pg store.Querier
}

func New(d Deps) *Reader { return &Reader{ch: d.ClickHouse, pg: d.Postgres} }

type Request struct {
	Snapshot model.Snapshot
	Params   model.Params
	Start    time.Time
	End      time.Time
}

func NewRequest(s model.Snapshot, p model.Params) (r Request, usable bool) {
	start, usable := s.Start()
	return Request{Snapshot: s, Params: p, Start: start, End: s.Cutoff}, usable
}

func (r Request) Windows() []model.Window { return model.AssessmentWindows(r.Start, r.End) }

func (r Request) bounds() values {
	return values{"cutoff": r.End, "assembled": r.Snapshot.Assembled}
}

func (r Request) lookback() int64 { return seconds(r.Params.Lookback()) }

func (v values) with(more values) values {
	for name, value := range more {
		v[name] = value
	}
	return v
}

func windowed(windows []model.Window) values {
	labels, lengths := make([]string, len(windows)), make([]string, len(windows))
	for i, w := range windows {
		labels[i], lengths[i] = w.Name, micros(w.Length)
	}
	return values{"names": labels, "lens_us": lengths}
}

func micros(d time.Duration) string { return strconv.FormatInt(d.Microseconds(), 10) }

func seconds(d time.Duration) int64 { return int64(d / time.Second) }

func ordered(instruments []model.Instrument) []model.Instrument {
	slices.SortStableFunc(instruments, func(a, b model.Instrument) int { return cmp.Compare(a.InstrumentID, b.InstrumentID) })
	return instruments
}

func idsOf(instruments []model.Instrument) []string {
	ids := make([]string, len(instruments))
	for i, instrument := range instruments {
		ids[i] = instrument.InstrumentID
	}
	return ids
}

func venuesOf(instruments []model.Instrument) []string {
	venues := make([]string, len(instruments))
	for i, instrument := range instruments {
		venues[i] = instrument.Venue
	}
	return venues
}
