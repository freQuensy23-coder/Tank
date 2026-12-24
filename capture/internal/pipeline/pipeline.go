package pipeline

import (
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/points"
	"github.com/freQuensy23-coder/Tank/capture/internal/stream"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
)

const ContextS = 10.0

const BookSaveS = 8.0

type Clock interface {
	Now() time.Time
	Monotonic() time.Duration
}

func Seconds(d time.Duration) float64 { return float64(d.Microseconds()) / 1e6 }

func Wall(t time.Time) float64 { return float64(t.UnixMicro()) / 1e6 }

func FloorDiv(x, y float64) float64 {
	mod := math.Mod(x, y)
	div := (x - mod) / y
	if mod != 0 && (y < 0) != (mod < 0) {
		div -= 1.0
	}
	if div != 0 {
		floor := math.Floor(div)
		if div-floor > 0.5 {
			floor += 1.0
		}
		return floor
	}
	return math.Copysign(0, x/y)
}

type Confirmer func(inst *venue.Instrument, row marketdata.Book) (books.SecondPath, error)

type Pipeline struct {
	Points    *points.Points
	FX        *normalize.FX
	Clock     Clock
	OnTrade   func(inst *venue.Instrument, t *normalize.Trade)
	Confirm   Confirmer
	BookSaveS float64
	Log       *slog.Logger

	Async func(func())

	mu           sync.Mutex
	bookDue      map[string]float64
	contextDue   map[[2]string]float64
	confirmation map[string]bool
}

func New(p *points.Points, fx *normalize.FX, clock Clock, onTrade func(*venue.Instrument, *normalize.Trade), confirm Confirmer) *Pipeline {
	return &Pipeline{
		Points: p, FX: fx, Clock: clock, OnTrade: onTrade, Confirm: confirm, BookSaveS: BookSaveS, Log: slog.New(slog.DiscardHandler),
		bookDue: map[string]float64{}, contextDue: map[[2]string]float64{}, confirmation: map[string]bool{},
	}
}

type message struct {
	*Pipeline
	equal map[string]int
}

var _ stream.Sink = (*message)(nil)

func (p *Pipeline) Process(member *stream.Member, payload any) error {
	p.price(member)
	return stream.Process(&message{Pipeline: p, equal: map[string]int{}}, member, payload)
}

func (p *Pipeline) price(member *stream.Member) {
	quote := strings.ToUpper(member.Inst.Quote())
	if quote == "USD" || !p.FX.Has(quote) {
		return
	}
	var rate, since any
	if known, asOf, ok := p.FX.Rate(member.Inst, p.Now()); ok {
		rate, since = known, asOf
	}
	if rate == member.Inst.QuoteUSDRate {
		return
	}
	inst := member.Inst.Clone()
	inst.QuoteUSDRate, inst.QuoteUSDRateAsOf = rate, since
	member.Inst = inst
	if member.Book != nil {
		member.Book.Inst = inst
	}
}

func (p *Pipeline) Now() time.Time { return p.Clock.Now() }

func (p *Pipeline) Trade(inst *venue.Instrument, raw any) error {
	t, err := normalize.NormalizeTrade(inst, raw, p.Now(), "WS", p.FX)
	if err != nil {
		return err
	}
	if p.OnTrade != nil {
		p.OnTrade(inst, t)
	}
	return nil
}

func (p *Pipeline) ContextDue(iid, kind string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := Seconds(p.Clock.Monotonic())
	key := [2]string{iid, kind}
	if p.contextDue[key] > now {
		return false
	}
	p.contextDue[key] = now + ContextS
	return true
}

func (p *Pipeline) SummaryDue(iid string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.bookDue[iid] <= Wall(p.Now())
}

func listed(inst *venue.Instrument) bool {
	k := inst.Key()
	return k == "binance.spot" || k == "coinbase.spot"
}

func (p *Pipeline) BookUpdated(inst *venue.Instrument, book *books.Book) error {
	if !book.Verified {
		return nil
	}
	now := Wall(p.Now())
	p.mu.Lock()
	if p.bookDue[inst.ID] > now {
		p.mu.Unlock()
		return nil
	}
	interval := p.BookSaveS
	p.bookDue[inst.ID] = (FloorDiv(now, interval) + 1) * interval
	p.mu.Unlock()
	frozen := book.Frozen()
	row, err := frozen.Summary()
	if err != nil {
		return err
	}
	if !frozen.IntegrityOK && book.IntegrityOK {
		book.IntegrityOK, book.GapReason = false, frozen.GapReason
	}
	p.Points.Put(row)
	if !row.IntegrityOK || !listed(inst) || p.Confirm == nil || !p.startConfirmation(inst.ID) {
		return nil
	}
	confirm := func() {
		defer p.endConfirmation(inst.ID)
		if err := p.confirm(inst, row); err != nil {
			p.Log.Warn("second path not read", "instrument", inst.ID, "kind", fault.KindOf(err))
		}
	}
	if p.Async != nil {
		p.Async(confirm)
	} else {
		confirm()
	}
	return nil
}

func (p *Pipeline) startConfirmation(instrumentID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.confirmation[instrumentID] {
		return false
	}
	p.confirmation[instrumentID] = true
	return true
}

func (p *Pipeline) endConfirmation(instrumentID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.confirmation, instrumentID)
}

func (p *Pipeline) confirm(inst *venue.Instrument, row marketdata.Book) error {
	path, err := p.Confirm(inst, row)
	if err != nil {
		return err
	}
	confirmed, err := path.Apply(row)
	if err != nil {
		return err
	}
	p.Points.Put(confirmed)
	return nil
}

func (m *message) Liquidation(inst *venue.Instrument, raw map[string]any) error {
	row, err := normalize.LiquidationRecord(inst, raw)
	if err != nil {
		return err
	}
	first := row.EventHash
	m.equal[first]++
	if nth := m.equal[first]; nth > 1 {
		row = normalize.Repeated(row, nth)
	}
	m.Points.Put(row)
	return nil
}

func (p *Pipeline) Mark(inst *venue.Instrument, m stream.Mark) error {
	return p.Points.SaveMark(inst, points.MarkInput{Price: m.Price, TS: m.TS, Index: m.Index, IndexTS: m.IndexTS, Stream: true, Persist: m.Persist})
}

func (p *Pipeline) OKXIndex(inst *venue.Instrument, idxPx, ts any, persist func() bool) error {
	return p.Points.OKXIndex(inst, idxPx, ts, persist)
}

func (p *Pipeline) Funding(inst *venue.Instrument, raw map[string]any, kind string, interval any) error {
	return p.Points.Funding(inst, raw, kind, interval, true)
}

func (p *Pipeline) OI(inst *venue.Instrument, raw map[string]any) error {
	return p.Points.OI(inst, raw, normalize.OIOptions{Stream: true})
}
